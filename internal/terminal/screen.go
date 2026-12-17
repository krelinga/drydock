package terminal

// Screen is a hand-written subset of a VT/xterm emulator: what the
// server-side renderer needs to turn a PTY's bytes into rows of styled text.
// It was written for Spike 11, whose owner's phone run preferred it to
// xterm.js (it works under internal/web.CSP unchanged), and moved here from
// the spike's harness, which now imports it, so the harness's cross-check
// against xterm.js (Spike 11 A5) runs against the emulator Drydock ships.
//
// It is a subset on purpose (#217 named the choice "a new Go dependency or a
// hand-written subset"): what Claude Code's Ink UI emits is a small set —
// cursor movement, erase, SGR colours (truecolor included), scroll regions,
// the alternate screen, OSC 8 hyperlinks, and a few queries it expects
// answered — and the module carries no emulator dependency.
//
// What it does not do: reflow on resize (rows are cut or padded; Ink redraws
// on SIGWINCH anyway), DEC line-drawing charsets, double-width lines, mouse
// reporting, sixel, or grapheme clustering beyond attaching zero-width runes
// to the previous cell. If live Claude Code shows a defect here and not in
// xterm.js (WebGL), it is the subset's: compare before concluding.

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"
)

// Colours are a kind in the top byte and a value below it.
const (
	colDefault = 0
	colIndex   = 1 << 24 // low byte: 0-255 palette index
	colRGB     = 2 << 24 // low 24 bits: 0xRRGGBB
	colKind    = 0xff << 24
)

const (
	attrBold = 1 << iota
	attrDim
	attrItalic
	attrUnderline
	attrInverse
	attrStrike
	attrHidden
)

// Theme the server renders with; the spike's static/app.js gives xterm.js
// the same, and the UI's terminal page draws on it.
const (
	themeFG = 0xd4d4d4
	themeBG = 0x1e1e1e
)

type attr struct {
	fg, bg uint32
	flags  uint8
}

type cell struct {
	ch   string // "" on the right half of a wide character
	w    uint8  // 1, 2, or 0 for that right half
	a    attr
	link uint16 // index into Screen.links; 0 is none
	// wrap marks a line's last cell when autowrap carried the cursor past
	// it: the next line continues this one (a soft wrap), which is how a
	// bare URL longer than a row is found whole (bareLinks). Any write to
	// the cell replaces it, clearing the mark.
	wrap bool
}

func blank(a attr) cell { return cell{ch: " ", w: 1, a: attr{bg: a.bg}} }

type parseState int

const (
	stGround parseState = iota
	stEsc
	stEscSkip // ESC ( X, ESC # X: one more byte, ignored
	stCSI
	stOSC
	stOSCEsc
	stString // DCS, APC, PM, SOS: ignored up to ST
	stStringEsc
)

// Screen is the emulator. Write feeds it; Snapshot reads it. Safe for
// concurrent use.
type Screen struct {
	mu sync.Mutex

	cols, rows int
	main, alt  [][]cell
	lines      [][]cell // main or alt
	altActive  bool
	scrollback [][]cell
	sbMax      int
	sbVersion  int

	cx, cy      int
	pendingWrap bool
	cur         attr
	curLink     uint16
	saved       struct {
		cx, cy int
		a      attr
	}
	top, bot int

	autowrap, cursorVisible, appCursor, insert, bracketedPaste bool

	links   []string
	linkIdx map[string]uint16

	state  parseState
	u8     []byte
	params []byte // raw CSI parameter bytes
	priv   byte   // CSI private marker: ? > = <
	inter  []byte // CSI intermediates
	osc    []byte

	// reply answers the queries an application sends its terminal (cursor
	// position, device attributes, colours). It is called with s.mu held
	// and must not call back into the Screen.
	reply func([]byte)

	version int // bumped on every change

	// noBareLinks turns bareLinks off: a test's seam (export_test.go), to
	// show a link's target came from the program's own OSC 8.
	noBareLinks bool
}

// bare is bareLinks over rows, or no links when they are switched off.
func (s *Screen) bare(rows [][]cell) [][]string {
	if s.noBareLinks {
		return make([][]string, len(rows))
	}
	return bareLinks(rows)
}

// NewScreen returns a blank screen. reply may be nil.
func NewScreen(cols, rows int, reply func([]byte)) *Screen {
	s := &Screen{sbMax: 1000, reply: reply}
	s.reset(cols, rows)
	return s
}

