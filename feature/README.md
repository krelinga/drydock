# feature/ — the `drydock` devcontainer Feature

`src/drydock/` is the Feature Drydock injects into every workspace (design §11), published to
`ghcr.io/krelinga/drydock/drydock` by `feature-publish.yml` when its own version changes. Drydock
installs major `:2`.

**Bump `version` in `src/drydock/devcontainer-feature.json` with any change under `src/`**, or it
is not republished.

## What it installs

- The clients into `/usr/local/drydock/bin`, linked from `/usr/local/bin` because a login shell
  drops `containerEnv`'s `PATH`.
- `gh` itself (GitHub's apt and dnf repositories, Alpine's `github-cli`; an image's own `gh` is
  kept; any other image fails the install).
- Every download goes through `fetch` (`curl -fsSL --retry 5 --retry-all-errors --connect-timeout 15 --speed-limit 1024 --speed-time 60`, curl's own backoff, no `--max-time` (a stall is retried, a slow link still finishes), each to a file, never captured from stdout; an
  older curl without `--retry-all-errors` keeps `--retry` alone), so one dropped connection does not
  fail the build. `feature/retry-test/run.sh` pins it with a fake `curl`.
- System git config (helper, bot identity, `core.hooksPath`) and a `pre-push` guard for the
  `drydock/` prefix that passes every other hook through to the repo's own.
- `etc/feature.env`: the options as installed, and `CLAUDE_MODE=per-workspace`, which Drydock's
  provision step 7 reads.

**It must never declare `dependsOn`**: the CLI writes an injected Feature's dependencies into every
repository's `devcontainer-lock.json` (design §6, §11).

### Claude Code (Feature `2`, major `:2`)

One mode: each workspace's `CLAUDE_CONFIG_DIR` is a config volume of its own (per-workspace-claude
design). Major `2` is Feature `1`'s `claudeMode: per-workspace` path as it was, with the shared
mode removed: no `claudeMode` option, no `DISABLE_AUTOUPDATER` or `CLAUDE_ENV_FILE` in
`containerEnv`, no `etc/claude-env.sh`, and no `drydock-claude-config` (decision 8: nothing seeds
the config). A container built from `:1` keeps working; a rebuild moves it to `:2`.

- `containerEnv` sets `CLAUDE_CONFIG_DIR=/home/vscode/.claude`, where Drydock mounts the
  workspace's config volume.
- `postCreateCommand` is `drydock-preflight`, which refuses, naming each: §2.1's five variables in
  the environment or a settings `env` block, a moved `CLAUDE_CONFIG_DIR`, a missing/extra/nested/
  network mount there, a root remote user, one that cannot reach the directory, or one that does
  not own it — the volume is Drydock's uid, given by step 4, so that means a remote user the CLI
  did not move to Drydock's uid, and the sentence says so. It also refuses claude.ai connectors
  left on (below), and reads the managed drop-ins' `env` blocks as well as the main file's.
- **claude.ai connectors are off** (2.2.0, design §11). `install.sh` writes Claude Code's managed
  settings, `/etc/claude-code/managed-settings.json` (the path 2.1.289 reads on Linux; its drop-ins
  are `managed-settings.d/*.json`), with `"disableClaudeAiConnectors": true` and
  `"mcp__claude_ai_*"` in `permissions.deny` (a belt that assumes connector tools keep that name).
  A file the image already ships is merged with jq, keeping every key; one that is not a single
  JSON object with an object `permissions` and an array `permissions.deny` (an empty file, or
  several JSON documents, included) fails the install, jq's error above a line naming the file, and
  is left as it was, and so does a directory that is a symbolic link. The file is root's `0644` in
  root's `0755` directory, written through a temporary file and `mv`. `drydock-preflight` refuses a container whose file is missing or is not
  a single JSON object saying `true`, whose drop-in sets the key to anything but `true` (a later
  policy document's `false` replaces the main file's), or whose directory, file, `managed-settings.d/`
  or drop-in is a symbolic link (dangling included), is not owned by root, or is writable by the
  remote user. Why: every workspace signs in
  to the same account, so a connector (Notion, Drive, …) would give every workspace's agent the
  owner's own data. The cost, accepted: connectors are unusable in a workspace; a repository that
  needs an MCP server declares it in its own `.mcp.json`. `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`
  would turn them off too, and Remote Control with them (§2.1), so it is not the way.
  **A guardrail, not containment**: it keeps connectors out of the agent's tool list, but an agent
  with a shell holds the account's credential and can still reach them — the API directly with the
  token in `.credentials.json`, a `claudeai-proxy` server named through `--mcp-config` or the user
  `mcpServers` (any name, so the deny rule misses it), a replaced self-updating binary on its
  volume, or `sudo` where the image grants it. That is within the one trust domain (per-workspace
  decision 15). Real isolation is a separate Anthropic account for Drydock with no connectors,
  which the Claude app must then sign in to as well to see the sessions (design §11).
