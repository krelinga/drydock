package wsclaude

import (
	"context"
	"crypto/rand"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/container"
	"github.com/krelinga/drydock/internal/events"
	"github.com/krelinga/drydock/internal/life"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/workspace"
)

// sessionFakes is a devcontainer that records its argv (exit from
// dir/dc-exit; a sign-in probe's from dir/probe-exit) and a docker whose ps lists one container and whose exec
// answers the observation from dir/obs and End from dir/end-exit; every call
// is a line of dir/calls.
func sessionFakes(t *testing.T) (subproc.Runner, string) {
	t.Helper()
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	dc := "#!/bin/sh\necho \"devcontainer $*\" >> '" + calls + "'\n" +
		// drydock signin --probe answers dir/probe-exit (0 if none), or
		// hangs while dir/probe-hang exists.
		"case \"$*\" in *' -- drydock signin --probe') [ -e '" + dir + "/probe-hang' ] && exec sleep 30\n" +
		"  exit \"$(cat '" + dir + "/probe-exit' 2>/dev/null || echo 0)\" ;; esac\n[ -e '" + dir + "/dc-exit' ] && exit \"$(cat '" + dir + "/dc-exit')\"\nexit 0\n"
	dk := "#!/bin/sh\ncase \"$1\" in\nps) echo 2d6aa4580d9140d295314c8214f67e4a4f4429cf53ac2324379b6d8ff595f7e3 ;;\n" +
		"exec) case \"$*\" in\n" +
		"  *list-panes*) echo \"docker end $*\" >> '" + calls + "'; exit \"$(cat '" + dir + "/end-exit' 2>/dev/null || echo 0)\" ;;\n" +
		// dir/hold makes the next observation read now, then wait for
		// dir/release before answering what it read.
		"  *has-session*) echo \"docker observe\" >> '" + calls + "'; o=$(cat '" + dir + "/obs' 2>/dev/null || echo tmux=down)\n" +
		"    if rm '" + dir + "/hold' 2>/dev/null; then touch '" + dir + "/holding'; while [ ! -e '" + dir + "/release' ]; do sleep 0.02; done; fi\n" +
		"    printf '%s\\n' \"$o\" ;;\n" +
		"  esac ;;\n*) exit 64 ;;\nesac\n"
	for name, body := range map[string]string{"devcontainer": dc, "docker": dk} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return subproc.Exec{Resolver: subproc.FixedResolver{"devcontainer": filepath.Join(dir, "devcontainer"), "docker": filepath.Join(dir, "docker")}}, dir
}

func newSessions(t *testing.T, f *fixture) (*Sessions, string) {
	run, dir := sessionFakes(t)
	return &Sessions{Workspaces: f.ws, Clock: f.clock, Random: rand.Reader,
		Containers: &container.Manager{Run: run, LabelPrefix: "drydock.test.wss", ClaudeUID: 1000},
		Spec: func(ctx context.Context, id string) (container.SessionSpec, error) {
			return container.SessionSpec{WorkspaceID: id, Folder: "/srv/drydock/ws/" + id + "/alpha",
				RemoteEnv: map[string]string{"DRYDOCK_REPO": "krelinga/alpha", "DRYDOCK_WORKSPACE": id}}, nil
		}}, dir
}

func read(p string) string { b, _ := os.ReadFile(p); return string(b) }

