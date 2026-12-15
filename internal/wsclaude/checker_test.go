package wsclaude

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/events"
	"github.com/krelinga/drydock/internal/life"
	"github.com/krelinga/drydock/internal/store"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/workspace"
)

type fixture struct {
	ws    *workspace.Store
	db    *store.DB
	clock *sys.FakeClock
	log   *events.Log
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	ctx := context.Background()
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "drydock.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	clock := sys.NewFakeClock(time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC))
	log := events.New(db.DB, clock)
	for id := int64(1); id <= 5; id++ {
		if _, err := db.ExecContext(ctx, `INSERT INTO repository (id, installation_id, full_name, default_branch) VALUES (?, 1, ?, 'main')`,
			id, fmt.Sprintf("o/r%d", id)); err != nil {
			t.Fatal(err)
		}
	}
	return &fixture{db: db, clock: clock, log: log,
		ws: &workspace.Store{DB: db.DB, Events: log, Env: sys.Env{Clock: clock, Random: sys.CryptoRandom{}}, Root: "/srv/drydock/ws", Cap: 10}}
}

// workspace makes a workspace in state.
func (f *fixture) workspace(t *testing.T, repo int64, state workspace.State) string {
	t.Helper()
	w, err := f.ws.Create(context.Background(), repo, "main")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.db.ExecContext(context.Background(), `UPDATE workspace SET state = ? WHERE id = ?`, string(state), w.ID); err != nil {
		t.Fatal(err)
	}
	return w.ID
}

