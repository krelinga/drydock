//go:build linux

package terminal_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/events"
	"github.com/krelinga/drydock/internal/life"
	"github.com/krelinga/drydock/internal/pty"
	"github.com/krelinga/drydock/internal/store"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/terminal"
	"golang.org/x/sys/unix"
)

// The test binary is also the program on the PTY: run with childEnv set, it
// is child() instead of the tests.
const childEnv = "DRYDOCK_TERMINAL_TEST_CHILD"

func TestMain(m *testing.M) {
	if os.Getenv(childEnv) == "1" {
		child()
		return
	}
	os.Exit(m.Run())
}

// child prints a banner, then answers each line it reads:
//
//	exit N    exits with N
//	size      prints the terminal's size
//	decckm    switches the cursor keys to application mode
//	cat PATH  writes the file's bytes as they are (a recorded program's
//	          output, through the PTY)
//	anything  prints its length, its SHA-256 and its bytes in hex —
//	          never the line itself, so a canary reaches the screen only
//	          through the terminal's own echo
func child() {
	fmt.Print("\x1b[1mchild ready\x1b[0m\r\n")
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "exit "):
			n, _ := strconv.Atoi(strings.TrimPrefix(line, "exit "))
			os.Exit(n)
		case line == "size":
			c, r, err := pty.Size(os.Stdin)
			fmt.Printf("size %dx%d %v\r\n", c, r, err)
		case line == "deaf":
			// Non-canonical, so a full buffer blocks the writer rather
			// than the line discipline discarding what overflows.
			if tio, err := unix.IoctlGetTermios(0, unix.TCGETS); err == nil {
				tio.Lflag &^= unix.ICANON | unix.ECHO
				unix.IoctlSetTermios(0, unix.TCSETS, tio)
			}
			fmt.Print("deaf now\r\n")
			select {} // reads nothing more, ever
		case strings.HasPrefix(line, "cat "):
			b, err := os.ReadFile(strings.TrimPrefix(line, "cat "))
			if err != nil {
				fmt.Printf("cat: %v\r\n", err)
				continue
			}
			os.Stdout.Write(b)
			fmt.Print("\r\ncat done\r\n")
		case line == "decckm":
			fmt.Print("\x1b[?1hdecckm on\r\n")
		default:
			sum := sha256.Sum256([]byte(line))
			fmt.Printf("got %d sha %s hex %s\r\n", len(line), hex.EncodeToString(sum[:8]), hex.EncodeToString([]byte(line)))
		}
	}
	os.Exit(0)
}

// launcher runs child on a PTY through subproc, with its environment
// replaced, and records what it is asked.
type launcher struct {
	hold chan struct{} // when set, Launch waits for it (or its abandonment)
	fail error

	mu      sync.Mutex
	removed []string
	killed  []bool
	ctxErr  []error // each Remove's context's error when it ran
	held    bool
}

func (l *launcher) Launch(ctx context.Context, id, ws string, cols, rows int) (*terminal.Proc, error) {
	if l.hold != nil {
		l.mu.Lock()
		l.held = true
		l.mu.Unlock()
		select {
		case <-l.hold:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if l.fail != nil {
		return nil, l.fail
	}
	self, err := os.Executable()
	if err != nil {
		return nil, err
	}
	r := subproc.Exec{Resolver: subproc.FixedResolver{"child": self}}
	return terminal.StartProc(r, subproc.Cmd{Name: "child", Env: []string{childEnv + "=1"}}, cols, rows)
}

func (l *launcher) Remove(ctx context.Context, id string, killed bool) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.removed = append(l.removed, id)
	l.killed = append(l.killed, killed)
	l.ctxErr = append(l.ctxErr, ctx.Err())
	return nil
}

func (l *launcher) removes() ([]string, []bool) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.removed...), append([]bool(nil), l.killed...)
}

func (l *launcher) isHeld() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.held
}

type env struct {
	m      *terminal.Manager
	l      *launcher
	log    *events.Log
	g      *life.Group
	root   string
	db     *store.DB
	logged func() string
	ended  chan terminal.View
}

const (
	alice = "session-alice"
	bob   = "session-bob"
)

