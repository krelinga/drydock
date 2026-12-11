//go:build linux

package supervisor

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/sys"
)

// gateRig is a rig on a fake clock at §8's numbers — the 90 s gate, the
// budget of six in ten minutes, backoff 2 s → 60 s — whose stand-in claude
// does plan[n-1] on its nth launch, the last entry repeating:
//
//   - hang: says something that is neither an environment nor a prompt
//     Drydock knows, and waits for ever (a new output format, a prompt no
//     one has seen, no network);
//   - serve: serves, and stays;
//   - servecrash: serves, then exits 1 once the test says so (end);
//   - crash: exits 1 at once, announcing nothing.
//
// Every other bound on the clock has a duration none of the ones the test
// waits on shares, so WaitingFor names the timer meant.
type gateRig struct {
	*rig
	clock *sys.FakeClock
	p     Policy
	// identity is the stored verdict the supervisor reads (Manager.Identity).
	identity atomic.Value
}

func newGateRig(t *testing.T, opt func(*Policy), plan ...string) *gateRig {
	t.Helper()
	p := DefaultPolicy()
	p.HeartbeatEvery, p.RegistrationRetry = time.Hour, 7*time.Second
	if opt != nil {
		opt(&p)
	}
	r := newRig(t, func(_ *rig, q *Policy) { *q = p })
	clock := sys.NewFakeClock(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC))
	r.m.Env.Clock = clock
	if err := os.WriteFile(filepath.Join(r.dir, "plan"), []byte(strings.Join(plan, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.script("claude", fmt.Sprintf(`n=$(( $(cat %[1]q 2>/dev/null || echo 0) + 1 )); echo "$n" > %[1]q
a=$(sed -n "${n}p" %[2]q); [ -n "$a" ] || a=$(tail -n 1 %[2]q)
case "$a" in
hang) printf 'Remote Control is starting up' ;;
crash) printf 'boom\r\n'; exit 1 ;;
*) printf 'Environment ID: env_01STUBBORN0000000000000000\r\n    Capacity: 0/4 · x\r\n' ;;
esac
while :; do
	if [ "$a" = servecrash ] && [ -e %[3]q.$n ]; then exit 1; fi
	sleep 0.05
done
`, filepath.Join(r.dir, "launched"), filepath.Join(r.dir, "plan"), filepath.Join(r.dir, "end")))
	g := &gateRig{rig: r, clock: clock, p: p}
	g.identity.Store("ok")
	r.m.Identity = func(context.Context) (string, bool) { return g.identity.Load().(string), true }
	r.start()
	return g
}

// launched waits for launch n and for its gate to be set.
func (g *gateRig) launched(n int) {
	g.t.Helper()
	g.waitFor(10*time.Second, fmt.Sprintf("launch %d", n), func() bool { return g.launches() == n })
	g.waitFor(10*time.Second, fmt.Sprintf("launch %d to set its gate", n), func() bool { return g.clock.WaitingFor(g.p.GateTimeout) == 1 })
}

// hang lets launch n reach its gate and fires it. It reports the state the
// loop then went to: degraded (parked), or starting/backoff, whose pause it
// has advanced, so the next launch follows.
func (g *gateRig) hang(n int) Reason {
	g.t.Helper()
	g.launched(n)
	// What it printed is in the run's tail before the verdict reads it.
	g.waitFor(10*time.Second, "the server's words", func() bool { return strings.Contains(g.heldBack(), "starting up") })
	g.clock.Advance(g.p.GateTimeout)
	return g.afterExit(n)
}

// afterExit waits for the loop's verdict on launch n's end: parked, or a
// backoff, which it advances exactly.
func (g *gateRig) afterExit(n int) Reason {
	g.t.Helper()
	var pause time.Duration
	g.waitFor(10*time.Second, fmt.Sprintf("launch %d parked or backing off", n), func() bool {
		if l := g.last(); l.State == string(Degraded) || l.State == string(AwaitingLogin) {
			return true
		}
		for k := 1; k <= g.p.Budget+1; k++ {
			if d := g.p.BackoffFor(k); g.clock.WaitingFor(d) == 1 && g.last().Reason == string(ReasonBackoff) {
				pause = d
				return true
			}
		}
		return false
	})
	if l := g.last(); l.State == string(Degraded) || l.State == string(AwaitingLogin) {
		return Reason(l.Reason)
	}
	// A run that ended before its gate left the gate set: fire it with the
	// pause, so the next run's is the only one.
	if g.clock.WaitingFor(g.p.GateTimeout) > 0 {
		pause = g.p.GateTimeout
	}
	g.clock.Advance(pause)
	return ReasonBackoff
}

// crash lets launch n exit before its gate.
func (g *gateRig) crash(n int) Reason {
	g.t.Helper()
	g.launched(n)
	return g.afterExit(n)
}

// serve lets launch n serve, then fires its gate, which the run has dropped,
// so the next run's is the only one set.
func (g *gateRig) serve(n int) {
	g.t.Helper()
	g.launched(n)
	g.waitState(Serving, ReasonServing)
	g.clock.Advance(g.p.GateTimeout)
}

// The bug: a server that hangs at no prompt Drydock recognises costs the
// whole gate each time, so at §8's numbers seven hangs never fall within
// the budget's ten minutes — the budget alone restarted it about every
// 122 s (the steady state's average), for ever. Now the hangs park it on their own count, with a
// sentence saying what to look at.
func TestRepeatedGateHangsPark(t *testing.T) {
	// The premise, as a control: with the new count out of the way
	// (GateHangs too high to reach), the budget never parks a hung server.
	// Twelve hangs are three budget windows of fake time.
	c := newGateRig(t, func(p *Policy) { p.GateHangs = 1000 }, "hang")
	for n := 1; n <= 12; n++ {
		if got := c.hang(n); got != ReasonBackoff {
			t.Fatalf("control: hang %d ended %s (%q); the budget alone was expected never to park a hung server", n, got, c.last().Detail)
		}
	}
	if el := c.clock.Since(time.Date(2026, 12, 11, 12, 0, 0, 0, time.UTC)); el <= 2*c.p.BudgetWindow {
		t.Fatalf("control: only %v of fake time; want past two budget windows", el)
	}

	g := newGateRig(t, nil, "hang")
	if g.p.GateHangs != 3 {
		t.Fatalf("default GateHangs %d; this test reads the default's behaviour", g.p.GateHangs)
	}
	for n := 1; n < g.p.GateHangs; n++ {
		if got := g.hang(n); got != ReasonBackoff {
			t.Fatalf("hang %d ended %s; want restarted, under the count", n, got)
		}
	}
	if got := g.hang(g.p.GateHangs); got != ReasonHangNoEnvironment {
		t.Fatalf("hang %d ended %s (%q); want degraded/%s", g.p.GateHangs, got, g.last().Detail, ReasonHangNoEnvironment)
	}
	d := g.last().Detail
	for _, want := range []string{"90 s", "3 starts in a row", "log", "Claude Code version", "network", "Restart"} {
		if !strings.Contains(d, want) {
			t.Errorf("the sentence does not say %q: %q", want, d)
		}
	}
	// Parked: nothing more is launched, however long the clock runs.
	g.clock.Advance(time.Hour)
	if n := g.launches(); n != g.p.GateHangs {
		t.Errorf("%d launches after parking; want %d", n, g.p.GateHangs)
	}
	if st, _ := g.row(); st != Degraded {
		t.Errorf("row state %s; want degraded", st)
	}
}

// A run that serves ends the streak: hangs either side of it are counted
// apart, so a server that serves between them is never parked for hanging.
// The control is the test above: the same hangs, back to back, park it.
func TestAServedRunResetsTheGateHangs(t *testing.T) {
	g := newGateRig(t, nil, "hang", "hang", "servecrash", "hang", "hang", "serve")
	for n := 1; n <= 2; n++ {
		if got := g.hang(n); got != ReasonBackoff {
			t.Fatalf("hang %d ended %s", n, got)
		}
	}
	g.serve(3)
	if err := os.WriteFile(filepath.Join(g.dir, "end.3"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := g.afterExit(3); got != ReasonBackoff {
		t.Fatalf("the crash after serving ended %s; want a restart", got)
	}
	for n := 4; n <= 5; n++ {
		if got := g.hang(n); got != ReasonBackoff {
			t.Fatalf("hang %d ended %s (%q): the served run should have reset the count", n, got, g.last().Detail)
		}
	}
	g.launched(6)
	g.waitState(Serving, ReasonServing)
	for _, s := range g.sups() {
		if s.Reason == string(ReasonHangNoEnvironment) || s.Reason == string(ReasonBudgetSpent) {
			t.Errorf("parked on the way: %+v", s)
		}
	}
}

// A crash between hangs is not a run that served: it neither counts nor
// resets the streak, so hang, crash, hang, crash, hang parks on the third
// hang. (Reset on any crash, a server that alternates would never park.)
func TestACrashDoesNotResetTheGateHangs(t *testing.T) {
	g := newGateRig(t, nil, "hang", "crash", "hang", "crash", "hang")
	for n := 1; n <= 4; n++ {
		var got Reason
		if n%2 == 1 {
			got = g.hang(n)
		} else {
			got = g.crash(n)
		}
		if got != ReasonBackoff {
			t.Fatalf("launch %d ended %s (%q); want restarted", n, got, g.last().Detail)
		}
	}
	if got := g.hang(5); got != ReasonHangNoEnvironment {
		t.Fatalf("the third hang (launch 5) ended %s (%q); want degraded/%s", got, g.last().Detail, ReasonHangNoEnvironment)
	}
	if n := g.launches(); n != 5 {
		t.Errorf("%d launches; want 5", n)
	}
}

// A hang once the fleet is signed out is the sign-out's: the third parks
// awaiting a sign-in, which revives it, not in hang_no_environment, which
// only a restart would. The control is TestRepeatedGateHangsPark: the same
// three hangs, signed in, park degraded.
func TestAHangWhileSignedOutAwaitsASignIn(t *testing.T) {
	g := newGateRig(t, nil, "hang")
	for n := 1; n <= 2; n++ {
		if got := g.hang(n); got != ReasonBackoff {
			t.Fatalf("hang %d ended %s", n, got)
		}
	}
	g.launched(3)
	g.waitFor(10*time.Second, "the server's words", func() bool { return strings.Contains(g.heldBack(), "starting up") })
	g.identity.Store("blanked") // the credential blanked while the third run waits
	g.clock.Advance(g.p.GateTimeout)
	if got := g.afterExit(3); got != ReasonSignedOut {
		t.Fatalf("the third hang, signed out, ended %s (%q); want awaiting_login/%s", got, g.last().Detail, ReasonSignedOut)
	}
	if st, _ := g.row(); st != AwaitingLogin {
		t.Errorf("row state %s; want awaiting_login", st)
	}
}
