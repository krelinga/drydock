# Spike 11 harness, items 2–10: one Claude Code per workspace

Answers what the per-workspace mode
([design](../../per-workspace-claude/per-workspace-claude-design.md), *Spike 11: what is still
owed*) rests on: several logins on one account, two configs running Remote Control side by side,
*Sign in*'s single pass and the `auth status` gate, `--session-id` with `--remote-control`, resume,
the wrapper's crash budget, an update during a live session, secrets by environment, sub-agent
worktrees, and a laptop `tmux attach`. Report: [`../11-phone-terminal.md`](../11-phone-terminal.md),
*Items 2–10*. Item 1 (the phone terminal) is [`../harness-11-phone-terminal/`](../harness-11-phone-terminal/).

Everything runs in real containers on this machine's Docker (the devcontainer's docker-in-docker is
enough), each with its own `CLAUDE_CONFIG_DIR` on a scratch volume. Needs `docker`, `jq`, `od` and
a terminal.

```sh
cd docs/design/spikes/harness-11-per-workspace
./run.sh offline --dry-run   # the plan of the account-free checks
./run.sh offline             # rows 4.1-4.6, 5.1-5.2, 6.15-6.18, 7.1-7.4, 8.1-8.4: Docker only, about 10 min (plus the first image build)
./run.sh --dry-run           # the owner's plan: every step and every question
./run.sh                     # the owner's run (below): every other row, about 2 h 15 min
./run.sh --soak-min 0        # the same without item 3's hour (about 1 h 15 min)
./run.sh sweep --run <id>    # after a run killed with SIGKILL: remove that run's leftovers (<id>: its record's "Run")
./run.sh sweep               # every run's leftovers; refused while any run's container is running
go test ./docs/design/spikes/harness-11-per-workspace   # the harness's own checks (no Docker)
```

**Runs do not touch each other.** A run removes only what carries its own run id
(`dd-spike-11.run=<id>`), and refuses to start while another run's containers are running, naming
that run. So an offline run cannot wipe an owner's run in progress. `sweep` with no `--run` removes
every run's leftovers, and refuses while one is running unless given `--all-running`.

Each run writes its record to `~/drydock-spike11/runs/<run>-<mode>/record.txt` (`--out` moves it)
**as it goes**: every write re-renders the whole file, so a Ctrl-C, or even a SIGKILL, leaves
everything so far. It holds every row of the report's tables, each with an explicit value (a row
the run did not reach says so), the answers verbatim, and the evidence lines. **Read it before
pasting its rows into the report**: pane text is scrubbed of e-mail addresses and of the account's
e-mail and organization name, but a screen can name you in other ways.

## The owner's run

**Beforehand:** about two and a quarter hours (or one and a quarter with `--soak-min 0`); this
devcontainer; the Claude app on the phone, signed in to the account you will sign the two
containers in to; a browser for the two logins and for claude.ai's settings. The run makes **two
new logins** of that account, one per container, and leaves them unrevoked when it removes their
volumes (decision 2 says Drydock will do exactly that; item 2 measures what it leaves). Revoke them
at claude.ai afterwards if they are listed. It sends about thirty one-line turns.

**Run:** `./run.sh` from this directory, in a terminal. It builds the image, then attaches this
terminal to plain interactive `claude` in container A (*Sign in*): go through the theme, the login
and the trust, then type `/exit`. The same for B. From there on it asks yes/no or short questions,
and tells you when to do something in the app (`DO:`). Steps:

| Step | Rows | What you do |
|---|---|---|
| Sign in A, then B | 4.7–4.14, 2.1–2.4 | the first-run pass in this terminal, `/exit`; four questions; yes/no to forcing a refresh in A (2.3) |
| Shorten the expiry? | 3.1 | yes/no: lets a refresh land inside the soak |
| New session in A and B | 5.3–5.5 | find both sessions by name in the app |
| First turns | 6.1, 6.2, 8.5 | send `APP1` from the app; approve one `printenv` Bash prompt |
| The soak | 3.2–3.8, 10.1–10.4 | `SOAKA1`/`SOAKB1` at the start, `SOAKA2`/`SOAKB2` at the end; meanwhile a second terminal runs `tmux attach` (item 10) |
| Resumes, `/clear`, no-turn session | 6.3–6.14 | three questions about the app |
| Update | 7.5–7.8 | nothing: about 10 min of watching, a line every 2 min, then perhaps `claude update` (up to 10 min) |
| Sub-agent worktree | 9.1–9.5 | approve the sub-agent's prompts until `SUBDONE` |
| Cross-workspace reach | 2.5–2.9 | one question about B's session in the app |
| Outage, logins left | 8.6, 2.10–2.12 | claude.ai's settings before and after cleanup |

