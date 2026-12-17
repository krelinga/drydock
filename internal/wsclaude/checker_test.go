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
	"github.com/krelinga/drydock/internal/terminal"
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
	if s := f.signin(t, a); deref(s.SignIn) != "signed_in" || !s.SignInCheckedAt.Equal(f.clock.Now()) {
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
		if s := f.signin(t, id); deref(s.SignIn) != want {
			t.Errorf("%s: %+v, want %s", id, s, want)
		}
	}
	if s := f.signin(t, stopped); deref(s.SignIn) != "signed_in" || s.SignInCheckedAt.Equal(f.clock.Now()) {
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
	if s := f.signin(t, hung); deref(s.SignIn) != "unknown" {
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
	waitFor(t, "the later check", func() bool { return deref(f.signin(t, hung).SignIn) == "signed_in" })
	if s := f.signin(t, going); s == nil || deref(s.SignIn) != "signed_in" {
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

// kinds is a workspace's events' kinds, oldest first, with any source.
func (f *fixture) kinds(t *testing.T, id string) []string {
	t.Helper()
	evs, err := f.log.ForWorkspace(context.Background(), id, 100)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for i := len(evs) - 1; i >= 0; i-- {
		k := string(evs[i].Kind)
		if strings.Contains(string(evs[i].Data), `"source":"periodic"`) {
			k += "/periodic"
		}
		if strings.HasPrefix(k, "workspace.claude") {
			out = append(out, k)
		}
	}
	return out
}

// TestAnAskedCheckDoesNotPostponeTheSweep: the coalescer re-arms its interval
// after every run, so a workspace asked about once inside every window would
// keep the others from ever being checked. An asked run therefore sweeps
// every running workspace once Interval has passed since the last sweep,
// marking periodic only the checks nobody asked for. The control is the asked
// run before the sweep is due, which checks the asked workspace alone.
// Mutation-checked: an asked run that never sweeps leaves b unchecked.
func TestAnAskedCheckDoesNotPostponeTheSweep(t *testing.T) {
	f := newFixture(t)
	a := f.workspace(t, 1, workspace.Running)
	b := f.workspace(t, 2, workspace.Running)
	x := &fakeExec{answers: map[string]string{a: signedIn, b: signedIn}}
	ch := &Checker{Workspaces: f.ws, Events: f.log, Clock: f.clock, Exec: x.exec, Interval: 6 * time.Hour}
	start(t, ch)
	for i, at := range []time.Duration{5 * time.Hour, 5 * time.Hour} {
		f.clock.Advance(at)
		n := len(x.called())
		ch.Check(a)
		waitFor(t, "the asked run", func() bool { return slices.Contains(x.called()[n:], a) })
		waitFor(t, "the run to end", func() bool { return f.clock.WaitingFor(6*time.Hour) > 0 })
		if i == 0 && slices.Contains(x.called(), b) {
			t.Fatalf("control: an asked run before the sweep was due checked b: %v", x.called())
		}
	}
	if !slices.Contains(x.called(), b) {
		t.Fatalf("ten hours with a ask every five, and b was never checked: %v", x.called())
	}
	if got := f.kinds(t, b); !slices.Equal(got, []string{"workspace.claude/periodic"}) {
		t.Errorf("b's events %v; want one periodic check", got)
	}
	if got := f.kinds(t, a); !slices.Equal(got, []string{"workspace.claude", "workspace.claude"}) {
		t.Errorf("a's events %v; want two asked checks, neither periodic", got)
	}
}

// TestAnAskedCheckAlwaysSettles: every check someone asks for ends in an
// event — its verdict (workspace.claude), or, when it could record none,
// workspace.claude_checked saying why: a paused container, or a workspace no
// longer running when the run reached it. The control is the running,
// unpaused workspace, which gets its verdict and no claude_checked.
// TestAnUnrecordedCheckSettlesSayingSo: a check whose verdict the database
// refuses settles with workspace.claude_checked, reason not_recorded — never
// not_running, which would misstate a running workspace. The control is the
// same check once the database takes it, which records the verdict.
func TestAnUnrecordedCheckSettlesSayingSo(t *testing.T) {
	f := newFixture(t)
	id := f.workspace(t, 1, workspace.Running)
	if _, err := f.db.ExecContext(context.Background(), `CREATE TRIGGER refuse BEFORE UPDATE OF claude_signin ON workspace
		BEGIN SELECT RAISE(ABORT, 'refused by the test'); END`); err != nil {
		t.Fatal(err)
	}
	x := &fakeExec{answers: map[string]string{id: signedIn}}
	ch := &Checker{Workspaces: f.ws, Events: f.log, Clock: f.clock, Exec: x.exec}
	start(t, ch)
	ch.Check(id)
	waitFor(t, "the settling event", func() bool { return len(f.kinds(t, id)) > 0 })
	evs, _ := f.log.ForWorkspace(context.Background(), id, 5)
	if got := f.kinds(t, id); !slices.Equal(got, []string{"workspace.claude_checked"}) || !strings.Contains(string(evs[0].Data), `"reason":"not_recorded"`) {
		t.Fatalf("events %v: %s", got, evs[0].Data)
	}
	if _, err := f.db.ExecContext(context.Background(), `DROP TRIGGER refuse`); err != nil {
		t.Fatal(err)
	}
	ch.Check(id)
	waitFor(t, "control: the verdict", func() bool { return f.signin(t, id) != nil })
}

func TestAnAskedCheckAlwaysSettles(t *testing.T) {
	f := newFixture(t)
	ok := f.workspace(t, 1, workspace.Running)
	paused := f.workspace(t, 2, workspace.Running)
	stopped := f.workspace(t, 3, workspace.Stopped)
	x := &fakeExec{answers: map[string]string{ok: signedIn, paused: signedIn}}
	ch := &Checker{Workspaces: f.ws, Events: f.log, Clock: f.clock, Exec: x.exec,
		Paused: func(_ context.Context, id string) (bool, error) { return id == paused, nil }}
	start(t, ch)
	for _, id := range []string{ok, paused, stopped} {
		ch.Check(id)
	}
	want := map[string]string{ok: "workspace.claude", paused: "workspace.claude_checked", stopped: "workspace.claude_checked"}
	for id, k := range want {
		waitFor(t, "the settling event of "+id, func() bool { return len(f.kinds(t, id)) > 0 })
		if got := f.kinds(t, id); !slices.Equal(got, []string{k}) {
			t.Errorf("%s: %v; want [%s]", id, got, k)
		}
	}
	for id, why := range map[string]string{paused: `"reason":"paused"`, stopped: `"reason":"not_running"`} {
		evs, _ := f.log.ForWorkspace(context.Background(), id, 5)
		if len(evs) == 0 || !strings.Contains(string(evs[0].Data), why) {
			t.Errorf("%s: %+v; want %s", id, evs, why)
		}
	}
	if slices.Contains(x.called(), paused) || slices.Contains(x.called(), stopped) {
		t.Errorf("exec'd into %v", x.called())
	}
}

// TestThePauseProbeIsBounded: a daemon that stops answering the pause probe
// costs that check its Timeout on the injected clock — recorded unknown —
// and never the run: a check asked for after it is answered. The control is
// that later check's verdict.
func TestThePauseProbeIsBounded(t *testing.T) {
	f := newFixture(t)
	wedged := f.workspace(t, 1, workspace.Running)
	later := f.workspace(t, 2, workspace.Running)
	x := &fakeExec{answers: map[string]string{later: signedIn}}
	probing := make(chan struct{}, 1)
	ch := &Checker{Workspaces: f.ws, Events: f.log, Clock: f.clock, Exec: x.exec, Timeout: 30 * time.Second,
		Paused: func(ctx context.Context, id string) (bool, error) {
			if id == wedged {
				probing <- struct{}{}
				<-ctx.Done()
				return false, ctx.Err()
			}
			return false, nil
		}}
	start(t, ch)
	ch.Check(wedged)
	<-probing
	waitFor(t, "the bound to be armed", func() bool { return f.clock.WaitingFor(30*time.Second) > 0 })
	f.clock.Advance(30 * time.Second)
	waitFor(t, "the wedged check's verdict", func() bool { return f.signin(t, wedged) != nil })
	if s := f.signin(t, wedged); deref(s.SignIn) != "unknown" {
		t.Errorf("wedged: %+v", s)
	}
	ch.Check(later)
	waitFor(t, "control: the later check", func() bool { return f.signin(t, later) != nil })
}

// afterSignIns records each AfterSignIn call.
type afterSignIns struct {
	mu    sync.Mutex
	ids   []string
	marks []int64
}

func (a *afterSignIns) call(_ context.Context, id string, mark int64) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.ids = append(a.ids, id)
	a.marks = append(a.marks, mark)
}

func (a *afterSignIns) got() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.ids)
}

