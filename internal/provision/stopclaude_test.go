package provision

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/krelinga/drydock/internal/events"
	"github.com/krelinga/drydock/internal/workspace"
)

// A Claude Code stop that fails ends every workspace action that runs it
// first in that action's own settling event, so no button waits on anything
// but its own action: a stop fails at its session_server sub-step and
// annotates the running row, with Stop again the button; a delete sticks
// there and annotates the deleting row, with Delete again; a rebuild says it
// in the log and carries on, since replacing the container ends the
// session. The control is each action asked again once the fault is gone,
// which finishes.
func TestAClaudeStopThatFailsSettlesEachAction(t *testing.T) {
	ctx := context.Background()
	e := lifecycleEnv(t)
	const said = "Drydock could not end the workspace's Claude Code session."
	var failing atomic.Bool
	var calls atomic.Int32
	e.p.StopClaude = func(context.Context, workspace.Workspace) error {
		calls.Add(1)
		if failing.Load() {
			return workspace.Public(said, errors.New("docker exec: Cannot connect to the Docker daemon"))
		}
		return nil
	}
	v := e.running(t, alpha)
	failing.Store(true)

	// Stop.
	if err := e.p.Stop(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	e.p.idle()
	want := StopFailedDetail(said)
	got := e.view(t, v.ID)
	if got.State != workspace.Running || deref(got.StateDetail) != want {
		t.Errorf("after a failed stop: %s (%q), want running (%q)", got.State, deref(got.StateDetail), want)
	}
	if la := got.LastAction; la == nil || la.Action != ActStop || la.Step != SubSessionServer || la.Status != "failed" {
		t.Errorf("last_action %+v", la)
	}
	if s := e.states(t, v.ID); s[len(s)-1] != "running|"+want {
		t.Errorf("the stop was not settled by its annotation: %v", s)
	}

	// Rebuild: the session's end fails, the rebuild does not.
	before := calls.Load()
	if err := e.p.Rebuild(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	e.p.idle()
	if calls.Load() == before {
		t.Error("the rebuild did not try to end the Claude Code session first")
	}
	if r := e.view(t, v.ID); r.State != workspace.Running || r.StateDetail != nil {
		t.Errorf("after a rebuild whose session would not end: %s (%q)", r.State, deref(r.StateDetail))
	}

	// Delete: stuck at the session, annotated, and resumable.
	if err := e.p.Delete(ctx, v.ID, "krelinga/alpha"); err != nil {
		t.Fatal(err)
	}
	e.p.idle()
	d := e.view(t, v.ID)
	if d.State != workspace.Deleting || !strings.Contains(deref(d.StateDetail), said) {
		t.Errorf("after a failed delete: %s (%q)", d.State, deref(d.StateDetail))
	}
	if la := d.LastAction; la == nil || la.Action != ActDelete || la.Step != SubSessionServer || la.Status != "failed" {
		t.Errorf("last_action %+v", la)
	}

	// Control: the session ends, and the delete asked again finishes.
	failing.Store(false)
	if err := e.p.Delete(ctx, v.ID, "krelinga/alpha"); err != nil {
		t.Fatal(err)
	}
	e.p.idle()
	if _, err := e.p.Workspaces.Get(ctx, v.ID); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("control: the resumed delete left the workspace: %v", err)
	}
}

// setStatus sets every container of the workspace to status in the fake
// docker's world.
func (e *env) setStatus(t *testing.T, ws, status string) {
	t.Helper()
	p := filepath.Join(e.cli.dir, "containers")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	for i, l := range lines {
		if f := strings.Fields(l); len(f) >= 3 && f[1] == ws {
			f[2] = status
			lines[i] = strings.Join(f, " ")
		}
	}
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A rebuild of a paused container unpauses it before ending the Claude Code
// session, whose End is a docker exec that Docker refuses into a paused
// container — and closes the workspace's GitHub access first, so what runs
// in the unpaused window gets no new token. Step 5 reopens it. The control is
// a container that is not paused: no unpause, and the session ended with
// access still open.
func TestARebuildUnpausesAPausedContainerToEndTheSession(t *testing.T) {
	for _, paused := range []bool{false, true} {
		t.Run(fmt.Sprintf("paused=%v", paused), func(t *testing.T) {
			ctx := context.Background()
			e := lifecycleEnv(t)
			v := e.running(t, alpha)
			var stopped int
			openAtStop := false
			e.p.StopClaude = func(_ context.Context, w workspace.Workspace) error {
				for _, st := range e.containers(t, w.ID) {
					if st == "paused" {
						return errors.New("docker exec: the container is paused")
					}
				}
				openAtStop = e.broker.isOpen(w.ID)
				stopped++
				return nil
			}
			if paused {
				e.setStatus(t, v.ID, "paused")
			}
			if err := e.p.Rebuild(ctx, v.ID); err != nil {
				t.Fatal(err)
			}
			e.p.idle()

			if stopped != 1 {
				t.Errorf("the session was ended in a running container %d times, want once", stopped)
			}
			if want := !paused; openAtStop != want {
				t.Errorf("GitHub access open while the session was ended: %v, want %v", openAtStop, want)
			}
			if paused && e.kinds(t, v.ID, string(events.KindContainerUnpaused)) == 0 {
				t.Errorf("no %s event: the unpause is not in the workspace's feed", events.KindContainerUnpaused)
			}
			unpauses := 0
			for _, a := range e.cli.callsTo(t, "docker") {
				if len(a) > 1 && a[1] == "unpause" {
					unpauses++
				}
			}
			if want := map[bool]int{false: 0, true: 1}[paused]; unpauses != want {
				t.Errorf("%d unpauses, want %d", unpauses, want)
			}
			if s := e.view(t, v.ID); s.State != workspace.Running {
				t.Errorf("after the rebuild: %s", s.State)
			}
			if !e.broker.isOpen(v.ID) {
				t.Error("the rebuilt workspace's GitHub access was not reopened at step 5")
			}
		})
	}
}

// A rebuild that unpaused the container and then stops short of ending it —
// its step 3 could not stop the old container — pauses it again, so the
// operator's pause is not silently undone, its access left closed; the
// re-pause comes before the job's end. A re-pause that fails says so in the
// feed: the container is running, its access closed. The control, in each
// case, is the same failure with a container that was never paused: nothing
// is paused, and nothing is said of a re-pause.
func TestARebuildThatStopsShortPausesAgain(t *testing.T) {
	for _, failPause := range []bool{false, true} {
		for _, paused := range []bool{true, false} {
			t.Run(fmt.Sprintf("failPause=%v/paused=%v", failPause, paused), func(t *testing.T) {
				ctx := context.Background()
				e := lifecycleEnv(t)
				v := e.running(t, alpha)
				e.p.StopClaude = func(ctx context.Context, w workspace.Workspace) error {
					// The session ends; the rebuild's step 3 is what fails.
					os.WriteFile(filepath.Join(e.cli.dir, "docker-fail-stop"), nil, 0o600)
					return nil
				}
				if failPause {
					os.WriteFile(filepath.Join(e.cli.dir, "docker-fail-pause"), nil, 0o600)
				}
				if paused {
					e.setStatus(t, v.ID, "paused")
				}
				if err := e.p.Rebuild(ctx, v.ID); err != nil {
					t.Fatal(err)
				}
				e.p.idle()
				// The re-pause is the job's, so the job's end comes after it.
				if all := e.allEvents(t, v.ID); all[len(all)-1].Kind != events.KindWorkspaceJob {
					last := all[len(all)-1]
					t.Errorf("the last event is %s %s, not the job's end", last.Kind, last.Data)
				}
				var status string
				for _, st := range e.containers(t, v.ID) {
					status = st
				}
				pauses := 0
				for _, a := range e.cli.callsTo(t, "docker") {
					if len(a) > 1 && a[1] == "pause" {
						pauses++
					}
				}
				repaused := e.kinds(t, v.ID, string(events.KindContainerRepaused))
				if !paused {
					if pauses != 0 || status == "paused" || repaused != 0 {
						t.Errorf("control: %d pauses, container %s, %d re-pause events", pauses, status, repaused)
					}
					return
				}
				if pauses != 1 || repaused != 1 {
					t.Errorf("%d pauses and %d re-pause events, want one of each", pauses, repaused)
				}
				if e.broker.isOpen(v.ID) {
					t.Error("after the rebuild stopped short, GitHub access is open")
				}
				want := "paused"
				if failPause {
					want = "running"
				}
				if status != want {
					t.Errorf("the container is %s after the rebuild stopped short, want %s", status, want)
				}
			})
		}
	}
}