var uuidPattern = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// TestSessionPresses: New stores a fresh lowercase uuid and starts the
// wrapper by argv alone — `tmux new-session -d -s drydock -- drydock-session
// <uuid> alpha`, no shell, no -e — then reads the session and announces it;
// Restart ends it and starts the same uuid again; End ends it. The gate:
// New and Restart only once signed in, New never beside a live session,
// Restart only with a uuid to resume — each refusal beside the press it
// allows. A failed start says why on the card and fails its job.
func TestSessionPresses(t *testing.T) {
	f := newFixture(t)
	id := f.workspace(t, 1, workspace.Running)
	s, dir := newSessions(t, f)
	ctx := context.Background()
	calls := filepath.Join(dir, "calls")

	for _, k := range []string{JobSessionNew, JobSessionRestart} {
		if err := s.Allowed(ctx, id, k); !errors.Is(err, ErrNotSignedIn) {
			t.Errorf("%s before a sign-in: %v", k, err)
		}
	}
	if err := s.Allowed(ctx, id, JobSessionEnd); err != nil {
		t.Errorf("End is always allowed: %v", err)
	}
	f.ws.SetClaudeSignIn(ctx, id, "signed_in", f.clock.Now(), false)
	if err := s.Allowed(ctx, id, JobSessionRestart); !errors.Is(err, ErrNoSession) {
		t.Errorf("Restart before any New: %v", err)
	}
	if err := s.Allowed(ctx, id, JobSessionNew); err != nil {
		t.Fatalf("control: New, signed in: %v", err)
	}

	os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=up\nstate=running\nversion=2.1.400 (Claude Code)\nwhich=fallback 2.1.289 /usr/local/drydock/claude/2.1.289/claude (no version in the volume yet)\n"), 0o600)
	if err := s.New(ctx, id); err != nil {
		t.Fatal(err)
	}
	sid, _ := f.ws.ClaudeSessionID(ctx, id)
	if !uuidPattern.MatchString(sid) {
		t.Fatalf("session id %q", sid)
	}
	want := "-- tmux new-session -d -s drydock -- drydock-session " + sid + " alpha"
	got := strings.Split(strings.TrimSpace(read(calls)), "\n")
	if len(got) < 1 || !strings.HasPrefix(got[0], "devcontainer exec ") || !strings.HasSuffix(got[0], want) ||
		!strings.Contains(got[0], "--id-label drydock.test.wss.workspace="+id) || strings.Contains(got[0], " -e ") {
		t.Fatalf("calls %q; want a devcontainer exec ending %q", got, want)
	}
	v, _ := f.ws.View(ctx, id)
	c := v.Claude
	if deref(c.Session) != "running" || deref(c.Version) != "2.1.400 (Claude Code)" || !c.VersionFallback ||
		c.SessionStartedAt == nil || c.SessionDetail != nil {
		t.Errorf("after New: %+v", c)
	}
	if err := s.Allowed(ctx, id, JobSessionNew); !errors.Is(err, ErrSessionRunning) {
		t.Errorf("New beside a live session: %v", err)
	}

	f.clock.Advance(time.Minute)
	if err := s.Restart(ctx, id); err != nil {
		t.Fatal(err)
	}
	got = strings.Split(strings.TrimSpace(read(calls)), "\n")
	var ends, starts int
	for _, l := range got {
		if strings.HasPrefix(l, "docker end ") {
			ends++
		}
		if strings.HasSuffix(l, want) {
			starts++
		}
	}
	if ends != 1 || starts != 2 {
		t.Errorf("after Restart: %d ends, %d starts of the same uuid: %q", ends, starts, got)
	}
	if v, _ := f.ws.View(ctx, id); !v.Claude.SessionStartedAt.Equal(f.clock.Now()) {
		t.Errorf("Restart did not move the start: %+v", v.Claude)
	}

	os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=down\n"), 0o600)
	if err := s.End(ctx, id); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.ws.View(ctx, id); deref(v.Claude.Session) != "none" {
		t.Errorf("after End: %+v", v.Claude)
	}

	os.WriteFile(filepath.Join(dir, "dc-exit"), []byte("1"), 0o600)
	if err := s.New(ctx, id); err == nil {
		t.Error("a start that failed reported none")
	}
	if v, _ := f.ws.View(ctx, id); !strings.Contains(deref(v.Claude.SessionDetail), "could not start the session") {
		t.Errorf("the card does not say why: %+v", v.Claude)
	}
	os.Remove(filepath.Join(dir, "dc-exit"))
	os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=up\nstate=running\n"), 0o600)
	if err := s.New(ctx, id); err != nil {
		t.Fatal(err)
	}
	if v, _ := f.ws.View(ctx, id); v.Claude.SessionDetail != nil {
		t.Errorf("control: a start that worked left the detail %q", deref(v.Claude.SessionDetail))
	}
}

