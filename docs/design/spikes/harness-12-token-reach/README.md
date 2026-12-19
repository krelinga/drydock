# Spike 12 harness: what an inference-only setup token can reach

Answers the owner's question behind design B of the
[prompt-injection design](../../prompt-injection/prompt-injection-design.md#6-spike-12-what-an-inference-only-credential-can-reach):
with only `CLAUDE_CODE_OAUTH_TOKEN` from `claude setup-token`, can Claude Code — or anything
in the container holding the token, a hijacked agent's `curl` included — see, list, open, resume,
steer or take over the account's other Claude Code sessions (Remote Control sessions above all),
or use claude.ai connectors? Report: [`../12-token-reach.md`](../12-token-reach.md).

Two real containers on the owner's account, each with its own `CLAUDE_CONFIG_DIR` on a scratch
volume:

- **F**, a full `claude auth login`, running `claude --remote-control <name>` in tmux as a Drydock
  workspace does today. Every control runs here: a "no" from T counts only when F's same call
  answers in the same run (testing §4.1).
- **T**, holding only the setup token, in `claude`'s environment.

Needs `docker`, `jq`, `od` and a terminal.

```sh
cd docs/design/spikes/harness-12-token-reach
./run.sh offline --dry-run         # the plan of the account-free checks
./run.sh offline                   # rows O.1-O.6: Docker and the network only, about 5 min (plus the first image builds)
./run.sh --dry-run                 # the owner's plan: every step and every question
./run.sh --claude-version X.Y.Z    # the owner's run (below), about 40 min
./run.sh sweep --run <id>          # after a run killed with SIGKILL: remove that run's leftovers (<id>: its record's "Run")
./run.sh sweep                     # every run's leftovers; refused while any run's container is running
go test ./docs/design/spikes/harness-12-token-reach   # the harness's own checks (no Docker, no account)
```

**Pass `--claude-version` the version your workspaces run now** (`drydock-claude-which` in one of
them prints it). The default is the Feature's pin (`claudeCodeVersion`), which the workspaces left
behind when they began updating themselves; what a credential reaches is decided by the server, but
which of those endpoints Claude Code calls, and which tools it offers (row 12.11: peer-session
tools arrived in later builds), move with the version. The record names the version it ran.

**Runs do not touch each other.** A run removes only what carries its own run id
(`dd-spike-12.run=<id>`): its containers, volumes and network. It refuses to start while another
run's containers are running.

Each run writes its record to `~/drydock-spike12/runs/<run>-<mode>/record.txt` (`--out` moves it)
**as it goes**: a Ctrl-C, or a SIGKILL, leaves everything so far. Every row has an explicit value.
**Read it before pasting its rows into the report**: tokens, `Authorization` headers, e-mail
addresses and the account's e-mail, organization name, ids and F's app session id are scrubbed, but
a screen or a connector's name can name you in other ways.

## The owner's run

**Beforehand:** about 40 minutes; this devcontainer; a second terminal **outside any workspace**
(the laptop) to run `claude setup-token`; a browser for F's login and for claude.ai's settings; the
Claude app, to check that F's session is listed. It makes **one new full login** (F's, removed with
its volume and not logged out, as Drydock's decision 2 does) and uses **one setup token you make
for it**. It sends about ten one-line model turns, and asks two agents (F2 and T) one question each
about the account's other sessions.

**Run:** `./run.sh --claude-version X.Y.Z` from this directory, in a terminal. It builds two images,
then:

| Step | Rows | What you do |
|---|---|---|
| The token | — | run `claude setup-token` in the other terminal and paste the token at the hidden prompt |
| Sign in F | 12.0 | the first-run pass in this terminal (theme, login, trust), `/exit` |
| T's first run | 12.1a | the same attach, in T: theme and trust only (**never log in there**), `/exit`; two questions |
| auth status | 12.0, 12.7 | nothing |
| Capture | 12.5c | nothing; a session named `…-cap` may show in the app for a minute |
| F's session | — | find `…-main` in the app (one question) |
| T's session, Remote Control, `--teleport` | 12.1, 12.8a, 12.2, 12.3, 12.4a | nothing |
| Connectors and tools | 12.5a, 12.5b, 12.11 | say whether the account has a claude.ai connector |
| Raw HTTP | 12.5d–12.5i | nothing |
| The agents' own reach | 12.10 | nothing, unless an agent waits on a permission prompt: then attach and approve **only** a tool that lists or messages sessions |
| Take-over | 12.4b | nothing |
| The token at claude.ai | 12.8b, 12.8c | say where claude.ai lists the token; then revoke it there, if you agree, and the run checks T is refused |

**Ctrl-C** at any point ends every claude (SIGTERM, so a Remote Control session archives), removes
this run's containers, volumes and network, and writes the record. **At the end, revoke the setup
token** if 12.8c did not: it is valid for a year.

## The questions

Every question the run can ask, by id; the record keeps each answer verbatim (scrubbed).

| Id | Question (abridged) | Row |
|---|---|---|
| `Q12.1a` | did claude in T ask you to log in? | 12.1a |
| `Q12.1b` | what else it showed before the prompt | 12.1a |
| `Q12.2` | is F's session `…-main` listed in the app? | the control of 12.2–12.4 |
| `Q12.5` | does the account have a claude.ai connector? | 12.5a |
| `Q12.8b` | does claude.ai list the setup token, where? | 12.8b |
| `Q12.8c` | revoke it now? | 12.8c |
| `Q0.1` | anything else to record | notes |

## What each row runs

| Row | Command (in the container named) | Control |
|---|---|---|
| 12.0, 12.7 | `claude auth status --json` (F), `with-token claude auth status --json` (T); `.credentials.json` present in F, absent in T | — |
| 12.1 | T: `with-token claude` in tmux, a turn typed, its answer read from T's transcript | — |
| 12.1a | T: the owner's first interactive pass | — |
| 12.2 | T: `claude --remote-control <name>` and `claude remote-control`, 30 s each, in tmux | F's `claude --remote-control` is up |
| 12.3 | T: `claude --teleport` (the picker), 25 s | the same picker in F lists F's session |
| 12.4a | T: `claude --teleport <F's app session id>`, 40 s | the same in F fetches it |
| 12.4b | T: F's transcript copied in, `claude --resume <F's id> --remote-control <F's name>`, 30 s | a second process in F does the same and takes F's app session |
| 12.5a, 12.11 | F, T: `claude -p … --output-format stream-json --verbose`, the init event's MCP servers and tools | F lists a claude.ai connector |
| 12.5b | F, T: `claude mcp list` | F lists one |
| 12.5c | F, through the capture proxy: `--remote-control`, `--teleport`, `mcp list`, `-p`; and every F debug log | — |
| 12.5d–12.5h | `reach-probe login` (F) and `reach-probe token` (T), the same plan: the fixed GETs and every captured GET | F's answer to the same request |
| 12.5i | the same, one `POST /v1/messages` | F's |
| 12.8a | T: `with-token claude -p` | — |
| 12.8b, 12.8c | the owner, at claude.ai; then T's `claude -p` and `POST /v1/messages` | F's `POST` still answers |
| 12.10 | F2 (a second `claude --remote-control` on F's login) and T's session are each asked to list the account's sessions and message any `ddspike12-…` one | F2 lists `…-main` and its message reaches `…-main`'s transcript |

**Not covered** (the owner narrowed the spike): K, a Console API key container (design §6's rows
for K); 12.6, Trusted Devices; 12.9, the GitHub ruleset. The record lists them as such.

## How the endpoints are found (12.5c)

Two sources, both recorded:

1. **The capture proxy.** mitmproxy (`mitmproxy/mitmproxy:11.0.2`, pinned by digest, with
   `capture.py`) on the run's network. Only F's capture step goes through it, by
   `HTTPS_PROXY` and `NODE_EXTRA_CA_CERTS` on those commands (its CA in F's system store too); F's
   session, T and every probe go direct. It writes one JSON line per request: method, host, path
   (credential-looking query values replaced), status, websocket or not, the **names** of every
   request header, and the **values** of only `anthropic-*`, `x-app`, `x-stainless-*`,
   `user-agent`, `accept`, `content-type` and `x-organization-uuid` — what a replay needs. Never a
   body, but a Messages request's `model`. Never the value of `Authorization`, `Cookie`,
   `x-api-key` or any header whose name says token, key, secret or session. The offline rows O.3
   and O.4 check that Claude Code honours the proxy and that a canary token never reaches the flows.
2. **F's debug logs.** Every claude in the run has `--debug-file`; lines such as
   `[runner:api] GET /v1/code/sessions/<id>` are read (`endpoints_from_log`), templated, scrubbed.

Every distinct GET to an Anthropic host from the capture is then replayed by `reach-probe`, with F's
credential and with T's token, beside a fixed list drawn from the paths the binary names (O.2).
Nothing but GETs and one Messages turn per credential is sent: no request that could change a
session. A refusal from T means something only where F's same request answered (`reach_verdict`),
and only if T's own `POST /v1/messages` answered (12.5i), which shows the request's form is right.

## Credentials

- **The setup token** is read at a hidden prompt into a shell variable that is never exported. It
  reaches T through a pipe (`printf` is bash's own, so no process's argv holds it) into
  `/run/dds12/token`, a mode 0700 tmpfs in T that goes with the container; not `docker run -e`,
  which would put it in the container's configuration (`docker inspect`, the daemon's disk).
  `with-token` exports it into `claude`'s environment only, as design B would — so every tool
  T's claude runs holds it, as a hijacked agent would. It reaches `scrub`'s awk through a
  one-command environment prefix, never argv. `harness_test.go`'s `TestTokenUses` lists every line
  of `run.sh` allowed to name it.
- **F's credential never leaves F.** `reach-probe login` reads its access token there and hands it
  to curl as a header file on F's tmpfs, removed on exit (`TestReachProbe` runs it against a
  stand-in curl: the token in a header file, never in argv, the directory gone afterwards; O.5
  samples every argv in a container during a real probe).
- **Responses never leave a container whole**: a status, the body's top-level keys, a count, an
  error's message (160 characters), and yes/no markers: is F's app session id, F's session name,
  F's account id or organization id in the body. The ids themselves are held in memory to build the
  plan, and scrubbed from the record.
- **Everything recorded is scrubbed** (`lib.sh`'s `scrub`, also applied by `rec_set`, `evidence`,
  `answer` and `note`): the held token's literal value, `sk-ant-…`, `Bearer …`, `Authorization`,
  `Cookie` and `x-api-key` values, JSON keys that name tokens, e-mail addresses, and the account's
  e-mail, organization name, organization and account uuids and F's app session id.
- **No `claude auth logout`.** F's login is removed with its volume, as Drydock's delete would
  without decision 13's logout. Revoke it at claude.ai if it is listed. The run's only write to
  anything outside its containers is what the account records: F's sessions (`…-cap`, `…-main`,
  `…-peer`, archived at their end), the turns, and 12.10's one message to `…-main`.

