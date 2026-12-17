package wsclaude

import (
	"bufio"
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/broker"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/workspace"
)

// TestTwoSignInsInOneRunKeepTheNewerMark: two checks after a sign-in of one
// workspace, asked while a run is going, are answered by one run, which
// hands AfterSignIn the newer sign-in's run mark — the larger — whichever
// order they were asked in (#264's merge rule). Mutation-checked: keeping
// the older mark, or the last asked, fails it.
func TestTwoSignInsInOneRunKeepTheNewerMark(t *testing.T) {
	f := newFixture(t)
	busy := f.workspace(t, 1, workspace.Running)
	first := f.workspace(t, 2, workspace.Running)
	second := f.workspace(t, 3, workspace.Running)
	held, release := make(chan struct{}), make(chan struct{})
	x := &fakeExec{answers: map[string]string{busy: signedIn, first: signedIn, second: signedIn}, during: func(id string) {
		if id == busy {
			close(held)
			<-release // a run in flight: the asks below join the next one
		}
	}}
	calls := &afterSignIns{}
	ch := &Checker{Workspaces: f.ws, Clock: f.clock, Exec: x.exec, Events: f.log, AfterSignIn: calls.call}
	start(t, ch)
	if err := ch.Check(busy); err != nil {
		t.Fatal(err)
	}
	<-held
	before := ch.Asked()
	for _, a := range []struct {
		id   string
		mark int64
	}{{first, 5}, {first, 9}, {second, 9}, {second, 5}} {
		if err := ch.CheckAfterSignIn(a.id, a.mark); err != nil {
			t.Fatal(err)
		}
	}
	if ch.Asked() != before+4 {
		t.Fatalf("asked %d, want four more", ch.Asked()-before)
	}
	close(release)
	waitFor(t, "both starts", func() bool { return len(calls.got()) == 2 })
	calls.mu.Lock()
	defer calls.mu.Unlock()
	got := map[string]int64{}
	for i, id := range calls.ids {
		got[id] = calls.marks[i]
	}
	if len(calls.ids) != 2 || got[first] != 9 || got[second] != 9 {
		t.Errorf("starts %v marks %v; want one each, with the newer mark 9", calls.ids, calls.marks)
	}
}

// TestSignInEndedIsSpaced: a container's sign-in-ended asks become at most
// one check per workspace per SignInEndedSpacing. The first is asked at
// once; a loop of further asks inside the spacing asks nothing more until
// the spacing ends, then exactly one, carrying the newest mark; another
// workspace's ask is its own, at once. The control for the bound is the
// first ask, and the held one arriving.
func TestSignInEndedIsSpaced(t *testing.T) {
	f := newFixture(t)
	id := f.workspace(t, 1, workspace.Running)
	other := f.workspace(t, 2, workspace.Running)
	x := &fakeExec{answers: map[string]string{id: signedIn, other: signedIn}}
	calls := &afterSignIns{}
	ch := &Checker{Workspaces: f.ws, Clock: f.clock, Exec: x.exec, Events: f.log, AfterSignIn: calls.call}
	start(t, ch)

	before := ch.Asked()
	if err := ch.SignInEnded(id, 1); err != nil {
		t.Fatal(err)
	}
	if ch.Asked() != before+1 {
		t.Fatalf("control: the first ask asked %d checks", ch.Asked()-before)
	}
	waitFor(t, "the first check's start", func() bool { return len(calls.got()) == 1 })
	f.clock.Advance(time.Second)
	for m := int64(2); m <= 200; m++ {
		if err := ch.SignInEnded(id, m); err != nil {
			t.Fatal(err)
		}
	}
	if ch.Asked() != before+1 {
		t.Fatalf("a loop inside the spacing asked %d checks, want none", ch.Asked()-before-1)
	}
	if err := ch.SignInEnded(other, 3); err != nil {
		t.Fatal(err)
	}
	if ch.Asked() != before+2 {
		t.Fatalf("another workspace's ask: asked %d, want its own", ch.Asked()-before)
	}
	waitFor(t, "the held ask's timer", func() bool { return f.clock.WaitingFor(SignInEndedSpacing-time.Second) > 0 })
	f.clock.Advance(SignInEndedSpacing - time.Second)
	waitFor(t, "the held ask", func() bool { return ch.Asked() == before+3 })
	waitFor(t, "its start", func() bool { return len(calls.got()) == 3 })
	calls.mu.Lock()
	if last := calls.marks[len(calls.marks)-1]; calls.ids[len(calls.ids)-1] != id || last != 200 {
		t.Errorf("the held ask: %s mark %d, want %s with the newest mark 200", calls.ids[len(calls.ids)-1], last, id)
	}
	calls.mu.Unlock()
	// Once a spacing has passed, an ask is asked at once again.
	f.clock.Advance(SignInEndedSpacing)
	if err := ch.SignInEnded(id, 201); err != nil {
		t.Fatal(err)
	}
	if ch.Asked() != before+4 {
		t.Errorf("an ask after the spacing: asked %d, want one more", ch.Asked()-before-3)
	}
}

