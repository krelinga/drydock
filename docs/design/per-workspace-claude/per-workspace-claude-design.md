# One Claude Code per workspace

**Status: an exploration for the owner. Nothing here is built, and nothing here is measured that a
spike did not already measure.** It writes up a shape the owner proposed, checks it against the
invariants, the spikes and [#217's inventory](../claude-updates/claude-updates-design.md), and
ends in a spike plan (Spike 11) and a staged path.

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

- **Version tolerance.** #209 and #217 found Drydock's silent failures in what it scrapes and shares.
  Of #217's seven silent rows, this shape removes the session discovery (#14, #15), the
  cross-container lock (#17) and the `.claude.json` write race (#18). #17 is the only one that costs
  more than a wrong card: a refresh-lock change between two versions blanks the credential **for the
  whole fleet**. With one config per container, two versions never share a lock, so the worst a bad
  version does is sign out the workspaces that run it. That is the change that makes following
  upstream thinkable.
- **The phone-to-laptop goal.** Spike 10's answer is a copy with its own app session: the phone's
  session stays live and holds a capacity place until archived. With tmux there is one process and
  one conversation, and the laptop is a second tmux client of it.
- **Isolation.** The shared volume is why workspaces are one trust domain ([Spike 08](../spikes/08-bg-rc.md),
  design §13): a hook, MCP server, plugin or skill one workspace writes there very likely runs in
  every other's Claude Code. Separate configs remove that path.

## What happens to each Claude Code dependency

#217's inventory, row for row. **Removed** means Drydock no longer depends on it. **Changed** means a
different dependency replaces it. **Kept** means unchanged.

| # | Surface (#217) | Fate | What replaces it |
|---|---|---|---|
| 1–3 | Authorize URL, login prompts, code shape | **Removed** | A human reads the terminal. `ClassifyLogin`, `ValidateCodeShape`, the `login` corpus and `internal/login` go |
| 4 | `auth login --claudeai` and its non-echo | **Removed** | Whatever `claude` shows on first run; echo is now about what the relay keeps (see *Security*) |
| 5, 6, 8 | `auth status --json`, the credential file, the tombstone | **Kept, per workspace** | The identity check reads each workspace's volume instead of one |
| 7 | `refreshTokenExpiresAt` | **Kept, per workspace** | One countdown per card. Still silent if renamed: #217's *expiry unknown* hardening applies |
| 9 | `remote-control --spawn worktree --capacity` | **Changed** | `claude --remote-control [name]` (in `--help`; `--rc` is its hidden alias, so use the long name), and `--resume <id>` after a crash |
| 10 | The four refusal phrases | **Removed** | No folder registration, so no `already served` (Spike 06 #5, #7). What is left is a process that exits |
| 11 | Gate prompts | **Removed as a scrape** | The operator answers trust and the theme picker in the terminal, once per volume. Unanswered, they hang where no one sees (below) |
| 12 | Gate keys the Feature writes | **Removed, or kept by choice** | `remoteDialogSeen` is not consulted by `--remote-control` (Spike 06 #8). `oauthAccount` comes from the workspace's own login. Pre-seeding trust is optional |
| 13 | `Environment ID`, `Capacity` | **Removed** | No serving gate, so no 90 s hang stop and no endless restart |
| 14 | OSC 8 session ids | **Removed** | One conversation. Its link is below |
| 15 | `?environment=` link | **Changed** | `claude.ai/code/session_<id>`, from a file (below). Still a URL scheme Drydock assumes |
| 16 | SIGTERM deregisters, SIGKILL locks the folder | **Changed** | No lockout after either signal (Spike 06 #7). SIGTERM still preferred: it archives the app session cleanly (`Torn down (archive=200)`) |
| 17 | `.oauth_refresh.lock` across containers | **Removed as Drydock's concern** | Processes in one container still share it, as on a laptop |
| 18 | `.claude.json.lock` | **Removed** if the Feature stops writing `.claude.json`; **kept** if it still seeds trust |
| 19 | `CLAUDE_ENV_FILE` per command | **Kept** | Unchanged. The secrets prelude is the largest silent risk left |
| 20 | `CLAUDE_CONFIG_DIR`, `DISABLE_AUTOUPDATER` | **Kept / a choice** | The config variable stays. Whether the updater stays off becomes a decision, not a safety rule (open question 6) |
| 21 | The five Remote-Control-disabling variables | **Kept** | `drydock-preflight` unchanged |
| 22 | `claude --version`, manifest, npm | **Changed** | Step 7 no longer needs one exact version, since nothing parses output. `claudeimage` survives only if the identity check still needs it |

**The undocumented behaviour that remains:**

- **Supervision by tmux.** This is not Claude Code. tmux's `list-panes -F '#{pane_dead} #{pane_pid}'`
  formats are tmux's documented interface. Nothing reads the pane's text.
- **Which conversation to resume.** Resume by id, never `--continue`: Spike 06 #2 and #4 show
  `--continue` landing on another process's conversation and silently re-enabling Remote Control on
  it. The id has a **documented** source: a `SessionStart` hook gets `session_id` and `source`
  (`startup`, `resume`, `clear`, `compact`), so a Feature hook can write the current id to a file on
  the volume, and the hook also follows a `/clear`. The alternative is `sessions/<pid>.json`, which is
  undocumented. That a resume by id **reattaches the same app session** (`Reattaching to persisted
  bridge session`) is measured but undocumented (Spike 06 #7, Spike 10 #5). If it stops, the result is
  a new app session and a changed link, which is loud enough.
- **The card's link.** The app session id is in no documented output. It is printed once, as plain
  text with no OSC 8 (Spike 06 #6), so §8's rule rules out scraping it. `sessions/<pid>.json`'s
  `bridgeSessionId` is per process, written by Claude Code and not the model, and **undocumented**.
  The fallback is to link to `claude.ai/code` and let the app's list do the rest, the way §15.3
  already links out.
- **The gates.** If the trust record or the onboarding keys go missing, for example after a rebuild
  moves the workspace folder, the restarted process **hangs** on a menu in a pane nobody is watching
  (Spike 06 #8). If `oauthAccount` is missing, it **runs without Remote Control** with one stderr line
  (Spike 06 #8). Neither is detectable without reading the pane. What makes this acceptable is the
  shape itself: the phone shows *offline*, and the web terminal is one tap away from the menu.
- **The prelude** (#19) and the **credential's shape** (#5–#8), as today.

So the bump ritual shrinks to Spike 03 (the prelude), the identity shapes, and a smoke test of
`--remote-control` resume. Spikes 00 and 01, the `discovery`, `refusals`, `hangs` and `login` corpus,
and Spike 09's `bump` stop being preconditions.

## Security

### What per-workspace configs restore, and what still links workspaces

Separate configs remove the shared-volume path: no workspace's hooks, MCP servers, plugins, skills,
user `CLAUDE.md` or `--bg` roster are another's inputs. §13's threat model could then read
*workspaces are isolated from each other's Claude Code, but not from these*:

| Still shared | Why it links workspaces |
|---|---|
| **The Anthropic account** | Every workspace's credential is a login of the same account. One stolen refresh token very likely reaches the account's other Remote Control sessions through Anthropic's API (**unmeasured**). Isolation covers config and code, not the account |
| **The docker group and Drydock** | Unchanged: the Drydock process is host root (§13.4) |
| **Host-access approvals** | A running `privileged` workspace is host root, and the host holds every volume. While one runs, isolation is gone, as today, but only for code running in *that* workspace, not every workspace through a hook |
| **VS Code attach** | The accepted laptop risk (Spike 05 #5): code in an attached container reaches the laptop and its SSH key. Unchanged |
| **Docker's network** | Workspace containers are likely on one bridge and can reach each other's listening ports (**unmeasured** for `devcontainer up`'s defaults). Not a Claude Code path, but the next thing a "workspaces are isolated" claim would have to answer |

### The web terminal against the invariants

**What it is.** A relay: browser ↔ Drydock ↔ a PTY from `subproc.StartPTY`, which runs
`docker exec -it -u <remote user> <container> tmux attach -t drydock`, found by label like every
exec. Drydock holds bytes in flight and nothing else.

| Invariant | How the terminal keeps it |
|---|---|
| Auth around the whole mux | The routes are in the route table like any other, so the meta-tests cover them |
| Scope | **`session` only, never a token.** A shell is more than any token scope grants. The extension gets no terminal; it has VS Code's |
| Exact `Origin` | The gate checks `Origin` only on `Mutating` routes (`internal/api/gate.go`), and a websocket upgrade is a `GET`. A websocket would need an `Origin` check on the upgrade, a new branch in the gate, and the meta-tests extended to cover it. The alternative needs no new mechanism: **output over a dedicated SSE stream, input as `POST`s of keystroke batches.** Each input is then an ordinary mutating route with the existing check. #217 proposed a `POST` per line, which suits a login prompt but not Claude Code's TUI: Esc, arrows, Shift-Tab, Ctrl-C, slash menus. A batch of raw keystrokes, flushed every ~20 ms, works for both |
| Only the SSE stream subscribes | The terminal stream is not an event-log subscription. It is a second, transient stream fed by the relay, as #217 said of the login screen. The overall design must say so |
| CSP (`style-src 'self'`, no `unsafe-inline`) | xterm.js renders on the client. Whether its renderer injects `<style>` elements that the CSP blocks is **unchecked**; a canvas or WebGL renderer may avoid it. A server-side emulator sending text rows needs no client library, but it drops colour and cursor and makes Drydock own a VT parser. The phone prototype (below) decides this, and the CSP stays as it is unless the owner chooses otherwise |
| No framing | The terminal is a page of the UI. No iframe, and no change to `frame-src` or `frame-ancestors` |
| Redaction | Everything typed passes through Drydock: the login code, anything the operator pastes. It travels in `POST` bodies, never in a path or query, so Caddy's log never holds it. It is never logged, never an event, never stored. Buffers are dropped as soon as they are written to the PTY, and zeroed where Drydock owns the bytes. Output is not kept either: no ring buffer, unlike the supervisor's. Scrollback lives in tmux, inside the container, with the credential it already holds. The canary sweep gains one test: type a canary, then grep the tree, the database and `cmdline` |
| Bounded | A fixed number of relays per workspace (say 4) and per session. Each closes on sign-out, on *Sign out everywhere*, and on stop or delete, as preview websockets do today (PF §13.4) |
| Visible | Opening a terminal writes an event (`terminal.opened`, with the device but no content), so a shell opened from a stolen session shows up in the activity feed |

**What a stolen UI session gains.** Today it can create, approve, restart and delete. It cannot run a
command of its choosing in a container, and it cannot read a Claude credential. With the terminal it
gets **a shell in every running container**: each repository's token through its broker socket,
each workspace's granted secrets, and each workspace's Claude credential, which is a login to the
owner's account. Through any workspace with host access approved, it also gets the host. That
widens §13.4's first row. The agent already has all of this *in its own workspace*, but the session
gets it for every workspace at once. Mitigations, in order of cost:

- an instance flag (`--web-terminal`, off by default);
- the audit event above;
- an idle close;
- possibly a re-auth for the terminal alone, which §15.3 declines for destructive routes. That is
  open question 3.

## Operations

- **A login per workspace.** On a fresh volume, the tmux pane's `claude` shows the first-run
  screens. The operator opens the web terminal and answers the theme, trust and login (URL, then
  paste the code). Whether `--remote-control` comes up in the same process after a login made in it,
  or needs `/remote-control` or a restart, is **unmeasured** (Spike 11). Each workspace's login lapses
  on its own schedule. If logins last thirty days (§15.1, open), N workspaces cost about N sign-ins a
  month, and a workspace stopped past its login's end comes back signed out.
- **The identity watch becomes per card.** The same check, per volume: `absent`, `blanked`,
  `expiring`. There is no fleet banner and no fleet override (frontend §6.6); each card says *Signed out: open
  the terminal to sign in*. A blank no longer takes the fleet down, so the rule *a fault with one
  cause gets one message* applies per workspace.
- **The volume.** It is named `<prefix>-claude-<ulid>` and labelled `<prefix>.claude-config=<id>`.
  §6 step 4 makes it (local driver, owner set by today's helper, network filesystems refused).
  Rebuild keeps it. Reconciliation finds it by label: it adopts an orphan container's volume and
  leaves a volume with no row alone, since it never removes anything. **Delete removes it**, the one
  exception to "nothing removes a Claude volume", and first runs `claude auth logout` in the
  container, best effort. Whether a logout revokes the grant on Anthropic's side or only blanks the
  file is **unmeasured**. The delete's confirmation should say that the conversation history goes
  with the volume.
- **Supervision.** A Feature script in the tmux pane runs the prelude
  (`eval "$(drydock-secrets export || echo exit 69)"`) and then execs `claude --remote-control
  <repo>`, adding `--resume <id>` when the hook's file names an id. Drydock's supervisor shrinks to
  three jobs: make sure the tmux session exists after step 7, read `pane_dead`, and restart with
  today's backoff (2 s to 60 s, six crashes in ten minutes, then *degraded*). A clean `/exit` is not a
  crash. Whether it restarts or waits for the operator is open question 4. Stop is SIGTERM to the
  pane's pid, then the container, as today.
- **A new conversation.** A card action, *New conversation*: SIGTERM, clear the id file, start
  without `--resume`. The old app session is archived by the SIGTERM. In the terminal, `/clear` does
  the same in place, and the hook records the new id. Whether the app can `/clear` or start a new
  conversation in a Remote Control session is **unmeasured**. Spike 06's H2 found the app offers no
  new session under *Remote Control*.
- **The card.** It carries the session link from `bridgeSessionId` when the owner accepts that file,
  `claude.ai/code` otherwise, plus *Open terminal*, a copyable `tmux attach -t drydock` for the
  laptop, and the login state. **Capacity** has nothing to count: one conversation, and sub-agents
  run inside it. The container cap stays Drydock's only knob. Without a count, *stop* is less
  informed; at most, a *busy* hint could come from a `Stop` hook or `PostToolUse` hook timestamp
  (documented hooks; not designed here).
- **Coexistence and migration.** The layout is a column on the workspace (`claude_layout`, `shared`
  or `own`), with an instance default for new workspaces, so one workspace can move first. Moving
  one is a rebuild that mounts the new volume, then a sign-in in the terminal. Its server sessions
  stay in the app until archived and are not copied across. While both layouts exist, Drydock carries
  both code paths: the server, the handshake and the classifiers for `shared`, and the tmux path for
  `own`. Once no workspace is `shared`, those are deleted. The shared volume is left in place,
  because Drydock never removes it, and the runbook says how to remove it by hand.

## Compared

| | Today | #217 staged | Spike 09 split | This proposal |
|---|---|---|---|---|
| Logins | one for all | one for all | one for all | one per workspace |
| Conversations per workspace | up to 4, on the server | up to 4 | 1 per `--bg` job | 1, with sub-agents |
| Phone to laptop | a fork (Spike 10), the phone's copy left to archive | same | `claude attach`, same conversation | `tmux attach`, same conversation |
| Isolation between configs | none (one trust domain) | none | yes, but one shared credential | yes; the account is still shared |
| Fleet-wide blank | yes | yes, at most once per bad version | yes (shared credential) | no: per workspace |
| Undocumented surface | 22 rows | 22, half made loud | today's plus `CLAUDE_SECURESTORAGE_CONFIG_DIR` and seeding | the prelude, the identity shapes, resume reattach, and the link file if chosen |
| Login parsing | `ClassifyLogin` | a relay of the login only | `ClassifyLogin` | none: a general terminal |
| New attack surface | none | a login relay | a guard `-e` rule | a shell for the UI session |

## Spike 11

Measured on Drydock's own test stack (DinD, real `devcontainer up` with the Feature, `test/container`'s
fixtures) where possible. Steps marked **H** need the owner at the Claude app or a real login. Agents
never run them, since an agent never touches a real Claude login.

1. **How the terminal looks and types on the phone.** This is the owner's first priority and the
   biggest unknown. A separate agent is building a runnable prototype for it now,
   **`harness-11-phone-terminal`**: real and replayed Claude Code output, rendered by xterm.js and by
   a server-side view side by side, reached from the phone through Drydock's preview front door.
   Measure readability at 360 px (Claude Code's TUI at roughly 40 columns), the virtual keyboard
   (Esc, arrows, Ctrl-C, Shift-Tab), paste of a 465-character URL and of a code, IME, latency on the
   LAN, and xterm.js under the shipped CSP. The result chooses the client and settles the `style-src`
   question.
2. **H: several logins on one account.** Sign in in two or three containers' own configs, a few
   minutes apart. Does a new login revoke or degrade the others? Is there a limit? Does
   `claude auth logout` in one revoke only its own grant? Does claude.ai list the logins? Spike 09
   assumed one grant's revocation leaves the others alone and did not verify it.
3. **H: two containers, each with its own config, each running `claude --remote-control`**
   concurrently for an hour, across an access-token refresh in each. Both stay reachable from the
   app, and neither signs the other out.
4. **Per-process files across pid namespaces** (`sessions/<pid>.json`, `--bg` state): **moot** once
   configs are separate. Each container is one pid namespace over one config, as on a laptop. This
   needs no step, only a check that nothing is shared by accident: list the files written in each
   volume.
5. **First run in the pane.** On an empty volume, does `claude --remote-control` in tmux show
   onboarding, then login, then come up with Remote Control after the login (**H**), or does it need
   `/remote-control` or a restart? Which keys must survive, so that an unattended restart never hangs?
6. **Crash and resume.** SIGKILL the pane's `claude`, let the wrapper run `--resume <id>
   --remote-control`, and check that the app session, the conversation and the link are unchanged.
   Repeat after `docker restart` and after a rebuild that keeps the volume. Does the `SessionStart`
   hook's `session_id` match `sessions/<pid>.json`'s `sessionId` across `startup`, `resume` and
   `clear`?
7. **H: new conversation and `/clear`** from the app and from the terminal: which app session
   continues, which is archived, what the hook records, and whether the app offers anything new.
8. **H: where the app lists the session** (*Remote Control* or elsewhere), whether
   `claude.ai/code/session_<bridgeSessionId>` opens it on the phone, and what an archived one
   (after a SIGTERM) shows.
9. **Sub-agent worktrees in a `--remote-control` session in the container.** Have the conversation
   spawn a sub-agent with worktree isolation. Where is the worktree (`.claude/worktrees/` in the
   clone, on the bind mount)? Is a trust record needed? Does the branch name meet the `drydock/`
   pre-push guard? What do stop, rebuild and delete do to it? Can the phone see the sub-agent's work?
10. **The laptop.** `tmux attach` from a VS Code attached-container terminal and from SSH plus
    `docker exec`: resize with a phone client attached (Spike 06 #6 saw no bridge change on the
    host), typing from both at once, and a turn from the app arriving while the laptop types.
11. **The prelude in a tmux-launched `claude`**, which is Spike 03's check in the new launch path: a
    command after a broker outage must not run.

## A staged path

0. **Spike 11, phone first** (item 1, under way). Nothing is built before it.
1. **The web terminal, on its own**, behind `--web-terminal`, session-scoped, relaying a shell in a
   workspace's container. It is useful under today's layout too: logging in from it writes the shared
   volume, which would replace #217's login relay.
2. **The `own` layout for one workspace at a time.** This needs the volume, the Feature's tmux
   script and `SessionStart` hook, the small supervisor, and the per-card identity. The server path
   stays for `shared`.
3. **The card**: the link, *New conversation*, delete's logout, and the confirmation copy.
4. **Retire `shared`** once every workspace has moved: the server supervisor, `internal/login`, the
   login, refusal, hang and discovery classifiers and their corpus, the fleet identity banner, and
   §7.1–§8 rewritten. Then decide the updater (option C, or `DISABLE_AUTOUPDATER` off). With no lock
   shared between versions, #217's "cannot be made safe" item 1 no longer applies.

**Recommendation.** Worth pursuing, if Spike 11's first two items come out well. It removes more
undocumented surface than any option in #209 or #217, and it removes the one fleet-wide failure. It
turns *one trust domain* back into isolation, at the price of a login per workspace and a shell
behind the UI password. Use the SSE-plus-`POST` relay, so that the gate gains no websocket branch.
Take the conversation id from the documented hook. Accept `sessions/<pid>.json` for the link only if
the owner wants a deep link more than one less undocumented file.

## Open questions for the owner

1. Is a sign-in per workspace, each lapsing on its own schedule, acceptable in practice?
2. Should delete remove the workspace's config volume, and with it the conversation history? Should
   it attempt a logout?
3. The terminal gives the UI password a shell in every container. Should it be off by default, need
   a re-auth (against §15.3's rule), or neither?
4. After a clean `/exit`, should the pane restart `claude` on its own, or wait for the operator?
5. For the card's link: the undocumented `sessions/<pid>.json`, or a plain link to `claude.ai/code`?
6. Should `DISABLE_AUTOUPDATER` stay on? Under this shape a bad update reaches one workspace, not the
   fleet. But an update under a live session, and where the updater installs, are both still
   unmeasured.
7. Should the layout be per workspace (a migration one at a time, two code paths for a while) or per
   instance (one switch, one rebuild of everything)?
8. Should the Feature still pre-seed trust and onboarding, so that a restart never hangs on a menu?
   That costs keeping the `.claude.json` lock dependency (#18).
