//go:build linux

package main

import (
	"strings"
	"testing"

	"github.com/krelinga/drydock/internal/claudetest"
)

func feed(s *Screen, in string) { s.Write([]byte(in)) }

func TestScreenPrintWrapErase(t *testing.T) {
	s := NewScreen(10, 3, nil)
	feed(s, "hello\r\nabcdefghijKL")
	want := "hello\nabcdefghij\nKL\n"
	if got := s.Text(); got != want {
		t.Fatalf("wrap: got %q want %q", got, want)
	}
	// Cursor up one, erase to the end of the display: what an Ink repaint does.
	feed(s, "\x1b[1A\r\x1b[Jxy")
	if got := s.Text(); got != "hello\nxy\n\n" {
		t.Fatalf("erase: got %q", got)
	}
	// One more line at the bottom scrolls the first into scrollback.
	feed(s, "\r\n1\r\n2")
	if got := s.Text(); got != "xy\n1\n2\n" {
		t.Fatalf("scroll: got %q", got)
	}
	if snap := s.Snapshot(-1); len(snap.Scrollback) != 1 {
		t.Fatalf("scrollback: %d lines", len(snap.Scrollback))
	}
}

func TestScreenStylesAndLinks(t *testing.T) {
	s := NewScreen(40, 2, nil)
	feed(s, "\x1b[38;2;215;119;87mA\x1b[0m\x1b[38:2::1:2:3mB\x1b[0m\x1b]8;;https://example.com/x\x07L\x1b]8;;\x07N")
	snap := s.Snapshot(-1)
	var fgs []string
	var href string
	for _, r := range snap.Lines[0] {
		st := snap.Styles[r[1].(int)]
		fgs = append(fgs, r[0].(string)+"="+st.FG)
		if st.Href != "" {
			href = r[0].(string) + "=" + st.Href
		}
	}
	got := strings.Join(fgs, " ")
	if !strings.Contains(got, "A=#d77757") || !strings.Contains(got, "B=#010203") {
		t.Fatalf("truecolor, both forms: %s", got)
	}
	if href != "L=https://example.com/x" {
		t.Fatalf("OSC 8: %q (runs %s)", href, got)
	}
}

func TestScreenWideAndReplies(t *testing.T) {
	var replies []string
	s := NewScreen(10, 2, func(b []byte) { replies = append(replies, string(b)) })
	feed(s, "日本x")
	if got := s.Text(); got != "日本x\n\n" {
		t.Fatalf("wide: %q", got)
	}
	feed(s, "\x1b[6n\x1b[c\x1b]11;?\x07")
	if len(replies) != 3 || replies[0] != "\x1b[1;6R" || !strings.HasPrefix(replies[2], "\x1b]11;rgb:1e1e/1e1e/1e1e") {
		t.Fatalf("replies: %q", replies)
	}
	// The alternate screen comes and goes, leaving the main one as it was.
	feed(s, "\x1b[?1049h\x1b[2JALT\x1b[?1049l")
	if got := s.Text(); got != "日本x\n\n" {
		t.Fatalf("after alt screen: %q", got)
	}
}

// The corpus, through the emulator at the width it was recorded at: the
// repaint (cursor up six, erase down) must leave one status block, not a
// stack of them — the positive control for the stack the page shows at
// phone width, where the recorded repaint no longer matches the rows.
func TestScreenCorpusStatusBlock(t *testing.T) {
	b := claudetest.Transcript(t, claudetest.FixtureServe)
	wide := NewScreen(200, 60, nil)
	wide.Write(b)
	txt := wide.Text()
	if n := strings.Count(txt, "Connected · disc-repo"); n != 1 {
		t.Fatalf("at 200 columns: %d status lines, want 1:\n%s", n, txt)
	}
	if !strings.Contains(txt, "Capacity: 1/4") || !strings.Contains(txt, "Environment ID: env_") {
		t.Fatalf("at 200 columns, the block is missing:\n%s", txt)
	}
	narrow := NewScreen(48, 60, nil)
	narrow.Write(b)
	if n := strings.Count(narrow.Text(), "Connected · disc-repo"); n < 2 {
		t.Fatalf("at 48 columns: %d status lines; the recorded repaint should overshoot", n)
	}
}

func TestScreenCorpusLoginLink(t *testing.T) {
	s := NewScreen(48, 30, nil)
	s.Write(claudetest.Transcript(t, claudetest.FixtureLoginPrompt80))
	snap := s.Snapshot(-1)
	var hrefs []string
	for _, st := range snap.Styles {
		if st.Href != "" {
			hrefs = append(hrefs, st.Href)
		}
	}
	if len(hrefs) != 1 || !strings.HasPrefix(hrefs[0], "https://claude.com/cai/oauth/authorize?") || !strings.Contains(hrefs[0], "&state=") {
		t.Fatalf("the authorize URL as one OSC 8 target: %q", hrefs)
	}
}