func (s *Screen) reset(cols, rows int) {
	s.cols, s.rows = cols, rows
	s.main = newGrid(cols, rows)
	s.alt = newGrid(cols, rows)
	s.lines = s.main
	s.altActive = false
	s.scrollback = nil
	s.sbVersion++
	s.cx, s.cy, s.pendingWrap = 0, 0, false
	s.cur, s.curLink = attr{}, 0
	s.top, s.bot = 0, rows-1
	s.autowrap, s.cursorVisible, s.appCursor, s.insert, s.bracketedPaste = true, true, false, false, false
	s.links, s.linkIdx = []string{""}, map[string]uint16{}
	s.state = stGround
	s.version++
}

func newGrid(cols, rows int) [][]cell {
	g := make([][]cell, rows)
	for i := range g {
		g[i] = newLine(cols, attr{})
	}
	return g
}

func newLine(cols int, a attr) []cell {
	l := make([]cell, cols)
	for i := range l {
		l[i] = blank(a)
	}
	return l
}

// Resize cuts or pads; it never reflows.
func (s *Screen) Resize(cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if cols == s.cols && rows == s.rows {
		return
	}
	fit := func(g [][]cell, keepBottom bool) [][]cell {
		// Keep the rows nearest the cursor: drop from the top when shrinking.
		if rows < len(g) {
			drop := len(g) - rows
			if !keepBottom {
				drop = 0
			}
			g = g[drop:][:rows:rows]
		}
		for len(g) < rows {
			g = append(g, newLine(cols, attr{}))
		}
		for i, l := range g {
			if len(l) > cols {
				g[i] = l[:cols:cols]
			} else {
				for len(l) < cols {
					l = append(l, blank(attr{}))
				}
				g[i] = l
			}
		}
		return g
	}
	shift := 0
	if rows < s.rows && s.cy >= rows {
		shift = s.cy - rows + 1
	}
	if shift > 0 && !s.altActive {
		// The rows pushed off the top go to scrollback, as xterm does.
		for _, l := range s.main[:shift] {
			s.pushScrollback(l)
		}
		s.main = s.main[shift:]
	}
	s.main = fit(s.main, false)
	s.alt = fit(s.alt, false)
	if s.altActive {
		s.lines = s.alt
	} else {
		s.lines = s.main
	}
	s.cols, s.rows = cols, rows
	s.cy -= shift
	s.cx, s.cy = clamp(s.cx, 0, cols-1), clamp(s.cy, 0, rows-1)
	s.top, s.bot = 0, rows-1
	s.pendingWrap = false
	s.version++
}

// Size reports the current size.
func (s *Screen) Size() (cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cols, s.rows
}

// AppCursor reports DECCKM: whether arrows are sent as ESC O x.
func (s *Screen) AppCursor() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.appCursor
}

// Version changes whenever the screen does.
func (s *Screen) Version() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.version
}

// Wipe overwrites every cell, scrollback included, before the Screen is
// dropped: the screen held what a program showed, which may include
// something typed into it.
func (s *Screen) Wipe() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, g := range [][][]cell{s.main, s.alt, s.scrollback} {
		for _, l := range g {
			for i := range l {
				l[i] = cell{}
			}
		}
	}
	s.scrollback = nil
	for i := range s.osc {
		s.osc[i] = 0
	}
	s.links = nil
}

func (s *Screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, b := range p {
		s.step(b)
	}
	s.version++
	return len(p), nil
}