func newEnv(t *testing.T, clock sys.Clock, l *launcher) *env {
	t.Helper()
	root := t.TempDir()
	db, err := store.Open(context.Background(), filepath.Join(root, "drydock.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	log := events.New(db.DB, clock)
	var mu sync.Mutex
	var buf bytes.Buffer
	e := &env{l: l, log: log, root: root, db: db, ended: make(chan terminal.View, 16)}
	e.logged = func() string { mu.Lock(); defer mu.Unlock(); return buf.String() }
	e.m = &terminal.Manager{
		Launchers: map[terminal.Kind]terminal.Launcher{terminal.KindSignIn: l, "other": l},
		Events:    log, Clock: clock,
		Logf:  func(f string, a ...any) { mu.Lock(); fmt.Fprintf(&buf, f+"\n", a...); mu.Unlock() },
		OnEnd: func(_ context.Context, v terminal.View) { e.ended <- v },
	}
	e.g = life.NewGroup(context.Background())
	if err := e.m.Start(e.g); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if late := e.g.Wait(time.After(10 * time.Second)); late != nil {
			t.Errorf("still running at the end: %v", late)
		}
	})
	return e
}

func (e *env) open(t *testing.T, owner string) terminal.View {
	t.Helper()
	v, err := e.m.Open(context.Background(), terminal.OpenRequest{Owner: owner, Kind: terminal.KindSignIn, Cols: 60, Rows: 20})
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	return v
}

// screenUntil waits (on the real clock: the PTY is real) for the screen to
// satisfy ok, and returns its text.
func screenUntil(t *testing.T, w *terminal.Watcher, what string, ok func(f terminal.Frame, text string) bool) (terminal.Frame, string) {
	t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		f, changed := w.Next(-1)
		text := frameText(f)
		if ok(f, text) {
			return f, text
		}
		if changed == nil {
			t.Fatalf("ended before %s: %+v\n%s", what, f.Terminal, text)
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatalf("never %s:\n%s", what, text)
		}
	}
}

func frameText(f terminal.Frame) string {
	if f.Screen == nil {
		return ""
	}
	var b strings.Builder
	for _, l := range f.Screen.Lines {
		for _, r := range l {
			b.WriteString(r[0].(string))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func waitEnd(t *testing.T, e *env) terminal.View {
	t.Helper()
	select {
	case v := <-e.ended:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("the terminal never ended")
	}
	return terminal.View{}
}

func kinds(t *testing.T, log *events.Log) []events.Event {
	t.Helper()
	evs, err := log.Since(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	return evs
}

// A program runs, renders, takes a line and a key, reports its size after a
// resize, and ends by itself: its exit status reaches the View, the end is
// announced after its Remove, and OnEnd hears it.
func TestRelayRunsAndEnds(t *testing.T) {
	l := &launcher{}
	e := newEnv(t, sys.RealClock{}, l)
	v := e.open(t, alice)
	if !terminal.ValidID(v.ID) || v.State != terminal.Starting || v.Kind != terminal.KindSignIn || v.WorkspaceID != nil {
		t.Fatalf("opened: %+v", v)
	}
	w, err := e.m.Watch(v.ID, alice)
	if err != nil {
		t.Fatal(err)
	}
	f, _ := screenUntil(t, w, "the banner", func(f terminal.Frame, s string) bool { return strings.Contains(s, "child ready") })
	if f.Terminal.State != terminal.Running || f.Screen.Cols != 60 || f.Screen.Rows != 20 {
		t.Fatalf("running: %+v %dx%d", f.Terminal, f.Screen.Cols, f.Screen.Rows)
	}
	if err := e.m.Input(v.ID, alice, terminal.Input{Line: []byte("hi")}); err != nil {
		t.Fatal(err)
	}
	screenUntil(t, w, "the line answered", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "got 2 sha ") })
	if err := e.m.Input(v.ID, alice, terminal.Input{Key: "up"}); err != nil {
		t.Fatal(err)
	}
	e.m.Input(v.ID, alice, terminal.Input{Key: "enter"})
	screenUntil(t, w, "the up arrow, normal mode", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "hex 1b5b41") })
	e.m.Input(v.ID, alice, terminal.Input{Line: []byte("decckm")})
	screenUntil(t, w, "application cursor mode", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "decckm on") })
	e.m.Input(v.ID, alice, terminal.Input{Key: "up"})
	e.m.Input(v.ID, alice, terminal.Input{Key: "enter"})
	screenUntil(t, w, "the up arrow, application mode", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "hex 1b4f41") })

	if err := e.m.Resize(v.ID, alice, 72, 30); err != nil {
		t.Fatal(err)
	}
	e.m.Input(v.ID, alice, terminal.Input{Line: []byte("size")})
	screenUntil(t, w, "the new size", func(f terminal.Frame, s string) bool {
		return strings.Contains(s, "size 72x30") && f.Screen.Cols == 72 && f.Screen.Rows == 30
	})

	e.m.Input(v.ID, alice, terminal.Input{Line: []byte("exit 3")})
	end := waitEnd(t, e)
	if end.State != terminal.Ended || end.Reason == nil || *end.Reason != terminal.ReasonExited || end.ExitCode == nil || *end.ExitCode != 3 || end.EndedAt == nil {
		t.Fatalf("ended: %+v", end)
	}
	f, changed := w.Next(-1)
	if f.Screen != nil || changed != nil || f.Terminal.State != terminal.Ended {
		t.Errorf("the frame after the end: %+v (screen %v)", f.Terminal, f.Screen != nil)
	}
	select {
	case <-w.Done():
	default:
		t.Error("Done not closed after the end")
	}
	if ids, killed := l.removes(); len(ids) != 1 || ids[0] != v.ID || killed[0] {
		t.Errorf("removes: %v %v; want one, not killed", ids, killed)
	}
	evs := kinds(t, e.log)
	if len(evs) != 2 || evs[0].Kind != events.KindTerminalOpened || evs[1].Kind != events.KindTerminalEnded {
		t.Fatalf("events: %+v", evs)
	}
	var data struct{ Terminal terminal.View }
	json.Unmarshal(evs[1].Data, &data)
	if data.Terminal.ID != v.ID || *data.Terminal.ExitCode != 3 {
		t.Errorf("terminal.ended carries %+v", data.Terminal)
	}
	if _, err := e.m.Watch(v.ID, alice); !errors.Is(err, terminal.ErrNotFound) {
		t.Errorf("watch after the end: %v", err)
	}
	if got := e.m.Current(alice); len(got) != 0 {
		t.Errorf("current after the end: %+v", got)
	}
}