// TestTheSessionIsObservedEveryFifteenSeconds: unasked, every running
// workspace's session is read each ObserveInterval and recorded only when
// it changed, marked periodic (out of the activity feed); a stopped one is
// never read. The control for "only when changed" is the round after the
// state moves, which records it.
func TestTheSessionIsObservedEveryFifteenSeconds(t *testing.T) {
	f := newFixture(t)
	id := f.workspace(t, 1, workspace.Running)
	f.workspace(t, 2, workspace.Stopped)
	s, dir := newSessions(t, f)
	os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=up\nstate=running\n"), 0o600)
	startSessions(t, s)
	round := func() {
		t.Helper()
		n := strings.Count(read(filepath.Join(dir, "calls")), "docker observe")
		waitFor(t, "the interval to be armed", func() bool { return f.clock.WaitingFor(ObserveInterval) > 0 })
		f.clock.Advance(ObserveInterval)
		waitFor(t, "a round", func() bool { return strings.Count(read(filepath.Join(dir, "calls")), "docker observe") > n })
		waitFor(t, "the round to end", func() bool { return f.clock.WaitingFor(ObserveInterval) > 0 })
	}
	round()
	round()
	if got := f.kinds(t, id); !slices.Equal(got, []string{"workspace.claude/periodic"}) {
		t.Errorf("two rounds of one state: %v; want one periodic event", got)
	}
	if n := strings.Count(read(filepath.Join(dir, "calls")), "docker observe"); n != 2 {
		t.Errorf("%d observations in two rounds of one running workspace", n)
	}
	os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=up\nstate=parked\n"), 0o600)
	round()
	if got := f.kinds(t, id); len(got) != 2 {
		t.Errorf("control: the parked round wrote %v", got)
	}
	if v, _ := f.ws.View(context.Background(), id); deref(v.Claude.Session) != "parked" {
		t.Errorf("view %+v", v.Claude)
	}
}

func startSessions(t *testing.T, s *Sessions) {
	t.Helper()
	g := life.NewGroup(context.Background())
	if err := s.Start(g); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Wait(nil) })
}

// TestAnObservationNeverUndoesAPress: a round that read the session before a
// press settled — tmux down, just before New started it — is dropped, so the
// press's own reading (running) stands; the next round, begun after it,
// records again (the control: a round that changes the state is written).
// Without the drop the stale round writes none over New's running.
func TestAnObservationNeverUndoesAPress(t *testing.T) {
	f := newFixture(t)
	id := f.workspace(t, 1, workspace.Running)
	s, dir := newSessions(t, f)
	ctx := context.Background()
	f.ws.SetClaudeSignIn(ctx, id, "signed_in", f.clock.Now(), false)
	startSessions(t, s)
	os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=down\n"), 0o600)
	os.WriteFile(filepath.Join(dir, "hold"), nil, 0o600)
	waitFor(t, "the interval to be armed", func() bool { return f.clock.WaitingFor(ObserveInterval) > 0 })
	f.clock.Advance(ObserveInterval)
	waitFor(t, "the round to read tmux down", func() bool { _, err := os.Stat(filepath.Join(dir, "holding")); return err == nil })

	os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=up\nstate=running\n"), 0o600)
	if err := s.New(ctx, id); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "release"), nil, 0o600)
	waitFor(t, "the stale round to end", func() bool { return f.clock.WaitingFor(ObserveInterval) > 0 })
	if v, _ := f.ws.View(ctx, id); deref(v.Claude.Session) != "running" {
		t.Fatalf("a round begun before New wrote %q over its running", deref(v.Claude.Session))
	}
	os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=up\nstate=parked\n"), 0o600)
	f.clock.Advance(ObserveInterval)
	waitFor(t, "control: the next round's write", func() bool {
		v, _ := f.ws.View(ctx, id)
		return deref(v.Claude.Session) == "parked"
	})
}

