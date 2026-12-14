# Spike 11 — What does Claude Code's terminal look like on a phone?

**Question** (the owner's): Drydock might grow a web terminal in its UI. The owner would run `claude`
there interactively: the login, the first-run prompts, and perhaps the conversation itself via
`claude --rc` in tmux. *"How the terminal output looks on my phone … is one of the biggest
unknowns."* There are two candidate renderers. One is xterm.js in the page over a websocket. The
other is a server-side emulator that sends rendered rows, the approach #217 leans to. #221 adds a
condition: whichever is chosen must work under the Drydock UI's own Content-Security-Policy.

**Answer: usable on a phone.** The owner ran it on the owner's phone between 2026-12-12 and
2026-12-14 and is satisfied ([the owner's run](#the-owners-run)). On the synthetic TUI the owner said
the server tab "does indeed look better", and everything was usable. Our reading of that remark is
to **prefer the server-side renderer**, which also works under Drydock's CSP. Use **xterm.js only
with its WebGL renderer**: its default DOM renderer is broken under `internal/web.CSP`, on a real
phone as in the headless check (A1–A3). **Type in portrait**: in landscape the on-screen keyboard
covers the terminal view. Still owed: a live `claude` conversation at phone width (R6). The harness's
live mode showed as signed out even after a sign-in; the cause is undiagnosed and is a limitation of
the spike, not a finding about the phone terminal.

The headless check settled one thing first. **xterm.js's
default DOM renderer does not work under `internal/web.CSP`. Its WebGL renderer does, and so does
the server-side renderer.**

- **Verified against:** the recorded corpus of Claude Code `2.1.289`, replayed by `fakeclaude`, plus a
  synthetic TUI. **Live `claude` was not run headless** (the owner's run did start it). Run
  headless: Playwright's Chromium and WebKit at 390×844 in this devcontainer, against xterm.js 6.0.0 and `@xterm/addon-webgl` 0.19.0, vendored.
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
| A7 | The login URL | **already an OSC 8 hyperlink on 2.1.289.** It is in the recorded `login-url-80col`, which #217 called unmeasured. The server renderer makes the whole URL one link, so it is tappable however it wraps | `internal/terminal/screen_test.go`, formerly the harness's `vt_test.go` (`TestScreenCorpusLoginLink`) |
| A8 | `replay:serve` at phone width | the recorded repaint (`ESC[6A ESC[J`) assumes the 200 columns it was recorded at. At 48 columns the block wraps to more rows, and a stale `Connected` line is left after each repaint. **This is an artefact of replaying, not a finding about Claude Code**: the real CLI knows its width. `internal/terminal/screen_test.go` checks for one block at 200 columns and a stack at 48 | `TestScreenCorpusStatusBlock` |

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

**2026-12-12 to 2026-12-14**, on the owner's phone (model, OS and browser not recorded), through
Drydock's preview front door (the owner followed the README's steps), Drydock `v0.19.2` as last
reported by the owner, Claude Code `2.1.289`. The column count Fit chose was not recorded. The
owner's words are quoted; everything else is the table's reading of them, and a dash or "not
measured" means the owner did not report it.

- **`demo`, "Synthetic TUI"** (R4): *"that's amazing! The server-tab does indeed look better, but
  everything was perfectly usable."* The OSC 8 link *"worked when I tapped on it."*
- **xterm.js** (R1): *"only the webgl rendering works, the DOM rendering is obviously broken"* under
  Drydock's CSP. That confirms A1–A3 on a real phone.
- **The server tab**: *"I don't see a big difference between DOM and webGL in appearance."* The
  Display setting applies only to xterm.js, so this was the server view twice, and the remark says
  nothing about xterm.js. *"There's some slight spacing that doesn't match up, but that's not a big
  deal."*
- **Typing in the line box** (R10): fine in portrait. *"In landscape I can't see the terminal view
  at all while I'm typing"*: the keyboard covers it. The owner: *"I think that's fine, I can just use
  portrait mode while doing this initial setup."*
- **80 columns** (R8): worked. Horizontal scroll worked *"in any of the above modes except for
  xterm.js DOM"*, which is the broken renderer.
- **"LIVE claude (real account)"** (R5): *"kept asking me to sign in so I couldn't ask a question. I
  was able to tap through a few other prompts though, so I think we can consider this working."*
  Recorded as observed. Drydock was itself showing its sign-in banner (the shared login was signed
  out), and the owner signed in through Drydock. Afterwards *"even after doing that sign-in the
  version of claude that is running in spike 11 is still showing as signed out, so I think that's
  just a limitation of the spike."* So this is **a limitation of the harness's live mode, not a
  finding about the phone terminal**. The cause was not diagnosed. Hypotheses to check: the
  terminal the harness ran from lacks the Feature's `CLAUDE_CONFIG_DIR`; the process predates the
  sign-in; something else. No conversation was held, so R6 was not measured.
- **Verdict**: *"I'm satisfied with the results myself."*

| # | What | xterm.js (DOM) | xterm.js (WebGL) | server | Notes |
|---|---|---|---|---|---|
| R1 | Renders at all under Drydock's CSP (iPhone Safari) | broken | works | works | the owner's words above; the browser was a phone browser, not confirmed as Safari |
| R2 | `replay:login` (Replay: claude auth login) readable at Fit; URL tappable and complete | not measured | not measured | not measured | the tappable OSC 8 link was reported on `demo` only |
| R3 | `replay:serve` (Replay: remote-control status block) readable at Fit | not measured | not measured | not measured | |
| R4 | `demo` (Synthetic TUI) at Fit: box, colours, wide chars, menu | broken | usable | usable, looked better | link tappable; "perfectly usable"; slight spacing mismatch in the server view |
| R5 | live `claude` (LIVE claude) welcome / first-run screens at Fit | not measured | not measured | not measured | kept asking to sign in, even after the owner signed in through Drydock: a harness live-mode limitation, not diagnosed; hypotheses: the terminal lacked the Feature's `CLAUDE_CONFIG_DIR`, the process predates the sign-in, or something else; some other prompts tapped through; "working"; renderer not reported |
| R6 | live `claude` conversation (answer, permission menu) at Fit | not measured | not measured | not measured | no question could be asked |
| R7 | best column count and font size for reading | — | — | — | not reported; the owner's use was Fit and 80 |
| R8 | 80/100/120 columns with sideways scroll: usable? | broken renderer | yes | yes | 80 worked; scroll worked in every mode but xterm.js DOM; 100 and 120 not reported separately |
| R9 | rotate: redraw correct? | — | — | — | redraw specifics not reported; only the landscape keyboard note (R10, R14) |
| R10 | line box + Send ⏎ (and Type) | — | not separately reported | fine in portrait | the owner's remark was about the line box, which the server tab shares; landscape: keyboard covers the terminal view; Send ⏎ against Type not reported separately |
| R11 | key row: menus driven with ↑/↓/⏎/Esc/^C | not measured | not measured | not measured | the owner "tapped through a few other prompts" in live `claude` only; the key row was not named |
| R12 | typing straight into xterm.js with the phone keyboard | not measured | not measured | — | |
| R13 | latency feel (key to screen) | — | — | — | not separately assessed; no complaint was made, and "perfectly usable" is the nearest statement |
| R14 | anything broken (layout, keyboard covering, scroll, selection, copy) | DOM renderer broken | none reported | slight spacing mismatch | landscape: keyboard covers the view; scroll, selection and copy not reported |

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

- **A live `claude` conversation at phone width** (R6), and the layout of Claude Code's own screens
  there (R5 was only partly seen). The next run first needs live mode verified to see the shared
  login.
- **Why the harness's live `claude` shows as signed out** after a sign-in through Drydock: a
  limitation of the spike, cause undiagnosed. Hypotheses to check: the terminal it runs from lacks
  the Feature's `CLAUDE_CONFIG_DIR`; the harness process predates the sign-in (restart it after
  one); something else.
- Not reported in the owner's run: R2, R3, R7, R9, R11, R12 and latency (R13).
- If the server renderer is chosen, whether the subset in `vt.go` (now `internal/terminal`'s `Screen`) is enough for live `claude`'s
  conversation screen, or whether a maintained emulator should replace it (#217's "chosen at build
  time"). The slight spacing mismatch the owner saw in the server view is possibly the subset's
  wide-character handling (the Limits above), not established.