// Another auth session cannot watch, type into or resize a relay, and gets
// the answer an unknown id gets; it may End one. The control: the owner can
// do all of it, in the same test.
func TestRelayBelongsToItsOwner(t *testing.T) {
	e := newEnv(t, sys.RealClock{}, &launcher{})
	v := e.open(t, alice)
	for _, who := range []string{bob, ""} {
		if _, err := e.m.Watch(v.ID, who); !errors.Is(err, terminal.ErrNotFound) {
			t.Errorf("%q watch: %v", who, err)
		}
		if err := e.m.Input(v.ID, who, terminal.Input{Text: []byte("x")}); !errors.Is(err, terminal.ErrNotFound) {
			t.Errorf("%q input: %v", who, err)
		}
		if err := e.m.Resize(v.ID, who, 50, 10); !errors.Is(err, terminal.ErrNotFound) {
			t.Errorf("%q resize: %v", who, err)
		}
		if got := e.m.Current(who); len(got) != 0 {
			t.Errorf("%q sees %+v", who, got)
		}
	}
	if _, err := e.m.Watch("000000000000000000000000", alice); !errors.Is(err, terminal.ErrNotFound) {
		t.Errorf("unknown id: %v", err)
	}
	// Control: alice reaches it.
	w, err := e.m.Watch(v.ID, alice)
	if err != nil {
		t.Fatal(err)
	}
	screenUntil(t, w, "the banner", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "child ready") })
	if got := e.m.Current(alice); len(got) != 1 || got[0].ID != v.ID {
		t.Errorf("alice's current: %+v", got)
	}
	if err := e.m.Close(v.ID, ""); !errors.Is(err, terminal.ErrNotFound) {
		t.Errorf("close with no session: %v", err)
	}
	// Any session may End it, though none but alice may see or type.
	if err := e.m.Close(v.ID, bob); err != nil {
		t.Fatal(err)
	}
	if end := waitEnd(t, e); *end.Reason != terminal.ReasonClosed {
		t.Errorf("closed: %+v", end)
	}
	if _, killed := e.l.removes(); len(killed) != 1 || !killed[0] {
		t.Errorf("a closed relay's program is killed, and Remove told so: %v", killed)
	}
}

