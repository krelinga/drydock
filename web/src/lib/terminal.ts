// The web terminal's page logic that needs no DOM (per-workspace-claude
// design, *Stage 1, as decided*): reading the screen stream's SSE frames,
// which link targets may become links, the key row, and the size that fits.
//
// The page does no terminal emulation: internal/terminal's Screen renders on
// the server, and a frame is rows of styled runs (Spike 11's server renderer).

import type { TerminalFrame, TerminalRun, TerminalStyle } from '../core/types'

/**
 * SseReader turns the screen stream's bytes into frames: `data:` lines,
 * events split by a blank line; comments (`: ping`) and anything else
 * ignored. Text arrives in arbitrary chunks, so a partial event is kept.
 */
export class SseReader {
  private buf = ''
  private data: string[] = []

  /** Feeds a chunk of text; returns the frames it completed. */
  push(chunk: string): TerminalFrame[] {
    this.buf += chunk
    const out: TerminalFrame[] = []
    for (;;) {
      const i = this.buf.indexOf('\n')
      if (i < 0) break
      let line = this.buf.slice(0, i)
      this.buf = this.buf.slice(i + 1)
      if (line.endsWith('\r')) line = line.slice(0, -1)
      if (line === '') {
        if (this.data.length > 0) {
          try {
            out.push(JSON.parse(this.data.join('\n')) as TerminalFrame)
          } catch {
            // Not a frame: skipped, as an unknown event would be.
          }
          this.data = []
        }
        continue
      }
      if (line.startsWith('data:')) this.data.push(line.slice(line.startsWith('data: ') ? 6 : 5))
    }
    return out
  }
}

/**
 * The link a run may carry. A program on the terminal chooses its OSC 8
 * targets, so only an absolute http(s) URL becomes a link: never
 * `javascript:`, `data:` or a relative path into Drydock's own origin.
 */
export function safeHref(h: string | undefined): string | null {
  if (h === undefined || h === '') return null
  let u: URL
  try {
    u = new URL(h)
  } catch {
    return null
  }
  return u.protocol === 'https:' || u.protocol === 'http:' ? u.href : null
}

/** A run's look, as an object for Vue's :style (the CSSOM, which the CSP allows). */
export function runStyle(st: TerminalStyle | undefined): Record<string, string> {
  const out: Record<string, string> = {}
  if (st === undefined) return out
  if (st.fg) out.color = st.fg
  if (st.bg) out.backgroundColor = st.bg
  if (st.b) out.fontWeight = '700'
  if (st.d) out.opacity = '0.6'
  if (st.i) out.fontStyle = 'italic'
  const lines = [st.u ? 'underline' : '', st.s ? 'line-through' : ''].filter((x) => x !== '')
  if (lines.length > 0) out.textDecoration = lines.join(' ')
  return out
}

/** A row's text, for tests and for reading. */
export function rowText(row: TerminalRun[]): string {
  return row.map((r) => r[0]).join('')
}

/** The key row: the names the input route takes, and what each button says. */
export const KEY_ROW: readonly { key: string; label: string; aria: string }[] = [
  { key: 'enter', label: '⏎', aria: 'Enter' },
  { key: 'esc', label: 'Esc', aria: 'Escape' },
  { key: 'tab', label: 'Tab', aria: 'Tab' },
  { key: 'backtab', label: '⇧Tab', aria: 'Shift Tab' },
  { key: 'up', label: '↑', aria: 'Up' },
  { key: 'down', label: '↓', aria: 'Down' },
  { key: 'left', label: '←', aria: 'Left' },
  { key: 'right', label: '→', aria: 'Right' },
  { key: 'backspace', label: '⌫', aria: 'Backspace' },
  { key: 'ctrl-c', label: '^C', aria: 'Control C' },
  { key: 'ctrl-d', label: '^D', aria: 'Control D' },
  { key: 'pgup', label: 'PgUp', aria: 'Page up' },
  { key: 'pgdn', label: 'PgDn', aria: 'Page down' },
]

/** The server's size bounds (internal/terminal). */
export const COLS = { min: 10, max: 500 } as const
export const ROWS = { min: 4, max: 200 } as const

/**
 * The terminal size that fits a box of width × height pixels at a cell of
 * cellW × cellH, within the server's bounds. A phone's portrait width is
 * about 45 columns; Claude Code lays itself out to whatever it is given.
 */
export function fit(width: number, height: number, cellW: number, cellH: number): { cols: number; rows: number } {
  const clamp = (v: number, b: { min: number; max: number }) => Math.max(b.min, Math.min(b.max, v))
  const cols = cellW > 0 ? Math.floor(width / cellW) : 80
  const rows = cellH > 0 ? Math.floor(height / cellH) : 24
  return { cols: clamp(cols, COLS), rows: clamp(rows, ROWS) }
}
