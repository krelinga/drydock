# Spike 11b harness: stage 2's pre-build checks

Runs the checks the per-workspace design
([design](../../per-workspace-claude/per-workspace-claude-design.md), *Stage 2's first PR: what it
must check*) requires before stage 2's code is built: the native installer and the Feature's
`claude` shim (check 1), a session started from the updated binary (2), the resume rule (3), what
"newest" picks (4), and the logout (L1, L1h). It also gives the owner's steps for stage 1's S1 and
S6. Report: [`../11-phone-terminal.md`](../11-phone-terminal.md), *Stage 2's pre-build checks*.

It is a sibling of [`../harness-11-per-workspace/`](../harness-11-per-workspace/), not an
extension of it: that harness is the record of the runs that measured items 2–10, and its
wrapper stand-in is the wrapper **before** decisions 11, 12 and 14, which its rows measured. This
one carries the wrapper as the design now has it and a prototype of the shim, and shares the
sibling's pure half (`../harness-11-per-workspace/lib.sh`, sourced), its label and its name guard,
so the two never start over each other and neither removes the other's run.

Everything runs in real containers on this machine's Docker (the devcontainer's docker-in-docker is
enough), each with its own `CLAUDE_CONFIG_DIR` on a scratch volume. Needs `docker`, `go`, `curl`,
`jq`, `od`, the network (Anthropic's release bucket), and for the owner a terminal.

```sh
cd docs/design/spikes/harness-11b-stage2-checks
./run.sh offline --dry-run   # the plan of the account-free checks
./run.sh offline             # every offline row: about 5 min (plus the first image build), a dozen release downloads
./run.sh l1 --dry-run        # L1 and L1h, the owner's: every step and question
./run.sh l1                  # L1 and L1h alone: about 15 min, one sign-in
./run.sh l1 --no-l1h         # L1 again with nothing seeded (only if L1 read NO with L1h seeded)
./run.sh owner --dry-run     # the owner's whole run
./run.sh owner               # L1 and L1h, then checks 2-4 signed in: about 1 h 45 min, two sign-ins
./run.sh sweep --run <id>    # after a run killed with SIGKILL: log out and remove that run's leftovers
./run.sh sweep               # every run's, the sibling's included (logged out too), then the claudeimage builds
go test ./docs/design/spikes/harness-11b-stage2-checks   # the harness's own checks (no Docker)
```

Each run writes its record to `~/drydock-spike11/runs/<run>-11b-<mode>/record.txt` (`--out` moves
it) **as it goes**, as the sibling's does: every row has an explicit value, a row the run did not
reach says so, and the owner's answers are kept verbatim. **Read it before pasting its rows into
the report**: pane text is scrubbed of e-mail addresses and of the account's e-mail and
organization name, but a screen can name you in other ways.

## The owner's runs

### L1 and L1h (`./run.sh l1`, or the start of `./run.sh owner`)

**Beforehand:** about 15 minutes; this devcontainer; a browser signed in to claude.ai, open at the
Settings page that lists Claude Code logins (devices or sessions; Spike 11 counted 17 there). The
run makes **one new login** on a throwaway volume and logs it out.

| Step | Rows | What you do |
|---|---|---|
| Count | L1.1 | the number of Claude Code logins claude.ai lists (`QL1.1`) |
| Sign in | — | this terminal attaches to plain interactive `claude` (the Feature's, through the shim: the pinned build on a fresh volume): theme, login (**your Claude subscription, never a Console API key**), trust, then `/exit` |
| Count | L1.2 | reload, count again (`QL1.2`): it must be one more, the control |
| Logout | L1.4, L1h.1–L1h.3 | nothing: the harness seeds L1h's hooks and `apiKeyHelper`, runs `claude auth logout` with claudeimage's pinned build and the helper's flags, reads the markers straight after it, then `auth status` (L1.4), then the control |
| Count | L1.3, L1.5 | reload, count again (`QL1.3`) |

**What L1 reads.** The +1 at the sign-in is the positive control: without it, claude.ai does not
list one entry per login and L1 is **inconclusive**, never "a logout does nothing". With it, a
count that drops back is a logout that removed the login server-side; one that does not is a
logout that deleted only local files. (The owner's run read 17, 17, 17: the control failed, so
L1 was inconclusive, and the owner built decision 13 anyway; see the report's *The logout (L1)*.)

**What L1h reads.** The throwaway config is seeded, after the sign-in and its count, with a
`SessionStart` hook, a `SessionEnd` hook and an `apiKeyHelper`, each leaving a marker in
`$CLAUDE_CONFIG_DIR/l1h/`. The logout's markers are read; then the control, `claude -p` with the
same build, flags and config, must leave **each** marker. A marker the control did not leave makes
that marker's row inconclusive. The control is `claude -p` rather than an interactive `claude`
because it runs in the logout's own image and container flags, where there is no terminal; offline
it leaves all three markers (L1h.0).

**One caution.** A seeded `apiKeyHelper` changes what `auth status` reports
(`authMethod: api_key_helper`, measured), so it may change what `auth logout` does too. If L1 reads
**NO** with L1h seeded, `./run.sh l1 --no-l1h` repeats L1 with nothing seeded, a second sign-in,
before the result goes to the owner.

### Checks 2–4 signed in (`./run.sh owner`)

**Beforehand:** about 1 h 45 min; the Claude app on the phone; the browser as above. `owner` re-runs L1 and L1h first, so it costs one extra sign-in (a second login for L1,
then A's). After L1 the
run signs in workspace A (a second login, logged out at cleanup) and runs its session through the
shim and the wrapper as the mode will.

| Step | Rows | What you do |
|---|---|---|
| L1, L1h | as above | as above |
| Sign in A | — | the first-run pass, `/exit` |
| New session | C2.4 | when asked (`DO:`), send `APP2` from the app to the session named `ddspike11-<run>-a` |
| Resumes | C3.8–C3.11, C2.5 | nothing: End, SIGKILL, `docker restart` and a rebuild, each followed by a question the harness types |
| `/clear` | C3.12 | nothing |
| App conversation | C3.13 | in the app, start a new conversation in that session and send the line shown; then `Q3.13` |
| Sub-agent | C4.5 | approve the sub-agent's tool prompts until `SUBDONE` |
| Update | C2.6 | nothing |
| New session dying | C3.14 | nothing |
| Fallback | C3.15 | nothing (it runs only if `--continue` gave a new app session) |

**Ctrl-C** at any point runs the cleanup: it ends every session (SIGTERM to the wrapper) and waits
for it, stops this run's containers, logs out every config volume that still holds a credential
(claudeimage's build, the logout helper's flags), then removes the containers and volumes, and
writes the record. **After a SIGKILL**, `./run.sh sweep --run <id>` runs the same cleanup, logout
included, so no login of the run is left listed. A logout only ever reaches a volume named as
this harness's and carrying the run's own label. If it cannot run (no `go` to build claudeimage's
image) or times out (60 s), the record says *NOT logged out* for that volume: revoke that login at
claude.ai by hand.

**`./run.sh sweep` with no `--run`** reaches every run labelled `dd-spike-11`, which includes
**the sibling harness's** (`harness-11-per-workspace`, the same label): it logs out the sibling's
config volumes that still hold a credential too, before removing them. Those are throwaway logins
as well. It refuses while any run is running; with `--all-running` it goes ahead, and then logs out
a sibling run **still in progress**, mid-measurement. Use `--run <id>` to touch one run only.

## S1 and S6: owner steps, not scripted

Neither runs in this harness: S1 needs the real *Sign in* through Drydock's UI, and S6 must never
touch the real fleet. Each is recorded in the report's S1 and S6 rows, with the date and Drydock's
and Claude Code's versions, and nothing that identifies the account. **Both are done:** the owner
measured S1 on 2026-12-15 and skipped S6; the steps below are what was run, and what S6 would be.

### S1, trust (on a real *Sign in*)

1. In Drydock's UI, press *Sign in*. During the first run, note whether it asks to trust `/signin`.
2. Afterwards, on the Drydock host, list which `projects` entries of the shared `.claude.json`
   carry `hasTrustDialogAccepted: true` (only `/signin` is expected). Read it through claudeimage's
   image, as the login helper mounts the volume, and print only the folder names:
   ```sh
   docker run --rm --user "$(id -u drydock):$(id -g drydock)" --read-only \
     --mount type=volume,source=<--claude-volume>,target=/home/vscode/.claude,readonly \
     --entrypoint node <the drydock-claude image> -e \
     'const p=require("/home/vscode/.claude/.claude.json").projects||{};for(const[k,v]of Object.entries(p))if(v.hasTrustDialogAccepted)console.log(k)'
   ```
   (`docker image ls drydock-claude` names the image; `<--claude-volume>` is Drydock's flag's
   value, `drydock-claude-config` by default.)
3. In a running workspace's container (VS Code's attached terminal), make a new subfolder of the
   clone, `cd` into it and run `claude`: does it ask to trust the subfolder? Answer **no** to
   anything else and `/exit`.
4. **The control**, in the same container and sitting: `mkdir /tmp/s1-control && cd /tmp/s1-control
   && claude`. It must ask to trust the folder. If it does not, step 3's answer means nothing and
   S1 reads inconclusive. `/exit` without trusting it.

### S6, a Console login (skipped by the owner; a throwaway second instance only)

The owner skipped S6 (2026-12-15); it is not owed. The steps stay for anyone who wants it measured.

1. Make the second instance's own keys, **throwaway, never the real ones**, `0400` in a scratch
   directory of your own (`<s6>` below) that the user running it can read:
   ```sh
   head -c 32 /dev/urandom > <s6>/secrets.key                 # its --secrets-key: 32 raw bytes
   openssl genrsa -out <s6>/app.pem 2048                       # its --github-app-key: no GitHub App behind it
   chmod 0400 <s6>/secrets.key <s6>/app.pem
   ```
   S6 never clones anything, so a key no App owns is enough; never pass the real
   `/etc/drydock/secrets.key` or the App's key.
2. Set its password on its own database: `printf '%s\n' "$PW" | drydock passwd --db <s6>/s6.db`.
3. Start it with **every** flag of its own, as a test run is, never the real instance's: `--db
   <s6>/s6.db`, `--label-prefix`, `--claude-volume`, `--workspace-root`, `--broker-dir`, `--api-socket`
   and `--preview-socket` (all under `<s6>`, the volume and prefix named for S6), `--secrets-key
   <s6>/secrets.key`, `--github-app-key <s6>/app.pem`, and a UI address of your choosing:
   `--ui-host <host>` and `--ui-origin https://<host>` (lowercase, exact). To reach it, give Caddy a
   site for `<host>` that proxies to `--api-socket` as `deploy/Caddyfile` does for the real one, on
   a name your browser resolves to the dev server, and a `--socket-group` Caddy is in. Then sign in
   to its UI with that password.
4. *Sign in*, and choose the Anthropic Console (API key) login.
5. Record what its identity check reports (*absent*, or the state before) and whether the terminal
   page shows S6's sentence (*"The sign-in ended without a Claude account login…"*).
6. Tear down: stop the instance; remove its Caddy site, its `--claude-volume` volume, its database,
   its throwaway keys and its directories (only that instance's, named by its own flags); and
   **revoke the API key the login minted** in the Anthropic Console.

If a Console login is ever done on the real fleet, the design's recovery steps
(*The owner's check of S1 and S6*) say what to run, and where.

## The questions

Every question the run can ask, by id; the record keeps each answer verbatim.

| Id | Question (abridged) | Row |
|---|---|---|
| `QL1.1` | the Claude Code logins claude.ai lists, before the sign-in | L1.1 |
| `QL1.2` | the same after the sign-in | L1.2 |
| `QL1.3` | the same after the logout | L1.3 |
| `Q3.13` | after the app's new conversation and a restart: still one session in the app? | C3.13 |
| `Q0.1` | anything else to record | notes |

## What is real and what is a stand-in

- **Claude Code is real** in every row but the host-side tests: the Feature's pinned build,
  installed by its own `install.sh`, and whatever the native installer then puts in the volume.
  The offline rows run it **signed out**: a config seeded with the first-run flags only
  (`hasCompletedOnboarding`, a trusted folder), never a credential. Signed out, interactive
  `claude` runs, takes a turn (answering *Not logged in*), writes its transcript and registry row,
  ignores `--remote-control`, and its auto-updater runs; so everything but the app and Remote
  Control is measured without an account.
- **`claude-shim` is a prototype** of the Feature's shim (*The updater*), installed where the
  Feature's `claude` links are and as `drydock-claude-which`. Two details the design leaves to the
  build are decided in it and measured: a version counts only as a non-empty executable (the
  installer creates an empty placeholder before it downloads), and links are made with `ln -sn`.
- **`drydock-session` is the wrapper as decisions 11, 12 and 14 have it**: the fetch marker, the
  version and `drydock-claude-which` record, `--session-id` until `<uuid>.jsonl` exists and then
  `--continue` (or `--resume <newest>` with `DRYDOCK_SESSION_RESUME=newest`), parked and open on a
  broker outage's `69`.
- **The logout helper** is claudeimage's image, built from `internal/claudeimage`'s own Dockerfile
  text (`go run ./claudeimage`), run with the login helper's flags: Drydock's uid, `--cap-drop
  ALL`, `--read-only`, the volume at `/home/vscode/.claude`, the environment given whole. It is
  tagged `dd-spike-11b-claudeimage:<v>-<hash>`, Drydock's own version-and-hash suffix
  (`go run ./claudeimage -tag`) in this harness's repository: a bump of the pinned version or the
  base is a new tag, so an old build is never reused, and it is **never Drydock's own
  `drydock-claude:<v>-<hash>`**, which on a Drydock host would stand in for the image Drydock's
  `Ensure` builds and would show in S1's `docker image ls drydock-claude`. `sweep` with no `--run`
  removes every `dd-spike-11b-claudeimage` image.
- **Every helper run is bounded.** `timeout` alone does not bound `docker run`: it signals the CLI,
  which waits on the container, and node as PID 1 ignores SIGTERM. So the helper runs with
  `--init`, under a name the harness's guard admits (`ddspike11-<run>-logout-<n>`), with
  `timeout -k 10 60`; a helper still there after that is removed by name, and its volume is
  recorded *NOT logged out … revoke its login at claude.ai by hand*. The cleanup then goes on.
- **The broker** is the sibling's stand-in; `standin-claude` (the sibling's) runs only in the
  host-side wrapper tests.
- **"Rebuild"** is the container removed and a new one started from the same image on the same
  volumes.

## Credentials and scope

- **The harness never reads, prints or copies a credential.** Of `.credentials.json` it reads only
  whether the file is there; of `auth status --json`, `loggedIn`, `authMethod` and whether `orgId`
  is there. It never captures a sign-in pane.
- **`claude auth logout` runs only on this run's own volumes** (`logout_volume` refuses a name
  that is not `ddspike11-<run>-<part>` or a volume without this run's label), never on Drydock's
  shared `drydock-claude-config` volume, which every name guard refuses. Offline mode signs nothing
  in; its one logout (L1h.0) is on a signed-out scratch volume.
- **Removal is by this run's label** (`dd-spike-11.run=<run>`) and name, as in the sibling.

## The files

- `run.sh` — the modes; the record goes through `lib.sh`. Sourced with `DDS11_FUNCTIONS_ONLY=1`,
  it defines its helpers and runs nothing.
- `lib.sh` — the pure half: this harness's rows and record, and its verdicts (`l1_verdict`,
  `marker_verdict`, `which_mode`, `trace_counts`, `newest_version`, `opened`), on top of the
  sibling's.
- `claude-shim`, `drydock-session` — POSIX `sh`, installed in the image.
- `claudeimage/` — prints claudeimage's Dockerfile and tag.
- `Dockerfile` — Debian 12, tmux, the Feature's `install.sh`, the shim in place of its links, users
  `vscode` and `node` (with content in `~/.local`).
- `harness_test.go` — shellcheck (a positive control first), the dry runs (`offline`, `owner`,
  `l1`, `l1 --no-l1h`) against `testdata/dry-run-*.golden` with a `docker`, `go` and `curl` that
  fail the test if called, the questions here against `run.sh`'s, the record's rows against the
  report's, claudeimage's Dockerfile and tag against `internal/claudeimage`, the verdicts, the
  sign-in check feeding the scrub list in the parent shell, the cleanup against a recording
  `docker` (End, stop, logout, then removal; another run's volume and a foreign-named one never
  logged out; a logout hanging past SIGTERM ended at the bound and recorded *NOT logged out*) and
  sweep's dry runs saying so, the shim on the host
  (fresh volume, the version rule, the image's own directory, a uid that does not own the volume,
  eight first runs racing) and the wrapper on the host against the sibling's `standin-claude` and the Feature's real
  `drydock-secrets` (the record, the transcript rule, `--resume <newest>`, the outage parking open,
  `69` after the fetch as a crash, the budget, End). `DRYDOCK_UPDATE_GOLDEN=1` rewrites the goldens.

## Traps worth knowing if you edit this

- **The native installer has a third directory.** Besides `share/claude` (versions) and
  `state/claude` (locks) it stages downloads in `$XDG_CACHE_HOME/claude/staging` (`~/.cache`),
  which stays on the container's filesystem; the install copies from there into `versions/` and
  renames in place, so the two need not share a filesystem (C1.1, C1.5).
- **The installer writes an empty `versions/<v>` before it downloads**, so a killed install leaves
  one. Anything reading `versions/` must skip empty files.
- **`ln -s` onto an existing link to a directory makes a link inside that directory.** The shim
  uses `ln -sn`; `TestShimRace` would catch the other.
- **A signed-out session still writes a transcript per turn**, so the resume rows need no account;
  only Remote Control and the app do.
- The sibling's traps hold here too (a pid is not a session; the screen is not evidence of an
  answer; a slash command needs a trailing space).