// One relay per key: a second Open returns the first's View (its owner
// re-attaches; another session may End it, and is refused anything else). MaxPerOwner
// bounds one session's relays; another session is not counted against it.
func TestRelayCaps(t *testing.T) {
	e := newEnv(t, sys.RealClock{}, &launcher{})
	e.m.MaxPerOwner = 1
	v := e.open(t, alice)
	again, err := e.m.Open(context.Background(), terminal.OpenRequest{Owner: alice, Kind: terminal.KindSignIn})
	if !errors.Is(err, terminal.ErrInProgress) || again.ID != v.ID {
		t.Errorf("alice again: %v %+v", err, again)
	}
	other, err := e.m.Open(context.Background(), terminal.OpenRequest{Owner: bob, Kind: terminal.KindSignIn})
	if !errors.Is(err, terminal.ErrInProgress) || other.ID != v.ID {
		t.Errorf("bob on alice's key: %v %+v; want in progress with its id, to End", err, other)
	}
	if _, err := e.m.Open(context.Background(), terminal.OpenRequest{Owner: alice, Kind: "other"}); !errors.Is(err, terminal.ErrTooMany) {
		t.Errorf("alice's second key over the cap: %v", err)
	}
	// Control: bob may open that key.
	bv, err := e.m.Open(context.Background(), terminal.OpenRequest{Owner: bob, Kind: "other"})
	if err != nil {
		t.Fatalf("bob's own: %v", err)
	}
	if _, err := e.m.Open(context.Background(), terminal.OpenRequest{Owner: alice, Kind: "nothing"}); !errors.Is(err, terminal.ErrNoKind) {
		t.Errorf("a kind with no launcher: %v", err)
	}
	for _, sz := range [][2]int{{9, 20}, {501, 20}, {80, 3}, {80, 201}} {
		if _, err := e.m.Open(context.Background(), terminal.OpenRequest{Owner: "carol", Kind: "other", WorkspaceID: "ws", Cols: sz[0], Rows: sz[1]}); !errors.Is(err, terminal.ErrBadSize) {
			t.Errorf("size %v: %v", sz, err)
		}
		if err := e.m.Resize(v.ID, alice, sz[0], sz[1]); !errors.Is(err, terminal.ErrBadSize) {
			t.Errorf("resize %v: %v", sz, err)
		}
	}
	e.m.Close(v.ID, alice)
	e.m.Close(bv.ID, bob)
	waitEnd(t, e)
	waitEnd(t, e)
	// Once alice's has ended, the key is free again.
	v2 := e.open(t, alice)
	if v2.ID == v.ID {
		t.Error("a new relay reused an id")
	}
	e.m.Close(v2.ID, alice)
	waitEnd(t, e)
}

// A sign-out ends that session's relays and nobody else's.
func TestRelayCloseOwner(t *testing.T) {
	e := newEnv(t, sys.RealClock{}, &launcher{})
	a := e.open(t, alice)
	b, err := e.m.Open(context.Background(), terminal.OpenRequest{Owner: bob, Kind: "other"})
	if err != nil {
		t.Fatal(err)
	}
	e.m.CloseOwner(alice)
	end := waitEnd(t, e)
	if end.ID != a.ID || *end.Reason != terminal.ReasonSignedOut {
		t.Fatalf("ended: %+v", end)
	}
	// Control: bob's is still there and still answers.
	w, err := e.m.Watch(b.ID, bob)
	if err != nil {
		t.Fatalf("bob's after alice signed out: %v", err)
	}
	screenUntil(t, w, "bob's banner", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "child ready") })
	e.m.CloseAllOwners()
	if end := waitEnd(t, e); end.ID != b.ID || *end.Reason != terminal.ReasonSignedOut {
		t.Fatalf("sign out everywhere: %+v", end)
	}
}

// Nothing typed for Idle ends a relay; input defers it. On the fake clock.
func TestRelayIdle(t *testing.T) {
	clock := sys.NewFakeClock(time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	e := newEnv(t, clock, &launcher{})
	e.m.Idle = 10 * time.Minute
	v := e.open(t, alice)
	w, _ := e.m.Watch(v.ID, alice)
	screenUntil(t, w, "the banner", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "child ready") })
	waitTimer(t, clock, 10*time.Minute)
	clock.Advance(9 * time.Minute)
	if err := e.m.Input(v.ID, alice, terminal.Input{Text: []byte("x")}); err != nil {
		t.Fatal(err)
	}
	clock.Advance(2 * time.Minute) // the first timer fires; the input moved the deadline
	waitTimer(t, clock, 8*time.Minute)
	select {
	case v := <-e.ended:
		t.Fatalf("ended though input deferred it: %+v", v)
	default:
	}
	clock.Advance(8 * time.Minute)
	if end := waitEnd(t, e); *end.Reason != terminal.ReasonIdle {
		t.Fatalf("ended: %+v", end)
	}
}

