# One Claude Code per workspace

**Status: a design for the owner, with the owner's decisions recorded (2026-12-14). Stage 1 is being
built; [*Stage 1, as decided*](#stage-1-as-decided) records the choices this design left open.** It replaces the plan in [#217](https://github.com/krelinga/drydock/pull/217)'s
`auto-update-design.md`, which will be closed unmerged, and builds on
[#209](../claude-updates/claude-updates-design.md). It closes with what
[Spike 11](../spikes/11-phone-terminal.md) measured, the questions its owner run left open, and a
staged path.

## The shape

A **per-instance mode** (one switch) in which:

1. **Each workspace has its own Claude Code configuration and login.** Its `CLAUDE_CONFIG_DIR` is a
   volume of its own that survives a rebuild. Nothing is shared between containers. "One login for all
   of Drydock" goes: it always rested on undocumented behaviour (Spike 00's lock, Spike 02's
   `oauthAccount`).
2. **One conversation per workspace runs in a tmux session in the container:**
   `claude --session-id <uuid> --remote-control "<workspace name>"`. This replaces the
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
4. **Claude Code updates itself.** `DISABLE_AUTOUPDATER` and the exact-version pin go. In exchange,
   Drydock stops depending on what an update could silently break.

## Why

- **Faster Claude Code updates.** The pin and the §11.1 bump ritual cannot keep up with upstream: on
  2026-12-10 there were 48 releases since the pin (#209). This mode removes nearly everything a new
  version could break silently: the scrapes, the shared lock, the gate keys and the secrets prelude.
- **Phone to laptop on one conversation.** The laptop is a second tmux client of the conversation the
  phone drives. There is no copy, and nothing left to archive.
- **Config isolation.** The shared volume is why workspaces are one trust domain
  ([Spike 08](../spikes/08-bg-rc.md), design §13). Separate configs remove that path. They do not
  remove the account: see *Security*.

## Decided by the owner (2026-12-14)

| # | Question | Decision | Reason |
|---|---|---|---|
| 1 | A sign-in per workspace? | **Accepted for now**; may revisit | "Getting faster claude code updates is more important in practice than limiting redundant sign-ins." Favour progress |
| 2 | Delete and the config volume | **Delete removes it**, with the conversation history; no logout attempt | Simplicity; nothing outlives its workspace. So there is no `logout` helper kind |
| 3 | What the UI offers | **Sign in** and **New session**, with **View session** and **End session**. **No general shell button** | The narrowest surface that still lets the operator sign in and answer prompts. Also confirmed by the owner: *Sign in* runs plain interactive `claude` in the workspace folder (theme, login and trust in one pass, then `/exit`); *New session* is gated on `claude auth status`; *View session* and *End session* exist |
| 4 | A plain `/exit` | **Ends the tmux session.** No auto-restart; the operator starts another from the UI | An exit the operator typed is a decision |
| 5 | A link to the session on the card | **None.** The session is named after the workspace, so it is findable in the app's *Remote Control* list | Drops the undocumented `sessions/<pid>.json` and any URL scheme Drydock would assume |
| 6 | `DISABLE_AUTOUPDATER` | **Off: Claude Code auto-updates.** Drydock drops the assumptions an update could silently break (below). The owner confirmed four of the specifics:<br>• secrets reach the session through the wrapper's environment, not `CLAUDE_ENV_FILE`;<br>• Drydock chooses the `--session-id <uuid>`, and a restart uses `--resume <uuid>`;<br>• the variables that disable Remote Control stay refused as reserved secret names, as today;<br>• an update may land during a live session | Updates matter more than the pin |
| 7 | Per workspace or per instance? | **Per instance**, one switch | Less code |
| 8 | Pre-seeding and migration | **No pre-seeding** by the Feature, and **no migration**. The mode starts from a clean slate: Drydock refuses to switch while any workspace exists. Containers, rows and the shared volume are not carried over; the shared volume is left for the operator to remove by hand | Keeps the code small |
| 9 | *Restart session* | **A fifth button**: *End*, then resume by the stored UUID | "Sounds good". It is what decision 6's condition asks for: restart a session's environment and pick up the conversation |
| 10 | Does a workspace Start or rebuild resume the session? | **No.** The operator presses *Restart session* or *New session* | "Ok for now, I might revisit once I get a chance to use it a few times." It fits *never auto-start* |

## What the operator does

- **Sign in** (offered when the workspace is signed out). Drydock starts a tmux session, `signin`, in
  the workspace folder, running **plain interactive `claude`**. It does not run `claude auth login`,
  because that command shows only the URL and code prompt (Spike 01). The theme picker and onboarding,
  and the folder-trust prompt, come from an interactive first run (Spike 06 #8). So one pass through
  *Sign in* answers all three, by a human reading the screen, and the operator then types `/exit`.
  tmux keeps the flow alive if the phone sleeps mid-login. When the session ends, Drydock checks
  `auth status`.
- **New session.** Offered only when `auth status` reports both `loggedIn` and an `orgId`. The second
  matters: without the account record, `--remote-control` is ignored and the session runs **silently
  without Remote Control** (Spike 06 #8).
  1. Drydock generates a UUID and stores it on the workspace row (`claude_session_id`).
  2. It starts the tmux session by argv, with no shell string:
     `tmux new-session -d -s drydock -c <folder> -- drydock-session <uuid> <name>`. tmux 3.3a runs a
     multi-argument command without `sh -c` (Spike 11, 5.1).
  3. **No secret passes through tmux's `-e` or its argv.** The wrapper fetches them inside the pane.

  One session at a time for now. Later there may be several, named by the operator and prefixed with
  the workspace name, perhaps in worktrees.
- **The wrapper, `drydock-session`, is the loop.** It runs `claude` as a child, not by `exec`. Each
  start, the first and every restart, runs in a fresh subshell that:
  1. fetches the secrets again, `eval "$(drydock-secrets export || echo exit 69)"`, so a restart sees
     the broker's current set;
  2. records `claude --version`;
  3. runs `claude --resume <uuid> --remote-control "<name>"` if the conversation's transcript
     (`<uuid>.jsonl` under `$CLAUDE_CONFIG_DIR/projects/`) exists, and otherwise
     `claude --session-id <uuid> --remote-control "<name>"`.

  A session that never had a turn has a transcript too, and `--resume` opens it (Spike 11,
  6.12–6.14). The file's path is undocumented, but a wrong guess fails loudly into the crash budget
  below. **Which conversation a fixed `<uuid>` resumes is an open question**: see
  [*Spike 11: what is still owed*](#spike-11-what-is-still-owed).

  When `claude` exits, the wrapper reads the status:

  | Exit | Meaning | What the wrapper does |
  |---|---|---|
  | `0` | a `/exit` | Ends the session (decision 4) |
  | `69` | no broker | Ends the session with the prelude's message. A `claude` that exits `69` for reasons of its own reads as a broker outage too |
  | anything else | a crash | Resumes after a backoff of 2 s, doubling to 60 s |

  **The crash budget counts consecutive crashes.** A run that lasts 10 minutes resets the count, and
  the fifth crash in a row **parks** the session. It does not use a sliding window. In a window, a
  failure that runs about 80 s before each crash never fits seven crashes into ten minutes, so the
  loop runs forever while the card says *running*. #219 fixed exactly that shape for today's server.
  A parked session prints why, and stays open so *View session* shows it.

  The wrapper writes its state to a one-word file: `running`, `backoff`, `parked` or `ended`. The card
  reads it, together with the version.
- **View session.** The web terminal attaches to `drydock`, for prompts and troubleshooting. A session
  hung on a menu shows up here.
- **End session**, for when things go wrong. Drydock signals the wrapper. The wrapper stops looping
  and forwards SIGTERM to `claude`, which archives the app session cleanly (`Torn down (archive=200)`,
  Spike 06 #7). Then the tmux session is killed.
- **Restart session** is what the owner's condition for decision 6 asked for: "restart a session's
  environment and pick up the conversation". It is *End*, then the wrapper started again with the
  **stored** UUID, so it resumes. A resume after a stop reattached the same app session in Spike 10 #5
  (`--resume <id> --rc`) and Spike 06 #7 (`--continue`). It is a fifth button (decision 9).
- **A workspace Start or rebuild does not resume the session.** The container comes up without one,
  and the operator presses *Restart session* (to resume) or *New session*. That fits *never
  auto-start* (decision 10).
- **The laptop** runs `tmux attach -t drydock` from VS Code's attached terminal. The card shows the
  command to copy.
- **The card** shows:
  - the sign-in state, from `auth status`;
  - the session's state: `tmux has-session` and the wrapper's state file, so a park is visible;
  - the `claude --version` the session started with, so an updater that stops updating is visible.

  It has no link (decision 5).

A `/clear` in the conversation changes its local id and starts a new transcript, while the app
shows the same session, emptied; a later resume by the stored id then reopens the conversation as it
was **before** the clear (Spike 11, 6.8–6.9). A new conversation started from the app moves the local
id too (6.11). So as written, *Restart session* and the crash path can revive a stale conversation.
This is an open question for the owner (below); until it is decided, *New session* is the supported
way to start fresh.

## What Drydock still depends on

| Kept | Kind | If an update changes it |
|---|---|---|
| Interactive `claude` first run, read by a human | behaviour | the human sees it |
| `claude --session-id <uuid>`, `--resume <uuid>`, `--remote-control <name>` | flags in `--help` (`--remote-control` is in the help; `--rc` is only a hidden alias, so the long name is used) | **loud**: the session fails in the pane, which *View session* shows |
| A resume reattaches the same app session | measured, undocumented (Spike 10 #5; Spike 11 6.3–6.6, after *End*, a SIGKILL, `docker restart` and a rebuild) | a new app session with the same name |
| `claude auth status --json`: `loggedIn` and `orgId` | a documented command whose `--json` output and keys are **undocumented** | it reads as unknown, and *New session* stays off with a sentence. That is loud |
| The transcript's name, `<uuid>.jsonl` under `projects/` | undocumented | the wrapper picks the wrong start flag, which fails loudly into the crash budget |
| `claude --version` | documented | the card loses the version |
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
| 20, 22 | `DISABLE_AUTOUPDATER`, the pin, step 7's version check | Decision 6 |

With them go the identity watch's helpers and `claudeimage` (`auth status` runs in the workspace's own
container), the `login`, `refusals`, `hangs` and `discovery` corpus, and the bump ritual.

**Two costs of auto-update:**

- **No hash pin.** The bytes come from Anthropic's updater.
- **An update can land during a live session.** Accepted, since Anthropic's updater must already
  handle several sessions on one config. An update *beside* a live session left it running and
  answering in the same process (Spike 11, 7.6); that update never touched the binary the session
  ran. One that replaces the binary on the session's `PATH`, which making updates take effect
  would create, is unmeasured.
- **An update can silently fail to happen.** The Feature may install `claude` root-owned, which the
  updater, running as the remote user, may not be able to replace. A rebuild may also revert to the
  Feature's build-time version. Either way the reason for this mode would fail without a sign, so the
  card shows the version each session started with. **Measured: it fails.** The updater installs
  under `~/.local` (the container's filesystem, discarded by a rebuild), and `PATH` finds the
  Feature's root-owned build first, so *Restart session* and a rebuild both still run the pinned
  version (Spike 11, 7.1–7.3 and 7.5–7.8). An open question for the owner (below).

**The sign-in gate is a convenience, not a guarantee.** `auth status` reports `loggedIn: true` for
an expired access token, since expiry is not considered (Spike 01). It does the same for
a login past `refreshTokenExpiresAt` (Spike 11, 4.5), until a refresh attempt blanks the file. With the countdown
dropped (decision 6), a lapsed login therefore reads as **signed in**, and *New session* stays
enabled. The session then fails, or asks the operator to sign in, in its pane. That shows in *View
session*, and as a crash and then a park on the card. So the loss is not only the advance warning: no
signal comes until that failure.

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
  failure. A broker outage fails the session's start with `69` (Spike 11, 8.3 and 8.6). For it to
  stay *in the pane*, the wrapper should stay open on `69` as it does when parked: a wrapper that
  exits takes its tmux session, and the message, with it (8.4, 8.6).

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
  config isolation does not narrow it.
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
  Reconciliation finds it by label and removes nothing. **Delete removes it**, reversing CLAUDE.md's
  *"Nothing in Drydock removes the volume"*.
- **Sign-in state.** `claude auth status --json` (`loggedIn` and `orgId`) runs by `docker exec` in the workspace's container at
  each start, after each *Sign in* session ends, every six hours, and on *Check now*. Each check is one
  exec. The container could fake its own answer, which harms only its own card. A stopped workspace
  shows its last state, dated. There is no fleet banner and no fleet override (frontend §6.6). Each
  login lapses on its own schedule, with no advance warning (decision 6).
- **Observation.** One exec per running workspace, every 15 s, reads `tmux has-session -t drydock` and
  the wrapper's state and version file. The agent could forge the file, which harms only its own card.
  Nothing reads the pane's text.
- **The instance mode** is recorded at first run, like `LabelPrefix`, and a boot with a mismatched flag
  is refused. Switching either way is the same clean slate: every workspace is deleted, and a delete
  removes its clone, so **push first**. The recorded mode is then changed on the host, as
  `drydock passwd` changes the password, and the change is refused while any workspace exists. There
  is no in-place switch in either direction.
- **Capacity.** There is nothing to count. The container cap stays Drydock's only knob.

**Invariants and design text this mode changes**, all to be rewritten when it is built:

- the pin and `DISABLE_AUTOUPDATER`;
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
| A `SessionStart` hook writing the resume id, its `$PPID` check, and *started, not confirmed* | Drydock assigns the id with `--session-id` and stores it; *View session* covers hangs |
| A login-only relay helper, and Feature seeding of trust and onboarding | *Sign in* runs interactive `claude` (decisions 3, 8) |
| A per-workspace `claude_layout` column, and migration | Decisions 7, 8 |
| Spike 09's split layout (a shared credential through the undocumented `CLAUDE_SECURESTORAGE_CONFIG_DIR`) | One login, but a shared lock and an undocumented variable |
| #217's staged plan | Superseded, above |

## Spike 11: what is still owed

Measured on Drydock's test stack where possible. **H** marks a step the owner runs; agents never
touch a real Claude login. **Items 2–10 are measured**: the account-free rows on 2026-12-14, the
owner's rows on 2026-12-15 (run `20261215T005913Z`, Claude Code `2.1.289`). The
[report](../spikes/11-phone-terminal.md#items-210-the-per-workspace-checks) has every row; in short:

1. **The phone terminal: done.** The owner is satisfied ([report](../spikes/11-phone-terminal.md)):
   prefer the server renderer, and type in portrait. Owed: a live conversation at phone width (R6).
2. **Several logins on one account: measured.** A new login did not revoke the others (a refresh
   forced in A after B's sign-in succeeded). Removing the volumes without a logout changed nothing
   listed at claude.ai (open question 1). A's credential lists and opens B's app session, and
   **takes over** B's app session (*Security*).
3. **Two configs, each running `--remote-control`, for an hour: measured.** Both refreshed inside
   the hour, ran throughout, and answered app turns at its start and end.
4. ***Sign in*: measured.** Plain `claude` on an empty volume asks the theme, the login and the
   trust in one pass (plus a *Claude can make mistakes* notice), and `auth status` then says
   `loggedIn: true` with an `orgId`. `--remote-control` then starts in 5–6 s **although
   `remoteDialogSeen` is false**, so in this mode the Feature need not write it (unlike the
   `remote-control` server's gate). `loggedIn` stays true past `refreshTokenExpiresAt`, and `orgId`
   is absent exactly where `--remote-control` would be ignored (no `oauthAccount`, or one without
   `organizationUuid`). **Still unmeasured:** stage 1's two points, whether a folder's trust record
   covers the folders under it (S1) and what the check reports after a Console (API key) login (S6).
5. **`--session-id <uuid>` with `--remote-control "<name>"`: measured.** Accepted together; the local
   id is the uuid given and the app lists the session under its exact name. tmux 3.3a runs
   `new-session -- <argv>` without `sh -c`.
6. **Resume: measured.** After *End*, a SIGKILL, `docker restart` and a rebuild keeping the volume:
   the same app session, the conversation intact, every earlier transcript record kept in order. A
   session with no turn has a transcript and resumes. The crash budget parks on the fifth crash of an
   80 s stand-in. **`/clear` and app-started conversations break the fixed uuid** (open question 2).
7. **An update during a live session: measured.** The session carries on. The updater installs
   under `~/.local`, which `PATH` does not reach first and a rebuild discards, so **the version
   never moves** (open question 3). The week of a real deployment (7.9) is moot until that is
   decided.
8. **Secrets by environment: measured, and the precondition holds.** A Bash command sees the
   session's secrets with `CLAUDE_ENV_FILE` unset, and a broker outage fails the start with `69`
   before `claude` runs. The message is lost with the tmux session, so the wrapper should stay open
   on `69` as it does on a park (*Secrets*).
9. **Sub-agent worktrees: measured.** `<clone>/.claude/worktrees/agent-<id>`, on a branch
   `worktree-agent-<id>`, which the `drydock/` push guard refuses until pushed as `drydock/…`. They
   survive *End* and a rebuild; a delete removes them with the clone.
10. **The laptop: measured.** `tmux attach` beside the phone: a resize redraws, and typing from both
    keeps each turn whole and in order.

The pid-namespace question is **moot**: each config belongs to one container, as on a laptop.

### Open questions for the owner

The owner's run left three design gaps. Each has a proposal; **none is decided here**.

1. **What delete leaves listed.** claude.ai listed 17 Claude Code logins before the run's two
   volumes were removed, and still 17 after, with no logout (Spike 11, 2.10–2.11). There was no
   count before the two sign-ins, so whether the run's logins were among the 17 is not established;
   what is measured is that removing a volume without a logout removes nothing listed. If each login
   is listed, decision 2 (delete removes the volume, no logout) leaves one listed login per deleted
   workspace. *Proposed; owner to decide*
   whether to revisit decision 2 (a logout before the volume goes, or the operator revoking by
   hand).
2. **`/clear`, an app-started conversation, and the stored uuid.** `/clear` in the pane gives the
   terminal a new local id and a new transcript, while the app shows the same session, emptied; a
   resume by the stored uuid then reopens the conversation from before the `/clear` (6.8–6.10). A new
   conversation started from the app moves the terminal's local id too (6.11). So *Restart session*
   and the wrapper's crash path, both "resume the stored `<uuid>`", would revive a stale
   conversation. *Proposed; owner to decide:* the wrapper resumes the newest transcript in the
   folder's project directory (or uses `--continue`) rather than a fixed uuid. Unmeasured: whether
   `--continue` re-attaches the same app session.
3. **Auto-update does not take effect.** With no `DISABLE_AUTOUPDATER`, the updater downloaded
   `2.1.347` into `~/.local/share/claude/versions/` with a `~/.local/bin` link, and an explicit
   `claude update` reported `2.1.289` → `2.1.347`, warning that `~/.local/bin` is not in `PATH`. Yet
   *Restart session* recorded `2.1.289`, and so did a rebuild, which also discards `~/.local`
   (7.5–7.8; offline 7.1–7.3). Decision 6's reason for this mode fails silently. *Proposed; owner to
   decide:* the per-workspace install puts the updatable binary first on the wrapper's `PATH` and
   keeps it on a volume, or auto-update is dropped in favour of the bump ritual.

## A staged path

1. **The relay**, with the server-side renderer: *Sign in* and *View session*, the `POST` and SSE
   routes, and the redaction canary.
2. **The mode**, behind the instance switch, refused while any workspace exists. It brings:
   - the per-workspace volume, removed on delete;
   - the Feature's wrapper and tmux, with `CLAUDE_ENV_FILE`, `DISABLE_AUTOUPDATER` and the pin gone;
   - *New*, *End* and *Restart session*, with `claude_session_id`;
   - the wrapper's loop, consecutive-crash budget and state file;
   - the `auth status` gate on `loggedIn` and `orgId`;
   - the card's version and *Restart to apply secret changes*;
   - the instance mode, recorded at first run.
3. **Retire the shared mode** once the owner has switched. That removes the server supervisor,
   `internal/login`, the classifiers but `auth status`, the corpus, `claudeimage`, the identity
   watch's helpers and the bump ritual, and rewrites §7–§8, §10.3, §11, §13 and CLAUDE.md's invariants.

Spike 11's items 2–8 come before stage 2 ships, and **every scripted row of them is measured**
(2026-12-15). Not measured: item 4's S1 and S6, which are stage 1's points and **do not gate stage
2** (they are checked on stage 1's first real use); 7.9, a week of a real deployment, not
scripted; and 9.6 (a delete removes the worktrees with the clone, by design). Item 8 is the
replacement for the `CLAUDE_ENV_FILE` invariants, so it is a precondition: a broker outage must fail
the start with `69`. **Confirmed** with Claude Code (Spike 11, 8.5–8.6): a Bash command in the
session sees its secrets with `CLAUDE_ENV_FILE` unset, and an outage ends the start with `69` before
`claude` runs. Before stage 2 ships, the owner decides the three
[open questions](#open-questions-for-the-owner) (logins left by delete, `/clear` against the stored
uuid, and an update that never takes effect), and the wrapper is made to stay open on `69` so the
outage's message stays in the pane.

## Stage 1, as decided

The staged path leaves several choices to whoever builds stage 1. Each is decided here by the design's
own principles, and stage 1 is built under **today's shared layout**: one `CLAUDE_CONFIG_DIR` volume,
one login for every workspace, the `remote-control` server per workspace. The mode is stage 2's.

| # | Open choice | Decided | Why |
|---|---|---|---|
| S1 | Where *Sign in* runs under the shared layout | **In a short-lived helper container on the shared volume**: today's login helper (`ephemeral.Login`, Drydock's uid, `--cap-drop ALL`, a read-only root, the volume at the workspaces' own path, the environment given whole), running plain interactive `claude` instead of `claude auth login --claudeai`, **in an empty folder of its own, `/signin`, a tmpfs mounted there and owned by Drydock's uid (a tmpfs is root's otherwise, measured)**, never the image's working directory | Under the shared layout the login is fleet-wide, and the first sign-in comes before any workspace exists. A workspace's container has no tmux until stage 2, and a helper gets exactly the environment it is given, so none of the variables that disable Remote Control can reach it. Stage 2 moves *Sign in* into the workspace's own container, on its own volume. **The folder:** an interactive first run may ask to trust its folder (whether it does in `/signin` is unmeasured, and the page's note reads right either way) and writes the answer into the shared `.claude.json`. Answered in `/`, that record might cover every workspace path, if a folder's trust covers the folders under it (unmeasured: Spike 11 item 4), so the sign-in leaves one trust record, for `/signin`, which is no workspace's ancestor. **Two differences from `auth login --claudeai`, accepted:** plain `claude` loads the shared config's hooks, MCP servers and plugins, which any workspace can write, so the helper is a new place that code runs — contained: no broker socket, no clone, no capabilities, a read-only root, and nothing the helper can reach that a workspace cannot already; and without `--claudeai` the first-run menu also offers an Anthropic Console (API key) login, which Remote Control cannot use (S6) |
| S2 | What keeps the flow alive while the phone sleeps | **Drydock's own PTY**, which outlives every viewer. The program ends when it exits (`/exit`), when *End* is pressed, when the auth session that opened it signs out, after 15 minutes with nothing typed and no resize (watching is not activity), or at shutdown. **Any signed-in device may *End* it**; only the device that opened it sees or types into it | Without tmux, the process on Drydock's terminal is the session. A phone that sleeps re-attaches to the same process, as tmux would let it. The sign-in is one per fleet, so one left open on a phone in a pocket would otherwise hold every other device's *Sign in* for up to 15 minutes; Drydock has one operator, so ending it from the laptop is theirs to do |
| S3 | What *View session* is in stage 1 | **Re-attaching to a running terminal** — *Sign in* pressed again, or the page reloaded, opens the stream onto the same process. The per-workspace `drydock` session has nothing to attach to until stage 2 | Under the shared layout the workspace runs a `remote-control` server, not a conversation, and nothing is ever typed at its gates (§8). So stage 1 ships the relay's attach on the sign-in terminal. Stage 2 adds a second kind, `docker exec -it` into the container running `tmux attach -t drydock`, on the same routes. **For the owner**: this narrows stage 1's *View session* to the sign-in terminal |
| S4 | How output and input are routed | **One relay in Drydock's process** (`internal/terminal`, a `life.Group` under `Serve`). Rendered frames go out as an SSE `GET`; every input is an `Origin`-checked `POST`. The routes are below | No second process or socket. The stream reads frames from the relay itself, never the event log, so `TestOnlySSESubscribes` stays true |
| S5 | Whether `vt.go` moves | **It moves to `internal/terminal` as `Screen`**, and the Spike 11 harness imports it | One emulator. The harness's cross-check against xterm.js (A5) then runs against the emulator Drydock ships, as the harness already imports `web.CSP` so its policy cannot drift |
| S6 | What follows a *Sign in* | **A check of the volume** (the identity watch's *Check now*), not the handshake's `LoggedIn(at)`. **A Console (API key) login** very likely leaves no claude.ai credential on the volume, so the check reports what it found before, most likely *absent* (unmeasured: Spike 11 item 4). The terminal page then says so in its own words when a sign-in ends with no live login: *"The sign-in ended without a Claude account login. Sign in again and choose your Claude subscription: Remote Control cannot use an Anthropic Console API key."* — not the first-run sentence alone | Drydock cannot tell from a human-read screen whether a login happened. The watch already dates a login by its first live verdict after none, and a check that finds one wakes every workspace waiting on a sign-in, as today |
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
