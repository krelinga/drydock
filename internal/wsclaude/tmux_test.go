package wsclaude

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/container"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/terminal"
)

// The stand-in for Claude Code's screen: an OSC 8 link (its sign-in URL is
// one), truecolour and 256-colour text, the box drawing and symbols its UI
// draws, and a bare URL longer than the terminal is wide.
const (
	standInLink = "https://claude.com/cai/oauth/authorize?code=true&state=s1"
	standInBare = "https://example.com/oauth/authorize?client_id=9d1c250a-e61b-44d9-88ed-5944d1962f5e&state=7csoCynZ"
	standInBox  = "╭──╮ ● ✻ ⎿ ❯ ✔ ▐▛███▜▌"
)

// standIn writes the stand-in program, which prints its screen and waits.
func standIn(t *testing.T, dir string) string {
	t.Helper()
	p := filepath.Join(dir, "standin")
	script := "#!/bin/sh\nprintf '" +
		`\033]8;;` + standInLink + `\033\\LINK\033]8;;\033\\\r\n` +
		`\033[38;2;215;119;87mORANGE\033[0m \033[38;5;174mC256\033[0m\r\n` +
		standInBox + `\r\n` +
		standInBare + `\r\nPaste code here\r\n` +
		"'\nexec sleep 60\n"
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// drawn runs argv on a PTY of cols × rows with env and feeds what it prints
// to a Screen until done is true of what it shows or ten seconds pass, and
// returns that look — read before the process is killed, since tmux tears
// its screen down as its client goes.
func drawn(t *testing.T, argv, env []string, cols, rows int, done func(look) bool) look {
	t.Helper()
	p, err := terminal.StartProc(subproc.Exec{}, subproc.Cmd{Name: argv[0], Args: argv[1:], Env: env}, cols, rows)
	if err != nil {
		t.Fatal(err)
	}
	s := terminal.NewScreen(cols, rows, func(b []byte) { p.Master.Write(b) })
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := p.Master.Read(buf)
			s.Write(buf[:n])
			if err != nil {
				return
			}
		}
	}()
	defer func() {
		if proc, err := os.FindProcess(p.Pid()); err == nil {
			proc.Kill()
		}
		<-p.Exited()
		p.Master.Close()
	}()
	var l look
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		if l = lookAt(s); done(l) {
			break
		}
	}
	return l
}

// look is what a test reads off a Screen: each piece of the stand-in's
// screen as the page would draw it.
type look struct {
	link, orange, c256 string // LINK's href; ORANGE's and C256's colour
	box                bool
	status             bool     // a tmux status line is drawn
	bare               []string // the href of each row the bare URL spans
	text               string
}

func lookAt(s *terminal.Screen) look {
	snap := s.Snapshot(-1)
	l := look{text: s.Text()}
	l.box = strings.Contains(l.text, standInBox)
	l.status = strings.Contains(l.text, "[signin]") || strings.Contains(l.text, "[drydock]")
	for _, row := range snap.Lines {
		for _, r := range row {
			text, st := r[0].(string), snap.Styles[r[1].(int)]
			switch {
			case text == "LINK":
				l.link = st.Href
			case text == "ORANGE":
				l.orange = st.FG
			case text == "C256":
				l.c256 = st.FG
			case len(text) >= 8 && strings.Contains(standInBare, text):
				l.bare = append(l.bare, st.Href)
			}
		}
	}
	return l
}

// expect is what a look must show beyond what every terminal here draws (the
// box line, C256's colour, the bare URL as one link, no status line): LINK's
// href and ORANGE's colour, which depend on the tmux.
type expect struct{ link, orange string }

// direct is what the stand-in run with no tmux shows.
var direct = expect{link: standInLink, orange: "#d77757"}

// through is what a TmuxClient shows on tmux major.minor, as measured: the
// OSC 8 link from 3.4 (hyperlinks), truecolour from 3.2 (-T RGB); before 3.2
// the client is -2 -u and ORANGE is the nearest of 256.
func through(major, minor int) expect {
	e := direct
	if major < 3 || major == 3 && minor < 4 {
		e.link = ""
	}
	if major < 3 || major == 3 && minor < 2 {
		e.orange = "#d7875f"
	}
	return e
}

func (l look) is(e expect) bool {
	if l.link != e.link || l.orange != e.orange || l.c256 != "#d78787" || !l.box || l.status || len(l.bare) < 2 {
		return false
	}
	for _, h := range l.bare {
		if h != standInBare {
			return false
		}
	}
	return true
}