// A relay whose owner's session has ended some way no route saw (an
// expiry, `drydock passwd`) ends at the next recheck, stream or no stream.
// The control: another session's relay, alive, runs on past the same
// recheck.
func TestRelayOwnerRecheck(t *testing.T) {
	clock := sys.NewFakeClock(time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC))
	e := newEnv(t, clock, &launcher{})
	var mu sync.Mutex
	dead := map[string]bool{}
	e.m.OwnerAlive = func(_ context.Context, owner string) (bool, error) {
		mu.Lock()
		defer mu.Unlock()
		return !dead[owner], nil
	}
	e.m.Recheck = time.Minute
	a := e.open(t, alice)
	b, err := e.m.Open(context.Background(), terminal.OpenRequest{Owner: bob, Kind: "other"})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []struct{ id, owner string }{{a.ID, alice}, {b.ID, bob}} {
		w, _ := e.m.Watch(v.id, v.owner)
		screenUntil(t, w, "the banner", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "child ready") })
	}
	waitTimers(t, clock, time.Minute, 2)
	clock.Advance(time.Minute) // both alive: both run on
	waitTimers(t, clock, time.Minute, 2)
	select {
	case v := <-e.ended:
		t.Fatalf("ended while its session held: %+v", v)
	default:
	}
	mu.Lock()
	dead[alice] = true
	mu.Unlock()
	clock.Advance(time.Minute)
	end := waitEnd(t, e)
	if end.ID != a.ID || *end.Reason != terminal.ReasonSignedOut {
		t.Fatalf("ended: %+v", end)
	}
	if got := e.m.Current(bob); len(got) != 1 {
		t.Errorf("control: bob's relay after alice's session ended: %+v", got)
	}
	e.m.Close(b.ID, bob)
	waitEnd(t, e)
}

func waitTimers(t *testing.T, c *sys.FakeClock, d time.Duration, n int) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); c.WaitingFor(d) < n; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("%d timers for %s, want %d", c.WaitingFor(d), d, n)
		}
	}
}

func waitTimer(t *testing.T, c *sys.FakeClock, d time.Duration) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); c.WaitingFor(d) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no timer for %s", d)
		}
	}
}

// Shutdown ends every relay and the group's Wait waits for those ends: the
// end is announced (its context gone, under sys.Cleanup) and Remove ran.
// Once stopped, nothing opens.
func TestRelayShutdown(t *testing.T) {
	e := newEnv(t, sys.RealClock{}, &launcher{})
	v := e.open(t, alice)
	w, _ := e.m.Watch(v.ID, alice)
	screenUntil(t, w, "the banner", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "child ready") })
	if late := e.g.Wait(time.After(10 * time.Second)); late != nil {
		t.Fatalf("stragglers: %v", late)
	}
	if end := waitEnd(t, e); *end.Reason != terminal.ReasonShutdown {
		t.Fatalf("ended: %+v", end)
	}
	if ids, _ := e.l.removes(); len(ids) != 1 {
		t.Errorf("removes: %v", ids)
	}
	if evs := kinds(t, e.log); len(evs) != 2 || evs[1].Kind != events.KindTerminalEnded {
		t.Errorf("events: %+v", evs)
	}
	if _, err := e.m.Open(context.Background(), terminal.OpenRequest{Owner: alice, Kind: terminal.KindSignIn}); !errors.Is(err, terminal.ErrShutdown) {
		t.Errorf("open after shutdown: %v", err)
	}
}

