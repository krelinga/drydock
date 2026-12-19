package feature

// `drydock signin` without tmux ("Sign in without tmux", the Feature rows of
// its test plan): the real script, flock(1) and the real broker client over a
// stand-in broker, with signinStandIn as claude. Never Claude Code, never a
// login. Each sign-in runs with no terminal (stdin a pipe the test answers
// the prompt on), output to a file, so a wrapper killed under its claude
// leaves nothing for Wait to drain.

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

// signin is one `drydock signin` run.
type signin struct {
	t     *testing.T
	cmd   *exec.Cmd
	in    *os.File // the write end of its stdin
	out   string   // the file its stdout and stderr go to
	done  chan struct{}
	code  int // its exit status once done; -1 for a signal
	start time.Time
}

var signinSeq struct {
	sync.Mutex
	n int
}

// signin starts `drydock signin args...` with answer written to its stdin
// (the prompt's answer; "" writes nothing and leaves stdin open).
func (e *cmdEnv) signin(answer string, args ...string) *signin {
	e.t.Helper()
	return e.signinWith(filepath.Join(e.bin, "drydock"), answer, args...)
}

func (e *cmdEnv) signinWith(script, answer string, args ...string) *signin {
	e.t.Helper()
	signinSeq.Lock()
	signinSeq.n++
	n := signinSeq.n
	signinSeq.Unlock()
	r, w, err := os.Pipe()
	if err != nil {
		e.t.Fatal(err)
	}
	out := filepath.Join(e.root, fmt.Sprintf("out.%d", n))
	f, err := os.Create(out)
	if err != nil {
		e.t.Fatal(err)
	}
	cmd := exec.Command(script, append([]string{"signin"}, args...)...)
	cmd.Env = e.env
	cmd.Dir = e.home
	cmd.Stdin, cmd.Stdout, cmd.Stderr = r, f, f
	s := &signin{t: e.t, cmd: cmd, in: w, out: out, done: make(chan struct{}), start: time.Now()}
	if err := cmd.Start(); err != nil {
		e.t.Fatal(err)
	}
	r.Close()
	f.Close()
	if answer != "" {
		w.WriteString(answer)
	}
	go func() {
		cmd.Wait()
		s.code = cmd.ProcessState.ExitCode()
		close(s.done)
	}()
	e.t.Cleanup(func() {
		cmd.Process.Kill()
		w.Close()
		<-s.done
	})
	return s
}

func (s *signin) output() string { return read(s.out) }

func (s *signin) running() bool {
	select {
	case <-s.done:
		return false
	default:
		return true
	}
}

// wait returns its exit status, failing the test after 30 s.
func (s *signin) wait() int {
	s.t.Helper()
	select {
	case <-s.done:
		return s.code
	case <-time.After(30 * time.Second):
		s.t.Fatalf("still running after 30 s:\n%s", s.output())
		return 0
	}
}

// signinCleanup kills every stand-in and grandchild the test started, by the
// pids they recorded: a wrapper killed by the test leaves its claude.
func (e *cmdEnv) signinCleanup() {
	e.t.Cleanup(func() {
		for _, p := range e.startedPids() {
			syscall.Kill(p, syscall.SIGKILL)
		}
		if p, err := strconv.Atoi(strings.TrimSpace(read(filepath.Join(e.sdir, "grandchild.pid")))); err == nil {
			syscall.Kill(p, syscall.SIGKILL)
		}
	})
}

func newSigninEnv(t *testing.T) *cmdEnv {
	t.Helper()
	need(t, "flock", "DRYDOCK_REQUIRE_TRANSPORTS")
	need(t, "bash", "")
	need(t, "socat", "DRYDOCK_REQUIRE_TRANSPORTS")
	e := newCmdEnv(t)
	e.broker.set("SIGNIN-ENDED", "OK\n")
	e.signinCleanup()
	return e
}

// startedPids are the stand-ins started so far, in order.
func (e *cmdEnv) startedPids() []int {
	var ps []int
	for _, f := range strings.Fields(read(filepath.Join(e.sdir, "started"))) {
		if p, err := strconv.Atoi(f); err == nil {
			ps = append(ps, p)
		}
	}
	return ps
}

// live reports whether pid is a live process, a zombie counting as gone.
func live(pid int) bool {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	s := string(b)
	s = s[strings.LastIndex(s, ") ")+2:]
	return !strings.HasPrefix(s, "Z")
}

// startTime is a live pid's /proc start time (field 22).
func startTime(t *testing.T, pid int) string {
	t.Helper()
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	f := strings.Fields(s[strings.LastIndex(s, ") ")+2:])
	return f[19]
}

func (e *cmdEnv) liveStandIns() []int {
	var l []int
	for _, p := range e.startedPids() {
		if live(p) {
			l = append(l, p)
		}
	}
	return l
}

func (e *cmdEnv) holderPath() string { return filepath.Join(e.cfg, ".drydock-signin.holder") }
func (e *cmdEnv) markerPath() string { return filepath.Join(e.cfg, ".drydock-signin.takeover") }
func (e *cmdEnv) lockPath() string   { return filepath.Join(e.cfg, ".drydock-signin.lock") }

// holder reads the holder file.
func (e *cmdEnv) holder() map[string]string {
	h := map[string]string{}
	for _, l := range strings.Split(read(e.holderPath()), "\n") {
		if k, v, ok := strings.Cut(l, "="); ok {
			h[k] = v
		}
	}
	return h
}

// settledOn waits until s holds the lock with its claude running and
// recorded, and that claude has recorded itself in started (its traps set),
// and returns that claude's pid. The wrapper names the claude in the holder
// as soon as it forks it, before the stand-in's shell has run a line: under
// load, a check of started (liveStandIns) or of its signals made between the
// two finds nothing.
func (e *cmdEnv) settledOn(s *signin) int {
	e.t.Helper()
	var pid int
	until(e.t, "the sign-in settled", func() bool {
		h := e.holder()
		if h["wpid"] != strconv.Itoa(s.cmd.Process.Pid) || h["cpid"] == "" {
			return false
		}
		pid, _ = strconv.Atoi(h["cpid"])
		return live(pid) && slices.Contains(e.startedPids(), pid)
	}, func() string { return read(e.holderPath()) + "\n---\n" + s.output() })
	return pid
}

// finish makes the stand-in pid exit with code, as the operator's /exit.
func (e *cmdEnv) finish(pid, code int) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.sdir, fmt.Sprintf("exit.%d", pid)), []byte(strconv.Itoa(code)), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

// signals are the signals stand-in pid recorded.
func (e *cmdEnv) signals(pid int) []string {
	return strings.Fields(read(filepath.Join(e.sdir, fmt.Sprintf("sig.%d", pid))))
}

func (e *cmdEnv) signinEnded() int {
	n := 0
	for _, l := range e.broker.lines() {
		if l == "SIGNIN-ENDED" {
			n++
		}
	}
	return n
}

const prompt = "End it and sign in here? [y/N]"