func (s *Screen) step(b byte) {
	switch s.state {
	case stGround:
		if len(s.u8) > 0 || b >= 0x80 {
			s.u8 = append(s.u8, b)
			if utf8.FullRune(s.u8) {
				r, _ := utf8.DecodeRune(s.u8)
				s.u8 = s.u8[:0]
				s.print(r)
			} else if len(s.u8) >= utf8.UTFMax {
				s.u8 = s.u8[:0]
				s.print(utf8.RuneError)
			}
			return
		}
		if b < 0x20 || b == 0x7f {
			s.control(b)
			return
		}
		s.print(rune(b))
	case stEsc:
		s.escape(b)
	case stEscSkip:
		s.state = stGround
	case stCSI:
		switch {
		case b == 0x1b:
			s.state = stEsc
		case b == 0x18 || b == 0x1a:
			s.state = stGround
		case b < 0x20:
			s.control(b)
		case b >= '0' && b <= '?':
			if len(s.params) == 0 && len(s.inter) == 0 && (b == '?' || b == '>' || b == '=' || b == '<') && s.priv == 0 {
				s.priv = b
			} else if len(s.params) < 256 {
				s.params = append(s.params, b)
			}
		case b >= 0x20 && b <= 0x2f:
			if len(s.inter) < 4 {
				s.inter = append(s.inter, b)
			}
		case b >= 0x40 && b <= 0x7e:
			s.state = stGround
			s.csi(b)
		default:
			s.state = stGround
		}
	case stOSC:
		switch {
		case b == 0x07:
			s.state = stGround
			s.oscEnd(true)
		case b == 0x1b:
			s.state = stOSCEsc
		case b == 0x18 || b == 0x1a:
			s.state = stGround
		default:
			if len(s.osc) < 8192 {
				s.osc = append(s.osc, b)
			}
		}
	case stOSCEsc:
		if b == '\\' {
			s.state = stGround
			s.oscEnd(false)
			return
		}
		s.state = stEsc
		s.escape(b)
	case stString:
		if b == 0x1b {
			s.state = stStringEsc
		} else if b == 0x07 || b == 0x18 || b == 0x1a {
			s.state = stGround
		}
	case stStringEsc:
		if b == '\\' {
			s.state = stGround
		} else {
			s.state = stString
		}
	}
}

func (s *Screen) control(b byte) {
	switch b {
	case 0x07: // BEL
	case 0x08: // BS
		if s.cx > 0 {
			s.cx--
		}
		s.pendingWrap = false
	case 0x09: // HT
		s.cx = min((s.cx/8+1)*8, s.cols-1)
		s.pendingWrap = false
	case 0x0a, 0x0b, 0x0c:
		s.lineFeed()
	case 0x0d:
		s.cx = 0
		s.pendingWrap = false
	case 0x1b:
		s.state = stEsc
	}
}

func (s *Screen) escape(b byte) {
	s.state = stGround
	switch b {
	case '[':
		s.state = stCSI
		s.params, s.inter, s.priv = s.params[:0], s.inter[:0], 0
	case ']':
		s.state = stOSC
		s.osc = s.osc[:0]
	case 'P', '_', '^', 'X':
		s.state = stString
	case '(', ')', '*', '+', '#', '%':
		s.state = stEscSkip
	case '7':
		s.saveCursor()
	case '8':
		s.restoreCursor()
	case 'D':
		s.lineFeed()
	case 'E':
		s.cx = 0
		s.lineFeed()
	case 'M':
		s.reverseIndex()
	case 'c':
		s.reset(s.cols, s.rows)
	}
}

func (s *Screen) saveCursor() {
	s.saved.cx, s.saved.cy, s.saved.a = s.cx, s.cy, s.cur
}

func (s *Screen) restoreCursor() {
	s.cx, s.cy, s.cur = clamp(s.saved.cx, 0, s.cols-1), clamp(s.saved.cy, 0, s.rows-1), s.saved.a
	s.pendingWrap = false
}

func (s *Screen) print(r rune) {
	w := RuneWidth(r)
	if w == 0 {
		// Combining marks, variation selectors, ZWJ: onto the previous cell.
		x, y := s.cx-1, s.cy
		if s.pendingWrap {
			x = s.cx
		}
		if x >= 0 {
			c := &s.lines[y][x]
			if c.w == 0 && x > 0 {
				c = &s.lines[y][x-1]
			}
			if len(c.ch) < 32 {
				c.ch += string(r)
			}
		}
		return
	}
	if s.pendingWrap {
		if s.autowrap {
			s.lines[s.cy][s.cols-1].wrap = true
			s.cx = 0
			s.lineFeed()
		}
		s.pendingWrap = false
	}
	if w == 2 && s.cx == s.cols-1 {
		if !s.autowrap {
			return
		}
		s.lines[s.cy][s.cx] = blank(s.cur)
		s.lines[s.cy][s.cx].wrap = true
		s.cx = 0
		s.lineFeed()
	}
	line := s.lines[s.cy]
	if s.insert {
		copy(line[s.cx+w:], line[s.cx:])
	}
	s.clearHalf(line, s.cx)
	if w == 2 {
		s.clearHalf(line, s.cx+1)
	}
	line[s.cx] = cell{ch: string(r), w: uint8(w), a: s.cur, link: s.curLink}
	if w == 2 {
		line[s.cx+1] = cell{ch: "", w: 0, a: s.cur, link: s.curLink}
	}
	s.cx += w
	if s.cx >= s.cols {
		s.cx = s.cols - 1
		s.pendingWrap = true
	}
}