// A shutdown that lands after the program started and before the relay's
// reader and writer are running still ends it: the program killed, Remove
// run, terminal.ended written, and nothing left in the group. Before the
// fix, drive's select saw the shutdown and a reader that never started at
// once and picked either, so this repeats: about half the runs hung waiting
// for a program nobody had killed.
func TestRelayShutdownBeforeDrive(t *testing.T) {
	for i := 0; i < 20; i++ {
		l := &launcher{}
		e := newEnv(t, sys.RealClock{}, l)
		terminal.SetAfterLaunch(e.m, e.g.Stop)
		v := e.open(t, alice)
		end := waitEnd(t, e)
		if end.ID != v.ID || *end.Reason != terminal.ReasonShutdown {
			t.Fatalf("run %d ended: %+v", i, end)
		}
		if late := e.g.Wait(time.After(10 * time.Second)); late != nil {
			t.Fatalf("run %d: stragglers %v", i, late)
		}
		ids, killed := l.removes()
		if len(ids) != 1 || !killed[0] {
			t.Fatalf("run %d: removes %v %v; want one, killed", i, ids, killed)
		}
		if evs := kinds(t, e.log); len(evs) != 2 || evs[1].Kind != events.KindTerminalEnded {
			t.Fatalf("run %d: events %+v", i, evs)
		}
	}
}

// A launch that fails ends the relay as failed; one closed while it is still
// launching is abandoned, and either way Remove runs.
func TestRelayLaunch(t *testing.T) {
	t.Run("fails", func(t *testing.T) {
		e := newEnv(t, sys.RealClock{}, &launcher{fail: errors.New("no image")})
		v := e.open(t, alice)
		end := waitEnd(t, e)
		if end.ID != v.ID || *end.Reason != terminal.ReasonFailed || end.ExitCode != nil {
			t.Fatalf("ended: %+v", end)
		}
		if strings.Contains(end.Message, "no image") {
			t.Error("a launcher's error reached the View")
		}
		evs := kinds(t, e.log)
		if evs[len(evs)-1].Level != events.Warn {
			t.Errorf("a failed start is a warning: %+v", evs[len(evs)-1])
		}
		if ids, _ := e.l.removes(); len(ids) != 1 {
			t.Errorf("removes: %v", ids)
		}
	})
	t.Run("fails with Drydock's own sentence", func(t *testing.T) {
		e := newEnv(t, sys.RealClock{}, &launcher{fail: sentenced{}})
		e.open(t, alice)
		if end := waitEnd(t, e); end.Message != "The volume belongs to uid 1001, and Drydock runs as 1000." {
			t.Fatalf("message: %q", end.Message)
		}
	})
	t.Run("closed while launching", func(t *testing.T) {
		l := &launcher{hold: make(chan struct{})}
		e := newEnv(t, sys.RealClock{}, l)
		v := e.open(t, alice)
		for deadline := time.Now().Add(10 * time.Second); !l.isHeld(); time.Sleep(time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatal("never launched")
			}
		}
		if err := e.m.Input(v.ID, alice, terminal.Input{Text: []byte("x")}); !errors.Is(err, terminal.ErrNotRunning) {
			t.Errorf("input while launching: %v", err)
		}
		e.m.Close(v.ID, alice)
		if end := waitEnd(t, e); *end.Reason != terminal.ReasonClosed {
			t.Fatalf("ended: %+v", end)
		}
		if ids, _ := l.removes(); len(ids) != 1 {
			t.Errorf("removes: %v", ids)
		}
	})
}

// A program that stops reading leaves the writer blocked in a PTY write once
// the buffer fills; End must still end the relay (the master's close
// releases the write) rather than wait on the writer for ever.
func TestRelayEndsWithTheWriterBlocked(t *testing.T) {
	e := newEnv(t, sys.RealClock{}, &launcher{})
	v := e.open(t, alice)
	w, _ := e.m.Watch(v.ID, alice)
	screenUntil(t, w, "the banner", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "child ready") })
	e.m.Input(v.ID, alice, terminal.Input{Line: []byte("deaf")})
	screenUntil(t, w, "deaf", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "deaf now") })
	chunk := bytes.Repeat([]byte("x"), 16<<10)
	for i := 0; i < 8; i++ {
		if err := e.m.Input(v.ID, alice, terminal.Input{Text: chunk}); err != nil {
			t.Fatal(err)
		}
	}
	time.Sleep(100 * time.Millisecond) // the writer reaches the full buffer
	e.m.Close(v.ID, alice)
	if end := waitEnd(t, e); *end.Reason != terminal.ReasonClosed {
		t.Fatalf("ended: %+v", end)
	}
}

// sentenced is a launch error carrying its operator sentence.
type sentenced struct{}

