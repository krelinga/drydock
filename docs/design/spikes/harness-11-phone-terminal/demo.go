//go:build linux

package main

// The synthetic TUI: NOT Claude Code, and nothing here is a recording of it.
// The corpus holds only the login and remote-control screens, so this is the
// stand-in for the conversation screen when no live claude may run (an
// agent's own check, or a first look without touching the account). It uses
// the terminal the way an Ink app does — a static region that scrolls, and a
// dynamic region at the bottom erased and redrawn in place with cursor-up and
// erase-down — and lays itself out to the PTY's width, redrawing on SIGWINCH,
// so both renderers face the same kind of stream at phone width. The shapes
// (a rounded prompt box, a spinner, a numbered menu) are generic TUI shapes.

import (
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"golang.org/x/sys/unix"

	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/terminal"
)

const (
	orange = "\x1b[38;2;215;119;87m"
	grey   = "\x1b[38;5;245m"
	blue   = "\x1b[38;2;120;160;255m"
	green  = "\x1b[32m"
	bold   = "\x1b[1m"
	reset  = "\x1b[0m"
)

type demo struct {
	w, h     int
	input    []rune
	dynLines int // lines of the dynamic region below its first line
	thinking int // ticks left; 0 is not thinking
	elapsed  int
	menu     int // 0 none, else the selected option 1..3
	ctrlC    bool
	out      strings.Builder
}

func runDemo() int {
	old, err := unix.IoctlGetTermios(0, unix.TCGETS)
	if err != nil {
		fmt.Fprintln(os.Stderr, "demo: needs a terminal")
		return 2
	}
	raw := *old
	raw.Iflag &^= unix.ICRNL | unix.IXON
	raw.Lflag &^= unix.ECHO | unix.ICANON | unix.ISIG | unix.IEXTEN
	raw.Cc[unix.VMIN], raw.Cc[unix.VTIME] = 1, 0
	unix.IoctlSetTermios(0, unix.TCSETS, &raw)
	defer unix.IoctlSetTermios(0, unix.TCSETS, old)

	d := &demo{}
	d.size()
	winch := make(chan os.Signal, 1)
	signal.Notify(winch, syscall.SIGWINCH)
	keys := make(chan []byte)
	go func() {
		buf := make([]byte, 1024)
		for {
			n, err := os.Stdin.Read(buf)
			if err != nil {
				close(keys)
				return
			}
			keys <- append([]byte(nil), buf[:n]...)
		}
	}()

	d.emit("\x1b[?25l")
	d.welcome()
	d.draw()
	clock := sys.RealClock{}
	for {
		var tick <-chan time.Time
		if d.thinking > 0 {
			tick = clock.After(120 * time.Millisecond)
		}
		select {
		case <-winch:
			d.size()
			// Ink clears and redraws on a resize; so does this.
			d.emit("\x1b[2J\x1b[3J\x1b[H")
			d.dynLines = 0
			d.welcome()
			d.draw()
		case b, ok := <-keys:
			if !ok {
				return 0
			}
			if !d.key(b) {
				d.clearDyn()
				d.emit("\x1b[?25h" + grey + "Bye." + reset + "\r\n")
				d.flush()
				return 0
			}
			d.draw()
		case <-tick:
			d.thinking--
			d.elapsed++
			if d.thinking == 0 {
				d.answer()
				d.menu = 1
			}
			d.draw()
		}
	}
}

func (d *demo) size() {
	d.w, d.h = 80, 24
	if ws, err := unix.IoctlGetWinsize(1, unix.TIOCGWINSZ); err == nil && ws.Col > 0 {
		d.w, d.h = int(ws.Col), int(ws.Row)
	}
}

func (d *demo) emit(s string) { d.out.WriteString(s) }

func (d *demo) flush() {
	os.Stdout.WriteString(d.out.String())
	d.out.Reset()
}