// TestAStopRecordsTheSessionEnded: EndForStop writes `none` without reading
// the session — so the stopped card shows no live session and no secrets
// mark, and the next start's New is allowed — and an observation begun
// before it never writes `running` back. The control is the state before
// the stop, which refuses New beside the running session.
func TestAStopRecordsTheSessionEnded(t *testing.T) {
	f := newFixture(t)
	id := f.workspace(t, 1, workspace.Running)
	s, dir := newSessions(t, f)
	ctx := context.Background()
	f.ws.SetClaudeSignIn(ctx, id, "signed_in", f.clock.Now(), false)
	os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=up\nstate=running\n"), 0o600)
	if err := s.New(ctx, id); err != nil {
		t.Fatal(err)
	}
	if err := s.Allowed(ctx, id, JobSessionNew); !errors.Is(err, ErrSessionRunning) {
		t.Fatalf("control: New beside the running session: %v", err)
	}
	startSessions(t, s)
	os.WriteFile(filepath.Join(dir, "hold"), nil, 0o600)
	waitFor(t, "the interval to be armed", func() bool { return f.clock.WaitingFor(ObserveInterval) > 0 })
	f.clock.Advance(ObserveInterval)
	waitFor(t, "the round to read running", func() bool { _, err := os.Stat(filepath.Join(dir, "holding")); return err == nil })

	s.EndForStop(ctx, id)
	if v, _ := f.ws.View(ctx, id); deref(v.Claude.Session) != "none" {
		t.Fatalf("after a stop the row says %q", deref(v.Claude.Session))
	}
	os.WriteFile(filepath.Join(dir, "release"), nil, 0o600)
	waitFor(t, "the straddling round to end", func() bool { return f.clock.WaitingFor(ObserveInterval) > 0 })
	if v, _ := f.ws.View(ctx, id); deref(v.Claude.Session) != "none" {
		t.Fatalf("a round begun before the stop wrote %q back", deref(v.Claude.Session))
	}
	if err := s.Allowed(ctx, id, JobSessionNew); err != nil {
		t.Errorf("New after the stop: %v", err)
	}
}

// TestTheSessionNameIsTheCloneFolders: the name the wrapper passes to
// `claude --remote-control` is the clone's folder name, which never starts
// with `-` (so it cannot read as an option), whatever the repository is
// called; anything else is a constant.
func TestTheSessionNameIsTheCloneFolders(t *testing.T) {
	for folder, want := range map[string]string{
		"/srv/drydock/ws/X/alpha":  "alpha",
		"/srv/drydock/ws/X/github": "github",
		"/srv/drydock/ws/X/-x":     "workspace",
		"/srv/drydock/ws/X/.x":     "workspace",
		"/":                        "workspace",
	} {
		spec := container.SessionSpec{Folder: folder, RemoteEnv: map[string]string{"DRYDOCK_REPO": "o/-rf"}}
		if got := sessionName(spec); got != want {
			t.Errorf("%s: %q, want %q", folder, got, want)
		}
	}
}

// doorStandIn is the provisioner's door as AfterSignIn sees it: the gate,
// then the body, inline, recording each job's kind and source. (Provision's
// own tests hold the real door: the gate under its lock, one job at a time.)
type doorStandIn struct {
	kinds, sources []string
}

func (d *doorStandIn) SessionJobFrom(ctx context.Context, id, kind, source string, allowed func(context.Context, string) error,
	body func(context.Context, string) error) error {
	if err := allowed(ctx, id); err != nil {
		return err
	}
	d.kinds, d.sources = append(d.kinds, kind), append(d.sources, source)
	return body(ctx, id)
}

