//go:build linux

package terminal_test

import (
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/krelinga/drydock/internal/claudetest"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/terminal"
)

// TestSignInEndSentences (signin-without-tmux design, *Ends*): a sign-in
// relay's natural end says what its exit code means — 75 a takeover from a
// terminal in the container, 73 a sign-in declined beside another, 64 and
// 127 a Feature too old for --web — and carries the code, which the
// server's OnEnd reads. The control, in the same function: 0 and 3 are
// Claude Code's own exit, the sentence as before. Live is true for the
// workspace's sign-in while it runs and false once it has ended.
func TestSignInEndSentences(t *testing.T) {
	e := newEnv(t, sys.RealClock{}, &launcher{})
	for _, c := range []struct {
		code int
		want string
	}{
		{75, "This sign-in was ended from a terminal in the workspace's container."},
		{73, "The sign-in terminal ended: another sign-in is running in this workspace, and it was left running."},
		{64, "Rebuild the workspace to update its Drydock Feature."},
		{127, "Rebuild the workspace to update its Drydock Feature."},
		{0, "The sign-in terminal ended: Claude Code exited."},
		{3, "The sign-in terminal ended: Claude Code exited."},
	} {
		v := e.open(t, alice)
		if !e.m.Live(terminal.KindSignIn, "") || e.m.Live(terminal.KindSession, "") || e.m.Live(terminal.KindSignIn, "ws1") {
			t.Fatal("Live: want the open sign-in alone")
		}
		w, err := e.m.Watch(v.ID, alice)
		if err != nil {
			t.Fatal(err)
		}
		screenUntil(t, w, "the banner", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "child ready") })
		e.m.Input(v.ID, alice, terminal.Input{Line: []byte("exit " + strconv.Itoa(c.code))})
		end := waitEnd(t, e)
		if end.ExitCode == nil || *end.ExitCode != c.code || end.Message != c.want {
			t.Errorf("exit %d: code %v, %q; want %q", c.code, end.ExitCode, end.Message, c.want)
		}
		if e.m.Live(terminal.KindSignIn, "") {
			t.Errorf("exit %d: still live after its end", c.code)
		}
	}
}

// osc8 is an OSC 8 sequence, BEL- or ST-terminated: what tmux 3.3a drops.
var osc8 = regexp.MustCompile("\x1b\\]8;[^\x07\x1b]*(?:\x07|\x1b\\\\)")

// TestLinksArriveWhole (signin-without-tmux design, *What is gained*):
// with no tmux between, Claude Code's own OSC 8 link to the sign-in URL
// reaches the relay's Screen whole — recorded bytes written by a program
// on the relay's PTY, with the bare-URL heuristic switched off, so the
// target can only be the program's own. The control, in the same function:
// the same bytes with the OSC 8 dropped, as tmux 3.3a drops it, give no
// target with the heuristic off (and one, by the heuristic, with it on —
// so it is the seam, not the bytes, that the first half turned off).
func TestLinksArriveWhole(t *testing.T) {
	rec := claudetest.Transcript(t, claudetest.FixtureLoginPrompt80)
	dir := t.TempDir()
	whole := filepath.Join(dir, "whole")
	dropped := filepath.Join(dir, "dropped")
	os.WriteFile(whole, rec, 0o600)
	stripped := osc8.ReplaceAll(rec, nil)
	if len(stripped) == len(rec) {
		t.Fatal("setup: the recording carries no OSC 8")
	}
	os.WriteFile(dropped, stripped, 0o600)

	e := newEnv(t, sys.RealClock{}, &launcher{})
	terminal.SetNoBareLinks(e.m)
	hrefs := func(path string) []string {
		v, err := e.m.Open(t.Context(), terminal.OpenRequest{Owner: alice, Kind: terminal.KindSignIn, Cols: 48, Rows: 30})
		if err != nil {
			t.Fatal(err)
		}
		w, err := e.m.Watch(v.ID, alice)
		if err != nil {
			t.Fatal(err)
		}
		screenUntil(t, w, "the banner", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "child ready") })
		e.m.Input(v.ID, alice, terminal.Input{Line: []byte("cat " + path)})
		f, _ := screenUntil(t, w, "the recording", func(_ terminal.Frame, s string) bool { return strings.Contains(s, "cat done") })
		var out []string
		seen := map[string]bool{}
		for _, row := range append(f.Screen.Scrollback, f.Screen.Lines...) {
			for _, r := range row {
				if h := f.Screen.Styles[r[1].(int)].Href; h != "" && !seen[h] {
					seen[h] = true
					out = append(out, h)
				}
			}
		}
		e.m.Input(v.ID, alice, terminal.Input{Line: []byte("exit 0")})
		waitEnd(t, e)
		return out
	}

	got := hrefs(whole)
	if len(got) != 1 || !strings.HasPrefix(got[0], "https://claude.com/cai/oauth/authorize?") || !strings.Contains(got[0], "&state=") {
		t.Fatalf("the sign-in URL as one whole OSC 8 target: %q", got)
	}
	if got := hrefs(dropped); len(got) != 0 {
		t.Errorf("control: with the OSC 8 dropped and bare links off, targets %q", got)
	}
	s := terminal.NewScreen(48, 30, nil)
	s.Write(stripped)
	snap := s.Snapshot(-1)
	n := 0
	for _, st := range snap.Styles {
		if st.Href != "" {
			n++
		}
	}
	if n == 0 {
		t.Error("control: the dropped bytes give no bare link with the heuristic on, so the seam proved nothing")
	}
}