- `postStartCommand` is `drydock-probe`, which also records the workspace folder for `drydock
  signin` (`~/.local/state/drydock/workspace-folder`).
- **The pinned build**: Claude Code at exactly the `claudeCodeVersion` option (default `2.1.289`;
  Drydock passes `claudeimage.ClaudeCodeVersion`), downloaded from
  `downloads.claude.ai/claude-code-releases` and checked against SHA-256s pinned in `install.sh` —
  never `claude.ai/install.sh`, which runs the *latest* binary to install. It is out of `PATH`, its
  path in `etc/claude-pinned`: only the first boot's fallback (decision 11).
- **The shim**, `src/drydock/per-workspace/claude-shim`, installed as `claude` at both links
  (`/usr/local/drydock/bin`, `/usr/local/bin`) and as `drydock-claude-which`. It unsets
  `DISABLE_AUTOUPDATER` and `CLAUDE_ENV_FILE` (the Feature sets neither, but an image, or a
  container built from `:1`, may), and the five variables that silently disable Remote Control
  (below), so an operator's own one-off `claude` ignores a deliberate `DISABLE_TELEMETRY` or a
  gateway `ANTHROPIC_BASE_URL` too; acts on the volume only as its owner (root and any other uid
  run the fallback and write nothing); makes `$HOME/.local/share/claude` and
  `$HOME/.local/state/claude` links into `$CLAUDE_CONFIG_DIR/drydock-install/{share,state}` with
  `ln -sn`, tolerating `EEXIST` and leaving an image's own alone, never touching `~/.local/bin`;
  and runs the installer's launcher's version, else the highest non-empty executable `X.Y.Z` in
  `versions/` (decision 17), else the fallback, by the link's path. `drydock-claude-which` prints
  `volume <v> <path>` or `fallback <v> <path> (<why>)`.