// clearDyn erases the dynamic region, leaving the cursor at its start.
func (d *demo) clearDyn() {
	if d.dynLines > 0 {
		d.emit(fmt.Sprintf("\r\x1b[%dA", d.dynLines))
	}
	d.emit("\r\x1b[J")
	d.dynLines = 0
}

// static prints lines above the dynamic region, where they scroll away.
func (d *demo) static(lines ...string) {
	d.clearDyn()
	for _, l := range lines {
		d.emit(l + reset + "\r\n")
	}
}

func (d *demo) welcome() {
	in := max(d.w-4, 10)
	box := func(s string) string {
		return orange + "│" + reset + " " + pad(s, in) + " " + orange + "│"
	}
	d.static(
		orange+"╭"+strings.Repeat("─", in+2)+"╮",
		box(orange+"✻"+reset+" "+bold+"Synthetic TUI"+reset+" — not Claude Code"),
		box(""),
		box(grey+"A stand-in for the conversation screen"),
		box(grey+"at "+fmt.Sprint(d.w)+"×"+fmt.Sprint(d.h)+"."),
		orange+"╰"+strings.Repeat("─", in+2)+"╯",
		"",
		" Wide: 日本語テキスト ✓ ⏺ ❯ 🚢 ⚓",
		" A link: \x1b]8;;https://claude.ai/code\x07"+blue+"\x1b[4mclaude.ai/code"+reset+"\x1b]8;;\x07",
		" "+gradient(min(d.w-2, 64)),
		"",
	)
}

func gradient(n int) string {
	var b strings.Builder
	for i := 0; i < n; i++ {
		r := 40 + i*200/max(n, 1)
		fmt.Fprintf(&b, "\x1b[48;2;%d;%d;%dm ", r, 80, 255-r)
	}
	return b.String() + reset
}

// draw redraws the dynamic region: spinner or menu, then the prompt box.
func (d *demo) draw() {
	d.clearDyn()
	var lines []string
	if d.thinking > 0 {
		frames := []string{"·", "✢", "✳", "✶", "✻", "✽"}
		lines = append(lines, orange+frames[d.elapsed%len(frames)]+" Pondering… "+reset+grey+
			fmt.Sprintf("(%ds · esc to interrupt)", d.elapsed*120/1000)+reset, "")
	}
	if d.menu > 0 {
		lines = append(lines, bold+"Do you want to make this edit to README.md?"+reset)
		for i, o := range []string{"Yes", "Yes, and don't ask again this session", "No, and tell it what to do differently (esc)"} {
			if d.menu == i+1 {
				lines = append(lines, wrap(blue+"❯ "+fmt.Sprintf("%d. %s", i+1, o)+reset, d.w, "     ")...)
			} else {
				lines = append(lines, wrap(fmt.Sprintf("  %d. %s", i+1, o), d.w, "     ")...)
			}
		}
		lines = append(lines, "")
	}
	in := max(d.w-4, 10)
	text := string(d.input)
	if dw := width(text); dw > in-2 {
		r := []rune(text)
		for width(string(r)) > in-3 {
			r = r[1:]
		}
		text = "…" + string(r)
	}
	lines = append(lines,
		grey+"╭"+strings.Repeat("─", in+2)+"╮"+reset,
		grey+"│"+reset+" "+pad("> "+text+"\x1b[7m \x1b[27m", in)+" "+grey+"│"+reset,
		grey+"╰"+strings.Repeat("─", in+2)+"╯"+reset,
	)
	hint := "  ? for shortcuts · /exit to quit"
	if d.ctrlC {
		hint = "  Press Ctrl-C again to exit"
	}
	lines = append(lines, grey+hint+reset)
	d.emit(strings.Join(lines, "\r\n"))
	d.dynLines = len(lines) - 1
	d.flush()
}