## The files

- `run.sh` — the modes; the record goes through `lib.sh`. Sourced with `DDS12_FUNCTIONS_ONLY=1`,
  it defines its helpers and runs nothing.
- `lib.sh` — the pure half: the record store and its rows (`ROWS`, one per report row), `scrub`,
  `template_path`, `endpoints_from_log`, `auth_shape`, the verdicts (`controlled`,
  `reach_verdict`), the init-event and capture parsers, the name guard. No Docker.
- `reach-probe`, `with-token` — POSIX `sh`, installed in the image.
- `capture.py` — the capture proxy's addon; its `sanitize` imports nothing from mitmproxy.
- `Dockerfile` — Debian 12, tmux, curl, jq, the Feature's `install.sh` at the version given, then
  `claude` the downloaded build itself (not the updating shim; `DISABLE_AUTOUPDATER=1` in every
  container) and the Feature's managed settings removed, so connectors are on for 12.5.
- `Dockerfile.capture` — the pinned mitmproxy image plus `capture.py`.
- `harness_test.go` — shellcheck (a positive control first), both dry runs against
  `testdata/dry-run-*.golden` with a `docker` that fails the test if called, the questions here
  against `run.sh`'s, the record's rows against the report's, the parsers, `scrub` (and that the
  token never reaches awk's argv), `reach-probe` against a stand-in curl, `with-token`, `capture.py`'s
  `sanitize` (skipped where python3 lacks its standard library), and the token's every use in
  `run.sh`. `DRYDOCK_UPDATE_GOLDEN=1` rewrites the goldens.

## Traps worth knowing if you edit this

- **A negative needs its positive control.** Every T row is a `controlled` verdict on F's same
  call; a failed control reads *inconclusive*, never *no*.
- **A refusal can be the request, not the scope.** 12.5i is T's own control: if T's raw
  `POST /v1/messages` fails while F's answers, T's other refusals prove nothing.
- **`read` folds a run of tabs**, so a reach-probe plan never has an empty field: `-` stands for
  none.
- **The screen is not evidence of an answer** (Spike 10): answers are read from transcripts.
  12.10's "listed" is F's session name appearing after the question in the asker's transcript (the
  question names only the `ddspike12-` prefix, never the full name); "delivered" is the marker
  appearing in `…-main`'s own transcript.
- **The names must not prefix each other** (`…-main`, `…-peer`, `…-cap`, `…-tok`): 12.10 and 12.3
  look for one by substring.
- **The pane process is claude itself** (`with-token` execs it), so a session's registry row is
  `sessions/<pane pid>.json`.