// TestSigninGuardRefusesAndIsNotADeadEnd: B answers n and changes nothing;
// C answers y and takes over, A exiting 75 naming C's origin.
func TestSigninGuardRefusesAndIsNotADeadEnd(t *testing.T) {
	e := newSigninEnv(t)
	a := e.signin("")
	ac := e.settledOn(a)
	if got := e.signals(ac); len(got) != 0 {
		t.Fatalf("A's claude was signalled before anything: %v", got)
	}
	b := e.signin("n\n")
	if code := b.wait(); code != 73 || !strings.Contains(b.output(), prompt) || !strings.Contains(b.output(), "left as it is") {
		t.Errorf("B answering n: exit %d\n%s", code, b.output())
	}
	if !live(ac) || !a.running() || len(e.liveStandIns()) != 1 || len(e.signals(ac)) != 0 {
		t.Errorf("after B's n: A's claude live %v, A running %v, stand-ins %v, signals %v",
			live(ac), a.running(), e.liveStandIns(), e.signals(ac))
	}

	// Control: C answers y.
	c := e.signin("y\n")
	if code := a.wait(); code != 75 || !strings.Contains(a.output(), "ended by a sign-in started from a terminal in the container") {
		t.Errorf("A taken over: exit %d\n%s", code, a.output())
	}
	if got := e.signals(ac); len(got) != 1 || got[0] != "TERM" {
		t.Errorf("A's claude got %v, want one TERM", got)
	}
	cc := e.settledOn(c)
	if l := e.liveStandIns(); len(l) != 1 || l[0] != cc {
		t.Errorf("stand-ins %v, want C's %d alone", l, cc)
	}
	if !strings.Contains(c.output(), prompt) {
		t.Errorf("C was not asked:\n%s", c.output())
	}
	e.finish(cc, 0)
	if code := c.wait(); code != 0 || e.signinEnded() != 1 {
		t.Errorf("C's end: exit %d, SIGNIN-ENDED %d\n%s", code, e.signinEnded(), c.output())
	}
}

// TestSigninContenderChangesNothing: B's failed lock and its n leave the
// lock and holder files byte-identical, and a takeover's re-read still
// matches. The control: an acquisition rewrites the holder with its own id.
func TestSigninContenderChangesNothing(t *testing.T) {
	e := newSigninEnv(t)
	a := e.signin("")
	ac := e.settledOn(a)
	lock0, holder0 := read(e.lockPath()), read(e.holderPath())
	fi0, err := os.Stat(e.holderPath())
	if err != nil {
		t.Fatal(err)
	}
	b := e.signin("n\n")
	if code := b.wait(); code != 73 {
		t.Fatalf("B: exit %d\n%s", code, b.output())
	}
	fi1, _ := os.Stat(e.holderPath())
	if read(e.lockPath()) != lock0 || read(e.holderPath()) != holder0 || !fi1.ModTime().Equal(fi0.ModTime()) {
		t.Errorf("B changed the lock or holder:\n%q\n%q", read(e.lockPath()), read(e.holderPath()))
	}
	// The re-read still matches: a takeover after B ends A.
	c := e.signin("", "--takeover")
	if code := a.wait(); code != 75 || live(ac) {
		t.Errorf("a takeover after B: A exit %d, A's claude live %v\n%s", code, live(ac), c.output())
	}
	e.settledOn(c)
	if h := e.holder(); h["id"] == "" || strings.Contains(holder0, "id="+h["id"]+"\n") {
		t.Errorf("control: the acquisition did not rewrite the holder: %q then %q", holder0, read(e.holderPath()))
	}
}

// TestSigninLingeringChildHoldsNoLock: a grandchild of A's claude that
// outlives it holds no lock. The control: with A's claude alive, B is asked.
func TestSigninLingeringChildHoldsNoLock(t *testing.T) {
	e := newSigninEnv(t)
	os.WriteFile(filepath.Join(e.sdir, "grandchild"), nil, 0o600)
	a := e.signin("")
	ac := e.settledOn(a)
	until(t, "the grandchild", func() bool { return read(filepath.Join(e.sdir, "grandchild.pid")) != "" }, a.output)
	os.Remove(filepath.Join(e.sdir, "grandchild"))
	gc, _ := strconv.Atoi(strings.TrimSpace(read(filepath.Join(e.sdir, "grandchild.pid"))))

	b := e.signin("n\n")
	if code := b.wait(); code != 73 || !strings.Contains(b.output(), prompt) {
		t.Errorf("control: with A's claude alive B was not asked: exit %d\n%s", code, b.output())
	}

	e.finish(ac, 0)
	if code := a.wait(); code != 0 {
		t.Fatalf("A: exit %d\n%s", code, a.output())
	}
	if !live(gc) {
		t.Fatal("the grandchild is gone: the row proves nothing")
	}
	c := e.signin("")
	t0 := time.Now()
	e.settledOn(c)
	if d := time.Since(t0); d > 2*time.Second || strings.Contains(c.output(), prompt) || !live(gc) {
		t.Errorf("C beside the grandchild: %v, grandchild live %v\n%s", d, live(gc), c.output())
	}
}

// TestSigninLockNeverStale: SIGKILL A's wrapper and the next sign-in takes
// the lock and ends the orphaned claude; SIGKILL both and it runs at once.
// The control: with A alive, it asks.
func TestSigninLockNeverStale(t *testing.T) {
	e := newSigninEnv(t)
	a := e.signin("")
	ac := e.settledOn(a)
	b := e.signin("n\n")
	if code := b.wait(); code != 73 || !strings.Contains(b.output(), prompt) {
		t.Errorf("control: with A alive: exit %d\n%s", code, b.output())
	}

	a.cmd.Process.Kill()
	a.wait()
	if !live(ac) {
		t.Fatal("A's claude died with its wrapper: the row proves nothing")
	}
	c := e.signin("")
	cc := e.settledOn(c)
	if strings.Contains(c.output(), prompt) {
		t.Errorf("C was asked:\n%s", c.output())
	}
	until(t, "the orphan ended", func() bool { return !live(ac) }, c.output)
	if got := e.signals(ac); len(got) != 1 || got[0] != "TERM" {
		t.Errorf("the orphan got %v", got)
	}

	c.cmd.Process.Kill()
	syscall.Kill(cc, syscall.SIGKILL)
	c.wait()
	until(t, "C's claude gone", func() bool { return !live(cc) }, c.output)
	d := e.signin("")
	t0 := time.Now()
	e.settledOn(d)
	if dd := time.Since(t0); dd > 2*time.Second || strings.Contains(d.output(), prompt) {
		t.Errorf("D after both were killed: %v\n%s", dd, d.output())
	}
}