// brokerFor serves the workspaces' broker sockets with the per-workspace
// verbs answered by a, and returns a function asking one line on one.
func brokerFor(t *testing.T, f *fixture, a BrokerAnswers, ids ...string) func(id, line string) string {
	t.Helper()
	d, err := os.MkdirTemp("", "dd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	b := &broker.Broker{Dir: filepath.Join(d, "sock"), DB: f.db.DB, Events: f.log,
		Env: sys.Env{Clock: f.clock, Random: sys.CryptoRandom{}}, Claude: a}
	t.Cleanup(b.CloseAll)
	for _, id := range ids {
		if err := b.Open(context.Background(), id); err != nil {
			t.Fatal(err)
		}
	}
	return func(id, line string) string {
		t.Helper()
		c, err := net.Dial("unix", b.SocketPath(id))
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		c.Write([]byte(line + "\n"))
		got, _ := bufio.NewReader(c).ReadString('\n')
		return strings.TrimSuffix(got, "\n")
	}
}

// TestSignInEndedOverTheSocketStartsTheSession (decision 20): `drydock
// signin`'s one request, SIGNIN-ENDED on a workspace's broker socket, asks
// for that workspace's check after a sign-in, with its run read as the
// request arrives — and a signed_in verdict starts that workspace's session
// through the door, as the web's Sign in does. The socket is the identity:
// the other workspace, also signed in, is neither checked nor started.
// Controls: the same request answered signed_out starts nothing; and a stop
// and start between the request and its check refuses the start (the run
// moved). GET-CLAUDE then reads the recorded state back.
func TestSignInEndedOverTheSocketStartsTheSession(t *testing.T) {
	for _, c := range []struct {
		name   string
		answer string
		moves  []workspace.State
		start  bool
	}{
		{"signed in", signedIn, nil, true},
		{"signed out", `{"loggedIn":false}`, nil, false},
		{"stop and start between", signedIn, []workspace.State{workspace.Stopped, workspace.Building, workspace.Running}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			id := f.workspace(t, 1, workspace.Running)
			other := f.workspace(t, 2, workspace.Running)
			ctx := context.Background()
			s, dir := newSessions(t, f)
			os.WriteFile(filepath.Join(dir, "obs"), []byte("tmux=up\nstate=running\n"), 0o600)
			door := &doorStandIn{}
			var mu sync.Mutex
			var results []error
			held, release := make(chan struct{}), make(chan struct{})
			x := &fakeExec{answers: map[string]string{id: c.answer, other: signedIn}, during: func(string) {
				close(held)
				<-release
			}}
			ch := &Checker{Workspaces: f.ws, Clock: f.clock, Exec: x.exec, Events: f.log,
				AfterSignIn: func(ctx context.Context, id string, mark int64) {
					err := s.AfterSignIn(ctx, door, id, mark)
					mu.Lock()
					results = append(results, err)
					mu.Unlock()
				}}
			start(t, ch)
			ask := brokerFor(t, f, BrokerAnswers{Workspaces: f.ws, Checker: ch}, id, other)

			if got := ask(id, "SIGNIN-ENDED"); got != "OK" {
				t.Fatalf("SIGNIN-ENDED: %q", got)
			}
			<-held
			for _, to := range c.moves {
				if _, err := f.ws.Move(ctx, id, to, ""); err != nil {
					t.Fatalf("move to %s: %v", to, err)
				}
			}
			close(release)
			waitFor(t, "the check", func() bool { v := f.signin(t, id); return v != nil && v.SignIn != nil })
			if c.answer == signedIn {
				waitFor(t, "the start's verdict", func() bool { mu.Lock(); defer mu.Unlock(); return len(results) == 1 })
			}
			started := strings.Count(read(filepath.Join(dir, "calls")), "drydock-session ")
			mu.Lock()
			defer mu.Unlock()
			if got := x.called(); len(got) != 1 || got[0] != id {
				t.Errorf("checked %v, want the asking workspace alone", got)
			}
			if c.start && (len(results) != 1 || results[0] != nil || started != 1 || len(door.kinds) != 1) {
				t.Fatalf("control: %v, %d starts, jobs %v", results, started, door.kinds)
			}
			if !c.start && (started != 0 || len(door.kinds) != 0) {
				t.Fatalf("started %d, jobs %v, results %v; want none", started, door.kinds, results)
			}
			if len(c.moves) > 0 && (len(results) != 1 || !errors.Is(results[0], ErrRunChanged)) {
				t.Errorf("after the run moved: %v, want run_changed", results)
			}
			// What `drydock status` reads: the recorded verdict.
			want := "signin=signed_in"
			if c.answer != signedIn {
				want = "signin=signed_out"
			}
			if got := ask(id, "GET-CLAUDE"); !strings.HasPrefix(got, "OK "+want+" ") {
				t.Errorf("GET-CLAUDE after: %q, want %s", got, want)
			}
		})
	}
}
