//go:build linux

package supervisor

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
//   - servecrash: serves, then exits 1 once the test says so (end).
//
// Every other bound on the clock has a duration none of the ones the test
// waits on shares, so WaitingFor names the timer meant.
type gateRig struct {
	*rig
	clock *sys.FakeClock
	p     Policy
	// cleared counts the served runs whose orphaned gate the test fired,
	// so WaitingFor(gate) is again the current run's alone.
	cleared int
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
*) printf 'Environment ID: env_01STUBBORN0000000000000000\r\n    Capacity: 0/4 · x\r\n' ;;
esac
while :; do
	if [ "$a" = servecrash ] && [ -e %[3]q.$n ]; then exit 1; fi
	sleep 0.05
done
`, filepath.Join(r.dir, "launched"), filepath.Join(r.dir, "plan"), filepath.Join(r.dir, "end")))
	r.start()
	return &gateRig{rig: r, clock: clock, p: p}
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
		if l := g.last(); l.State == string(Degraded) {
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
	if l := g.last(); l.State == string(Degraded) {
		return Reason(l.Reason)
	}
	g.clock.Advance(pause)
	return ReasonBackoff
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
// the budget's ten minutes — the budget alone restarted it every two and a
// half minutes, for ever. Now the hangs park it on their own count, with a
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