// clearHalf blanks the other half of a wide character about to be partly
// overwritten at x.
func (s *Screen) clearHalf(line []cell, x int) {
	if x >= len(line) {
		return
	}
	switch line[x].w {
	case 0:
		if x > 0 {
			line[x-1] = blank(line[x-1].a)
		}
	case 2:
		if x+1 < len(line) {
			line[x+1] = blank(line[x+1].a)
		}
	}
}

func (s *Screen) lineFeed() {
	s.pendingWrap = false
	if s.cy == s.bot {
		s.scrollUp(1)
	} else if s.cy < s.rows-1 {
		s.cy++
	}
}

func (s *Screen) reverseIndex() {
	s.pendingWrap = false
	if s.cy == s.top {
		s.scrollDown(1)
	} else if s.cy > 0 {
		s.cy--
	}
}

func (s *Screen) pushScrollback(l []cell) {
	s.scrollback = append(s.scrollback, l)
	if len(s.scrollback) > s.sbMax {
		over := len(s.scrollback) - s.sbMax
		for _, old := range s.scrollback[:over] {
			for i := range old {
				old[i] = cell{}
			}
		}
		s.scrollback = append(s.scrollback[:0:0], s.scrollback[over:]...)
	}
	s.sbVersion++
}

func (s *Screen) scrollUp(n int) {
	n = min(n, s.bot-s.top+1)
	for i := 0; i < n; i++ {
		if s.top == 0 && !s.altActive {
			s.pushScrollback(s.lines[s.top])
		}
		copy(s.lines[s.top:s.bot], s.lines[s.top+1:s.bot+1])
		s.lines[s.bot] = newLine(s.cols, s.cur)
	}
}

func (s *Screen) scrollDown(n int) {
	n = min(n, s.bot-s.top+1)
	for i := 0; i < n; i++ {
		copy(s.lines[s.top+1:s.bot+1], s.lines[s.top:s.bot])
		s.lines[s.top] = newLine(s.cols, s.cur)
	}
}

// csiParams splits the parameter bytes into groups of colon-separated
// sub-parameters; -1 is a parameter left out.
func (s *Screen) csiParams() [][]int {
	var out [][]int
	for _, grp := range strings.Split(string(s.params), ";") {
		var g []int
		for _, sub := range strings.Split(grp, ":") {
			n, err := strconv.Atoi(sub)
			if err != nil || n < 0 {
				n = -1
			}
			g = append(g, min(n, 65535))
		}
		out = append(out, g)
	}
	return out
}

// param is the i'th parameter, or def when it was left out.
func param(ps [][]int, i, def int) int {
	if i < len(ps) && len(ps[i]) > 0 && ps[i][0] >= 0 {
		return ps[i][0]
	}
	return def
}

