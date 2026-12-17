// Package feature holds the Go tests of the Feature's Claude Code scripts
// (per-workspace-claude design, stage 2): the claude shim and the
// drydock-session wrapper, run on the host against stand-ins — never a real
// Claude Code, never a login — and, where tmux is installed, the wrapper in a
// real tmux session the way Drydock will start it. The Feature's other
// clients are tested from internal/broker and by the Feature's own scenarios.
package feature

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"
)

const (
	src      = "src/drydock"
	testUUID = "0c7b4d27-9596-4e46-8092-03d200d0e524"
	// canary is a secret value: it must reach claude's environment and no
	// process's argv, no file the wrapper writes, and no tmux option.
	canary = "DDFEATURECANARYa8f3c1"
)

func need(t *testing.T, tool, require string) string {
	t.Helper()
	p, err := exec.LookPath(tool)
	if err != nil {
		if require != "" && os.Getenv(require) != "" {
			t.Fatalf("%s is set and %s is not installed", require, tool)
		}
		t.Skipf("%s is not installed", tool)
	}
	return p
}

func abs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func read(p string) string {
	b, _ := os.ReadFile(p)
	return string(b)
}

func writeExec(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// standin is NOT Claude Code: a stand-in for the binary the shim or the
// wrapper runs. --version prints "0.0.0 (standin)"; any other call is one run
// by STANDIN_PLAN ("seconds:status" entries, the Nth run using the Nth, the
// last repeating), recording in $STANDIN_DIR its pid, argv (one per line) and
// $0. SIGTERM records TERM and exits 0, as a clean Remote Control teardown.
const standin = `#!/bin/sh
set -u
if [ "${1:-}" = --version ]; then echo "0.0.0 (standin)"; exit 0; fi
d=${STANDIN_DIR:?}
mkdir -p "$d"
n=$(($(cat "$d/count" 2>/dev/null || echo 0) + 1))
echo "$n" >"$d/count"
echo "$$" >"$d/pid.$n"
echo "$0" >"$d/zero.$n"
for a in "$@"; do printf '%s\n' "$a"; done >"$d/argv.$n"
plan=${STANDIN_PLAN:-0:0}
entry=$(printf '%s\n' "$plan" | tr ',' '\n' | sed -n "${n}p")
[ -n "$entry" ] || entry=$(printf '%s\n' "$plan" | tr ',' '\n' | tail -n 1)
sleep "${entry%%:*}" &
nap=$!
trap 'kill "$nap" 2>/dev/null; echo TERM >"$d/term.$n"; exit 0' TERM
wait "$nap"
exit "${entry#*:}"
`

// environ reads a running process's environment from /proc.
func environ(t *testing.T, pid string) map[string]string {
	t.Helper()
	b, err := os.ReadFile("/proc/" + strings.TrimSpace(pid) + "/environ")
	if err != nil {
		t.Fatalf("environ of %s: %v", pid, err)
	}
	env := map[string]string{}
	for _, kv := range strings.Split(string(b), "\x00") {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return env
}

func until(t *testing.T, what string, cond func() bool, dump func() string) {
	t.Helper()
	for i := 0; i < 300; i++ {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s\n%s", what, dump())
}

// TestShellcheck lints the scripts this mode adds, and the probe. The
// control is a script with an unquoted expansion, which must fail.
func TestShellcheck(t *testing.T) {
	sc := need(t, "shellcheck", "DRYDOCK_REQUIRE_SHELLCHECK")
	bad := filepath.Join(t.TempDir(), "bad.sh")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\nrm -rf $1/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if exec.Command(sc, bad).Run() == nil {
		t.Fatal("control: shellcheck passed an unquoted expansion")
	}
	for _, f := range []string{"per-workspace/claude-shim", "per-workspace/drydock-session", "per-workspace/drydock",
		"per-workspace/signin-reminder.sh", "bin/drydock-probe"} {
		shell := "sh"
		if f == "per-workspace/drydock" {
			shell = "bash" // the sign-in's wait loop needs bash's wait and traps
		}
		if out, err := exec.Command(sc, "-s", shell, filepath.Join(src, f)).CombinedOutput(); err != nil {
			t.Errorf("shellcheck %s: %v\n%s", f, err, out)
		}
	}
}

// ---- the shim ----------------------------------------------------------------------

type shimEnv struct {
	t                   *testing.T
	dir, home, cfg, bin string
	pinned, standinDir  string
}

func newShim(t *testing.T) *shimEnv {
	t.Helper()
	need(t, "sh", "")
	s := &shimEnv{t: t, dir: t.TempDir()}
	s.home = filepath.Join(s.dir, "home")
	s.cfg = filepath.Join(s.dir, "cfg")
	s.bin = filepath.Join(s.dir, "bin")
	s.standinDir = filepath.Join(s.dir, "standin")
	for _, d := range []string{s.home, s.cfg, s.bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s.pinned = filepath.Join(s.dir, "pinned", "9.9.9", "claude")
	writeExec(t, s.pinned, standin)
	for _, n := range []string{"claude", "drydock-claude-which"} {
		if err := os.Symlink(abs(t, filepath.Join(src, "per-workspace", "claude-shim")), filepath.Join(s.bin, n)); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

func (s *shimEnv) vol(rel string) string { return filepath.Join(s.cfg, "drydock-install", rel) }

func (s *shimEnv) env(extra ...string) []string {
	return append([]string{"PATH=" + s.bin + ":/usr/bin:/bin", "HOME=" + s.home, "CLAUDE_CONFIG_DIR=" + s.cfg,
		"DRYDOCK_CLAUDE_PINNED=" + s.pinned, "STANDIN_DIR=" + s.standinDir}, extra...)
}

func (s *shimEnv) run(name string, extra ...string) (string, string, error) {
	s.t.Helper()
	cmd := exec.Command(filepath.Join(s.bin, name), "a b", "c")
	cmd.Env = s.env(extra...)
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	return strings.TrimSpace(o.String()), e.String(), err
}

// A fresh volume: the links are made into drydock-install/, the pinned build
// runs (the fallback), with the arguments as given; a second run counts its
// own links.
func TestShimFreshVolume(t *testing.T) {
	s := newShim(t)
	w, _, err := s.run("drydock-claude-which")
	if err != nil || w != "fallback 9.9.9 "+s.pinned+" (no version in the volume yet)" {
		t.Fatalf("which = %q, %v", w, err)
	}
	for _, l := range []struct{ link, target string }{
		{filepath.Join(s.home, ".local/share/claude"), s.vol("share")},
		{filepath.Join(s.home, ".local/state/claude"), s.vol("state")},
	} {
		if got, err := os.Readlink(l.link); err != nil || got != l.target {
			t.Errorf("%s -> %q (%v), want %s", l.link, got, err, l.target)
		}
	}
	if _, err := os.Lstat(filepath.Join(s.home, ".local/bin")); !os.IsNotExist(err) {
		t.Errorf("the shim touched ~/.local/bin: %v", err)
	}
	if _, _, err := s.run("claude"); err != nil {
		t.Fatal(err)
	}
	if got := read(filepath.Join(s.standinDir, "argv.1")); got != "a b\nc\n" {
		t.Fatalf("the pinned build got %q", got)
	}
	_, tr, _ := s.run("drydock-claude-which", "DRYDOCK_SHIM_TRACE=1")
	if strings.Count(tr, "found own link") != 2 || strings.Contains(tr, "made link") {
		t.Fatalf("second run's trace:\n%s", tr)
	}
}

// The version rule (decision 17): the installer's launcher, if it names a
// version in the volume; else the highest exact X.Y.Z that is a non-empty
// executable; run by the link's path, never the volume's.
func TestShimChoosesTheVersion(t *testing.T) {
	s := newShim(t)
	s.run("drydock-claude-which")
	versions := s.vol("share/versions")
	writeExec(t, filepath.Join(versions, "1.2.3"), standin)
	writeExec(t, filepath.Join(versions, "1.10.0"), standin)
	writeExec(t, filepath.Join(versions, "1.11.0.tmp.42.1700000000000.1"), standin)
	if err := os.WriteFile(filepath.Join(versions, "2.0.0"), nil, 0o755); err != nil { // the installer's empty placeholder
		t.Fatal(err)
	}
	link := filepath.Join(s.home, ".local/share/claude/versions")
	if w, _, _ := s.run("drydock-claude-which"); w != "volume 1.10.0 "+link+"/1.10.0" {
		t.Fatalf("highest: which = %q", w)
	}
	s.run("claude")
	if got := strings.TrimSpace(read(filepath.Join(s.standinDir, "zero.1"))); got != link+"/1.10.0" {
		t.Fatalf("claude ran %q: not by the link's path", got)
	}
	bin := filepath.Join(s.home, ".local/bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(bin, "claude")
	for _, c := range []struct{ target, want string }{
		{link + "/1.2.3", "volume 1.2.3"},
		{s.vol("share/versions/1.2.3"), "volume 1.2.3"},
		{link + "/2.0.0", "volume 1.10.0"},    // an empty placeholder: the highest instead
		{"/elsewhere/9.0.0", "volume 1.10.0"}, // not in the volume
	} {
		os.Remove(launcher)
		if err := os.Symlink(c.target, launcher); err != nil {
			t.Fatal(err)
		}
		if w, _, _ := s.run("drydock-claude-which"); !strings.HasPrefix(w, c.want+" ") {
			t.Errorf("launcher -> %s: which = %q, want %s", c.target, w, c.want)
		}
	}
}

// Anything already at a link's place is the image's: left alone, and the
// pinned build runs, marked as the fallback.
func TestShimLeavesTheImagesOwn(t *testing.T) {
	s := newShim(t)
	own := filepath.Join(s.home, ".local/share/claude")
	if err := os.MkdirAll(own, 0o755); err != nil {
		t.Fatal(err)
	}
	w, _, _ := s.run("drydock-claude-which")
	if !strings.HasPrefix(w, "fallback 9.9.9 ") || !strings.Contains(w, "is the image's own") {
		t.Fatalf("a directory: which = %q", w)
	}
	if _, err := os.Stat(s.vol("share")); !os.IsNotExist(err) {
		t.Fatalf("the volume was written: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(s.home, ".local/state/claude")); !os.IsNotExist(err) {
		t.Fatalf("the state link was made beside the image's own share: %v", err)
	}
	os.Remove(own)
	if err := os.Symlink("/elsewhere", own); err != nil {
		t.Fatal(err)
	}
	if w, _, _ := s.run("drydock-claude-which"); !strings.Contains(w, "is a link elsewhere") {
		t.Fatalf("a link elsewhere: which = %q", w)
	}
}

// A uid that does not own the volume runs the pinned build and writes nothing.
// The control is TestShimFreshVolume, the same shim on a volume it owns.
func TestShimNotTheOwner(t *testing.T) {
	s := newShim(t)
	var notMine string
	for _, d := range []string{"/usr/share", "/usr", "/etc"} {
		if fi, err := os.Stat(d); err == nil && fi.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
			notMine = d
			break
		}
	}
	if notMine == "" {
		t.Skip("no directory here owned by another uid")
	}
	cmd := exec.Command(filepath.Join(s.bin, "drydock-claude-which"))
	cmd.Env = []string{"PATH=" + s.bin + ":/usr/bin:/bin", "HOME=" + s.home, "CLAUDE_CONFIG_DIR=" + notMine, "DRYDOCK_CLAUDE_PINNED=" + s.pinned}
	out, err := cmd.Output()
	if err != nil || !strings.Contains(string(out), "does not own the volume") || !strings.HasPrefix(string(out), "fallback ") {
		t.Fatalf("which = %q, %v", out, err)
	}
	if _, err := os.Lstat(filepath.Join(s.home, ".local")); !os.IsNotExist(err) {
		t.Fatalf("it made something under HOME: %v", err)
	}
}

// Eight first runs at once: every one succeeds and agrees, the losers meet
// EEXIST and count the winner's link as their own, and nothing is made
// inside the volume through a link.
func TestShimRace(t *testing.T) {
	s := newShim(t)
	var wg sync.WaitGroup
	outs, traces, errs := make([]string, 8), make([]string, 8), make([]error, 8)
	for i := range outs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			outs[i], traces[i], errs[i] = s.run("drydock-claude-which", "DRYDOCK_SHIM_TRACE=1", "DRYDOCK_SHIM_RACE_SLEEP=0.5")
		}(i)
	}
	wg.Wait()
	all := strings.Join(traces, "")
	for i := range outs {
		if errs[i] != nil || outs[i] != outs[0] || !strings.HasPrefix(outs[i], "fallback ") {
			t.Fatalf("run %d: %q %v (run 0: %q)\n%s", i, outs[i], errs[i], outs[0], all)
		}
	}
	if m, e := strings.Count(all, "made link"), strings.Count(all, "EEXIST: link"); m != 2 || e != 14 {
		t.Fatalf("made %d links, %d EEXIST; want 2 and 14\n%s", m, e, all)
	}
	for _, d := range []string{"share", "state"} {
		if ents, _ := os.ReadDir(s.vol(d)); len(ents) != 0 {
			t.Errorf("%s holds %v: a link was made through a link", d, ents)
		}
	}
}

// The shim runs claude with DISABLE_AUTOUPDATER and CLAUDE_ENV_FILE unset,
// whatever the image or the Feature's major 1 set (decision 6, decision 11):
// asserted on the running process's /proc/<pid>/environ, for the fallback
// and for the volume's install alike. The control is the shim's other
// variables, which reach the same process unchanged.
func TestShimUnsetsTheUpdaterVariables(t *testing.T) {
	s := newShim(t)
	for _, volume := range []bool{false, true} {
		if volume {
			writeExec(t, s.vol("share/versions/1.0.0"), standin)
		}
		os.RemoveAll(s.standinDir)
		cmd := exec.Command(filepath.Join(s.bin, "claude"))
		cmd.Env = s.env(append([]string{"STANDIN_PLAN=20:0", "DISABLE_AUTOUPDATER=1", "CLAUDE_ENV_FILE=/usr/local/drydock/etc/claude-env.sh", "KEPT=yes"},
			remoteControlKillers...)...)
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		until(t, "the stand-in", func() bool { return read(filepath.Join(s.standinDir, "pid.1")) != "" }, func() string { return "" })
		env := environ(t, read(filepath.Join(s.standinDir, "pid.1")))
		cmd.Process.Signal(syscall.SIGTERM)
		cmd.Wait()
		for _, k := range append([]string{"DISABLE_AUTOUPDATER", "CLAUDE_ENV_FILE"}, killerNames()...) {
			if v, ok := env[k]; ok {
				t.Errorf("volume %v: claude runs with %s=%q", volume, k, v)
			}
		}
		if env["KEPT"] != "yes" || env["CLAUDE_CONFIG_DIR"] != s.cfg {
			t.Errorf("volume %v: control: the other variables did not reach claude: %v", volume, env)
		}
	}
}

// ---- the wrapper -------------------------------------------------------------------

type wrapperRun struct {
	t                        *testing.T
	dir, state, standin, cfg string
	bin, stderr              string
	cmd                      *exec.Cmd
	done                     chan error
}

// wrapperBin is a PATH directory holding the real drydock-secrets, a stub
// drydock-broker answering GET-SECRETS with the canary (or, down, failing as
// the real client does with no socket), the stand-in as claude, and a which.
func wrapperBin(t *testing.T, dir string, down bool) string {
	t.Helper()
	bin := filepath.Join(dir, "bin")
	secrets, err := os.ReadFile(filepath.Join(src, "bin", "drydock-secrets"))
	if err != nil {
		t.Fatal(err)
	}
	writeExec(t, filepath.Join(bin, "drydock-secrets"), string(secrets))
	stub := "#!/bin/sh\nprintf 'OK count=2\\nDDTEST_CANARY " + canary + "\\nDDTEST_QUOTED %s\\nEND\\n' \"it's a value\"\n"
	if down {
		stub = "#!/bin/sh\necho \"drydock: ${DRYDOCK_BROKER_FOR:-GitHub access} unavailable: no broker socket at /run/drydock/broker.sock\" >&2\nexit 69\n"
	}
	writeExec(t, filepath.Join(bin, "drydock-broker"), stub)
	writeExec(t, filepath.Join(bin, "claude"), standin)
	writeExec(t, filepath.Join(bin, "drydock-claude-which"), "#!/bin/sh\necho 'volume 2.1.347 /home/vscode/.local/share/claude/versions/2.1.347'\n")
	return bin
}

func startWrapper(t *testing.T, down bool, setup func(w *wrapperRun), env ...string) *wrapperRun {
	t.Helper()
	need(t, "sh", "")
	w := &wrapperRun{t: t, dir: t.TempDir(), done: make(chan error, 1)}
	w.state = filepath.Join(w.dir, "state")
	w.standin = filepath.Join(w.dir, "standin")
	w.cfg = filepath.Join(w.dir, "cfg")
	w.bin = wrapperBin(t, w.dir, down)
	if setup != nil {
		setup(w)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	w.cmd = exec.CommandContext(ctx, abs(t, filepath.Join(src, "per-workspace", "drydock-session")), testUUID, "the name")
	w.cmd.Env = append([]string{
		"PATH=" + w.bin + ":/usr/bin:/bin",
		"HOME=" + w.dir,
		"DRYDOCK_SESSION_DIR=" + w.state,
		"STANDIN_DIR=" + w.standin,
		"CLAUDE_CONFIG_DIR=" + w.cfg,
		"DRYDOCK_SESSION_SLEEP=true",
	}, env...)
	w.stderr = filepath.Join(w.dir, "stderr")
	errf, err := os.Create(w.stderr)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { errf.Close() })
	w.cmd.Stderr = errf
	// A process group of its own, so what the wrapper leaves behind can be
	// found by its group, never by a system-wide search.
	w.cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	if err := w.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { w.done <- w.cmd.Wait() }()
	return w
}

func (w *wrapperRun) wait() int {
	w.t.Helper()
	select {
	case err := <-w.done:
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		} else if err != nil {
			w.t.Fatalf("wrapper: %v", err)
		}
		return 0
	case <-time.After(25 * time.Second):
		w.t.Fatalf("the wrapper did not exit within 25 s; log:\n%s", read(filepath.Join(w.state, "log")))
		return -1
	}
}

// group lists the live processes in the wrapper's process group (its pid,
// set by Setpgid), read from /proc/<pid>/stat: never a system-wide search.
func (w *wrapperRun) group() []string {
	pgid := strconv.Itoa(w.cmd.Process.Pid)
	stats, _ := filepath.Glob("/proc/[0-9]*/stat")
	var out []string
	for _, p := range stats {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		// pid (comm) state ppid pgrp …; comm may hold spaces, so split
		// after its closing parenthesis.
		s := string(b)
		i := strings.LastIndexByte(s, ')')
		if i < 0 {
			continue
		}
		f := strings.Fields(s[i+1:])
		if len(f) > 2 && f[2] == pgid && f[0] != "Z" {
			out = append(out, strings.TrimSpace(s[:i+1]))
		}
	}
	return out
}

// noneLeft asserts that nothing of the wrapper's is left running after it
// exited — a sleep it backgrounded, say — and kills, by pid, anything that
// is, so a failing run leaves nothing behind either.
func (w *wrapperRun) noneLeft() {
	w.t.Helper()
	var left []string
	for i := 0; i < 20; i++ {
		if left = w.group(); len(left) == 0 {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	w.t.Errorf("left running in the wrapper's process group after End: %v", left)
	for _, p := range left {
		if pid, err := strconv.Atoi(strings.Fields(p)[0]); err == nil {
			syscall.Kill(pid, syscall.SIGKILL)
		}
	}
}

func (w *wrapperRun) until(what string, cond func() bool) {
	w.t.Helper()
	until(w.t, what, cond, func() string { return "log:\n" + read(filepath.Join(w.state, "log")) })
}

func (w *wrapperRun) stateIs(s string) bool {
	return strings.TrimSpace(read(filepath.Join(w.state, "state"))) == s
}

// transcript writes <cfg>/projects/<dir>/<id>.jsonl.
func (w *wrapperRun) transcript(dir, id string) {
	w.t.Helper()
	p := filepath.Join(w.cfg, "projects", dir, id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// New session: --session-id with the name, the version file holds claude
// --version and which, a /exit (0) ends it; the child has the secrets in its
// environment, quoted values intact, and DISABLE_AUTOUPDATER and
// CLAUDE_ENV_FILE unset by the wrapper itself (the stand-in is claude here,
// not the shim).
func TestWrapperNewSessionRecordsAndPassesSecrets(t *testing.T) {
	w := startWrapper(t, false, nil, "STANDIN_PLAN=3:0", "DISABLE_AUTOUPDATER=1", "CLAUDE_ENV_FILE=/x")
	w.until("the stand-in", func() bool { return read(filepath.Join(w.standin, "pid.1")) != "" })
	env := environ(t, read(filepath.Join(w.standin, "pid.1")))
	if rc := w.wait(); rc != 0 || !w.stateIs("ended") {
		t.Fatalf("exit %d, state %q", rc, read(filepath.Join(w.state, "state")))
	}
	if got, want := read(filepath.Join(w.standin, "argv.1")), "--session-id\n"+testUUID+"\n--remote-control\nthe name\n"; got != want {
		t.Fatalf("argv %q, want %q", got, want)
	}
	if got := read(filepath.Join(w.state, "version")); got != "0.0.0 (standin)\nvolume 2.1.347 /home/vscode/.local/share/claude/versions/2.1.347\n" {
		t.Fatalf("version record %q", got)
	}
	if env["DDTEST_CANARY"] != canary || env["DDTEST_QUOTED"] != "it's a value" {
		t.Errorf("control: the secrets did not reach claude's environment: %q %q", env["DDTEST_CANARY"], env["DDTEST_QUOTED"])
	}
	for _, k := range []string{"DISABLE_AUTOUPDATER", "CLAUDE_ENV_FILE"} {
		if _, ok := env[k]; ok {
			t.Errorf("claude runs with %s set", k)
		}
	}
	for _, f := range []string{"state", "version", "log"} {
		if strings.Contains(read(filepath.Join(w.state, f)), canary) {
			t.Errorf("the wrapper's %s holds a secret value", f)
		}
	}
	if fi, err := os.Stat(w.state); err != nil || fi.Mode().Perm() != 0o700 {
		t.Errorf("the session directory: %v %v; want 0700", fi, err)
	}
}

// Decision 12: until <uuid>.jsonl exists, --session-id (even beside an older
// conversation's transcript: a New session whose first claude crashes before
// its transcript starts the same new conversation again); once it exists,
// --continue.
func TestWrapperChoosesByTranscript(t *testing.T) {
	w := startWrapper(t, false, func(w *wrapperRun) { w.transcript("-ws", "11111111-1111-4111-8111-111111111111") },
		"STANDIN_PLAN=0:1,1:1,0:0")
	w.until("run 2", func() bool { return read(filepath.Join(w.standin, "argv.2")) != "" })
	if got := read(filepath.Join(w.standin, "argv.2")); !strings.HasPrefix(got, "--session-id\n"+testUUID+"\n") {
		t.Fatalf("run 2 with no <uuid>.jsonl, beside an older transcript: %q", got)
	}
	w.transcript("-ws", testUUID)
	if rc := w.wait(); rc != 0 {
		t.Fatalf("exit %d", rc)
	}
	if got := read(filepath.Join(w.standin, "argv.3")); got != "--continue\n--remote-control\nthe name\n" {
		t.Fatalf("run 3 once <uuid>.jsonl exists: %q", got)
	}
}

// Decision 14: a broker outage parks, open, with the secrets line's and the
// wrapper's sentence; claude never starts; End ends it.
func TestWrapperOutageParksOpen(t *testing.T) {
	w := startWrapper(t, true, nil)
	w.until("parked", func() bool { return w.stateIs("parked") })
	time.Sleep(300 * time.Millisecond)
	select {
	case err := <-w.done:
		t.Fatalf("the wrapper exited on 69 (%v): its tmux session would take the message with it", err)
	default:
	}
	if _, err := os.Stat(filepath.Join(w.standin, "count")); !os.IsNotExist(err) {
		t.Fatal("claude started without its secrets")
	}
	for _, want := range []string{"drydock: secrets unavailable: no broker socket", "drydock-session: parked: the session could not start, because its secrets could not be fetched"} {
		if !strings.Contains(read(w.stderr), want) {
			t.Errorf("the pane lacks %q: %s", want, read(w.stderr))
		}
	}
	if err := w.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if rc := w.wait(); rc != 0 || !w.stateIs("ended") {
		t.Fatalf("End while parked: exit %d, state %q", rc, read(filepath.Join(w.state, "state")))
	}
	w.noneLeft()
}

// 69 after the fetch marker is claude's own status: a crash, resumed. The
// control is the outage above, which parks.
func TestWrapper69AfterTheFetchIsACrash(t *testing.T) {
	w := startWrapper(t, false, nil, "STANDIN_PLAN=0:69,0:0")
	if rc := w.wait(); rc != 0 {
		t.Fatalf("exit %d; log:\n%s", rc, read(filepath.Join(w.state, "log")))
	}
	log := read(filepath.Join(w.state, "log"))
	if !strings.Contains(log, "exit 1 status=69") || !strings.Contains(log, "backoff 2s after crash 1 of 5") || strings.Contains(log, "parked") {
		t.Fatalf("log:\n%s", log)
	}
}

// The budget counts consecutive crashes: the fifth parks, open; a run that
// lasts the reset time starts the count again (the control: with the reset
// at 1 s and each run lasting 1 s, ten crashes never park).
func TestWrapperParksOnTheFifthCrash(t *testing.T) {
	w := startWrapper(t, false, nil, "STANDIN_PLAN=0:1")
	w.until("parked", func() bool { return w.stateIs("parked") })
	if n := strings.TrimSpace(read(filepath.Join(w.standin, "count"))); n != "5" {
		t.Fatalf("parked after %s runs", n)
	}
	if !strings.Contains(read(w.stderr), "parked: claude crashed 5 times in a row (last exit status 1)") {
		t.Fatalf("stderr: %s", read(w.stderr))
	}
	_ = w.cmd.Process.Signal(syscall.SIGTERM)
	if rc := w.wait(); rc != 0 || !w.stateIs("ended") {
		t.Fatalf("End while parked: exit %d", rc)
	}
	w.noneLeft()

	c := startWrapper(t, false, nil, "STANDIN_PLAN=1:1,1:1,1:1,1:1,1:1,1:1,1:1,0:0", "DRYDOCK_SESSION_RESET_AFTER=1")
	if rc := c.wait(); rc != 0 || strings.Contains(read(filepath.Join(c.state, "log")), "parked") {
		t.Fatalf("control: long runs parked: exit %d; log:\n%s", rc, read(filepath.Join(c.state, "log")))
	}
}

// End lands in the window between a wait loop's `stopping` check (or the job's
// start) and the recording of the job it then waits on: the trap runs with no
// child to kill. The wrapper's test-only gap variables hold that window open
// (the trap runs when the gap's sleep ends), so the signal lands in it every
// time. The wrapper must still end promptly, not wait out the hour's sleep, the
// long backoff or the 20 s claude (until Drydock's escalation SIGKILLs it).
func TestWrapperEndInTheGapBeforeTheJobIsRecorded(t *testing.T) {
	cases := []struct {
		name, state string
		env         []string
	}{
		{"hold", "parked", []string{"STANDIN_PLAN=0:1", "DRYDOCK_SESSION_TEST_HOLD_GAP=2"}},
		{"backoff", "backoff", []string{"STANDIN_PLAN=0:1", "DRYDOCK_SESSION_SLEEP=sleep", "DRYDOCK_SESSION_BACKOFF_START=60", "DRYDOCK_SESSION_TEST_BACKOFF_GAP=2"}},
		{"start", "running", []string{"STANDIN_PLAN=20:0", "DRYDOCK_SESSION_TEST_START_GAP=2"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := startWrapper(t, false, nil, c.env...)
			w.until(c.state, func() bool { return w.stateIs(c.state) })
			start := time.Now()
			if err := w.cmd.Process.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			if rc := w.wait(); rc != 0 || !w.stateIs("ended") {
				t.Fatalf("End in the gap: exit %d, state %q", rc, read(filepath.Join(w.state, "state")))
			}
			// The gap is 2 s; the control is that the gap really was held open.
			if d := time.Since(start); d > 5*time.Second || d < time.Second {
				t.Fatalf("End took %v, want the 2 s gap and no more than 5 s", d)
			}
			w.noneLeft()
		})
	}
}

// End session: SIGTERM stops the loop and reaches claude, promptly.
func TestWrapperEndForwardsSIGTERM(t *testing.T) {
	w := startWrapper(t, false, nil, "STANDIN_PLAN=20:0")
	w.until("the stand-in running", func() bool { return read(filepath.Join(w.standin, "pid.1")) != "" })
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	if err := w.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if rc := w.wait(); rc != 0 {
		t.Fatalf("exit %d", rc)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("End took %v", d)
	}
	if strings.TrimSpace(read(filepath.Join(w.standin, "term.1"))) != "TERM" || !w.stateIs("ended") {
		t.Fatalf("term.1 %q, state %q", read(filepath.Join(w.standin, "term.1")), read(filepath.Join(w.state, "state")))
	}
	w.noneLeft()
}

func TestWrapperRefusesBadArguments(t *testing.T) {
	need(t, "sh", "")
	bin := abs(t, filepath.Join(src, "per-workspace", "drydock-session"))
	for _, args := range [][]string{
		{}, {testUUID}, {testUUID, ""}, {"not-a-uuid", "n"}, {strings.ToUpper(testUUID), "n"}, {testUUID, "n", "extra"},
	} {
		cmd := exec.Command(bin, args...)
		cmd.Env = []string{"PATH=/usr/bin:/bin", "DRYDOCK_SESSION_DIR=" + t.TempDir()}
		if err := cmd.Run(); err == nil || cmd.ProcessState.ExitCode() != 64 {
			t.Errorf("args %q: %v, want exit 64", args, err)
		}
	}
}

// ---- in tmux, as Drydock starts it ------------------------------------------------

// TestSessionDirMustBeItsOwn: a session directory that is a link (or another
// uid's) is refused, and the wrapper stays open saying why rather than run
// with state it cannot record; claude never starts. The control: a directory
// of its own, left 0755 by someone, is made 0700 and used.
func TestSessionDirMustBeItsOwn(t *testing.T) {
	own := startWrapper(t, false, func(w *wrapperRun) {
		if err := os.MkdirAll(w.state, 0o755); err != nil {
			t.Fatal(err)
		}
	}, "STANDIN_PLAN=0:0")
	if rc := own.wait(); rc != 0 || !own.stateIs("ended") {
		t.Fatalf("control: exit %d, state %q", rc, read(filepath.Join(own.state, "state")))
	}
	if fi, _ := os.Stat(own.state); fi.Mode().Perm() != 0o700 {
		t.Errorf("control: the directory is %v, want 0700", fi.Mode().Perm())
	}

	w := startWrapper(t, false, func(w *wrapperRun) {
		target := filepath.Join(w.dir, "elsewhere")
		if err := os.MkdirAll(target, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, w.state); err != nil {
			t.Fatal(err)
		}
	}, "STANDIN_PLAN=0:0")
	until(t, "the refusal", func() bool { return strings.Contains(read(w.stderr), "is not this user's own directory") },
		func() string { return read(w.stderr) })
	time.Sleep(300 * time.Millisecond)
	select {
	case err := <-w.done:
		t.Fatalf("the wrapper exited (%v): its pane would take the message with it", err)
	default:
	}
	if _, err := os.Stat(filepath.Join(w.standin, "count")); !os.IsNotExist(err) {
		t.Error("claude started with nowhere to record state")
	}
	if _, err := os.Stat(filepath.Join(w.dir, "elsewhere", "state")); !os.IsNotExist(err) {
		t.Error("state was written through the link")
	}
	// Control for noneLeft below: while it stays open, the group holds the
	// wrapper and the sleep it waits on, so an empty group after End means
	// they went, not that the search finds nothing.
	if g := w.group(); len(g) < 2 {
		t.Fatalf("control: the wrapper's group holds %v, want the wrapper and its sleep", g)
	}
	w.cmd.Process.Signal(syscall.SIGTERM)
	if rc := w.wait(); rc != 0 {
		t.Errorf("End: exit %d", rc)
	}
	w.noneLeft()
}

// TestCtrlCKeepsAParkedSessionOpen: Ctrl-C typed into the pane, as the
// operator might at a parked session's message, does not end it: the wrapper
// ignores INT and QUIT, so the session and its message stay, and End still
// ends it. Mutation-checked: without the wrapper's `trap ” INT QUIT` the
// session is gone after the keys.
func TestCtrlCKeepsAParkedSessionOpen(t *testing.T) {
	tmux := need(t, "tmux", "DRYDOCK_REQUIRE_TMUX")
	root := t.TempDir()
	bin := wrapperBin(t, root, true) // no broker: parks
	stateDir, standinDir := filepath.Join(root, "session"), filepath.Join(root, "standin")
	sock := filepath.Join(root, "tmux.sock")
	env := []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + root, "CLAUDE_CONFIG_DIR=" + filepath.Join(root, "cfg"),
		"TERM=xterm", "DRYDOCK_SESSION_DIR=" + stateDir, "STANDIN_DIR=" + standinDir}
	tm := func(args ...string) (string, error) {
		cmd := exec.Command(tmux, append([]string{"-S", sock}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	t.Cleanup(func() { tm("kill-server") })
	if out, err := tm("new-session", "-d", "-s", "drydock", "-c", root, "--",
		abs(t, filepath.Join(src, "per-workspace", "drydock-session")), testUUID, "the name"); err != nil {
		t.Fatalf("tmux new-session: %v\n%s", err, out)
	}
	pane := func() string { o, _ := tm("capture-pane", "-p", "-t", "drydock"); return o }
	until(t, "parked", func() bool { return strings.TrimSpace(read(filepath.Join(stateDir, "state"))) == "parked" }, pane)
	for _, key := range []string{"C-c", "C-\\", "C-c"} {
		if out, err := tm("send-keys", "-t", "drydock", key); err != nil {
			t.Fatalf("send-keys %s: %v %s", key, err, out)
		}
		time.Sleep(200 * time.Millisecond)
	}
	if _, err := tm("has-session", "-t", "drydock"); err != nil {
		t.Fatalf("Ctrl-C ended the parked session; log:\n%s", read(filepath.Join(stateDir, "log")))
	}
	if p := pane(); !strings.Contains(p, "drydock-session: parked") {
		t.Errorf("the pane lost its message:\n%s", p)
	}
	if s := strings.TrimSpace(read(filepath.Join(stateDir, "state"))); s != "parked" {
		t.Errorf("state %q after Ctrl-C", s)
	}
	// Control: End still ends it.
	pp, _ := tm("list-panes", "-t", "drydock", "-F", "#{pane_pid}")
	wpid, err := strconv.Atoi(strings.TrimSpace(pp))
	if err != nil {
		t.Fatalf("pane pid %q", pp)
	}
	syscall.Kill(wpid, syscall.SIGTERM)
	until(t, "End", func() bool { _, err := tm("has-session", "-t", "drydock"); return err != nil }, pane)
}

// TestSessionInTmux starts the wrapper as Drydock will — tmux new-session by
// argv, no shell string, no secret in argv or -e — with the shim as claude
// and the stand-in as its pinned build, from a tmux server whose environment
// carries DISABLE_AUTOUPDATER and CLAUDE_ENV_FILE (an image, or the
// Feature's major 1, may set them). Then:
//
//   - the running claude's /proc/<pid>/environ holds the secrets (the
//     positive control) and neither DISABLE_AUTOUPDATER nor CLAUDE_ENV_FILE,
//     though the tmux server's global environment still has both;
//   - the canary is in no process's /proc/<pid>/cmdline, in no tmux option or
//     environment, and in no file under the test's root (the canary sweep);
//   - End (SIGTERM to the wrapper, the pane's process) ends the session and
//     the tmux session with it.
func TestSessionInTmux(t *testing.T) {
	tmux := need(t, "tmux", "DRYDOCK_REQUIRE_TMUX")
	root := t.TempDir()
	bin := wrapperBin(t, root, false)
	// The shim is claude, as the Feature installs it; the stand-in is the
	// pinned build it falls back to on a fresh volume.
	os.Remove(filepath.Join(bin, "claude"))
	os.Remove(filepath.Join(bin, "drydock-claude-which"))
	for _, n := range []string{"claude", "drydock-claude-which"} {
		if err := os.Symlink(abs(t, filepath.Join(src, "per-workspace", "claude-shim")), filepath.Join(bin, n)); err != nil {
			t.Fatal(err)
		}
	}
	pinned := filepath.Join(root, "pinned", "9.9.9", "claude")
	writeExec(t, pinned, standin)
	session := abs(t, filepath.Join(src, "per-workspace", "drydock-session"))
	home, cfg, folder := filepath.Join(root, "home"), filepath.Join(root, "cfg"), filepath.Join(root, "ws")
	stateDir, standinDir := filepath.Join(root, "session"), filepath.Join(root, "standin")
	for _, d := range []string{home, cfg, folder} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	sock := filepath.Join(root, "tmux.sock")
	env := []string{
		"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + home, "CLAUDE_CONFIG_DIR=" + cfg, "TERM=xterm",
		"DRYDOCK_CLAUDE_PINNED=" + pinned, "DRYDOCK_SESSION_DIR=" + stateDir, "STANDIN_DIR=" + standinDir,
		"STANDIN_PLAN=60:0",
		// The Feature's major 1 set these in containerEnv; 2 sets neither.
		"DISABLE_AUTOUPDATER=1", "CLAUDE_ENV_FILE=/usr/local/drydock/etc/claude-env.sh",
	}
	tm := func(args ...string) (string, error) {
		cmd := exec.Command(tmux, append([]string{"-S", sock}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	t.Cleanup(func() { tm("kill-server") })
	argv := []string{"new-session", "-d", "-s", "drydock", "-c", folder, "--", session, testUUID, "the name"}
	if out, err := tm(argv...); err != nil {
		t.Fatalf("tmux new-session: %v\n%s", err, out)
	}
	until(t, "claude running", func() bool { return read(filepath.Join(standinDir, "pid.1")) != "" },
		func() string { o, _ := tm("capture-pane", "-p", "-t", "drydock"); return o })
	pid := read(filepath.Join(standinDir, "pid.1"))
	got := environ(t, pid)
	if got["DDTEST_CANARY"] != canary {
		t.Fatalf("control: the secret did not reach claude: %v", got)
	}
	for _, k := range []string{"DISABLE_AUTOUPDATER", "CLAUDE_ENV_FILE"} {
		if v, ok := got[k]; ok {
			t.Errorf("claude in tmux runs with %s=%q", k, v)
		}
	}
	if out, _ := tm("show-environment", "-g"); !strings.Contains(out, "DISABLE_AUTOUPDATER=1") || !strings.Contains(out, "CLAUDE_ENV_FILE=") {
		t.Errorf("control: the tmux server's environment lacks the variables the session unset:\n%s", out)
	}
	if got := strings.TrimSpace(read(filepath.Join(standinDir, "zero.1"))); got != pinned {
		t.Errorf("the shim ran %q, want the pinned build %q", got, pinned)
	}
	if !strings.Contains(read(filepath.Join(stateDir, "version")), "fallback 9.9.9 "+pinned) {
		t.Errorf("version record %q", read(filepath.Join(stateDir, "version")))
	}

	// The sweep: argv of every process, tmux's view of itself, every file.
	procs, _ := filepath.Glob("/proc/[0-9]*/cmdline")
	var seen int
	for _, p := range procs {
		b, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		seen++
		if bytes.Contains(b, []byte(canary)) {
			t.Errorf("%s holds the secret: %q", p, b)
		}
	}
	if seen == 0 {
		t.Fatal("control: no /proc/*/cmdline could be read")
	}
	if b, _ := os.ReadFile("/proc/" + strings.TrimSpace(pid) + "/cmdline"); !bytes.Contains(b, []byte(testUUID)) {
		t.Errorf("control: claude's own cmdline %q lacks its uuid: the sweep reads the wrong thing", b)
	}
	for _, q := range [][]string{{"show-environment", "-g"}, {"show-environment", "-t", "drydock"}, {"show-options", "-g"}, {"list-panes", "-a", "-F", "#{pane_start_command}"}} {
		if out, _ := tm(q...); strings.Contains(out, canary) {
			t.Errorf("tmux %v holds the secret", q)
		}
	}
	filepath.Walk(root, func(p string, fi os.FileInfo, err error) error {
		if err == nil && fi.Mode().IsRegular() && strings.Contains(read(p), canary) && !strings.HasSuffix(p, "drydock-broker") {
			t.Errorf("%s holds the secret", p)
		}
		return nil
	})

	// End: SIGTERM to the pane's process, the wrapper.
	pp, err := tm("list-panes", "-t", "drydock", "-F", "#{pane_pid}")
	if err != nil {
		t.Fatal(err)
	}
	wpid, err := strconv.Atoi(strings.TrimSpace(pp))
	if err != nil {
		t.Fatalf("pane pid %q", pp)
	}
	if err := syscall.Kill(wpid, syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	until(t, "the tmux session ending", func() bool { _, err := tm("has-session", "-t", "drydock"); return err != nil },
		func() string { return read(filepath.Join(stateDir, "log")) })
	if s := strings.TrimSpace(read(filepath.Join(stateDir, "state"))); s != "ended" || strings.TrimSpace(read(filepath.Join(standinDir, "term.1"))) != "TERM" {
		t.Errorf("after End: state %q, claude saw %q", s, read(filepath.Join(standinDir, "term.1")))
	}
}
