# test/container — the container tier

Real Docker (the devcontainer's DinD, or the CI runner's) and the real `devcontainer` CLI. Each
test runs under its own random label prefix. Tests skip without Docker unless
`DRYDOCK_REQUIRE_DOCKER` is set, which CI does.

What it covers:

- **Reconciliation**: adopt-an-orphan and died-unobserved against real containers; the cleanup
  helper sweep beside a workspace container, one carrying both labels, and another prefix's helper.
- **Credentials** (Phase 3): a real `devcontainer up` with the Feature from this checkout and the
  workspace's broker directory bind-mounted. Inside, git pushes a `drydock/` branch through the
  helper; a push to `main` is refused, the other repository is unreachable, and there is no socket
  but its own (with another workspace's open beside it on the host) and no Docker socket.
- **A Drydock restart under the running container** — `CloseAll` and a fresh `Broker` on the same
  directory, a new socket inode (the old one held by a hard link, as a file mount would hold it, so
  a reused inode number cannot fake the check) — after which `drydock-broker PING`, a push and the
  prelude still work, and again over a symlink root in the container planted at the socket's name;
  mounting the socket file instead fails it with exit 69. `TestLegacyBrokerMountAsDockerReportsIt`
  checks the legacy-mount reading against real `docker inspect`.
- **Secrets** (Phase 4): a suite run through the Feature's `CLAUDE_ENV_FILE` passes while a secret
  is granted and fails on the next command once it is not; a hostile value runs nothing; no value
  is in any `/proc/*/cmdline` or `docker inspect`.
- **The walking skeleton** (Phase 2): `POST /api/workspaces` through the real server, signed in,
  for a repository with a config and one without, both reaching `running` with the published
  Feature, the clones untouched and no token anywhere in the tree or the database; a secret
  granted to one reaches its `CLAUDE_ENV_FILE` prelude and not the other's. The configured one's
  `forwardPorts`, read by the real CLI, become the port registry's declared rows — labelled, off —
  and the minimal configuration declares none. Each clone is named after its repository, one with
  capitals and a dot among them: the container's `devcontainer.local_folder` and clone mount, the
  workspace folder `/workspaces/<name>` in the name's case (where exec runs, and the trust record
  the Feature writes), and the image `vsc-<name lowercased>-<hash>` that `container.BuiltImages`
  computes.
- **Claude** (Phase 5, per workspace): each workspace mounts its own config volume
  (`<prefix>-claude-<id>`, local, labelled with its id), what one writes there another does not
  read, and each runs the pinned `claude`; the volume owner helper, and a first workspace whose
  remote user is not vscode; `TestThePerWorkspaceModeEndToEnd`'s sign-in check (never a real
  login: `signed_out`), the session gate, and a delete that logs out and removes that volume; a
  paused container refuses the `docker exec` that ends a session, and once unpaused takes its
  `SIGTERM`.
- **Previews** (`TestViteHMRThroughThePreviewProxy`): a workspace from `node:22-bookworm-slim`
  (the pinned Claude base, with `remoteUser: node`), Vite installed from npm and serving the clone,
  nothing published, reached through the real preview socket after the handshake — Vite sees
  `Host: localhost:5173` and refuses the preview host under `passthrough`, an event stream
  streams, and the HMR socket says `connected`, echoes a custom event and delivers the hot update
  for a file edited on the host; then `docker stop` behind Drydock's back and the denied page.
- **Port discovery** (`TestDiscoveryReadsARealContainer`, PF §13 step 5): a container serving on
  an undeclared `0.0.0.0:8000` and on `127.0.0.1:9229` is read from the host — this unprivileged
  user, `/proc/<pid>/net/tcp`, nothing run inside — and the real scanner lists both, off, the
  second classified loopback; `docker restart` gives a new PID, which the next read follows; a
  host-network container's table is never read.
- **The host-access gate** (design §6): the tier's own `runArgs: --network=host` is pre-approved
  per repository (`approveHostNetwork`, hashed by the same function); a docker-in-docker repository
  stops `needs_approval` with no container, is approved through the API and comes up privileged;
  and the lifecycle test rewrites `devcontainer.json` from inside a running container with an
  `initializeCommand` that touches a host canary — the rebuild stops, the canary absent and a stale
  hash refused, and once approved it runs and the canary appears.
- **The docker guard**: the test binary is the guard (`main_test.go`), and
  `TestTheGuardRefusesAMovedTag` is the tag race for real — a Feature from the tier's registry
  whose tag moves to one declaring `privileged` when a `devcontainer` wrapper on `PATH` starts
  `up`; step 3 sees nothing, `up` is refused naming privileged and no container carries the label;
  approved, the same workspace comes up `Privileged=true`; and with the approval narrowed and the
  tag moved back, `docker start` of that privileged container is refused.
- **A Feature build is its own** (`TestFeaturesAreThisBuildsOwn`, #182): six ups in turn,
  alternating two marker versions whose files differ only in content, with the CLI's `Date.now`
  pinned so every up stages its Features in a folder of one name — the key BuildKit's copy of the
  build context is held under, with buildx's node id — and each installs the version it declared.
  Without each up's own `BUILDX_CONFIG`, every run had one install another's.
- **Lifecycle**: provision → stop → start → rebuild → delete.
- **Reopen in Container** (`vscode_test.go`): Drydock's guarded `up` labels the container
  `devcontainer.local_folder`/`devcontainer.config_file`, and a plain `devcontainer up
  --workspace-folder <clone>` with no id-labels — what VS Code computes — reports that container
  and makes no other, for a repository with a configuration and one running Drydock's minimal one
  once a configuration is added, the clone named after a repository with capitals and a dot;
  the Open in VS Code link names Docker's real name and
  `/workspaces/<name>` in the name's case; a start of a stopped container, labelled or from before the labels,
  reattaches; and a pre-label container rebuilt gets the labels with the same `${devcontainerId}`
  volume. The control: a container made the old way, which the same command does not find.

## Network-bound steps are bounded

`devcontainer up` is cut off after 6 minutes, `devcontainer read-configuration` after 2 (inside
Drydock's own three-minute bound on it, so the dump lands first) and `docker pull` after 3 (one
retry, for a pull), by `bound_test.go`, so a hang fails its own test inside the package's timeout (`-timeout 20m` in
`.github/actions/go-suite`; CI run 37899159383 hung 9m50s in one `up` and took the whole package
down). On a cut-off the CLI's stdout and stderr tails, the process tree and `docker ps -a` are
printed to stderr under a `BOUND:` heading *before* the CLI is stopped, which names the fetch it
was stuck in. `up` is never retried: that would hide the flake the dump exists to name. Use
`manager(p)` or `newServer`, never a bare `subproc.Exec{}` or `server.New`, for anything that runs `up`
or `read-configuration`.