func (f *fixture) signin(t *testing.T, id string) *workspace.ClaudeView {
	t.Helper()
	v, err := f.ws.View(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return v.Claude
}

// fakeExec answers by workspace id: out is printed, err returned; block
// waits for the context.
type fakeExec struct {
	mu      sync.Mutex
	answers map[string]string
	errs    map[string]error
	block   map[string]bool
	calls   []string
	argv    [][]string
	started chan string
	during  func(id string)
}

func (x *fakeExec) exec(ctx context.Context, id string, argv []string, stdout io.Writer) (int, error) {
	x.mu.Lock()
	x.calls = append(x.calls, id)
	x.argv = append(x.argv, argv)
	out, err, block, during := x.answers[id], x.errs[id], x.block[id], x.during
	x.mu.Unlock()
	if x.started != nil {
		x.started <- id
	}
	if during != nil {
		during(id)
	}
	if block {
		<-ctx.Done()
		return -1, ctx.Err()
	}
	if err != nil {
		return -1, err
	}
	io.WriteString(stdout, out)
	return 0, nil
}

func (x *fakeExec) called() []string {
	x.mu.Lock()
	defer x.mu.Unlock()
	return slices.Clone(x.calls)
}

func start(t *testing.T, c *Checker) {
	t.Helper()
	g := life.NewGroup(context.Background())
	if err := c.Start(g); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { g.Wait(nil) })
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for i := 0; i < 400; i++ {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

const signedIn = `{"loggedIn":true,"orgId":"o"}`

// TestCheckRecordsEachRunningWorkspace: Check runs `claude auth status
// --json` in one workspace's container and records the classifier's verdict
// with the check's time; the interval's run checks every running workspace
// and no other (a stopped one keeps its last state, dated — the control for
// "every");
// output the classifier refuses, and an exec that fails, record unknown.
func TestCheckRecordsEachRunningWorkspace(t *testing.T) {
	f := newFixture(t)
	a := f.workspace(t, 1, workspace.Running)
	b := f.workspace(t, 2, workspace.Running)
	c := f.workspace(t, 3, workspace.Running)
	d := f.workspace(t, 4, workspace.Running)
	stopped := f.workspace(t, 5, workspace.Running)
	x := &fakeExec{answers: map[string]string{a: signedIn, b: `{"loggedIn":false}`, c: "not json", stopped: signedIn},
		errs: map[string]error{d: errors.New("no container")}}
	ch := &Checker{Workspaces: f.ws, Clock: f.clock, Exec: x.exec, Interval: 6 * time.Hour}
	start(t, ch)

	if err := ch.Check(a); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a's check", func() bool { return f.signin(t, a) != nil })
	if s := f.signin(t, a); s.SignIn != "signed_in" || !s.SignInCheckedAt.Equal(f.clock.Now()) {
		t.Errorf("a: %+v", s)
	}
	if got := x.called(); !slices.Equal(got, []string{a}) {
		t.Errorf("Check(a) ran %v", got)
	}
	if !slices.Equal(x.argv[0], AuthStatusArgv) {
		t.Errorf("argv %v", x.argv[0])
	}
	// The stopped workspace's last check, then it stops.
	ch.Check(stopped)
	waitFor(t, "stopped's check", func() bool { return f.signin(t, stopped) != nil })
	f.db.ExecContext(context.Background(), `UPDATE workspace SET state = 'stopped' WHERE id = ?`, stopped)
	waitFor(t, "the interval to be armed", func() bool { return f.clock.WaitingFor(6*time.Hour) > 0 })
	f.clock.Advance(6 * time.Hour)
	waitFor(t, "every running workspace's check", func() bool {
		return f.signin(t, b) != nil && f.signin(t, c) != nil && f.signin(t, d) != nil
	})
	for id, want := range map[string]string{b: "signed_out", c: "unknown", d: "unknown"} {
		if s := f.signin(t, id); s.SignIn != want {
			t.Errorf("%s: %+v, want %s", id, s, want)
		}
	}
	if s := f.signin(t, stopped); s.SignIn != "signed_in" || s.SignInCheckedAt.Equal(f.clock.Now()) {
		t.Errorf("a stopped workspace was checked again: %+v", s)
	}
	if n := slices.Index(x.called(), stopped); slices.Contains(x.called()[n+1:], stopped) {
		t.Errorf("the interval's run ran in a stopped workspace: %v", x.called())
	}
}

// TestACheckIsBoundedAndSaysNothingOfAStoppedWorkspace: an exec that hangs is
// cut off at Timeout on the injected clock and records unknown; one that
// fails because the workspace stopped meanwhile records nothing, and the
// workspace keeps its last state (the control: the same failure on a running
// workspace records unknown, above).
func TestACheckIsBoundedAndSaysNothingOfAStoppedWorkspace(t *testing.T) {
	f := newFixture(t)
	hung := f.workspace(t, 1, workspace.Running)
	going := f.workspace(t, 2, workspace.Running)
	x := &fakeExec{block: map[string]bool{hung: true}, errs: map[string]error{going: errors.New("container gone")},
		started: make(chan string, 4)}
	ch := &Checker{Workspaces: f.ws, Clock: f.clock, Exec: x.exec, Timeout: 30 * time.Second}
	start(t, ch)
	ch.Check(hung)
	<-x.started
	waitFor(t, "the bound to be armed", func() bool { return f.clock.WaitingFor(30*time.Second) > 0 })
	f.clock.Advance(30 * time.Second)
	waitFor(t, "the hung check's verdict", func() bool { return f.signin(t, hung) != nil })
	if s := f.signin(t, hung); s.SignIn != "unknown" {
		t.Errorf("hung: %+v", s)
	}

	if err := f.ws.SetClaudeSignIn(context.Background(), going, "signed_in", f.clock.Now(), false); err != nil {
		t.Fatal(err)
	}
	x.mu.Lock()
	x.during = func(id string) {
		if id == going {
			f.db.ExecContext(context.Background(), `UPDATE workspace SET state = 'stopped' WHERE id = ?`, going)
		}
	}
	x.mu.Unlock()
	ch.Check(going)
	<-x.started
	// A Check asked now is answered by a run after going's has ended, so its
	// exec starting means going's verdict, if any, is written.
	x.mu.Lock()
	x.block[hung] = false
	x.answers = map[string]string{hung: signedIn}
	x.mu.Unlock()
	ch.Check(hung)
	<-x.started
	waitFor(t, "the later check", func() bool { return f.signin(t, hung).SignIn == "signed_in" })
	if s := f.signin(t, going); s == nil || s.SignIn != "signed_in" {
		t.Errorf("a workspace that stopped mid-check: %+v", s)
	}
}

// TestUnaskedChecksRunEveryInterval: with nobody asking, every running
// workspace is checked after Interval on the injected clock, its event marked
// events.SourcePeriodic (the activity feed's to leave out; an asked check,
// above, carries none). One run checks several at once, so a wedged container
// holds its own slot and not the others': the prompt workspace is recorded
// while the hung one's exec still waits. A paused container is not exec'd
// into and keeps its last state (the control: the same workspace unpaused,
// next interval, is checked).
func TestUnaskedChecksRunEveryInterval(t *testing.T) {
	f := newFixture(t)
	// hung first: a serial run would reach it before a, and wait.
	hung := f.workspace(t, 2, workspace.Running)
	a := f.workspace(t, 1, workspace.Running)
	paused := f.workspace(t, 3, workspace.Running)
	x := &fakeExec{answers: map[string]string{a: signedIn, paused: signedIn}, block: map[string]bool{hung: true}}
	var mu sync.Mutex
	isPaused := map[string]bool{paused: true}
	ch := &Checker{Workspaces: f.ws, Clock: f.clock, Exec: x.exec, Interval: 6 * time.Hour, Timeout: time.Hour,
		Paused: func(_ context.Context, id string) (bool, error) {
			mu.Lock()
			defer mu.Unlock()
			return isPaused[id], nil
		}}
	start(t, ch)
	waitFor(t, "the interval to be armed", func() bool { return f.clock.WaitingFor(6*time.Hour) > 0 })
	f.clock.Advance(6 * time.Hour)
	waitFor(t, "the prompt workspace's check, beside the hung one", func() bool { return f.signin(t, a) != nil })
	if slices.Contains(x.called(), paused) || f.signin(t, paused) != nil {
		t.Errorf("a paused container was exec'd into: %v, %+v", x.called(), f.signin(t, paused))
	}
	evs, _ := f.log.ForWorkspace(context.Background(), a, 10)
	if len(evs) == 0 || evs[0].Kind != events.KindWorkspaceClaude || !strings.Contains(string(evs[0].Data), `"source":"periodic"`) {
		t.Errorf("the periodic check's event: %+v", evs)
	}
	// Release the hung one; then, unpaused, the next interval checks it.
	waitFor(t, "the hung exec's bound", func() bool { return f.clock.WaitingFor(time.Hour) > 0 })
	f.clock.Advance(time.Hour)
	waitFor(t, "the hung check's verdict", func() bool { return f.signin(t, hung) != nil })
	mu.Lock()
	isPaused[paused] = false
	mu.Unlock()
	x.mu.Lock()
	x.block[hung] = false
	x.mu.Unlock()
	waitFor(t, "the next interval to be armed", func() bool { return f.clock.WaitingFor(6*time.Hour) > 0 })
	f.clock.Advance(6 * time.Hour)
	waitFor(t, "control: the unpaused workspace's check", func() bool { return f.signin(t, paused) != nil })
}

func TestMain(m *testing.M) { os.Exit(m.Run()) }
