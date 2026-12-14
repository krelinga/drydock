# Spike 11 harness: Claude Code's terminal on a phone

Answers: *what does Claude Code's terminal look like, and how usable is it, on a phone, through a web
terminal in Drydock's UI?* It also answers the narrower question #217 and #221 left open: does
xterm.js work under the Drydock UI's own Content-Security-Policy? Report:
[`../11-phone-terminal.md`](../11-phone-terminal.md).

The harness is one Go program, run inside a workspace container. It starts a program on a PTY and
shows it in the phone's browser through two renderers, switchable with the **xterm.js** and
**server** tabs:

- **xterm.js**: xterm.js 6.0.0, vendored, fed raw PTY bytes over a websocket. Its keyboard input
  goes straight to the PTY. The *Display* settings switch it between its default DOM renderer and
  its WebGL renderer (`@xterm/addon-webgl` 0.19.0).
- **server**: the approach #217 leans to. A terminal emulator in the server renders the screen, and
  the page draws the rendered rows as plain DOM text. The page has no terminal logic. The emulator
  is a hand-written subset, not a dependency, so the product's `go.mod` is unchanged. Written here
  as `vt.go`, it now lives in [`internal/terminal`](../../../../internal/terminal/screen.go) as
  `Screen`, which this harness imports, so its cross-check runs against the emulator Drydock ships. It
  covers cursor movement, erase, SGR colour including truecolor, scroll regions, the alternate
  screen, OSC 8 links, and answers to the cursor-position, device-attribute and colour queries. It
  does not reflow on resize. Rows arrive as Server-Sent Events, read with `fetch` so the token can
  travel in a header.