func (s *Screen) csi(final byte) {
	ps := s.csiParams()
	n := func() int { return max(param(ps, 0, 1), 1) }
	if len(s.inter) > 0 {
		return // DECSCUSR (" q"), DECRQM ("$p") and the like: nothing to draw
	}
	switch s.priv {
	case '?':
		switch final {
		case 'h', 'l':
			for _, g := range ps {
				s.privateMode(g[0], final == 'h')
			}
		}
		return
	case '>':
		if final == 'c' && s.reply != nil {
			s.reply([]byte("\x1b[>0;10;1c"))
		}
		return
	case '=', '<':
		return
	}
	switch final {
	case '@':
		line := s.lines[s.cy]
		k := min(n(), s.cols-s.cx)
		copy(line[s.cx+k:], line[s.cx:])
		for i := s.cx; i < s.cx+k; i++ {
			line[i] = blank(s.cur)
		}
	case 'A':
		s.cy = max(s.cy-n(), s.boundTop())
	case 'B':
		s.cy = min(s.cy+n(), s.boundBot())
	case 'C', 'a':
		s.cx = min(s.cx+n(), s.cols-1)
	case 'D':
		s.cx = max(s.cx-n(), 0)
	case 'E':
		s.cy = min(s.cy+n(), s.boundBot())
		s.cx = 0
	case 'F':
		s.cy = max(s.cy-n(), s.boundTop())
		s.cx = 0
	case 'G', '`':
		s.cx = clamp(n()-1, 0, s.cols-1)
	case 'H', 'f':
		s.cy = clamp(max(param(ps, 0, 1), 1)-1, 0, s.rows-1)
		s.cx = clamp(max(param(ps, 1, 1), 1)-1, 0, s.cols-1)
	case 'I':
		for i := 0; i < n(); i++ {
			s.cx = min((s.cx/8+1)*8, s.cols-1)
		}
	case 'Z':
		for i := 0; i < n(); i++ {
			s.cx = max((s.cx-1)/8*8, 0)
		}
	case 'J':
		s.eraseDisplay(param(ps, 0, 0))
	case 'K':
		s.eraseLine(param(ps, 0, 0))
	case 'L':
		if s.cy >= s.top && s.cy <= s.bot {
			t := s.top
			s.top = s.cy
			s.scrollDown(n())
			s.top = t
			s.cx = 0
		}
	case 'M':
		if s.cy >= s.top && s.cy <= s.bot {
			t := s.top
			s.top = s.cy
			k := min(n(), s.bot-s.top+1)
			for i := 0; i < k; i++ {
				copy(s.lines[s.top:s.bot], s.lines[s.top+1:s.bot+1])
				s.lines[s.bot] = newLine(s.cols, s.cur)
			}
			s.top = t
			s.cx = 0
		}
	case 'P':
		line := s.lines[s.cy]
		k := min(n(), s.cols-s.cx)
		copy(line[s.cx:], line[s.cx+k:])
		for i := s.cols - k; i < s.cols; i++ {
			line[i] = blank(s.cur)
		}
	case 'S':
		s.scrollUp(n())
	case 'T':
		s.scrollDown(n())
	case 'X':
		line := s.lines[s.cy]
		for i := s.cx; i < min(s.cx+n(), s.cols); i++ {
			line[i] = blank(s.cur)
		}
	case 'd':
		s.cy = clamp(n()-1, 0, s.rows-1)
	case 'e':
		s.cy = min(s.cy+n(), s.rows-1)
	case 'm':
		s.sgr(ps)
	case 'n':
		if s.reply == nil {
			break
		}
		switch param(ps, 0, 0) {
		case 5:
			s.reply([]byte("\x1b[0n"))
		case 6:
			s.reply([]byte(fmt.Sprintf("\x1b[%d;%dR", s.cy+1, s.cx+1)))
		}
	case 'c':
		if s.reply != nil {
			s.reply([]byte("\x1b[?62;22c"))
		}
	case 'r':
		t, b := max(param(ps, 0, 1), 1)-1, max(param(ps, 1, s.rows), 1)-1
		if t < b && b < s.rows && t >= 0 {
			s.top, s.bot = t, b
			s.cx, s.cy = 0, 0
		}
	case 's':
		s.saveCursor()
	case 'u':
		s.restoreCursor()
	case 'h', 'l':
		if param(ps, 0, 0) == 4 {
			s.insert = final == 'h'
		}
	}
	if final != 'm' && final != 'n' && final != 'c' {
		s.pendingWrap = false
	}
}

func (s *Screen) boundTop() int {
	if s.cy >= s.top {
		return s.top
	}
	return 0
}

func (s *Screen) boundBot() int {
	if s.cy <= s.bot {
		return s.bot
	}
	return s.rows - 1
}

func (s *Screen) privateMode(m int, on bool) {
	switch m {
	case 1:
		s.appCursor = on
	case 7:
		s.autowrap = on
	case 25:
		s.cursorVisible = on
	case 2004:
		s.bracketedPaste = on
	case 47, 1047, 1049:
		if on == s.altActive {
			return
		}
		if m == 1049 && on {
			s.saveCursor()
		}
		if on {
			s.alt = newGrid(s.cols, s.rows)
			s.lines = s.alt
		} else {
			s.lines = s.main
		}
		s.altActive = on
		if m == 1049 && !on {
			s.restoreCursor()
		}
	}
}

func (s *Screen) eraseDisplay(mode int) {
	switch mode {
	case 0:
		s.eraseLine(0)
		for y := s.cy + 1; y < s.rows; y++ {
			s.lines[y] = newLine(s.cols, s.cur)
		}
	case 1:
		s.eraseLine(1)
		for y := 0; y < s.cy; y++ {
			s.lines[y] = newLine(s.cols, s.cur)
		}
	case 2:
		for y := range s.lines {
			s.lines[y] = newLine(s.cols, s.cur)
		}
	case 3:
		s.scrollback = nil
		s.sbVersion++
	}
}

