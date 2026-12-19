# One Claude Code per workspace

**Status: built. The owner's decisions are recorded, stage 2's and stage 3's included. Stages 1
and 2 were built first, stage 2 as `drydock serve --claude-mode per-workspace`; stage 3 retired the
shared mode, and since v0.27.0 this is the only mode Drydock runs (no `--claude-mode`; a database
that recorded `shared` is refused). [*Stage 3, as planned*](#stage-3-as-planned) is the plan it
was built to, kept as the record. [*Stage 1, as decided*](#stage-1-as-decided)
records the choices this design left open.** It replaces the plan in [#217](https://github.com/krelinga/drydock/pull/217)'s
`auto-update-design.md`, which will be closed unmerged, and builds on
[#209](../claude-updates/claude-updates-design.md). It closes with what
[Spike 11](../spikes/11-phone-terminal.md) measured, what stage 2's first PR must still check, and
a staged path.

[*Sign in* without tmux](signin-without-tmux.md) is decided by the owner and being built: *Sign
in* and `drydock signin` run `claude` with no tmux session, one at a time, with a takeover,
revising decision 20's `drydock signin` (Feature 2.1.0).

## The shape

A **per-instance mode** (one switch) in which:

1. **Each workspace has its own Claude Code configuration and login.** Its `CLAUDE_CONFIG_DIR` is a
   volume of its own that survives a rebuild. Nothing is shared between containers. "One login for all
   of Drydock" goes: it always rested on undocumented behaviour (Spike 00's lock, Spike 02's
   `oauthAccount`).
2. **One conversation per workspace runs in a tmux session in the container:**
   `claude --session-id <uuid> --remote-control "<workspace name>"` the first time, and after that
   the newest conversation in the workspace folder, resumed (decision 12). This replaces the
   `claude remote-control` server. It is [Spike 06](../spikes/06-terminal-attach.md)'s path 4, which
   was rejected on 2026-10-30 for "one conversation per workspace". The owner's model makes that no
   cost: one chat that spawns sub-agents, each in a git worktree of its own. The phone drives the chat
   through Remote Control. The laptop `tmux attach`es to **the same** conversation, rather than
   [Spike 10](../spikes/10-resume-rc-handoff.md)'s fork, which is a copy.
3. **The UI has buttons, not a shell.** A web terminal relayed into the container backs two of them:
   | Button | What it does |
   |---|---|
   | **Sign in** | Runs Claude Code's first-run and login flow in the web terminal |
   | **New session** | Starts the conversation; offered only once the workspace is signed in |
   | **View session** | Attaches the web terminal to the running session |
   | **End session** | Ends it |
4. **Claude Code updates itself.** `DISABLE_AUTOUPDATER` goes, and the session runs the user-level
   install the updater maintains, kept on the workspace's volume; the Feature's pinned version is
   only the first boot's fallback (decision 11). In exchange, Drydock stops depending on what an
   update could silently break.

## Why

- **Faster Claude Code updates.** The pin and the §11.1 bump ritual cannot keep up with upstream: on
  2026-12-10 there were 48 releases since the pin (#209). This mode removes nearly everything a new
  version could break silently: the scrapes, the shared lock, the gate keys and the secrets prelude.
- **Phone to laptop on one conversation.** The laptop is a second tmux client of the conversation the
  phone drives. There is no copy, and nothing left to archive.
- **Config isolation.** The shared volume is why workspaces are one trust domain
  ([Spike 08](../spikes/08-bg-rc.md), design §13). Separate configs remove that path. They do not
  remove the account: see *Security*.

## Decided by the owner

Decisions 1–10 were made on 2026-12-14; 11–15, on what Spike 11's owner run left open, on
2026-12-15; 16–18, on 2026-12-15 too, on the three gaps Spike 11b's offline run left; 19 and 20,
on 2026-12-17, once the mode was in use. A later decision that changes an earlier one says so in both rows.

| # | Question | Decision | Reason |
|---|---|---|---|
| 1 | A sign-in per workspace? | **Accepted for now**; may revisit | "Getting faster claude code updates is more important in practice than limiting redundant sign-ins." Favour progress |
| 2 | Delete and the config volume | **Delete removes it**, with the conversation history. ~~No logout attempt~~ **Revised by decision 13**: a best-effort logout first | Simplicity; nothing outlives its workspace. (Its "so there is no `logout` helper kind" went with the revision) |
| 3 | What the UI offers | **Sign in** and **New session**, with **View session** and **End session**. **No general shell button** | The narrowest surface that still lets the operator sign in and answer prompts. Also confirmed by the owner: *Sign in* runs plain interactive `claude` in the workspace folder (theme, login and trust in one pass, then `/exit`); *New session* is gated on `claude auth status`; *View session* and *End session* exist. (After a *Sign in*, *New session* is pressed for the operator: decision 19) |
| 4 | A plain `/exit` | **Ends the tmux session.** No auto-restart; the operator starts another from the UI | An exit the operator typed is a decision |
| 5 | A link to the session on the card | **None.** The session is named after the workspace, so it is findable in the app's *Remote Control* list | Drops the undocumented `sessions/<pid>.json` and any URL scheme Drydock would assume |
| 6 | `DISABLE_AUTOUPDATER` | **Off: Claude Code auto-updates** (made to take effect by decision 11). Drydock drops the assumptions an update could silently break (below). The owner confirmed four of the specifics:<br>• secrets reach the session through the wrapper's environment, not `CLAUDE_ENV_FILE`;<br>• Drydock chooses the `--session-id <uuid>`, and a restart uses `--resume <uuid>` (**the restart revised by decision 12**: the newest conversation in the folder);<br>• the variables that disable Remote Control stay refused as reserved secret names, as today;<br>• an update may land during a live session | Updates matter more than the pin |
| 7 | Per workspace or per instance? | **Per instance**, one switch | Less code |
| 8 | Pre-seeding and migration | **No pre-seeding** by the Feature, and **no migration**. The mode starts from a clean slate: Drydock refuses to switch while any workspace exists. Containers, rows and the shared volume are not carried over; the shared volume is left for the operator to remove by hand | Keeps the code small |
| 9 | *Restart session* | **A fifth button**: *End*, then resume ~~by the stored UUID~~ the newest conversation in the folder (**revised by decision 12**) | "Sounds good". It is what decision 6's condition asks for: restart a session's environment and pick up the conversation |
| 10 | Does a workspace Start or rebuild resume the session? | **No.** The operator presses *Restart session* or *New session* | "Ok for now, I might revisit once I get a chance to use it a few times." It fits *never auto-start* |
| 11 | The update `PATH` never reached (Spike 11, 7.1–7.3, 7.5–7.8) | **Make auto-update work.** The session runs the user-level install Claude Code's native installer maintains, ahead of the Feature's pinned build. The user-level install (`~/.local/share/claude`, `~/.local/bin/claude`, `~/.local/state/claude`) lives on the workspace's own volume, so a rebuild keeps it. The Feature's pinned version becomes the first boot's fallback. This mode deliberately departs from CLAUDE.md's pin invariant, which still holds for the shared mode | Decision 6's reason for the mode failed silently without it. How it is built differs from the decision's words in one place, which the owner can veto: only `share/claude` and `state/claude` go on the volume, never the image's `~/.local/bin`, and one `claude` entry, the Feature's shim, picks the binary (*The updater*) |
| 12 | `/clear` and an app-started conversation against the stored uuid (6.8–6.11) | **Resume the newest conversation in the folder.** Once a conversation has started, a restart resumes the most recent conversation in the workspace folder's project directory, by `claude --continue`, or by the newest transcript's id if PR 1's check finds `--continue` does not reattach. The first start of a conversation (*New session*) still uses `--session-id <uuid>` and the workspace's name. So a restart follows a `/clear` and a conversation the app started | Resuming the stored uuid revives the conversation from before the `/clear`. The wrapper in *What the operator does*, and [*Stage 2's first PR*](#stage-2s-first-pr-what-it-must-check) |
| 13 | What delete leaves listed at claude.ai (2.10–2.11) | **Delete logs out.** A workspace delete first runs a best-effort `claude auth logout` with that workspace's own `CLAUDE_CONFIG_DIR`, then removes its volume. **Never** against the shared volume (`--claude-volume`). A failure or timeout never blocks the delete, and is recorded as an event. Revises decision 2 | Removing a volume without a logout removed nothing listed. L1's control failed (17, 17, 17), so claude.ai's *Where you're logged in* page appears not to list one entry per login, and the logout's server-side effect is unmeasured. **The owner decided on 2026-12-15 to build it anyway** (*Operations*, below) |
| 14 | A broker outage (`69`) | **The wrapper stays open**, showing its message in the pane, as on a park. *View session* then shows why | Settled. A wrapper that exits takes its tmux session, and the message, with it (Spike 11, 8.4 and 8.6) |
| 15 | One workspace's credential reaching another's app session (2.5–2.9) | **Accepted**, under *workspaces are one trust domain* | Settled. Inherent to one account; the shared volume allowed at least as much (*Security*) |
| 16 | Gap 1 (Spike 11b): no version lock through the links | **Accepted** (2026-12-15). A session started through the links holds no version lock, so the installer's cleanup (eviction by install order) may remove the version a running session uses. Linux keeps the running file, and the next start uses a remaining version. **Rejected:** `XDG_*` naming the volume | It would restore the locks, but every command the session runs inherits it, so other tools would write into the claude volume |
| 17 | Gap 2 (Spike 11b): the shim's version rule after a rebuild | **Accepted, the installer's default** (2026-12-15). After a rebuild the shim runs the highest version in `versions/`, because the installer's launcher link, which lives in the container, is gone. That differs from the installer's current version only after a downgrade (a deliberate `claude install <older>`). **Not built:** a separate "current version" record. With auto-update on, pinning an older version is not something this mode offers. Whether deleting the higher `versions/<v>` directories on the workspace's volume holds against the updater is unmeasured, and it likely does not, since the updater reinstalls the latest release | Less complexity and hidden state; such a record could break silently if the installer changes |
| 18 | Gap 3 (Spike 11b): an interactive one-off in the folder | **Accepted and documented** (2026-12-15). An interactive `claude` run in the workspace folder becomes what the next `--continue` opens. `claude -p` and sub-agent transcripts do not (C4.1, C4.7, C4.5) | It is the operator's own conversation in that folder |
| 19 | What follows a *Sign in* that leaves the workspace signed in | **The session starts by itself** (2026-12-17), as if *New session* had been pressed: every sign-in, no extra button. Only the check Drydock runs when a workspace's *Sign in* terminal ends triggers it (**extended by decision 20**: or when the container's `drydock signin` says its sign-in ended), and only when that check says `signed_in` (`loggedIn` and an organization: never `no_organization`, which would run without Remote Control), the workspace is still running, in the same run the sign-in ended in (no stop, start or rebuild since), no session is running, backing off or parked, and *New session* would be allowed. Never the six-hourly check, *Check now*, a start's or boot's check, or a sign-in ended because the workspace is stopping, rebuilding or being deleted. **Deliberately relaxes *never auto-start*** for this one case; decisions 4 and 10 stand | Signing in has one purpose here, a session, and the press after it was a step the operator always took. It is not the failure *never auto-start* guards against: nothing is started that the operator stopped or ended — a `/exit` (decision 4), *End session*, a stop and a rebuild (decision 10) all still leave no session — and the start is the press's own job, through the same door, gate and failure sentences. The activity says *Started the Claude Code session after Sign in*, never a press. Built as described in *What the operator does* |
| 20 | A VS Code-first flow that needs no web UI | **A `drydock` command in every per-workspace container** (2026-12-17), with three subcommands. **`drydock signin`** runs the web's *Sign in* (plain interactive `claude` in the workspace folder; **revised by [*Sign in* without tmux](signin-without-tmux.md)**, Feature 2.1.0: on the terminal it is run from, with no tmux session, one sign-in at a time, offering to take over one already running) and, once the sign-in has ended, sends Drydock **one request over the workspace's own broker socket**, `SIGNIN-ENDED`, meaning only "my sign-in ended": Drydock runs the check after a sign-in (`CheckAfterSignIn` with the workspace's run as the request arrives), so a `signed_in` verdict starts the session through decision 19's door and gates, even after an earlier *End session*, as long as none is running. **The container never asserts its sign-in state**: it asks Drydock to look. **`drydock status`** prints Drydock's *recorded* sign-in and session (`GET-CLAUDE`), plain and short. **`drydock attach`** is *View session* from a terminal: `tmux attach-session -t =drydock` with the same client flags and status line off, after one line saying Ctrl-b then d detaches and `/exit` ends the session itself; with no session, one line suggesting `drydock signin`; inside tmux, `switch-client`, never a nested attach; no socket request. The card's attach hint becomes `drydock attach`. **An interactive shell's reminder**: when Drydock, asked over the socket, says the workspace is not signed in, an interactive shell on a terminal prints one line naming `drydock signin` — never a non-interactive shell, an agent's command or the `CLAUDE_ENV_FILE` prelude, which stays its one constant line; silent on any failure (no socket, a timeout, an older Drydock, the shared mode), within half a second. The broker's two new verbs take no argument (the socket is the identity), carry nothing secret, are refused in the shared mode, and are bounded: a container asking in a loop gets one check per ten seconds. Anything in the container can send `SIGNIN-ENDED`, and so start its own session whenever it is signed in, right after a rebuild included: that is within the workspace's own trust domain, and decision 10's "never by itself" holds against Drydock, not against the workspace. The shared mode's Feature is unchanged | A VS Code-first operator should not need Drydock's page to sign a workspace in or join its session. It relaxes nothing further: the start is decision 19's, set off by a request that only says a sign-in ended, and decided by the check Drydock runs itself. Built as *What the operator does* and the choices below describe |

**Chosen by this design, not the owner.** Each follows from a decision above, but the owner did not
make it, and can veto it:

- **`parked` for a broker outage** (decision 14): the state file keeps its four words rather than
  gaining one, since the card offers the same buttons either way (the exit table, below).
- **The Feature's `claude` shim, and where the install sits** (decision 11): `share/claude` and
  `state/claude` in a subdirectory of the config volume, never `~/.local/bin` (*The updater*).
- **The card's install label**, *the Feature's fallback* or not, from what the shim ran (*The
  updater*).
- **How a restart chooses** (decision 12): the stored uuid until its transcript exists, then
  `--continue`. The wrapper needs no argument saying whether it is a new session or a restart.
- **The `drydock` command's details** (decision 20):
  - **One sign-in at a time, and a takeover** (Feature 2.1.0, [*Sign in* without
    tmux](signin-without-tmux.md)). `drydock signin` runs `claude` on the terminal it is run from,
    with no tmux session to detach from, holding a `flock` on a lock file in the remote user's
    state directory for exactly as long as its `claude` runs. A second sign-in, the web's included,
    finds the lock held, says where the running one was started, and asks whether to end it: `y`
    signals that one `claude` (its pid and start time read from a holder file, checked again before
    the signal), which ends saying it was taken over (exit `75`); `n` leaves it (exit `73`). It
    asks Drydock (`SIGNIN-ENDED`) once its `claude` has ended, unless it was taken over or
    declined; closing its terminal ends the sign-in (SIGHUP) and asks, best effort. Drydock's own
    *Sign in* runs it as `drydock signin --web <id>`, which never asks: the relay's end does. The
    tmux sign-in's detach, its switch-client and the reasoning about them are gone with it.
  - **Spacing.** The coalescer joins the asks made before a run begins and runs one at a time, but
    a container asking in a loop would keep the shared worker running back to back, a `devcontainer
    exec` and a `workspace.claude` event per run, and its payloads grow while a run is out. So a
    container's asks (`Checker.SignInEnded`) become at most one check per workspace per ten seconds
    (`SignInEndedSpacing`); one inside the spacing is held, never dropped, since it may be a second,
    real sign-in, and asked as the spacing ends with the newest run mark. The web's own end is not
    spaced.
  - **The workspace folder** is recorded by the Feature's `postStartCommand` (`drydock-probe`, which
    runs there at every start) in the remote user's `~/.local/state/drydock/workspace-folder`:
    nothing else in the container knows it, and the sign-in's `claude` must run there, for the trust
    it records. `drydock signin` refuses without it, and refuses any user but the owner of
    `CLAUDE_CONFIG_DIR`, since a login written as root is one the session cannot read.
  - **The reminder** is sourced from `/etc/profile.d` and, where the image has them, the system
    bashrc and zshrc; it returns at once unless the shell is interactive with stdin, stdout and
    stderr on a terminal, asks with `socat` under `timeout 0.5` (socat's own `-t` and `-T`
    besides, so a busybox `timeout`, which signals only its child, still ends it), and prints for
    `signed_out` and `no_organization` only.
  - **The tmux server's environment** is whoever started it. `drydock signin` starts no tmux
    since Feature 2.1.0, but an operator's own `tmux` in a VS Code terminal can start the server,
    and gives it that terminal's environment, which a session Drydock
    starts on the same server inherits, VS Code's forwarded `SSH_AUTH_SOCK` among it. Accepted: that
    socket is already in the container's `/tmp`, readable by the same user, for as long as VS Code
    is attached (overall §6, vscode-extension §8.2), and the server exits with its last session.
    Hardened all the same: `drydock-session` and the `claude` shim unset the five variables that
    silently disable Remote Control (`ANTHROPIC_BASE_URL`, `DISABLE_TELEMETRY`, `DO_NOT_TRACK`,
    `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`, `DISABLE_GROWTHBOOK`), beside `DISABLE_AUTOUPDATER`
    and `CLAUDE_ENV_FILE`, so no server environment can reach `claude` with one of them. They must
    stay unset in every container anyway, and are reserved secret names, so nothing legitimate
    sets them.
- **The logout's machinery** (decision 13): a new `ephemeral` kind, `logout`, for a workspace whose
  container is not running, and so keeping `claudeimage` through stage 3 for it. The cheaper
  reading, log out only when the container is running and skip a stopped workspace, is set aside
  (*Considered and set aside*). Cleared to build by the owner on 2026-12-15, though
  [check L1](#stage-2s-first-pr-what-it-must-check) was inconclusive (L1h passed).

## What the operator does

- **Sign in** (offered when the workspace is signed out). Drydock runs **plain interactive
  `claude`** in the workspace folder, straight on the web terminal's PTY by `devcontainer exec`
  (`drydock signin --web`, no tmux: [*Sign in* without tmux](signin-without-tmux.md)). It does not run `claude auth login`,
  because that command shows only the URL and code prompt (Spike 01). The theme picker and onboarding,
  and the folder-trust prompt, come from an interactive first run (Spike 06 #8). So one pass through
  *Sign in* answers all three, by a human reading the screen, and the operator then types `/exit`.
  Drydock's relay keeps the flow alive if the phone sleeps mid-login. When the sign-in ends, Drydock checks
  `auth status`, and **if that check says the workspace is signed in, starts the session itself**,
  as if *New session* had been pressed (decision 19):
  - **Only that check.** The check after a *Sign in* terminal ends, however it ended — the `/exit`,
    *End* (another device's takeover included: the verdict, not the ending, says whether a login
    happened), idle, or the opener signing out of Drydock — except when the workspace is stopping,
    rebuilding or being deleted, which closes the terminal too: no session comes back by itself
    after those (decision 10). Never the six-hourly check, *Check now*, or a start's or boot's.
    The one other way in is decision 20's: the container's `drydock signin`, once its sign-in's
    `claude` has ended, asks for the same check over its broker socket (`SIGNIN-ENDED`, its run
    read as the request arrives).
  - **Only in the run the sign-in ended in.** The check is answered by the next run of the checks,
    which can come minutes later; by then the workspace may have been stopped and started, or
    rebuilt, and be running again. So the ask carries the workspace's run as it was when the
    sign-in ended — the id of its newest `workspace.state` event — and the start is refused if
    that has moved. Every stop, start and rebuild writes one, so an unmoved id is the same run.
    (Not the container id: a stop and start keeps the container, and would read as the same run.)
  - **Only when *New session* would work.** The verdict is `signed_in` (`no_organization` is not:
    the session would run silently without Remote Control), the workspace is still running, and no
    session is running, backing off or parked. Otherwise nothing is started and nothing is said: the
    card already offers what fits.
  - **Through the press's own door.** The start is *New session*'s job (`session_new`), admitted
    like the press — one job per workspace, under the provisioner's lock, with *New session*'s gate
    read under that lock — so it never races a stop, a rebuild, a delete or a press. A delete
    admitted while it runs cuts it off before anything starts; a stop asked meanwhile is refused
    as beside any press. It fails with *New session*'s sentences. Its `workspace.job` end, and the
    `workspace.claude` event that announces it, carry `source: "after_sign_in"`, so the activity
    reads *Started the Claude Code session after Sign in*, never a press. While it runs the
    workspace's `claude` view says `session_starting` (memory only, until the start's own write
    settles it), so every device's card shows *Starting the session…* with no press of its own.
  - **A workspace busy at that moment is skipped, not owed** (a choice of this design). Whatever
    holds it decides: a press of *New* or *Restart* starts a session anyway, an *End* is the
    operator's decision to have none, a stop leaves nothing running, and a rebuild comes back
    without one (decision 10). *New session* stays on the card. The service log says it was skipped.
    The shared mode's resume after a sign-in is owed because nothing else can restart a server that
    parked waiting on that sign-in; here the operator's button always can.
- **New session.** Pressed for the operator after a *Sign in* (above); otherwise the operator's.
  Offered only when `auth status` reports both `loggedIn` and an `orgId`. The second
  matters: without the account record, `--remote-control` is ignored and the session runs **silently
  without Remote Control** (Spike 06 #8).
  1. Drydock generates a UUID and stores it on the workspace row (`claude_session_id`). It names
     the conversation until the conversation has started; after that a restart resumes the newest
     conversation in the folder (decision 12).
  2. It starts the tmux session by argv, with no shell string:
     `tmux new-session -d -s drydock -c <folder> -- drydock-session <uuid> <name>`. tmux 3.3a
     runs a multi-argument command without `sh -c` (Spike 11, 5.1).
  3. **No secret passes through tmux's `-e` or its argv.** The wrapper fetches them inside the pane.

  One session at a time for now. Later there may be several, named by the operator and prefixed with
  the workspace name, perhaps in worktrees.
- **The wrapper, `drydock-session`, is the loop.** It runs `claude` as a child, not by `exec`. Each
  start, the first and every restart, runs in a fresh subshell that:
  1. fetches the secrets again, `eval "$(drydock-secrets export || echo exit 69)"`, so a restart sees
     the broker's current set;
  2. notes that the fetch succeeded (a marker in its own directory, removed as each start begins
     and written after the `eval`, before `claude` starts), so an exit `69` can be told apart below;
  3. records `claude --version` and which binary the Feature's `claude` shim ran (decision 11,
     [*The updater*](#the-updater));
  4. chooses the conversation (decision 12):
     - **until `<uuid>.jsonl` exists** under `$CLAUDE_CONFIG_DIR/projects/`, the stored uuid:
       `claude --session-id <uuid> --remote-control "<name>"`. So a *New session* whose first
       `claude` crashes before writing its transcript starts the same new conversation again, and
       never falls back to the previous one, whose transcripts are still in the folder;
     - **once it exists**: `claude --continue --remote-control "<name>"`, the most recent
       conversation in the folder. If stage 2's first PR finds `--continue` does not reattach the
       same app session, the wrapper uses `--resume <id>` with the newest transcript's id instead
       (the file's name, as Spike 11 found it).

     The same rule serves a crash's restart and *Restart session*, so the wrapper takes no argument
     saying which it is.

  So a restart follows a `/clear` (which gives the conversation a new local id and a new
  transcript, 6.8) and a conversation the app started (which moves the local id too, 6.11), where
  resuming the stored uuid would reopen the conversation from **before** the `/clear` (6.9). A
  session that never had a turn has a transcript too, and resumes (6.12–6.14). The transcript's
  path is undocumented, but a wrong guess keeps the `--session-id` form, which fails loudly into
  the crash budget if `--session-id` refuses an id already in use (unmeasured; check 3). **What
  "newest" picks when sub-agents, worktrees or another `claude` in the folder write transcripts
  beside the session's is unmeasured**, and checked in stage 2's first PR
  ([below](#stage-2s-first-pr-what-it-must-check)).

  When `claude` exits, the wrapper reads the status:

  | Exit | Meaning | What the wrapper does | State |
  |---|---|---|---|
  | `0` | a `/exit` | Ends the session (decision 4) | `ended` |
  | `69`, with no fetch marker | no broker: the prelude's `exit 69` ran before `claude` | **Stays open**, with `drydock-secrets`'s line and the wrapper's own sentence in the pane: *drydock-session: parked: the session could not start, because its secrets could not be fetched (the line above says why). Press Restart session.* It does not loop: a broker outage is not a crash, and the restart that fixes it is the operator's (decision 14) | `parked` |
  | `69` after the marker | `claude`'s own exit status | A crash like any other: the wrapper knows the fetch succeeded, so it blames nothing on secrets | as a crash |
  | anything else | a crash | Resumes after a backoff of 2 s, doubling to 60 s | `backoff`, then `running` |

  **The crash budget counts consecutive crashes.** A run that lasts 10 minutes resets the count, and
  the fifth crash in a row **parks** the session. It does not use a sliding window. In a window, a
  failure that runs about 80 s before each crash never fits seven crashes into ten minutes, so the
  loop runs forever while the card says *running*. #219 fixed exactly that shape for today's server.
  A parked session prints why, and stays open so *View session* shows it.

  The wrapper writes its state to a one-word file: `running`, `backoff`, `parked` or `ended`. A
  broker outage is `parked`, deliberately not a new word (a choice of this design, not the
  owner's): what the card offers is the same (*View session* shows why, *Restart session* tries
  again, *End session* ends it), and the reason is the pane's sentence, which the card does not
  read. So the card's text for `parked` names no cause: *Session parked. View session shows why.*
  The card reads the state, together with the version.
- **View session.** The web terminal attaches to `drydock`, for prompts and troubleshooting. A session
  hung on a menu shows up here, and so does why a session parked, a broker outage's line included.
- **End session**, for when things go wrong. Drydock signals the wrapper. The wrapper stops looping
  and forwards SIGTERM to `claude`, which archives the app session cleanly (`Torn down (archive=200)`,
  Spike 06 #7). Then the tmux session is killed.
- **Restart session** is what the owner's condition for decision 6 asked for: "restart a session's
  environment and pick up the conversation". It is *End*, then the wrapper started again with the
  stored uuid, whose transcript by then exists, so it resumes the newest conversation in the folder
  (decision 12). A resume after a stop
  reattached the same app session in Spike 10 #5 (`--resume <id> --rc`), Spike 11 6.3–6.6
  (`--resume <uuid> --remote-control`) and Spike 06 #7 (`--remote-control --continue`, after a
  SIGTERM, but on the shared layout, where Spike 06 also once saw `--continue` find nothing, a
  discrepancy it left open: the first PR re-checks it in this mode). It is a fifth button (decision 9). It is also what puts an update into effect
  (*The updater*).
- **A workspace Start or rebuild does not resume the session.** The container comes up without one,
  and the operator presses *Restart session* (to resume) or *New session*. That fits *never
  auto-start* (decision 10), which decision 19 relaxes only for the end of a *Sign in*.
- **The laptop** runs `drydock attach` from VS Code's attached terminal (decision 20; until then
  `tmux attach -t drydock`). The card shows the command to copy. From the same terminal `drydock
  signin` is *Sign in*, and `drydock status` reads what the card shows, so a VS Code-first operator
  needs no web UI; an interactive shell there says when the workspace is not signed in.
- **The card** shows:
  - the sign-in state, from `auth status`;
  - the session's state: `tmux has-session` and the wrapper's state file, so a park is visible;
  - the `claude --version` the session started with, marked *(the Feature's fallback)* when the shim
    ran the pinned build, so an updater that stops updating is visible (*The updater*).

  It has no link (decision 5).

## What Drydock still depends on

| Kept | Kind | If an update changes it |
|---|---|---|
| Interactive `claude` first run, read by a human | behaviour | the human sees it |
| `claude --session-id <uuid>`, `--continue` (or `--resume <id>`), `--remote-control <name>` | flags in `--help` (`--remote-control` is in the help; `--rc` is only a hidden alias, so the long name is used) | **loud**: the session fails in the pane, which *View session* shows |
| A resume reattaches the same app session | measured for `--resume <uuid>`, undocumented (Spike 10 #5; Spike 11 6.3–6.6, after *End*, a SIGKILL, `docker restart` and a rebuild); **unmeasured for `--continue` with `--remote-control`**, a check of stage 2's first PR | a new app session with the same name |
| `--continue` picks the conversation the operator means: the newest in the folder | documented ("the most recent conversation in the current directory"); what counts beside sub-agents, worktrees and other `claude` runs in the folder is **unmeasured** (stage 2's first PR) | a restart reopens another conversation, seen in the pane and the app |
| `claude auth status --json`: `loggedIn` and `orgId` | a documented command whose `--json` output and keys are **undocumented** | it reads as unknown, and *New session* stays off with a sentence. That is loud |
| The folder's project directory under `projects/`, and its transcripts' names, `<id>.jsonl` | undocumented | the wrapper never sees `<uuid>.jsonl`, so every restart runs `--session-id <uuid>`. If `--session-id` refuses an id in use, that is a loud failure into the crash budget; if it accepts one (unmeasured, check 3), every restart **silently** reopens the stored uuid's conversation, from before any `/clear`: decision 12's own failure. Check 3 decides which; if it is the silent one, the lookup joins the installer's paths among what every bump re-checks |
| The native installer's paths: `~/.local/share/claude/versions/`, the `~/.local/bin/claude` link, `~/.local/state/claude` | **undocumented** (Spike 11, 7.1 and 7.5) | **silent**: an update lands off the volume, or where the shim does not look, so the version stops moving, or falls back at the next rebuild. Only the card's version shows it; harness 7.x re-checks the paths (*The updater*) |
| `claude --version` | documented | the card loses the version, and with it the one sign that updates stopped |
| `CLAUDE_CONFIG_DIR` | documented variable | **loud**: every workspace reads as signed out |
| tmux | not Claude Code | — |
| The broker and `drydock-secrets export` | Drydock's own | — |
| The variables that disable Remote Control | nothing new to decide | The reserved-secret-name refusal stays as it is |

**Dropped**, by row of #217's inventory:

| Rows | Surface | Why it goes |
|---|---|---|
| 1–4 | The login scrape: `ClassifyLogin`, code shape, `internal/login` | A human reads the screen |
| 7–8 | The `.credentials.json` parse: the expiry countdown and the blanked-or-absent distinction | Kept at most: signed in or out. The cost is more than the three-day warning (below) |
| 9–16 | The server, its refusals and gates, the `Environment ID` and `Capacity`, the OSC 8 discovery, the link, the SIGKILL lockout | The server is gone |
| 17–18 | The cross-container lock, and the Feature's `.claude.json` writes | Nothing is shared, and nothing is seeded |
| 19 | `CLAUDE_ENV_FILE` | Secrets reach the session through its environment (below) |
| 20, 22 | `DISABLE_AUTOUPDATER`, the pin as the version run, step 7's version check | Decisions 6 and 11: the pin survives only as the first boot's fallback |

With them go the identity watch's helpers (`auth status` runs in the workspace's own container), the
`login`, `refusals`, `hangs` and `discovery` corpus, and the bump ritual as it stands. `claudeimage`
stays for one job, the logout of a stopped workspace being deleted (decision 13, *Operations*). The
ritual shrinks to what the fallback needs (*The updater*).

**Three costs of auto-update:**

- **No hash pin.** The bytes come from Anthropic's updater.
- **An update can land during a live session.** Accepted, since Anthropic's updater must already
  handle several sessions on one config. An update *beside* a live session left it running and
  answering in the same process (Spike 11, 7.6); that update never touched the binary the session
  ran. One that replaces the binary on the session's `PATH`, which decision 11 now creates, is
  unmeasured: a check of stage 2's first PR.
- **An update can silently fail to happen.** The Feature may install `claude` root-owned, which the
  updater, running as the remote user, may not be able to replace. A rebuild may also revert to the
  Feature's build-time version. Either way the reason for this mode would fail without a sign, so the
  card shows the version each session started with. **Measured: it fails.** The updater installs
  under `~/.local` (the container's filesystem, discarded by a rebuild), and `PATH` finds the
  Feature's root-owned build first, so *Restart session* and a rebuild both still run the pinned
  version (Spike 11, 7.1–7.3 and 7.5–7.8). Decision 11 fixes it ([*The updater*](#the-updater)).

**The sign-in gate is a convenience, not a guarantee.** `auth status` reports `loggedIn: true` for
an expired access token, since expiry is not considered (Spike 01). It does the same for
a login past `refreshTokenExpiresAt` (Spike 11, 4.5), until a refresh attempt blanks the file. With the countdown
dropped (decision 6), a lapsed login therefore reads as **signed in**, and *New session* stays
enabled. The session then fails, or asks the operator to sign in, in its pane. That shows in *View
session*, and as a crash and then a park on the card. So the loss is not only the advance warning: no
signal comes until that failure.

### The updater

Decision 11 makes auto-update take effect. What it rests on is measured (Spike 11, 7.1–7.8): with
`DISABLE_AUTOUPDATER` unset, the auto-updater downloaded `2.1.347` into `~/.local` within minutes of a
start, running the Feature's binary; `claude update` works there too; a rebuild discarded it; and an
update beside a live session left the session running and answering. How it is built is this
design's choice (*Chosen by this design*):

- **Where the install lives.** The volume is mounted at the Feature's `CLAUDE_CONFIG_DIR`
  (`/home/vscode/.claude`, a fixed path whatever the remote user, §7.1). The installer's two
  directories live in a subdirectory of it, `$CLAUDE_CONFIG_DIR/drydock-install/`: `share/` holds
  what `~/.local/share/claude` held (the versions) and `state/` what `~/.local/state/claude` held
  (the installer's locks). One volume, not a second: delete, reconciliation and §6 step 4's rules
  then stay about one volume per workspace, and the agent can already write the whole config dir,
  so a second volume would separate nothing. A rebuild keeps both; a delete removes both.
- **Never the image's `~/.local/bin`.** It holds what the image and the repository install there
  (`pip --user`, pipx, uv, `postCreateCommand`), which must stay the image's and be discarded by a
  rebuild like the rest of it. So nothing moves, links or mounts that directory. The installer's
  own `~/.local/bin/claude` link is left wherever the installer puts it, on the container's
  filesystem; nothing depends on it surviving.
- **The remote user's home.** `~/.local/share/claude` and `~/.local/state/claude` are links into
  the volume, made under the home of whoever runs `claude` (`$HOME` at run time, not
  `/home/vscode`: an image's remote user may be `node` or `ubuntu`), by the shim below, on its
  first run in a container. Root never gets them (the first rule below). The shim:
  - **acts only when its uid owns the volume** (Drydock's uid, §6 step 4). Any other uid, `root`
    included, runs the pinned build, makes no link and writes nothing on the volume, and the card
    says *(the Feature's fallback)*. Otherwise root's updater would write root-owned versions and
    locks into the volume, which could stop the remote user's updates for good, silently;
  - **counts a link already pointing into the volume as its own**, so a second run, or one after
    a restart, uses it rather than reading it as the image's install;
  - **tolerates `EEXIST`** when two first runs race (the `auth status` exec and the session start),
    re-reading the link the other made;
  - **leaves anything else alone**: an image with its own `~/.local/share/claude` (a directory, or a
    link elsewhere) keeps it, and the shim runs the pinned build, marked as the fallback.

  If the first PR's check 1 finds the installer honours a setting that names its directories, the
  links give way to that setting. `XDG_DATA_HOME`/`XDG_STATE_HOME` would do it too but reach every
  command the session runs, moving their data onto the volume as well, so they are used only if
  nothing narrower exists and the check shows that harmless.
- **One `claude`: the Feature's shim.** In this mode the Feature installs the pinned build out of
  `PATH` and puts a small shim where its `claude` links are today (`/usr/local/drydock/bin/claude`
  and `/usr/local/bin/claude`). The shim runs the volume's install when there is one, and the pinned
  build otherwise: the version the installer's `~/.local/bin/claude` link names, if it names one
  in the volume; else the highest version in the volume's `share/versions/`; else the pinned build.
  (Which of those matches the installer's own notion of current is check 1: it does until a
  rebuild after a downgrade, when the launcher is gone and the highest wins, C1.9.) It runs the
  chosen version **by its `$HOME/.local/share/claude/versions/<version>` path**, through the link,
  never by the volume's own path, so the native binary sees itself at the path it installed to and
  keeps updating itself. **Check 1 found half of that**: it updates itself (C1.5, C1.10), but by
  the volume's own path too (C1.11), and its executable resolves through the link, so it does
  **not** see itself at its install path and takes no version lock (C1.12, against C1.23 and
  C1.24, which differ only in the link). So every entry point runs the same binary on one
  config: the session, `claude` typed in a VS Code terminal, a laptop `claude -p` or Spike 10's
  fork, stage 2's *Sign in*, the `auth status` exec and the running container's logout. Without
  the shim, a months-old pinned build would rewrite a `.claude.json` and transcripts a newer one
  maintains. The shim also prints, for the wrapper, which binary it would run (a Feature client of
  its own, `drydock-claude-which`, so nothing is added to `claude`'s flags). The agent can rewrite
  the volume's binary, as it can anything in its own container, and the shim runs it only inside
  that container. The logout helper, which Drydock launches on the host, runs its own image's build
  instead, though it reads the config the agent writes: contained, as *Operations* says.
- **The fallback.** The pinned build is still checked by its hash. On a fresh volume the shim runs
  it; the updater, which that build runs, then installs into the volume, and a later start runs
  that. In this mode `DISABLE_AUTOUPDATER` does not reach `claude`; under the shared mode it still
  does, and no shim is installed. The Feature serves both modes, so the difference is an option the
  mode passes it (`claudeMode`, Feature `1.1.0`). A Feature's `containerEnv` is static, so it still
  sets `DISABLE_AUTOUPDATER` and `CLAUDE_ENV_FILE` for every shell in this mode too; the shim and
  `drydock-session` each unset both before they run `claude`, so the session never depends on
  which `claude` `PATH` finds first (the Feature's Go tests read the running process's
  `/proc/<pid>/environ`).
- **When an update takes effect.** At the next start of `claude`: *Restart session*, *New session*,
  or the wrapper's restart after a crash. A running session keeps the binary it started from.
  Drydock restarts nothing for an update: *never auto-start*, and nothing stops a workspace on its
  own.
- **The card and the record.** At each start the wrapper records `claude --version` and whether the
  shim ran the volume's install or the pinned build, in its version file, which the card reads with
  the state. The card shows *Claude Code `<version>`* for the session as started, with *(the
  Feature's fallback)* when it was the pinned build. A session still started from the fallback
  after its workspace's first day is the sign that updates stopped. The version is the session's
  start, not the volume's newest: an update that has landed since shows at the next start.
- **The pin invariant.** CLAUDE.md's *Pin the Claude Code version and set `DISABLE_AUTOUPDATER=1`*
  holds for the shared mode in full. This mode departs from it deliberately: the version a session
  runs is whatever Anthropic's updater installed. What the pin protected, the scrapes and the
  measured internals of one version, this mode no longer depends on, except the rows marked
  undocumented in the table above. One of them is silent: the installer's own paths.
- **The installer's paths are undocumented.** If a release moves them, updates land off the volume
  or where the shim does not look, and the version stops moving or falls back at the next rebuild,
  with only the card to show it. So `harness-11-per-workspace`'s 7.x rows and
  `harness-11b-stage2-checks`'s C1 rows re-check them: once the
  mode is built, the §11.1 bump ritual gains them while the shared mode lives, and after stage 3
  they run on each bump of the Feature's fallback version, which is what remains of the ritual.
- **Measured offline, then signed in.** Checks 1–2 of stage 2's first PR
  ([below](#what-the-offline-run-found)): the layout and the shim, a session started from the
  updated binary, and an update that replaces the binary the shim runs while a session runs, all
  measured signed out; Remote Control and the app on the updated binary, signed in, were then
  measured by the owner's run (C2.4–C2.6, 2026-12-15).
  After the owner switches the mode: whether the version actually moves over days (7.9, check P1).

### What this does to #217

This **supersedes #217's plan**. None of its stages is needed: the binary tripwires, the canary, the
gate's "second look", the hooks and the prelude canary all guarded assumptions this mode no longer
makes. Its *expiry unknown* goes along with the countdown. The one idea carried over is a terminal
the operator signs in through, here broadened to all of first run.

### Secrets: from per command to per session

The wrapper fetches secrets at each start of `claude`, and `claude` and every Bash command it runs
inherit them. Today's server launch line already does this (design §8, *Secrets are loaded before
`exec`*); what changes is that `CLAUDE_ENV_FILE` is
no longer set.

- **The trade.** A changed secret reaches a session only at *Restart session*, which resumes the
  conversation. Values sit in that container's process environment, as today's server's already do,
  and the agent could read them either way.
- **Revocation lags too.** This is the half of the trade that matters for security. Today, deleting a
  secret or removing a grant takes effect at the next Bash command. Under this mode the value stays in
  the session's environment, and in every command it spawns, until *Restart session*. Every grant
  change already rebuilds the broker's snapshot, so the card can say *Restart to apply secret
  changes* whenever the snapshot is newer than the moment Drydock last started or restarted the
  session. It deliberately does not compare with the session's last secrets fetch, which anything in
  the container can trigger.
- **What changes when this is built:** design §10.3's "the environment pulls", the Spike 03 rotation
  row, and CLAUDE.md's two `CLAUDE_ENV_FILE` invariants.
- **What stays:** `drydock-secrets export` keeps its rule: silent on success, with `exit 69` printed on
  failure. A broker outage fails the session's start with `69` (Spike 11, 8.3 and 8.6), and the
  wrapper **stays open** on it, parked, with the message in the pane (decision 14, the exit table
  above): a wrapper that exited would take its tmux session, and the message, with it (8.4, 8.6).

## Security

**Config isolation, not isolation.** Separate configs remove the shared-volume path, so no workspace's
hooks, MCP servers, plugins or skills are another's inputs. What still links workspaces:

- **The Anthropic account.** Every credential is a login of the same account. The app types turns into
  the account's Remote Control sessions, and **one workspace's credential can too** (Spike 11,
  2.5–2.9): A's credential lists B's app session and opens it by id, and B's transcript resumed in A with
  `--remote-control` takes over B's app session (B's pane: *another connection took over this
  session … (code 4090)*), whose turns A then sends. An agent holding A's credential can prompt B's
  agent, gated only by B's permission mode. This is inherent to one account, and the shared volume
  allowed at least this, so it falls within the *one trust domain* property (CLAUDE.md, design §13):
  config isolation does not narrow it. **Settled** (decision 15): accepted, not a gap to close.
  What the account carries *besides* sessions is narrowed: its claude.ai connectors (MCP servers
  connected to the account — Notion, Drive and the like) would reach every workspace's agent, so
  the Feature switches them off in Claude Code's managed settings (Feature 2.2.0; design §11,
  *claude.ai connectors are off*). A repository that needs an MCP server declares it in its own
  `.mcp.json`. That is a guardrail, not containment: it keeps connectors out of the agent's tool
  list, the cheap route an injected prompt would take, but an agent with a shell holds the
  account's credential and can still call them — the connector API directly, a `claudeai-proxy`
  server named through `--mcp-config` or its user `mcpServers` (under any name, past the deny
  rule), a replaced self-updating binary, or `sudo` where the image grants it. Those sit inside
  this same one trust domain. The way to really keep the owner's connected data out of reach is a
  separate Anthropic account for Drydock with no connectors on it, which is the recommendation;
  the Claude app must then sign in to that account too, since Remote Control lists the sessions there.
- **The docker group and Drydock**, as today (§13.4).
- **A running workspace with host access approved.** It is host root, and the host holds every volume.
- **VS Code attach**: the accepted laptop risk (Spike 05 #5).
- **Docker's default bridge**, which passes traffic between containers unless `icc=false`. Whether
  `devcontainer up`'s containers sit on it is **unmeasured**.

**The web terminal.** Spike 11's owner run settles the renderer: prefer the **server-side renderer**,
which works under `internal/web.CSP` unchanged, and type in portrait. xterm.js works only with its
WebGL renderer; its DOM renderer is broken under the CSP. The rest:

- **Scope.** Every route is in the route table and is `session`-scoped only, never a token's.
- **Origin.** *Sign in*, *View* and every input are `Origin`-checked `POST`s. Output is an SSE `GET`
  that only attaches to a relay this auth session opened, and is `no-store`. A websocket upgrade is a
  `GET`, which the gate does not `Origin`-check, so none is used.
- **The stream.** It is a transient stream fed by the relay, not an event-log subscription. The
  overall design must say so.
- **Redaction.** Everything typed (the login code included) travels in `POST` bodies only. It is never
  logged, stored or made an event. Drydock keeps no output but the live screen: in stage 2 the
  scrollback is tmux's, inside the container; in stage 1, with no tmux, Drydock's renderer holds the
  screen and a bounded scrollback in memory until the terminal ends (*Stage 1, as decided*). The
  canary sweep gains a typed canary.
- **Framing and lifetime.** The terminal is a page of the UI, never framed. Relays are capped per
  workspace and per session, and close on sign-out; a workspace's close on its stop and delete too
  (the fleet-wide sign-in of stage 1 has no workspace: see S2). Opening one writes an audit event.

**The pane is not a trusted channel.** Any process in the container can `tmux send-keys` or
`capture-pane` into `drydock`. It can answer its own permission prompts or read the screen. No worse
than same-uid code editing `settings.json`, but not a boundary.

**What a stolen UI session gains.** Dropping the general shell narrows this only a little.
`claude` runs whatever commands the operator approves, so *View session* (or *Sign in*) is a shell
by another name. With that, a stolen session gets:

- **every stored secret**: it grants all of them to a running workspace (`all_repos` is one write), and
  restarts the session or asks the agent to print its environment. That breaks §13.5's write-only
  rationale (*"a stolen session cannot harvest what you have stored"*), and §13.4's and §13.5's session
  text must be rewritten when this is built;
- every repository's token, through each broker socket;
- every workspace's Claude credential;
- the host, through any workspace with host access approved.

The fair comparison is that the UI password becomes as strong as the Claude account, which already
has a shell in every workspace through the app.

## Operations

- **The volume.** One per workspace, named `<prefix>-claude-<ulid>` and labelled
  `<prefix>.claude-config=<id>`. §6 step 4 makes it with today's rules: the local driver, Drydock's uid
  as owner, network filesystems refused, because `mkdir` locks still run inside it. Rebuild keeps it.
  Reconciliation finds it by label and removes nothing. It holds the installer's `share/` and
  `state/` too, in `drydock-install/` (decision 11). **Delete logs out, then removes it** (decisions 2 and 13), reversing CLAUDE.md's
  *"Nothing in Drydock removes the volume"* for this volume alone.
- **The logout on delete** (decision 13). Before the volume goes, the delete runs
  `claude auth logout` with that workspace's own `CLAUDE_CONFIG_DIR`, best effort:
  - **Where.** If the workspace's container is running, by `docker exec` in it as the remote user,
    after the session is ended as *End session* ends it (which archives the app session cleanly);
    the exec runs the workspace's own `claude`, through the shim. Otherwise (stopped, paused or
    gone), once the delete has removed the container, in an `internal/ephemeral` helper of **a new
    kind, `logout`**, valued with the workspace id: CLAUDE.md's rule is that a new helper is a new
    kind, and none of the five is for this (`cleanup` is the clone's, `login` the shared sign-in's).
    It runs `claudeimage`'s image and **its own pinned `claude auth logout`** (a documented
    command), as Drydock's uid, with `--cap-drop ALL` and a read-only root, the workspace's volume
    at the workspaces' own path, and the environment given whole: `CLAUDE_CONFIG_DIR` pointing at
    the volume, nothing else. **Never the volume's binary**: the workspace's agent can rewrite it,
    and the helper is launched by Drydock on the host, so running it there would be a new place
    workspace-controlled code runs (it may not even run there: a musl build, or a link into a
    `$HOME` the helper does not have). **Contained, not clean**: it runs Drydock's binary, but over
    a config the agent writes (`settings.json`, its hooks, an `apiKeyHelper`), as S1's sign-in
    helper loads the shared config. If `auth logout` ran a hook, that code would run with no broker
    socket, no clone, no capabilities and a read-only root, reaching only the volume it is about to
    lose and the network: nothing a workspace cannot already reach. L1 checks that it runs none.
    No broker socket and no clone. `SweepAll` sweeps the kind at
    boot, and provision's helper sweep spares it while its workspace has a job in flight, as it
    spares `cleanup`. These are this design's choices (*Chosen by this design*), and the owner cleared
    building them on 2026-12-15, after [check L1](#stage-2s-first-pr-what-it-must-check)
    (inconclusive; L1h passed).
  - **Bounded** on the injected clock: the delete job's context, which shutdown cancels, *and*
    30 s, whichever ends first, and killed past it; the
    helper is removed by label on every exit path (`ephemeral`'s `End`).
  - **Never blocks the delete.** A failure or a timeout is recorded and the delete goes on to remove
    the volume. The record is the delete's own sub-step, `claude_logout`, a `workspace.action`
    event like every other delete sub-step (`workspace.step` is §6's provisioning steps), which
    ends `done` whatever the logout found, with Drydock's own sentence as its detail and its
    `outcome` — `ok`, `failed`, `timed_out`, or `none` when there was no volume to log out of — in
    the event's data: a sub-step that ends `failed` halts a delete and is what the card reads as
    *Delete stopped part-way*, which a logout must never cause. As for every step, the CLI's raw
    output never reaches the event. A logout cut off by the delete's own context (shutdown, a
    second delete) halts there like any sub-step, and the delete's retry runs it again. In a
    running container it runs right after `session_server` (End, which archives the app session)
    and before `containers`; otherwise after `broker_socket`, before `claude_volume`. The 30 s
    covers the helper image's `Ensure` too; the server builds that image at boot in this mode, so
    a delete does not wait on a first build, and one not built yet costs the logout, recorded
    `timed_out` or `failed`, never the delete.
  - **Never the shared volume.** The logout is given the workspace's volume by its label and name
    (`<prefix>.claude-config=<id>`, `<prefix>-claude-<ulid>`) and refuses anything else; a delete in
    the shared mode runs no logout at all, since the shared volume (`--claude-volume`) holds every workspace's
    login. CLAUDE.md's *nothing in Drydock removes the volume* stays true of it.
  - **Its effect on claude.ai is unmeasured, and the owner decided to build it anyway.** Spike 11
    counted 17 logins listed before the run's volumes went and 17 after, with no logout (2.10–2.11).
    [L1](#stage-2s-first-pr-what-it-must-check) (2026-12-15) counted 17, 17, 17 across a fresh
    sign-in and a logout: the control failed (the sign-in added nothing), so the page appears not to
    list one entry per login, and the count says nothing about the logout. **Decision, 2026-12-15 (the owner): keep decision 13
    and build it**, because the CLI reports a server-side logout, it deletes the local credential
    either way, L1h shows it ran none of the seeded hooks (`SessionStart`, `SessionEnd`) or the `apiKeyHelper`, it is bounded and never blocks a delete, and at
    worst it is a server-side no-op.
- **Sign-in state.** `claude auth status --json` (`loggedIn` and `orgId`) runs by `docker exec` in the workspace's container at
  each start, after each *Sign in* session ends, every six hours, and on *Check now*. Each check is one
  exec. The container could fake its own answer, which harms only its own card. A stopped workspace
  shows its last state, dated. There is no fleet banner and no fleet override (the frontend's §6.6, removed in stage 3). Each
  login lapses on its own schedule, with no advance warning (decision 6).
- **Observation.** One exec per running workspace, every 15 s, reads `tmux has-session -t drydock` and
  the wrapper's state and version file. The agent could forge the file, which harms only its own card.
  Nothing reads the pane's text.
- **The instance mode** is recorded at first run, like `LabelPrefix`, and a boot with a mismatched flag
  is refused. Switching either way is the same clean slate: every workspace is deleted, and a delete
  removes its clone, so **push first**. The recorded mode is then changed on the host by `drydock
  claude-mode`, a command like `drydock passwd` with one difference: it takes the instance lock, so it
  is refused while Drydock runs (`passwd` deliberately works on a running server). A server keeps
  the mode it booted in, in memory, so one still running after the change would go on creating
  workspaces in the old mode, which no count of workspaces taken before the write can prevent. The
  change is also refused while any workspace exists. There is no in-place switch in either
  direction.
- **Capacity.** There is nothing to count. The container cap stays Drydock's only knob.

**Invariants and design text this mode changes.** The mode is built; CLAUDE.md scopes the pin to
the shared mode, and the rest are rewritten when stage 3 retires the shared mode, until when each
still holds for the shared mode's workspaces:

- the pin and `DISABLE_AUTOUPDATER`, which this mode departs from deliberately (decision 11; CLAUDE.md
  now scopes the invariant to the shared mode);
- the `CLAUDE_ENV_FILE` constant line;
- the shared volume's rules, and *nothing removes the volume*;
- the `.claude.json` lock;
- the `remote-control` SIGTERM and `already served` rule;
- *two gates hang*, which now a human answers;
- blanked versus expired, and the fleet-wide fault message;
- *sessions are observed, not owned*: Drydock now starts the session, on the operator's press;
- *workspaces are one trust domain*;
- §13.5's write-only rationale.

## Considered and set aside

| Option | Why it was set aside |
|---|---|
| A general shell button | Decision 3 |
| A card link from `sessions/<pid>.json` | Decision 5 |
| A `SessionStart` hook writing the resume id, its `$PPID` check, and *started, not confirmed* | Decision 12 makes it a real alternative to "newest": a hook could report the current id on a `clear` or a resume. Set aside because a hook is config the Feature would seed (decision 8: no seeding), and hooks are agent-writable config, so the id it reports is the agent's to forge; *View session* covers hangs. If check 4 finds "newest" picks wrong, it comes back |
| A login-only relay helper, and Feature seeding of trust and onboarding | *Sign in* runs interactive `claude` (decisions 3, 8) |
| A per-workspace `claude_layout` column, and migration | Decisions 7, 8 |
| Spike 09's split layout (a shared credential through the undocumented `CLAUDE_SECURESTORAGE_CONFIG_DIR`) | One login, but a shared lock and an undocumented variable |
| #217's staged plan | Superseded, above |
| Dropping auto-update for the bump ritual, in this mode | Decision 11: updates are the mode's reason |
| Resuming by the stored uuid | Decision 12: it revives the conversation from before a `/clear` |
| Delete with no logout, or the operator revoking each login by hand | Decision 13 |
| `XDG_*` naming the volume, to restore the version locks | Decision 16: every command the session runs inherits it, so other tools would write into the claude volume |
| A separate "current version" record on the volume, for the shim to prefer after a rebuild | Decision 17: more complexity and hidden state, and it could break silently if the installer changes |
| Mounting the volume's `share/` and `state/` at the remote user's paths with Docker's volume subpaths, instead of links | The gap analysis (gap 1): unmeasured, and Drydock must know the remote user's `$HOME` at `up` |
| Logging out on delete only when the container is running, and skipping a stopped workspace | Cheaper (no new helper kind, no `claudeimage` kept), but a stopped workspace is likely a common case for a delete: work pushed, the workspace stopped, deleted later. The skip would leave exactly the listed login decision 13 removes, silently. Chosen by this design. (Its "if L1 shows a logout removes nothing listed, neither is built" is **superseded**: L1 was inconclusive, and the owner decided on 2026-12-15 to build the logout on delete, for both a running and a stopped workspace.) |

## Spike 11: what is still owed

Measured on Drydock's test stack where possible. **H** marks a step the owner runs; agents never
touch a real Claude login. **Items 2–10 are measured**: the account-free rows on 2026-12-14, the
owner's rows on 2026-12-15 (run `20261215T005913Z`, Claude Code `2.1.289`). The
[report](../spikes/11-phone-terminal.md#items-210-the-per-workspace-checks) has every row; in short:

1. **The phone terminal: done.** The owner is satisfied ([report](../spikes/11-phone-terminal.md)):
   prefer the server renderer, and type in portrait. Owed: a live conversation at phone width (R6).
2. **Several logins on one account: measured.** A new login did not revoke the others (a refresh
   forced in A after B's sign-in succeeded). Removing the volumes without a logout changed nothing
   listed at claude.ai; delete now logs out first (decision 13), with its effect on the list
   unmeasured. A's credential lists and opens B's app session, and **takes over** B's app session
   (*Security*; accepted, decision 15).
3. **Two configs, each running `--remote-control`, for an hour: measured.** Both refreshed inside
   the hour, ran throughout, and answered app turns at its start and end.
4. ***Sign in*: measured.** Plain `claude` on an empty volume asks the theme, the login and the
   trust in one pass (plus a *Claude can make mistakes* notice), and `auth status` then says
   `loggedIn: true` with an `orgId`. `--remote-control` then starts in 5–6 s **although
   `remoteDialogSeen` is false**, so in this mode the Feature need not write it (unlike the
   `remote-control` server's gate). `loggedIn` stays true past `refreshTokenExpiresAt`, and `orgId`
   is absent exactly where `--remote-control` would be ignored (no `oauthAccount`, or one without
   `organizationUuid`). Stage 1's two points were the owner's to check,
   [below](#the-owners-check-of-s1-and-s6): S1 (whether a folder's trust covers the folders under
   it) is measured, **yes**; S6 (what the check reports after a Console login) the owner skipped.
5. **`--session-id <uuid>` with `--remote-control "<name>"`: measured.** Accepted together; the local
   id is the uuid given and the app lists the session under its exact name. tmux 3.3a runs
   `new-session -- <argv>` without `sh -c`.
6. **Resume: measured.** After *End*, a SIGKILL, `docker restart` and a rebuild keeping the volume:
   the same app session, the conversation intact, every earlier transcript record kept in order. A
   session with no turn has a transcript and resumes. The crash budget parks on the fifth crash of an
   80 s stand-in. **`/clear` and app-started conversations break the fixed uuid**, so the wrapper
   resumes the newest conversation in the folder (decision 12).
7. **An update during a live session: measured.** The session carries on. The updater installs
   under `~/.local`, which `PATH` does not reach first and a rebuild discards, so **the version
   never moves** as the Feature installs it. Decision 11 moves the install onto the volume, behind
   the Feature's shim; 7.9, the week of a real deployment, is then the owner's check after the
   switch (P1).
8. **Secrets by environment: measured, and the precondition holds.** A Bash command sees the
   session's secrets with `CLAUDE_ENV_FILE` unset, and a broker outage fails the start with `69`
   before `claude` runs. The message was lost with the stand-in's tmux session, so the wrapper stays
   open on `69`, parked (decision 14).
9. **Sub-agent worktrees: measured.** `<clone>/.claude/worktrees/agent-<id>`, on a branch
   `worktree-agent-<id>`, which the `drydock/` push guard refuses until pushed as `drydock/…`. They
   survive *End* and a rebuild; a delete removes them with the clone.
10. **The laptop: measured.** `tmux attach` beside the phone: a resize redraws, and typing from both
    keeps each turn whole and in order.

The pid-namespace question is **moot**: each config belongs to one container, as on a laptop.

### Stage 2's first PR: what it must check

The owner decided the three gaps Spike 11's run left (decisions 11–13; not Spike 11b's three gaps, decisions 16–18). Each decision rests on something
no run has measured. Stage 2's first PR checks what can be checked before the mode is relied on, in
Spike 11b's harness, [`harness-11b-stage2-checks/`](../spikes/harness-11b-stage2-checks/) (a
sibling of `harness-11-per-workspace`, sharing its record, label and name guard; owner rows where a
login is needed), with their results in the
[Spike 11 report](../spikes/11-phone-terminal.md#stage-2s-pre-build-checks). What its offline run
found is [below the checks](#what-the-offline-run-found):

- **L1, first: does `claude auth logout` remove a login server-side?** An owner row, run before
  the `logout` helper kind is built, with **three counts** of the Claude Code logins claude.ai
  lists:
  1. before the sign-in;
  2. after signing in a throwaway volume (with the Feature's `claude`, as a workspace would);
  3. after `claude auth logout` on that volume, run **with `claudeimage`'s pinned build**, as the
     helper will run it against a volume a newer build may have written.

  The **+1 at the sign-in is the positive control**: without it, claude.ai does not list one entry
  per login, and L1 is inconclusive, not a "logout does nothing". With it, a count that does not
  drop at the logout is a logout that only deleted local files. ~~Decision 13 then goes back to the
  owner~~ **Superseded: the control failed (17, 17, 17), so the count proves nothing, and the
  owner decided on 2026-12-15 to build decision 13 anyway** (*Operations*). The same run seeds the
  throwaway config with a hook and an `apiKeyHelper` that each leave a marker, and checks that the
  logout left none; the control is the same config under `claude`, which must leave **each**
  marker: one it does not leave makes that marker's result inconclusive, not a pass. The control
  runs with the logout's own build and container flags, as `claude -p`, since the helper's
  container has no terminal (Spike 11b's harness; offline it leaves all three). A check rather
  than a cut-down config view: which files `auth logout` reads is itself
  undocumented, and a view would need a subpath mount per file; if the check finds it runs a hook,
  the view is built then. Its row is in the report now
  ([L1](../spikes/11-phone-terminal.md#the-logout-l1)).

  **Result (the owner's run `20261215T174553Z`, 2026-12-15).** **L1: inconclusive.** The counts
  were 17, 17, 17 and the +1 control failed: claude.ai > Settings > Account > *Where you're logged
  in* did not grow at a fresh sign-in. That is the observation; that the page appears not to list one
  entry per Claude Code login is inferred from it (one untested guess is that it lists per machine
  or device), so that page cannot serve as L1's measure. The owner's `owner` run repeated L1 and
  L1h first (run `20261215T175458Z`): 17, 17, 17 again, inconclusive, and L1h clean again. The logout printed *Successfully logged out from your Anthropic account.* and removed
  the credential file. A direct check, an option and not owed work: keep a copy of the credential
  in the scratch container, log out, then try the copy (a rejected refresh means a server-side
  revoke). **L1h: passed.** The logout ran no `SessionStart`, no `SessionEnd` and no `apiKeyHelper`;
  the control left each. **Decision (the owner, 2026-12-15): keep decision 13 and build it**, since
  the CLI reports a server-side logout, it deletes the local credential either way, L1h shows it
  ran none of the seeded hooks (`SessionStart`, `SessionEnd`) or the `apiKeyHelper`, it is bounded and never blocks a delete, and at worst it is a server-side
  no-op. L1 and L1h are done as stage 2 preconditions.

1. **The install's layout and the shim** (decision 11), offline where it can be:
   - whether the native installer honours a setting that names its directories (a Claude-specific
     one, or `XDG_DATA_HOME`/`XDG_STATE_HOME`/`XDG_BIN_HOME`), which would replace the links;
   - an update lands in `$CLAUDE_CONFIG_DIR/drydock-install/`, through the links, and survives a
     rebuild; the shim then runs it, by the rule *The updater* gives, and that rule picks the
     version the installer considers current;
   - under a remote user other than `vscode` (`node`, say), whose image already has content in
     `~/.local/bin` and keeps all of it, the links made under that user's `$HOME`;
   - the installer's locks, now persisted in `state/`: an update killed midway leaves no lock that
     stops a later update, after a restart and after a rebuild;
   - a version run by its `$HOME/.local/share/claude/versions/<version>` path, through the link,
     recognises its install and updates itself;
   - the shim's guards: run as `root`, or any uid that does not own the volume, it runs the pinned
     build and writes nothing on the volume; a second run counts its own link as its own; two
     first runs at once both succeed.
2. **A session started from the updated binary, and an update under a running one** (decision 11):
   the wrapper records the updated version and no fallback; `--remote-control` comes up, an app
   turn is answered, and a resume holds, across a rebuild that keeps the volume. Then `claude
   update` (or a downgrade then an update, if no newer release is out) beside a live session the
   shim started from the volume: the session keeps answering in the same process, and the next
   start records the new version.
3. **`--continue` with `--remote-control` reattaches the same app session** (decision 12), as
   `--resume <uuid>` did in 6.3–6.6 (Spike 06 #7 saw it once, on the shared layout, and Spike 06's
   H1 saw `--continue` print *No conversation found to continue*): after *End*, a SIGKILL,
   `docker restart` and a rebuild, and after a `/clear` and an app-started conversation, where it
   must reopen the newest conversation, not the stored uuid's. Also: a *New session* whose first
   `claude` crashes before its transcript exists starts the same new conversation on restart, not
   the previous one; and what `--session-id` does with an id already in use. If `--continue` does
   not reattach, the wrapper takes the newest transcript's id with `--resume` instead, and that is
   checked the same way.
4. **What "newest" picks beside other transcripts** (decision 12). Sub-agents, worktrees and any other
   `claude` run in the folder (a `claude -p` from the laptop's attached terminal, a hook) may write
   transcripts in the same project directory, and a newer one of those could become what a restart
   resumes: the risk is a restart reopening a sub-agent's or a one-off's conversation instead of the
   operator's. The check: a session that spawns a sub-agent in a worktree (as item 9), and a
   `claude -p` in the folder after it; then list the project directory, and see what `--continue`
   and the newest file each pick. If either picks wrong, the fix is decided then, before the mode
   ships.

   **Checks 2–4 signed in: done** (the owner's run `20261215T175458Z`, 2026-12-15). Check 2: a
   signed-in session ran `2.1.347` from the volume with Remote Control up and both a pane turn and
   an app turn answered; a resume across a rebuild held; `claude update` (2.1.345 to 2.1.347) beside
   the live session left it answering in the same process, and the next start recorded `2.1.347`.
   Check 3: **the resume rule is confirmed, and C3.8 is answered**: `--continue --remote-control`
   kept the same app session and the same local id, and the conversation was recalled, after End and
   Restart, a SIGKILL, `docker restart` and a rebuild (the debug log showed *Reattaching to persisted
   bridge session* with `restored_owner_match` each time); after `/clear` and a turn the restart
   opened the newest conversation, with the same app session; after a conversation the app started,
   the restart opened that one, still one app session; a New session whose claude died before its
   transcript existed restarted the new conversation with Remote Control up. The `--resume <newest>`
   fallback was **not needed**; it stays documented, unused. Check 4: a sub-agent's transcript sits
   under the session's own subdirectory, and a newer `claude -p` transcript was the newest file, yet
   `--continue` reopened the operator's conversation. Gaps 1–3 were then decided (decisions 16–18). The owner then measured S1 and skipped S6 ([below](#the-owners-check-of-s1-and-s6)).

#### What the offline run found

Run `20261215T051401Z` (2026-12-15), signed out, every account-free row: the
[report](../spikes/11-phone-terminal.md#what-the-offline-run-found) has each. In short, decisions
11 and 12 hold, with three gaps the owner has since decided (decisions 16–18):

- **Holds.** The auto-updater, run by the fallback, installs into the volume through the links
  within seconds; the shim then runs it, across a rebuild; `claude update` works through it; the
  guards (root, a uid that does not own the volume, an image's own directory, `EEXIST`) hold; a
  `node` user keeps its `~/.local`; an update beside a running session leaves it running and the
  next start records the new version; a killed install's leftovers block nothing. The resume rule
  holds: `--session-id` with an id in use fails loudly (exit 1), a crash before the transcript
  restarts the same new conversation, and `--continue` follows a `/clear`. `--continue` skipped a
  `claude -p` transcript that was the newest file (twice, signed out; C4.5 checks it signed in)
  and a worktree's, so it looks the better of the two rules; the fallback, the newest file, would
  pick a `-p` one-off. claudeimage's logout ran no seeded hook or
  `apiKeyHelper` (signed out; the control left each marker).
- **Gap 1, no version lock through the links.** The installer's settings are only
  `XDG_DATA_HOME`/`XDG_STATE_HOME`/`XDG_CACHE_HOME` (nothing narrower), and through the links the
  binary's own path resolves into the volume, so a running session takes no version lock (the same
  version takes two in the default layout and under `XDG_*`, C1.23–C1.24). The installer's cleanup
  keeps three versions and evicts by install order (C1.14–C1.15), never the launcher's current, so
  a session whose version has become the least recently installed has nothing keeping it. Linux
  keeps the running file, so nothing failed; the protection is lost. The options were:
  accept it (**chosen**, decision 16); mount the volume's `share/` and `state/` at the remote user's paths with Docker's
  volume subpaths instead of links (the binary then runs at its install path, as C1.24 shows for
  `XDG_*`; the mounts themselves unmeasured; Drydock must know the remote user's `$HOME` at `up`);
  or `XDG_*` naming the volume, which reaches every command (rejected: other tools would write into the volume).
- **Gap 2, the version rule after a rebuild.** The shim follows the installer's launcher while it
  exists; after a rebuild it runs the highest version, which is not the installer's current after
  a downgrade (or any install leaving a newer version beside the current). A fix within the
  design's choices: the shim keeps a copy of the launcher's target on the volume and prefers it (**not chosen**: decision 17 accepts the installer's default; the workaround it mentions, deleting the higher versions, is unmeasured and likely does not hold against the updater).
- **Gap 3, an interactive `claude` in the folder** (a VS Code terminal one-off) becomes what the
  next restart's `--continue` opens. Accepted (decision 18: it is "the most recent conversation in
  the folder"); check 4's sub-agent row has since been run (C4.5).

Implementation details the prototype decided, for the build: a version counts only as a non-empty
executable (the installer writes an empty placeholder before downloading); links are made with
`ln -sn`; the installer also stages downloads in `~/.cache/claude/staging`, which stays on the
container's filesystem.

**After the owner switches the mode** (they cannot come earlier: real use needs the switch, and the
switch is a clean slate):

- **P1, the version moves (7.9).** A week after the owner switches the mode: the card's version, or
  the wrapper's record, read once a day, should move with Anthropic's releases and never show *(the
  Feature's fallback)* after a workspace's first day. If it has not moved, the fallback is the bump
  ritual: the Feature's pinned version is bumped through it, so workspaces run a current build
  while the updater's failure is diagnosed as a bug and fixed forward.
- **P2, the logout's effect in use** (decision 13): the first real delete counts claude.ai's listed
  logins before and after. L1's failed control suggests the page does not list one entry per login, so a count may
  again show nothing: it is a look, not a gate.

### The owner's check of S1 and S6

Stage 1's two points were owner checks, recorded in the
[Spike 11 report's S1 and S6 rows](../spikes/11-phone-terminal.md#stage-1s-points-s1-and-s6).

- **S1, trust: measured by the owner, 2026-12-15**, on the real fleet (Drydock `v0.22.1`, Claude
  Code `2.1.289`, the shared mode), through the web terminal's *Sign in again*. The first run
  **asked to trust `/signin`**. The shared `.claude.json`'s trusted `projects` **did not include
  `/`** (the owner reported only that). Interactive `claude` in a new subfolder of a workspace
  clone, a trusted folder, **showed no trust prompt**, and the control, `claude` in `/tmp/s1-control`,
  **asked**. **So a folder's trust covers the folders under it**, measured with an interactive
  `claude`; a `--spawn worktree` or sub-agent worktree under the clone (`.claude/worktrees/…`) needs
  no trust record of its own. That follows from the subfolder rule and was **not** measured with a
  Remote Control-spawned worktree (Spike 10's H5 did, on the host: an interactive `claude` in a
  server-spawned worktree saw no trust menu; [row 8](../spikes/10-resume-rc-handoff.md)). The steps, for a re-measure: during the sign-in:
  whether the first run asked to trust `/signin`. Afterwards, in the shared `.claude.json`: which
  `projects` entries carry `hasTrustDialogAccepted: true` (only `/signin` is expected). Then,
  whether a folder's trust covers the folders under it: interactive `claude`, in a workspace's
  container, in a new subfolder of its clone (whose own trust the Feature writes), and whether it
  asks to trust the subfolder. **The positive control**, in the same container and the same
  sitting: `claude` in a fresh folder outside any trusted path (`/tmp/s1-control`) must ask. A
  subfolder that does not ask means nothing unless the control asked.
- **S6, a Console login: skipped by the owner (2026-12-15); not owed.** The *Sign in* page's
  Console-login sentence stays unmeasured. It was never to run on the real fleet. A Console (API key) login can
  replace the shared `oauthAccount`, may leave an API key in the shared `.claude.json` that a later
  subscription sign-in does not clear, and mints a key in the Console. So it runs only on a
  **throwaway second Drydock instance**, with its own `--db`, `--label-prefix`, `--claude-volume`,
  `--workspace-root`, `--broker-dir` and sockets, so the real credential is never touched:
  1. Start the second instance with those flags (a test run, as CLAUDE.md's label-prefix rule
     means it), and sign in to its UI.
  2. *Sign in*, and choose the Anthropic Console (API key) login.
  3. Record what its identity check reports (*absent*, or the state before), and whether the
     terminal page shows S6's sentence.
  4. Tear down: stop the instance; remove its `--claude-volume` volume, its database and its
     directories (only that instance's, named by its own flags); and **revoke the API key the
     login minted**, in the Anthropic Console.

  The steps above are for anyone who wants S6 measured later.

  **If a Console login is ever done on the real fleet anyway**, recover before anything else:
  1. *Sign in* again, choosing the Claude subscription.
  2. Check `claude auth status --json` on the shared volume reads `authMethod: claude.ai` with an
     `orgId`. **Where**: on the Drydock host, never in a workspace's container, in a one-off
     container of Drydock's own Claude image (`docker image ls drydock-claude` names it) with the
     shared volume mounted as the login helper mounts it:
     `docker run --rm -it --user <drydock's uid>:<gid> --mount
     type=volume,source=<--claude-volume>,target=/home/vscode/.claude --env
     CLAUDE_CONFIG_DIR=/home/vscode/.claude --env HOME=/tmp --env DISABLE_AUTOUPDATER=1
     --entrypoint claude <that image> auth status --json`. The logout below is the same command
     with `auth logout`. **If it still shows the API key**, the owner, and only the owner, by hand:
     - **This signs out every workspace.** Run `claude auth logout` against the shared volume
       (`--claude-volume`). This is the one owner-run exception to the shared volume's rules:
       Drydock never runs it, and no agent does. CLAUDE.md's rules for that volume stand for
       everything else.
     - *Sign in* again with the subscription, from a clean slate.
     - Check `auth status --json` again. If it still is not `authMethod: claude.ai` with an
       `orgId`, **stop and escalate**: open an issue with what `auth status` reports (its
       `loggedIn`, `authMethod` and whether `orgId` is present, nothing else), and leave the
       fleet as it is.
  3. Restart one workspace's session server and see it start.
  4. Revoke the minted key in the Anthropic Console.

## A staged path

1. **The relay** (built), with the server-side renderer: *Sign in* and *View session*, the `POST` and SSE
   routes, and the redaction canary.
2. **The mode** (built), behind the instance switch, refused while any workspace exists. Its first PR runs
   the [checks above](#stage-2s-first-pr-what-it-must-check); a check that fails goes back to the
   owner before the mode is relied on. It brings:
   - the per-workspace volume, holding the config and the installer's `share/` and `state/`, logged
     out of and then removed on delete, with the `logout` helper kind (decision 13, kept by the
     owner after L1 read inconclusive);
   - the Feature's wrapper and tmux, with `CLAUDE_ENV_FILE` and `DISABLE_AUTOUPDATER` gone, and its
     `claude` shim, which runs the volume's install and keeps the pinned build as the first boot's
     fallback (decision 11);
   - *New*, *End* and *Restart session*, with `claude_session_id` until the conversation's transcript
     exists and the newest conversation in the folder after that (decision 12);
   - the wrapper's loop, consecutive-crash budget and state file, staying open, `parked`, on a
     broker outage's `69` (decision 14);
   - the `auth status` gate on `loggedIn` and `orgId`;
   - the card's version, marked when it is the Feature's fallback, and *Restart to apply secret
     changes*;
   - the instance mode, recorded at first run.
3. **Retire the shared mode** once the owner has switched. That removes the server supervisor,
   `internal/login`, the classifiers but `auth status`, the corpus, the identity watch's helpers and
   the bump ritual as it stands, and rewrites §7–§8, §10.3, §11, §13 and CLAUDE.md's invariants.
   `claudeimage` stays for the `logout` helper, and the ritual shrinks to a bump of the Feature's
   fallback version, which re-runs harness 7.x on the installer's paths (*The updater*). **Built**,
   released as v0.27.0. [*Stage 3, as planned*](#stage-3-as-planned) holds the inventory, the
   upgrade rule and the PR sequence it followed.

Spike 11's items 2–8 come before stage 2 ships, and **every scripted row of them is measured**
(2026-12-15). Item 4's S1 and S6, stage 1's points, were the [owner's
check](#the-owners-check-of-s1-and-s6): S1 measured, S6 skipped. Not measured: 7.9, a week of a real deployment, not scripted, now the
owner's check a week after the switch (P1); and 9.6 (a delete removes the
worktrees with the clone, by design). Item 8 is the replacement for the `CLAUDE_ENV_FILE`
invariants, so it is a precondition: a broker outage must fail the start with `69`. **Confirmed**
with Claude Code (Spike 11, 8.5–8.6): a Bash command in the session sees its secrets with
`CLAUDE_ENV_FILE` unset, and an outage ends the start with `69` before `claude` runs. The owner's
decisions on what the run left open are made (decisions 11–15). L1 and L1h are done (inconclusive and passed; decision 13 kept), and so are checks 2–4 signed in (the resume rule confirmed). The three gaps are
decided (decisions 16–18). Everything is measured or decided, S6 aside (skipped by the owner). The last piece before stage 2 shipped,
the wrapper built to stay open on `69` so the outage's message stays in the pane, is built, and so
is stage 2.

## Stage 1, as decided

The staged path leaves several choices to whoever builds stage 1. Each is decided here by the design's
own principles, and stage 1 is built under **today's shared layout**: one `CLAUDE_CONFIG_DIR` volume,
one login for every workspace, the `remote-control` server per workspace. The mode is stage 2's.

| # | Open choice | Decided | Why |
|---|---|---|---|
| S1 | Where *Sign in* runs under the shared layout | **In a short-lived helper container on the shared volume**: today's login helper (`ephemeral.Login`, Drydock's uid, `--cap-drop ALL`, a read-only root, the volume at the workspaces' own path, the environment given whole), running plain interactive `claude` instead of `claude auth login --claudeai`, **in an empty folder of its own, `/signin`, a tmpfs mounted there and owned by Drydock's uid (a tmpfs is root's otherwise, measured)**, never the image's working directory | Under the shared layout the login is fleet-wide, and the first sign-in comes before any workspace exists. A workspace's container has no tmux until stage 2, and a helper gets exactly the environment it is given, so none of the variables that disable Remote Control can reach it. Stage 2 moves *Sign in* into the workspace's own container, on its own volume. **The folder:** an interactive first run may ask to trust its folder (it did, in `/signin`: S1, measured) and writes the answer into the shared `.claude.json`. Answered in `/`, that record would cover every workspace path, since a folder's trust covers the folders under it (S1, measured interactively), so the sign-in leaves one trust record, for `/signin`, which is no workspace's ancestor. **Two differences from `auth login --claudeai`, accepted:** plain `claude` loads the shared config's hooks, MCP servers and plugins, which any workspace can write, so the helper is a new place that code runs — contained: no broker socket, no clone, no capabilities, a read-only root, and nothing the helper can reach that a workspace cannot already; and without `--claudeai` the first-run menu also offers an Anthropic Console (API key) login, which Remote Control cannot use (S6) |
| S2 | What keeps the flow alive while the phone sleeps | **Drydock's own PTY**, which outlives every viewer. The program ends when it exits (`/exit`), when *End* is pressed, when the auth session that opened it signs out, after 15 minutes with nothing typed and no resize (watching is not activity), or at shutdown. **Any signed-in device may *End* it**; only the device that opened it sees or types into it | Without tmux, the process on Drydock's terminal is the session. A phone that sleeps re-attaches to the same process, as tmux would let it. The sign-in is one per fleet, so one left open on a phone in a pocket would otherwise hold every other device's *Sign in* for up to 15 minutes; Drydock has one operator, so ending it from the laptop is theirs to do |
| S3 | What *View session* is in stage 1 | **Re-attaching to a running terminal** — *Sign in* pressed again, or the page reloaded, opens the stream onto the same process. The per-workspace `drydock` session has nothing to attach to until stage 2 | Under the shared layout the workspace runs a `remote-control` server, not a conversation, and nothing is ever typed at its gates (§8). So stage 1 ships the relay's attach on the sign-in terminal. Stage 2 adds a second kind, `docker exec -it` into the container running `tmux attach -t drydock`, on the same routes. **For the owner**: this narrows stage 1's *View session* to the sign-in terminal |
| S4 | How output and input are routed | **One relay in Drydock's process** (`internal/terminal`, a `life.Group` under `Serve`). Rendered frames go out as an SSE `GET`; every input is an `Origin`-checked `POST`. The routes are below | No second process or socket. The stream reads frames from the relay itself, never the event log, so `TestOnlySSESubscribes` stays true |
| S5 | Whether `vt.go` moves | **It moves to `internal/terminal` as `Screen`**, and the Spike 11 harness imports it | One emulator. The harness's cross-check against xterm.js (A5) then runs against the emulator Drydock ships, as the harness already imports `web.CSP` so its policy cannot drift |
| S6 | What follows a *Sign in* | **A check of the volume** (the identity watch's *Check now*), not the handshake's `LoggedIn(at)`. **A Console (API key) login** very likely leaves no claude.ai credential on the volume, so the check reports what it found before, most likely *absent* (unmeasured: S6, skipped by the owner). The terminal page then says so in its own words when a sign-in ends with no live login: *"The sign-in ended without a Claude account login. Sign in again and choose your Claude subscription: Remote Control cannot use an Anthropic Console API key."* — not the first-run sentence alone | Drydock cannot tell from a human-read screen whether a login happened. The watch already dates a login by its first live verdict after none, and a check that finds one wakes every workspace waiting on a sign-in, as today |
| S7 | Today's code-paste handshake | **Retired**: once the UI's *Sign in* landed, the handshake's screen went, and then its server half — `ClassifyLogin`, the code's shape check, the `/api/auth/claude/login…` routes, `auth.login` and the login manager. The container stays (`internal/login`), running plain `claude` | Each step stayed shippable: the handshake kept working until its replacement did |

**The relay** (`internal/terminal`). A relay belongs to the auth session that opened it. Any other
session gets the answer an unknown id gets when it watches, types or resizes, but may *End* it (S2); no
token reaches a relay at all. An id is not a secret: `terminal.opened` carries it to every session's
stream, and the owner check is the guard. One relay per key: the fleet-wide sign-in
is one key, and stage 2's per-workspace session will be one key per workspace. Each auth session holds
at most two relays. Every end kills the local process, removes what the launcher made (by label, on the
injected clock), wipes the screen, and only then announces `terminal.ended`. What is typed is written
to the PTY and zeroed, never logged, stored, put in an error or made an event. Drydock keeps no output
but the live screen and its bounded scrollback, in memory, wiped at the end. `terminal.opened` and
`terminal.ended` are session-scoped events carrying the relay's id, kind, state, reason, exit status
and times, never its owner or a byte of the stream. *Opening one writes an audit event*, as *Security*
asks.

**The routes** (all `session`-scoped, so no token reaches them, and all in the route table, so every
meta-test covers them):

| Route | What it does |
|---|---|
| `GET /api/terminals` | Every open relay, each `mine` when this session opened it |
| `POST /api/terminals` | Opens a relay, `{"kind": "signin", "cols", "rows"}`. `202 {terminal_id}`, after `terminal.opened` is written. An open relay of that kind is `409 in_progress` carrying its id: the page re-attaches to its own, and offers *End* on another device's |
| `GET /api/terminals/{tid}/screen` | The rendered frames, as SSE: the relay's frames, at most about 15 a second, the scrollback only when it changed, and a last frame at the end. `Cache-Control: no-store`. The opener's session only |
| `POST /api/terminals/{tid}/input` | `?type=line` or `?type=text` with the raw UTF-8 text as the body, or `?key=<name>` with none. The text never enters a URL or a JSON string, so nothing that cannot be zeroed holds it |
| `POST /api/terminals/{tid}/resize` | `{"cols", "rows"}` |
| `DELETE /api/terminals/{tid}` | *End*: kills the program. Any session's |

A sign-out ends that session's relays, and *Sign out everywhere* ends every relay. A running relay re-checks its owner's session every 30 s, whether or not a screen is open, so a session ended some way the sign-out route never sees (`drydock passwd`, an expiry) ends its relays within half a minute, and the sign-in it held is free again.

Built so far: the relay (`internal/terminal`); the routes and server wiring (`api.TerminalRoutes`, `login.SignInLauncher`, the sign-out hook and the check after a sign-in); and the UI (frontend §6.2a), which replaces the code-paste handshake's screen. `GET /api/terminals` lists the open terminals, each `mine` or not, so the page offers View on its own and End on another device's. The handshake's server half is retired too (S7): stage 1 is complete.

## Stage 3, as planned

The owner switched to `--claude-mode per-workspace` and decided to retire the shared mode. This
section is the plan: what goes, what stays, what the upgrade does to a database, and the PRs in
order. The inventory was taken from the code (grep, not memory) as of v0.26.1, the last release
with the shared mode. Each row is marked *remove*, *keep* or *rewrite*, with the reason. The owner's
decisions are listed in [*Decided*](#decided); the rest of the section follows from them.

### Kept although it looks shared-only

Read these first. Each one is used by the per-workspace mode, so deleting it along with "the shared
mode" would break production.

| What | Why it stays |
|---|---|
| `instance.claude_mode`, `store.RecordedClaudeMode`, `drydock claude-mode --db <path>` with no argument | The refusal reads the recorded mode from the unmigrated file, and the installer's `plan_claude_mode` asks the new binary for it, read-only, before it replaces anything. The column stays with only `per-workspace` legal ([*The schema*](#the-schema-drop-the-tables)); `RecordedClaudeMode` keeps its pre-migration-10 branch (an `instance` row and no column is `shared`). `drydock claude-mode` loses its setter. |
| `--identity-interval` (`config.IdentityInterval`) | Despite its name, it drives `wsclaude.Checker`'s six-hourly sweep (`internal/server`). Keep it and reword its help. |
| `identity.DefaultBuildTimeout` | The boot warm of the `logout` image uses it. Move it to `internal/claudeimage` before `internal/identity` goes. |
| `internal/claudeimage`, `--claude-base-image`, `classify.ClaudeCodeVersion` | They are the `logout` helper's image, the Feature's fallback pin and harness-11b's image. `ClaudeCodeVersion` moves out of the code that is retired, and its importers follow it, `test/extension/stack/fakes_test.go` (the stand-in's `claude --version`) among them. |
| `classify.ClassifySignIn`, `classify.ClassifyContainer`, `classify.FixtureRoot`, `test/fixtures/authstatus/`, `test/fixtures/devcontainer/` | `ClassifySignIn` is the `auth status` gate. `ClassifyContainer` parses `devcontainer up`'s JSON and has nothing to do with Claude. |
| The provisioner hooks `StartSupervisor`, `StopSupervisor` and `ResumeSupervisors` | In this mode, `StartSupervisor` is the sign-in check at start. `StopSupervisor` closes the terminals and ends the session on a stop. Boot's first sign-in checks are `ResumeSupervisors`'s. **Rename them; do not delete them.** |
| `provision.PausedAtBoot` and `ReopenSockets` | The broker socket exists in both modes, and a container paused at boot still gets no socket. |
| The step and sub-step wire name `session_server` | Both modes emit it, and the web and the extension key on it. Keep the name and reword only the labels ("starting the session server" becomes "starting Claude Code"). |
| `internal/pty`, `claudetest`'s PTY replay, and the `login-*` and `serve` transcripts | `internal/terminal`'s `Screen` tests replay them (`FixtureServe`, `FixtureLoginPrompt80`), and so does `harness-11-phone-terminal`, which is in the Go module. They become frozen rendering fixtures: bytes for a VT subset, not claims about today's Claude Code. A bump never re-records them. |
| Broker `GET-SECRETS`, `drydock-secrets export`, the `\|\| echo exit 69` line and its invariant | `drydock-session` runs that same line before each start of `claude`. |
| Broker `GET-CLAUDE` and `SIGNIN-ENDED` | These verbs are the per-workspace mode. Only their `Claude == nil` branch (`shared_mode`) goes. |
| `ephemeral.Kind`s `identity` and `login` | They stay as **sweep-only retired kinds**. A host that switched from the shared mode can still hold a killed helper with one of these labels, and only `SweepAll` removes it. Nothing creates them. |
| `drydock-preflight`'s network-filesystem check, and step 4's local-driver refusal | Claude Code's `mkdir` locks run on each workspace's own volume too. Reword the reason and keep the check. |
| The shim's and the wrapper's `unset DISABLE_AUTOUPDATER CLAUDE_ENV_FILE` | Once Feature 2 stops setting them, they do nothing. They still guard against an image, or a `:1` Feature, that does set them. |
| `CLAUDE_MODE=per-workspace` in the Feature's `feature.env` | `checkFeatureEnv` (provision step 7) reads a missing key as `shared` and refuses the container. Feature 2 keeps writing it. |

### Inventory

**Server (Go).**

| What | Verdict | Why |
|---|---|---|
| `internal/supervisor` | remove | It owns the shared mode's `claude remote-control`. Only `internal/server` imports it. |
| `internal/identity` | remove | It is the shared credential's expiry watch, imported by `internal/server`, `internal/supervisor` and `api/claude_routes.go`, and by one test outside them: `internal/api/wsclaude_routes_test.go`'s `stubWatch` returns `identity.View`, and goes with `ClaudeRoutes.Watch`. Move `DefaultBuildTimeout` first. Removing it moots #238. |
| `internal/login` | remove | It is the shared volume's *Sign in* helper. Only `internal/server` imports it, and `wsclaude.SignInLauncher` replaces it. |
| `classify.ClassifyRefusal`, `ClassifyDiscovery`, `ClassifyIdentity(Within)`, `ExpiringWindow` | remove | They are the supervisor's and the watch's scrapes. |
| `internal/claudetest`, `fakeclaude` | rewrite | Narrow them to the replays the terminal tests use. The `remote-control` scenarios (refusals, hangs, env-status, crash) go. |
| `api`: `GET /api/auth/claude`, `POST /api/auth/claude/check`, `POST /api/workspaces/{id}/supervisor`, `GET /api/workspaces/{id}/logs` | remove | They are the identity read and check, the server restart and the server's log ring. None of them is in `extension/contract.json`. |
| `api.TerminalRoutes.PerWorkspace`, `api.ClaudeRoutes`' mode flag | rewrite | Drop the flags. The fleet sign-in (a terminal with no `workspace_id`) is refused. |
| `claude_mode` in `GET /api/meta` (`token_routes.go`'s `ClaudeMode`) | remove | Decision 4. A released extension reads the missing field as `null` and falls back to `w.claude !== null` (`live.ts`, `hub.ts`, read from v0.26.1's code), which every workspace has after its first sign-in check, at start. Until that check lands, such an extension shows plain *Running* and answers a Claude command with `MODE_UNKNOWN`. Nothing breaks; the upgrade list recommends the v0.27.0 `.vsix`. |
| Error codes `claude_per_workspace` and `claude_shared` | remove | They only answered the mode question the routes above asked. |
| Event kinds `supervisor.state`, `session.status`, `auth.identity`, `auth.identity_check_failed`, `auth.identity_checked` | remove | `TestKindRegistry` fails on a constant nothing emits, so the constants go with their emitters. Old rows stay in a switched install's append-only log. A token's stream drops a kind it does not know (`Scopes` fails closed), and the UI must ignore one (see PR 1). |
| `workspace.View`'s `supervisor`, `session`, `environment_id`, and the `rc_session` reads | remove | They are the shared server's state and its observed sessions. The per-workspace card reads `claude`. |
| `workspace.Store.Remove`'s `DELETE FROM supervisor` (`workspace.go`) | remove | The table goes. |
| `secrets`' `needs_supervisor_restart` (`StaleNeedsSupervisorRestart`) | remove | It is filled only while a supervisor runs. The per-workspace counterpart is `secrets_changed`. |
| `broker`'s `ReasonSharedMode` branch | remove | `Claude` is never nil. |
| `provision`: step 4's shared volume (`EnsureClaudeVolume`), `RestartSupervisor`, `ResumeAwaitingLogin` and the owed-resume machinery, `SupervisorsAwaitingLogin` | remove | A server waiting on a login exists only in the shared mode. Keep step 4's per-workspace branch (`EnsureWorkspaceClaudeVolume`). |
| `provision`'s `ClaudeVolume` and `PerWorkspaceClaude` fields | remove | There is one mode. |
| `provision`'s hooks `ForgetSupervisor`, `ParkSupervisor`, `SupervisorRestart`, `SupervisorsAwaitingLogin`, `SupervisorResume` | remove | `ForgetSupervisor` is wired unconditionally (`server.go`, to `Supervisor.Forget`) and called by delete (`lifecycle.go`); it is harmless in this mode and goes with the supervisor. The other four are nil in the per-workspace mode: `SupervisorRestart` backs the removed restart route, and the last two are `ResumeAwaitingLogin`'s. |
| `ResumeSupervisors`' legacy-broker-mount branch (`LegacyBrokerMount`, `ParkStaleBrokerMount`, `LegacyMountSentence` there) and its paused-container park | remove, with the rename | Both are gated on `ParkSupervisor != nil`, so in this mode the paused branch only logs and the legacy-mount branch never runs. A per-workspace container cannot predate the legacy-mount fix, since the switch deleted every workspace. The renamed boot hook keeps skipping a paused container (no socket, no check), which `PausedAtBoot` already gives it. Start's step-7 check (`steps.go`'s `errLegacyMount`) is outside this plan and stays. |
| `config`: `ClaudeMode` (`ParseClaudeMode`, `ClaudeShared`, `ClaudeMode.Set`, `Validate`'s mode check, `claudemode_test.go`), `ClaudeVolume`, `IdentityExpiringWindow`, `IdentityCheckTimeout`, and the flags `--claude-mode`, `--claude-volume`, `--identity-expiring-window`, `--identity-check-timeout` | remove, in PR 3 | Decision 4. There is one mode, and only the watch and the shared volume read the rest. `serve` names an unknown flag, so a unit still passing one fails loudly; the installer's own unit stops passing `--claude-mode` (see [*The installer*](#the-installer)). `ClaimInstance` records `per-workspace` with no argument. |
| `config.Default()`'s `ClaudeMode`, and the boundaries: `serve`'s flag, `drydock claude-mode <mode>`, serve's read-only check | rewrite, in PR 2 | The default becomes `per-workspace`, and each boundary refuses `shared` with the sentences below, until PR 3 removes the flag and the setter. `config.Validate`, `ParseClaudeMode`, `ClaudeMode.Set` and `store.ClaimInstance` still accept `shared` between the two PRs, so the package tests that build a shared config keep compiling and passing against code that is still there. |
| `store`: migration 13 and the migration belt | add, in PR 3 | Decision 3. See [*The schema*](#the-schema-drop-the-tables). |
| Store tables `supervisor`, `rc_session`, `claude_identity`, and the column `workspace.environment_id` | remove, in PR 3 | Dropped by migration 13, with every reader. The golden snapshot (`testdata/schema.golden`) changes in the same PR. |
| `container`'s shared-volume helpers | remove | The volume-owner helper itself stays, since `EnsureWorkspaceClaudeVolume` uses it. |
| `server.go`'s wiring of all of the above | rewrite | That is the supervisor, the watch, `login.SignInLauncher`, `Supervisor.Redact`/`Logs`/`RunIn`, the `OnChange` chain, `Identity.Trigger` after a sign-in, and the `if SignIns == nil` start. |

**The Feature (`feature/`).**

| What | Verdict | Why |
|---|---|---|
| The `claudeMode` option | remove | Removing an option is a breaking Feature change, so this is Feature **2.0.0**, which PR 4 writes into `devcontainer-feature.json` itself: `feature-publish.yml` only publishes the version it finds there. Publishing `2.0.0` adds `:2` and leaves `:1`, so v0.26.1 keeps the `:1` it knows. |
| `containerEnv`'s `DISABLE_AUTOUPDATER` and `CLAUDE_ENV_FILE` | remove | Only the shared mode wants them, and the shim and wrapper unset them anyway. |
| `etc/claude-env.sh` (the `CLAUDE_ENV_FILE` prelude) | remove | The wrapper runs the same line, per session. |
| `bin/drydock-claude-config` and its `postCreateCommand` | remove | It seeds `remoteDialogSeen` and the trust record into the shared volume. In this mode it already exits 0 (decision 8: no seeding). |
| install.sh's mode branch | rewrite | Always install the shim, `drydock-session`, tmux, the `drydock` command and the reminder. |
| `claudeCodeVersion`, install.sh's `CLAUDE_PIN` and checksums | keep | They are the first boot's fallback (decision 11). |
| `bin/drydock-preflight`, `drydock-probe`, `drydock-broker` | rewrite | Reword "the shared credential volume". `drydock-probe` records the workspace folder unconditionally. |
| `README.md`; `test/drydock/scenarios.json`, `_common.sh`, `per-workspace.sh`; `drydock_test.go`, `perworkspace_test.go`; `prepare-test-volumes.sh`; `expect-fail/` | rewrite | Drop the checks for the prelude, the seeding, the lock merge and `shared_mode`. Scenarios run without the option, and volumes are prepared per workspace. |

**The UI (`web/`) and the extension (`extension/`).**

| What | Verdict | Why |
|---|---|---|
| `stores/identity.ts` and its registry entry | remove | It is the shared identity. **It is also how the app learns the mode today**: `perWorkspace` turns true only on `/api/auth/claude`'s `409 claude_per_workspace`, so the UI must stop depending on it **before** the route goes. |
| `FleetBanner.vue`'s identity half and its `identity.load()` | rewrite | The secrets-undeliverable banner stays. |
| `lib/identity.ts`, `WorkspaceIdentityNote.vue`, `SignInTerminal.vue`, `LogsView.vue` and `/ws/:id/logs` | remove | They are the fleet override (frontend §6.6), Settings' sign-in and the server log. |
| `SettingsView.vue`'s *Claude identity*, *Check now* and sign-in | remove | Removing them moots #256, which this PR closes. |
| `lib/workspaceCard.ts`'s supervisor half, its fault tables and `FleetLogin`, and the actions `start_session`, `restart_session`, `open` | remove | `cardStatus` and `rowAction` lose their `fleet` and `perWorkspace` parameters. **Today, a caller that leaves out `perWorkspace` reads `supervisor: null` as "container up, no session"** (`stoppable()`, `rowAction`'s default). |
| `TerminalView.vue`'s `workspaceId === null` path; `terminals.ts`'s `signIn` and `openSignIn` | remove | They are the fleet sign-in. `forWorkspace` and `openForWorkspace` stay. |
| `secrets/SaveResult.vue`'s "Needs a session server restart" | remove | It goes with the server field. |
| `WorkspaceView.vue`'s environment, sessions seen, restarts, log link, and Stop's session count | rewrite | Per-workspace has no capacity count. The Stop confirmation names the session instead. |
| Reducer: `supervisor`, `session`, `identity` and their events | remove | It must **ignore an unknown kind**, since a switched install replays old rows. A test holds that. |
| `settle.ts`'s `supervisor` job and identity settlers | remove | `OVER.session` stays: `claudeCheckOverIn` uses it. |
| `mocks/backend.ts`, `mocks/browser.ts` | rewrite | Today they are entirely the shared mode, and they lack the `…/claude/check` and `…/session` routes. |
| Specs for identity, supervisor, session card and sign-in | remove or rewrite | They follow the source above. |
| Extension `claude.ts` (`SHARED`, `MODE_UNKNOWN`, `drydock.claudeShared`, `claudeKnown`), `live.ts`'s and `handshake.ts`'s reads of `meta.claude_mode`, and `package.json`'s `when` clauses | rewrite | The extension always runs the per-workspace mode, and reads no mode from the server. |
| Extension `hub.ts`, `flows.ts`, `tree.ts`, `adapter/extension.ts`, their specs, `test/fakeDrydock.ts`, `test/client/client.spec.ts` | rewrite | Drop the `perWorkspace` parameters. The client tier stops expecting `409 claude_shared` and runs its server in the per-workspace mode. |
| `extension/contract.json`'s `supervisor.state` and `session.status` | remove, with no `api` bump | Its routes all stay. A released extension talking to a per-workspace server never received either kind, and its `reducer.ts` already treats `supervisor` as optional, so nothing it relies on changes. A bump would instead put every released extension in `server_newer` through `skew()`. The contract's `$comment` says "an `api` bump … or the route or kind is kept"; PR 1 rewords it to allow removing a kind that the server's only mode never emits. |
| `docs/design/frontend/`: §1, §3, §4.1–§4.5, §5, §6.1, §6.2, §6.2a, §6.4, §6.6, §9–§11, §13.2; diagrams `03-card-states`, `04-handshake-loop`, `06-fleet-override` | rewrite or remove | §6.6 and `06-fleet-override` go. A fault with one cause still gets one message, but now a workspace's sign-in has only one card. |
| `prototype/prototype.html` | rewrite | Its fleet banner, *Sign in to Claude*, *Restart session server* and *Open in Claude* go. |

**Tests, fixtures and CI.**

| What | Verdict | Why |
|---|---|---|
| `test/container`: `identity_test.go`, `identityhang_test.go`, `supervisor_test.go`, `signin_test.go` | remove | Their packages go. |
| `test/container`: `paused`, `volumeowner`, `provision`, `lifecycle`, `cleanup`, `broker`, `reconcile`, `sweep`, `perworkspace` | rewrite | Use per-workspace volumes. Delete the "two workspaces share a volume" and "no shared volume" assertions. |
| `test/browser/signin.spec.ts` | remove | It tests the fleet sign-in. Port its CSP and redaction checks to the card's *Sign in* where `claudemode.spec.ts` lacks them. |
| `test/browser`: `claudemode.spec.ts`, `harness.ts` (`claudeMode`, `setClaudeMode`, `--claude-volume`, the stand-in's `auth login` branch), README | rewrite | There is no switch left to make. |
| `test/install`: `scenario.sh`'s "Claude Code mode" section, `run.sh`'s `claude-mode` stub, `live-scenario.sh` | rewrite | See [*`test/install`*](#test-install). |
| `test/fixtures/transcripts/claude-2.1.289` | rewrite | Keep the transcripts the terminal tests replay, as frozen fixtures. Remove the rest, and the empty `claude-2.1.246`. |
| `test/fixtures/credentials/` | remove | Only the watch reads it. `internal/server/terminal_test.go`, which borrows `ok.json` and `Identity.Source`, is rewritten against `wsclaude`'s launcher. |
| `record.sh`'s modes `login`, `discovery`, `refusals`, `hangs`, `credentials` | remove | `identity` becomes `authstatus` and records `authstatus/` alone. `devcontainer`, `readconfig`, `dockerargv` and `lockfile` stay. |
| `classify/version_test.go` | rewrite | Drop the `DISABLE_AUTOUPDATER` assertion. Keep "the Feature's default and install.sh's pin are `ClaudeCodeVersion`". Point the CLAUDE.md check at the new ritual's sentence. |
| `test/docs`' schema check | keep | It needs §4 to name every table in the golden snapshot. After migration 13 the snapshot has three fewer, and §4 drops them in the same PR (PR 3). |
| `.github/actions/go-suite`, `ci.yml` | rewrite (comments) | No `DRYDOCK_REQUIRE_*` is shared-only, and tmux stays. Reword the comments about "each scenario's shared volume" and "the competing credential volume". |
| `stress.yml` | rewrite | Its package list names `supervisor`, `identity` and `login`. Drop each one as it goes. |

**Spikes, deploy docs and CLAUDE.md.**

| What | Verdict | Why |
|---|---|---|
| Spike harnesses `00`–`03`, `08`, `09` and their reports | keep, as history | Nothing runs them once §11.1 stops naming them. Each report gets one line: *the shared mode this measured is retired*. |
| `harness-11-per-workspace`, `harness-11b-stage2-checks`, `harness-11-phone-terminal` | keep | They are in the Go module, `go test ./...` runs their tests, and the new ritual runs the first two. |
| `deploy/install.sh` | rewrite | See [*The installer*](#the-installer). |
| `docs/deploy/first-deployment.md` | rewrite | The new §10.1 subsection *Upgrading to v0.27.0* (see [*The upgrade list*](#the-upgrade-list)). §8.6 (a shared *Claude session*) goes, and §8.10 becomes the way to sign in. Reword §5's mode flag and refusal, the `drydock.env` and `drydock-claude-config` rows, §7.1's journal lines, §8.1, §9's staleness, §10.2 (no supported rollback from v0.27.0) and §10.4's uninstall. |
| `docs/deploy/first-deployment-ansible.md` | rewrite | Drop `drydock_claude_mode` and the task's `--claude-mode` argument, the pin note that names v0.23.0 for the flag, and the mode refusal's text; add the counterpart of *Upgrading to v0.27.0*. `test/ansible/` follows. |
| `deploy/README.md`, the root `README.md` | rewrite | Drop the two-mode wording and the flag. |
| Overall design §7 (7.1–7.3), §8, §10.3, §11, §13 (13.4, 13.5), §5's `GET /api/meta` row, and §4 | rewrite | §7 becomes the per-workspace sign-in and its `auth status` gate. §8 becomes the wrapper in tmux and Drydock's 15 s observation. §10.3 becomes the wrapper's per-session prelude. §11 becomes the one-mode Feature. In §13, the cross-workspace path through the shared `CLAUDE_CONFIG_DIR` is gone, though workspaces remain one trust domain through the clone and VS Code. §5's meta loses `claude_mode`. §4 drops `supervisor`, `rc_session`, `claude_identity` and `workspace.environment_id`, counts sixteen tables, and shows `instance.claude_mode` as `DEFAULT 'per-workspace'` with its one legal value — in PR 3, since `test/docs` holds §4 to the snapshot. |
| Testing §11.1 (the bump ritual) and §8's rows for the retired findings | rewrite | See [*The ritual*](#the-ritual-after-stage-3). |
| CLAUDE.md: the `cmd/drydock` row | rewrite, in PR 2 | The boundaries' refusal. |
| CLAUDE.md: the `config` row (`ClaudeMode` gone), the `store` row (migration 13 and the belt), the `supervisor`, `identity`, `login`, `claudetest` and `classify` rows; the `provision` row's owed resume and *Container paused* park; the `api` row's mode flags; the `broker` row's `shared_mode`; `deploy/`'s installer behaviour | rewrite or remove, in PR 3 | Each changes in the PR that changes its package. |
| CLAUDE.md: the `internal/ephemeral` row's kinds | rewrite, in PR 3 | `identity` and `login` become sweep-only retired kinds (see the table above). |
| CLAUDE.md: *Releases and CI*'s stress package list (`supervisor`, `identity`, `login`) | rewrite, in PR 3 | It follows `stress.yml`. |
| CLAUDE.md: the `feature/` row's `claudeMode` option | rewrite, in PR 4 | Feature 2 has no option. |
| CLAUDE.md: *What Drydock is* and *Architecture in one pass* (the supervised `claude remote-control`, the session supervisor) | rewrite, in PR 5 | A workspace runs `claude` in tmux under the wrapper, which Drydock observes every 15 s. |
| CLAUDE.md working conventions: *Sessions are observed, not owned* (OSC 8 scraping, `Capacity: N/4`, `rc_session`) | rewrite, in PR 5 | Nothing scrapes a server's output any more. What stays is that Drydock never creates a Remote Control session. |
| CLAUDE.md working conventions: *A fault with one cause gets one message* | rewrite, in PR 5 | Keep the rule. Its example, the blanked credential's fleet override, is gone; a workspace's sign-in has one card. |
| CLAUDE.md working conventions: *`blanked` and `absent` are different sentences* | remove, in PR 5 | Both are states of the shared credential file. `ClassifySignIn` reads `auth status`, not the file. |
| CLAUDE.md working conventions: *Workspaces are one trust domain*'s shared `CLAUDE_CONFIG_DIR` sentence | rewrite, in PR 5 | The path through shared hooks, MCP servers and plugins is gone. Workspaces stay one trust domain through the clone and VS Code. |
| CLAUDE.md *Testing*: the "Two Phase 0 findings" (four refusals exiting `1`, the `remoteDialogSeen` hang) | remove, in PR 3 | The classifier and the scenario go with the supervisor. |
| CLAUDE.md *Testing*: the canary sweep's `/proc/<pid>/cmdline` sink ("the prelude's text is `argv` on every command") | rewrite, in PR 4 | The prelude is gone with `CLAUDE_ENV_FILE`. The sink stays (no secret in any argv); its reason becomes the wrapper's and tmux's argv. |
| CLAUDE.md invariants: *Remote Control needs a real login*, *`.credentials.json` alone*, *the shared volume is local*, *`.claude.json` takes the lock*, *never reap the refresh lock*, *blanked is not expired*, *the `CLAUDE_ENV_FILE` line*, *stop with `SIGTERM`* (now the wrapper's), *two gates hang*, *pin the version* | rewrite, in PR 5 | Each either takes its per-workspace form or goes. *Pin the version* becomes the fallback pin plus the ritual below. |

### The upgrade rule

- **A database that recorded `shared` is always refused, before any migration** (decision 1). An
  empty one is refused too: the switch is the operator's act, never a silent one.
  - `serve` first opens the file read-only (`store.OpenReadOnly`, `RecordedClaudeMode`), as the
    installer already does, and only then calls `store.Open`. The order matters: once migration 13
    has run, v0.26.1 refuses the file, and the refusal's way out runs on v0.26.1.
  - A database from before migration 10 answers `shared` and is refused. One with no instance row
    is fresh, and so is **no file at all**: `store.OpenReadOnly` errors on a missing path, so the
    check tests for the file first (`ENOENT` is fresh, any other error refuses), as the installer's
    `[ -e "$DB" ] || return 0` does. `test/install`'s fresh-host scenario covers it.
  - The sentence: *This database records the shared Claude Code mode, which this Drydock no longer
    runs. On v0.26.1: push your work, delete every workspace, stop Drydock, run `drydock
    claude-mode --db <path> per-workspace`, run v0.26.1's installer again from its versioned URL
    with `--claude-mode per-workspace`, then upgrade. See
    docs/deploy/first-deployment.md#upgrading-to-v0270.*
  - v0.26.1 is a constant beside the refusal. With releases suspended (decision 2), no other
    release can come between.
- **The same check runs inside the migration** (the belt, [*The schema*](#the-schema-drop-the-tables)),
  because `serve` is not the only path that migrates.
- **A fresh database records `per-workspace`.** The default flips in `config.Default()` (PR 2), and
  in PR 3 there is nothing left to choose.
- **`drydock claude-mode --db <path>` only reads.** With no argument it prints the recorded mode,
  which may be `shared` (the installer needs to read it). An argument is refused: *The shared Claude
  Code mode was retired after v0.26.1; switch on v0.26.1 (`drydock claude-mode --db <path>
  per-workspace`, then v0.26.1's installer again from its versioned URL with `--claude-mode
  per-workspace`), then upgrade.* That way the switch runs on a binary that knows the database's
  schema.
- **v0.27.0 has no rollback path** (decision 6). Once v0.27.0 has migrated the file, v0.26.1
  refuses it (`refusing to run an older Drydock against a newer database`), and this plan makes no
  way back work:
  - The installer's automatic rollback cannot bring v0.26.1 back, even before a migration:
    v0.27.0's `drydock.env` has no `DRYDOCK_CLAUDE_MODE`, so v0.26.1's restored unit runs
    `--claude-mode=`, which v0.26.1 refuses while parsing its flags. Left to run, it would leave
    the host mixed (v0.26.1's binary and unit, v0.27.0's `drydock.env`, perhaps a schema-13
    database) and could kill a v0.27.0 that was only slow to start after migrating. So v0.27.0's
    installer skips it for this upgrade ([*The installer*](#the-installer)): a failed start leaves
    v0.27.0 in place, and is fixed forward.
  - The backup of upgrade step 2 is the operator's only safety net. Restoring it under v0.26.1 is
    by hand and unsupported, and loses everything done since it was taken. Runbook §10.2 says so
    for this release.
- **`drydock-claude-config`, the shared volume, stays on disk** (decision 5). Nothing in Drydock ever
  removed it, and nothing does now. The upgrade list gives the command.

### The schema: drop the tables

Migration 13, in PR 3, with every reader of what it drops (decision 3):

1. `DROP TABLE rc_session`, then `supervisor` (the DSN sets `foreign_keys(1)`, and `rc_session`
   references `supervisor`), then `claude_identity`.
2. Rebuild `instance` (SQLite cannot alter a `CHECK`) with
   `claude_mode TEXT NOT NULL DEFAULT 'per-workspace' CHECK (claude_mode = 'per-workspace')`,
   copying its row.
3. `ALTER TABLE workspace DROP COLUMN environment_id`. Only the supervisor writes it and only
   `workspace.View` reads it, so it is the same dead state as the tables.

Why the column stays at all, and how a database still says `shared`:

- **The refusal reads the file before it is migrated.** Every database that can record `shared` is
  at schema 12 or below, where the column (or, before 10, its absence beside an `instance` row)
  still says so. So the refusal needs no `'shared'` after migration 13, and `RecordedClaudeMode`
  keeps its pre-10 branch.
- **The column stays, with one legal value**, so `RecordedClaudeMode` answers the same way at every
  schema and the installer's read needs no version logic. The narrowed `CHECK` is a second belt: no
  code path can write `shared` again.

**The belt in `migrate()`.** `serve`'s read-only check covers `serve`, but `store.OpenAdmin` migrates
too, and `drydock passwd` and the Ansible play's `passwd --if-unset` task open it. So `migrate()`
reads the recorded mode inside the first pending migration's `IMMEDIATE` transaction and before
any of its SQL, and refuses a `shared` with the same sentence. It reads through that transaction,
not through `RecordedClaudeMode`, whose query runs on the pool (`store.go`) and so outside the
transaction's lock. `RecordedClaudeMode`'s body becomes `recordedClaudeMode(ctx, q querier)`, where
`querier` is a one-method interface (`QueryRowContext`), which `*sql.DB` and `*sql.Tx` both
satisfy. Every read it makes goes through `q`, including the final `SELECT claude_mode`, which
today is a second pool query through `s.ClaudeMode(ctx)`; that becomes a `claudeMode(ctx, q)`
helper that `ClaudeMode` also calls. `RecordedClaudeMode` passes its read-only handle, and the belt
passes the migration's `*sql.Tx`, so the two read by the same rules and the belt reads nothing
outside its transaction.
The test seeds a schema-12 database recording `shared` and asserts that `Open` and `OpenAdmin` both
refuse and leave `user_version` at 12, beside a positive control: the same database recording
`per-workspace` migrates to 13 with its rows.

**What moves.** The golden snapshot loses three tables and a column; overall §4 goes from nineteen
tables to sixteen and shows the new `instance`; `test/docs`' check holds them together. A switched
install's event log keeps its old `supervisor.state` and `auth.identity` rows: events are rows of
`event`, not of the dropped tables.

### The installer

- **A recorded `shared` is refused before anything is replaced.** `plan_claude_mode` keeps asking
  the staged binary (`drydock claude-mode --db`), and refuses `shared` with the upgrade steps and
  *Nothing was changed.* `""` (fresh) and `per-workspace` pass.
- **`--claude-mode` is refused**, whatever its value, before anything is replaced: *--claude-mode was
  removed in v0.27.0, which runs only the per-workspace mode: run this again without it (with
  Ansible, remove the task's `--claude-mode` argument and `drydock_claude_mode`).* A flag that does
  nothing should not be accepted forever, and refusing is safe: nothing has changed yet.
- **`drydock.env` stops carrying `DRYDOCK_CLAUDE_MODE`, and the unit stops passing `--claude-mode`.**
  `load_config` ignores the key in an old file.
- **The automatic rollback is skipped when the unit it would restore passes `--claude-mode=`**
  (`start_drydock`, which today restores `$BIN.previous` and `$UNIT.previous` on a failed start).
  Such a unit is v0.26.1's (or an earlier two-mode release's), and it cannot start against
  v0.27.0's `drydock.env` (see [*The upgrade rule*](#the-upgrade-rule)). So when
  `$UNIT.previous` contains `--claude-mode=`, `start_drydock` restores nothing and dies with
  v0.27.0 left installed: *drydock v0.27.0 did not start, and is left installed: there is no
  rollback to an older release from this upgrade (see the log above, and
  docs/deploy/first-deployment.md#upgrading-to-v0270).* Every other failed start rolls back as
  today. No `drydock.env.previous` is kept.
- **The `--claude-mode)` case branch stays in the parse**, to refuse the flag. So nothing may tell
  an old installer from a new one by grepping for it (see [`test/install`](#test-install)).
- **A unit not written by the installer** that passes `--claude-mode` or one of the other removed
  flags fails at start with `serve` naming the flag, and nothing is rolled back (above). The
  upgrade list says to remove them first.

### The upgrade list

One list, *Upgrading to v0.27.0*, a subsection of the runbook's §10.1
(`docs/deploy/first-deployment.md#upgrading-to-v0270`, beside *Upgrading from v0.4.1 or earlier*),
with its counterpart in the Ansible doc's §10.1.

It opens with one sentence in bold: **v0.27.0 has no rollback path. Once it has started, v0.26.1
cannot run your database again. The backup in step 2 is your only safety net, and restoring it
under v0.26.1 is by hand and unsupported.**

1. **A shared install switches first, on v0.26.1** (runbook §8.10 as v0.26.1 has it). Check two
   things first: `sudo runuser -u drydock -- drydock claude-mode --db /var/lib/drydock/drydock.db`,
   and `sudo grep -x DRYDOCK_CLAUDE_MODE=per-workspace /etc/drydock/drydock.env`.
   - Both say `per-workspace`: skip this step.
   - The database says `per-workspace` but `drydock.env` does not: a switch was begun with
     `drydock claude-mode` and never put through the installer, so the unit still says `shared`
     and Drydock is down. Run only the installer bullet below (or, with Ansible, only the play
     with `drydock_claude_mode: per-workspace`).
   - The database says `shared`: all of this step.
   - Push your work, and delete every workspace in the UI.
   - `sudo systemctl stop drydock`, then `sudo runuser -u drydock -- drydock claude-mode --db
     /var/lib/drydock/drydock.db per-workspace`.
   - Run **v0.26.1's** installer again, from its versioned URL, so `drydock.env` and the unit say
     `per-workspace` and Drydock starts in that mode: `curl -fsSL
     https://github.com/krelinga/drydock/releases/download/v0.26.1/install.sh | sudo bash -s --
     --claude-mode per-workspace`. A plain `systemctl start` fails: the unit still passes
     `--claude-mode=shared`, and v0.26.1 refuses a database that records `per-workspace` under it.
     The versioned URL, never `latest`: once v0.27.0 is *Latest*, that installer refuses
     `--claude-mode`.
   - With Ansible: set `drydock_claude_mode: per-workspace`, keep `drydock_version` at v0.26.1, and
     run the play after the stop and the `claude-mode` command. The play writes `drydock.env` through
     the installer, so the same two checks apply.
2. **Back up the database** with §10.1's existing step (stop, `install` the file to
   `/root/drydock.db.<timestamp>`, start). The start works because step 1 re-ran the installer;
   without it the unit would still say `shared`. This backup is the only safety net (above). The
   Ansible play already takes it.
3. **With Ansible**, remove the task's `--claude-mode` argument and `drydock_claude_mode`, and bump
   `drydock_version` to v0.27.0, in one change. A hand-written unit loses `--claude-mode`,
   `--claude-volume`, `--identity-expiring-window` and `--identity-check-timeout`.
4. **Run the one-liner** (or the play), with no `--claude-mode`. If v0.27.0 fails to start, the
   installer leaves it in place and says so; it does not roll back. Read the log and fix forward.
5. **Install the v0.27.0 `drydock-vscode.vsix`** on each laptop. An older extension keeps working
   (see the meta row in the inventory), but only the new one reads no mode.
6. **A switched install removes the shared volume**: `sudo docker volume rm drydock-claude-config`.
   It holds the old shared login; nothing reads it now.
7. **Rebuild a workspace** to move it to Feature 2 (optional: `:1`'s per-workspace path is the
   same).

Who writes it: PR 2 creates the subsection, with the no-rollback sentence and steps 1, 2, 4 and
6, rewrites §10.2 to say v0.27.0 has no supported rollback, and its squash commit carries
`BREAKING CHANGE: a database that recorded the shared Claude Code mode is refused, and v0.27.0 has
no rollback path; see docs/deploy/first-deployment.md#upgrading-to-v0270`, which release-please
puts in v0.27.0's notes. PR 3 adds steps 3 and 5, and PR 4 adds step 7. Each runbook change lands
with the code it describes, as CLAUDE.md requires; PR 5 checks the list is whole. The steps name v0.26.1 and v0.27.0, which `test/docs`' version check allows: one is
released, the other is the release release-please will cut next.

<a id="test-install"></a>

### `test/install`

- **`live-scenario.sh`, the release's `verify` job** (`test/install/live.sh --dir`, upgrading the
  current *Latest*, v0.26.1). It installs Latest with no `--claude-mode`, which is the shared mode,
  so as it stands the upgrade is refused. PR 2 rewrites it to walk the upgrade list against the
  real previous release:
  1. Install Latest (`$prev_sh`, v0.26.1's stamped installer), which records `shared`.
  2. Ask the installed binary, read-only: `drydock claude-mode --db /var/lib/drydock/drydock.db`.
     Steps 3 and 4 run only when it prints `shared`.
  3. Upgrade: assert the refusal, v0.26.1 still running and the database untouched.
  4. Switch as upgrade step 1 does: stop, v0.26.1's `drydock claude-mode --db … per-workspace`,
     then `$prev_sh` again with `--claude-mode per-workspace`. Assert v0.26.1 runs, `drydock.env`
     says `DRYDOCK_CLAUDE_MODE=per-workspace`, and the binary reads back `per-workspace`.
  5. Upgrade: assert it succeeds and the schema is 13 (from PR 3 on).

  The guard asks the binary, not the installer: grepping `$prev_sh` for `--claude-mode)`, as
  `takes_ca_cert` does for its flag, would match v0.27.0's installer too, which keeps that case
  branch to refuse the flag. Once v0.27.0 is *Latest* the binary prints `per-workspace`, steps 3
  and 4 are skipped, and v0.27.1's `verify` is the plain upgrade.
- **A dry run before the release.** Only the release's `verify` runs `live-scenario.sh`, so
  v0.27.0's `verify` would otherwise be the rewritten scenario's first run.
  - PR 2's author runs it before merging: build and stamp the assets from the PR's tree with
    `deploy/package.sh`, then `test/install/live.sh --dir <assets> v0.27.0`, which upgrades the
    real v0.26.1 from GitHub. Steps 1 to 4 and the upgrade (without schema 13) are what it checks
    there; the result goes in the PR.
  - PR 5's author runs it again from `main` with every stage-3 PR merged, the whole walk to schema
    13, before release-please's PR merges.
  - If v0.27.0's `verify` still fails on the scenario or its environment, the fix is a `ci:` PR,
    then the draft resumed: `gh workflow run release-please.yml --ref main -f tag=v0.27.0`. If the
    code is wrong, a `fix:` forward instead, which cuts v0.27.1.
- **`scenario.sh`'s "Claude Code mode" section** (binaries built from the tree, so all of them are
  one-mode):
  - A recorded `shared` is refused with nothing replaced. The database is seeded from a schema-12
    fixture recording `shared` (and one from before migration 10 with an `instance` row), since no
    binary in the tree can write one.
  - `--claude-mode` is refused with nothing replaced.
  - An old `drydock.env` carrying `DRYDOCK_CLAUDE_MODE` and an old unit passing `--claude-mode`
    upgrade cleanly: the new files carry neither.
  - A forced failed start between two builds from the tree still rolls back the binary and the
    unit, as today (`run.sh`'s broken stub; its `claude-mode` delegation is rewritten to the
    read-only form).
  - The same forced failed start over an installed unit that passes `--claude-mode=` (seeded, as
    v0.26.1 writes it) rolls nothing back: the installer exits non-zero with the no-rollback
    sentence, and the new binary and unit are the installed ones. Its positive control is the
    row above, in the same function. Nothing tests a rollback from v0.27.0 to v0.26.1: there is
    none.
  - A fresh host records `per-workspace`.

### The PR sequence

**Releases are suspended for the whole of stage 3** (decision 2). release-please's PR stays open,
unmerged, until the last stage-3 PR has merged; then it merges as usual and cuts one release,
**v0.27.0** (`bump-minor-pre-major`: a breaking change before 1.0 bumps the minor). So no
intermediate state ships, and the only ordering left is what keeps `main` green:

- **The UI must stop learning the mode from `/api/auth/claude`'s `409` before the route goes.** PR 1
  before PR 3.
- **The container tier builds the local `feature/src`** (`registry_test.go` serves it at its own
  major), and a Feature 2 container writes `CLAUDE_MODE=per-workspace`, which step 7 refuses under a
  server test pinned to `shared`. PR 4 after PR 3, which removes those pins.
- **The refusal before the code that assumes it.** PR 2 before PR 3, so the migration's belt and the
  removal of the setter land on a tree that already refuses `shared` at its boundaries.
- **The harnesses run per-workspace before the refusal.** PR 1 before PR 2. `test/browser`'s
  `harness.ts` starts its server with `--claude-mode shared` by default, `claudemode.spec.ts` runs
  `drydock claude-mode <mode>`, and `test/extension/stack` expects `409 claude_shared`; each fails
  once PR 2 refuses the flag's `shared` and the setter. PR 1 moves all three, so PR 2 is written
  beside PR 1 and merged after it.

What relaxes: the Feature and the tag move become one PR. Before, the tag move waited for `:2` to be published because a release
could ship between them; now nothing ships, and `feature-publish.yml` publishes `:2` on PR 4's
merge.

**`:2` is published while v0.26.1 is *Latest*.** That is harmless: v0.26.1 asks for `:1`, which
stays, and only v0.27.0 asks for `:2`.

| # | Title | Needs | Can run beside |
|---|---|---|---|
| 1 | `refactor: the UI and the VS Code extension run only the per-workspace mode` | — | 2 |
| 2 | `feat!: refuse a database that recorded the shared Claude Code mode` | 1 merged | 1 (written beside it) |
| 3 | `refactor!: remove the shared mode's server half and its tables` | 1, 2 merged | 5 (written) |
| 4 | `feat!: workspaces use the drydock Feature 2.0.0, which drops the shared mode` | 3 merged | 3 (written beside it) |
| 5 | `docs: one Claude Code mode in the design, and a smaller bump ritual` | 3, 4 | — |

Then release-please's PR merges, and v0.27.0 goes through `verify` (above).

1. **The UI and the extension.**
   - It covers every web and extension row above, with the frontend design and the prototype, and
     rebuilds `web/dist`.
   - The UI and the extension assume the per-workspace mode; neither asks the server. Their harnesses
     run the server per-workspace: `test/browser`'s `harness.ts` default (its `signin.spec.ts` goes,
     the switch in `claudemode.spec.ts` goes), and `test/extension/stack`'s server, so the client
     tier stops expecting `409 claude_shared`.
   - The reducer ignores an unknown kind, with a test.
   - `contract.json` loses two kinds, with no `api` bump (see the inventory), and its `$comment`
     is reworded to allow that. `TestExtensionContract` holds the contract to the server in one
     direction, so a kind can leave the contract before it leaves the server.
   - It closes #256. `refactor:`, though a user sees it, because nothing is released alone.
2. **The refusal.** `feat!:`, with the `BREAKING CHANGE:` footer above.
   - The read-only check before `store.Open` in `serve` (a missing file is fresh); the default in
     `config.Default()`; the refusal at `serve`'s flag and at `drydock claude-mode <mode>`; the
     installer ([*The installer*](#the-installer), the `--claude-mode` refusal and the skipped
     rollback included) and
     `test/install` ([above](#test-install)), with its dry run; the upgrade list and §10.2's
     no-rollback sentence; the runbook's §5 and §8.10, the Ansible doc and both READMEs.
   - It refuses only at those boundaries. `config.Validate`, `ParseClaudeMode`, `ClaudeMode.Set`
     and `ClaimInstance` still accept `shared`; PR 3 removes them.
   - So that flipping the default moves no test, every test config built on `config.Default()`
     that does not already choose a mode pins `cfg.ClaudeMode = config.ClaudeShared` explicitly:
     `internal/server/server_test.go`'s `testConfig`; `test/container`'s `guard_test.go`,
     `cleanup_test.go`, `sweep_test.go`, `volumeowner_test.go`, `provision_test.go`,
     `lifecycle_test.go` and `preview_test.go`. `test/container/perworkspace_test.go`,
     `internal/server/perworkspace_test.go` and `TestRefusesAChangedClaudeMode` already set a mode.
     These tests hand the config to `server.New` (directly or through `test/container`'s
     `newServer`), past the flag, so the boundaries never see them. The pins go in PR 3, with the
     code they hold in place.
   - `cmd/drydock/claudemode_test.go`'s `drydock claude-mode shared` cases change here to expect
     the refusal; reading a recorded `shared` with no argument still works.
   - CLAUDE.md's `cmd/drydock` row changes here.
3. **The server half.** `refactor!:`: three flags go, and the footer names them and the dropped
   `meta.claude_mode`.
   - Every server row above, in this order inside the PR: move `DefaultBuildTimeout` and
     `ClaudeCodeVersion`, rename the hooks, then delete; then migration 13 and the belt, once nothing
     reads the tables.
   - `config.ClaudeMode` and the four flags go, `drydock claude-mode` loses its setter, and PR 2's
     `ClaudeShared` pins go.
   - The `test/container` and fixture rows, `record.sh`, `stress.yml`, overall §4 and §5's meta row,
     and CLAUDE.md's package rows.
   - It moots #238: close it as superseded.
   - It is the largest PR. If review wants it smaller, it splits into `supervisor` plus `login`,
     then `identity` plus the corpus, then the flags, `meta.claude_mode` and the migration, each
     green alone; only the last needs the `!`.
4. **Feature 2.0.0 and the tag move.** `feat!:`: Feature 2 is a new major for anyone using the
   Feature by hand.
   - Every Feature row, and the `DISABLE_AUTOUPDATER` assertion in `classify/version_test.go`.
   - `"version": "2.0.0"` in `devcontainer-feature.json` itself; `feature-publish.yml` only
     publishes the version it finds there.
   - It keeps writing `CLAUDE_MODE=per-workspace` to `feature.env`.
   - `config.DefaultFeature` moves to `ghcr.io/krelinga/drydock/drydock:2`, and `internal/server`
     stops passing `claudeMode`, in this same PR, so no tree passes an option its Feature does not
     declare. The container tier resolves `:2` from the local registry, so it needs no published
     `:2`.
   - If `feature-publish.yml` fails after the merge, `main` names an unpublished tag; fix it
     forward before release-please's PR merges.
   - A running workspace keeps its Feature until its next rebuild, which is fine: `:1`'s
     `per-workspace` path is the same.
5. **The design.**
   - The overall design's §7, §8, §10.3, §11, §13; testing §11.1 and §8's rows; one line in each
     spike report; CLAUDE.md's invariants, conventions and build order; and this document's status
     and staged path ("built").
   - It checks the upgrade list is whole, and runs the dry run from `main` (above).
   - It can be written beside PR 3 and merged after PR 4.

With two authors: A takes PR 1, then PR 3, then PR 5; B writes PR 2 beside PR 1 and merges it once
PR 1 is in, then writes PR 4 beside PR 3 and merges it once PR 3 is in. B's PR 2 waits on A's PR 1,
A's PR 3 on B's PR 2, and B's PR 4 on A's PR 3.

### The ritual after stage 3

*Built: this is now [testing §11.1](../testing/testing-design.md#111--claude-code-version-bump),
where the bump's steps are kept; record.sh's mode for step 3 is `identity`, which writes
`authstatus/`.*

Today's §11.1 re-runs spike harnesses `00`–`03`, re-records and diffs the corpus, runs the scrape
tests on both corpora and the container tier, and moves the version in five places. All of that
exists for the shared mode's pin.

After stage 3, a session runs whatever Anthropic's updater installed. The pin is only the first
boot's fallback and the `logout` image. A bump of `ClaudeCodeVersion` (wherever PR 3 leaves it)
becomes:

1. Move the version in the constant, and the version and install.sh's checksums in the Feature (a
   patch release of Feature 2). `version_test.go` holds the two equal.
2. Re-run `harness-11-per-workspace`'s 7.x rows and `harness-11b-stage2-checks`'s C1 rows: the
   installer's undocumented paths, on the new version ([*The updater*](#the-updater)).
3. Re-record `authstatus/` (`record.sh authstatus`) and run `internal/classify`. `auth status
   --json` is the one output Drydock still parses.
4. Run `test/container`: the `logout` helper, and a start from the fallback.

The terminal tests' transcripts are not re-recorded. Issue #137 (automate the bump) gets simpler:
steps 1, 3 and 4 can be scripted, and step 2 needs real containers but no human.

### Issues

- **#256** (*Check now* stuck on *Checking…* after a restart) is shared-only. PR 1 removes *Check
  now* and closes it.
- **#238** (remove `Watch.LoggedIn`): PR 3 removes `internal/identity` and closes it as superseded.
- **#137** (automate the bump) stays open and gets smaller, as above.

### Decided

The owner's decisions:

1. **A database that recorded `shared` is always refused**, even with no workspaces. The way out is
   the switch on v0.26.1 (push, delete every workspace, stop, `drydock claude-mode --db <path>
   per-workspace`, v0.26.1's installer again with `--claude-mode per-workspace`), then the upgrade. An automatic switch of an empty database would be safe for the
   schema, but would change the mode without the operator's act.
2. **Releases are suspended for the whole of stage 3.** release-please's PR is held until the last
   stage-3 PR, and the one release is v0.27.0. No intermediate state is deployable, so the sequence
   keeps only the orderings that keep `main` green.
3. **The three tables and `shared` in the `CHECK` are dropped** (migration 13).
4. **`--claude-mode`, `DRYDOCK_CLAUDE_MODE`, `meta.claude_mode`, `--claude-volume`,
   `--identity-expiring-window` and `--identity-check-timeout` are removed.** An older extension
   keeps working without `meta.claude_mode`.
5. **The owner removes `drydock-claude-config` by hand**, with the runbook's command. Drydock stays
   out of the shared volume, as the invariant says.
6. **v0.27.0 has no rollback path**, this once. No `drydock.env.previous`, no supported restore of
   the backup under v0.26.1: the backup is the operator's only safety net, restored by hand if at
   all. The upgrade list and §10.2 say so plainly.

What the plan decided from them, for the owner to overrule:

- **`workspace.environment_id` is dropped with the tables.** Only the supervisor wrote it.
- **The installer refuses `--claude-mode` of any value**, rather than accepting `per-workspace` as a
  no-op. An Ansible play that bumps the version without removing the argument stops before
  anything changes, with the sentence naming the fix.
- **The `verify` job walks the whole upgrade list against the real v0.26.1**: the refusal, the
  switch on v0.26.1 (its `claude-mode` command, then its own installer with `--claude-mode
  per-workspace`), then the upgrade, after a dry run of the same scenario before the release.
- **The backup stays an operator step** (and the play's), as §10.1 already has it; the installer
  does not take one.