Both renderers share one PTY and one input path. The bottom bar has a line box, **Send ⏎** (sends the
text, waits 60 ms, then sends CR, as #217 proposes) and **Type** (sends the text with no Enter). The
key row holds Esc, Tab, ⇧Tab, the arrows, ⏎, ^C, ^D, ⌫, ^O, ^R, PgUp and PgDn. In the xterm.js tab
you can also tap the terminal and type on the phone's keyboard.

The page is served under **`internal/web.CSP`, the exact policy Drydock's UI sends**. The harness
imports the constant, so the two cannot drift. `-csp relaxed` (which adds `'unsafe-inline'` to
`style-src`) and `-csp off` exist **for comparison only**. While either is on, the page and the log
say so. The page's status line counts CSP violations, and in Chromium it names the file each one
came from.

## Programs

| Name | What it is | Needs |
|---|---|---|
| `replay:login` (default) | `claude auth login` replayed from the corpus by `fakeclaude`. Type `demo-code` for the success line; any other line gets the recorded `Invalid code` and stays at the prompt | the checkout's `test/fixtures` |
| `replay:serve` | `claude remote-control`: the environment header, Connecting → Connected, a session, and the status block repainted in place | same |
| `replay:serve-delayed` | the same, with a second session 5 s later | same |
| `replay:hang-trust`, `replay:hang-remote-dialog` | the two prompts that hang (the second is synthetic) | same |
| `replay:refuse-wait`, `-not-trusted`, `-no-org`, `replay:crash` | the startup refusals and a crash | same |
| `demo` | a **synthetic TUI that is not Claude Code**: a rounded box, truecolor, wide characters and emoji, an OSC 8 link, a spinner, a numbered menu driven by ↑/↓/Enter, and a wrapped answer with a code block. It lays itself out to the PTY's width as Ink does, redrawing in place with cursor-up and erase-down | nothing |
| `claude` | **live Claude Code** in `-dir`, as whatever login this environment already has. In a Drydock workspace that is the shared volume, the **real account**. The page asks before starting it and shows a red banner while it runs. Quit with `/exit`. Nothing here runs `claude auth login` or `logout`, and you shouldn't run `/login` or `/logout` inside it either | `claude` on `PATH` |
| `bash` | **a shell, offered only with `-allow-bash`.** It is a shell for whoever passes the preview gate | `-allow-bash` |

The replays are byte-exact recordings, checked against `claudetest.Pinned` by fakeclaude. Two limits
follow from that:

- **The corpus has no timing.** Each recording is written 24 bytes every 12 ms. The longest,
  `env-status-block` (6.7 KB), takes about three seconds.
- **The bytes are fixed at their recorded width.** The login was recorded at 80 or 1000 columns, and
  the remote-control screens at 200. On a 48-column phone the recorded repaint moves the cursor up
  six rows, but the block now wraps to more rows than that, so each repaint leaves a stale
  `Connected` line behind. The real CLI knows its width and would lay itself out again. Only
  **live `claude`** shows Claude Code's own layout at phone width. `demo` shows how an app that
  re-lays itself out behaves.

`claude` can also run commands, with your approval, so `claude` is close to a shell too. `-no-claude`
removes it from the list.

## Security

This is a spike, and it binds a TCP port, which Drydock itself never does. It is meant only for the
inside of a workspace container, reached through Drydock's preview front door, which signs the owner
in. **Do not expose it any other way:** no `docker -p`, no tunnel, no `-host` on a machine anyone else
can reach.

- **The run's token.** It is 12 random characters (60 bits) such as `u75i-y5ag-kmx8`, printed when
  the harness starts and dead when it exits. It travels in the URL **fragment** (`#t=…`), which a
  browser never sends, so it reaches no access log. The page sends it in the `X-Spike-Token` header,
  and as the websocket's first message. Every route that touches the PTY refuses a request without
  it. If the fragment is lost in the preview handshake, the page asks for the token.
- **For most callers the token is the only guard**, not a second one behind the preview gate:
  - **Other workspace containers and the host.** The harness binds `0.0.0.0` on the Docker bridge.
    Every other workspace container (inter-container traffic is on by default) and every process on
    the server can reach `<container-ip>:8080` directly, and never meets the preview gate.
  - **Sibling preview hosts.** They are same-site with this one, so a page on another previewed port
    can open a websocket here, and the preview cookie rides along and passes the gate.

  The harness also checks `Origin`, as a belt against that second case. A POST and the websocket
  must carry the page's own origin: `https://` + `X-Forwarded-Host` through Drydock's preview proxy
  (which rewrites `Host` to `localhost:8080`), otherwise the `Host`. That stops other origins'
  browsers only. Anything that is not a browser sets whatever headers it likes. This is acceptable
  under "workspaces are one trust domain" (CLAUDE.md), and it is why live `claude` and `bash` are
  what they are below.
- **Idle exit.** After `-idle` (default 30 min) with no input, start or resize, the harness exits.
  Watching does not count as activity.
- **Disconnect kill.** If no page has been connected for `-grace` (default 2 min), the child is
  killed. Shutdown kills it too: `SIGHUP` to its process group, then `SIGKILL` after 2 s.
- **Nothing is logged but lifecycle lines** (`started …`, `exited N`). No keystroke or screen
  content is logged. Each input buffer is zeroed after it is written to the PTY, and the emulator's
  cells are wiped on restart and exit.
- **`bash` is a shell for whoever holds the token**: the preview gate, and anyone on the bridge or
  the host who has it. That is why it is off without `-allow-bash`. `claude`, which is signed in to
  the real account, is nearly one.
- **One program at a time.** Starts are serialised, and a Start that a shutdown overtakes kills what
  it spawned, so no child escapes the shutdown.

## The owner's run, on a phone

1. **Open a workspace that has Go**, such as the drydock repo itself, as a Drydock workspace. Start it,
   then get a terminal in it (*Open in VS Code*, then a terminal). The replays need this checkout. Live
   `claude` runs wherever `-dir` points (default: the current directory). The workspace's clone is
   whatever it was cloned at, so first get this harness into it:
   ```sh
   git fetch origin && git checkout docs/spike-11-phone-terminal   # or, once merged: git checkout main && git pull
   ```
2. In the workspace terminal, at the checkout's root:
   ```sh
   go run ./docs/design/spikes/harness-11-phone-terminal -port 8080
   ```
   It prints the token, for example `#t=u75i-y5ag-kmx8`. It binds **`0.0.0.0`**, which is what the
   preview proxy needs. Run with `-host 127.0.0.1` and Drydock's Ports panel instead shows *listening
   on loopback… start it with `--host 0.0.0.0`*, and the port can't be previewed. (Add `-allow-bash`
   only if you want the shell.)
