package terminal

import (
	"strings"
	"testing"
)

// hrefs is each line's text with the href of every run in it, for the
// snapshot's screen and (when sent) its scrollback.
func hrefsOf(snap Snapshot, lines [][]Run) map[string]string {
	out := map[string]string{}
	for _, row := range lines {
		for _, r := range row {
			if h := snap.Styles[r[1].(int)].Href; h != "" {
				out[r[0].(string)] = h
			}
		}
	}
	return out
}

// TestScreenBareURLAcrossSoftWraps: a bare https URL longer than a row —
// what Claude Code's sign-in URL is through a tmux that drops OSC 8 — is one
// link on every row it wraps onto; a URL ending exactly at a row's edge with
// a hard newline after it is not run on into the next row's text (the
// control for "only a soft wrap joins"); an OSC 8 link keeps its own target;
// and a scheme other than http(s) is never a link.
func TestScreenBareURLAcrossSoftWraps(t *testing.T) {
	const u = "https://claude.com/cai/oauth/authorize?code=true&state=abc"
	s := NewScreen(20, 12, nil)
	feed(s, "visit "+u+"\r\nPaste code here\r\n")
	// 20 columns exactly, then CR LF: a hard newline at the edge.
	edge := "https://e.example/ab" // 20 characters
	feed(s, edge+"\r\nPasted\r\n")
	feed(s, "\x1b]8;;https://osc.example/x\x07https://s.example\x1b]8;;\x07\r\njavascript://x\r\n")
	snap := s.Snapshot(-1)
	got := hrefsOf(snap, snap.Lines)

	var parts []string
	for text, h := range got {
		if h == u {
			parts = append(parts, text)
		}
	}
	if len(parts) < 3 {
		t.Errorf("the wrapped URL is a link on %d rows, want 3: %q", len(parts), got)
	}
	if h, ok := got["Paste code here"]; ok {
		t.Errorf("the line after the URL is a link to %q", h)
	}
	if got[edge] != edge {
		t.Errorf("the URL at the edge: %q, want itself", got[edge])
	}
	if h, ok := got["Pasted"]; ok {
		t.Errorf("a hard newline at the edge joined the next row: %q", h)
	}
	if got["https://s.example"] != "https://osc.example/x" {
		t.Errorf("the OSC 8 link's target: %q", got["https://s.example"])
	}
	for text, h := range got {
		if strings.Contains(text, "javascript") || strings.HasPrefix(h, "javascript") {
			t.Errorf("a javascript: link: %q → %q", text, h)
		}
	}
}

// TestScreenBareURLFromScrollback: a URL whose first rows have scrolled off
// is still the whole URL on the screen's rows, in a snapshot that does not
// send the scrollback as in one that does.
func TestScreenBareURLFromScrollback(t *testing.T) {
	const u = "https://example.com/a/very/long/path?with=a&query=string&state=xyz"
	s := NewScreen(20, 3, nil)
	feed(s, u+"\r\nend")
	full := s.Snapshot(-1)
	if len(full.Scrollback) == 0 {
		t.Fatal("nothing scrolled off; the test needs a URL taller than the screen")
	}
	for _, sbv := range []int{-1, full.SBVersion} {
		snap := s.Snapshot(sbv)
		for text, h := range hrefsOf(snap, snap.Lines) {
			if h != u {
				t.Errorf("sbv %d: %q links to %q, want the whole URL", sbv, text, h)
			}
		}
		if len(hrefsOf(snap, snap.Lines)) == 0 {
			t.Errorf("sbv %d: the screen's part of the URL is no link", sbv)
		}
	}
	for text, h := range hrefsOf(full, full.Scrollback) {
		if h != u {
			t.Errorf("scrollback: %q links to %q", text, h)
		}
	}
}

// TestScreenTextPresentation: an emoji whose default is text gets VS15 in
// the run's text, so a page font without it cannot fall back to a colour
// emoji that ignores the run's colour; one that already carries a variation
// selector, and the symbols that are no emoji at all, are left as they are
// (the control).
func TestScreenTextPresentation(t *testing.T) {
	s := NewScreen(30, 2, nil)
	feed(s, "⚠ ⏺ ✳ ✔\ufe0e ✔\ufe0f ● ✻ ⎿ ❯ ▐▛█")
	snap := s.Snapshot(-1)
	var b strings.Builder
	for _, r := range snap.Lines[0] {
		b.WriteString(r[0].(string))
	}
	want := "⚠\ufe0e ⏺\ufe0e ✳\ufe0e ✔\ufe0e ✔\ufe0f ● ✻ ⎿ ❯ ▐▛█"
	if got := strings.TrimRight(b.String(), " "); got != want {
		t.Errorf("got %+q\nwant %+q", got, want)
	}
	if got := s.Text(); !strings.HasPrefix(got, "⚠ ⏺ ✳ ✔\ufe0e") {
		t.Errorf("the screen's own text changed: %+q", got)
	}
}

// TestTrimURL: prose after a URL is dropped, brackets the URL opened are
// kept; and the work is linear in the URL's length, on input a program can
// choose to make the old per-byte recount quadratic (thousands of ")").
func TestTrimURL(t *testing.T) {
	for in, want := range map[string]string{
		"https://a.example/b).":                    "https://a.example/b",
		"https://en.wikipedia.org/wiki/Foo_(bar)":  "https://en.wikipedia.org/wiki/Foo_(bar)",
		"https://en.wikipedia.org/wiki/Foo_(bar))": "https://en.wikipedia.org/wiki/Foo_(bar)",
		"https://a.example/[x]],":                  "https://a.example/[x]",
		"https://a.example/x?y=1":                  "https://a.example/x?y=1",
	} {
		if got, _ := trimURL(in); got != want {
			t.Errorf("trimURL(%q) = %q, want %q", in, got, want)
		}
	}
	for _, n := range []int{1 << 10, 1 << 15} {
		in := "http://a/" + strings.Repeat(")", n)
		got, work := trimURL(in)
		if got != "http://a/" {
			t.Errorf("%d brackets: trimmed to %q", n, got)
		}
		if work > 2*len(in)+1 {
			t.Errorf("%d brackets: %d bytes examined for %d: not linear", n, work, len(in))
		}
	}
}

// TestScreenBareURLTooLong: a URL longer than maxLinkLen stays text, and the
// one beside it, of ordinary length, is still a link (the control).
func TestScreenBareURLTooLong(t *testing.T) {
	s := NewScreen(250, 60, nil)
	long := "https://a.example/" + strings.Repeat("x", maxLinkLen)
	feed(s, "https://ok.example/y\r\n"+long+"\r\n")
	snap := s.Snapshot(-1)
	got := hrefsOf(snap, snap.Lines)
	if got["https://ok.example/y"] != "https://ok.example/y" {
		t.Errorf("the ordinary URL: %q", got)
	}
	for text, h := range got {
		if h != "https://ok.example/y" {
			t.Errorf("%.40q… links to %.40q…", text, h)
		}
	}
}
