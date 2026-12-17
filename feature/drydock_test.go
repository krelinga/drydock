package feature

// The Feature's `drydock` command and the interactive shells'
// sign-in reminder (per-workspace-claude design, decision 20), run on the
// host: the real scripts, the real drydock-broker client over a stand-in
// broker socket, and — where tmux is installed — a real tmux server of the
// test's own (TMUX_TMPDIR), with a stand-in as claude. Never Claude Code,
// never a login.

import (
	"bufio"
	"bytes"
	"context"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/pty"
)

// standInBroker is a broker socket answering each request line from
// answers, recording every line; a line in hold is read and never answered.
type standInBroker struct {
	sock string
	mu   sync.Mutex
	got  []string
	ans  map[string]string
	hold map[string]bool
}

func newStandInBroker(t *testing.T) *standInBroker {
	t.Helper()
	d, err := os.MkdirTemp("", "dd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(d) })
	b := &standInBroker{sock: filepath.Join(d, "broker.sock"), ans: map[string]string{}, hold: map[string]bool{}}
	ln, err := net.Listen("unix", b.sock)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	t.Cleanup(func() { close(done); ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				line, _ := bufio.NewReader(c).ReadString('\n')
				line = strings.TrimSuffix(line, "\n")
				b.mu.Lock()
				b.got = append(b.got, line)
				a, hold := b.ans[line], b.hold[line]
				b.mu.Unlock()
				if hold {
					<-done
					return
				}
				if a == "" {
					a = "ERR reason=bad_request\n"
				}
				c.Write([]byte(a))
			}()
		}
	}()
	return b
}

func (b *standInBroker) set(line, answer string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.ans[line] = answer
}

func (b *standInBroker) lines() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return slices.Clone(b.got)
}

// cmdEnv is a container as the `drydock` command sees it: a home whose
// recorded workspace folder is folder, a config directory the user owns, a
// PATH holding the command, the real broker client and a stand-in claude,
// and a tmux default server of the test's own.
type cmdEnv struct {
	t                                  *testing.T
	root, home, cfg, folder, bin, sdir string
	tmuxDir                            string
	broker                             *standInBroker
	env                                []string
}

// signinStandIn is NOT Claude Code: the sign-in's claude, recording where
// it ran and staying until $SIGNIN_DIR/exit appears (the operator's /exit).
const signinStandIn = `#!/bin/sh
pwd >"$SIGNIN_DIR/pwd"
while [ ! -e "$SIGNIN_DIR/exit" ]; do sleep 0.05; done
`

