package terminal

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// What a snapshot adds to the screen's text so the page shows it as a
// terminal would: links for bare URLs, and text presentation asked for.

// maxLinkRows bounds how many soft-wrapped rows one bare URL may span, and so
// how far back into the scrollback a snapshot without it looks.
const maxLinkRows = 64

// maxLinkLen is the longest bare URL made a link; a longer one stays text.
const maxLinkLen = 8 << 10

// urlChars are RFC 3986's characters: what a bare URL is made of.
const urlChars = `A-Za-z0-9\-._~:/?#\[\]@!$&'()*+,;=%`

// bareURL is an absolute http(s) URL as a terminal prints one: RFC 3986's
// characters only, so a URL ends at a space, a quote mark or a box edge. The
// page takes only http(s) targets too (web/src/lib/terminal.ts safeHref).
var bareURL = regexp.MustCompile(`https?://[` + urlChars + `]+`)

var urlChar = regexp.MustCompile(`^[` + urlChars + `]$`)

// wrapped reports whether a line continues on the next (a soft wrap).
func wrapped(l []cell) bool { return len(l) > 0 && l[len(l)-1].wrap }

// joins reports whether line a runs on into line b, the line after it: a
// soft wrap, or a hard break inside a styled URL (hardBroken).
func joins(a, b []cell) bool { return wrapped(a) || hardBroken(a, b) }

// hardBroken reports whether a is one row of a URL a program broke at the
// row's edge itself, and b the rest of it: every cell of a, to its last
// column, is a URL character in one style that is not the default (neither
// an OSC 8 link nor hidden), b's first cell is a URL character in that same
// style, and b does not itself start a URL (http:// or https://).
//
// It is a heuristic resting on Claude Code's output, a stopgap for tmux
// older than 3.4; the cleaner fix is OSC 8 reaching the screen. Claude Code
// (Ink) breaks a long line itself, so its sign-in URL reaches the terminal
// as rows of exactly the terminal's width, each starting at the first
// column and ended by a newline of its own, in its subdued colour (38;5;246
// on 2.1.289), each row in an OSC 8 link to the whole URL. tmux older than
// 3.4 (Debian bookworm's 3.3a, measured) drops the OSC 8 and draws each row
// by cursor position, so no soft wrap is left to find the whole URL by.
// Requiring the whole row to be one styled run of URL characters keeps a
// program's own word wrap (which drops the space at the break) from joining
// prose onto a URL, the default style keeps an unstyled URL that ends at a
// row's edge from running on into the next row's text, and refusing a b
// that starts a URL keeps two full-width URLs on consecutive rows apart.
func hardBroken(a, b []cell) bool {
	if len(a) == 0 || len(b) == 0 {
		return false
	}
	st := a[0].a
	if st.fg == colDefault && st.bg == colDefault && st.flags == 0 {
		return false
	}
	plain := func(c cell) bool {
		return c.w == 1 && c.link == 0 && c.a == st && c.a.flags&attrHidden == 0 && urlChar.MatchString(c.ch)
	}
	for _, c := range a {
		if !plain(c) {
			return false
		}
	}
	if !plain(b[0]) {
		return false
	}
	var head strings.Builder
	for _, c := range b {
		if head.Len() >= len("https://") {
			break
		}
		head.WriteString(c.ch)
	}
	h := head.String()
	return !strings.HasPrefix(h, "http://") && !strings.HasPrefix(h, "https://")
}