**Ctrl-C** at any point ends every session (SIGTERM to the wrapper, so Remote Control archives
cleanly), removes this run's containers and volumes, and writes the record.

## The questions

Every question the run can ask, by id; the record keeps each answer verbatim.

| Id | Question (abridged) | Row |
|---|---|---|
| `Q4.7` | the theme picker shown in the pass? | 4.7 |
| `Q4.8` | the login shown in the same pass? | 4.8 |
| `Q4.9` | the folder trust asked in the same pass? | 4.9 |
| `Q4.10` | anything else before `/exit`? | 4.10 |
| `Q4.13` | B's pass the same as A's? | 4.13 |
| `Q2.3` | force a refresh in A (its `expiresAt` set a minute back, then one `claude -p`)? | 2.3 |
| `Q3.1` | shorten the access-token expiry to now + 10 min? | 3.1 |
| `Q5.3` | asked only if Remote Control is not up: what does the session show? | 4.14 |
| `Q5.4` | A's session listed under its exact name? | 5.4 |
| `Q5.5` | B's? | 5.5 |
| `Q6.2` | the app shows both the terminal's and the app's turn? | 6.2 |
| `Q10.1` | `tmux attach` showed the session, the app kept working? | 10.1 |
| `Q10.2` | a resize redrew correctly? | 10.2 |
| `Q10.3` | typing from both: turns whole and in order? | 10.3 |
| `Q10.4` | anything else with the second terminal? | 10.4 |
| `Q6.7` | after four resumes, still one session with everything? | 6.7 |
| `Q6.10` | the app after `/clear` | 6.10 |
| `Q6.11` | a new conversation from the app: what it offered | 6.11 |
| `Q2.9` | B's session shows the turn A's process sent? | 2.9 |
| `Q2.10` | the Claude Code logins claude.ai lists | 2.10 |
| `Q0.1` | anything else to record | notes |
| `Q2.11` | the same after the volumes are removed (no logout) | 2.11 |
| `Q2.12` | the owner's other logins still signed in? | 2.12 |

## What is real and what is a stand-in

- **Claude Code is real** in every owner row, installed by the Feature's own `install.sh` in the
  image (root-owned under `/usr/local/drydock/claude/<version>/`, as today). The containers' env is
  the per-workspace mode's: `CLAUDE_CONFIG_DIR` on the container's own volume, the broker socket,
  and **neither `DISABLE_AUTOUPDATER` nor `CLAUDE_ENV_FILE`**; nothing seeds `.claude.json`.
- **`drydock-session` is a stand-in for the wrapper**, which nothing ships yet. It follows the
  design's text (the fetch, `--version`, the transcript-based choice of `--session-id` or
  `--resume`, the exit table, consecutive crashes with the 2–60 s backoff, park on the fifth, the
  state file, SIGTERM forwarded) and adds a log and, when `DDS11_DEBUG_DIR` is set (it is, in the
  containers), `--debug-file`. Drydock would start it as the run does:
  `tmux new-session -d -s drydock -c <folder> -- drydock-session <uuid> <name>`.
- **The broker is a stand-in** (`broker-standin` under `socat`, in a container of its own): it
  answers `GET-SECRETS` with two fake values, the run's random `DDSPIKE11_CANARY` and
  `DDSPIKE11_QUOTED` (`it's a value`). The client is the Feature's real `drydock-secrets` and
  `drydock-broker`. One stand-in serves both containers; Drydock has a socket per workspace.
- **`standin-claude` is not Claude Code.** The offline rows about the wrapper (6.15–6.18, 8.1–8.4)
  run it in Claude Code's place, since the question there is the wrapper's behaviour: argv, exit
  status, environment, signals. It needs no account. `fakeclaude` (`internal/claudetest`) replays
  recorded output; nothing here needs a recording, so it is not used.
- **"Rebuild"** is the container removed and a new one started from the same image on the same
  volumes, which is what a rebuild keeping the volume does to Claude Code's files.

## Credentials

