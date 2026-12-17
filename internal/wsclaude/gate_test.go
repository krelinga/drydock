package wsclaude

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/krelinga/drydock/internal/container"
	"github.com/krelinga/drydock/internal/workspace"
)

// gated is a signed-in running workspace for the gate's tests, with a
// Sessions over sessionFakes whose start reads a running session.
func gated(t *testing.T, f *fixture, repo int64) (string, *Sessions, string) {
	t.Helper()
	id := f.workspace(t, repo, workspace.Running)
	f.ws.SetClaudeSignIn(context.Background(), id, "signed_in", f.clock.Now(), false)
	s, dir := newSessions(t, f)
	os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=up\nstate=running\n"), 0o600)
	return id, s, dir
}

func probes(dir string) int {
	return strings.Count(read(filepath.Join(dir, "calls")), " -- drydock signin --probe\n")
}

func starts(dir string) int {
	return strings.Count(read(filepath.Join(dir, "calls")), "-- tmux new-session -d -s drydock -- drydock-session ")
}

// TestNoNewWhileASignInRuns (signin-without-tmux design, *New waits*): the
// session start after a Sign in is withheld — ErrSignInRunning, a
// workspace.ErrJobWithheld — while one of this process's sign-in relays is
// live for the workspace, or the container's drydock signin --probe answers
// 1, times out or cannot be run; nothing is started. A Feature older than
// --probe (64, 127) leaves the gate to the relay check alone. Control, same
// function: no relay and a probe answering 0 press New once.
func TestNoNewWhileASignInRuns(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	door := &doorStandIn{}

	// A live relay: withheld, whatever the probe would say.
	id, s, dir := gated(t, f, 1)
	s.SignInLive = func(w string) bool { return w == id }
	if err := s.AfterSignIn(ctx, door, id, runMark(t, f, id)); !errors.Is(err, ErrSignInRunning) ||
		!errors.Is(err, workspace.ErrJobWithheld) || starts(dir) != 0 {
		t.Errorf("a live relay: %v, %d starts", err, starts(dir))
	}
	// The relay ends, the probe answers 0: New, once (the control).
	s.SignInLive = func(string) bool { return false }
	if err := s.AfterSignIn(ctx, door, id, runMark(t, f, id)); err != nil || starts(dir) != 1 || probes(dir) != 1 {
		t.Fatalf("control: %v, %d starts, %d probes", err, starts(dir), probes(dir))
	}

	// The probe answering 1 (a sign-in held in the container, or drydock's
	// refusal): withheld.
	id, s, dir = gated(t, f, 2)
	os.WriteFile(filepath.Join(dir, "probe-exit"), []byte("1"), 0o600)
	if err := s.AfterSignIn(ctx, door, id, runMark(t, f, id)); !errors.Is(err, ErrSignInRunning) || errors.Is(err, ErrSignInUnknown) || starts(dir) != 0 || probes(dir) != 1 {
		t.Errorf("probe 1: %v, %d starts, %d probes", err, starts(dir), probes(dir))
	}

	// The probe cannot be run: withheld, and said why.
	id, s, dir = gated(t, f, 3)
	var logged []string
	var mu sync.Mutex
	s.Logf = func(f string, a ...any) { mu.Lock(); logged = append(logged, fmt.Sprintf(f, a...)); mu.Unlock() }
	spec := s.Spec
	first := true
	s.Spec = func(ctx context.Context, w string) (container.SessionSpec, error) {
		if first {
			first = false
			return container.SessionSpec{}, errors.New("no spec")
		}
		return spec(ctx, w)
	}
	if err := s.AfterSignIn(ctx, door, id, runMark(t, f, id)); !errors.Is(err, ErrSignInUnknown) || starts(dir) != 0 ||
		len(logged) != 1 || !strings.Contains(logged[0], "--probe: no spec") {
		t.Errorf("a probe that errs: %v, %d starts, logged %q", err, starts(dir), logged)
	}

	// The probe hangs: withheld once its bound passes on the injected clock.
	id, s, dir = gated(t, f, 4)
	os.WriteFile(filepath.Join(dir, "probe-hang"), nil, 0o600)
	done := make(chan error, 1)
	go func() { done <- s.AfterSignIn(ctx, door, id, runMark(t, f, id)) }()
	waitFor(t, "the probe", func() bool { return probes(dir) == 1 && f.clock.WaitingFor(DefaultTimeout) > 0 })
	f.clock.Advance(DefaultTimeout)
	if err := <-done; !errors.Is(err, ErrSignInUnknown) || starts(dir) != 0 {
		t.Errorf("a probe that hangs: %v, %d starts", err, starts(dir))
	}

	// An older Feature: 64 and 127 leave it to the relay check, which
	// passes here, so New is pressed.
	if _, err := f.db.ExecContext(ctx, `INSERT INTO repository (id, installation_id, full_name, default_branch) VALUES (6, 1, 'o/r6', 'main')`); err != nil {
		t.Fatal(err)
	}
	for i, code := range []string{"64", "127"} {
		id, s, dir := gated(t, f, int64(5+i))
		os.WriteFile(filepath.Join(dir, "probe-exit"), []byte(code), 0o600)
		if err := s.AfterSignIn(ctx, door, id, runMark(t, f, id)); err != nil || starts(dir) != 1 {
			t.Errorf("probe %s (%d): %v, %d starts", code, i, err, starts(dir))
		}
	}
}

// TestAWithheldNewAnnouncesNothing (signin-without-tmux design, *New
// waits*): the gate runs first in the job's body, before writeHow, so a
// withheld start writes no event at all — no workspace.claude carrying
// session_starting — leaves the view not starting, and logs nothing.
// Control, same function: with the probe answering 0, the probe runs, then
// the announcement, then New.
func TestAWithheldNewAnnouncesNothing(t *testing.T) {
	f := newFixture(t)
	ctx := context.Background()
	door := &doorStandIn{}
	id, s, dir := gated(t, f, 1)
	var logged []string
	s.Logf = func(f string, a ...any) { logged = append(logged, fmt.Sprintf(f, a...)) }
	var during []bool
	spec := s.Spec
	s.Spec = func(ctx context.Context, w string) (container.SessionSpec, error) {
		v, _ := f.ws.View(ctx, w)
		during = append(during, v.Claude.SessionStarting)
		return spec(ctx, w)
	}

	os.WriteFile(filepath.Join(dir, "probe-exit"), []byte("1"), 0o600)
	mark, _ := f.log.Latest(ctx)
	if err := s.AfterSignIn(ctx, door, id, runMark(t, f, id)); !errors.Is(err, ErrSignInRunning) {
		t.Fatal(err)
	}
	after, _ := f.log.Latest(ctx)
	v, _ := f.ws.View(ctx, id)
	if after != mark || v.Claude.SessionStarting || len(logged) != 0 || len(during) != 1 || during[0] {
		t.Errorf("withheld: events %d → %d, starting %v, logged %q, probe saw %v", mark, after, v.Claude.SessionStarting, logged, during)
	}

	os.Remove(filepath.Join(dir, "probe-exit"))
	during = nil
	if err := s.AfterSignIn(ctx, door, id, runMark(t, f, id)); err != nil || starts(dir) != 1 {
		t.Fatalf("control: %v, %d starts", err, starts(dir))
	}
	if len(during) != 2 || during[0] || !during[1] {
		t.Errorf("control: the view at the probe, then the start: %v; want not starting, then starting", during)
	}
	if after2, _ := f.log.Latest(ctx); after2 == after {
		t.Error("control: the start announced nothing")
	}
}