func (s *Screen) eraseLine(mode int) {
	line := s.lines[s.cy]
	from, to := 0, s.cols
	switch mode {
	case 0:
		from = s.cx
	case 1:
		to = s.cx + 1
	}
	for i := from; i < to && i < s.cols; i++ {
		line[i] = blank(s.cur)
	}
	if from > 0 && from < s.cols && line[from].w == 0 {
		line[from-1] = blank(s.cur)
	}
}

func (s *Screen) sgr(ps [][]int) {
	if len(ps) == 0 {
		ps = [][]int{{0}}
	}
	for i := 0; i < len(ps); i++ {
		g := ps[i]
		p := g[0]
		if p < 0 {
			p = 0
		}
		switch {
		case p == 0:
			s.cur = attr{}
		case p == 1:
			s.cur.flags |= attrBold
		case p == 2:
			s.cur.flags |= attrDim
		case p == 3:
			s.cur.flags |= attrItalic
		case p == 4:
			if len(g) > 1 && g[1] == 0 {
				s.cur.flags &^= attrUnderline
			} else {
				s.cur.flags |= attrUnderline
			}
		case p == 7:
			s.cur.flags |= attrInverse
		case p == 8:
			s.cur.flags |= attrHidden
		case p == 9:
			s.cur.flags |= attrStrike
		case p == 22:
			s.cur.flags &^= attrBold | attrDim
		case p == 23:
			s.cur.flags &^= attrItalic
		case p == 24:
			s.cur.flags &^= attrUnderline
		case p == 27:
			s.cur.flags &^= attrInverse
		case p == 28:
			s.cur.flags &^= attrHidden
		case p == 29:
			s.cur.flags &^= attrStrike
		case p >= 30 && p <= 37:
			s.cur.fg = colIndex | uint32(p-30)
		case p == 39:
			s.cur.fg = colDefault
		case p >= 40 && p <= 47:
			s.cur.bg = colIndex | uint32(p-40)
		case p == 49:
			s.cur.bg = colDefault
		case p >= 90 && p <= 97:
			s.cur.fg = colIndex | uint32(p-90+8)
		case p >= 100 && p <= 107:
			s.cur.bg = colIndex | uint32(p-100+8)
		case p == 38 || p == 48 || p == 58:
			var c uint32
			var ok bool
			if len(g) > 1 { // colon form: 38:5:n or 38:2:[cs]:r:g:b
				c, ok = extColor(g[1:], true)
			} else { // semicolon form consumes the following groups
				var rest []int
				for _, gg := range ps[i+1:] {
					rest = append(rest, gg[0])
				}
				var used int
				c, ok, used = extColorSemi(rest)
				i += used
			}
			if ok && p == 38 {
				s.cur.fg = c
			} else if ok && p == 48 {
				s.cur.bg = c
			}
		}
	}
}

func extColor(sub []int, colon bool) (uint32, bool) {
	if len(sub) == 0 {
		return 0, false
	}
	switch sub[0] {
	case 5:
		if len(sub) >= 2 && sub[1] >= 0 {
			return colIndex | uint32(sub[1]&0xff), true
		}
	case 2:
		v := sub[1:]
		if colon && len(v) >= 4 {
			v = v[1:] // colour-space id
		}
		if len(v) >= 3 {
			r, g, b := max(v[0], 0)&0xff, max(v[1], 0)&0xff, max(v[2], 0)&0xff
			return colRGB | uint32(r<<16|g<<8|b), true
		}
	}
	return 0, false
}

func extColorSemi(rest []int) (uint32, bool, int) {
	if len(rest) == 0 {
		return 0, false, 0
	}
	switch rest[0] {
	case 5:
		if len(rest) >= 2 {
			c, ok := extColor(rest[:2], false)
			return c, ok, 2
		}
		return 0, false, len(rest)
	case 2:
		if len(rest) >= 4 {
			c, ok := extColor(rest[:4], false)
			return c, ok, 4
		}
		return 0, false, len(rest)
	}
	return 0, false, 1
}

