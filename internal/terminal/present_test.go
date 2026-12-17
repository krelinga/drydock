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

// hardBrokenURL is a made-up sign-in URL; cut is it in rows of n columns.
const hardBrokenURL = "https://example.com/oauth/authorize?code=true&client_id=00000000-1111-2222-3333-444444444444&state=abcdefghijklmnopqrstuvwxyz0123456789"

func cut(u string, n int) []string {
	var rows []string
	for len(u) > n {
		rows, u = append(rows, u[:n]), u[n:]
	}
	return append(rows, u)
}

// drawnBy33a is how tmux 3.3a draws Claude Code's sign-in URL for a client
// (measured, debian:bookworm): Claude Code printed it in rows of the
// terminal's width, each with a newline of its own and an OSC 8 link to the
// whole URL; tmux drops the OSC 8 and places each row by cursor position
// in one SGR, with the line after it at the first column. sgr is that style
// ("" for none), rows the URL's rows, from screen row 3.
func drawnBy33a(sgr string, rows []string, after string) string {
	var b strings.Builder
	b.WriteString("\x1b[1;1HBrowser didn't open? Use the url below")
	b.WriteString("\x1b[3;1H" + sgr)
	for i, r := range rows {
		if i > 0 {
			b.WriteString("\x1b[" + string(rune('3'+i)) + ";1H")
		}
		b.WriteString(r)
	}
	if sgr != "" {
		b.WriteString("\x1b[39m")
	}
	b.WriteString("\x1b[" + string(rune('3'+len(rows))) + ";1H" + after)
	return b.String()
}

// TestScreenBareURLHardBroken: Claude Code's sign-in URL as tmux 3.3a draws
// it — full-width rows broken by the program, not by autowrap, in its
// subdued colour — is one link to the whole URL on every row, on the screen
// and when its first rows have scrolled off, and the line after it is no
// link. The controls: the same rows with no style, a row whose style changes
// at the break, and a row that goes on with a space are not run on into the
// next (each row's own text is its link, if any), so an unstyled URL ending
// at the edge never takes the next row's text.
func TestScreenBareURLHardBroken(t *testing.T) {
	const cols = 50
	rows := cut(hardBrokenURL, cols)
	if len(rows) != 3 || len(rows[0]) != cols || len(rows[1]) != cols {
		t.Fatalf("the fixture must fill two rows exactly: %q", rows)
	}
	const subdued = "\x1b[38;5;246m"

	whole := func(name string, snap Snapshot, lines [][]Run) {
		t.Helper()
		got := hrefsOf(snap, lines)
		n := 0
		for _, r := range rows {
			if h, ok := got[r]; ok {
				n++
				if h != hardBrokenURL {
					t.Errorf("%s: row %q links to %q, want the whole URL", name, r, h)
				}
			}
		}
		if n == 0 {
			t.Errorf("%s: no row of the URL is a link: %q", name, got)
		}
	}

	s := NewScreen(cols, 8, nil)
	feed(s, drawnBy33a(subdued, rows, "Paste code here if prompted >"))
	snap := s.Snapshot(-1)
	got := hrefsOf(snap, snap.Lines)
	for _, r := range rows {
		if got[r] != hardBrokenURL {
			t.Errorf("row %q links to %q, want the whole URL", r, got[r])
		}
	}
	if h, ok := got["Paste code here if prompted >"]; ok {
		t.Errorf("the line after the URL links to %q", h)
	}

	// Scrolled: the screen keeps only the URL's last row and what follows.
	s = NewScreen(cols, 8, nil)
	feed(s, drawnBy33a(subdued, rows, "Paste code here if prompted >"))
	feed(s, "\x1b[8;1H\r\n\r\n\r\n\r\n")
	full := s.Snapshot(-1)
	if len(full.Scrollback) < 4 {
		t.Fatalf("too little scrolled off: %d rows", len(full.Scrollback))
	}
	for _, sbv := range []int{-1, full.SBVersion} {
		snap := s.Snapshot(sbv)
		whole("scrolled, screen", snap, snap.Lines)
	}
	whole("scrolled, scrollback", full, full.Scrollback)

	for _, c := range []struct {
		name string
		in   string
	}{
		{"no style", drawnBy33a("", rows, "Paste")},
		{"the style changes at the break", drawnBy33a(subdued, rows[:1], "\x1b[38;5;174m"+rows[1])},
		{"a space after the break", drawnBy33a(subdued, rows[:1], " "+rows[1])},
	} {
		s := NewScreen(cols, 8, nil)
		feed(s, c.in)
		snap := s.Snapshot(-1)
		got := hrefsOf(snap, snap.Lines)
		if got[rows[0]] != rows[0] {
			t.Errorf("%s: the first row links to %q, want its own text", c.name, got[rows[0]])
		}
		for text, h := range got {
			if text != rows[0] {
				t.Errorf("%s: %q links to %q", c.name, text, h)
			}
		}
	}
}

// TestScreenBareURLHardBrokenNotProse: only a whole row of one styled run of
// URL characters runs on into the next. A program's own word wrap drops the
// space at the break, so a styled row of prose ending in a URL at the edge
// and the row after it, and two styled full-width URLs on consecutive rows,
// each stay what they are — in each style, beside the positive control: the
// sign-in URL's rows in that same style are one link to the whole URL.
func TestScreenBareURLHardBrokenNotProse(t *testing.T) {
	const cols = 50
	rows := cut(hardBrokenURL, cols)
	prose := "Deployed, see https://example.com/builds/123456789"
	prosed := "https://example.com/builds/123456789"
	other := "https://example.org/another/url/that/fills/the/row"
	if len(prose) != cols || len(other) != cols {
		t.Fatalf("the fixtures must fill a row: %d, %d", len(prose), len(other))
	}
	for _, st := range []struct{ name, sgr string }{
		{"dim", "\x1b[2m"},
		{"colour 246", "\x1b[38;5;246m"},
		{"bold", "\x1b[1m"},
	} {
		// Positive control: the same style joins the URL Claude Code broke.
		s := NewScreen(cols, 8, nil)
		feed(s, drawnBy33a(st.sgr, rows, "Paste"))
		snap := s.Snapshot(-1)
		got := hrefsOf(snap, snap.Lines)
		for _, r := range rows {
			if got[r] != hardBrokenURL {
				t.Errorf("%s, control: row %q links to %q, want the whole URL", st.name, r, got[r])
			}
		}

		for _, c := range []struct {
			name  string
			rows  []string
			links map[string]string
		}{
			{"prose ending in a URL, then prose", []string{prose, "then rerun the tests"},
				map[string]string{prosed: prosed}},
			{"two full-width URLs", []string{other, rows[0]},
				map[string]string{other: other, rows[0]: rows[0]}},
		} {
			s := NewScreen(cols, 8, nil)
			feed(s, drawnBy33a(st.sgr, c.rows, ""))
			snap := s.Snapshot(-1)
			got := hrefsOf(snap, snap.Lines)
			for text, h := range c.links {
				if got[text] != h {
					t.Errorf("%s, %s: %q links to %q, want %q", st.name, c.name, text, got[text], h)
				}
			}
			for text, h := range got {
				if _, ok := c.links[text]; !ok {
					t.Errorf("%s, %s: %q links to %q", st.name, c.name, text, h)
				}
			}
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
