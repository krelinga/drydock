package provision

import (
	"context"
	"errors"
	"fmt"

	"github.com/krelinga/drydock/internal/workspace"
)

// ErrSameStartInProgress: a session job asked from a source found the
// workspace held by a job of the same kind from the same source — a second
// session start after a Sign in beside the first, as when a web Sign in and
// the container's `drydock signin` end together. It is workspace.ErrInProgress
// too; a caller can tell it apart, since the session is already starting.
var ErrSameStartInProgress = errors.New("provision: the same start is already in progress")

// ErrNoSupervisor: no session supervisor is configured.
var ErrNoSupervisor = errors.New("provision: no session supervisor is configured")

// ErrNotRunning: a session press on a workspace that is not running.
var ErrNotRunning = errors.New("provision: the workspace is not running")

// SessionJob runs a per-workspace session press — New, End or Restart
// session (per-workspace-claude design, stage 2) — as a job of kind, under
// the same one-door ownership as every other change to a workspace, so a
// press never races a stop, a rebuild or a delete, and ends, as every job
// does, with its workspace.job event. Refused with workspace.ErrInProgress
// while another job holds the workspace and ErrNotRunning unless it is
// running.
func (p *Provisioner) SessionJob(ctx context.Context, id, kind string, body func(ctx context.Context, id string) error) error {
	return p.SessionJobFrom(ctx, id, kind, "", nil, body)
}

// SessionJobFrom is SessionJob for a session job nobody pressed for — the
// per-workspace mode's session start after a Sign in (decision 19,
// events.SourceAfterSignIn) — through the same door: the same admission
// under p.mu, the same refusals, the same workspace.job end, carrying
// source. allowed, when not nil, is the press's own gate (wsclaude's
// Sessions.Allowed), read under p.mu once the workspace is known to be
// running and free, so nothing admitted after it can change what it read
// before the job holds the workspace; its error refuses the job, with
// nothing written. A press reads its gate before the request (the route's
// 409s) and passes nil.
func (p *Provisioner) SessionJobFrom(ctx context.Context, id, kind, source string, allowed func(ctx context.Context, id string) error,
	body func(ctx context.Context, id string) error) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	a, err := p.admit(kind + " " + id)
	if err != nil {
		return err
	}
	defer a.abandon()
	w, err := p.Workspaces.Get(ctx, id)
	if err != nil {
		return err
	}
	if j := p.active[id]; j != nil {
		if source != "" && j.kind == kind && j.source == source {
			return fmt.Errorf("%w: %w", workspace.ErrInProgress, ErrSameStartInProgress)
		}
		return workspace.ErrInProgress
	}
	if w.State != workspace.Running {
		return ErrNotRunning
	}
	if allowed != nil {
		if err := allowed(ctx, id); err != nil {
			return err
		}
	}
	a.launchFrom(id, kind, source, func(ctx context.Context) error {
		if err := body(ctx, id); err != nil {
			p.logf("drydock: workspace %s: %s: %v", id, kind, err)
			return err
		}
		return nil
	})
	return nil
}

