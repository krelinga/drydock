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
// 409s) and passes nil. A body that returns workspace.ErrJobWithheld
// (wrapped) did nothing by choice: its end is withheld, and it is not logged.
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
			// A withheld job did nothing by choice (its end says
			// withheld): not a line for the journal.
			if !errors.Is(err, workspace.ErrJobWithheld) {
				p.logf("drydock: workspace %s: %s: %v", id, kind, err)
			}
			return err
		}
		return nil
	})
	return nil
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

// Paused is the set of workspaces whose container is paused, by workspace
// id: PausedAtBoot's answer, which ReopenSockets and ResumeClaude share.
type Paused map[string]bool

// PausedAtBoot lists, in one docker listing for every workspace, the
// workspaces whose container is paused, for boot's follow-ups, which leave
// each as it is: no socket, and no Claude Code check or session watch. A
// paused running workspace is the operator's brake, and boot can meet one
// after a stop cut off by shutdown — its re-pause done, its reopen refused —
// or after the operator paused it by hand. Either way access follows
// Drydock's state (§9.1), and handing the container a socket would undo what
// the pause is for; a stop and a start, or a rebuild, gives it back.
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

// ResumeClaude is boot adoption's half of §6's first reconciliation row:
// every running workspace with no job in flight has its Claude Code side
// started again (StartClaude: its sign-in check and session watch). Run
// after reconciliation, so the set is the one Docker confirmed; nothing
// stopped is started. One whose container is paused is skipped and logged
// (PausedAtBoot): Docker will not exec into it.
func (p *Provisioner) ResumeClaude(ctx context.Context, paused Paused) error {
	if p.StartClaude == nil {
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
			p.logf("drydock: workspace %s: its container is paused; not starting its Claude Code check", w.ID)
			continue
		}
		p.mu.Lock()
		// Read again under the lock: the list is from before, and a stop
		// asked since may have finished, leaving nothing in flight and a
		// stopped row.
		if p.active[w.ID] == nil && !p.stopping() && p.stillRunning(ctx, &w) {
			if err := p.StartClaude(ctx, w); err != nil {
				errs = append(errs, err)
			}
		}
		p.mu.Unlock()
	}
	return errors.Join(errs...)
}
