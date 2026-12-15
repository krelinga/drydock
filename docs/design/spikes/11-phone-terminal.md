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
- **Items 2–10** of the [per-workspace design](../per-workspace-claude/per-workspace-claude-design.md)'s
  Spike 11 plan are [their own part](#items-210-the-per-workspace-checks) of this report, with
  their own harness, [`harness-11-per-workspace/`](harness-11-per-workspace/). Every scripted row is
  measured, the owner's on 2026-12-15; 7.9 is not scripted, 9.6 not measured, and item 4's stage-1
  points (S1, S6) were not in the run ([their rows](#stage-1s-points-s1-and-s6), owed by the
  owner). Three findings were design gaps, which the owner has since decided
  ([*What the owner's run found*](#what-the-owners-run-found)).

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

---

## Items 2–10: the per-workspace checks

**Status (2026-12-15): measured, offline and by the owner.** The
[per-workspace design](../per-workspace-claude/per-workspace-claude-design.md#spike-11-what-is-still-owed)
lists items 2–10 as preconditions of its stage 2. Most need the owner's signed-in account, so they
are owner (H) steps. [`harness-11-per-workspace/`](harness-11-per-workspace/) scripts everything
around the two sign-ins, so the owner mostly answers yes/no, and writes a run record with a value
for every row below. Its README names the steps, the questions, and what to have ready.

- **The owner's run:** `cd docs/design/spikes/harness-11-per-workspace && ./run.sh` in a terminal
  of this devcontainer, with the Claude app on the phone. About 2 h 15 min, an hour of which is
  item 3's soak (`--soak-min 0` skips it: about 1 h 15 min). `./run.sh --dry-run` prints the whole
  plan. Run by the owner on 2026-12-15 (00:59–02:33 UTC, with the soak), run record
  `20261215T005913Z-owner`, script commit `ec02044`, on this devcontainer's docker-in-docker
  (Docker 29.8.2), Claude Code `2.1.289` as the Feature installs it, tmux 3.3a. The owner reviewed
  the record and approved its use. Values that identify the account or its sessions (app session
  ids, local conversation ids, the sub-agent's worktree id) are paraphrased in the rows below, not
  copied.
- **The account-free rows:** `./run.sh offline`, Docker only, about 10 minutes. Measured
  2026-12-14 on this devcontainer's docker-in-docker (Docker 29.8.2), Claude Code `2.1.289` as the
  Feature installs it, tmux 3.3a (Debian 12). Run record `20261214T201950Z-offline`; about 10 minutes.
- **Real or stand-in.** Claude Code is real, installed by the Feature's own `install.sh`, in
  containers configured as the mode would: a config volume each, no `DISABLE_AUTOUPDATER`, no
  `CLAUDE_ENV_FILE`, nothing seeded. The wrapper (`drydock-session`) and the broker are
  **stand-ins written to the design's text**, since neither exists yet. The broker client is the
  Feature's real `drydock-secrets`. The offline wrapper rows run a stand-in `claude`
  (`standin-claude`), because what they measure is the wrapper.
- **The rules.** Every container and volume is the harness's own: named `ddspike11-<run>-<part>`,
  labelled `dd-spike-11=1`, and removed on every exit. The harness never reads, prints or copies a
  credential: only the file's mtime and two timestamps, and `auth status`'s `loggedIn`,
  `authMethod` and whether `orgId` is present. It never runs `claude auth logout`.

### What the owner's run found

Run `20261215T005913Z`, Claude Code `2.1.289`. Three findings were design gaps. The owner decided
them on 2026-12-15 (the per-workspace design's decisions 11–13): auto-update is made to work, the
wrapper resumes the newest conversation in the folder, and delete logs out first. What each
decision still rests on unmeasured is a check of stage 2's first PR.

- **Logins coexist** (2.1–2.4). B's sign-in did not revoke A's: a refresh forced in A afterwards
  succeeded, and A answered. Both are logins of the same organization. Decision 1 (a sign-in per
  workspace) costs no workspace its login.
- **Cross-workspace reach** (2.5–2.9). A's credential lists B's app session (`--teleport`'s
  picker) and opens it by id, though that probe's log read *Fetched 0 events*, so 2.6 alone does
  not show B's content read. Resuming B's transcript in A with `--remote-control` **takes over B's
  app session**: B's pane says *Remote Control disconnected — another connection took over this
  session … (code 4090)*, and the app shows the turn A sent, answered (2.7, 2.9, which carry the
  conclusion). This is inherent to one
  account, and under the shared volume the reach was at least this. It is within the *one trust
  domain* property (CLAUDE.md, design §13): per-workspace configs do not narrow it, and the
  per-workspace design's *Security* no longer calls it unmeasured.
- **Removing a volume removes nothing listed** (2.10–2.11). claude.ai listed 17 logins before the
  volumes were removed and still 17 after, with no logout. There was no count before the two
  sign-ins, so whether the run's two logins were among the 17 is not established; what is measured
  is that removal without a logout changed nothing listed. Whether decision 2 (delete removes the
  volume, no logout) should change: **decided** (decision 13): a delete first runs a best-effort
  `claude auth logout` with the workspace's own config; its effect on the list is unmeasured.
- **The refresh works** (3.1–3.8). With the access-token expiry shortened to 10 min, both configs
  refreshed during the soak, both sessions ran throughout with no exit, and app turns were answered
  at its start and its end. Two configs on one account run Remote Control side by side.
- ***Sign in* is one pass** (4.7–4.14): theme, login and folder trust in that order, plus a
  *Claude can make mistakes* notice, then `/exit`. Afterwards `.claude.json` holds onboarding,
  trust and `oauthAccount`, but **`remoteDialogSeen` is false**, and `--remote-control` started
  anyway, in 5–6 s, with no hang. So in per-workspace mode with `--remote-control`, the Feature
  need not write `remoteDialogSeen`. This differs from the `remote-control` server, which hangs on
  *Enable Remote Control? (y/n)* without it (CLAUDE.md's invariants).
- **Session names** (5.3–5.5). `--session-id <uuid>` with `--remote-control <name>` is accepted;
  the local id is the uuid given, and the app lists the session under its exact name. The
  registry's own `name` field read a shorter form than the name given; nothing in the design reads
  it.
- **Resume holds** (6.3–6.7, 6.12–6.14). The same app session and the whole conversation survive
  *End* then *Restart session*, a SIGKILL of `claude`, `docker restart`, and a rebuild keeping the
  volumes; each transcript kept every earlier record, in order. The app showed one session with
  everything. A session that never had a turn has a transcript and resumes. The debug log shows
  *Reattaching to persisted bridge session … restored_owner_match* on every resume, and an
  *Unarchive* that returns 200 the first time and 409 after.
- **`/clear` and new conversations: a design gap** (6.8–6.11). `/clear` gives the terminal a new
  local id and a new transcript, while the app shows the same session, emptied. A resume by the
  stored uuid then reopens the conversation **from before** the `/clear`. A new conversation
  started from the app moves the terminal's local id too. So the wrapper's *resume the stored
  `<uuid>`* would, after any crash or restart, revive a stale conversation. **Decided**
  (decision 12): the wrapper resumes the newest conversation in the folder's project directory
  (`--continue`, or the newest transcript), rather than a fixed uuid. Whether `--continue`
  re-attaches the same app session is unmeasured, a check of stage 2's first PR.
- **Auto-update: a design gap** (7.5–7.8), confirming the offline finding (7.1–7.3) with real
  Claude Code and no `DISABLE_AUTOUPDATER`. The auto-updater did download `2.1.347` into
  `~/.local/share/claude/versions/`, with a link in `~/.local/bin`: 7.5's first snapshot, taken
  after 6.6's rebuild and the restarts since, already shows it. An explicit `claude update`
  reported success, `2.1.289` → `2.1.347`, warning that `~/.local/bin` is not in `PATH`. The live
  session was unaffected (the same process, answering). But *Restart session* still recorded
  `2.1.289`, and so did the rebuild, which also discards `~/.local` with the container's
  filesystem. **The version never moves.** **Decided** (decision 11): the updater's install
  lives on the workspace's volume and the Feature's `claude` becomes a shim that runs it, with the
  pinned version as the first boot's fallback.
- **Secrets by environment work** (8.5–8.6). A Bash command in the real session printed the
  canary, with `CLAUDE_ENV_FILE` unset. A broker outage ends the start with `69` before `claude`
  runs, and the tmux session is gone, the message with it. This confirms the offline 8.4: the
  wrapper should stay open on `69`, as it does on a park. **Settled** (decision 14): it does,
  parked.
- **Sub-agent worktrees** (9.1–9.5) go under `<clone>/.claude/worktrees/agent-<id>`, on a branch
  `worktree-agent-<id>`. The `drydock/` push guard refuses that branch name as is and accepts it
  pushed as `drydock/…`. Worktrees survive *End* and a rebuild; a delete removes them with the
  clone, by design (9.6 not measured).
- **A laptop `tmux attach` beside the phone works** (10.1–10.4): a resize redraws, typing from
  both keeps each turn whole and in order, and nothing else was seen.

### Found so far (offline)

- **tmux runs `new-session -- <argv>` without a shell** (5.1, with its control 5.2). The design's
  open question about New session's step 2 is settled for tmux 3.3a.
- **The gate reads what the design expects.** `auth status --json` reports `loggedIn: true` for a
  login whose `refreshTokenExpiresAt` has passed (4.5), as for an expired access token (4.4). So a
  lapsed login reads as signed in until something refreshes, as the design's *the sign-in gate is a
  convenience* says. Without `oauthAccount`, `orgId` is absent while `loggedIn` is true (4.6), and so it is with an `oauthAccount` that lacks `organizationUuid` (4.15), so
  gating on both closes the gate exactly where Remote Control would be silently ignored.
- **The budget holds at the design's scale.** A `claude` that crashes after 80 s parks the wrapper
  on its fifth crash (6.15), about seven minutes in, and the parked pane stays with its sentence
  (6.16). The reset after a 10-minute run, with a control that parks, is in the harness's tests.
- **A design inconsistency, not a measurement** (8.4): the design says two things that cannot
  both hold. Its exit table ends the session on `69`, and it says a broker outage *"fails the
  session's start loudly, in the pane"*. The stand-in follows the exit table, and a wrapper that
  exits takes its tmux session, and `drydock-secrets`'s line in its pane, with it, so *View
  session* has nothing to show. This follows from the stand-in's choice, not from Claude Code.
  **Recommendation:** the wrapper stays open on `69` as it does when parked (or tmux's
  `remain-on-exit`); the design should say so before stage 2.
- **An update installs where nothing looks** (7.1–7.3). Over the Feature's install, `claude update`
  put the newest release (`2.1.347`; `2.1.346` an hour earlier) under `~/.local/share/claude/versions/` with a `~/.local/bin/claude` link. The
  container's `PATH` (the Feature's `/usr/local/drydock/bin` first) still finds the Feature's
  `2.1.289`, and so would the wrapper; only a login shell finds the new one. A rebuild then drops
  `~/.local` altogether. So with the Feature's install as it is, the version **does not move**,
  silently: the failure the design's *An update can silently fail to happen* feared. The
  auto-updater does the same during a live session (7.5–7.8, the owner's run). The mode needs the install changed
  (for instance `~/.local/bin` first on `PATH`, and `~/.local` on a volume that survives a
  rebuild), and the card's version is what would show it.
- At the first-run screen, signed out, nothing updated in 120 s (7.4).

<!-- per-workspace rows: begin -->

### 2 — Several logins on one account

A signs in, then B. Then: is A still signed in, was its credential rewritten, does it still answer.
Then what A's login can do to B's session: list it (`--teleport`'s picker), read it (`--teleport
<id>`), and take it (B's transcript, which holds no credential, resumed in A with
`--remote-control`). Last, what claude.ai lists before and after the volumes go without a logout.
`auth status` and the file's mtime are local, so only 2.3's forced refresh can see a refresh token
that B's sign-in revoked; the `--teleport` probes each carry a control on A's own session.

| # | Measurement | Result | Mode |
|---|---|---|---|
| 2.1 | A still signed in after B signs in (auth status: local, blind to a revoked token) | `loggedIn=true`, `authMethod=claude.ai`, `orgId` present (local, so 2.3 decides) (run `20261215T005913Z`) | owner |
| 2.2 | A's credential file rewritten by B's sign-in (its mtime: moves only for A's own writes) | no: the mtime unchanged (only A's own processes write the file, so this says nothing of the server) (run `20261215T005913Z`) | owner |
| 2.3 | A refreshes and answers after B signs in (expiresAt forced past, then claude -p) | **yes**: with `expiresAt` set a minute back, A refreshed (`expiresAt` into the future) and answered. B's sign-in left A's refresh token working (run `20261215T005913Z`) | owner |
| 2.4 | A's and B's orgId | the same organization (values not recorded) (run `20261215T005913Z`) | owner |
| 2.5 | A's credential lists B's session (claude --teleport picker in A; control: A's own listed) | **yes**: B's session is in A's list, beside A's own (the control) (run `20261215T005913Z`) | owner |
| 2.6 | A's credential reads B's session (claude --teleport <B's id> in A; control: A's own id) | **yes**, with the control passing: A **opened** B's session by id (its own-copy notice), though its debug log read *Fetched 0 events*, so this row alone does not show B's content read (2.7 and 2.9 show the stronger reach). The screen *This terminal now has its own copy of the session: new work here stays local and will not appear in the Claude app* (run `20261215T005913Z`) | owner |
| 2.7 | A's credential takes B's app session (B's transcript resumed in A with --remote-control) | **yes**: A's process holds B's app session (its registry row names B's bridge session); A's debug log: *Reattaching to persisted bridge session* (run `20261215T005913Z`) | owner |
| 2.8 | B's session after that take-over | B's pane: *Remote Control disconnected — another connection took over this session (usually another device or Claude Code session) — this device is standing down (code 4090)*. B's `claude` alive, its registry row's bridge field read blank. After A's process ended: B's `claude` still alive, the bridge field still blank, its pane's last lines the prompt's footer (that B did not take the session back is an inference from that) (run `20261215T005913Z`) | owner |
| 2.9 | the app shows the turn A sent in B's session | yes: B's session in the app shows the turn A sent (`CROSS11`), answered (run `20261215T005913Z`) | owner |
| 2.10 | Claude Code logins claude.ai lists, before the volumes are removed | 17 logins (run `20261215T005913Z`) | owner |
| 2.11 | the same, after the volumes are removed with no logout | still 17, with no logout (run `20261215T005913Z`) | owner |
| 2.12 | the owner's other logins still signed in at the end | yes (run `20261215T005913Z`) | owner |

### 3 — Two configs running Remote Control for an hour

Both sessions live for the soak, a sample every 5 minutes. A real login's access token lasts about
eight hours, so the run offers to set each container's `expiresAt` to now + 10 min first (one
timestamp, in place), which puts a refresh inside the hour. App turns at the start and the end.

| # | Measurement | Result | Mode |
|---|---|---|---|
| 3.1 | access-token expiry shortened before the sessions start | yes: A's and B's `expiresAt` set to 01:14:53Z (run `20261215T005913Z`) | owner |
| 3.2 | A: a refresh during the soak (expiresAt moved) | **yes**: `expiresAt` 01:14:53Z → 09:10:02Z, first seen at 01:14:05Z (run `20261215T005913Z`) | owner |
| 3.3 | B: a refresh during the soak | **yes**: `expiresAt` 01:14:53Z → 09:15:06Z, first seen at 01:19:06Z (samples are 5 min apart) (run `20261215T005913Z`) | owner |
| 3.4 | A: its session through the soak | 13 samples, each `running`, `claude` alive, no pane line naming an error; the wrapper's first run still going (no exit, no backoff) (run `20261215T005913Z`) | owner |
| 3.5 | B: its session through the soak | 13 samples, each `running`, `claude` alive, no pane line naming an error; the wrapper's first run still going (no exit, no backoff) (run `20261215T005913Z`) | owner |
| 3.6 | A: app turns answered at the soak's start and end | start: answered; end: answered (run `20261215T005913Z`) | owner |
| 3.7 | B: app turns answered at the soak's start and end | start: answered; end: answered (run `20261215T005913Z`) | owner |
| 3.8 | auth status through the soak | all 13 samples, A and B: `loggedIn=true`, `authMethod=claude.ai`, `orgId` present (run `20261215T005913Z`) | owner |

### 4 — *Sign in*, and `auth status` as the gate

Plain interactive `claude` in a tmux session in the folder, this terminal attached, the owner
through the theme, the login and the trust, then `/exit`. The synthetic rows use fake tokens in
throwaway configs.

| # | Measurement | Result | Mode |
|---|---|---|---|
| 4.1 | auth status --json: no credential file | `loggedIn=false`, `authMethod=none`, no `orgId` | offline |
| 4.2 | auth status --json: blanked credential | `loggedIn=false`, `authMethod=none`, no `orgId`: the same as no file (Spike 01) | offline |
| 4.3 | auth status --json: valid, far from expiry | `loggedIn=true`, `authMethod=claude.ai`, `orgId` present | offline |
| 4.4 | auth status --json: access token expired | `loggedIn=true`, `orgId` present: expiry not considered (Spike 01) | offline |
| 4.5 | auth status --json: refreshTokenExpiresAt passed | `loggedIn=true`, `orgId` present: **a lapsed login reads as signed in** | offline |
| 4.6 | auth status --json: valid credential, no oauthAccount | `loggedIn=true`, **no `orgId`**: the gate stays shut | offline |
| 4.15 | auth status --json: oauthAccount without organizationUuid (Spike 02) | `loggedIn=true`, **no `orgId`**: the gate stays shut, the case where Remote Control refuses to start (Spike 02) | offline |
| 4.7 | Sign in (A): the theme picker shown | yes (run `20261215T005913Z`) | owner |
| 4.8 | Sign in (A): the login shown | yes, in the same pass (run `20261215T005913Z`) | owner |
| 4.9 | Sign in (A): the folder trust shown | yes, for the workspace folder, in the same pass (run `20261215T005913Z`) | owner |
| 4.10 | Sign in (A): anything else before /exit | only a notice that Claude can make mistakes, to accept. **No Remote Control dialog** (run `20261215T005913Z`) | owner |
| 4.11 | after /exit: auth status (A, B) | A and B: `loggedIn=true`, `authMethod=claude.ai`, `orgId` present (run `20261215T005913Z`) | owner |
| 4.12 | after /exit: what the pass left in .claude.json (A) | `hasCompletedOnboarding: true`, the folder's `hasTrustDialogAccepted: true`, `oauthAccount` present, no `theme` key (the picker was shown and answered, 4.7; where its choice went is not measured, and `hasCompletedOnboarding` is what matters), and **`remoteDialogSeen` false** (absent or false) (run `20261215T005913Z`) | owner |
| 4.13 | Sign in (B): the same pass as A's | yes: theme, login and trust, in that order (run `20261215T005913Z`) | owner |
| 4.14 | --remote-control starts without hanging (A, B) | **yes**: A up in 5 s, B in 6 s, with `remoteDialogSeen` false (4.12) (run `20261215T005913Z`) | owner |

### 5 — `--session-id` with `--remote-control`, started by tmux

| # | Measurement | Result | Mode |
|---|---|---|---|
| 5.1 | tmux new-session -- <argv>: run without sh -c | **direct**: `-- printf '%s|' 'a b' '$HOME' ';echo INJECTED'` printed `a b|$HOME|;echo INJECTED|`, and the pane process of `-- sleep 300` is `sleep 300` (tmux 3.3a) | offline |
| 5.2 | control: one string is run by sh -c | one string is re-parsed by `sh -c`: `$HOME` expanded, `; echo INJECTED` ran | offline |
| 5.3 | --session-id <uuid> with --remote-control <name> accepted (A, B) | **yes**, A and B: the local id is the uuid given, and the registry names a bridge session. The registry's own `name` field read a shorter form (`ddspike11-24` for A, `ddspike11-03` for B), not the name given; what that field holds is not established (run `20261215T005913Z`) | owner |
| 5.4 | the app lists A's session under its name | yes: exactly `ddspike11-1215005913-a` (run `20261215T005913Z`) | owner |
| 5.5 | the app lists B's session under its name | yes: exactly `ddspike11-1215005913-b` (run `20261215T005913Z`) | owner |

### 6 — Resume, `/clear`, a session with no turn, and the crash budget

Each resume row records the app session (the registry's bridge id) before and after, whether the
conversation recalls its marker, and the transcript's records before against after
(`kept`/`REWRITTEN`/`REORDERED`; Spike 10 #5 saw a restart rewrite one).

| # | Measurement | Result | Mode |
|---|---|---|---|
| 6.1 | a turn typed in A's pane answered (the marker) | yes (`OK1`, read from the transcript) (run `20261215T005913Z`) | owner |
| 6.2 | a turn from the app reaches A's session | yes: `APP1` answered; the app shows both turns (run `20261215T005913Z`) | owner |
| 6.3 | End (SIGTERM), then Restart session | the same app session; the conversation recalled its marker; transcript kept: all 45 earlier records, in order, +5; the wrapper: run 1, `--resume`, `2.1.289` (run `20261215T005913Z`) | owner |
| 6.4 | claude SIGKILLed (the wrapper's crash path) | the same app session; recalled; kept: all 50, in order, +4; the wrapper: run 2 (its crash path), `--resume` (run `20261215T005913Z`) | owner |
| 6.5 | docker restart, then Restart session | the same app session; recalled; kept: all 54, in order, +4; the wrapper: run 1, `--resume` (run `20261215T005913Z`) | owner |
| 6.6 | rebuild keeping the volumes, then Restart session | the same app session; recalled; kept: all 58, in order, +4; the wrapper: run 1, `--resume` (run `20261215T005913Z`) | owner |
| 6.7 | the app after those four | yes: one session holding the whole conversation (run `20261215T005913Z`) | owner |
| 6.8 | /clear typed in the pane: the local id and transcript | **the local id changed**, and a new transcript file named by the new id; the app session the same (run `20261215T005913Z`) | owner |
| 6.9 | a resume by the stored id after /clear reopens | **the conversation from before `/clear`** (it answered the first marker), under the stored uuid; the same app session (run `20261215T005913Z`) | owner |
| 6.10 | the app after /clear | the same session, emptied, then the next turn (`OK2`) (run `20261215T005913Z`) | owner |
| 6.11 | a new conversation from the app | the app accepted a new conversation and `APPNEW` was answered; **the terminal's local id moved to a new one**; the app session the same (run `20261215T005913Z`) | owner |
| 6.12 | a session that never had a turn: its transcript | a transcript exists (6 lines) (run `20261215T005913Z`) | owner |
| 6.13 | claude --resume <that id> | it opens, at an empty prompt (run `20261215T005913Z`) | owner |
| 6.14 | the wrapper restarting that session | up: the wrapper's run 1, `--resume`, `2.1.289` (run `20261215T005913Z`) | owner |
| 6.15 | crash budget: a stand-in that crashes after 80 s | **parked on the fifth crash**: five runs of 80 s, backoffs 2, 4, 8, 16 s, about 7 min in all | offline |
| 6.16 | the parked session: open, with its message | yes: the tmux session stays, its pane reading *drydock-session: parked: claude crashed 5 times in a row (last exit status 1). Press Restart session.*; End then ends it | offline |
| 6.17 | End during a run: SIGTERM reaches claude | yes: the stand-in got SIGTERM and exited 0; the wrapper ended, and its tmux session with it | offline |
| 6.18 | the wrapper's choice: --session-id, then --resume once the transcript exists | as designed: run 1 `--session-id <uuid>`, a crash, run 2 `--resume <uuid>` after the 2 s backoff | offline |

### 7 — Updates

7.9 is not scriptable: it is a week of a real deployment. Read the card's version, or
`claude --version` in a workspace, once a day.

| # | Measurement | Result | Mode |
|---|---|---|---|
| 7.1 | claude update over the Feature's install: where it installs | `~/.local/share/claude/versions/2.1.347` and a `~/.local/bin/claude` link (plus `~/.local/state/claude/locks`); the Feature's `2.1.289` untouched | offline |
| 7.2 | claude --version on PATH after it | **still `2.1.289`**: `PATH` finds `/usr/local/drydock/bin/claude` first; only a login shell finds `~/.local/bin/claude` | offline |
| 7.3 | after a rebuild | `2.1.289`, and `~/.local` gone: the rebuild drops the update | offline |
| 7.4 | the auto-updater while claude sits at its first-run screen | nothing changed in 120 s (signed out) | offline |
| 7.5 | an update during A's live session | Between *New session* and the soak's end, nothing changed. **By this step's first snapshot**, after 6.6's rebuild and the restarts since, **the auto-updater had put `2.1.347`** under `~/.local/share/claude/versions/`, with a `~/.local/bin/claude` link that only a login shell finds. Nothing more in the 10 min. An explicit `claude update` then said *Updating to 2.1.347… Successfully updated from 2.1.289 to version 2.1.347*, warning that `~/.local/bin` is not in `PATH`; nothing more changed on disk (run `20261215T005913Z`) | owner |
| 7.6 | the live session after the update | answered `UPD1`; `claude` the same process (run `20261215T005913Z`) | owner |
| 7.7 | Restart session after the update: version and conversation | **the wrapper recorded `2.1.289`**; the conversation recalled its marker (run `20261215T005913Z`) | owner |
| 7.8 | after a rebuild: version | **`2.1.289`**: `PATH` finds the Feature's `/usr/local/drydock/bin/claude` (run `20261215T005913Z`) | owner |
| 7.9 | claude --version over a week, with the Feature's install | manual | manual |

### 8 — Secrets by environment

| # | Measurement | Result | Mode |
|---|---|---|---|
| 8.1 | secrets in the claude child's environment, CLAUDE_ENV_FILE unset | yes: `DDSPIKE11_CANARY` in claude's environment from the wrapper's fetch; `CLAUDE_ENV_FILE` not set | offline |
| 8.2 | a value with a space and a single quote arrives exact | exact: `it's a value` | offline |
| 8.3 | broker outage: the start | as designed: the wrapper ended with `69` before claude started | offline |
| 8.4 | broker outage: what the pane can show (follows from the design's exit table) | **a design inconsistency, not a measurement**: following the exit table, the wrapper exits on `69`, taking its tmux session and `drydock-secrets`'s line with it, so "loudly, in the pane" cannot hold; recommendation: stay open on `69` as on a park | offline |
| 8.5 | a Bash command in the session sees the secret | **yes**: the command printed the run's canary; `claude`'s environment carries `DDSPIKE11_CANARY` and `DDSPIKE11_QUOTED`, and no `CLAUDE_ENV_FILE` (run `20261215T005913Z`) | owner |
| 8.6 | broker outage with Claude Code: the start | the wrapper's first run exited `69` at once and the wrapper ended (*exit 69 (no broker)*), before `claude` started; **the tmux session gone, and the message with it** (run `20261215T005913Z`) | owner |

### 9 — Sub-agent worktrees

9.6 is not measured: a delete removes the workspace folder, and the worktrees under
`.claude/worktrees/` with it.

| # | Measurement | Result | Mode |
|---|---|---|---|
| 9.1 | a sub-agent's worktree: where | `<clone>/.claude/worktrees/agent-<id>` (two worktrees in all, the clone's and the sub-agent's) (run `20261215T005913Z`) | owner |
| 9.2 | its branch | `worktree-agent-<id>`, holding the sub-agent's commit on top of `main` (run `20261215T005913Z`) | owner |
| 9.3 | the drydock/ push guard on it | refused as is (*drydock: pushes go under refs/heads/drydock/*, exit 1); accepted pushed as `drydock/<name>` (run `20261215T005913Z`) | owner |
| 9.4 | after End session | both worktrees and the branch still there (run `20261215T005913Z`) | owner |
| 9.5 | after a rebuild | both worktrees still there (run `20261215T005913Z`) | owner |
| 9.6 | after a delete | manual | manual |

### 10 — A laptop `tmux attach` beside the phone

A second terminal on the dev machine stands in for VS Code's attached terminal: for tmux, both
are a `docker exec` into the container. The rows are judgements, so they are the owner's answers.

| # | Measurement | Result | Mode |
|---|---|---|---|
| 10.1 | tmux attach from a second terminal beside the phone | yes: the live session, and the app kept working (run `20261215T005913Z`) | owner |
| 10.2 | resizing the second terminal | yes: it redrew correctly, and the app was unaffected (run `20261215T005913Z`) | owner |
| 10.3 | typing from both at once | yes: each turn whole, in the order sent (run `20261215T005913Z`) | owner |
| 10.4 | anything else seen | none (run `20261215T005913Z`) | owner |

<!-- per-workspace rows: end -->

### Stage 1's points: S1 and S6

Not in the run: they are stage 1's (the per-workspace design's *Stage 1, as decided*), owner
checks: S1 on the next real *Sign in* through the UI, S6 optional and only on a throwaway second
Drydock instance, never the real fleet. The design's
[*The owner's check of S1 and S6*](../per-workspace-claude/per-workspace-claude-design.md#the-owners-check-of-s1-and-s6)
says what to look at. Record each result here, with the date and Drydock's and Claude Code's
versions, and nothing that identifies the account.

| # | Measurement | Result | Mode |
|---|---|---|---|
| S1 | trust under the shared layout: whether the sign-in asked to trust `/signin`; which `projects` entries carry `hasTrustDialogAccepted: true` after it; whether interactive `claude` in a new subfolder of a workspace's clone asks to trust it; **control**: `claude` in `/tmp/s1-control`, in the same container, must ask | owed | owner |
| S6 | a Console (API key) login through *Sign in*, on a throwaway second instance (its own `--db`, `--label-prefix`, `--claude-volume`): what the identity check reports, and whether the terminal page shows S6's sentence; torn down after, the minted key revoked | owed, optional (only with a Console account) | owner |

### The logout (L1)

Owed before the per-workspace design's `logout` helper is built (its decision 13 and check L1):
whether `claude auth logout` removes a login server-side, or only deletes local files. Run it on
a throwaway config volume, never the shared one, the logout with `claudeimage`'s pinned build;
record counts only, nothing that identifies the account. The +1 at the sign-in is the positive
control: without it, L1 is inconclusive.

| # | Measurement | Result | Mode |
|---|---|---|---|
| L1 | Claude Code logins claude.ai lists: before the sign-in; after a throwaway volume's sign-in (must be +1, the control); after `claude auth logout` on it, run with `claudeimage`'s pinned build | owed | owner |
| L1h | the same logout runs no hook and no `apiKeyHelper` from the throwaway config (each would leave a marker); control: an interactive `claude` on that config leaves one | owed | owner |