3. On the workspace's page in Drydock (open it from its card), under **Ports**, find **8080**: discovery lists it within a few
   seconds, or press *Look again*. Press **Preview this port**.
4. **On the phone**, open Drydock and tap the port's preview host link. The preview handshake signs
   you in if needed. Then either type the token into the box the page shows, or add `#t=<token>` to
   the URL (the page reloads itself when the fragment changes).
5. **What to try**, and note each in the table below:
   - **Each renderer.** Switch between the **xterm.js** and **server** tabs, on each program. Under
     *Display*, try xterm.js's **DOM renderer** and **WebGL renderer**. Under Drydock's CSP, expect
     the DOM renderer to be broken and the WebGL one to work (see the report).
   - **Each program.** Pick one from the dropdown and press **Start**. The steps give the short
     name, then the label the dropdown shows:
     - `replay:login`, "Replay: claude auth login (type demo-code)": send a wrong line, then
       `demo-code`, and tap the long URL;
     - `replay:serve`, "Replay: remote-control status block": the status block;
     - `replay:hang-trust`, "Replay: Trust <dir>? [y/N] (hangs)": a `y/N` prompt;
     - `demo`, "Synthetic TUI (not Claude Code): boxes, colour, wide chars, a spinner, a menu":
       send a line, wait for the menu, move with ↑/↓, choose with ⏎, and press ^C twice to
       quit;
     - `claude`, **"LIVE claude (real account)"**: the welcome screen and the first-run prompts
       if any, one short question,
       a permission menu if one comes, then `/exit`.
   - **Rotate** the phone. Fit-to-width resizes the PTY, and the program redraws.
   - **Columns.** Under *Display*, compare **Fit** with 80, 100 and 120 columns (which scroll
     sideways). In the server tab, also try *Wrap server view's lines*.
   - **Font size** A−/A+, and pinch-zoom.
   - **Input.** Use the line box (Send ⏎ against Type), the key row, and typing straight into
     xterm.js with the phone's keyboard. Check whether autocorrect or autocapitalisation gets in the
     way, and whether the keyboard covers the screen.
   - **Latency.** How long from a key to the screen changing, in each renderer.
6. Stop the harness with Ctrl-C in the workspace terminal, or let it time out. Then **Turn off
   preview** for 8080.

### Results to fill in (copy into the report)

The owner's 2026-12-12 run is recorded in the report; this blank table is for the next one.

| # | What | xterm.js (DOM) | xterm.js (WebGL) | server | Notes |
|---|---|---|---|---|---|
| R1 | Renders at all under Drydock's CSP (iPhone Safari) | | | | |
| R2 | `replay:login` ("Replay: claude auth login") readable at Fit; URL tappable and complete | | | | |
| R3 | `replay:serve` ("Replay: remote-control status block") readable at Fit | | | | |
| R4 | `demo` ("Synthetic TUI") at Fit: box, colours, wide chars, menu | | | | |
| R5 | live `claude` ("LIVE claude") welcome / first-run screens at Fit | | | | |
| R6 | live `claude` conversation (answer, permission menu) at Fit | | | | |
| R7 | best column count and font size for reading | | | | |
| R8 | 80/100/120 columns with sideways scroll: usable? | | | | |
| R9 | rotate: redraw correct? | | | | |
| R10 | line box + Send ⏎ (and Type) | | | | |
| R11 | key row: menus driven with ↑/↓/⏎/Esc/^C | | | | |
| R12 | typing straight into xterm.js with the phone keyboard | | — | — | |
| R13 | latency feel (key to screen) | | | | |
| R14 | anything broken (layout, keyboard covering, scroll, selection, copy) | | | | |