// key handles one read's worth of input; false means quit.
func (d *demo) key(b []byte) bool {
	s := string(b)
	if s != "\x03" {
		d.ctrlC = false
	}
	switch s {
	case "\x03":
		if d.ctrlC {
			return false
		}
		d.ctrlC, d.input, d.thinking, d.menu = true, nil, 0, 0
		return true
	case "\x1b":
		d.thinking, d.menu = 0, 0
		return true
	case "\x1b[A", "\x1bOA":
		if d.menu > 1 {
			d.menu--
		}
		return true
	case "\x1b[B", "\x1bOB":
		if d.menu > 0 && d.menu < 3 {
			d.menu++
		}
		return true
	}
	if strings.HasPrefix(s, "\x1b") {
		return true // other keys: ignored
	}
	for _, r := range s {
		switch {
		case r == '\r' || r == '\n':
			if d.menu > 0 {
				d.static(green+"⏺"+reset+fmt.Sprintf(" You chose option %d.", d.menu), "")
				d.menu = 0
				continue
			}
			line := strings.TrimSpace(string(d.input))
			d.input = nil
			if line == "/exit" {
				return false
			}
			if line == "" {
				continue
			}
			d.static(wrap("\x1b[48;5;236m> "+line+" "+reset, d.w, "  ")...)
			d.static("")
			d.thinking, d.elapsed = 32, 0
		case r == 0x7f || r == 0x08:
			if len(d.input) > 0 {
				d.input = d.input[:len(d.input)-1]
			}
		case r >= ' ':
			if d.menu > 0 && r >= '1' && r <= '3' {
				d.menu = int(r - '0')
				continue
			}
			d.input = append(d.input, r)
		}
	}
	return true
}

func (d *demo) answer() {
	var lines []string
	lines = append(lines, wrap(green+"⏺"+reset+" Here is a paragraph long enough to wrap at a phone's width, so the hanging indent and the wrap are both visible. It mentions `inline code` and a path, internal/supervisor/own.go.", d.w, "  ")...)
	lines = append(lines, "")
	for _, b := range []string{"First, a bullet with a few words.", "Second, one long enough to wrap onto a second line at forty or so columns.", "Third: 日本語 and ✓ in a list."} {
		lines = append(lines, wrap("  • "+b, d.w, "    ")...)
	}
	lines = append(lines, "")
	code := []string{"func main() {", "\tfmt.Println(\"a line of code that is longer than a phone is wide, to see what happens to it\")", "}"}
	for _, c := range code {
		lines = append(lines, "  \x1b[48;5;235m"+blue+strings.ReplaceAll(c, "\t", "    ")+reset)
	}
	lines = append(lines, "",
		grey+"  ⎿  Updated README.md with 2 additions and 1 removal"+reset,
		"    \x1b[48;2;40;70;40m+ a green added line"+reset,
		"    \x1b[48;2;80;40;40m- a red removed line"+reset, "")
	d.static(lines...)
}

// --- text layout ----------------------------------------------------------

// width is the display width of s, escapes skipped.
func width(s string) int {
	n := 0
	esc := false
	osc := false
	for i, r := range s {
		switch {
		case osc:
			if r == 0x07 {
				osc = false
			}
		case esc:
			if r == ']' && i > 0 {
				osc = true
				esc = false
			} else if r >= '@' && r <= '~' && r != '[' {
				esc = false
			}
		case r == 0x1b:
			esc = true
		default:
			n += terminal.RuneWidth(r)
		}
	}
	return n
}

func pad(s string, n int) string {
	if w := width(s); w < n {
		return s + reset + strings.Repeat(" ", n-w)
	}
	return s + reset
}

// wrap breaks s at spaces to w columns, continuing with indent.
func wrap(s string, w int, indent string) []string {
	var out []string
	var line strings.Builder
	words := strings.Split(s, " ")
	for i, word := range words {
		sep := " "
		if i == 0 {
			sep = ""
		}
		if line.Len() > 0 && width(line.String())+len(sep)+width(word) > w {
			out = append(out, line.String())
			line.Reset()
			line.WriteString(indent)
			sep = ""
		}
		line.WriteString(sep + word)
	}
	return append(out, line.String())
}