// bareLinks finds the bare URLs in rows — text that is not already an OSC 8
// link and not hidden — across the rows a line runs on into (joins: a soft
// wrap, or a styled URL a program broke at the edge itself), so a URL longer
// than a row is one link to the whole URL on every row it spans. It returns a
// link per cell for each row with one, nil for the rest.
//
// It exists for tmux older than 3.4 (Debian bookworm's 3.3a, measured), which
// drops OSC 8, so Claude Code's sign-in URL reaches the screen as text alone,
// hard-broken into rows (hardBroken); tmux 3.4 passes OSC 8 through when the
// client declares the hyperlinks feature (internal/wsclaude.TmuxClient). An
// unstyled URL that ends at a row's edge with a hard newline after it does
// not run on into the next row's text.
func bareLinks(rows [][]cell) [][]string {
	out := make([][]string, len(rows))
	type pos struct{ y, x int }
	var b strings.Builder
	var at []pos
	for i := 0; i < len(rows); {
		j := i
		for j < len(rows)-1 && j-i < maxLinkRows-1 && joins(rows[j], rows[j+1]) {
			j++
		}
		b.Reset()
		at = at[:0]
		for y := i; y <= j; y++ {
			for x, c := range rows[y] {
				switch {
				case c.w == 0:
					continue
				case c.link != 0 || c.a.flags&attrHidden != 0 || c.ch == "":
					b.WriteByte(' ')
					at = append(at, pos{-1, -1})
					continue
				}
				b.WriteString(c.ch)
				for range len(c.ch) {
					at = append(at, pos{y, x})
				}
			}
		}
		if text := b.String(); strings.Contains(text, "://") {
			for _, m := range bareURL.FindAllStringIndex(text, -1) {
				// Too long is skipped before any work on it: a program
				// chooses what it prints, so the cost must not be its.
				if m[1]-m[0] > maxLinkLen {
					continue
				}
				u, _ := trimURL(text[m[0]:m[1]])
				if len(u) <= strings.Index(u, "://")+3 {
					continue
				}
				for k := m[0]; k < m[0]+len(u); k++ {
					p := at[k]
					if out[p.y] == nil {
						out[p.y] = make([]string, len(rows[p.y]))
					}
					out[p.y][p.x] = u
				}
			}
		}
		i = j + 1
	}
	return out
}

// trimURL drops what prose puts after a URL: closing punctuation, and a
// closing bracket the URL did not open. Brackets are counted once and kept
// as it trims, so it is linear in len(u); work is the bytes it examined, for
// the test that holds it to that.
func trimURL(u string) (_ string, work int) {
	var open, shut [2]int // ( ) and [ ]
	for i := 0; i < len(u); i++ {
		work++
		switch u[i] {
		case '(':
			open[0]++
		case ')':
			shut[0]++
		case '[':
			open[1]++
		case ']':
			shut[1]++
		}
	}
	for len(u) > 0 {
		work++
		last := u[len(u)-1]
		switch {
		case strings.IndexByte(".,:;!?'", last) >= 0:
		case last == ')' && open[0] < shut[0]:
			shut[0]--
		case last == ']' && open[1] < shut[1]:
			shut[1]--
		default:
			return u, work
		}
		u = u[:len(u)-1]
	}
	return u, work
}

// vs15 is VARIATION SELECTOR-15, which asks for a character's text
// presentation.
const vs15 = '\ufe0e'

// textDefault reports whether a cell's text is a single character that is
// an emoji whose default presentation is text (Emoji=Yes,
// Emoji_Presentation=No: ⚠ ✔ ⏺ ✳ ▶ and the like), given with no variation
// selector. A terminal draws one as text in its colour; a browser whose page
// font lacks the glyph may fall back to a colour emoji font, which ignores
// CSS color. The snapshot adds VS15 after it, as Claude Code itself does for
// its check mark (U+2714 U+FE0E in the recorded corpus).
func textDefault(ch string) bool {
	r, n := utf8.DecodeRuneInString(ch)
	return n == len(ch) && r > 0x7f && unicode.Is(textDefaultEmoji, r)
}