func (s *Screen) oscEnd(bel bool) {
	body := string(s.osc)
	for i := range s.osc {
		s.osc[i] = 0
	}
	s.osc = s.osc[:0]
	num, rest, _ := strings.Cut(body, ";")
	term := "\x1b\\"
	if bel {
		term = "\x07"
	}
	switch num {
	case "8": // OSC 8 ; params ; URI
		_, uri, _ := strings.Cut(rest, ";")
		s.curLink = s.link(uri)
	case "10", "11":
		if rest == "?" && s.reply != nil {
			c := themeFG
			if num == "11" {
				c = themeBG
			}
			r, g, b := c>>16&0xff, c>>8&0xff, c&0xff
			s.reply([]byte(fmt.Sprintf("\x1b]%s;rgb:%02x%02x/%02x%02x/%02x%02x%s", num, r, r, g, g, b, b, term)))
		}
	}
}

func (s *Screen) link(uri string) uint16 {
	if uri == "" {
		return 0
	}
	if i, ok := s.linkIdx[uri]; ok {
		return i
	}
	if len(s.links) >= 4096 {
		return 0
	}
	s.links = append(s.links, uri)
	i := uint16(len(s.links) - 1)
	s.linkIdx[uri] = i
	return i
}

func clamp(v, lo, hi int) int { return max(lo, min(v, hi)) }

// --- snapshots ---------------------------------------------------------------

// Style is one run's look, resolved to CSS colours so the page does no
// terminal logic of its own.
type Style struct {
	FG     string `json:"fg,omitempty"`
	BG     string `json:"bg,omitempty"`
	Bold   bool   `json:"b,omitempty"`
	Dim    bool   `json:"d,omitempty"`
	Italic bool   `json:"i,omitempty"`
	Under  bool   `json:"u,omitempty"`
	Strike bool   `json:"s,omitempty"`
	Cursor bool   `json:"c,omitempty"`
	Href   string `json:"h,omitempty"`
}

// Run is [text, style index].
type Run [2]any

// Snapshot is what the HTML renderer draws.
type Snapshot struct {
	Cols       int     `json:"cols"`
	Rows       int     `json:"rows"`
	Alt        bool    `json:"alt"`
	Lines      [][]Run `json:"lines"`
	Scrollback [][]Run `json:"sb,omitempty"`
	SBVersion  int     `json:"sbv"`
	Styles     []Style `json:"styles"`
	Version    int     `json:"v"`
	AppCursor  bool    `json:"appCursor"`
	Paste      bool    `json:"paste"`
	styleIdx   map[Style]int
}

// Snapshot renders the screen. The scrollback is included only when its
// version differs from sbv, since it changes far less often than the screen.
func (s *Screen) Snapshot(sbv int) Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	snap := Snapshot{Cols: s.cols, Rows: s.rows, Alt: s.altActive, SBVersion: s.sbVersion, Version: s.version,
		AppCursor: s.appCursor, Paste: s.bracketedPaste, styleIdx: map[Style]int{}}
	withSB := sbv != s.sbVersion
	// Bare URLs are found over whole lines (joins): the scrollback when
	// it is sent, or else only its rows that wrap into the screen's first.
	// The alternate screen continues no scrollback row.
	var sbLinks, lineLinks [][]string
	if s.altActive {
		if withSB {
			sbLinks = s.bare(s.scrollback)
		}
		lineLinks = s.bare(s.lines)
	} else {
		n := len(s.scrollback)
		from := 0
		if !withSB {
			from = n
			for from > 0 && n-from < maxLinkRows && joins(s.scrollback[from-1], s.lineAfter(from-1)) {
				from--
			}
		}
		all := s.bare(append(s.scrollback[from:n:n], s.lines...))
		sbLinks, lineLinks = all[:n-from], all[n-from:]
	}
	if withSB {
		for i, l := range s.scrollback {
			snap.Scrollback = append(snap.Scrollback, s.runs(&snap, l, -1, sbLinks[i]))
		}
		if snap.Scrollback == nil {
			snap.Scrollback = [][]Run{}
		}
	}
	for y, l := range s.lines {
		cx := -1
		if s.cursorVisible && y == s.cy {
			cx = s.cx
		}
		snap.Lines = append(snap.Lines, s.runs(&snap, l, cx, lineLinks[y]))
	}
	return snap
}

// lineAfter is the line after scrollback row i: the next scrollback row, or
// the screen's first.
func (s *Screen) lineAfter(i int) []cell {
	if i+1 < len(s.scrollback) {
		return s.scrollback[i+1]
	}
	return s.lines[0]
}