// TestTmuxClientDraws runs Sign in's and View session's tmux clients — real
// tmux, the argv Drydock execs with a stand-in for claude — on a PTY with
// what devcontainer exec gives them (docker's TERM=xterm, no locale) and
// reads the result through internal/terminal's Screen, as the relay does:
// the link, the truecolour and 256-colour text, the box drawing and symbols
// and the bare URL come through as the stand-in run with no tmux draws them
// (the control), and no tmux status line takes a row. Measured on tmux 3.4:
// without TmuxClient's flags the link is dropped, both colours become xterm's
// red, the box line is `_qq_` and the symbols `_`, and the status line shows.
func TestTmuxClientDraws(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		if os.Getenv("DRYDOCK_REQUIRE_TMUX") != "" {
			t.Fatal("DRYDOCK_REQUIRE_TMUX is set and tmux is not installed")
		}
		t.Skip("tmux is not installed")
	}
	major, minor := tmuxVersion(t, tmux)
	want := through(major, minor)
	t.Logf("tmux %d.%d: want %+v", major, minor, want)
	root := t.TempDir()
	prog := standIn(t, root)
	// Each part runs tmux on a server of its own (TMUX_TMPDIR), never the
	// user's, killed at the end by that same directory; HOME has no
	// .tmux.conf. A kill-server is not waited for, so no part reuses one.
	server := func(name string) (env []string, tm func(args ...string)) {
		dir := filepath.Join(root, name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + root, "TERM=xterm", "TMUX_TMPDIR=" + dir}
		tm = func(args ...string) {
			t.Helper()
			cmd := exec.Command(tmux, args...)
			cmd.Env = env
			if out, err := cmd.CombinedOutput(); err != nil && args[0] != "kill-server" {
				t.Fatalf("tmux %q: %v: %s", args, err, out)
			}
		}
		t.Cleanup(func() { tm("kill-server") })
		return env, tm
	}
	const cols, rows = 60, 12

	env, _ := server("control")
	control := drawn(t, []string{prog}, env, cols, rows, func(l look) bool { return l.is(direct) })
	if !control.is(direct) {
		t.Fatalf("the stand-in with no tmux: %+v", control)
	}

	signIn := append([]string(nil), SignInArgv...)
	n := 0
	for i, a := range signIn {
		if a == "claude" {
			signIn[i] = prog
			n++
		}
	}
	if n != 1 {
		t.Fatalf("SignInArgv %q runs claude %d times", SignInArgv, n)
	}
	// Twice: the second attaches to the session the first left running (the
	// relay's process lost, Sign in opened again), and tmux redraws it.
	env, _ = server("signin")
	for _, pass := range []string{"new", "again"} {
		if got := drawn(t, signIn, env, cols, rows, func(l look) bool { return l.is(want) }); !got.is(want) {
			t.Errorf("Sign in through tmux (%s): %+v; want %+v", pass, got, control)
		}
	}

	// View session attaches to the session drydock-session runs in, started
	// detached: tmux redraws it for the client.
	env, tm := server("view")
	tm("new-session", "-d", "-x", "60", "-y", "11", "-s", container.TmuxSession, "--", prog)
	if got := drawn(t, ViewArgv, env, cols, rows, func(l look) bool { return l.is(want) }); !got.is(want) {
		t.Errorf("View session through tmux: %+v; want %+v", got, control)
	}

	// What the flags are for, on the version this was measured on: the same
	// client without them loses the link and both colours.
	if major == 3 && minor == 4 {
		env, _ := server("unflagged")
		bare := []string{tmux, "new-session", "-A", "-s", SignInSession, prog}
		got := drawn(t, bare, env, cols, rows, func(l look) bool { return strings.Contains(l.text, "Paste") })
		if got.link != "" || got.orange == control.orange || got.box || !got.status {
			t.Errorf("tmux 3.4 with no flags drew %+v; the measurement this fix rests on no longer holds", got)
		}
	}
}

// tmuxVersion is `tmux -V`'s major and minor: "tmux 3.1c" is 3, 1; a
// "next-3.6" build is 3, 6.
func tmuxVersion(t *testing.T, tmux string) (major, minor int) {
	t.Helper()
	out, err := exec.Command(tmux, "-V").Output()
	if err != nil {
		t.Fatalf("tmux -V: %v", err)
	}
	v := strings.TrimSpace(string(out))
	v = v[strings.IndexAny(v, "0123456789"):]
	if _, err := fmt.Sscanf(v, "%d.%d", &major, &minor); err != nil {
		t.Fatalf("tmux -V said %q", out)
	}
	return major, minor
}

// TestTmuxClientChoosesByTmux runs TmuxClient's script against a fake tmux,
// once as one that takes -T (3.2 and later) and once as one that refuses it
// as tmux 3.1c does (`unknown option -- T`, exit 1, nothing run): the first
// is started with -u -T 256,RGB,hyperlinks, the second with -2 -u and never
// -T, and each gets Drydock's arguments word for word (";" and a space
// included). Real tmux 3.0a, 3.1c and 3.3a were measured by hand in
// containers with TestTmuxClientDraws; this pins the choice in every run.
func TestTmuxClientChoosesByTmux(t *testing.T) {
	dir := t.TempDir()
	fake := "#!/bin/sh\n" +
		"for a in \"$@\"; do [ \"$a\" = -T ] && [ \"$TAKES_T\" != 1 ] && { echo 'tmux: unknown option -- T' >&2; exit 1; }; done\n" +
		"for a in \"$@\"; do [ \"$a\" = -V ] && { echo \"tmux $VERSION\"; exit 0; }; done\n" +
		"printf '%s\\n' \"$@\" > \"$LOG\"\n"
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	args := []string{"new-session", "-A", "-d", "-s", "signin", "a b", ";", "attach-session", "-t", "=signin"}
	for _, c := range []struct {
		version, takesT string
		want            []string
	}{
		{"3.4", "1", []string{"-u", "-T", "256,RGB,hyperlinks"}},
		{"3.1c", "0", []string{"-2", "-u"}},
	} {
		log := filepath.Join(dir, "log-"+c.version)
		argv := append(append([]string(nil), TmuxClient...), args...)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Env = []string{"PATH=" + dir + ":/usr/bin:/bin", "LOG=" + log, "VERSION=" + c.version, "TAKES_T=" + c.takesT}
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("tmux %s: %v: %s", c.version, err, out)
		}
		b, err := os.ReadFile(log)
		if err != nil {
			t.Fatalf("tmux %s: the client never ran: %v", c.version, err)
		}
		got := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
		if want := append(append([]string(nil), c.want...), args...); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("tmux %s ran with %q, want %q", c.version, got, want)
		}
	}
}