// TestSigninTakeoverSignalsOnePid: A, run by a script with no job control
// and no terminal, is taken over; the script survives and sees 75. A holder
// whose claude's start time does not match is never signalled.
func TestSigninTakeoverSignalsOnePid(t *testing.T) {
	e := newSigninEnv(t)
	res := filepath.Join(e.root, "script.out")
	script := exec.Command("bash", "-c", `"$1" signin </dev/null >/dev/null 2>&1; echo "exit=$?" >"$2"; echo survived >>"$2"`,
		"bash", filepath.Join(e.bin, "drydock"), res)
	script.Env = e.env
	script.Dir = e.home
	if err := script.Start(); err != nil {
		t.Fatal(err)
	}
	sdone := make(chan error, 1)
	go func() { sdone <- script.Wait() }()
	t.Cleanup(func() { script.Process.Kill(); <-sdone })
	var ac int
	until(t, "A settled", func() bool {
		ac, _ = strconv.Atoi(e.holder()["cpid"])
		return ac != 0 && live(ac)
	}, func() string { return read(e.holderPath()) })

	b := e.signin("", "--takeover")
	select {
	case err := <-sdone:
		sdone <- err
		if err != nil || read(res) != "exit=75\nsurvived\n" {
			t.Errorf("the script: %v %q", err, read(res))
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the script did not see A's end")
	}
	if got := e.signals(ac); len(got) != 1 || got[0] != "TERM" {
		t.Errorf("control: A's claude recorded %v, want TERM", got)
	}
	bc := e.settledOn(b)

	// A holder whose claude's start time does not match.
	h := read(e.holderPath())
	cstart := e.holder()["cstart"]
	if err := os.WriteFile(e.holderPath(), []byte(strings.Replace(h, "cstart="+cstart, "cstart=1", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	c := e.signin("", "--takeover")
	if code := c.wait(); code != 73 || !strings.Contains(c.output(), "is starting") || len(e.signals(bc)) != 0 || !b.running() {
		t.Errorf("a mismatched start time: exit %d, B's claude got %v\n%s", code, e.signals(bc), c.output())
	}
}

// TestSigninOnlyATakeoverIs75: a stray SIGTERM, --end, and a SIGTERM with a
// marker naming another sign-in are claude's 143 and a SIGNIN-ENDED each; a
// real takeover is 75 with none.
func TestSigninOnlyATakeoverIs75(t *testing.T) {
	e := newSigninEnv(t)
	a := e.signin("")
	ac := e.settledOn(a)
	syscall.Kill(ac, syscall.SIGTERM)
	if code := a.wait(); code != 143 || e.signinEnded() != 1 {
		t.Errorf("a stray SIGTERM: exit %d, SIGNIN-ENDED %d\n%s", code, e.signinEnded(), a.output())
	}

	a2 := e.signin("")
	e.settledOn(a2)
	end := exec.Command(filepath.Join(e.bin, "drydock"), "signin", "--end", e.holder()["id"])
	end.Env = e.env
	if out, err := end.CombinedOutput(); err != nil {
		t.Errorf("--end: %v %s", err, out)
	}
	if code := a2.wait(); code != 143 || e.signinEnded() != 2 {
		t.Errorf("--end: exit %d, SIGNIN-ENDED %d\n%s", code, e.signinEnded(), a2.output())
	}

	// A SIGTERM with a marker naming another sign-in (a stale one).
	a3 := e.signin("")
	a3c := e.settledOn(a3)
	if err := os.WriteFile(e.markerPath(), []byte("victim=tty-0123456789ab\norigin=web\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	syscall.Kill(a3c, syscall.SIGTERM)
	if code := a3.wait(); code != 143 || e.signinEnded() != 3 || strings.Contains(a3.output(), "was ended by") {
		t.Errorf("a marker naming another: exit %d, SIGNIN-ENDED %d\n%s", code, e.signinEnded(), a3.output())
	}

	// Control: a real takeover.
	b := e.signin("")
	e.settledOn(b)
	c := e.signin("", "--takeover")
	if code := b.wait(); code != 75 || !strings.Contains(b.output(), "started from a terminal in the container") || e.signinEnded() != 3 {
		t.Errorf("control: taken over: exit %d, SIGNIN-ENDED %d\n%s", code, e.signinEnded(), b.output())
	}
	e.settledOn(c)
}

// TestSigninMarkerWithoutSignalIsNotATakeover: a marker naming A, and no
// signal: A's claude exits 0, and A exits 0 with a SIGNIN-ENDED. A taker
// whose kill fails leaves no marker. The control is a real takeover.
func TestSigninMarkerWithoutSignalIsNotATakeover(t *testing.T) {
	e := newSigninEnv(t)
	a := e.signin("")
	ac := e.settledOn(a)
	if err := os.WriteFile(e.markerPath(), []byte("victim="+e.holder()["id"]+"\norigin=tty\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.finish(ac, 0)
	if code := a.wait(); code != 0 || e.signinEnded() != 1 {
		t.Errorf("a marker without a signal: exit %d, SIGNIN-ENDED %d\n%s", code, e.signinEnded(), a.output())
	}

	b := e.signin("")
	bc := e.settledOn(b)
	if os.Geteuid() != 0 {
		// A holder naming a process this user cannot signal (pid 1, root's).
		h := e.holder()
		saved := read(e.holderPath())
		forged := strings.Replace(strings.Replace(saved, "cpid="+h["cpid"], "cpid=1", 1), "cstart="+h["cstart"], "cstart="+startTime(t, 1), 1)
		os.WriteFile(e.holderPath(), []byte(forged), 0o600)
		c := e.signin("", "--takeover")
		code := c.wait()
		if _, err := os.Stat(e.markerPath()); code != 1 || !os.IsNotExist(err) || !strings.Contains(c.output(), "could not be signalled") || !b.running() || len(e.signals(bc)) != 0 {
			t.Errorf("a failed kill: exit %d, marker %v, B running %v\n%s", code, err, b.running(), c.output())
		}
		os.WriteFile(e.holderPath(), []byte(saved), 0o600)
	} else {
		t.Log("as root, pid 1 can be signalled: the failed-kill case is not run")
	}

	// Control: a real takeover.
	d := e.signin("", "--takeover")
	if code := b.wait(); code != 75 {
		t.Errorf("control: exit %d\n%s", code, b.output())
	}
	e.settledOn(d)
}

// interruptedWaitScript is the wrapper with its wait loop replaced by one
// bare wait: the control a trapped signal must not end early.
func interruptedWaitScript(t *testing.T, e *cmdEnv, loop string) string {
	t.Helper()
	s := read(filepath.Join(src, "per-workspace", "drydock"))
	const orig = `while :; do sig=; wait "$pid"; st=$?; [ -n "$sig" ] || break; done`
	if !strings.Contains(s, orig) {
		t.Fatal("the wrapper's wait loop is not where the test expects it")
	}
	p := filepath.Join(e.root, "variant", "drydock")
	writeExec(t, p, strings.Replace(s, orig, loop, 1))
	return p
}

// TestSigninLockOutlivesAnInterruptedWait: TERM then HUP to A's wrapper
// while its claude ignores both: A still waits and holds the lock, and exits
// with the claude's 3. The control: one bare wait ends early, and B runs
// beside A's claude. The reused-pid control is a subtest.
func TestSigninLockOutlivesAnInterruptedWait(t *testing.T) {
	e := newSigninEnv(t)
	os.WriteFile(filepath.Join(e.sdir, "ignore"), nil, 0o600)
	a := e.signin("")
	ac := e.settledOn(a)
	a.cmd.Process.Signal(syscall.SIGTERM)
	time.Sleep(200 * time.Millisecond)
	a.cmd.Process.Signal(syscall.SIGHUP)
	time.Sleep(300 * time.Millisecond)
	if !a.running() || !live(ac) {
		t.Fatalf("A ended on a signal to its wrapper: %v\n%s", a.running(), a.output())
	}
	b := e.signin("n\n")
	if code := b.wait(); code != 73 || !strings.Contains(b.output(), prompt) {
		t.Errorf("the lock after TERM and HUP: B exit %d\n%s", code, b.output())
	}
	e.finish(ac, 3)
	if code := a.wait(); code != 3 {
		t.Errorf("A: exit %d, want the claude's 3\n%s", code, a.output())
	}

	// Control: one bare wait.
	bare := interruptedWaitScript(t, e, `wait "$pid"; st=$?`)
	a2 := e.signinWith(bare, "")
	a2c := e.settledOn(a2)
	a2.cmd.Process.Signal(syscall.SIGTERM)
	if code := a2.wait(); code == 3 || !live(a2c) {
		t.Fatalf("control: a bare wait did not end early: exit %d, its claude live %v", code, live(a2c))
	}
	c := e.signin("")
	e.settledOn(c)
	if !live(a2c) || strings.Contains(c.output(), prompt) {
		t.Errorf("control: C did not run at once beside the bare wait's claude:\n%s", c.output())
	}
	syscall.Kill(a2c, syscall.SIGKILL)

	t.Run("reused pid", func(t *testing.T) { reusedPid(t) })
}

// reusedPid: the claude exits and a stranger of the same user is started at
// its pid (ns_last_pid, in a pid namespace of the test's own, which needs
// sudo): the wrapper exits at once with the claude's status and the lock is
// free. The control is a `kill -0` loop, which spins while the stranger
// lives.
func reusedPid(t *testing.T) {
	needPidNamespace(t)
	for _, v := range []struct {
		name string
		loop string // "" is the real wrapper
	}{
		{"the wrapper", ""},
		// bash reaps the claude while it waits for the sleep, and the
		// stranger starts before the sleep ends.
		{"control: a kill -0 loop", `while kill -0 "$pid" 2>/dev/null; do sleep 1; done; wait "$pid"; st=$?`},
	} {
		e := newSigninEnv(t)
		script := filepath.Join(e.bin, "drydock")
		if v.loop != "" {
			script = interruptedWaitScript(t, e, v.loop)
		}
		as := e.asUser()
		res := filepath.Join(e.root, "reuse.out")
		// Run as root in a fresh pid namespace: everything as the test's user
		// but the ns_last_pid write.
		body := fmt.Sprintf(`set -u
cd %[1]s
%[2]s %[3]s signin </dev/null >%[4]s.signin 2>&1 &
w=$!
for i in $(seq 200); do c=$(sed -n 's/^cpid=//p' %[5]s 2>/dev/null); [ -n "$c" ] && break; sleep 0.05; done
[ -n "$c" ] || { echo "no claude"; exit 1; }
echo 3 >%[6]s/exit.$c
while [ -e /proc/$c ]; do :; done
for i in $(seq 100); do
	# The wrapper's own forks after its wait may take the pid first.
	echo $((c - 1)) >/proc/sys/kernel/ns_last_pid
	%[2]s sleep 3 &
	s=$!
	[ "$s" = "$c" ] && break
	kill $s; wait $s
done
[ "$s" = "$c" ] && echo reused || echo "not reused: $s for $c"
wait $w; echo "exit=$?"
[ -e /proc/$s ] && echo stranger-alive || echo stranger-gone
flock -n %[7]s true && echo free || echo held
wait
`, shq(e.home), as, shq(script), shq(res), shq(e.holderPath()), shq(e.sdir), shq(e.lockPath()))
		sh := filepath.Join(e.root, "reuse.sh")
		os.WriteFile(sh, []byte(body), 0o644)
		out, err := exec.Command("sudo", "-n", "unshare", "--pid", "--fork", "--mount-proc", "bash", sh).CombinedOutput()
		o := string(out)
		if err != nil {
			t.Fatalf("%s: %v\n%s\n%s", v.name, err, o, read(res+".signin"))
		}
		if !strings.Contains(o, "reused\n") {
			t.Fatalf("%s: the stranger did not get the pid:\n%s", v.name, o)
		}
		if v.loop == "" {
			if !strings.Contains(o, "exit=3\nstranger-alive\nfree\n") {
				t.Errorf("%s:\n%s", v.name, o)
			}
		} else if !strings.Contains(o, "stranger-gone") {
			t.Errorf("%s: it did not spin while the stranger lived:\n%s", v.name, o)
		}
	}
}

func shq(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// needPidNamespace skips (fails, with DRYDOCK_REQUIRE_SUDO) without what a
// pid namespace of the test's own needs: passwordless sudo, setpriv and
// unshare.
func needPidNamespace(t *testing.T) {
	t.Helper()
	if err := exec.Command("sudo", "-n", "true").Run(); err != nil {
		if os.Getenv("DRYDOCK_REQUIRE_SUDO") != "" {
			t.Fatalf("DRYDOCK_REQUIRE_SUDO is set and there is no passwordless sudo, for a pid namespace: %v", err)
		}
		t.Skip("no passwordless sudo, for a pid namespace")
	}
	need(t, "setpriv", "DRYDOCK_REQUIRE_SUDO")
	need(t, "unshare", "DRYDOCK_REQUIRE_SUDO")
}

// asUser is a command prefix, for a script run as root, that runs what
// follows as the test's user in e's environment, by exec: the pid a
// background `<asUser> cmd &` gives is cmd's.
func (e *cmdEnv) asUser() string {
	var envs []string
	for _, kv := range e.env {
		envs = append(envs, shq(kv))
	}
	return fmt.Sprintf("setpriv --reuid=%d --regid=%d --clear-groups env -i %s", os.Getuid(), os.Getgid(), strings.Join(envs, " "))
}

// TestSigninProbeNeverMakesAContenderPrompt: --probe in a tight loop while
// B starts on a free lock, 50 rounds: B is never asked. The control: with A
// holding, B is asked every round, and the probe answers 1 (0 once free).
func TestSigninProbeNeverMakesAContenderPrompt(t *testing.T) {
	e := newSigninEnv(t)
	probe := func() int {
		c := exec.Command(filepath.Join(e.bin, "drydock"), "signin", "--probe")
		c.Env = e.env
		c.Run()
		return c.ProcessState.ExitCode()
	}
	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				probe()
			}
		}
	}()
	for i := 0; i < 50; i++ {
		b := e.signin("")
		bc := e.settledOn(b)
		if strings.Contains(b.output(), prompt) {
			t.Errorf("round %d: B was asked:\n%s", i, b.output())
		}
		e.finish(bc, 0)
		b.wait()
	}
	close(stop)
	wg.Wait()

	if code := probe(); code != 0 {
		t.Errorf("control: the probe on a free lock: %d", code)
	}
	a := e.signin("")
	e.settledOn(a)
	if code := probe(); code != 1 {
		t.Errorf("control: the probe with A holding: %d", code)
	}
	for batch := 0; batch < 5; batch++ {
		var bs []*signin
		for i := 0; i < 10; i++ {
			bs = append(bs, e.signin("n\n"))
		}
		for i, b := range bs {
			if code := b.wait(); code != 73 || !strings.Contains(b.output(), prompt) {
				t.Errorf("control round %d: exit %d\n%s", batch*10+i, code, b.output())
			}
		}
	}
	if !a.running() {
		t.Error("A ended")
	}
}

// TestSigninStartingHolderIsNotOffered: the lock held and the holder naming
// no claude, or a dead wrapper: B says a sign-in is starting and signals
// nothing. The control: a settled A is offered.
func TestSigninStartingHolderIsNotOffered(t *testing.T) {
	e := newSigninEnv(t)
	// A stand-in for the claude a holder names: a process B could signal.
	victim := exec.Command("sleep", "60")
	if err := victim.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { victim.Process.Kill(); victim.Wait() })
	vp := victim.Process.Pid
	dead := exec.Command("true")
	dead.Run()
	dp := dead.Process.Pid

	// One process holding the lock itself: flock(1)'s own child would hold
	// it past a kill of flock.
	held := exec.Command("bash", "-c", `exec 9<>"$1" && flock 9 && exec sleep 60`, "bash", e.lockPath())
	if err := held.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Process.Kill(); held.Wait() })
	hp := held.Process.Pid
	until(t, "the lock held", func() bool { return exec.Command("flock", "-n", e.lockPath(), "true").Run() != nil }, func() string { return "" })

	for name, h := range map[string]string{
		"no claude pid": fmt.Sprintf("id=tty-aa\norigin=tty\nsince=10:00\nwpid=%d\nwstart=%s\n", hp, startTime(t, hp)),
		"a dead wrapper": fmt.Sprintf("id=tty-aa\norigin=tty\nsince=10:00\nwpid=%d\nwstart=1\ncpid=%d\ncstart=%s\n",
			dp, vp, startTime(t, vp)),
	} {
		os.WriteFile(e.holderPath(), []byte(h), 0o600)
		b := e.signin("y\n")
		code := b.wait()
		if code != 73 || !strings.Contains(b.output(), "A sign-in is starting") || strings.Contains(b.output(), prompt) || !live(vp) {
			t.Errorf("%s: exit %d, victim live %v\n%s", name, code, live(vp), b.output())
		}
		if _, err := os.Stat(e.markerPath()); !os.IsNotExist(err) {
			t.Errorf("%s: a marker: %v", name, err)
		}
	}

	// Control: the lock and holder A's own.
	held.Process.Kill()
	held.Wait()
	os.Remove(e.holderPath())
	a := e.signin("")
	e.settledOn(a)
	b := e.signin("n\n")
	if code := b.wait(); code != 73 || !strings.Contains(b.output(), prompt) {
		t.Errorf("control: a settled A was not offered: exit %d\n%s", code, b.output())
	}
}

// TestSigninTwoTakeoversAtOnce: B and C take A over concurrently, 20
// rounds: A is ended by one TERM, one of B or C runs and holds, and the
// other either gave up without signalling or (arriving after the winner
// settled) took the winner over in turn, each claude getting one TERM at
// most. The control is the first round's single TERM to A's claude.
func TestSigninTwoTakeoversAtOnce(t *testing.T) {
	e := newSigninEnv(t)
	a := e.signin("")
	ac := e.settledOn(a)
	gaveUp := 0
	for round := 0; round < 20; round++ {
		b, c := e.signin("", "--takeover"), e.signin("", "--takeover")
		if code := a.wait(); code != 75 {
			t.Fatalf("round %d: A exit %d\n%s", round, code, a.output())
		}
		if got := e.signals(ac); len(got) != 1 {
			t.Fatalf("round %d: A's claude got %v, want one TERM", round, got)
		}
		var winner, loser *signin
		until(t, "one of B and C left", func() bool { return b.running() != c.running() || (!b.running() && !c.running()) },
			func() string { return b.output() + "\n---\n" + c.output() })
		switch {
		case b.running() && !c.running():
			winner, loser = b, c
		case c.running() && !b.running():
			winner, loser = c, b
		default:
			t.Fatalf("round %d: neither runs:\n%s\n---\n%s", round, b.output(), c.output())
		}
		wc := e.settledOn(winner)
		switch code := loser.wait(); code {
		case 1, 73:
			gaveUp++
			o := loser.output()
			if !strings.Contains(o, "taking over") && !strings.Contains(o, "started meanwhile") &&
				!strings.Contains(o, "did not") && !strings.Contains(o, "is starting") {
				t.Errorf("round %d: the loser's words:\n%s", round, o)
			}
		case 75:
			// It won, then the other took it over in turn.
		default:
			t.Errorf("round %d: the loser exit %d\n%s", round, code, loser.output())
		}
		if l := e.liveStandIns(); len(l) != 1 || l[0] != wc {
			t.Fatalf("round %d: stand-ins %v, want the winner's %d", round, l, wc)
		}
		for _, p := range e.startedPids() {
			if n := len(e.signals(p)); n > 1 {
				t.Errorf("round %d: claude %d signalled %d times", round, p, n)
			}
		}
		if _, err := os.Stat(e.markerPath()); !os.IsNotExist(err) {
			t.Errorf("round %d: a marker left: %v", round, err)
		}
		a, ac = winner, wc
	}
	t.Logf("the loser gave up without signalling in %d of 20 rounds", gaveUp)
}

// TestSigninWebTakenOverFromATerminalAndBack: --web is taken over by a
// terminal (75), then takes the terminal's over (75, naming Drydock's page).
// Neither --web run sends SIGNIN-ENDED; the control is the terminal's own
// end, which sends one.
func TestSigninWebTakenOverFromATerminalAndBack(t *testing.T) {
	e := newSigninEnv(t)
	w1 := e.signin("", "--web", "n1-r1")
	e.settledOn(w1)
	if h := e.holder(); h["id"] != "web-n1-r1" || h["origin"] != "web" {
		t.Errorf("the web holder: %v", h)
	}
	tt := e.signin("", "--takeover")
	if code := w1.wait(); code != 75 || !strings.Contains(w1.output(), "from a terminal in the container") {
		t.Errorf("web taken over: exit %d\n%s", code, w1.output())
	}
	e.settledOn(tt)
	w2 := e.signin("y\n", "--web", "n1-r2")
	if code := tt.wait(); code != 75 || !strings.Contains(tt.output(), "started from Drydock's page") {
		t.Errorf("terminal taken over: exit %d\n%s", code, tt.output())
	}
	w2c := e.settledOn(w2)
	e.finish(w2c, 0)
	if code := w2.wait(); code != 0 || e.signinEnded() != 0 {
		t.Errorf("the web sign-in's end: exit %d, SIGNIN-ENDED %d", code, e.signinEnded())
	}

	// Control: a terminal's own end sends one.
	t2 := e.signin("")
	e.finish(e.settledOn(t2), 0)
	if code := t2.wait(); code != 0 || e.signinEnded() != 1 || !strings.Contains(t2.output(), "Drydock is checking it") {
		t.Errorf("control: exit %d, SIGNIN-ENDED %d\n%s", code, e.signinEnded(), t2.output())
	}
}

// TestSigninEndEndsOnlyItsOwn: --end <id> ends only the holder with that
// id; --end-web-except <nonce> only a web holder of another nonce.
func TestSigninEndEndsOnlyItsOwn(t *testing.T) {
	e := newSigninEnv(t)
	end := func(args ...string) {
		t.Helper()
		c := exec.Command(filepath.Join(e.bin, "drydock"), append([]string{"signin"}, args...)...)
		c.Env = e.env
		if out, err := c.CombinedOutput(); err != nil {
			t.Errorf("%v: %v %s", args, err, out)
		}
	}
	a := e.signin("", "--web", "n1-r1")
	e.settledOn(a)
	tt := e.signin("", "--takeover")
	a.wait()
	tc := e.settledOn(tt)
	end("--end", "web-n1-r1")
	time.Sleep(300 * time.Millisecond)
	if !tt.running() || len(e.signals(tc)) != 0 {
		t.Errorf("--end web-n1-r1 touched T: running %v, signals %v", tt.running(), e.signals(tc))
	}
	e.finish(tc, 0)
	tt.wait()

	// Control: while A holds.
	a2 := e.signin("", "--web", "n1-r1")
	e.settledOn(a2)
	end("--end", "web-n1-r1")
	if code := a2.wait(); code != 143 {
		t.Errorf("control: --end of the holder: exit %d\n%s", code, a2.output())
	}

	for _, c := range []struct {
		args  []string
		ended bool
	}{
		{[]string{"--web", "n1-r2"}, true},
		{[]string{"--web", "n2-r1"}, false},
		{nil, false},
	} {
		s := e.signin("", c.args...)
		sc := e.settledOn(s)
		end("--end-web-except", "n2")
		if c.ended {
			if code := s.wait(); code != 143 {
				t.Errorf("--end-web-except n2 of %v: exit %d", c.args, code)
			}
			continue
		}
		time.Sleep(300 * time.Millisecond)
		if !s.running() || len(e.signals(sc)) != 0 {
			t.Errorf("--end-web-except n2 ended %v", c.args)
		}
		e.finish(sc, 0)
		s.wait()
	}
	if e.signinEnded() != 2 {
		t.Errorf("SIGNIN-ENDED %d, want the two terminal ends'", e.signinEnded())
	}
}

// TestSigninRefuses: no recorded folder, no CLAUDE_CONFIG_DIR, or bad
// arguments start no claude (64 for arguments). The control: --probe on the
// same environment answers 0, and a plain sign-in runs.
func TestSigninRefuses(t *testing.T) {
	e := newSigninEnv(t)
	run := func(env []string, args ...string) (string, int) {
		c := exec.Command(filepath.Join(e.bin, "drydock"), args...)
		c.Env = env
		out, _ := c.CombinedOutput()
		return string(out), c.ProcessState.ExitCode()
	}
	for _, args := range [][]string{
		{"signin", "--web"}, {"signin", "--web", "a/b"}, {"signin", "--web", ""}, {"signin", "--bogus", "x"},
		{"signin", "--takeover", "x"}, {"signin", "a", "b", "c"}, {"signin", "--end"}, {"status", "x"},
	} {
		if out, code := run(e.env, args...); code != 64 || !strings.Contains(out, "usage:") {
			t.Errorf("%q: exit %d %s", args, code, out)
		}
	}
	var noCfg []string
	for _, kv := range e.env {
		if !strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") {
			noCfg = append(noCfg, kv)
		}
	}
	if out, code := run(noCfg, "signin"); code != 1 || !strings.Contains(out, "the owner of") {
		t.Errorf("no CLAUDE_CONFIG_DIR: exit %d %s", code, out)
	}
	ff := filepath.Join(e.home, ".local", "state", "drydock", "workspace-folder")
	saved := read(ff)
	os.Remove(ff)
	if out, code := run(e.env, "signin"); code != 1 || !strings.Contains(out, "is not recorded") {
		t.Errorf("no folder: exit %d %s", code, out)
	}
	if n := len(e.startedPids()); n != 0 {
		t.Errorf("a refusal started %d claudes", n)
	}
	os.WriteFile(ff, []byte(saved), 0o600)

	if _, code := run(e.env, "signin", "--probe"); code != 0 {
		t.Errorf("control: --probe: %d", code)
	}
	s := e.signin("")
	sc := e.settledOn(s)
	if read(filepath.Join(e.sdir, "pwd")) != e.folder+"\n" {
		t.Errorf("claude ran in %q, want %s", read(filepath.Join(e.sdir, "pwd")), e.folder)
	}
	e.finish(sc, 0)
	s.wait()
}

// TestSigninHolderChangedWhileAsking: B's prompt is open over A; A ends by
// itself and C starts. B's yes then signals no one — not A's old pid, not C
// — and says another sign-in started. The control: a yes over C, unchanged,
// takes it over.
func TestSigninHolderChangedWhileAsking(t *testing.T) {
	e := newSigninEnv(t)
	a := e.signin("")
	ac := e.settledOn(a)
	b := e.signin("")
	until(t, "B asked", func() bool { return strings.Contains(b.output(), prompt) }, b.output)
	e.finish(ac, 0)
	if code := a.wait(); code != 0 {
		t.Fatalf("A: exit %d\n%s", code, a.output())
	}
	c := e.signin("")
	cc := e.settledOn(c)
	b.in.WriteString("y\n")
	if code := b.wait(); code != 1 || !strings.Contains(b.output(), "another sign-in started meanwhile") {
		t.Errorf("a yes after the holder changed: exit %d\n%s", code, b.output())
	}
	if got := e.signals(ac); len(got) != 0 {
		t.Errorf("A's old claude got %v", got)
	}
	if got := e.signals(cc); len(got) != 0 || !c.running() {
		t.Errorf("C's claude got %v, C running %v", got, c.running())
	}
	if _, err := os.Stat(e.markerPath()); !os.IsNotExist(err) {
		t.Errorf("a marker was left: %v", err)
	}

	// Control: a yes over the holder shown.
	d := e.signin("y\n")
	if code := c.wait(); code != 75 {
		t.Errorf("control: C exit %d\n%s", code, c.output())
	}
	if got := e.signals(cc); len(got) != 1 || got[0] != "TERM" {
		t.Errorf("control: C's claude got %v", got)
	}
	e.settledOn(d)
}

// TestSigninNeedsFlockWait: a flock(1) without -w, as busybox's, refuses the
// sign-in and the probe with a rebuild message and starts no claude. The
// control: util-linux's on the same environment runs one.
func TestSigninNeedsFlockWait(t *testing.T) {
	e := newSigninEnv(t)
	fake := filepath.Join(e.bin, "flock")
	writeExec(t, fake, `#!/bin/sh
for a; do [ "$a" = -w ] && { echo "flock: unrecognized option: w" >&2; exit 1; }; done
PATH=/usr/bin:/bin exec flock "$@"
`)
	for _, args := range [][]string{{"signin"}, {"signin", "--probe"}} {
		// Bounded: a sign-in that skips the check runs its claude, which
		// would wait for the test's own timeout.
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		c := exec.CommandContext(ctx, filepath.Join(e.bin, "drydock"), args...)
		c.Env = e.env
		c.WaitDelay = time.Second
		out, _ := c.CombinedOutput()
		cancel()
		if code := c.ProcessState.ExitCode(); code != 1 || !strings.Contains(string(out), "rebuild the workspace") {
			t.Errorf("%q with busybox's flock: exit %d %s", args, code, out)
		}
	}
	if n := len(e.startedPids()); n != 0 {
		t.Errorf("busybox's flock: %d claudes started", n)
	}

	// Control.
	os.Remove(fake)
	s := e.signin("")
	sc := e.settledOn(s)
	e.finish(sc, 0)
	if code := s.wait(); code != 0 {
		t.Errorf("control: exit %d\n%s", code, s.output())
	}
}

// TestSigninHolderWriteFails: when the holder's second write (naming the
// claude) fails, the claude is ended, the holder removed and the lock free,
// and the sign-in exits 1 with no SIGNIN-ENDED. The control: the same
// stand-in mv, failing nothing, lets a sign-in settle.
func TestSigninHolderWriteFails(t *testing.T) {
	e := newSigninEnv(t)
	fail := filepath.Join(e.sdir, "fail-mv")
	// mv -f <tmp> <holder>: refuse to move a holder naming a claude, once
	// that claude has recorded itself (so its TERM is recorded too).
	writeExec(t, filepath.Join(e.bin, "mv"), `#!/bin/sh
if [ -e "`+fail+`" ] && grep -q '^cpid=' "$2" 2>/dev/null; then
	while [ ! -s "`+filepath.Join(e.sdir, "started")+`" ]; do sleep 0.05; done
	exit 1
fi
PATH=/usr/bin:/bin exec mv "$@"
`)
	os.WriteFile(fail, nil, 0o600)
	s := e.signin("")
	if code := s.wait(); code != 1 || !strings.Contains(s.output(), "the sign-in was ended") {
		t.Errorf("a failed write: exit %d\n%s", code, s.output())
	}
	ps := e.startedPids()
	if len(ps) != 1 || live(ps[0]) || len(e.signals(ps[0])) != 1 || e.signinEnded() != 0 {
		t.Errorf("a failed write: claudes %v, live %v, SIGNIN-ENDED %d", ps, e.liveStandIns(), e.signinEnded())
	}
	if _, err := os.Stat(e.holderPath()); !os.IsNotExist(err) {
		t.Errorf("the holder was left: %v", err)
	}
	p := exec.Command(filepath.Join(e.bin, "drydock"), "signin", "--probe")
	p.Env = e.env
	if err := p.Run(); err != nil {
		t.Errorf("--probe after a failed write: %v, want the lock free", err)
	}

	// Control.
	os.Remove(fail)
	s2 := e.signin("")
	sc := e.settledOn(s2)
	e.finish(sc, 0)
	if code := s2.wait(); code != 0 || len(e.signals(sc)) != 0 {
		t.Errorf("control: exit %d, signals %v\n%s", code, e.signals(sc), s2.output())
	}
}

// TestSigninClaudeStatusIsNotTheWrappers: claude's own 64, 69, 73, 75, 126
// and 127 leave the wrapper as 1, from a terminal and for --web. The control:
// claude's 3 is passed on.
func TestSigninClaudeStatusIsNotTheWrappers(t *testing.T) {
	e := newSigninEnv(t)
	for _, c := range []struct {
		claude, want int
	}{{64, 1}, {69, 1}, {73, 1}, {75, 1}, {126, 1}, {127, 1}, {3, 3}} {
		for _, args := range [][]string{nil, {"--web", "n1-r1"}} {
			s := e.signin("", args...)
			e.finish(e.settledOn(s), c.claude)
			if code := s.wait(); code != c.want {
				t.Errorf("claude's %d (%q): exit %d, want %d\n%s", c.claude, args, code, c.want, s.output())
			}
		}
	}
}

// TestSigninTakeoverNeverSignalsAReusedPid: the claude a prompt showed
// exits, and a stranger of the same user is started at its pid (in a pid
// namespace of the test's own, as reusedPid). A yes then signals no one: the
// stranger lives and the sign-in exits 1. Before the yes, step 2 sees it
// (no marker is written); while the marker is being written (a stand-in mv
// holds that rename until the stranger is in place), step 4 does. The
// control: the same holder, its claude never replaced, is taken over. (bash
// reaps a child it has not waited for, so a process gone is "gone" or Z.)
func TestSigninTakeoverNeverSignalsAReusedPid(t *testing.T) {
	needPidNamespace(t)
	for _, v := range []struct {
		name, act string
	}{
		{"before the yes", "reuse\necho y >&7\n"},
		{"during the marker write", "touch @PAUSEFLAG@\necho y >&7\nbounded '[ -e @PAUSED@ ]'\nreuse\necho go >&5\n"},
		{"control: no reuse", "echo y >&7\nbounded '[ \"$(state $c)\" != S ]'\nwait $c; echo \"victim=$?\"\nkill $p; wait $p\n" +
			"bounded '[ -s @SDIR@/started ]'\necho 0 >@SDIR@/exit\n"},
	} {
		t.Run(v.name, func(t *testing.T) {
			e := newSigninEnv(t)
			r := func(n string) string { return filepath.Join(e.root, n) }
			for _, f := range []string{r("answer"), r("go")} {
				if err := syscall.Mkfifo(f, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			// The lock file the user's, before root touches it.
			if err := os.WriteFile(e.lockPath(), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			// mv -f <tmp> <marker>: logged, and with pause-flag held until
			// the script says go.
			writeExec(t, filepath.Join(e.bin, "mv"), `#!/bin/sh
if [ "$3" = `+shq(e.markerPath())+` ]; then
	echo marker >>`+shq(r("mv.log"))+`
	if [ -e `+shq(r("pause-flag"))+` ]; then
		: >`+shq(r("paused"))+`
		read _ <`+shq(r("go"))+`
	fi
fi
PATH=/usr/bin:/bin exec mv "$@"
`)
			// Run as root in a fresh pid namespace: everything as the
			// test's user but the ns_last_pid write. P holds the lock as a
			// settled holder's wrapper, C is its claude, S the stranger.
			body := `set -u
st() { local s; read -r s </proc/$1/stat; s=${s##*) }; set -- $s; echo "${20}"; }
state() { local s; read -r s 2>/dev/null </proc/$1/stat || { echo gone; return; }; s=${s##*) }; echo "${s%% *}"; }
bounded() { local i; for ((i = 0; i < 400; i++)); do eval "$1" && return 0; sleep 0.05; done; echo "timed out: $1"; exit 1; }
reuse() {
	kill $c; wait $c 2>/dev/null
	local i
	for i in $(seq 100); do
		echo $((c - 1)) >/proc/sys/kernel/ns_last_pid
		@AS@ sleep 1000 &
		s=$!
		[ "$s" = "$c" ] && break
		kill $s; wait $s 2>/dev/null
	done
	[ "$s" = "$c" ] && echo reused || echo "not reused: $s for $c"
}
cd @HOME@
exec 7<>@ANSWER@ 5<>@GO@
@AS@ bash -c 'exec 9<>"$1" && flock 9 && exec sleep 1000' bash @LOCK@ &
p=$!
@AS@ sleep 1000 &
c=$!
s=
bounded '! flock -n @LOCK@ true'
printf 'id=tty-victim\norigin=tty\nsince=10:00\nwpid=%s\nwstart=%s\ncpid=%s\ncstart=%s\n' $p "$(st $p)" $c "$(st $c)" >@HOLDER@
chown @UID@:@GID@ @HOLDER@
@AS@ @DRYDOCK@ signin <@ANSWER@ >@BOUT@ 2>&1 &
b=$!
bounded 'grep -q "sign in here?" @BOUT@'
@ACT@
wait $b; echo "exit=$?"
[ -n "$s" ] && echo "stranger=$(state $s)"
exit 0
`
			body = strings.NewReplacer("@ACT@", v.act).Replace(body)
			body = strings.NewReplacer(
				"@AS@", e.asUser(), "@HOME@", shq(e.home), "@ANSWER@", shq(r("answer")), "@GO@", shq(r("go")),
				"@LOCK@", shq(e.lockPath()), "@HOLDER@", shq(e.holderPath()), "@DRYDOCK@", shq(filepath.Join(e.bin, "drydock")),
				"@BOUT@", shq(r("b.out")), "@SDIR@", shq(e.sdir), "@PAUSEFLAG@", shq(r("pause-flag")), "@PAUSED@", shq(r("paused")),
				"@UID@", strconv.Itoa(os.Getuid()), "@GID@", strconv.Itoa(os.Getgid()),
			).Replace(body)
			sh := r("takeover.sh")
			if err := os.WriteFile(sh, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
			c := exec.Command("sudo", "-n", "unshare", "--pid", "--fork", "--mount-proc", "bash", sh)
			c.WaitDelay = 5 * time.Second
			// sudo relays the TERM; the namespace ends with its pid 1.
			timer := time.AfterFunc(90*time.Second, func() { c.Process.Signal(syscall.SIGTERM) })
			defer timer.Stop()
			out, err := c.CombinedOutput()
			o, bo, mv := string(out), read(r("b.out")), read(r("mv.log"))
			dump := fmt.Sprintf("%s\n--- the sign-in:\n%s\n--- mv.log:\n%s", o, bo, mv)
			if err != nil {
				t.Fatalf("%v\n%s", err, dump)
			}
			if _, err := os.Stat(e.markerPath()); !os.IsNotExist(err) {
				t.Errorf("a marker was left: %v", err)
			}
			switch v.name {
			case "before the yes":
				if !strings.Contains(o, "reused\nexit=1\nstranger=S\n") || !strings.Contains(bo, "another sign-in started meanwhile") || mv != "" {
					t.Errorf("a yes over a reused pid:\n%s", dump)
				}
			case "during the marker write":
				if !strings.Contains(o, "reused\nexit=1\nstranger=S\n") || !strings.Contains(bo, "could not be signalled") || mv != "marker\n" {
					t.Errorf("a pid reused while the marker was written:\n%s", dump)
				}
			default:
				if !strings.Contains(o, "victim=143\nexit=0\n") || mv != "marker\n" || !strings.Contains(bo, "Drydock is checking it") {
					t.Errorf("control: the takeover:\n%s", dump)
				}
			}
		})
	}
}

// TestSigninTakeoverChecksTheClaudeShown: B's prompt shows A's claude C1;
// before the yes the holder, its id unchanged, comes to name C2, both live.
// The yes signals neither and says another sign-in started. The control: a
// yes over the holder as shown ends C1 and takes the lock.
func TestSigninTakeoverChecksTheClaudeShown(t *testing.T) {
	e := newSigninEnv(t)
	sleeper := func() int {
		c := exec.Command("sleep", "60")
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Process.Kill(); c.Wait() })
		return c.Process.Pid
	}
	c1, c2 := sleeper(), sleeper()
	held := exec.Command("bash", "-c", `exec 9<>"$1" && flock 9 && exec sleep 60`, "bash", e.lockPath())
	if err := held.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Process.Kill(); held.Wait() })
	hp := held.Process.Pid
	until(t, "the lock held", func() bool { return exec.Command("flock", "-n", e.lockPath(), "true").Run() != nil }, func() string { return "" })
	holder := func(cp int) []byte {
		return []byte(fmt.Sprintf("id=tty-held\norigin=tty\nsince=10:00\nwpid=%d\nwstart=%s\ncpid=%d\ncstart=%s\n",
			hp, startTime(t, hp), cp, startTime(t, cp)))
	}
	os.WriteFile(e.holderPath(), holder(c1), 0o600)

	b := e.signin("")
	until(t, "B asked", func() bool { return strings.Contains(b.output(), prompt) }, b.output)
	os.WriteFile(e.holderPath(), holder(c2), 0o600)
	b.in.WriteString("y\n")
	if code := b.wait(); code != 1 || !strings.Contains(b.output(), "another sign-in started meanwhile") || !live(c1) || !live(c2) {
		t.Errorf("a yes after the claude changed: exit %d, C1 live %v, C2 live %v\n%s", code, live(c1), live(c2), b.output())
	}
	if _, err := os.Stat(e.markerPath()); !os.IsNotExist(err) {
		t.Errorf("a marker was left: %v", err)
	}

	// Control: the holder as shown.
	os.WriteFile(e.holderPath(), holder(c1), 0o600)
	b2 := e.signin("y\n")
	until(t, "C1 ended", func() bool { return !live(c1) }, b2.output)
	held.Process.Kill()
	held.Wait()
	e.finish(e.settledOn(b2), 0)
	if code := b2.wait(); code != 0 || !live(c2) {
		t.Errorf("control: exit %d, C2 live %v\n%s", code, live(c2), b2.output())
	}
}

// TestSigninZombieClaudeIsNotOffered: the lock held and the holder naming a
// claude that is a zombie (exited, its parent not reaping it), its start
// time as recorded: B says a sign-in is starting and is not asked. The
// control: the same holder naming a live claude is offered.
func TestSigninZombieClaudeIsNotOffered(t *testing.T) {
	e := newSigninEnv(t)
	zf := filepath.Join(e.root, "zombie.pid")
	parent := exec.Command("sh", "-c", `sleep 0.1 & echo $! >"$1"; exec sleep 60`, "sh", zf)
	if err := parent.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { parent.Process.Kill(); parent.Wait() })
	var zp int
	until(t, "a zombie", func() bool {
		zp, _ = strconv.Atoi(strings.TrimSpace(read(zf)))
		b, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", zp))
		s := string(b)
		return zp > 0 && err == nil && strings.HasPrefix(s[strings.LastIndex(s, ") ")+2:], "Z")
	}, func() string { return read(zf) })
	victim := exec.Command("sleep", "60")
	if err := victim.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { victim.Process.Kill(); victim.Wait() })
	vp := victim.Process.Pid

	held := exec.Command("bash", "-c", `exec 9<>"$1" && flock 9 && exec sleep 60`, "bash", e.lockPath())
	if err := held.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Process.Kill(); held.Wait() })
	hp := held.Process.Pid
	until(t, "the lock held", func() bool { return exec.Command("flock", "-n", e.lockPath(), "true").Run() != nil }, func() string { return "" })
	holder := func(cp int) []byte {
		return []byte(fmt.Sprintf("id=tty-aa\norigin=tty\nsince=10:00\nwpid=%d\nwstart=%s\ncpid=%d\ncstart=%s\n",
			hp, startTime(t, hp), cp, startTime(t, cp)))
	}

	os.WriteFile(e.holderPath(), holder(zp), 0o600)
	b := e.signin("n\n")
	if code := b.wait(); code != 73 || !strings.Contains(b.output(), "A sign-in is starting") || strings.Contains(b.output(), prompt) {
		t.Errorf("a zombie claude: exit %d\n%s", code, b.output())
	}

	// Control.
	os.WriteFile(e.holderPath(), holder(vp), 0o600)
	b2 := e.signin("n\n")
	if code := b2.wait(); code != 73 || !strings.Contains(b2.output(), prompt) || !live(vp) {
		t.Errorf("control: a live claude was not offered: exit %d\n%s", code, b2.output())
	}
}