func (sentenced) Error() string { return "detail for the log only" }
func (sentenced) Sentence() string {
	return "The volume belongs to uid 1001, and Drydock runs as 1000."
}

func TestRelayInputRefusals(t *testing.T) {
	e := newEnv(t, sys.RealClock{}, &launcher{})
	v := e.open(t, alice)
	w, _ := e.m.Watch(v.ID, alice)
	screenUntil(t, w, "the banner", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "child ready") })
	for name, in := range map[string]terminal.Input{
		"nothing":  {},
		"two":      {Line: []byte("a"), Key: "enter"},
		"line+txt": {Line: []byte("a"), Text: []byte("b")},
	} {
		if err := e.m.Input(v.ID, alice, in); !errors.Is(err, terminal.ErrBadInput) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if err := e.m.Input(v.ID, alice, terminal.Input{Key: "f13"}); !errors.Is(err, terminal.ErrBadKey) {
		t.Errorf("unknown key: %v", err)
	}
	if err := e.m.Input(v.ID, alice, terminal.Input{Text: make([]byte, 17<<10)}); !errors.Is(err, terminal.ErrBacklog) {
		t.Errorf("oversize: %v", err)
	}
	// Control: an empty line is a line (Enter alone).
	if err := e.m.Input(v.ID, alice, terminal.Input{Line: []byte{}}); err != nil {
		t.Errorf("empty line: %v", err)
	}
	e.m.Close(v.ID, alice)
	waitEnd(t, e)
	if err := e.m.Input(v.ID, alice, terminal.Input{Text: []byte("x")}); !errors.Is(err, terminal.ErrNotFound) {
		t.Errorf("after the end: %v", err)
	}
}

// Redact by default: what is typed is in no event, no row, no file under
// the root, no log line, and no process's argv, and the caller's buffer is
// left as it was (the relay copies, writes and zeroes its copy). The
// positive controls: the program received the canary (its hash is on the
// screen), and the same sweep finds the relay's id in the database and the
// log.
func TestRelayCanarySweep(t *testing.T) {
	e := newEnv(t, sys.RealClock{}, &launcher{})
	rnd := make([]byte, 12)
	rand.Read(rnd)
	canary := "cnryTERM" + hex.EncodeToString(rnd)
	v := e.open(t, alice)
	w, _ := e.m.Watch(v.ID, alice)
	screenUntil(t, w, "the banner", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "child ready") })
	line := []byte(canary)
	if err := e.m.Input(v.ID, alice, terminal.Input{Line: line}); err != nil {
		t.Fatal(err)
	}
	if string(line) != canary {
		t.Error("Input changed the caller's buffer")
	}
	sum := sha256.Sum256([]byte(canary))
	screenUntil(t, w, "the canary received", func(_ terminal.Frame, s string) bool {
		return strings.Contains(s, "sha "+hex.EncodeToString(sum[:8]))
	})
	e.m.Input(v.ID, alice, terminal.Input{Text: []byte(canary + "-text")})
	e.m.Close(v.ID, alice)
	waitEnd(t, e)
	e.db.DB.Exec(`PRAGMA wal_checkpoint(FULL)`)

	sinks := func(needle string) []string {
		var where []string
		for _, ev := range kinds(t, e.log) {
			if strings.Contains(ev.Message, needle) || bytes.Contains(ev.Data, []byte(needle)) {
				where = append(where, "event "+string(ev.Kind))
			}
		}
		if strings.Contains(e.logged(), needle) {
			where = append(where, "the service log")
		}
		filepath.WalkDir(e.root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				if b, err := os.ReadFile(p); err == nil && bytes.Contains(b, []byte(needle)) {
					where = append(where, p)
				}
			}
			return nil
		})
		procs, _ := os.ReadDir("/proc")
		for _, d := range procs {
			if b, err := os.ReadFile(filepath.Join("/proc", d.Name(), "cmdline")); err == nil && bytes.Contains(b, []byte(needle)) {
				where = append(where, "/proc/"+d.Name()+"/cmdline")
			}
		}
		return where
	}
	if where := sinks(canary); len(where) > 0 {
		t.Errorf("what was typed is in %v", where)
	}
	where := strings.Join(sinks(v.ID), "\n")
	if !strings.Contains(where, "drydock.db") || !strings.Contains(where, "the service log") {
		t.Errorf("control: the sweep found the relay id only in %q", where)
	}
}
