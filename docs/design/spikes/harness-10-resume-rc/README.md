# Spike 10 harness — hand a phone conversation to a laptop terminal

Answers: *can a terminal in the workspace's container take over a conversation started from the
Claude app against the `claude remote-control` server, with its history, and keep it usable in the
app?* Report: [`../10-resume-rc-handoff.md`](../10-resume-rc-handoff.md).

Built on [Spike 06's harness](../harness-06-attach/): `setup.sh` is Spike 06's (behind a refusal of
a scratch that is the real config or `$HOME`), `lib.sh` sources Spike 06's `lib.sh` with the names
changed (the private tmux server is `dd-spike-10`, the server's sessions are `ddspike10-…`) and
Spike 08's token guard and a final process sweep added, and transcripts are read with Spike 06's
`tree.mjs`. Needs `claude` on `PATH` (override with `CLAUDE_BIN=`), `tmux`, `jq`, `git`, `node`.
Every live mode starts real Remote Control sessions on the signed-in account and sends at most ten
one-word turns. No container is started: every process runs on the host under `env -i`, as in
Spike 06.

```sh
cd docs/design/spikes/harness-10-resume-rc
./setup.sh /tmp/s10a && export S=/tmp/s10a   # a fresh scratch per handoff/picker/takeover run
./run.sh cli        # result 1: the flags, the bridge's history-upload and backfill-refusal strings,
                    #   what --fork-session strips (no session started)
./run.sh handoff    # results 2-6: (a) --resume <id> --rc, (b) + --fork-session, (c) --continue --rc,
                    #   (d) --resume then /remote-control, (e) after the server's SIGTERM, (e2) the
                    #   server restarted beside it, (f) a second --rc while (e) holds it
./run.sh ids        # result 7: from Drydock's session_… id to the local id --resume takes
./setup.sh /tmp/s10b && S=/tmp/s10b ./run.sh picker     # result 3: --resume --fork-session --rc, no id
./setup.sh /tmp/s10c && S=/tmp/s10c ./run.sh takeover   # result 6 alone: (e), then (f) beside it
./setup.sh /tmp/s10d && S=/tmp/s10d ./run.sh worktree   # result 8: a `claude -w` worktree's
                    #   conversation resumed from elsewhere, with and without --fork-session
for s in /tmp/s10a /tmp/s10b /tmp/s10c /tmp/s10d; do S=$s ./reap.sh || break; done   # must print "reaped"
rm -rf /tmp/s10a /tmp/s10b /tmp/s10c /tmp/s10d   # they hold a live refresh token; only after reap.sh
./selftest.sh       # the harness's own checks, offline (no login, nothing started): "selftest: ok"
```

The human modes, `handoff` with `WAIT_APP` and `h35`, are under [The human steps](#the-human-steps-h1h5).

Run the modes one at a time: they share the `dd-spike-10` tmux server, and each starts by reaping
it. `handoff`, `h35`, `picker` and `takeover` refuse a scratch whose server session already has turns: the
server's local session id is stable across restarts on one config, so a second run would measure a
used conversation (the first draft of this harness did, once). `ids` and `cli` can share a used
scratch, and so can `worktree`, but its picker rows (i) and (j) then print `NOT MEASURED`: the
picker's cursor starts on whatever conversation is newest, so they need a fresh scratch.

Each mode writes its logs to a fresh `$S/run/<mode>/` (tmux `pipe-pane` captures and `--debug-file`
logs) and prints the lines its result rests on.

## The human steps (H1–H5)

Only the app can send a turn into a server session or say where a session is listed, so the
unattended `handoff` seeds the history through a terminal that `--continue` opened on the server's
pre-created session (a stand-in, and labelled one in the report). Two modes put the owner at the
app instead, each on a fresh scratch:

```sh
# H1, H2, H3, H4, with (c)-(f) after them: the whole hand-off (the owner's first run, 2026-12-10)
./setup.sh /tmp/s10h && S=/tmp/s10h WAIT_APP=300 ./run.sh handoff
# H1 (to seed the history), H3, the archive check and H5, and nothing else: what that run left owed
./setup.sh /tmp/s10i && S=/tmp/s10i WAIT_APP=300 ./run.sh h35
S=/tmp/s10i ./reap.sh   # must print "reaped"; only then rm -rf /tmp/s10i
```

Each step the owner does is a framed `HUMAN STEP` banner with a terminal bell, saying which session
to open **by the name the app shows**, what to send, and how long there is (`WAIT_APP` seconds). The
token guard counts the waits: `handoff` waits at most four times, `h35` six (its typed answers
included), so with `WAIT_APP=300` they need the copied token's margin plus 35 and 45 minutes.
`WAIT_APP` on any other mode is refused, and so is `h35` without it or without a terminal on stdin
(it asks the owner to type what the app shows).

**Naming a session.** The server's pre-created session is called `ddspike10-<two words>` only until
its first message: the server then renames it to that message's text (its debug log:
`[bridge:title] derived title for session_…: Remember the word QUOKKA…`), and the app shows that.
The hand-offs are named `ddspike10a`, `ddspike10b`. The owner's first run sent H3's turn into
`ddspike10a` because the run named the original by its first name. Every banner now names the
original by the derived title the server logged ("Remember the word QUOKKA…", the run prints it in
full) and says which name is **not** it, and H3 checks where the turn went (below).

- **H1.** The banner gives the environment link and the session's first name. Send *Remember the
  word QUOKKA<n>. Reply with exactly APP1 and nothing else.* (the run prints the exact marker). The
  run continues when that turn lands in the server session's transcript, and prints the title the
  app now shows. It then prints what the server's process left in the transcript (`bridge-session`
  records, its app session id). The risk is a **foreign binding**: the binary refuses to upload a
  resumed conversation's history when it finds one (`Persistence backfill suppressed (… foreign
  binding)`, `[persistence-sync] Refusing backfill: foreign binding …`). If (a)'s or (b)'s bridge
  lines show either, the hand-off's app session starts empty, whatever the terminal recalls.
- **H2** (`handoff`). After `(a) claude --resume <id> --rc` starts, the banner gives its app session
  URL (named `ddspike10a`). **Record:** is it listed in the server's environment or under **"Remote
  Control"**; does it show the earlier `APP1` turn and the marker (the bridge said `Flushing N
  history events`)? Then send *Reply with exactly APP2 and nothing else.*; the run waits for it in
  the terminal, then types `TERM2` there. **Record:** does `TERM2` show in `ddspike10a`, and in the
  original?
- **H3** (`handoff` and `h35`). With (a) still holding the conversation, open the **original**,
  titled *Remember the word QUOKKA…*, not `ddspike10a`, and send *Reply with exactly APP3 and
  nothing else.* The run reads where it landed: the server's session process logs an inbound
  `event_type=user`, and (a)'s bridge logs `Injecting inbound user message: … APP3`. The second
  prints **`H3 NOT MEASURED`** (re-run `h35` on a fresh scratch). On the first it prints the shared
  transcript as a tree (two leaves = the file forked: two writers on one conversation) and whether
  `APP3` reached the terminal (expected: no); `h35` then asks what the app shows in each session.
- **H4** (`handoff`). Same as H2 for `(b) --resume <id> --fork-session --rc` (`ddspike10b`, `APP4`,
  `TERM4`). Do **not** archive the original here: (c)–(f) still use it.
- **The archive check** (`h35`). With (b), the recommended hand-off, live, the banner asks you to
  archive the original (by its title; not `ddspike10b`) and to type what the app did. The run
  prints the server's `Capacity: N/4` before and after (it polls 30 s for a change), whether the
  original's session process is still alive, the server's sessions, and both debug logs since.
- **H5** (`h35`). The banner asks you to start a **new** session in the environment (the server
  spawns it, `--spawn worktree`) and send *Remember the word WOMBAT<n>. Reply with exactly OK5 and
  nothing else.* There is no shell step: the run finds the session by its marker, prints its
  registry row (`cwd`: where the server put it), its `worktree-state` records and `git worktree
  list`, then itself runs `claude --resume <its id> --fork-session --rc` from that `cwd` (`h5w`)
  and from the clone (`h5c`), each with where it runs, whether it recalls `WOMBAT<n>` and whether
  it descends from the session (as `worktree` (g)/(h) did for `claude -w`). A trust menu at either
  is reported and left unanswered (it answers Spike 02's open question F). It asks you where the
  app lists `ddspike10h5w` and whether it shows the `WOMBAT` turn.

Not built yet, and owed (the report's *Owed*): archiving H5's spawned session while h5w is still
running in its worktree (the bundle says a clean worktree is then removed from under it), and a
server stop with one commit in a spawned worktree (the bundle says it is kept).

`h35` keeps every answer typed at a prompt in `$S/run/h35/answers.txt` and prints them at the end,
with any escape sequence the terminal answered into the prompt dropped (the owner's 2026-12-11 run
recorded two answers starting `ESC[?1016;2$y`, a DECRQM report).
Let the run finish (it reaps what it started), run `reap.sh` and see it print `reaped`, and only
then delete the scratch.

## The files

- `setup.sh <scratch> [source-config]` runs Spike 06's `setup.sh`: `<scratch>/ws` (a git repo with
  one commit) and `<scratch>/cfg` seeded like the shared volume (credential, `oauthAccount`,
  `remoteDialogSeen`, trust for `ws`, plus `hasCompletedOnboarding`, which the Feature does not
  write). The source config is only read.
- `lib.sh`, sourced: the scratch refusal, Spike 06's helpers renamed, Spike 08's `token_guard`,
  `sweep_cfg` and the `reap` that ends with it, plus `ask` (the history test, read from the
  transcript), `bridge` (the bridge's own debug lines) and `gained`; for the human steps,
  `srv_title` (a session's first and derived titles, from the server's debug log), `since` (a
  debug line after a moment), `banner` and `typed` (a typed answer without escape sequences or
  control bytes).
- `run.sh <mode>`, the modes above, with `variant` (start a hand-off terminal and report it),
  `takeover_watch`, and the human steps' `h3`, `archive_check`, `h5`/`h5fork` and `answer` (a typed
  line, bounded by `WAIT_APP`, kept in `answers.txt`); `reap.sh`, the same reap and sweep from
  outside a run, non-zero if anything survives.
- `selftest.sh`, offline: `srv_title`, `since` and `banner` on debug lines shaped as `2.1.289`
  writes them, `typed` on the escape sequences a terminal sends (beside plain answers), and
  `run.sh`'s `h35` refusals, each beside a positive control that reaches the token guard. Each
  negative was watched failing with its guard removed.

## Traps worth knowing if you edit this

All of Spike 06's (its README), and:

- **The scratch must be a scratch.** `setup.sh` and `lib.sh` refuse, before anything is created or
  deleted, an `S`, `CFG` or `SHOME` that is, is inside, or contains the real config (`~/.claude`, and
  `$CLAUDE_CONFIG_DIR` when set), and an `S` or `SHOME` that is `$HOME`, compared after
  `readlink -m`.
- **The token guard.** The scratch config holds a copy of the owner's live refresh token. `setup.sh`
  refuses unless the access token's `expiresAt` is at least `TOKEN_MARGIN_MIN` (default 60, floor
  30, whole numbers only; `is_uint` before any arithmetic, every check `[ ok ] || refuse`) minutes
  away; every mode refuses unless it is that margin **plus the mode's own minutes** away (Spike 08's
  guard: 15 per mode, and a further `4 × WAIT_APP` seconds rounded up for `handoff`, `6 ×` for
  `h35`), so no run reaches Claude Code's refresh window. `WAIT_APP` is validated the same way.
- **Nothing keeps the token after a run.** `reap` (the end of every mode, and `reap.sh`) finishes by
  sweeping `/proc` for any process whose environment carries `CLAUDE_CONFIG_DIR=$CFG` — a server's
  session child, a tool a session ran, a resume typed by hand — SIGTERM, SIGKILL after 20 s,
  each pid printed. Only processes carrying the scratch's config are touched. Run `reap.sh` before
  deleting the scratch.
- **The screen is not evidence of an answer.** A resumed session redraws its history, so the last
  `●` line on screen can be an earlier turn's answer while the question went nowhere. In the first
  run `/remote-control` on a session that already had Remote Control opened a panel (*Disconnect
  this session / Show QR code / Continue*) that swallowed the next line typed. `ask` reads the answer
  from the transcript instead, only a record written after the question, and `(d)` sends `Escape`
  after the panel.
- **A conversation remembers its app session.** Once a terminal held Remote Control on it, the
  transcript carries `bridge-session` records, and any later `--resume`/`--continue` of it —
  even without `--rc` — reattaches that app session. So the variants are not independent: `(c)`,
  `(d)`, `(e)` and `(f)` reattach what `(a)` or `(b)` minted, and the report reads them that way.
- **A server restart rewrites its session's transcript.** The restarted server's session process
  rebuilds the local transcript from the cloud's copy of its app session (`Hydrated N foreground
  entries from CCR v2 internal events`), and what other processes wrote to that file (a hand-off's
  turns, its `bridge-session` records) is gone. With the stand-in's history the cloud copy is empty
  (`Hydrated 0`) and nothing visible changed, which is how the first runs missed it. `handoff`
  prints the hydrate line and the transcript's records across (e2). So `(f)` measures a take-over
  only when the restart left (e)'s `bridge-session` record in place.
- **A session is renamed by its first message.** See *Naming a session* above: name sessions to the
  owner by what the app shows, never by the server's first name.
- **The server removes a spawned session's worktree when it stops** (and its branch), if the
  worktree has no changes: after `h35`, `git worktree list` shows the clone alone. Its transcripts
  stay, under the removed worktree's project directory. Read H5's location from the server's debug
  log (`Created agent worktree at:`), not from the clone afterwards.
- **A resumed conversation writes the file it started in**, not `projects/<cwd>/`: `ask` finds the
  newest `projects/*/<id>.jsonl`.
- **`claude -w` locks its worktree** with its pid (`git worktree list` says `locked`); the cleanup
  uses `git worktree remove -f -f`, on this harness's own scratch only.
- **Signals.** `run.sh` traps `TERM`/`INT`/`HUP` so its `EXIT` trap reaps after a `timeout`, and
  `reap` holds those signals off while it runs, so a second signal cannot start a reap inside the
  first. A run killed with `SIGKILL` leaves its panes, and `reap.sh` stops them (the server pane
  last, `SIGTERM` first) and sweeps. Nothing is signalled but the private `dd-spike-10` tmux
  server's panes and processes carrying the scratch's `CLAUDE_CONFIG_DIR`.
- **`ask` waits a second after taking its start time**, since `now` has one-second resolution and an
  earlier answer in the same second would otherwise count as the reply.