## A desktop check, in this devcontainer

```sh
go run ./docs/design/spikes/harness-11-phone-terminal -host 127.0.0.1 -port 8080
# open the printed http://127.0.0.1:8080/#t=… in a browser; narrow the window, or use devtools' device mode
```

The headless check that produced `screenshots/` (390×844; never starts `claude` or `bash`). It needs
`web/`'s `npm ci` and Playwright's browsers:

```sh
go run ./docs/design/spikes/harness-11-phone-terminal -host 127.0.0.1 -port 8080 &   # note the token
node docs/design/spikes/harness-11-phone-terminal/shots.mjs 'http://127.0.0.1:8080/#t=<token>' chromium dom
node docs/design/spikes/harness-11-phone-terminal/shots.mjs 'http://127.0.0.1:8080/#t=<token>' webkit webgl
# with -csp relaxed on the server and a 4th argument -csp-relaxed: the comparison shot
```

Each run prints whether xterm.js's keyboard input and the form's line reached the program, and the
status line, which carries the CSP count. Running a worktree without `web/node_modules`? Point
`PLAYWRIGHT_FROM` at a `package.json` whose `node_modules` has Playwright.

## Files

| File | What |
|---|---|
| `main.go` | flags, the token, the listener, and `-demo-child` |
| `server.go` | the PTY child, both feeds, input, resize, idle and grace, the CSP |
| `programs.go` | the program list: fakeclaude scripts for the replays, `demo`, `claude`, `bash` |
| (`internal/terminal`'s `screen.go`, `width.go`) | the server-side emulator subset and the character-width table, moved out of this harness for Drydock's web terminal |
| `demo.go` | the synthetic TUI |
| `static/` | the page (`index.html`, `app.js`, `style.css`; no inline script or style) and `vendor/` |
| `vendor.sh` | re-fetches xterm.js and the WebGL addon and checks them: each tarball against npm's pinned sha512, then every vendored file byte for byte. Prints `vendor: ok`. `--write` re-vendors after a bump |
| `shots.mjs` | the headless phone-size check above |
| `screenshots/` | its output, as committed with the report |
| `server_test.go` | `go test ./docs/design/spikes/harness-11-phone-terminal/` (the emulator's own tests, `screen_test.go`, moved with it: `go test ./internal/terminal/`) |

The tests cover the token being refused on every PTY route and on the websocket (with the right
token let in as the control), PTY spawn and both streams, a line reaching the child, and a shutdown
that kills a grandchild ignoring `SIGHUP` through the process group. They also cover the idle exit
(and input deferring it) and the grace kill (and a viewer returning in time), both on
`sys.FakeClock`, and (in `internal/terminal` now) the emulator against the corpus (one status block at 200 columns, a stack at
48, and the login URL as a single OSC 8 target). Further tests cover the `Origin` check (other
origins, a sibling preview host and a doubled `Origin` refused; the page's own origin let in,
directly and through `X-Forwarded-Host`), two overlapping Starts leaving no child alive after
`Close`, a `Close` that lands mid-Start, and `-csp relaxed` actually relaxing `web.CSP`. Each
negative check was mutation-checked. Removing any of the following fails its test: the token check,
the idle reset, the group kill, the grace re-check, the `Origin` requirement, `startMu`, or the
shutdown re-check at install.

The harness lives under `docs/`, so `go build ./...`, `go vet ./...` and `go test ./...` include it.
Nothing imports it. `TestContextRule` scans it like any other code, and it passes with no allowlist
entry or build tag, because every timer here is on the injected clock (`sys.NewTimer`,
`sys.RealClock`) and there is no `context.Background`.