// TestTheSessionStartsAfterSignIn (decision 19): AfterSignIn is New session
// through the door — the New press's kind and gate, marked after_sign_in —
// and its first act announces the start (the view's session_starting, on an
// event marked after_sign_in), then New's own start and settling write,
// which carries no mark. The gate's refusals start nothing: a session
// already running is never started twice, and a workspace not signed in
// (no_organization included) gets none.
func TestTheSessionStartsAfterSignIn(t *testing.T) {
	f := newFixture(t)
	id := f.workspace(t, 1, workspace.Running)
	s, dir := newSessions(t, f)
	ctx := context.Background()
	calls := filepath.Join(dir, "calls")
	door := &doorStandIn{}
	starts := func() int { return strings.Count(read(calls), "-- tmux new-session -d -s drydock -- drydock-session ") }

	for _, state := range []string{"no_organization", "signed_out"} {
		f.ws.SetClaudeSignIn(ctx, id, state, f.clock.Now(), false)
		if err := s.AfterSignIn(ctx, door, id, runMark(t, f, id)); !errors.Is(err, ErrNotSignedIn) || starts() != 0 || len(door.kinds) != 0 {
			t.Fatalf("%s: %v, %d starts", state, err, starts())
		}
	}

	f.ws.SetClaudeSignIn(ctx, id, "signed_in", f.clock.Now(), false)
	// A view read while the start runs (when it reads the workspace's
	// spec, before tmux) says it is starting: a card loaded then shows it.
	// The first read is the gate's probe, before the announcement, which
	// is not yet made (signin-without-tmux design: the probe precedes
	// writeHow).
	spec := s.Spec
	var during []bool
	s.Spec = func(ctx context.Context, id string) (container.SessionSpec, error) {
		v, _ := f.ws.View(ctx, id)
		during = append(during, v.Claude.SessionStarting)
		return spec(ctx, id)
	}
	mark, _ := f.log.Latest(ctx)
	os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=up\nstate=running\n"), 0o600)
	if err := s.AfterSignIn(ctx, door, id, runMark(t, f, id)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(during, []bool{false, true}) {
		t.Errorf("the view at the probe, then during the start: %v, want not yet, then starting", during)
	}
	if !slices.Equal(door.kinds, []string{JobSessionNew}) || !slices.Equal(door.sources, []string{events.SourceAfterSignIn}) || starts() != 1 {
		t.Fatalf("jobs %v from %v, %d starts; want one session_new after_sign_in, started", door.kinds, door.sources, starts())
	}
	evs, _ := f.log.ForWorkspace(ctx, id, 10)
	var after []events.Event
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].ID > mark {
			after = append(after, evs[i])
		}
	}
	if len(after) != 2 || !strings.Contains(string(after[0].Data), `"session_starting":true`) ||
		!strings.Contains(string(after[0].Data), `"source":"after_sign_in"`) ||
		strings.Contains(string(after[1].Data), `session_starting`) || !strings.Contains(string(after[1].Data), `"session":"running"`) {
		t.Fatalf("events after the sign-in: %+v", after)
	}
	if v, _ := f.ws.View(ctx, id); v.Claude.SessionStarting || deref(v.Claude.Session) != "running" {
		t.Errorf("the view after the start: %+v", v.Claude)
	}

	// A second sign-in's check: the session is running, so none is started.
	if err := s.AfterSignIn(ctx, door, id, runMark(t, f, id)); !errors.Is(err, ErrSessionRunning) || starts() != 1 || len(door.kinds) != 1 {
		t.Errorf("beside a running session: %v, %d starts", err, starts())
	}

	// A start cut off before it could write its own end (the job's context
	// cancelled mid-start, as a delete or shutdown does): the mark is ended
	// all the same, announced, so no card shows a start that is over.
	other := f.workspace(t, 2, workspace.Running)
	f.ws.SetClaudeSignIn(ctx, other, "signed_in", f.clock.Now(), false)
	cut, cancel := context.WithCancel(ctx)
	s.Spec = func(ctx context.Context, id string) (container.SessionSpec, error) {
		cancel()
		return container.SessionSpec{}, ctx.Err()
	}
	if err := s.AfterSignIn(cut, door, other, runMark(t, f, other)); err == nil {
		t.Fatal("a start cut off reported none")
	}
	v, _ := f.ws.View(ctx, other)
	evs, _ = f.log.ForWorkspace(ctx, other, 1)
	if v.Claude.SessionStarting || len(evs) != 1 || strings.Contains(string(evs[0].Data), "session_starting") {
		t.Errorf("after a start cut off: %+v; last event %+v", v.Claude, evs)
	}
}

