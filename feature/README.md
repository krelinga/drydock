# feature/ — the `drydock` devcontainer Feature

`src/drydock/` is the Feature Drydock injects into every workspace (design §11), published to
`ghcr.io/krelinga/drydock/drydock` by `feature-publish.yml` when its own version changes.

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
- `containerEnv` points `CLAUDE_ENV_FILE` at `etc/claude-env.sh`, a shipped file whose whole text
  is `eval "$(drydock-secrets export || echo exit 69)"`; nothing writes it at install or start.

**It must never declare `dependsOn`**: the CLI writes an injected Feature's dependencies into every
repository's `devcontainer-lock.json` (design §6, §11).

### The Claude half (Feature `1.1.0`, major `:1`)

- Claude Code at exactly the `claudeCodeVersion` option (default `2.1.289`; Drydock passes
  `classify.ClaudeCodeVersion`), downloaded from `downloads.claude.ai/claude-code-releases` and
  checked against SHA-256s pinned in `install.sh` — never `claude.ai/install.sh`, which runs the
  *latest* binary to install.
- `containerEnv` sets `CLAUDE_CONFIG_DIR=/home/vscode/.claude` and `DISABLE_AUTOUPDATER=1`.
- `postCreateCommand` is `drydock-preflight` then `drydock-claude-config`.
  - `drydock-preflight` refuses, naming each: §2.1's five variables in the environment or a
    settings `env` block, a moved `CLAUDE_CONFIG_DIR`, a missing/extra/nested/network mount there,
    a root remote user, one that cannot reach the directory, or one that does not own it — the
    volume is Drydock's uid, given by step 4, so that means a remote user the CLI did not move to
    Drydock's uid, and the sentence says so.
  - `drydock-claude-config` merges `remoteDialogSeen` and the workspace folder's
    `hasTrustDialogAccepted` into `.claude.json` **under Claude Code's own `.claude.json.lock`**,
    a mkdir lock it never steals; it never writes `oauthAccount`.
- The major was bumped because it refuses a container without the shared volume an older Drydock
  never mounts.
- Everything above is `claudeMode: shared`, the default, and unchanged by the option's arrival.

### `claudeMode: per-workspace` (Feature `1.1.0`)

The per-workspace-claude design's stage 2. Drydock passes it in that mode; each workspace's
`CLAUDE_CONFIG_DIR` is then a volume of its own. `install.sh` differs from the shared mode in
three places, and nothing else:

- **The pinned build is out of `PATH`**, its path in `etc/claude-pinned`: it is only the first
  boot's fallback (decision 11). **The shim**, `src/drydock/per-workspace/claude-shim`, is
  installed as `claude` at both links (`/usr/local/drydock/bin`, `/usr/local/bin`) and as
  `drydock-claude-which`. It unsets `DISABLE_AUTOUPDATER` and `CLAUDE_ENV_FILE` (a Feature's
  `containerEnv` is static, so both are still set for every shell); acts on the volume only as its
  owner (root and any other uid run the fallback and write nothing); makes
  `$HOME/.local/share/claude` and `$HOME/.local/state/claude` links into
  `$CLAUDE_CONFIG_DIR/drydock-install/{share,state}` with `ln -sn`, tolerating `EEXIST` and
  leaving an image's own alone, never touching `~/.local/bin`; and runs the installer's launcher's
  version, else the highest non-empty executable `X.Y.Z` in `versions/` (decision 17), else the
  fallback, by the link's path. `drydock-claude-which` prints `volume <v> <path>` or
  `fallback <v> <path> (<why>)`.
- **`drydock-session <uuid> <name>`** (`src/drydock/per-workspace/`) and **tmux**. The wrapper
  is the session's loop, started by Drydock as `tmux new-session -d -s drydock -c <folder> --
  drydock-session <uuid> <name>`: each start fetches the secrets into its own environment
  (`eval "$(drydock-secrets export || echo exit 69)"`, then a fetch marker), records `claude
  --version` and `drydock-claude-which` in `/tmp/drydock-session/version`, and runs `claude
  --session-id <uuid> --remote-control <name>` until `<uuid>.jsonl` exists under
  `$CLAUDE_CONFIG_DIR/projects/`, then `claude --continue --remote-control <name>` (decision 12).
  Exit `0` ends it; `69` with no marker parks it, open, saying why (decision 14); anything else
  is a crash, resumed after 2 s doubling to 60 s, the fifth consecutive one parking it (a
  10-minute run resets the count). SIGTERM is End: forwarded to `claude`. Ctrl-C and Ctrl-\ in
  the pane are ignored, so a parked session stays open with its message. Its state, one word
  (`running`, `backoff`, `parked`, `ended`), is `/tmp/drydock-session/state`; that directory must
  be the remote user's own and not a link, or the wrapper stays open saying so. It unsets the
  same two variables itself.
- **`drydock-claude-config` writes nothing** (decision 8: no seeding), reading the mode from
  `etc/feature.env`'s `CLAUDE_MODE`.

## The in-container clients: `src/drydock/bin/`

POSIX `sh`:

- `drydock-broker` — the transport, over `socat` or `nc -U`. It turns `app_permission_missing`
  into a sentence that says what to check, and prints any reason it does not know as it came,
  still exit `69`, so an older Feature fails cleanly against a newer server.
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
  stand-in broker, after `prepare-test-volumes.sh` prepares each scenario's volume as step 4 would
  (so `ubuntu-bare`, a non-`vscode` remote user with the uid update on, is exercised). That
  script's line is compared against `internal/container`'s owner helper by a Go test.
- The `per-workspace` scenario: the shim at both links, the fallback on a fresh volume, the links
  into the volume, root writing nothing, and no seeding. The shared scenarios are its control.
- `go test ./feature` — the shim and the wrapper on the host against a stand-in `claude` (never
  Claude Code): the version rule, the guards, the `EEXIST` race, the resume rule, the exit
  table, the crash budget, End; the two variables unset, read from the running process's
  `/proc/<pid>/environ`; and the wrapper in a real tmux session as Drydock starts it, with a
  canary secret swept from every process's argv, tmux's environment and options, and every file.
- `expect-fail/run.sh` — real builds that must fail, by name, beside a baseline that must come up,
  because the harness cannot express a scenario that should fail.