// textDefaultEmoji is every single code point that emoji-test.txt (Emoji
// 12.0) lists as "unqualified": the emoji with a text default and an emoji
// variation sequence, ASCII (# * 0-9) left out.
var textDefaultEmoji = &unicode.RangeTable{
	R16: []unicode.Range16{
		{0x00a9, 0x00a9, 1}, {0x00ae, 0x00ae, 1}, {0x203c, 0x203c, 1}, {0x2049, 0x2049, 1},
		{0x2122, 0x2122, 1}, {0x2139, 0x2139, 1}, {0x2194, 0x2199, 1}, {0x21a9, 0x21aa, 1},
		{0x2328, 0x2328, 1}, {0x23cf, 0x23cf, 1}, {0x23ed, 0x23ef, 1}, {0x23f1, 0x23f2, 1},
		{0x23f8, 0x23fa, 1}, {0x24c2, 0x24c2, 1}, {0x25aa, 0x25ab, 1}, {0x25b6, 0x25b6, 1},
		{0x25c0, 0x25c0, 1}, {0x25fb, 0x25fc, 1}, {0x2600, 0x2604, 1}, {0x260e, 0x260e, 1},
		{0x2611, 0x2611, 1}, {0x2618, 0x2618, 1}, {0x261d, 0x261d, 1}, {0x2620, 0x2620, 1},
		{0x2622, 0x2623, 1}, {0x2626, 0x2626, 1}, {0x262a, 0x262a, 1}, {0x262e, 0x262f, 1},
		{0x2638, 0x263a, 1}, {0x2640, 0x2640, 1}, {0x2642, 0x2642, 1}, {0x265f, 0x2660, 1},
		{0x2663, 0x2663, 1}, {0x2665, 0x2666, 1}, {0x2668, 0x2668, 1}, {0x267b, 0x267b, 1},
		{0x267e, 0x267e, 1}, {0x2692, 0x2692, 1}, {0x2694, 0x2697, 1}, {0x2699, 0x2699, 1},
		{0x269b, 0x269c, 1}, {0x26a0, 0x26a0, 1}, {0x26b0, 0x26b1, 1}, {0x26c8, 0x26c8, 1},
		{0x26cf, 0x26cf, 1}, {0x26d1, 0x26d1, 1}, {0x26d3, 0x26d3, 1}, {0x26e9, 0x26e9, 1},
		{0x26f0, 0x26f1, 1}, {0x26f4, 0x26f4, 1}, {0x26f7, 0x26f9, 1}, {0x2702, 0x2702, 1},
		{0x2708, 0x2709, 1}, {0x270c, 0x270d, 1}, {0x270f, 0x270f, 1}, {0x2712, 0x2712, 1},
		{0x2714, 0x2714, 1}, {0x2716, 0x2716, 1}, {0x271d, 0x271d, 1}, {0x2721, 0x2721, 1},
		{0x2733, 0x2734, 1}, {0x2744, 0x2744, 1}, {0x2747, 0x2747, 1}, {0x2763, 0x2764, 1},
		{0x27a1, 0x27a1, 1}, {0x2934, 0x2935, 1}, {0x2b05, 0x2b07, 1}, {0x3030, 0x3030, 1},
		{0x303d, 0x303d, 1}, {0x3297, 0x3297, 1}, {0x3299, 0x3299, 1},
	},
	R32: []unicode.Range32{
		{0x1f170, 0x1f171, 1}, {0x1f17e, 0x1f17f, 1}, {0x1f202, 0x1f202, 1}, {0x1f237, 0x1f237, 1},
		{0x1f321, 0x1f321, 1}, {0x1f324, 0x1f32c, 1}, {0x1f336, 0x1f336, 1}, {0x1f37d, 0x1f37d, 1},
		{0x1f396, 0x1f397, 1}, {0x1f399, 0x1f39b, 1}, {0x1f39e, 0x1f39f, 1}, {0x1f3cb, 0x1f3ce, 1},
		{0x1f3d4, 0x1f3df, 1}, {0x1f3f3, 0x1f3f3, 1}, {0x1f3f5, 0x1f3f5, 1}, {0x1f3f7, 0x1f3f7, 1},
		{0x1f43f, 0x1f43f, 1}, {0x1f441, 0x1f441, 1}, {0x1f4fd, 0x1f4fd, 1}, {0x1f549, 0x1f54a, 1},
		{0x1f56f, 0x1f570, 1}, {0x1f573, 0x1f579, 1}, {0x1f587, 0x1f587, 1}, {0x1f58a, 0x1f58d, 1},
		{0x1f590, 0x1f590, 1}, {0x1f5a5, 0x1f5a5, 1}, {0x1f5a8, 0x1f5a8, 1}, {0x1f5b1, 0x1f5b2, 1},
		{0x1f5bc, 0x1f5bc, 1}, {0x1f5c2, 0x1f5c4, 1}, {0x1f5d1, 0x1f5d3, 1}, {0x1f5dc, 0x1f5de, 1},
		{0x1f5e1, 0x1f5e1, 1}, {0x1f5e3, 0x1f5e3, 1}, {0x1f5e8, 0x1f5e8, 1}, {0x1f5ef, 0x1f5ef, 1},
		{0x1f5f3, 0x1f5f3, 1}, {0x1f5fa, 0x1f5fa, 1}, {0x1f6cb, 0x1f6cb, 1}, {0x1f6cd, 0x1f6cf, 1},
		{0x1f6e0, 0x1f6e5, 1}, {0x1f6e9, 0x1f6e9, 1}, {0x1f6f0, 0x1f6f0, 1}, {0x1f6f3, 0x1f6f3, 1},
	},
	LatinOffset: 2,
}