// runMark is the workspace's current run mark.
func runMark(t *testing.T, f *fixture, id string) int64 {
	t.Helper()
	m, err := f.ws.RunMark(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// TestNoSessionStartsAfterAStopAndStartBehindTheCheck (decision 10 within
// 19): the check after a Sign in is answered by the next run that begins,
// which can be minutes later; the workspace may meanwhile have been stopped
// and started again, or rebuilt, and is running when the check reads it.
// Here the check is held while the workspace stops and starts, then answers
// signed in: no session is started, the run having moved since the sign-in
// ended (ErrRunChanged). The control is the same ask, held, with no move
// in between, which starts one; and a rebuild's moves (building, running)
// refuse it as a stop and start do.
func TestNoSessionStartsAfterAStopAndStartBehindTheCheck(t *testing.T) {
	for _, c := range []struct {
		name  string
		moves []workspace.State
		start bool
	}{
		{"no move", nil, true},
		{"stop and start", []workspace.State{workspace.Stopped, workspace.Building, workspace.Running}, false},
		{"rebuild", []workspace.State{workspace.Building, workspace.Running}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			id := f.workspace(t, 1, workspace.Running)
			ctx := context.Background()
			f.ws.SetClaudeSignIn(ctx, id, "signed_out", f.clock.Now(), false)
			s, dir := newSessions(t, f)
			os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=up\nstate=running\n"), 0o600)
			door := &doorStandIn{}
			var mu sync.Mutex
			var results []error
			held, release := make(chan struct{}), make(chan struct{})
			x := &fakeExec{answers: map[string]string{id: signedIn}, during: func(string) {
				close(held)
				<-release // the slow check: the moves happen while it is out
			}}
			ch := &Checker{Workspaces: f.ws, Clock: f.clock, Exec: x.exec, Events: f.log,
				AfterSignIn: func(ctx context.Context, id string, mark int64) {
					err := s.AfterSignIn(ctx, door, id, mark)
					mu.Lock()
					results = append(results, err)
					mu.Unlock()
				}}
			start(t, ch)

			// The sign-in ends: its run's mark is read then, as the server does.
			if err := ch.CheckAfterSignIn(id, runMark(t, f, id)); err != nil {
				t.Fatal(err)
			}
			<-held
			for _, to := range c.moves {
				if _, err := f.ws.Move(ctx, id, to, ""); err != nil {
					t.Fatalf("move to %s: %v", to, err)
				}
			}
			close(release)
			waitFor(t, "the start's verdict", func() bool { mu.Lock(); defer mu.Unlock(); return len(results) == 1 })
			mu.Lock()
			err := results[0]
			mu.Unlock()
			if v, _ := f.ws.Get(ctx, id); v.State != workspace.Running {
				t.Fatalf("setup: the workspace is %s, want running again", v.State)
			}
			started := strings.Count(read(filepath.Join(dir, "calls")), "drydock-session ")
			if c.start && (err != nil || started != 1 || len(door.kinds) != 1) {
				t.Fatalf("control: %v, %d starts", err, started)
			}
			if !c.start && (!errors.Is(err, ErrRunChanged) || started != 0 || len(door.kinds) != 0) {
				t.Fatalf("after the run moved: %v, %d starts, jobs %v", err, started, door.kinds)
			}
		})
	}
}

// TestFromObservation: the container's bytes are its own card's only, and
// nothing out of shape is kept: an unknown word reads as unknown, a long or
// unprintable version as none; with tmux down the session is none whatever
// the stale state file says.
func TestFromObservation(t *testing.T) {
	for _, c := range []struct {
		o       container.SessionObservation
		session string
		version string
		fb      bool
	}{
		{container.SessionObservation{Up: true, State: "running", Version: "2.1.400 (Claude Code)", Which: "volume 2.1.400 /x"}, "running", "2.1.400 (Claude Code)", false},
		{container.SessionObservation{Up: true, State: "parked", Version: "2.1.289 (Claude Code)", Which: "fallback 2.1.289 /p (why)"}, "parked", "2.1.289 (Claude Code)", true},
		{container.SessionObservation{Up: false, State: "running"}, "none", "", false},
		{container.SessionObservation{Up: true, State: "ended"}, "unknown", "", false},
		{container.SessionObservation{Up: true, State: "running", Version: "x\x1b[31m"}, "running", "", false},
		{container.SessionObservation{Up: true, State: "running", Version: strings.Repeat("v", 200)}, "running", "", false},
	} {
		u := fromObservation(c.o)
		if deref(u.Session) != c.session || deref(u.Version) != c.version || (u.VersionFallback != nil && *u.VersionFallback) != c.fb {
			t.Errorf("%+v: session %q version %q fallback %v", c.o, deref(u.Session), deref(u.Version), u.VersionFallback)
		}
	}
}