- **The harness never reads, prints or copies a credential.** Of `.credentials.json` it reads the
  file's mtime and two timestamps (`expiresAt`, `refreshTokenExpiresAt`), inside the container. Of
  `auth status --json`, `loggedIn`, `authMethod` and whether `orgId` is there; A's and B's `orgId`
  are compared, never recorded; the account's e-mail and organization name are held in memory only
  to scrub them out of pane text. It never captures the sign-in pane, and `--teleport`'s list is
  recorded only as whether A's and B's names are in it.
- **Two writes, each only if you say yes**, both one timestamp: `Q2.3` sets A's `expiresAt` a minute
  into the past, so the next `claude -p` must refresh; `Q3.1` sets A's and B's to now + 10 min, so
  a refresh lands inside the soak. Each is `jq` to a temp file and a rename, inside the container;
  its output goes nowhere. A refresh rotates that login's own token; it is a login of its own, and
  no other config holds a copy.
- **Why 2.3 forces a refresh.** `auth status` and the credential file's mtime are local: neither
  can see a refresh token that B's sign-in revoked on the server, and an unexpired access token
  answers a turn either way. Only a refresh uses the refresh token. Declined, 2.3 reads
  *inconclusive*, never a pass.
- **No `claude auth logout`, anywhere.** Not on the scratch volumes (decision 2 is measured as it
  stands) and never on Drydock's shared `drydock-claude-config` volume, which the run cannot touch:
  every container and volume it creates or removes is named `ddspike11-<run>-<part>` and labelled
  `dd-spike-11=1` (`ours_name` refuses anything else, that volume by name).
- B's transcript is copied into A for row 2.7. A transcript is conversation records, not a
  credential.

## The files

- `run.sh` — the modes; the record goes through `lib.sh`. Sourced with `DDS11_FUNCTIONS_ONLY=1`,
  it defines its helpers and runs nothing.
- `lib.sh` — the pure half: the record store and its rows (`ROWS`, one per report row), the
  verdicts and parsers (`auth_summary`, `gate_open`, `tmux_argv_verdict`, `budget_summary`,
  `tx_kept`, `standin_starts`), the name guard. No Docker.
- `drydock-session`, `standin-claude`, `broker-standin` — POSIX `sh`, installed in the image.
- `Dockerfile` — Debian 12, tmux, the Feature's `install.sh`, the three scripts.
- `harness_test.go` — shellcheck (a positive control first; `DRYDOCK_REQUIRE_SHELLCHECK` makes a
  missing one fail), both dry runs against `testdata/dry-run-*.golden` with a `docker` that fails
  the test if called, the questions here against `run.sh`'s, the record's rows against the
  report's, the parsers, and `drydock-session` run on the host against `standin-claude` and the
  Feature's real `drydock-secrets` (the budget, its reset with a control that parks, the outage,
  End, the transcript choice, a SIGKILL). `DRYDOCK_UPDATE_GOLDEN=1` rewrites the goldens.

## Traps worth knowing if you edit this

- **A pid is not a session.** A restarted container starts its pids again, and a SIGKILLed claude
  leaves its `sessions/<pid>.json`, so the running claude's pid can name a stale row. `rc_up` takes
  the moment of the start and wants a row written since (`startedAt`).
- **The screen is not evidence of an answer** (Spike 10): every answer is read from the transcript,
  from records written after the question.
- **jq's `//` replaces `false`**: `auth status`'s `"loggedIn": false` read through `// "absent"`
  reads as absent. `auth_summary` uses `has`.
- **An asynchronous list gets `/dev/null` for stdin** in a non-interactive shell, so the wrapper
  keeps the terminal on fd 3 and hands it to claude; it runs claude in the background at all so a
  SIGTERM is handled at once rather than after claude exits.
- **A wrapper that exits takes its tmux session with it**, and the pane's last lines with it. The
  design's parked state stays open for that reason; its `69` does not. Row 8.4 follows from the
  stand-in's choice to follow the design's exit table: it shows a design inconsistency, not
  anything about Claude Code.
- **A negative needs its positive control.** The `--teleport` probes (2.5, 2.6) first look for A's
  own session; if that fails, the row reads *inconclusive* (`lib.sh`'s `controlled`).
- **Ctrl-C in an attached terminal reaches claude, not tmux**: a second one quits claude with
  status 0, and the wrapper then ends the session. Detach with Ctrl-b, then d.
- **A slash command needs a trailing space** before Enter (Spike 06): `typeline` sends `/clear `.
- **`docker restart` SIGKILLs everything but PID 1** after its grace period, so row 6.5 is a SIGKILL
  of claude too, not a clean stop.
