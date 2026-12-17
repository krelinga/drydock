# test/install — the installer against real systemd

Neither script is part of `go test`.

## `run.sh`

Runs `deploy/install.sh` against real systemd, the official Caddy package, Debian's Docker (a
nested daemon) and the devcontainer CLI in a privileged container. It installs from a local copy
of the release assets via `DRYDOCK_DOWNLOAD_BASE`, so it exercises the one-liner's path. CI runs
it on every PR.

What it covers:

- refusal without Docker or the CLI; a real `devcontainer up` inside the running service's own
  mount namespace (and again through the installed binary as the docker guard: refused with no
  policy, run with one);
- fresh install, no-op re-run, upgrade, rollback, previews on and off, an unreadable key, a
  foreign Caddyfile;
- the secrets master key (created, never printed, kept across re-run and upgrade, a damaged one
  refused);
- `--ca-cert` (kept; without it the trust failure is named as one; with Caddy cut off from the
  socket the check still fails, with or without it);
- a mixed-case `--ui-host` (lowercased, sign-in works, an old `drydock.env` repaired,
  `drydock serve` refusing one); a preview domain under or beside the UI host (refused, nothing
  changed);
- the workspace root's mount: a warning, not a refusal, when it is not `nosuid,nodev` (naming only
  what is missing), and none once the runbook's bind mount is in under a running Drydock, which
  is not restarted and can still write there; a container's bind of a clone inherits both flags;
- `--vscode-ssh-host` (four malformed values refused with nothing changed or restarted; a good one
  kept in `drydock.env` and on drydock's command line, kept by a no-flag re-run that restarts
  nothing, and forgotten by `--no-vscode-ssh-host`);
- the Claude Code mode, per-workspace only: a fresh host records `per-workspace`, with no mode in
  `drydock.env`, the unit or drydock's command line; `--claude-mode` refused, whatever its value,
  with nothing replaced or restarted; an upgrade of a v0.26.1 `drydock.env` and unit carrying the
  mode succeeding, the new files carrying neither; a failed start rolled back from a unit without
  the mode (the control) and *not* rolled back from one with it, the new binary and unit left and
  the no-rollback sentence said, then fixed forward; a database recording `shared`, and one from
  before migration 10 with an instance row (both written by the scenario's `python3`), refused
  naming the switch on v0.26.1, with no file replaced, the database's bytes as they were and
  nothing started, and the real database upgraded beside them. The rollback's unstartable release
  answers the installer's read-only mode question by the installed binary;
- previews on — a preview certificate without the wildcard failing the final check, then every
  preview URL `401` over the wildcard verified with `--cacert` whatever it carries (the UI
  session, a token, a forged preview cookie, the right password), two labels deep no host at all —
  and off again (no preview site, no TLS answer);
- a first install *with* `--github-app-key` on a host with no `/etc/drydock` (every other App
  install finds the directory already made, which once hid a failure here);
- `--secrets-key` from nothing: a wrong size, base64, a missing file and a directory refused before
  anything is installed; the given bytes installed; the same key restarting nothing; a different
  key replacing it while no secret is stored, and refused with a secret stored — key
  byte-identical, drydock never stopped, the secret still served; a hex sweep of every installer
  output and the journal for the key bytes, the generated key included.

Then what a refusal or failure must not leave behind: a key refused during an upgrade (`v0.0.2`
stays installed and running from its own file; the runbook's re-run then upgrades), an interrupted
upgrade (a replaced binary under a running process: restarted and reported, and onto a broken
release rolled back to what was running), a failure after the key swap (drydock started again), a
`systemctl stop` that fails (a `PATH` shim: reported, no staged key left), and a 0-byte database
(refused, key unchanged).

## `live.sh`

- `live.sh vX.Y.Z` runs the README one-liner against a *published* release from GitHub. CI runs
  it.
- `live.sh --dir DIR vX.Y.Z` runs it against assets on disk, served the way GitHub serves them,
  and then as the README's **upgrade**: the release *Latest* on GitHub, with a password and a
  stored secret, upgraded by those assets with no flags (the session and the secret must survive).
  When *Latest* recorded the shared Claude Code mode (v0.26.1), the upgrade is first refused with
  nothing changed, then the runbook's *Upgrading to v0.27.0* step 1 is run on *Latest* (stop, its
  `drydock claude-mode … per-workspace`, its own installer again with `--claude-mode
  per-workspace`) before the upgrade, which must leave no mode in `drydock.env` or the unit.
  The release workflow's `verify` job runs this on the draft's assets.
