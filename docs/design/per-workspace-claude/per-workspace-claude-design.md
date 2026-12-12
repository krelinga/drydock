# One Claude Code per workspace

**Status: an exploration for the owner. Nothing here is built, and nothing here is measured that a
spike did not already measure.** It writes up a shape the owner proposed, checks it against the
invariants, the spikes, [#209](../claude-updates/claude-updates-design.md) and the inventory in
[#217](https://github.com/krelinga/drydock/pull/217)'s `auto-update-design.md` (unmerged; every `#N`
row number below is that table's), and ends in a spike plan (Spike 11) and a staged path.

## The proposal

1. **A web terminal in the Drydock UI**, relayed into a workspace's container. The operator runs
   `claude` there by hand: the first-run prompts and the login happen in that terminal, and Drydock
   parses none of it.
2. **One `claude --remote-control` per workspace, in a tmux session in the container**, in place of
   the `claude remote-control` server. This is [Spike 06](../spikes/06-terminal-attach.md)'s path 4,
   rejected on 2026-10-30 chiefly for "one conversation per workspace". The owner does not count that
   as a cost: their model is one chat that spawns sub-agents, each in a git worktree of its own (a
   Claude Code feature, independent of the server's `--spawn worktree`). The phone drives the
   conversation through Remote Control, and the laptop `tmux attach`es to **the same** conversation
   — not [Spike 10](../spikes/10-resume-rc-handoff.md)'s fork, which is a copy.
3. **No config shared between containers.** Each workspace has its own `CLAUDE_CONFIG_DIR`, on a
   volume of its own that survives rebuild, and its own login. "One login for all of Drydock" goes:
   it always rested on undocumented behaviour (Spike 00's lock, Spike 02's `oauthAccount`).

## Why

- **Version tolerance.** #209 and #217 traced Drydock's silent failures to what it scrapes and what
  it shares. Two of #217's silent rows cost more than a wrong card:
  - **#17**, the refresh lock. A lock change between two versions blanks the credential **for the
    whole fleet**. This shape removes it: two Drydock containers never share a lock. A version can
    still meet another on one config *inside* a container — an attached VS Code's Claude extension
    likely brings its own binary — but that is a laptop's exposure, and a blank there signs out one
    workspace.
  - **#19**, the secrets prelude. Commands run silently without their secrets. This shape keeps it.

  The shape also removes session discovery (#14, #15) and the `.claude.json` write race (#18).
- **The phone-to-laptop goal.** Spike 10's answer is a copy with its own app session: the phone's
  session stays live and holds a capacity place until archived. With tmux there is one process and
  one conversation, and the laptop is a second tmux client of it.
- **Config isolation.** The shared volume is why workspaces are one trust domain
  ([Spike 08](../spikes/08-bg-rc.md), design §13). A hook, MCP server, plugin or skill one workspace
  writes there very likely runs in every other's Claude Code. Separate configs remove that path. They
  do **not** remove every path between workspaces: the account remains one (see *Security*).

## What this does to #217

Under the `own` layout these parts of #217 fall away:

- its stage-1 login relay, as one relay for the shared volume. Here it becomes a login relay per
  workspace (stage 1 below), with the general terminal optional on top;
- the gate's "second look" and `output_unreadable` (rows 11 and 13): no serving gate is left to look
  at;
- the canary's "soak ends on a refresh of the shared credential": nothing is shared;
- "cannot be made safe" item 1, two versions on one lock.

These still apply:

- *expiry unknown* (#7);
- the prelude canary (#19);
- the binary tripwires, for the names that remain (`CLAUDE_ENV_FILE`, `refreshTokenExpiresAt`, the
  trust and onboarding keys if the Feature seeds them).

## What happens to each Claude Code dependency

#217's inventory, row for row. **Removed** means Drydock no longer depends on it. **Changed** means a
different dependency replaces it. **Kept** means unchanged.

| # | Surface (#217) | Fate | What replaces it |
|---|---|---|---|
| 1–3 | Authorize URL, login prompts, code shape | **Removed** | A human reads the terminal. `ClassifyLogin`, `ValidateCodeShape`, the `login` corpus and the handshake's parsing go |
| 4 | `auth login --claudeai` and its non-echo | **Removed** | Whatever `claude` shows. Echo is now a question of what the relay keeps (see *Security*) |
| 5, 6, 8 | `auth status --json`, the credential file, the tombstone | **Kept, per workspace** | The identity check reads each workspace's volume instead of one |
| 7 | `refreshTokenExpiresAt` | **Kept, per workspace** | One countdown per card. Still silent if renamed: #217's *expiry unknown* applies |
| 9 | `remote-control --spawn worktree --capacity` | **Changed** | `claude --remote-control [name]` (in `--help`; `--rc` is its hidden alias, so use the long name), and `--resume <id>` after a crash |
| 10 | The four refusal phrases | **Removed** | There is no folder registration, so no `already served` (Spike 06 #5, #7). What is left is a process that exits |
| 11 | Gate prompts | **Removed as a scrape, and silent** | The operator answers trust and the theme picker in the terminal, once per volume. Missing later, they hang in a live pane (below) |
| 12 | Gate keys | **Removed, or kept by choice** | `remoteDialogSeen` is not consulted by `--remote-control` (Spike 06 #8). `oauthAccount` comes from the workspace's own login. Pre-seeding trust and onboarding is optional (open question 8) |
| 13 | `Environment ID`, `Capacity` | **Removed** | No serving gate, so no 90 s hang stop and no endless restart |
| 14 | OSC 8 session ids | **Removed** | One conversation. Its link is below |
| 15 | `?environment=` link | **Changed** | `claude.ai/code/session_<id>`, from a file (below). Still a URL scheme Drydock assumes |
| 16 | SIGTERM deregisters, SIGKILL locks the folder | **Changed** | No lockout after either signal (Spike 06 #7). SIGTERM is still preferred: it archives the app session cleanly (`Torn down (archive=200)`) |
| 17 | `.oauth_refresh.lock` across containers | **Removed as Drydock's concern** | Processes in one container still share it, as on a laptop |
| 18 | `.claude.json.lock` | **Removed** if the Feature stops writing `.claude.json`; **kept** if it seeds trust and onboarding |
| 19 | `CLAUDE_ENV_FILE` per command | **Kept** | Unchanged, and still silent |
| 20 | `CLAUDE_CONFIG_DIR`, `DISABLE_AUTOUPDATER` | **Kept** | `DISABLE_AUTOUPDATER` stays a safety rule until #217's prelude canary (#19) exists: an update would land with no Spike 03 check before it (open question 6) |
| 21 | The five Remote-Control-disabling variables | **Kept** | `drydock-preflight` unchanged |
| 22 | `claude --version`, manifest, npm | **Changed** | Step 7 no longer needs one exact version, since nothing parses output. `claudeimage` stays for the identity check and the login relay |

**The undocumented behaviour that remains:**

- **Supervision by tmux.** This is not Claude Code. Drydock reads tmux's documented formats and never
  the pane's text.
- **The gates, now silent.** Today a missing trust record or `remoteDialogSeen` is a named state
  (`hang_trust`, `hang_remote_dialog`). Under this shape three cases leave a **live** pane, so
  `pane_dead` never sees them and the card would say *running*:
  - a missing trust record hangs on the trust menu (Spike 06 #8);
  - missing onboarding keys hang on the theme picker (Spike 06 #8);
  - a missing `oauthAccount` gives `--rc flag ignored`, an ordinary session the app cannot reach
    (Spike 06 #8).

  A rebuild that moves the workspace folder is the likely trigger for the first. The fix is a card
  state, **started, not confirmed**, held until the `SessionStart` hook reports in (below). If the
  hook fires only once the menus are past, that state catches the two hangs. Whether it does is
  **unmeasured** (Spike 11 item 6). The hook very likely fires even when `--rc` is ignored, so the
  third case is likely visible only through `sessions/<pid>.json`'s `bridgeSessionId` (null), which
  weighs on open question 5.
- **Which conversation to resume.** Resume by id, never `--continue`: Spike 06 #2 and #4 show
  `--continue` landing on another process's conversation and silently re-enabling Remote Control on
  it. The id comes from a **documented** source: a `SessionStart` hook receives `session_id` and
  `source` (`startup`, `resume`, `clear`, `compact`), so it follows a `/clear` too. Every `claude` in
  the container fires that hook: a second one in a VS Code terminal, a `claude -p` the agent runs, the
  VS Code Claude extension. Each would overwrite the id, and a crash would then resume the wrong
  conversation, the very failure `--continue` is rejected for. So:
  - **The hook writes only for the pane's own `claude`.** An environment marker would not do this,
    because every Bash command the conversation runs inherits it, so a `claude -p` the agent runs
    from inside the pane would carry it too. Instead:
    - the wrapper `exec`s `claude`, so the pane's pid is `claude`'s;
    - the hook runs as a child of the `claude` that fired it;
    - the hook writes only when its `$PPID` equals `tmux display -p -t drydock '#{pane_pid}'`.

    This stops nested and side-by-side `claude` runs. It does not stop the agent, which can write
    the file directly.
  - **The wrapper validates the id as a UUID** before it goes into argv, because the volume is the
    agent's to write.
  - **The hook is installed as managed settings in the image**, as #217 proposes, never in the
    volume's `settings.json`, where the agent can edit it.

  That a resume by id **reattaches the same app session** is measured but undocumented (Spike 10 #5
  for `--resume <id> --rc`; Spike 06 #7 for `--continue`). If that stops working, the result is a new
  app session and a changed link.
- **The card's link.** The app session id appears in no documented output. It is printed once, as
  plain text with no OSC 8 (Spike 06 #6), so §8's rule forbids scraping it. `sessions/<pid>.json`'s
  `bridgeSessionId` is per process and written by Claude Code, not the model, but **undocumented**.
  The fallback is a link to `claude.ai/code`, letting the app's list do the rest, as §15.3 links out.
- **The prelude** (#19) and the **credential's shape** (#5–#8), as today.

So the bump ritual shrinks to Spike 03, the identity shapes, the gate keys if seeded, and a smoke test
of resume. Spikes 00 and 01, the `discovery`, `refusals`, `hangs` and `login` corpus, and Spike 09's
`bump` stop being preconditions.

## Security

### What separate configs give, and what still links workspaces

Separate configs remove the shared-volume path: no workspace's hooks, MCP servers, plugins, skills,
user `CLAUDE.md` or `--bg` roster are another's inputs. That is **config isolation**, not isolation.
§13's model would become *workspaces do not share Claude Code configuration, but remain linked
through these*:

| Still shared | Why it links workspaces |
|---|---|
| **The Anthropic account** | Every credential is a login of the same account. The app types turns into the account's Remote Control sessions, so one credential very likely can too through the API (**unmeasured**; Spike 11 item 2). An agent holding workspace A's credential could then prompt workspace B's agent, which runs Bash, **gated only by B's permission mode**. This is likely the main cross-workspace path left |
| **The docker group and Drydock** | Unchanged: the Drydock process is host root (§13.4) |
| **Host-access approvals** | A running `privileged` workspace is host root, and the host holds every volume. As today, but reached from *that* workspace's code, not from every workspace through a hook |
| **VS Code attach** | The accepted laptop risk (Spike 05 #5), unchanged |
| **Docker's network** | Docker's default bridge passes traffic between containers unless `icc=false`. Whether `devcontainer up`'s containers sit on it is **unmeasured**. It is not a Claude Code path, but it is the next thing an isolation claim would have to answer |

### The web terminal against the invariants

**What it is.** A relay: browser ↔ Drydock ↔ a PTY from `subproc.StartPTY`, which runs
`docker exec -it -u <remote user> <container> tmux attach -t drydock`, found by label like every
exec. Drydock holds bytes in flight and nothing else.

| Invariant | How the terminal keeps it |
|---|---|
| Auth around the whole mux | The routes are in the route table, so the meta-tests cover them |
| Scope | **`session` only, never a token.** A shell is more than any token scope grants. The extension gets no terminal; it has VS Code's |
| Exact `Origin` | The gate checks `Origin` only on `Mutating` routes (`internal/api/gate.go`), and a websocket upgrade is a `GET`. So the terminal uses no websocket:<br>• **Opening** is a `POST`, `Origin`-checked, which returns a relay id.<br>• **Output** is an SSE `GET` that only attaches to a relay this auth session opened. It never starts one, so a cross-site top-level navigation, which carries the `Lax` cookie, starts nothing. It is `Cache-Control: no-store`.<br>• **Input** is `POST`s of raw keystroke batches, flushed every ~20 ms. #217's `POST`-per-line suits a login prompt, not Claude Code's TUI (Esc, arrows, Shift-Tab, Ctrl-C, slash menus) |
| Only the SSE stream subscribes | The terminal stream is not an event-log subscription. It is a second, transient stream fed by the relay, as #217 said of the login screen. The overall design must say so |
| CSP (`style-src 'self'`, no `unsafe-inline`) | Measured headless ([Spike 11](../spikes/11-phone-terminal.md) A1–A3). xterm.js's default DOM renderer is **broken** under `web.CSP`. Its WebGL renderer works, but falls back to the broken DOM renderer if the WebGL context is lost. A server-side renderer works and needs nothing relaxed. The CSP stays as it is either way. Which of the two survivors to use waits on the owner's run on a real phone |
| No framing | The terminal is a page of the UI. No iframe, and no change to `frame-src` or `frame-ancestors` |
| Redaction | Everything typed passes through Drydock: the login code, anything pasted.<br>• It travels in `POST` bodies, never in a path, so Caddy's log never holds it.<br>• It is never logged, never an event, never stored; buffers are dropped once written to the PTY, and zeroed where Drydock owns the bytes.<br>• Output is not kept: no ring buffer. xterm's scrollback is cleared on close and on sign-out. tmux's scrollback lives in the container, beside the credential it already holds.<br>• The canary sweep gains a test: type a canary, then grep the tree, the database and `cmdline` |
| Bounded | A fixed number of relays per workspace (say 4) and per session. Each closes on sign-out, *Sign out everywhere*, stop and delete, as preview websockets do (PF §13.4) |
| Visible | Opening one writes an event (`terminal.opened`, the device, no content), so a shell from a stolen session shows in the activity feed |

**The pane is not a trusted channel.** Any process in the container, running as the remote user, can
`tmux send-keys -t drydock` or `capture-pane`. It can answer its own permission prompts, Shift-Tab
into another mode, or read the screen. That is no worse than what same-uid code can already do (edit
`settings.json`), but the operator should not read the pane, or a prompt answered there, as a
boundary.

**What a stolen UI session gains.** Today it can create, approve, restart and delete. It cannot
directly run a command of its choosing in a container (not directly: the reserved-name list is a
denylist, and names like `PERL5OPT` or `EDITOR` are not on it). It cannot read a Claude credential,
and it cannot read a stored secret: §13.5's write-only rule is argued on exactly that, *"a stolen
session cannot harvest what you have stored — only what a workspace it can reach already holds"*.
With a terminal it gets **a shell in every running container**, and with it:

- **Every stored secret.** It grants every secret to a running workspace (`all_repos` is one write),
  opens the terminal and runs `drydock-secrets export`. That breaks the write-only rationale, and
  §13.4's session row and §13.5 would have to be rewritten when this is built.
- Every repository's token, through each broker socket.
- Every workspace's Claude credential, each a login to the owner's account.
- The host, through any workspace with host access approved.

**What the flag can and cannot do.** An instance flag (`--web-terminal`, off by default) protects
only instances that never adopt `own`, unless sign-in has another way in. In the proposal as stated,
sign-in under `own` is through the terminal, so the flag is on. Two things keep a **general** shell optional under `own`:

- **A login-only relay per workspace.** This is #217's relay (a server-side screen, `POST`ed lines)
  with nothing in it but `claude auth login`:
  - **For a running workspace** it runs by `docker exec` in that workspace's container. The binary is
    then the pane's own, so no second version touches the lock (#17).
  - **For a stopped workspace** it runs as an `ephemeral` helper in `claudeimage` on the volume, while
    nothing else has the volume mounted.
  - **After a sign-in**, the supervisor restarts the pane. The pane's `claude` is still sitting at its
    own login screen and does not pick up a login made elsewhere.
- **The Feature pre-seeds trust and onboarding**, so no menu needs a human (open question 8).

With both, the general terminal is a convenience the owner can leave off. Without them, the choice is
between a re-auth for the terminal (open question 3, against §15.3) and accepting that **the UI
password becomes as strong as the Claude account**. That is a fair comparison: the Claude account
already has a shell in every workspace, through the app's Remote Control sessions. The audit event
and an idle close apply either way.

## Operations

- **A login per workspace.** On a fresh volume the pane's `claude` shows the first-run screens. The
  operator answers the theme, trust and login (URL, then paste the code) in the terminal, or signs in
  through the login-only relay. Whether `--remote-control` comes up in the same process after a login
  made in it, or needs `/remote-control` or a restart, is **unmeasured** (Spike 11 item 5). Each login
  lapses on its own schedule. If logins last thirty days (§15.1, open), N workspaces cost about N
  sign-ins a month, and a workspace stopped past its login's end comes back signed out.
- **The identity watch becomes per card.** It runs today's check per volume: `absent`, `blanked`,
  `expiring`. It uses helpers, as today, because exec-ing into the container would ask the container's
  own code what state its credential is in. Each check is two short containers per workspace (the
  busybox read, then `auth status` in `claudeimage`). It runs for running workspaces on the
  six-hour interval and at each start: about 30 containers per interval at 15 workspaces. There is no
  fleet banner and no fleet override (frontend §6.6); each card says *Signed out: sign in*. A blank no
  longer takes the fleet down, so *a fault with one cause gets one message* applies per workspace.
  A stopped workspace's card keeps its last verdict, marked with its date, until the next start
  checks again. That is intended: it saves a helper per stopped workspace per interval.
- **The volume.** It is named `<prefix>-claude-<ulid>` and labelled `<prefix>.claude-config=<id>`.
  §6 step 4 makes it with today's rules (local driver, owner set by today's helper, network
  filesystems refused). Rebuild keeps it. Reconciliation finds it by label: it adopts an orphan
  container's volume and leaves a volume with no row alone.
- **Delete removes the volume.** That **reverses an invariant**: CLAUDE.md's *"Nothing in Drydock
  removes the volume"* would become *"nothing removes the shared volume; a delete removes its
  workspace's own"*. First it attempts `claude auth logout`, best effort:
  - in a running container, by exec;
  - for a stopped workspace, through a new `ephemeral.Kind` (`logout`) on the volume, which
    `SweepAll` then sweeps.

  Whether a logout revokes the grant on Anthropic's side or only blanks the file is **unmeasured**
  (Spike 11 item 2). The confirmation says the conversation history goes with the volume.
- **Supervision.** A Feature script in the pane runs the prelude
  (`eval "$(drydock-secrets export || echo exit 69)"`) and execs `claude --remote-control <repo>`,
  adding `--resume <id>` when the hook's file holds a valid id. Drydock's supervisor shrinks to:
  - **Making sure the session exists** after step 7, with `remain-on-exit` on, so a dead pane stays
    listable.
  - **Reading `#{pane_dead}` and `#{pane_dead_status}`.** The status tells the prelude's `69` (no
    broker), which is not a crash, from a crash, as today's classifier does.
  - **Polling cost.** Every 15 s by default: one `docker exec` per running workspace per poll. That
    one exec runs a constant script printing both the pane's state and the hook's id file, so "the
    hook reports in" costs nothing extra. Like everything in the container, the agent can forge the
    report; harmlessly, since it affects only its own card.
  - **A `pane-died` alternative.** A tmux hook could call a new broker verb to save the poll. If it is
    ever chosen:
    - it is only a hint that triggers an immediate poll, never a fact Drydock acts on, since any
      process in the container can call it;
    - it takes no parameters (socket-as-identity);
    - it puts the broker's first non-credential verb into §9's protocol.

    The poll alone is simpler.
  - **Restart** with today's backoff (2 s to 60 s, six crashes in ten minutes, then *degraded*). A
    clean `/exit` is not a crash; whether it restarts or waits is open question 4.
  - **Stop**: SIGTERM to the pane's pid, then the container, as today.
- **The card's states** add **started, not confirmed**: shown from launch until the hook reports, and
  turning into a sentence pointing at the terminal if it does not report within a bound. That makes
  two of the three silent gates visible, if item 6 finds the hook fires after the menus. The ignored
  `--rc` likely needs the link file.
- **A new conversation.** A card action, *New conversation*: SIGTERM, clear the id file, start
  without `--resume`. The SIGTERM archives the old app session. In the terminal, `/clear` does the
  same in place, and the hook records the new id. Whether the app can `/clear` or start a new
  conversation in a Remote Control session is **unmeasured**; Spike 06's H2 found it offers no new
  session under *Remote Control*.
- **The card.** It carries:
  - the session link, from `bridgeSessionId` if the owner accepts that file, `claude.ai/code`
    otherwise;
  - *Open terminal* and the login state;
  - a copyable `tmux attach -t drydock` for the laptop.

  **Capacity** has nothing to count: one conversation, with sub-agents inside it. The container cap
  stays Drydock's only knob. A *busy* hint could come from a documented `Stop` or `PostToolUse` hook
  (not designed here).
- **Coexistence and migration.** The layout is a column on the workspace, `claude_layout` (`shared`
  or `own`), with an instance default for new workspaces, so one workspace can move first. Moving one
  is a rebuild that mounts the new volume, then a sign-in. Its server sessions stay in the app until
  archived and are not copied across. While both layouts exist, Drydock carries both code paths. Once
  no workspace is `shared`, the server path, the handshake and the classifiers are deleted. The shared
  volume is left for the operator to remove by hand.

## Compared

| | Today | #217 staged | Spike 09 split | This proposal |
|---|---|---|---|---|
| Logins | one for all | one for all | one for all | one per workspace |
| Conversations per workspace | up to 4, on the server | up to 4 | 1 per `--bg` job | 1, with sub-agents |
| Phone to laptop | a fork (Spike 10); the phone's copy left to archive | same | `claude attach`, same conversation | `tmux attach`, same conversation |
| Between workspaces | one trust domain | same | config isolation; one credential file | config isolation; one account, likely able to prompt any workspace (unmeasured) |
| Fleet-wide blank | yes | yes, at most once per bad version | yes (one credential file) | no: per workspace |
| Undocumented surface | 22 rows | 22, about half made loud | today's, plus `CLAUDE_SECURESTORAGE_CONFIG_DIR` and seeding | the prelude, identity shapes, resume reattach, the link file if chosen, and the gate keys, whose hangs and ignored `--rc` are **silent** until the hook confirms |
| Login parsing | `ClassifyLogin` | a relay of the login only | `ClassifyLogin` | none |
| New attack surface | none | a login relay | a docker guard `-e` rule | a shell in every container for the UI session, every stored secret included |

## Spike 11

Measured on Drydock's own test stack where possible: DinD, real `devcontainer up` with the Feature,
`test/container`'s fixtures. **H** marks a step the owner runs, at the Claude app or with a real login
or model turns. Agents never touch a real Claude login. As in Spikes 06 and 10, each H step is a named
harness mode the owner runs.

1. **How the terminal looks and types on the phone.** This is the owner's first priority and the
   biggest unknown. Its harness and report are merged:
   [`11-phone-terminal.md`](../spikes/11-phone-terminal.md), with
   [`harness-11-phone-terminal/`](../spikes/harness-11-phone-terminal/). The harness sends
   `internal/web`'s CSP itself.
   - **Measured headless so far:**
     - xterm.js's DOM renderer is broken under that CSP;
     - its WebGL renderer and the server-side view both work;
     - the recorded `2.1.289` login URL is already an OSC 8 link, so it is tappable however it
       wraps.
   - **Still owed, the owner's run on a phone:** readability at 360 px, the virtual keyboard (Esc,
     arrows, Ctrl-C, Shift-Tab), pasting a URL and a code, IME, and latency. That run chooses the
     client.
2. **H: several logins on one account.** Sign in to two or three containers' own configs, a few
   minutes apart.
   - Does a new login revoke or degrade the others? Is there a limit?
   - Does `claude auth logout` in one revoke only its own grant, on Anthropic's side? Spike 09
     assumed so and did not verify it.
   - Does claude.ai list the logins?
   - **Can workspace A's credential list workspace B's Remote Control session, or send it a turn?**
     This measures the cross-workspace path in *Security*.
3. **H: two containers, each with its own config, each running `claude --remote-control`**,
   concurrently for an hour, across an access-token refresh in each. Both should stay reachable from
   the app, and neither should sign the other out.
4. **Per-process files across pid namespaces** (`sessions/<pid>.json`, `--bg` state): **moot** once
   configs are separate. Each container is one pid namespace over one config, as on a laptop. The
   only check is that nothing is shared by accident: list the files written to each volume.
5. **H: first run in the pane.** On an empty volume, does `claude --remote-control` in tmux show
   onboarding, then login, then come up with Remote Control? Or does it need `/remote-control` or a
   restart? Which keys must survive so that an unattended restart never hangs?
6. **When `SessionStart` fires.** Does it fire before or after the trust menu and the theme picker,
   and does it fire when `--rc` is ignored? This decides which of the three silent gates *started,
   not confirmed* catches. It needs no login for the trust and onboarding menus; it needs **H** for the
   ignored `--rc`.
7. **H: crash and resume.** SIGKILL the pane's `claude`, and let the wrapper run `--resume <id>
   --remote-control`. Check that the app session, the conversation and the link are unchanged, and
   **compare the local transcript's records before and after**: Spike 10 #5 saw a server restart
   rewrite a transcript. Repeat after `docker restart` and after a rebuild that keeps the volume.
   Check that the hook's `session_id` matches `sessions/<pid>.json`'s `sessionId` across `startup`,
   `resume` and `clear`. Check that a `claude -p` run by a Bash tool command **inside** the pane's
   conversation, which inherits its whole environment, leaves the id file alone (the `$PPID` check).
   So should a `claude` started in a second tmux window.
8. **H: new conversation and `/clear`**, from the app and from the terminal. Which app session
   continues and which is archived? What does the hook record? Does the app offer anything new?
9. **H: where the app lists the session** (*Remote Control* or elsewhere). Does
   `claude.ai/code/session_<bridgeSessionId>` open it on the phone? What does an archived one (after
   a SIGTERM) show?
10. **H: sub-agent worktrees in a `--remote-control` session in the container.** Have the
    conversation spawn a sub-agent with worktree isolation.
    - Where is the worktree: `.claude/worktrees/` in the clone, on the bind mount?
    - Does it need a trust record of its own?
    - Does its branch pass the `drydock/` pre-push guard?
    - What do stop, rebuild and delete do to it?
    - Does the phone see the sub-agent's work?
11. **H: the laptop.** `tmux attach` from a VS Code attached-container terminal, and from SSH plus
    `docker exec`. Resize with a phone client attached (Spike 06 #6 saw no bridge change, on the
    host). Type from both at once. Send a turn from the app while the laptop types.
12. **H: the prelude in a `claude` launched in tmux.** This is Spike 03's check on the new launch
    path, and it needs a Bash tool call: after a broker outage, the command must not run.

## A staged path

0. **Spike 11, phone first** (item 1: headless done, the owner's phone run owed). Nothing is built before it.
1. **The login relay first.** This is #217's relay, built so it can run per workspace: by exec in a
   running container, or as a helper on a stopped one's volume. Under `shared` it is #217's stage 1
   unchanged, one relay for the one volume, and it already removes the login parsing. **The general
   terminal comes after it, optional**, behind `--web-terminal`, off by default, session-scoped. No
   layout needs it to sign in.
2. **The `own` layout, one workspace at a time.** It needs:
   - the volume;
   - the Feature's tmux script;
   - the managed-settings `SessionStart` hook, with its `$PPID` check;
   - the small supervisor;
   - *started, not confirmed*;
   - the per-card identity;
   - the relay's restart of the pane after a sign-in;
   - optionally, seeding (open question 8).

   The server path stays for `shared`.
3. **The card**: the link, *New conversation*, the delete's logout (the `logout` helper kind) and its
   confirmation.
4. **Retire `shared`** once every workspace has moved. That deletes the server supervisor, the
   handshake's parsing, the refusal, hang and discovery classifiers and their corpus, and the fleet
   banner, and rewrites §7.1–§8, §13.4 and §13.5. Then decide the updater, after #217's prelude canary
   exists.

**Recommendation.** Worth pursuing if Spike 11's items 1 and 2 come out well. It removes more
undocumented surface than any option in #209 or #217, and it removes the one fleet-wide failure. What
it gives between workspaces is config isolation; the account likely remains a path. It costs a login
per workspace, a set of now-silent gates that the hook must confirm, and a UI password worth as much
as the Claude account. The doc's preferences:

- Build the login-only relay, and decide on seeding, so the general shell stays optional.
- Use `POST` to open, SSE for output and `POST` for input, so the gate gains no websocket branch.
- Take the conversation id from the managed-settings hook, written only for the pane's own `claude`.

## Open questions for the owner

1. Is a sign-in per workspace, each lapsing on its own schedule, acceptable in practice?
2. Should delete remove the workspace's config volume and its conversation history, reversing the
   *nothing removes the volume* invariant? Should it attempt a logout?
3. The general terminal makes the UI password worth a shell in every container, and every stored
   secret. Should it be optional (with the login-only relay and seeding), need a re-auth (against
   §15.3), or be accepted as making the UI password as strong as the Claude account?
4. After a clean `/exit`, should the pane restart `claude` on its own, or wait for the operator?
5. For the card's link: the undocumented `sessions/<pid>.json` (which also shows an ignored `--rc`),
   or a plain link to `claude.ai/code`?
6. Should `DISABLE_AUTOUPDATER` stay on until #217's prelude canary exists, as this doc assumes, and
   what then? A bad update now reaches one workspace, but an update under a live session, and where
   the updater installs, are both unmeasured.
7. Should the layout be per workspace (migrate one at a time, two code paths for a while) or per
   instance (one switch, one rebuild of everything)?
8. Should the Feature pre-seed trust and onboarding, so that a restart never hangs on a menu? That
   costs keeping the `.claude.json` lock (#18) and two key names for the tripwires.