- **`drydock-session <uuid> <name>`** (`src/drydock/per-workspace/`) and **tmux**. The wrapper
  is the session's loop, started by Drydock as `tmux new-session -d -s drydock -c <folder> --
  drydock-session <uuid> <name>`: each start fetches the secrets into its own environment
  (`eval "$(drydock-secrets export || echo exit 69)"` in a fresh subshell, then a fetch marker),
  records `claude --version` and `drydock-claude-which` in `/tmp/drydock-session/version`, and
  runs `claude --session-id <uuid> --remote-control <name>` until `<uuid>.jsonl` exists under
  `$CLAUDE_CONFIG_DIR/projects/`, then `claude --continue --remote-control <name>` (decision 12).
  Exit `0` ends it; `69` with no marker parks it, open, saying why (decision 14); anything else
  is a crash, resumed after 2 s doubling to 60 s, the fifth consecutive one parking it (a
  10-minute run resets the count). SIGTERM is End: forwarded to `claude`. Ctrl-C and Ctrl-\ in
  the pane are ignored, so a parked session stays open with its message. Its state, one word
  (`running`, `backoff`, `parked`, `ended`), is `/tmp/drydock-session/state`; that directory must
  be the remote user's own and not a link, or the wrapper stays open saying so. It unsets the
  same two variables itself, and, like the shim, the five that silently disable Remote Control
  (`ANTHROPIC_BASE_URL`, `DISABLE_TELEMETRY`, `DO_NOT_TRACK`, `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`,
  `DISABLE_GROWTHBOOK`): the session inherits the tmux server's environment, which is whoever started it.
- **`drydock`** (`src/drydock/per-workspace/drydock`, at both links), so a VS Code-first operator
  needs no web UI (decision 20):
  - `drydock signin` — the web's *Sign in*: plain interactive `claude` in the recorded folder, on
    the terminal it is run from, with **no tmux** (signin-without-tmux design, 2.1.0). One sign-in
    runs at a time: the wrapper holds a `flock` on fd 9 of
    `$CLAUDE_CONFIG_DIR/.drydock-signin.lock`, next to the credential it guards, for exactly as long
    as its `claude` runs (children get `9>&-`, so a lingering grandchild holds nothing, and a
    SIGKILL frees it), writing its holder file (`.drydock-signin.holder`) in two steps: itself, then
    `claude`'s pid and start time. A second sign-in finds the lock held, names where the running one
    started, and asks `End it and sign in here? [y/N]`: `y` (or `--takeover`) writes a marker and
    SIGTERMs that one pid, checked by its start time and serialized by a takeover lock of its own;
    the ended sign-in exits `75`, `n` exits `73`, and a holder still starting is not offered. It
    sends one `SIGNIN-ENDED` over the broker socket once `claude` has ended (exit `69` if Drydock
    was not asked), except after `75` or `73`. Modes for Drydock, whose ids are `[A-Za-z0-9-]` only:
    `--web <nonce>-<relay id>` (Drydock's own *Sign in*; the holder's id is the argument with `web-`
    added, `web-<nonce>-<relay id>`, and it never sends `SIGNIN-ENDED`), `--probe` (`0` if no
    sign-in runs, else `1`), `--end <holder id>` (ends that holder only, so `--end
    web-<nonce>-<relay id>`) and `--end-web-except <nonce>` (ends a `web-` holder whose id does not
    start `web-<nonce>-`, never a terminal's); usage is `64`. Otherwise it exits with `claude`'s
    own status, except that `claude`'s `64`, `69`, `73`, `75`, `126` and `127` become `1`, so none
    reads as the wrapper's. If the holder file cannot name the started `claude`, it ends that
    `claude` and refuses. It needs bash and util-linux's `flock`, tested for `-w` rather than by
    name, since busybox's (Alpine's default) has none: the install adds `util-linux`
    (`util-linux-core` on dnf, `flock` on apk) when `flock -w` fails, and the wrapper refuses a
    `flock` without it with a rebuild message. It refuses any user but
    the owner of `CLAUDE_CONFIG_DIR`, and refuses without the folder `drydock-probe` records at each
    start.
  - `drydock status` — Drydock's recorded sign-in and session, from one `GET-CLAUDE`.
  - `drydock attach` — `tmux attach-session -t =drydock` (status off, the same client flags),
    after one line on detaching; `switch-client` inside the same server; with no session, one line
    naming `drydock signin`. No socket request.
  - Every tmux command runs with `TMUX` unset, so it names the default server Drydock's execs use.
- **The sign-in reminder**, `src/drydock/per-workspace/signin-reminder.sh`, installed in `etc/`
  and sourced by `/etc/profile.d/drydock-signin-reminder.sh` and a marked line appended to the
  image's `/etc/bash.bashrc`, `/etc/bashrc`, `/etc/zsh/zshrc` and `/etc/zshrc`, where present: an
  interactive shell on a terminal (stdin, stdout and stderr) prints *Claude Code isn't signed in
  for this workspace. Run: drydock signin* when `GET-CLAUDE` says `signed_out` (a sentence of its
  own for `no_organization`). Any other shell returns before asking; any failure is silent; the
  ask is `socat` under `timeout 0.5`.

## The in-container clients: `src/drydock/bin/`

POSIX `sh`:

- `drydock-broker` — the transport, over `socat` or `nc -U`. It turns `app_permission_missing`
  into a sentence that says what to check, and prints any reason it does not know as it came,
  still exit `69`, so an older Feature fails cleanly against a newer server. It also carries
  `drydock`'s `GET-CLAUDE` and `SIGNIN-ENDED`; an old Drydock still in the shared mode answers
  both `shared_mode`, an older one `bad_request`.
- `drydock-credential` — git's helper, for GitHub's host only.
- the `gh` shim — fetches a token per call and execs the real `gh` with it in the environment,
  not argv.
- `drydock-secrets export` — single-quotes every value, `'` as `'\''`; fails the fetch unless
  `count=`, every line's shape and `END` agree; silent on success; on failure one stderr line
  **and `exit 69` on stdout**, because `eval "$(…)"` discards the helper's own status.

`DRYDOCK_BROKER_SOCK` is `/run/drydock/broker.sock`. Drydock mounts the workspace's broker
directory at `/run/drydock` (not the socket file), so it names the same place.

The clients are tested from Go against a real broker socket over both transports, and with real
git against the fake's git remote.

## Tests

- `devcontainer features test -p feature --skip-autogenerated` in CI's `feature` job, against a
  stand-in broker, after `prepare-test-volumes.sh` prepares each scenario's own config volume as
  step 4 would (so `ubuntu-bare`, a non-`vscode` remote user with the uid update on, is
  exercised). That script's line is compared against `internal/container`'s owner helper by a Go
  test. Every scenario (`_common.sh`) checks the shim at both links, the pinned build out of
  `PATH`, the two variables unset, no seeding, the `drydock` command and the reminder, and the
  wrapper's secrets line: silent with a broker, stopping what follows when the helper cannot run.
  It also checks the managed settings: the key, the deny rule, root's `0644` and `0755`, and the
  remote user unable to write either. `debian` adds the fallback on a fresh volume, the links into the volume, and root writing nothing.
- `go test ./feature` — the shim and the wrapper on the host against a stand-in `claude` (never
  Claude Code): the version rule, the guards, the `EEXIST` race, the resume rule, the exit
  table, the crash budget, End; the two variables unset, read from the running process's
  `/proc/<pid>/environ`; and the wrapper in a real tmux session as Drydock starts it, with a
  canary secret swept from every process's argv, tmux's environment and options, and every file.
  Also `drydock` and the reminder (`drydock_test.go`), with the real `drydock-broker` over a
  stand-in socket and a tmux server of the test's own: the five Remote Control killers in the tmux server's environment never reach `claude`; `attach` with no session, a
  session, and inside tmux; `status`'s lines; the probe recording the folder; the reminder in an
  interactive bash and zsh on a terminal, silent in every other shell and beside the wrapper's
  secrets line (the command after it runs with nothing prepended), and silent and quick with no
  socket, a socket that never answers, an older Drydock and one in the shared mode. And `drydock
  signin` (`signin_test.go`, one test per row of the signin-without-tmux design's test plan, each
  with its control): the guard and its takeover, a contender changing nothing, a lingering child,
  a lock never stale, one pid signalled, only a takeover `75` (a stale marker naming another
  sign-in is not one), a marker without a signal, a holder that changed while the prompt was open,
  busybox's `flock`, a failed holder write, `claude`'s statuses mapped, the lock
  outliving an interrupted `wait` (with a reused-pid control in a pid namespace of the test's own,
  by `sudo unshare`), the probe, a holder still starting, two takeovers at once, web and terminal
  taking over each other, `--end`/`--end-web-except`, the refusals, and the taker's pid checks: a
  shown claude's pid reused before the yes or during the marker write (the same namespace), the
  holder naming another claude, a zombie claude. Run with
  `DRYDOCK_REQUIRE_TMUX=1`, `DRYDOCK_REQUIRE_TRANSPORTS=1` (socat) and `DRYDOCK_REQUIRE_SUDO=1`
  (the reused-pid rows fail, rather than skip, without passwordless sudo) in CI. `install_test.go`
  runs `install.sh`'s package step in Alpine, whose busybox `flock` has no `-w` (docker;
  `DRYDOCK_REQUIRE_DOCKER=1`).
- `go test ./feature`'s `policy_test.go` — `install.sh`'s policy step and `drydock-preflight`'s
  checks of it, against a directory of the test's own made root's by `sudo` (so
  `DRYDOCK_REQUIRE_SUDO=1`, and it refuses to run as root, for whom every file is writable): a fresh
  install (the key, the deny rule once even run twice, the modes), an image's file merged keeping
  its keys and a `false` made `true`, files it cannot merge refused by name and left untouched
  (with a valid file as the control), a linked directory refused beside a plain one, and preflight
  refusing a missing, `false`, absent, non-JSON or multi-document policy, a user-owned,
  user-writable or symbolically linked policy, directory or drop-in, a drop-in not saying `true`,
  and a drop-in's `DISABLE_GROWTHBOOK`, each beside a root-owned policy as installed that draws no
  line.
- `expect-fail/run.sh` — real builds that must fail, by name, beside a baseline that must come up,
  because the harness cannot express a scenario that should fail.
