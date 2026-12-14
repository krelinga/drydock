# One Claude Code per workspace

**Status: a design for the owner, with the owner's decisions recorded (2026-12-14). Nothing here is
built.** It replaces the plan in [#217](https://github.com/krelinga/drydock/pull/217)'s
`auto-update-design.md`, which will be closed unmerged, and builds on
[#209](../claude-updates/claude-updates-design.md). It closes with what
[Spike 11](../spikes/11-phone-terminal.md) still has to measure, and a staged path.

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

## What the operator does

- **Sign in** (offered when the workspace is signed out). Drydock starts a tmux session, `signin`, in
  the workspace folder, running **plain interactive `claude`**. It does not run `claude auth login`,
  because that command shows only the URL and code prompt (Spike 01). The theme picker and onboarding,
  and the folder-trust prompt, come from an interactive first run (Spike 06 #8). So one pass through
  *Sign in* answers all three, by a human reading the screen, and the operator then types `/exit`.
  tmux keeps the flow alive if the phone sleeps mid-login. When the session ends, Drydock checks
  `auth status`.
- **New session** (enabled only when `claude auth status` says signed in). Drydock generates a UUID and
  stores it on the workspace row (`claude_session_id`). It then starts tmux session `drydock` running
  the Feature's wrapper:
  1. `eval "$(drydock-secrets export || echo exit 69)"`, which fetches the secrets;
  2. `exec claude --session-id <uuid> --remote-control "<workspace name>"`.

  One session at a time for now. Later there may be several, named by the operator and prefixed with
  the workspace name, perhaps in worktrees.
- **View session.** The web terminal attaches to `drydock`, for prompts and troubleshooting. A session
  hung on a menu shows up here, so no *started, not confirmed* state is needed.
- **End session**, for when things go wrong. Drydock sends SIGTERM to `claude`, which archives the app
  session cleanly (`Torn down (archive=200)`, Spike 06 #7), then kills the tmux session.
- **Restart session.** End, then start again with `claude --resume <stored uuid> --remote-control
  "<name>"`, after a fresh fetch of the secrets. A resume after a stop reattached the same app session
  in Spike 10 #5 (`--resume <id> --rc`) and Spike 06 #7 (`--continue`). This is the owner's condition
  for moving secrets out of `CLAUDE_ENV_FILE`: restarting a session's environment must pick up the
  conversation where it left off.
- **A crash** is a non-zero exit other than `69`. The wrapper resumes by the same id with today's
  backoff (2 s to 60 s, six in ten minutes, then it stops and says so in the pane). A `0` exit (a
  `/exit`) ends the session (decision 4). A `69` (no broker) ends it with the prelude's message.
- **The laptop** runs `tmux attach -t drydock` from VS Code's attached terminal. The card shows the
  command to copy.
- **The card** shows whether the workspace is signed in (from `auth status`) and whether a session is
  running (`tmux has-session`). It has no link (decision 5).

A `/clear` in the conversation likely changes its local id (Spike 10 #7, *read*). A later resume by
the stored id would then reopen the conversation as it was before the clear. *New session* is the
supported way to start fresh. What `/clear` does to a resume is a Spike 11 item.

## What Drydock still depends on

| Kept | Kind | If an update changes it |
|---|---|---|
| Interactive `claude` first run, read by a human | behaviour | the human sees it |
| `claude --session-id <uuid>`, `--resume <uuid>`, `--remote-control <name>` | flags in `--help` (`--remote-control` is in the help; `--rc` is only a hidden alias, so the long name is used) | **loud**: the session fails in the pane, which *View session* shows |
| A resume reattaches the same app session | measured, undocumented (Spike 10 #5) | a new app session with the same name |
| `claude auth status` → signed in or out | documented command; Drydock reads `loggedIn` and nothing else | it reads as unknown, and *New session* stays off with a sentence. That is loud |
| `CLAUDE_CONFIG_DIR` | documented variable | **loud**: every workspace reads as signed out |
| tmux | not Claude Code | — |
| The broker and `drydock-secrets export` | Drydock's own | — |
| The variables that disable Remote Control | nothing new to decide | The reserved-secret-name refusal stays as it is |

**Dropped**, by row of #217's inventory:

| Rows | Surface | Why it goes |
|---|---|---|
| 1–4 | The login scrape: `ClassifyLogin`, code shape, `internal/login` | A human reads the screen |
| 7–8 | The `.credentials.json` parse: the expiry countdown and the blanked-or-absent distinction | Kept at most: signed in or out. The cost is losing the three-day advance warning |
| 9–16 | The server, its refusals and gates, the `Environment ID` and `Capacity`, the OSC 8 discovery, the link, the SIGKILL lockout | The server is gone |
| 17–18 | The cross-container lock, and the Feature's `.claude.json` writes | Nothing is shared, and nothing is seeded |
| 19 | `CLAUDE_ENV_FILE` | Secrets reach the session through its environment (below) |
| 20, 22 | `DISABLE_AUTOUPDATER`, the pin, step 7's version check | Decision 6 |

With them go the identity watch's helpers and `claudeimage` (`auth status` runs in the workspace's own
container), the `login`, `refusals`, `hangs` and `discovery` corpus, and the bump ritual.

**Two costs of auto-update:**

- **No hash pin.** The bytes come from Anthropic's updater.
- **An update can land during a live session.** Accepted, since Anthropic's updater must already
  handle several sessions on one config. Spike 11 watches for it, and for where the updater installs
  in the container.

### What this does to #217

This **supersedes #217's plan**. None of its stages is needed: the binary tripwires, the canary, the
gate's "second look", the hooks and the prelude canary all guarded assumptions this mode no longer
makes. Its *expiry unknown* goes along with the countdown. The one idea carried over is a terminal
the operator signs in through, here broadened to all of first run.

### Secrets: from per command to per session

The wrapper fetches secrets once, when the session starts, and `claude` and every Bash command it runs
inherit them. Today's server launch line already does this; what changes is that `CLAUDE_ENV_FILE` is
no longer set.

- **The trade.** A changed secret reaches a session only at *Restart session*, which resumes the
  conversation. Values sit in that container's process environment, as today's server's already do,
  and the agent could read them either way.
- **What changes when this is built:** design §10.3's "the environment pulls", the Spike 03 rotation
  row, and CLAUDE.md's two `CLAUDE_ENV_FILE` invariants.
- **What stays:** `drydock-secrets export` keeps its rule: silent on success, with `exit 69` printed on
  failure. A broker outage fails the session's start loudly, in the pane.

## Security

**Config isolation, not isolation.** Separate configs remove the shared-volume path, so no workspace's
hooks, MCP servers, plugins or skills are another's inputs. What still links workspaces:

- **The Anthropic account.** Every credential is a login of the same account. The app types turns into
  the account's Remote Control sessions, so one stolen credential very likely can too (**unmeasured**).
  An agent holding workspace A's credential could then prompt B's agent, gated only by B's permission
  mode.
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
  logged, stored or made an event. Drydock keeps no output buffer; the scrollback is tmux's, inside the
  container. The canary sweep gains a typed canary.
- **Framing and lifetime.** The terminal is a page of the UI, never framed. Relays are capped per
  workspace and per session, and close on sign-out, stop and delete. Opening one writes an audit event.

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
- **Sign-in state.** `claude auth status --json` runs by `docker exec` in the workspace's container at
  each start, after each *Sign in* session ends, every six hours, and on *Check now*. Each check is one
  exec. The container could fake its own answer, which harms only its own card. A stopped workspace
  shows its last state, dated. There is no fleet banner and no fleet override (frontend §6.6). Each
  login lapses on its own schedule, with no advance warning (decision 6).
- **Observation.** The card's session state is `tmux has-session -t drydock`, read in the same exec.
  Nothing reads the pane's text.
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
touch a real Claude login.

1. **The phone terminal: done.** The owner is satisfied ([report](../spikes/11-phone-terminal.md)):
   prefer the server renderer, and type in portrait. Owed: a live conversation at phone width (R6).
2. **H: several logins on one account.**
   - Does a new login revoke or degrade the others? Is there a limit?
   - Does removing a volume without a logout leave a grant that matters?
   - Can workspace A's credential list or send to workspace B's session?
3. **H: two containers, each with its own config, each running `--remote-control`** for an hour,
   across a refresh in each.
4. **H: *Sign in*.** Does plain `claude` in the workspace folder on an empty volume ask the theme, the
   login and the trust in one pass? Does `auth status --json` then say `loggedIn: true`? Does a later
   `--remote-control` start without hanging? `auth status`'s answer on absent and blanked files can be
   measured account-free (Spike 01's matrix).
5. **H: `--session-id <uuid>` with `--remote-control "<name>"`.** Are they accepted together? Does the
   app list the session under that name?
6. **H: resume.** Run *End* (SIGTERM), then `--resume <uuid> --remote-control`. Repeat after a SIGKILL,
   a `docker restart`, and a rebuild that keeps the volume. Check each time:
   - the same app session;
   - the conversation intact;
   - **the local transcript's records, compared before and after**, since Spike 10 #5 saw a server
     restart rewrite a transcript;
   - and, after a `/clear`, what a resume by the stored id reopens.
7. **H: an update during a live session.** Let the updater run, or install a newer version, while a
   session is live. Does the session carry on? Does a resume work across versions? Where does the
   updater install in the container, and what does a rebuild do to it?
8. **H: secrets by environment.** A Bash command sees the session's secrets with `CLAUDE_ENV_FILE`
   unset. A broker outage fails the start with `69`, shown in the pane.
9. **H: sub-agent worktrees** in the session: where they live, the `drydock/` push guard, and what
   stop, rebuild and delete do to them.
10. **H: the laptop.** `tmux attach` from VS Code's attached terminal while the phone is connected:
    resizing, and typing from both at once.

The pid-namespace question is **moot**: each config belongs to one container, as on a laptop.

## A staged path

1. **The relay**, with the server-side renderer: *Sign in* and *View session*, the `POST` and SSE
   routes, and the redaction canary.
2. **The mode**, behind the instance switch, refused while any workspace exists. It brings:
   - the per-workspace volume, removed on delete;
   - the Feature's wrapper and tmux, with `CLAUDE_ENV_FILE`, `DISABLE_AUTOUPDATER` and the pin gone;
   - *New*, *End* and *Restart session*, with `claude_session_id`;
   - the `auth status` gate.
3. **Retire the shared mode** once the owner has switched. That removes the server supervisor,
   `internal/login`, the classifiers but `auth status`, the corpus, `claudeimage`, the identity
   watch's helpers and the bump ritual, and rewrites §7–§8, §10.3, §11, §13 and CLAUDE.md's invariants.

Spike 11's items 2–7 come before stage 2 ships.
