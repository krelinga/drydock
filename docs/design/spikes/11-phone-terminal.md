# Spike 11 — What does Claude Code's terminal look like on a phone?

**Question** (the owner's): Drydock might grow a web terminal in its UI. The owner would run `claude`
there interactively: the login, the first-run prompts, and perhaps the conversation itself via
`claude --rc` in tmux. *"How the terminal output looks on my phone … is one of the biggest
unknowns."* There are two candidate renderers. One is xterm.js in the page over a websocket. The
other is a server-side emulator that sends rendered rows, the approach #217 leans to. #221 adds a
condition: whichever is chosen must work under the Drydock UI's own Content-Security-Policy.

**Answer: owed.** It waits on the owner's run on a real phone
([the harness README's steps](harness-11-phone-terminal/README.md#the-owners-run-on-a-phone), and the
[results table](#the-owners-run) below). The headless check settled one thing first. **xterm.js's
default DOM renderer does not work under `internal/web.CSP`. Its WebGL renderer does, and so does
the server-side renderer.**

- **Verified against:** the recorded corpus of Claude Code `2.1.289`, replayed by `fakeclaude`, plus a
  synthetic TUI. **Live `claude` was not run.** Run headless: Playwright's Chromium and WebKit at
  390×844 in this devcontainer, against xterm.js 6.0.0 and `@xterm/addon-webgl` 0.19.0, vendored.
  No real phone, no Caddy, and no preview proxy were involved.
- **Date:** 2026-12-11.
- **Harness:** [`harness-11-phone-terminal/`](harness-11-phone-terminal/). It is one Go program with
  a page. Its README names the command for each result.

---

## Results so far (headless)

| # | Measurement | Result | How |
|---|---|---|---|
| A1 | xterm.js, **DOM renderer**, under `internal/web.CSP` (`style-src 'self'`) | **broken**: 523 violations in Chromium and 533–669 in WebKit, all `style-src-elem` and `style-src-attr` raised by `xterm.mjs`. Blocking its `<style>` elements loses the cell grid, the colours and the monospace font. The text falls back to a proportional font, unaligned and uncoloured (`screenshots/*-xterm-chromium-dom.png`) | `shots.mjs … chromium dom`, `webkit dom` |
| A2 | xterm.js, **WebGL renderer**, under `internal/web.CSP` | **works**: it renders correctly in both engines. 10 (Chromium) and 16 (WebKit) `style-src-elem` violations remain. Chromium attributes its 10 to `xterm.mjs`, probably its core's scrollbar style, which the WebGL renderer does not replace. WebKit attributes some of its 16 only to "page". None of them was visible (`demo-xterm-webkit-webgl.png`, `serve-xterm-chromium-webgl.png`) | `shots.mjs … chromium webgl`, `webkit webgl` |
| A3 | the **server renderer** under `internal/web.CSP` | **works**, and no violation was attributed to it. It styles runs through the CSSOM (`el.style.color = …`), which `style-src` does not govern (`login-server-chromium-dom.png`, `demo-server-webkit-dom.png`) | the same runs |
| A4 | xterm.js DOM with `'unsafe-inline'` added to `style-src` (**comparison only**) | works, 0 violations (`demo-xterm-chromium-dom-csp-relaxed.png`) | `-csp relaxed` |
| A5 | The two renderers agree | at 48 columns, `replay:serve` and `demo` render line for line the same in xterm.js (WebGL) and in the server renderer. That is the cross-check on the hand-written emulator | screenshots |
| A6 | Keyboard input into xterm.js, and a line from the form | both reached the program, in both engines (a headless key event, not a phone keyboard) | `shots.mjs` prints it |
| A7 | The login URL | **already an OSC 8 hyperlink on 2.1.289.** It is in the recorded `login-url-80col`, which #217 called unmeasured. The server renderer makes the whole URL one link, so it is tappable however it wraps | `vt_test.go` (`TestScreenCorpusLoginLink`) |
| A8 | `replay:serve` at phone width | the recorded repaint (`ESC[6A ESC[J`) assumes the 200 columns it was recorded at. At 48 columns the block wraps to more rows, and a stale `Connected` line is left after each repaint. **This is an artefact of replaying, not a finding about Claude Code**: the real CLI knows its width. `vt_test.go` checks for one block at 200 columns and a stack at 48 | `TestScreenCorpusStatusBlock` |

What A1–A3 mean for #217 and #221: xterm.js survives Drydock's CSP only with the WebGL addon (one
more vendored file, about 125 KB), and only where WebGL is available. A lost context falls back to
the DOM renderer, which is broken under this policy. The page reports a lost context, but nothing in
the headless runs lost one. The server renderer needs nothing relaxed.

The screenshots, all at 390×844 under Drydock's CSP except where marked:

| | xterm.js | server |
|---|---|---|
| `replay:login` | [DOM: broken](harness-11-phone-terminal/screenshots/login-xterm-chromium-dom.png) | [Chromium](harness-11-phone-terminal/screenshots/login-server-chromium-dom.png) |
| `replay:serve` | [WebGL](harness-11-phone-terminal/screenshots/serve-xterm-chromium-webgl.png) | [Chromium](harness-11-phone-terminal/screenshots/serve-server-chromium-dom.png) |
| `demo` (synthetic) | [DOM: broken](harness-11-phone-terminal/screenshots/demo-xterm-chromium-dom.png) · [WebGL, WebKit](harness-11-phone-terminal/screenshots/demo-xterm-webkit-webgl.png) · [DOM with `-csp relaxed`, comparison only](harness-11-phone-terminal/screenshots/demo-xterm-chromium-dom-csp-relaxed.png) | [WebKit](harness-11-phone-terminal/screenshots/demo-server-webkit-dom.png) |

## The owner's run

*To be filled in from the owner's run on their phone* (the harness README's table R1–R14). Record
the phone, its OS and browser versions, the column count Fit chose, and the Claude Code version
`claude --version` printed.

| # | What | xterm.js (DOM) | xterm.js (WebGL) | server | Notes |
|---|---|---|---|---|---|
| R1 | Renders at all under Drydock's CSP (iPhone Safari) | | | | |
| R2 | `replay:login` readable at Fit; URL tappable and complete | | | | |
| R3 | `replay:serve` readable at Fit | | | | |
| R4 | `demo` at Fit: box, colours, wide chars, menu | | | | |
| R5 | live `claude` welcome / first-run screens at Fit | | | | |
| R6 | live `claude` conversation (answer, permission menu) at Fit | | | | |
| R7 | best column count and font size for reading | | | | |
| R8 | 80/100/120 columns with sideways scroll: usable? | | | | |
| R9 | rotate: redraw correct? | | | | |
| R10 | line box + Send ⏎ (and Type) | | | | |
| R11 | key row: menus driven with ↑/↓/⏎/Esc/^C | | | | |
| R12 | typing straight into xterm.js with the phone keyboard | | — | — | |
| R13 | latency feel (key to screen) | | | | |
| R14 | anything broken (layout, keyboard covering, scroll, selection, copy) | | | | |

## Limits

- **Only live `claude` shows Claude Code's own layout at phone width.** The corpus holds the login
  and the remote-control screens, recorded at 80, 200 and 1000 columns, with no timing. The
  conversation screen is not in it at all. `demo` is a stand-in with generic TUI shapes, and is
  **not** a recording of Claude Code.
- **The server emulator is a subset, written for this spike.** It does no reflow and no grapheme
  clustering beyond attaching zero-width marks. Wide characters are given two cells, but in the DOM
  they take whatever width the font gives them. If live `claude` shows a defect in the server
  renderer only, it may be the subset's, not the approach's. Compare it with xterm.js (WebGL) before
  concluding.
- **The headless engines are not a phone.** WebGL ran on a software rasteriser, there was no on-screen
  keyboard, and the "phone" was a viewport size. R1, R12 and R13 are the owner's.
- **The preview path was not exercised here.** The websocket and the event stream through Caddy and
  Drydock's preview proxy, which proxies both (PF §8.4), are first used in the owner's run.

## Owed

- The owner's run: R1–R14 above, on the owner's phone.
- If the server renderer is chosen, whether the subset in `vt.go` is enough for live `claude`'s
  conversation screen, or whether a maintained emulator should replace it (#217's "chosen at build
  time").