// RestartSupervisor is POST /api/workspaces/{id}/supervisor: start the
// workspace's session server, or restart it (SIGTERM first), as a job under
// the same one-per-workspace ownership as a stop or a rebuild — so a stop or
// a rebuild asked for meanwhile is in_progress rather than racing it, and a
// delete cancels it. Only a running workspace with nothing in flight has a
// session server to restart; anything else is workspace.ErrInProgress.
// Every session the server was serving is ended (§5); Spike 02 says they
// reconnect, because a SIGTERMed server keeps its environment.
func (p *Provisioner) RestartSupervisor(ctx context.Context, id string) error {
	if p.SupervisorRestart == nil {
		return ErrNoSupervisor
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	a, err := p.admit(JobSupervisor + " " + id)
	if err != nil {
		return err
	}
	defer a.abandon()
	w, err := p.Workspaces.Get(ctx, id)
	if err != nil {
		return err
	}
	if p.active[id] != nil || w.State != workspace.Running {
		return workspace.ErrInProgress
	}
	a.launch(id, JobSupervisor, func(ctx context.Context) error {
		if err := p.SupervisorRestart(ctx, id); err != nil {
			p.logf("drydock: workspace %s: restarting the session server: %v", id, err)
			return err
		}
		return nil
	})
	return nil
}

// ResumeAwaitingLogin is what a sign-in sets off: the identity watch's
// OnChange calls it when the stored verdict becomes (or stays, renewed) a
// live login, and every workspace whose session server is waiting on one
// (SupervisorsAwaitingLogin) gets a short supervisor job that starts it
// (SupervisorResume) — through the same admission as every other job, so
// the resume is refused while Drydock is shutting down and never runs beside
// a stop, a rebuild, a restart or a delete of the same workspace. It is the
// only way a sign-in starts a server: there is no event subscription.
//
// A workspace busy with another job at that moment is owed the resume, and
// it is retried once, as that job ends (launch), from the same lock: the job
// may leave the workspace running with its server still parked — a restart,
// or a run's step 8, whose start read the identity just before the sign-in
// was stored — and skipping it would leave that server waiting for a sign-in
// that has already happened. The retry is the same job, deciding afresh, so
// after a stop or a step 8 that started the server it does nothing. A delete
// forgets what is owed. Only a running workspace is resumed; nothing stopped
// is started (§6).
//
// It returns ErrShuttingDown, having started nothing more, once the group is
// stopping; and ErrNotStarted before RunIn.
func (p *Provisioner) ResumeAwaitingLogin(ctx context.Context) error {
	if p.SupervisorsAwaitingLogin == nil || p.SupervisorResume == nil {
		return nil
	}
	var errs []error
	for _, id := range p.SupervisorsAwaitingLogin() {
		if err := ctx.Err(); err != nil {
			return err // the watch is shutting down: nothing more to say
		}
		p.mu.Lock()
		err := p.resumeLocked(ctx, id)
		p.mu.Unlock()
		if errors.Is(err, ErrShuttingDown) || errors.Is(err, ErrNotStarted) {
			return err
		}
		if err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// resumeLocked (p.mu held) launches one workspace's resume job, or, when a
// job holds the workspace, records that it is owed one when that job ends.
func (p *Provisioner) resumeLocked(ctx context.Context, id string) error {
	a, err := p.admit(JobSupervisor + " " + id)
	if err != nil {
		return err
	}
	defer a.abandon()
	if p.active[id] != nil {
		if p.resumeOwed == nil {
			p.resumeOwed = map[string]bool{}
		}
		p.resumeOwed[id] = true
		return nil
	}
	w, err := p.Workspaces.Get(ctx, id)
	if errors.Is(err, workspace.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if w.State != workspace.Running {
		return nil
	}
	a.launch(id, JobSupervisor, func(ctx context.Context) error {
		if err := p.SupervisorResume(ctx, id); err != nil {
			p.logf("drydock: workspace %s: starting the session server after a sign-in: %v", id, err)
			return err
		}
		return nil
	})
	return nil
}

// owedResume (p.mu held) is launch's half of a resume owed to a workspace
// that was busy: called as a job releases the workspace, it launches the
// resume then, under the same lock, so no other job can take the workspace
// in between. Under the group's context: the job's own is about to end.
func (p *Provisioner) owedResume(id string) {
	if !p.resumeOwed[id] {
		return
	}
	delete(p.resumeOwed, id)
	if err := p.resumeLocked(p.g.Ctx(), id); err != nil && !errors.Is(err, ErrShuttingDown) {
		p.logf("drydock: workspace %s: starting the session server after a sign-in: %v", id, err)
	}
}

// stillRunning re-reads the workspace (p.mu held) and reports whether it is
// still running, refreshing w. A failed read is not running: boot's
// follow-ups act only on what they can confirm.
func (p *Provisioner) stillRunning(ctx context.Context, w *workspace.Workspace) bool {
	cur, err := p.Workspaces.Get(ctx, w.ID)
	if err != nil || cur.State != workspace.Running {
		return false
	}
	*w = cur
	return true
}

// Park reasons: why boot records a running workspace's session server as
// degraded instead of starting it (ParkSupervisor). The server maps each to
// the supervisor's reason code of the same name.
const (
	// ParkStaleBrokerMount: the container has the broker socket mounted as a
	// file (container.LegacyBrokerMount); only a rebuild fixes it.
	ParkStaleBrokerMount = "stale_broker_mount"
	// ParkContainerPaused: the container is paused (PausedAtBoot).
	ParkContainerPaused = "container_paused"
)

// ContainerPausedSentence is what a workspace whose container boot found
// paused says, in place of its session server's state.
const ContainerPausedSentence = "This workspace's container was paused when Drydock started, " +
	"so Drydock left its GitHub access and its session server off. " +
	"Stop the workspace and start it again, or rebuild it, to restore both."

// Paused is the set of workspaces whose container is paused, by workspace
// id: PausedAtBoot's answer, which ReopenSockets and ResumeSupervisors share.
type Paused map[string]bool

// PausedAtBoot lists, in one docker listing for every workspace, the
// workspaces whose container is paused, for boot's follow-ups, which leave
// each as it is: no socket, and a session server parked as container_paused
// rather than started. A paused running workspace is the operator's brake,
// and boot can meet one after a stop cut off by shutdown — its re-pause
// done, its reopen refused — or after the operator paused it by hand.
// Either way access follows Drydock's state (§9.1), and handing the
// container a socket or a server would undo what the pause is for; the card
// says so, with the fix (a stop and a start, or a rebuild, gives both back).
// A failed listing is an empty set, so boot acts as before: Docker answered
// reconciliation's listing a moment ago, and a hiccup here should not leave
// every workspace without access.
func (p *Provisioner) PausedAtBoot(ctx context.Context) Paused {
	found, err := p.Containers.List(ctx)
	if err != nil {
		p.logf("drydock: listing containers to find paused ones: %v", err)
		return nil
	}
	out := Paused{}
	for _, f := range found {
		if f.Status == "paused" && f.WorkspaceID != "" {
			out[f.WorkspaceID] = true
		}
	}
	return out
}

// ReopenSockets opens the broker socket of every running workspace with no
// job in flight, after a restart: after reconciliation, so the set is the one
// Docker confirmed. A stopped workspace has no container to mount it into,
// and stop closed it (§9.1: access follows Drydock's state); start opens it
// again at step 5. A workspace mid-provision is this process's own run, whose
// step 5 opens it; a deleting one is having its socket removed; one whose
// container is paused is left without (PausedAtBoot). Each is decided and
// opened under the lock every job starts under, from the row read again
// there — boot runs beside serving, and a stop that finished after the list
// was read has closed the socket this would otherwise open again.
func (p *Provisioner) ReopenSockets(ctx context.Context, paused Paused) error {
	if p.Broker == nil {
		return nil
	}
	all, err := p.Workspaces.List(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, w := range all {
		if w.State != workspace.Running {
			continue
		}
		if paused[w.ID] {
			p.logf("drydock: workspace %s: its container is paused; not opening its GitHub access", w.ID)
			continue
		}
		p.mu.Lock()
		if p.active[w.ID] == nil && !p.stopping() && p.stillRunning(ctx, &w) {
			if err := p.Broker.Open(ctx, w.ID); err != nil {
				errs = append(errs, err)
			}
		}
		p.mu.Unlock()
	}
	return errors.Join(errs...)
}

// ResumeSupervisors is boot adoption's half of §6's first reconciliation row
// ("Adopt. Restart the supervisor"): every running workspace with no job in
// flight gets its session server started — which first stops the one an
// earlier Drydock left serving in the container, SIGTERM first, so its
// sessions reconnect to the new one. Run after reconciliation, so the set is
// the one Docker confirmed; nothing stopped is started. One whose container
// is paused is parked instead (ParkContainerPaused, ContainerPausedSentence),
// so its card says why it has no session and no access rather than showing
// the state the last process left.
func (p *Provisioner) ResumeSupervisors(ctx context.Context, paused Paused) error {
	if p.StartSupervisor == nil {
		return nil
	}
	all, err := p.Workspaces.List(ctx)
	if err != nil {
		return err
	}
	var errs []error
	for _, w := range all {
		if w.State != workspace.Running {
			continue
		}
		// A container an earlier Drydock made with the broker socket
		// mounted as a file has had no broker since this restart, and a
		// server started in it would fail its secrets prelude on every
		// launch. Say so, once, with the fix — never a restart loop — and
		// leave whatever is running there alone. A failed look starts it as
		// before: the check is a courtesy, not a gate.
		legacy := false
		if !paused[w.ID] && p.ParkSupervisor != nil && p.Broker != nil {
			var lerr error
			if legacy, lerr = p.Containers.LegacyBrokerMount(ctx, w.ID); lerr != nil {
				p.logf("drydock: workspace %s: inspecting its container's mounts: %v", w.ID, lerr)
			}
		}
		p.mu.Lock()
		busy := p.active[w.ID] != nil || p.stopping()
		if !busy {
			// Read again under the lock: the list is from before, and a
			// stop asked since may have finished, leaving nothing in flight
			// and a stopped row.
			busy = !p.stillRunning(ctx, &w)
		}
		var serr error
		switch {
		case busy:
		case paused[w.ID]:
			p.logf("drydock: workspace %s: its container is paused; not starting its session server", w.ID)
			if p.ParkSupervisor != nil {
				serr = p.ParkSupervisor(ctx, w, ParkContainerPaused, ContainerPausedSentence)
			}
		case legacy:
			p.logf("drydock: workspace %s: %v; not starting its session server", w.ID, errLegacyMount)
			serr = p.ParkSupervisor(ctx, w, ParkStaleBrokerMount, LegacyMountSentence)
		default:
			serr = p.StartSupervisor(ctx, w)
		}
		p.mu.Unlock()
		if serr != nil {
			errs = append(errs, serr)
		}
	}
	return errors.Join(errs...)
}