// TestOnlyASignInsSignedInCheckStartsTheSession (decision 19): the check
// after a Sign in ended (CheckAfterSignIn) that records signed_in calls
// AfterSignIn, once — the positive control — and nothing else does: the
// same check recording no_organization (with it --remote-control would run
// without Remote Control) or signed_out; *Check now* (Check) and the
// interval's sweep recording signed_in; a stopped workspace's check after a
// sign-in, which records nothing.
func TestOnlyASignInsSignedInCheckStartsTheSession(t *testing.T) {
	f := newFixture(t)
	in := f.workspace(t, 1, workspace.Running)
	noOrg := f.workspace(t, 2, workspace.Running)
	out := f.workspace(t, 3, workspace.Running)
	stopped := f.workspace(t, 4, workspace.Stopped)
	x := &fakeExec{answers: map[string]string{in: signedIn, noOrg: `{"loggedIn":true}`, out: `{"loggedIn":false}`, stopped: signedIn}}
	calls := &afterSignIns{}
	ch := &Checker{Workspaces: f.ws, Clock: f.clock, Exec: x.exec, Interval: 6 * time.Hour, Events: f.log, AfterSignIn: calls.call}
	start(t, ch)

	// Check now, signed in: no start.
	if err := ch.Check(in); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "Check now's verdict", func() bool { return f.signin(t, in) != nil })
	// The interval's sweep, signed in: no start.
	waitFor(t, "the interval to be armed", func() bool { return f.clock.WaitingFor(6*time.Hour) > 0 })
	f.clock.Advance(6 * time.Hour)
	waitFor(t, "the sweep", func() bool {
		return f.signin(t, in).SignInCheckedAt.Equal(f.clock.Now()) && f.signin(t, out) != nil && f.signin(t, noOrg) != nil
	})
	// After a sign-in, each verdict but signed_in; the stopped workspace's
	// check is settled as not running.
	f.clock.Advance(time.Minute)
	for _, id := range []string{noOrg, out, stopped} {
		if err := ch.CheckAfterSignIn(id, 7); err != nil {
			t.Fatal(err)
		}
	}
	waitFor(t, "the checks after a sign-in", func() bool {
		return f.signin(t, noOrg).SignInCheckedAt.Equal(f.clock.Now()) && f.signin(t, out).SignInCheckedAt.Equal(f.clock.Now()) &&
			slices.Contains(f.kinds(t, stopped), string(events.KindWorkspaceClaudeChecked))
	})
	if deref(f.signin(t, noOrg).SignIn) != "no_organization" || deref(f.signin(t, out).SignIn) != "signed_out" {
		t.Fatalf("the verdicts: %+v %+v", f.signin(t, noOrg), f.signin(t, out))
	}
	if got := calls.got(); len(got) != 0 {
		t.Fatalf("a session start without a signed-in check after a sign-in: %v", got)
	}

	// The control: the check after a sign-in, signed in.
	f.clock.Advance(time.Minute)
	if err := ch.CheckAfterSignIn(in, 42); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the start", func() bool { return len(calls.got()) > 0 })
	if got := calls.got(); !slices.Equal(got, []string{in}) || !f.signin(t, in).SignInCheckedAt.Equal(f.clock.Now()) {
		t.Fatalf("after a signed-in sign-in: %v, %+v", got, f.signin(t, in))
	}
	calls.mu.Lock()
	marks := slices.Clone(calls.marks)
	calls.mu.Unlock()
	if !slices.Equal(marks, []int64{42}) {
		t.Errorf("the run mark handed on: %v, want the ask's own", marks)
	}
	// Its verdict is listed, never periodic: a sign-in's check is asked.
	if k := f.kinds(t, in); k[len(k)-1] != string(events.KindWorkspaceClaude) {
		t.Errorf("the check after a sign-in's event: %v", k)
	}
}

// TestASignInEndedByTheWorkspaceGoingStartsNothing: a Sign in terminal
// that ended because its workspace is stopping, rebuilding or being deleted
// — or that never started, or at shutdown — asks for a plain check, never
// the one that starts a session (decision 10: no session comes back by
// itself after a stop or a rebuild). Every end the sign-in reached itself
// does: an /exit, End or a takeover, idle, a sign-out.
func TestASignInEndedByTheWorkspaceGoingStartsNothing(t *testing.T) {
	for r, want := range map[terminal.Reason]bool{
		terminal.ReasonExited: true, terminal.ReasonClosed: true, terminal.ReasonIdle: true, terminal.ReasonSignedOut: true,
		terminal.ReasonWorkspace: false, terminal.ReasonFailed: false, terminal.ReasonShutdown: false,
	} {
		if got := StartsAfterSignIn(r); got != want {
			t.Errorf("%s: %v, want %v", r, got, want)
		}
	}
}

func TestMain(m *testing.M) { os.Exit(m.Run()) }

// deref reads an optional string, "" when absent.
func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