func newCmdEnv(t *testing.T) *cmdEnv {
	t.Helper()
	need(t, "sh", "")
	root, err := os.MkdirTemp("", "ddc") // short: tmux's socket path is limited
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	e := &cmdEnv{t: t, root: root, home: filepath.Join(root, "home"), cfg: filepath.Join(root, "cfg"),
		folder: filepath.Join(root, "ws", "alpha"), bin: filepath.Join(root, "bin"), sdir: filepath.Join(root, "signin"),
		tmuxDir: filepath.Join(root, "t"), broker: newStandInBroker(t)}
	for _, d := range []string{e.home, e.cfg, e.folder, e.bin, e.sdir, e.tmuxDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	state := filepath.Join(e.home, ".local", "state", "drydock")
	if err := os.MkdirAll(state, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(state, "workspace-folder"), []byte(e.folder+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, from := range map[string]string{"drydock": "per-workspace/drydock", "drydock-broker": "bin/drydock-broker",
		"drydock-probe": "bin/drydock-probe", "drydock-secrets": "bin/drydock-secrets"} {
		if err := os.Symlink(abs(t, filepath.Join(src, from)), filepath.Join(e.bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	writeExec(t, filepath.Join(e.bin, "claude"), signinStandIn)
	e.env = []string{"PATH=" + e.bin + ":/usr/bin:/bin", "HOME=" + e.home, "CLAUDE_CONFIG_DIR=" + e.cfg,
		"TMUX_TMPDIR=" + e.tmuxDir, "DRYDOCK_BROKER_SOCK=" + e.broker.sock, "SIGNIN_DIR=" + e.sdir,
		"TERM=xterm-256color", "LANG=C.UTF-8"}
	t.Cleanup(func() { e.tm("kill-server") })
	return e
}

// tm runs tmux on the test's default server.
func (e *cmdEnv) tm(args ...string) (string, error) {
	cmd := exec.Command("tmux", args...)
	cmd.Env = e.env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (e *cmdEnv) has(session string) bool {
	_, err := e.tm("has-session", "-t", "="+session)
	return err == nil
}

// clients lists the server's clients as their sessions.
func (e *cmdEnv) clients() []string {
	out, err := e.tm("list-clients", "-F", "#{client_session}")
	if err != nil {
		return nil
	}
	return strings.Fields(out)
}

// onPTY runs argv on a terminal of its own, as a VS Code terminal would.
// done carries the process's exit; drained is closed once the reader has
// seen the terminal's end, so every byte the process wrote is in out.
type ptyRun struct {
	mu      sync.Mutex
	out     bytes.Buffer
	done    chan error
	drained chan struct{}
}

func (p *ptyRun) output() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.out.String()
}

func (e *cmdEnv) onPTY(env []string, argv ...string) *ptyRun {
	e.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	e.t.Cleanup(cancel)
	name := argv[0]
	if _, err := os.Stat(filepath.Join(e.bin, name)); err == nil {
		name = filepath.Join(e.bin, name) // the command under test, not one on the host's PATH
	}
	cmd := exec.CommandContext(ctx, name, argv[1:]...)
	cmd.Env = env
	cmd.Dir = e.home
	m, err := pty.Start(cmd, 120, 40)
	if err != nil {
		e.t.Fatal(err)
	}
	e.t.Cleanup(func() { m.Close() })
	p := &ptyRun{done: make(chan error, 1), drained: make(chan struct{})}
	go func() {
		defer close(p.drained)
		buf := make([]byte, 4096)
		for {
			n, err := m.Read(buf)
			p.mu.Lock()
			p.out.Write(buf[:n])
			p.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	go func() { p.done <- cmd.Wait() }()
	return p
}

// wait returns the process's exit once its output has been read to the
// terminal's end. The exit alone is not enough: the reader can still be
// behind the last bytes written (as `drydock signin`'s closing line was,
// after tmux's teardown), and output() would then miss them.
func (p *ptyRun) wait(t *testing.T) error {
	t.Helper()
	deadline := time.After(30 * time.Second)
	var err error
	select {
	case err = <-p.done:
	case <-deadline:
		t.Fatalf("still running after 30 s:\n%s", p.output())
	}
	p.done <- err // for running()
	select {
	case <-p.drained:
	case <-deadline:
		t.Fatalf("exited (%v), but its terminal still open after 30 s:\n%s", err, p.output())
	}
	return err
}

func (p *ptyRun) running() bool {
	select {
	case err := <-p.done:
		p.done <- err
		return false
	default:
		return true
	}
}

// TestDrydockSigninAsksOnceItEnds: `drydock signin` runs claude in the
// sign-in's tmux session (signin), in the recorded workspace folder, with
// its status line off; while it runs nothing is asked, and once the
// operator's /exit ends it, exactly one request, SIGNIN-ENDED, asks Drydock
// to look. A sign-in detached (Ctrl-b d) has not ended: the command says so
// and asks nothing — not when it detaches, and not when the detached
// session later ends, since nothing was left waiting on it. The control for
// that silence is the ended sign-in's one request, in the same function.
func TestDrydockSigninAsksOnceItEnds(t *testing.T) {
	need(t, "tmux", "DRYDOCK_REQUIRE_TMUX")
	need(t, "socat", "DRYDOCK_REQUIRE_TRANSPORTS")
	e := newCmdEnv(t)
	e.broker.set("SIGNIN-ENDED", "OK\n")

	p := e.onPTY(e.env, "drydock", "signin")
	until(t, "the sign-in attached", func() bool { return slices.Equal(e.clients(), []string{"signin"}) }, p.output)
	until(t, "claude running", func() bool { return read(filepath.Join(e.sdir, "pwd")) != "" }, p.output)
	if got := strings.TrimSpace(read(filepath.Join(e.sdir, "pwd"))); got != e.folder {
		t.Errorf("claude ran in %q, want the workspace folder %q", got, e.folder)
	}
	if out, _ := e.tm("show-options", "-t", "=signin:", "status"); strings.TrimSpace(out) != "status off" {
		t.Errorf("the sign-in's status line: %q", out)
	}
	if got := e.broker.lines(); len(got) != 0 {
		t.Fatalf("asked %v while the sign-in runs", got)
	}
	os.WriteFile(filepath.Join(e.sdir, "exit"), nil, 0o600)
	if err := p.wait(t); err != nil {
		t.Fatalf("drydock signin: %v\n%s", err, p.output())
	}
	if got := e.broker.lines(); !slices.Equal(got, []string{"SIGNIN-ENDED"}) {
		t.Fatalf("control: requests %v, want one SIGNIN-ENDED", got)
	}
	if !strings.Contains(p.output(), "the session starts by itself") {
		t.Errorf("output:\n%s", p.output())
	}

	// Detached: still running, nothing asked.
	os.Remove(filepath.Join(e.sdir, "exit"))
	os.Remove(filepath.Join(e.sdir, "pwd"))
	p = e.onPTY(e.env, "drydock", "signin")
	until(t, "the sign-in attached again", func() bool { return slices.Equal(e.clients(), []string{"signin"}) }, p.output)
	if out, err := e.tm("detach-client", "-s", "=signin"); err != nil {
		t.Fatalf("detach: %v %s", err, out)
	}
	if err := p.wait(t); err != nil {
		t.Fatalf("drydock signin, detached: %v\n%s", err, p.output())
	}
	if !e.has("signin") || !strings.Contains(p.output(), "still running, detached") {
		t.Fatalf("after a detach: session %v, output:\n%s", e.has("signin"), p.output())
	}
	os.WriteFile(filepath.Join(e.sdir, "exit"), nil, 0o600)
	until(t, "the detached sign-in ending", func() bool { return !e.has("signin") }, p.output)
	time.Sleep(300 * time.Millisecond)
	if got := e.broker.lines(); len(got) != 1 {
		t.Errorf("requests %v: a detached sign-in asked", got)
	}
}

// TestDrydockSigninInsideTmux: from a shell inside a tmux client of the same
// server, `drydock signin` switches that client to the sign-in — never a
// nested client — and asks once when it ends. A second client attached to
// the same sign-in (the web's Sign in, whose relay must end for its own
// check to run) ends with it, as does this one: neither is moved to another
// session (a session option such as detach-on-destroy off would move both,
// and a web terminal moved onto the drydock session would never end, its
// /exit button then ending the conversation). Mutation-checked: setting
// detach-on-destroy off on the sign-in fails it.
func TestDrydockSigninInsideTmux(t *testing.T) {
	need(t, "tmux", "DRYDOCK_REQUIRE_TMUX")
	need(t, "socat", "DRYDOCK_REQUIRE_TRANSPORTS")
	e := newCmdEnv(t)
	e.broker.set("SIGNIN-ENDED", "OK\n")
	// Another session, as a running conversation would be, for a moved
	// client to land on.
	for _, s := range []string{"drydock", "outer"} {
		if out, err := e.tm("new-session", "-d", "-s", s, "-x", "120", "-y", "40", "sh"); err != nil {
			t.Fatalf("%s: %v %s", s, err, out)
		}
	}
	c := e.onPTY(e.env, "tmux", "attach-session", "-t", "=outer")
	until(t, "the outer client", func() bool { return slices.Equal(e.clients(), []string{"outer"}) }, c.output)
	if out, err := e.tm("send-keys", "-t", "=outer:", "drydock signin", "Enter"); err != nil {
		t.Fatalf("send-keys: %v %s", err, out)
	}
	pane := func() string { o, _ := e.tm("capture-pane", "-p", "-t", "=outer:"); return o }
	until(t, "the client switched to the sign-in", func() bool { return slices.Equal(e.clients(), []string{"signin"}) }, pane)
	web := e.onPTY(e.env, "tmux", "attach-session", "-t", "=signin")
	until(t, "the second client", func() bool { return slices.Equal(e.clients(), []string{"signin", "signin"}) }, web.output)
	if got := e.broker.lines(); len(got) != 0 {
		t.Fatalf("asked %v while the sign-in runs", got)
	}
	os.WriteFile(filepath.Join(e.sdir, "exit"), nil, 0o600)
	until(t, "the request", func() bool { return len(e.broker.lines()) > 0 }, pane)
	if got := e.broker.lines(); !slices.Equal(got, []string{"SIGNIN-ENDED"}) {
		t.Errorf("requests %v, want one SIGNIN-ENDED", got)
	}
	time.Sleep(300 * time.Millisecond)
	if got := e.clients(); len(got) != 0 {
		t.Errorf("clients %v after the sign-in ended: moved, not ended", got)
	}
	for name, p := range map[string]*ptyRun{"the second client": web, "this client": c} {
		if p.running() {
			t.Errorf("%s is still attached after the sign-in ended", name)
		}
	}
	if p := pane(); !strings.Contains(p, "tmux attach -t '=outer' returns here") {
		t.Errorf("no way back said:\n%s", p)
	}
}

// TestDrydockSigninRefuses: no recorded folder, or a user who does not own
// the config directory, starts no sign-in at all (the positive control is
// TestDrydockSigninAsksOnceItEnds).
func TestDrydockSigninRefuses(t *testing.T) {
	need(t, "tmux", "DRYDOCK_REQUIRE_TMUX")
	e := newCmdEnv(t)
	for _, c := range []struct{ name, env, says string }{
		{"no folder", "HOME=" + filepath.Join(e.root, "empty-home"), "the workspace folder is not recorded"},
		{"not the owner", "CLAUDE_CONFIG_DIR=/", "sign in as the workspace's user"},
		{"no config dir", "CLAUDE_CONFIG_DIR=", "sign in as the workspace's user"},
	} {
		name := c.name
		cmd := exec.Command(filepath.Join(e.bin, "drydock"), "signin")
		cmd.Env = append(slices.Clone(e.env), c.env)
		cmd.Dir = e.home
		out, err := cmd.CombinedOutput()
		if err == nil || !strings.Contains(string(out), c.says) || e.has("signin") || len(e.broker.lines()) != 0 {
			t.Errorf("%s: %v, sign-in started %v, asked %v\n%s", name, err, e.has("signin"), e.broker.lines(), out)
		}
	}
}

// TestDrydockAttach: with no session it says so in one line naming drydock
// signin and starts nothing; with one it prints the detach hint, attaches
// with the status line off, and a detach leaves the session running; from
// inside a tmux of the same server it switches the client, never nesting.
// It asks the broker nothing.
func TestDrydockAttach(t *testing.T) {
	need(t, "tmux", "DRYDOCK_REQUIRE_TMUX")
	e := newCmdEnv(t)

	cmd := exec.Command(filepath.Join(e.bin, "drydock"), "attach")
	cmd.Env = e.env
	out, err := cmd.CombinedOutput()
	if err == nil || strings.Count(strings.TrimSpace(string(out)), "\n") != 0 || !strings.Contains(string(out), "drydock signin") {
		t.Errorf("no session: %v %q", err, out)
	}
	if _, err := e.tm("list-sessions"); err == nil {
		t.Error("no session: a tmux server was started")
	}

	if out, err := e.tm("new-session", "-d", "-s", "drydock", "sleep 600"); err != nil {
		t.Fatalf("the session: %v %s", err, out)
	}
	p := e.onPTY(e.env, "drydock", "attach")
	until(t, "attached", func() bool { return slices.Equal(e.clients(), []string{"drydock"}) }, p.output)
	// The hint is printed before the client attaches, but the reader may not
	// have taken it off the terminal yet when tmux lists the client.
	until(t, "the hint before attaching", func() bool {
		o := p.output()
		return strings.Contains(o, "Ctrl-b then d") && strings.Contains(o, "/exit ends the session itself")
	}, p.output)
	if out, _ := e.tm("show-options", "-t", "=drydock:", "status"); strings.TrimSpace(out) != "status off" {
		t.Errorf("the session's status line: %q", out)
	}
	e.tm("detach-client", "-s", "=drydock")
	if err := p.wait(t); err != nil || !e.has("drydock") {
		t.Errorf("after a detach: %v, session %v", err, e.has("drydock"))
	}

	// Inside tmux: switch-client, one client.
	if out, err := e.tm("new-session", "-d", "-s", "outer", "-x", "120", "-y", "40", "sh"); err != nil {
		t.Fatalf("outer: %v %s", err, out)
	}
	c := e.onPTY(e.env, "tmux", "attach-session", "-t", "=outer")
	until(t, "the outer client", func() bool { return slices.Equal(e.clients(), []string{"outer"}) }, c.output)
	e.tm("send-keys", "-t", "=outer:", "drydock attach", "Enter")
	pane := func() string { o, _ := e.tm("capture-pane", "-p", "-t", "=outer:"); return o }
	until(t, "switched to the session", func() bool { return slices.Equal(e.clients(), []string{"drydock"}) }, pane)
	time.Sleep(300 * time.Millisecond)
	if got := e.clients(); len(got) != 1 {
		t.Errorf("clients %v: a nested attach", got)
	}
	if got := e.broker.lines(); len(got) != 0 {
		t.Errorf("attach asked the broker %v", got)
	}
}

// TestDrydockStatus: the recorded state, read with one GET-CLAUDE, said
// plainly; a refusal (an old Drydock still in the shared mode) or no socket
// is exit 69 with the client's one line.
func TestDrydockStatus(t *testing.T) {
	need(t, "socat", "DRYDOCK_REQUIRE_TRANSPORTS")
	e := newCmdEnv(t)
	run := func(env []string) (string, string, int) {
		cmd := exec.Command(filepath.Join(e.bin, "drydock"), "status")
		cmd.Env = env
		var o, se bytes.Buffer
		cmd.Stdout, cmd.Stderr = &o, &se
		err := cmd.Run()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		}
		return o.String(), se.String(), code
	}
	for answer, want := range map[string]string{
		"OK signin=signed_in session=running checked_at=2026-12-17T09:30:00Z\n": "Claude Code sign-in: signed in (checked 2026-12-17T09:30:00Z)\n" +
			"Session:             running. Join it: drydock attach\n",
		"OK signin=signed_out session=none checked_at=2026-12-17T09:30:00Z\n": "Claude Code sign-in: not signed in (checked 2026-12-17T09:30:00Z). Run: drydock signin\n" +
			"Session:             none running. Run drydock signin: once it ends signed in, the session starts\n",
		"OK signin=none session=none checked_at=none\n": "Claude Code sign-in: not checked yet\n" +
			"Session:             none running. Run drydock signin: once it ends signed in, the session starts\n",
		"OK signin=no_organization session=parked checked_at=2026-12-17T09:30:00Z\n": "Claude Code sign-in: signed in without an organization (checked 2026-12-17T09:30:00Z), so Remote Control cannot run. Run: drydock signin\n" +
			"Session:             parked. drydock attach shows why; Restart session in Drydock tries again\n",
	} {
		e.broker.set("GET-CLAUDE", answer)
		if out, se, code := run(e.env); out != want || se != "" || code != 0 {
			t.Errorf("%q:\n%s%s(exit %d), want\n%s", answer, out, se, code, want)
		}
	}
	e.broker.set("GET-CLAUDE", "ERR reason=shared_mode\n")
	if out, se, code := run(e.env); out != "" || code != 69 || !strings.Contains(se, "shared_mode") {
		t.Errorf("an old Drydock in the shared mode: %q %q exit %d", out, se, code)
	}
	if out, se, code := run(append(slices.Clone(e.env), "DRYDOCK_BROKER_SOCK="+filepath.Join(e.root, "none.sock"))); out != "" || code != 69 || !strings.Contains(se, "no broker socket") {
		t.Errorf("no socket: %q %q exit %d", out, se, code)
	}
	if got := e.broker.lines(); len(got) != 5 || slices.ContainsFunc(got, func(l string) bool { return l != "GET-CLAUDE" }) {
		t.Errorf("requests %v, want GET-CLAUDE alone", got)
	}
}

// TestProbeRecordsTheWorkspaceFolder: the postStartCommand records the
// folder it runs in for drydock signin, whatever feature.env says: with
// Feature 2's CLAUDE_MODE line and with none (the probe no longer reads it).
// The control is the file absent before each run.
func TestProbeRecordsTheWorkspaceFolder(t *testing.T) {
	need(t, "socat", "DRYDOCK_REQUIRE_TRANSPORTS")
	for name, conf := range map[string]string{
		"CLAUDE_MODE=per-workspace": "REQUIRE_BROKER=false\nCLAUDE_MODE=per-workspace\n",
		"no CLAUDE_MODE line":       "REQUIRE_BROKER=false\n",
	} {
		e := newCmdEnv(t)
		file := filepath.Join(e.home, ".local", "state", "drydock", "workspace-folder")
		os.Remove(file)
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatalf("%s: control: %s is there before the probe: %v", name, file, err)
		}
		path := filepath.Join(e.root, "feature.env")
		os.WriteFile(path, []byte(conf), 0o644)
		cmd := exec.Command(filepath.Join(e.bin, "drydock-probe"))
		cmd.Env = append(slices.Clone(e.env), "DRYDOCK_FEATURE_ENV="+path)
		cmd.Dir = e.folder
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: probe: %v %s", name, err, out)
		}
		if got := strings.TrimSpace(read(file)); got != e.folder {
			t.Errorf("%s: recorded %q, want %q", name, got, e.folder)
		}
	}
}

// ---- the reminder ------------------------------------------------------------------

// reminderEnv is a shell's startup that sources the reminder, as the
// Feature's lines in the system bashrc and /etc/profile.d do.
func reminderRC(t *testing.T, e *cmdEnv) string {
	t.Helper()
	rc := filepath.Join(e.root, "rc")
	body := ". " + abs(t, filepath.Join(src, "per-workspace", "signin-reminder.sh")) + "\nPS1='PROMPT> '\n"
	if err := os.WriteFile(rc, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return rc
}

const reminderLine = "Claude Code isn't signed in for this workspace. Run: drydock signin"

// interactive starts an interactive bash on a terminal whose startup
// sources the reminder, and returns what it printed before its prompt and
// how long that took.
func interactive(t *testing.T, e *cmdEnv, env []string, rc string) (string, time.Duration) {
	t.Helper()
	began := time.Now()
	p := e.onPTY(env, "bash", "--noprofile", "--rcfile", rc, "-i")
	until(t, "the prompt", func() bool { return strings.Contains(p.output(), "PROMPT> ") }, p.output)
	took := time.Since(began)
	out := p.output()
	return out[:strings.Index(out, "PROMPT> ")], took
}

// TestReminderOnlyInAnInteractiveTerminalShell: an interactive bash on a
// terminal prints the one line when Drydock says signed_out (and a
// no-organization line for no_organization), and nothing when signed in.
// In the same function, the silences: a non-interactive shell; an
// interactive one with no terminal; and the agent's command shape — the
// wrapper's secrets line then a command, in a shell whose startup sources
// the reminder — where the command still runs with nothing prepended and the
// reminder never even asks (the line's GET-SECRETS is the only request).
func TestReminderOnlyInAnInteractiveTerminalShell(t *testing.T) {
	need(t, "bash", "")
	need(t, "socat", "DRYDOCK_REQUIRE_TRANSPORTS")
	need(t, "timeout", "")
	e := newCmdEnv(t)
	rc := reminderRC(t, e)
	e.broker.set("GET-CLAUDE", "OK signin=signed_out session=none checked_at=none\n")
	e.broker.set("GET-SECRETS", "OK count=1\nDDTEST_REMINDER value\nEND\n")

	if out, _ := interactive(t, e, e.env, rc); !strings.Contains(out, reminderLine) || strings.Count(out, "drydock signin") != 1 {
		t.Fatalf("control: an interactive terminal shell, signed out, printed %q", out)
	}
	e.broker.set("GET-CLAUDE", "OK signin=no_organization session=none checked_at=none\n")
	if out, _ := interactive(t, e, e.env, rc); !strings.Contains(out, "has no organization") {
		t.Errorf("no organization: %q", out)
	}
	e.broker.set("GET-CLAUDE", "OK signin=signed_in session=running checked_at=none\n")
	if out, _ := interactive(t, e, e.env, rc); strings.Contains(out, "drydock signin") {
		t.Errorf("signed in: %q", out)
	}
	e.broker.set("GET-CLAUDE", "OK signin=signed_out session=none checked_at=none\n")
	asked := len(e.broker.lines())

	line := secretsLine(t)
	for name, argv := range map[string][]string{
		// BASH_ENV: the reminder sourced by a non-interactive shell's
		// startup, the worst place it could be.
		"non-interactive":                 {"bash", "-c", "echo after"},
		"interactive, no terminal":        {"bash", "--rcfile", rc, "-i", "-c", "echo after"},
		"the secrets line then a command": {"bash", "-c", line + "\necho after"},
		"a login shell, the secrets line": {"bash", "-l", "-c", line + "\necho after"},
	} {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = append(slices.Clone(e.env), "BASH_ENV="+rc)
		cmd.Stdin = strings.NewReader("")
		raw, err := cmd.CombinedOutput()
		// bash's own complaint, -i with no terminal, is not the reminder's.
		var out string
		for _, l := range strings.SplitAfter(string(raw), "\n") {
			if !strings.HasPrefix(l, "bash: cannot set terminal process group") && l != "bash: no job control in this shell\n" {
				out += l
			}
		}
		if err != nil || out != "after\n" {
			t.Errorf("%s: %v, output %q; want the command alone", name, err, out)
		}
	}
	// On a terminal, but not interactive: a script run from a terminal, and
	// the secrets line then a command run there, whose startup sources the
	// reminder (a login shell's /etc/profile.d does).
	for name, script := range map[string]string{
		"a script on a terminal":                         "echo after",
		"the secrets line then a command, on a terminal": line + "\necho after",
	} {
		p := e.onPTY(append(slices.Clone(e.env), "BASH_ENV="+rc), "bash", "-c", script)
		if err := p.wait(t); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if out := strings.ReplaceAll(p.output(), "\r\n", "\n"); out != "after\n" {
			t.Errorf("%s: output %q; want the command alone", name, out)
		}
	}
	for _, l := range e.broker.lines()[asked:] {
		if l != "GET-SECRETS" {
			t.Errorf("a shell that is no interactive terminal asked %q", l)
		}
	}
	if n := len(e.broker.lines()) - asked; n != 3 {
		t.Errorf("control: the secrets line asked %d times, want three (it ran)", n)
	}
}

// secretsLine is the one line drydock-session runs before each start of
// claude to fetch the session's secrets, read from the wrapper itself so the
// tests above run the text the wrapper does.
func secretsLine(t *testing.T) string {
	t.Helper()
	const want = `eval "$(drydock-secrets export || echo exit 69)"`
	n := 0
	for _, l := range strings.Split(read(filepath.Join(src, "per-workspace", "drydock-session")), "\n") {
		if strings.TrimSpace(l) == want {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("drydock-session runs %q %d times, want once", want, n)
	}
	return want
}

// TestReminderIsSilentOnAnyFailure: no socket, a socket that never answers,
// an old Drydock (bad_request) and one in the shared mode (shared_mode) print
// nothing, and the slow socket costs the shell well under a second even
// though the broker holds the connection. The control is the signed_out
// answer printing the line through the same shell.
func TestReminderIsSilentOnAnyFailure(t *testing.T) {
	need(t, "bash", "")
	need(t, "socat", "DRYDOCK_REQUIRE_TRANSPORTS")
	need(t, "timeout", "")
	e := newCmdEnv(t)
	rc := reminderRC(t, e)
	e.broker.set("GET-CLAUDE", "OK signin=signed_out session=none checked_at=none\n")
	if out, _ := interactive(t, e, e.env, rc); !strings.Contains(out, reminderLine) {
		t.Fatalf("control: %q", out)
	}
	for _, answer := range []string{"ERR reason=bad_request\n", "ERR reason=shared_mode\n"} {
		e.broker.set("GET-CLAUDE", answer)
		if out, _ := interactive(t, e, e.env, rc); strings.Contains(out, "drydock") {
			t.Errorf("%q: printed %q", answer, out)
		}
	}
	if out, _ := interactive(t, e, append(slices.Clone(e.env), "DRYDOCK_BROKER_SOCK="+filepath.Join(e.root, "none.sock")), rc); strings.Contains(out, "drydock") {
		t.Errorf("no socket: printed %q", out)
	}
	e.broker.mu.Lock()
	e.broker.hold["GET-CLAUDE"] = true
	e.broker.mu.Unlock()
	before := len(e.broker.lines())
	out, took := interactive(t, e, e.env, rc)
	if strings.Contains(out, "drydock") {
		t.Errorf("a socket that never answers: printed %q", out)
	}
	if took > 1500*time.Millisecond {
		t.Errorf("a socket that never answers held the shell %s", took)
	}
	if got := e.broker.lines()[before:]; !slices.Equal(got, []string{"GET-CLAUDE"}) {
		t.Errorf("control: the slow socket was asked %v; the bound was not what kept it quick", got)
	}
}

// TestReminderInZsh: the same line in an interactive zsh, which sources the
// Feature's line from its system zshrc.
func TestReminderInZsh(t *testing.T) {
	need(t, "zsh", "")
	need(t, "socat", "DRYDOCK_REQUIRE_TRANSPORTS")
	need(t, "timeout", "")
	e := newCmdEnv(t)
	zdot := filepath.Join(e.root, "zdot")
	os.MkdirAll(zdot, 0o700)
	body := ". " + abs(t, filepath.Join(src, "per-workspace", "signin-reminder.sh")) + "\nPROMPT='PROMPT> '\n"
	os.WriteFile(filepath.Join(zdot, ".zshrc"), []byte(body), 0o644)
	e.broker.set("GET-CLAUDE", "OK signin=signed_out session=none checked_at=none\n")
	p := e.onPTY(append(slices.Clone(e.env), "ZDOTDIR="+zdot), "zsh", "-i")
	until(t, "the prompt", func() bool { return strings.Contains(p.output(), "PROMPT> ") }, p.output)
	if out := p.output(); !strings.Contains(out, reminderLine) {
		t.Errorf("zsh: %q", out)
	}
}