// runs renders one line; bare is its cells' bare-URL links (bareLinks), nil
// for none.
func (s *Screen) runs(snap *Snapshot, l []cell, cursorX int, bare []string) []Run {
	// Trim trailing default blanks (but never past the cursor).
	end := len(l)
	for end > 0 && end-1 != cursorX && l[end-1].ch == " " && l[end-1].a == (attr{}) && l[end-1].link == 0 {
		end--
	}
	var out []Run
	var buf strings.Builder
	cur := -1
	flush := func() {
		if buf.Len() > 0 {
			out = append(out, Run{buf.String(), cur})
			buf.Reset()
		}
	}
	for x := 0; x < end; x++ {
		c := l[x]
		if c.w == 0 {
			continue
		}
		st := s.style(c, x == cursorX)
		if st.Href == "" && bare != nil {
			st.Href = bare[x]
		}
		i, ok := snap.styleIdx[st]
		if !ok {
			i = len(snap.Styles)
			snap.Styles = append(snap.Styles, st)
			snap.styleIdx[st] = i
		}
		if i != cur {
			flush()
			cur = i
		}
		ch := c.ch
		if ch == "" {
			ch = " "
		}
		if c.a.flags&attrHidden != 0 {
			ch = strings.Repeat(" ", int(c.w))
		}
		buf.WriteString(ch)
		if textDefault(ch) {
			// Asks for text presentation (present.go): a page font without
			// the glyph must not fall back to a colour emoji, which ignores
			// the run's colour.
			buf.WriteRune(vs15)
		}
	}
	flush()
	if out == nil {
		out = []Run{}
	}
	return out
}

func (s *Screen) style(c cell, cursor bool) Style {
	fg, bg := c.a.fg, c.a.bg
	if c.a.flags&attrBold != 0 && fg&colKind == colIndex && fg&0xff < 8 {
		fg += 8 // bold as bright, as xterm.js does by default for the first eight
	}
	fgs, bgs := cssColor(fg, themeFG), cssColor(bg, themeBG)
	if c.a.flags&attrInverse != 0 != cursor {
		fgs, bgs = bgs, fgs
	}
	st := Style{
		Bold: c.a.flags&attrBold != 0, Dim: c.a.flags&attrDim != 0, Italic: c.a.flags&attrItalic != 0,
		Under: c.a.flags&attrUnderline != 0, Strike: c.a.flags&attrStrike != 0, Cursor: cursor,
	}
	if fgs != cssHex(themeFG) {
		st.FG = fgs
	}
	if bgs != cssHex(themeBG) {
		st.BG = bgs
	}
	if c.link != 0 && int(c.link) < len(s.links) {
		st.Href = s.links[c.link]
	}
	return st
}

func cssHex(c uint32) string { return fmt.Sprintf("#%06x", c&0xffffff) }

func cssColor(c uint32, def uint32) string {
	switch c & colKind {
	case colIndex:
		return cssHex(palette[c&0xff])
	case colRGB:
		return cssHex(c)
	}
	return cssHex(def)
}

// palette is xterm's 256 colours, the first sixteen as xterm.js's default
// theme has them.
var palette = func() [256]uint32 {
	var p [256]uint32
	copy(p[:], []uint32{
		0x2e3436, 0xcc0000, 0x4e9a06, 0xc4a000, 0x3465a4, 0x75507b, 0x06989a, 0xd3d7cf,
		0x555753, 0xef2929, 0x8ae234, 0xfce94f, 0x729fcf, 0xad7fa8, 0x34e2e2, 0xeeeeec,
	})
	steps := []uint32{0, 0x5f, 0x87, 0xaf, 0xd7, 0xff}
	for i := 0; i < 216; i++ {
		p[16+i] = steps[i/36]<<16 | steps[i/6%6]<<8 | steps[i%6]
	}
	for i := 0; i < 24; i++ {
		v := uint32(8 + i*10)
		p[232+i] = v<<16 | v<<8 | v
	}
	return p
}()

// Text returns the screen as plain text, one line per row, trailing blanks
// trimmed. For tests.
func (s *Screen) Text() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	for _, l := range s.lines {
		var lb strings.Builder
		for _, c := range l {
			if c.w == 0 {
				continue
			}
			lb.WriteString(c.ch)
		}
		b.WriteString(strings.TrimRight(lb.String(), " "))
		b.WriteByte('\n')
	}
	return b.String()
}
