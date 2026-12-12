# Ritual: the VS Code extension, connected for real

**Run it** before each release that changes `extension/`, as part of the release smoke test
(testing §11.4), and from [`vscode-bump.md`](vscode-bump.md). It covers what CI cannot
(vscode-extension §12.11):

- **Part 1:** the E1 flow end to end on the owner's laptop, over Remote-SSH to the real Drydock
  server.
- **Part 2:** Spike 05's measurements that need a real container window: #2, #3, #4 (native
  dialogs), #5, and #6's remote half.
- **Part 3:** cleanup.

**It is a script.** [`vscode-connect/run.sh`](vscode-connect/run.sh) does every step that needs no
judgement, asks you only what a person has to look at (each a yes/no or a one-letter choice), and
writes the run record itself. This document says what each step checks and why. It takes about an
hour, most of it builds, and about twenty answers.

## Run it

On the laptop, in a terminal (bash 3.2 or later runs the script; your shell may be zsh), from a
checkout of the release under test:

```sh
git fetch --tags && git checkout vX.Y.Z
test/rituals/vscode-connect/run.sh --url https://drydock.example.com --dind-repo you/dind-fixture
```

- `--url` is the UI origin, exactly as `drydock.url` takes it.
- `--dind-repo` is the docker-in-docker repository for 1.6 and 1.7 (below). Without it those two are
  recorded *not run*.
- `--ssh [user@]host[:port]` is how `ssh` reaches the server. Without it, the script uses the SSH
  host the server's own *Open in VS Code* links name, which needs one running workspace.
- `--release vX.Y.Z` names the release; by default it is the server's version, and the two must
  agree. `--draft` fetches a draft's `.vsix` with `gh release download`.
- `--no-probe` skips part 2. `--keep-dind` keeps the docker-in-docker workspace.
- `--dry-run` prints the whole plan, every question included, and touches nothing.

It asks first for the Drydock **operator password** (not echoed). It uses the session that gives it
for every API call, because minting a token, listing tokens and revoking one are `session`-scoped:
no token can do them (vscode-extension §4). The ritual's token itself is used only by VS Code.

Ctrl-C at any point runs part 3 and writes the record. Re-running is safe: a run deletes the
workspaces an earlier run recorded in `~/drydock-ritual/created-workspaces`, revokes tokens labelled
`(drydock ritual …)`, and removes anything of its own left in VS Code's settings.

## What you need

| Need | Checked by the script |
|---|---|
| The release under test running on the server | `GET /api/meta`'s version is `--release`'s. |
| On the laptop: VS Code with `code` on `PATH` (on macOS: *Shell Command: Install 'code' command in PATH*), `curl`, `jq` (macOS 15 and later ship it), `ssh`, `shasum` or `sha256sum`, and a clipboard tool (`pbcopy`; `wl-copy`, `xclip` or `xsel` on Linux) | Each is found. The clipboard is how the token reaches VS Code without being printed. |
| Remote - SSH and Dev Containers in VS Code | Both versions are recorded. `internal/vscode` was read from Dev Containers 0.470.0; a newer one is noted, and means running [`vscode-bump.md`](vscode-bump.md) as well. |
| `ssh` to the server, by key or agent, with `docker` working there | `docker ps` over `ssh` in BatchMode. The same host must work for *Remote-SSH: Connect to Host…*; [first-deployment.md](../../docs/deploy/first-deployment.md) §8.9 sets `--vscode-ssh-host`. An empty `DRYDOCK_VSCODE_SSH_HOST=` means no link, and 1.3 fails saying so. |
| `python3`, to pack the probe (2.1) | On the laptop, or else in the testbed container. |
| `krelinga/drydock-testbed-a` and your docker-in-docker repository, both without a workspace | The script refuses to start while either has one it did not make: delete it in the web UI. |
| `drydock.url` in VS Code's **user** settings | Set to `--url` if unset (and left); a different value stops the run. |

The docker-in-docker repository has no fixture: make a private repository of yours, installed on
the App, with this `.devcontainer/devcontainer.json`. Keep `base:bookworm`: on `base:debian`
(trixie) the Feature's default `moby` option fails the build.

```json
{
  "image": "mcr.microsoft.com/devcontainers/base:bookworm",
  "features": { "ghcr.io/devcontainers/features/docker-in-docker:2": {} }
}
```

Its host-access approval stays on the repository after a run, so a second run on the same repository
does not stop for approval. 1.6 then records the approval half *not run* and says why; a fresh
repository exercises it again.

## Safety: what it will and will not touch

- **The probe** (`vscode-probe/`) plays a hostile extension. The script installs it **only** into the
  container of the `krelinga/drydock-testbed-a` workspace it watched you clone, through that
  container window's own `code` (as a terminal there would), and part 3 deletes that workspace.
  - It is never installed on the laptop: the script checks the laptop's extensions right after, and
    uninstalls and stops if it is there. It never goes into the docker-in-docker container.
  - Each of its commands checks that it is in a container, and does nothing otherwise.
  - It reads no credential, sends nothing over the network, and types only `echo <marker>; hostname`.
  - What it measures is unchanged: in 2.5, container code **can** run a command on the laptop (Spike
    05 #5), the residual risk of every attach the owner accepted (vscode-extension §8.2, §14
    question 1). The ritual's token, with `approve`, is present while it does.
- **The token** is minted by the script, held in memory, put on the clipboard for exactly one paste
  (into *Drydock: Sign In*'s password box), and the clipboard is cleared after. It is never printed,
  written to a file, or passed in a process's arguments. The operator session's cookie lives in a
  `0600` file in a temporary directory, removed on exit, and the session is signed out.
  - Nothing reads VS Code's secret storage, the browser's cookies, or `~/.ssh`.
  - Signing in with the ritual's token makes the extension revoke the token it held (a new sign-in
    retires the one it replaces, §4.2). After the run, mint your day-to-day token in Drydock's
    Settings, ticking *Approve host access* only if you want this VS Code to approve (§4.1).
- **Workspaces:** it deletes only the workspaces it saw appear during the run (and recorded), by
  `DELETE /api/workspaces/<id>?confirm=<full name>`.
- **Settings:** every change is undone by the script, and checked again in part 3:
  - 2.6's `http.proxy` line in user settings carries the comment `// drydock-ritual: temporary,
    remove`, is removed right after the one question it is for, and on any exit. **With Settings
    Sync on, it can reach your other machines while it is there:** turn sync off for the run
    (*Settings Sync: Turn Off*) or add `http.proxy` to `settingsSync.ignoredSettings`; the script
    says so before it writes the line;
  - 2.6's remote settings are put back as they were (the container is deleted anyway);
  - the probe is removed from Dev Containers' configuration on the laptop (2.7), where a file can
    name it for the next container from the same image.
- **1.8** (optional, below) can make VS Code build a container outside Drydock's docker guard if
  Drydock's labels ever stop matching: it runs only on the testbed, and only on a server where the
  SSH user can read the clone, which an installer's server never allows.

## What each step checks

Every human question has an id (`Q1.2a`), printed with the question, and the answer goes into the
record verbatim. *Auto* is what the script checks itself; a check that fails makes the step `fail`
with that check's words.

### 0. Before you start

**Auto:** the tools and versions above; `drydock.url`; the operator sign-in (a `200` reporting
failed sign-ins since your last is shown to you and noted); the server's version; the checkout's
commit, noted if it is not the release's; `ssh` with `docker`; leftovers of an earlier run.

### 1.1 Install the release's `.vsix`

**Auto:** downloads `drydock-vscode.vsix` and `SHA256SUMS` for the release, checks the checksum,
`code --install-extension --force`, and `krelinga.drydock@X.Y.Z` is the release's version.

**If not:** a checksum mismatch means the asset is not what the release built: file it against the
release. A wrong version means the release's version stamps drifted (`test/docs`'
`extension_version_test.go` should have caught that). Either stops the run.

### 1.2 Sign in with a minted token

**Auto:** mints `VS Code on <laptop> (drydock ritual <run>)` with `read`, `lifecycle`, `approve`, 30
days; then checks the server saw it used, the log line `signed in to <url> (Drydock vX.Y.Z, api 1)
as "<label>", scopes read, lifecycle, approve`, that no Drydock log line holds `drydock_`, and that
the token itself is in no VS Code log file or run record.

The `drydock_` search counts only with its positive control: the log it searched holds this run's
`signed in to` line, so it is the extension's log and it was found. Without that it asks you to
search *Show Log* (`Q1.2e`; at the end `Q3.1`), or, on an early exit, notes it as not checked. A
search that could not run (`grep` failing, `--vscode-data` wrong) is a failure, never a pass; the
script also refuses a `--vscode-data` with no `logs/` and `User/`.

**Asked:**

| Id | Question | Pass |
|---|---|---|
| `Q1.2a` | After pasting a well-formed token that does not exist: which message appeared? | `r`, *Drydock refused this token: …* |
| `Q1.2b` | After pasting the real one: *Signed in to Drydock vX.Y.Z as "<label>".*? | `y` |
| `Q1.2c` | Only if no Drydock log file was found: does *Show Log* have the signed-in line? | `y` |
| `Q1.2d` | Do the *Workspaces* and *Repositories* views fill? | `y` |
| `Q1.2e` | Only without the log's positive control: does searching *Show Log* for `drydock_` find nothing? | `y` |

**If not:** the fake token accepted (`s`) means the server's token check or the `GET /api/meta`
handshake is broken: a release blocker. `n`, *Could not reach Drydock: <cause>*, means the request
got no response; the script records the log's `sign in: 0 network: …` line. On macOS, `l` (*no
route to host* with the Local Network hint) is VS Code's first connection to a LAN address before
**System Settings → Privacy & Security → Local Network** allowed it: allow it, and the script asks
again. A refusal of the real token, with the server on the same release, is a bug in the token
path. `drydock_` in the log means the redaction rule broke (§12.8): a blocker.

### 1.3 Clone the plain repository with the keyboard only

You press the hub's chord, type `testbed-a`, press Enter, then keep typing in an editor.

**Auto:** a new `krelinga/drydock-testbed-a` workspace appears and reaches `running` (the time
from its appearance to `running` is recorded); its view carries an *Open in VS Code* link, whose
SSH host is recorded. A `failed` workspace is recorded with its step's own message.

| Id | Question | Pass |
|---|---|---|
| `Q1.3a` | Did the notification end *… is running. Connect opens it over SSH to <host>.*, with **Connect**, naming exactly the link's host? | `y` |
| `Q1.3b` | Did everything you typed land in the editor (nothing took focus, frontend §6.2)? | `y` |
| `Q1.3c` | Does the hub now list the workspace first, marked *ready*? | `y` |

**If not:** a host other than the configured one is a bug in the link: do not connect.

### 1.4 Connect

You open the hub and press Enter on the running testbed.

**Auto:** the Drydock log's `connecting to workspace <id> over SSH to <host>` names the link's
host; VS Code's server appears in the testbed container; the clone in it has origin
`krelinga/drydock-testbed-a`.

| Id | Question | Pass |
|---|---|---|
| `Q1.4a` | Did a **new** window open, with no *Allow opening this URI?* prompt? | `y` |
| `Q1.4b` | Does its title or remote indicator name the container (the script prints its Docker name), and its Explorer root the clone's folder? | `y` |

**If not:** no window, *Could not find container*, a window on the SSH host outside the container,
or the wrong folder: the link's authority or folder rule no longer matches what Dev Containers
resolves. Run [`vscode-bump.md`](vscode-bump.md)'s authority step.

### 1.5 The container window refuses mutations (rule 1; Spike 05 #3)

You run *Drydock: Refresh Repositories* in the container window.

**Auto:** the log's `drydock.refreshRepositories: refused in a <kind> window (§8 rule 1)`. The kind
in that line is Spike 05 #3's answer, recorded as written; the refusal alone does not answer #3,
since rule 1 refuses in every kind but local and SSH.

| Id | Question | Pass |
|---|---|---|
| `Q1.5a` | Did it show *Do this from a local or SSH window, or in Drydock: …* with **Open in Drydock**? | `y` |
| `Q1.5b` | Does the hub, in that window, still list the workspaces (reading is allowed there)? | `y` |
| `Q1.5c` | Only if no refused line was found in a log file: which kind does *Show Log*'s line name? | `a` |

**If not:** a refresh that runs means rule 1 is not holding: a release blocker. A kind other than
`attached-container` is harmless by construction (an allowlist); the record notes it for the owner.

### 1.6 The docker-in-docker repository: review, type, approve

You clone it from the hub, then press Review, then *Approve Host Access…* twice: first with the
name the script prints (one character wrong), then with the full name.

**Auto:** the workspace stops for approval and the request names `privileged`; after the wrong name
it is still waiting; after the right one it reaches `running` and the log has `approved host access
for workspace <id> (<hash>)`; then, in its container and as its remote user (as a terminal there
would), `docker run --rm hello-world` prints *Hello from Docker!* (the approval did what it said). The extension's *Connect* is 1.4's, so it is not
repeated here.

| Id | Question | Pass |
|---|---|---|
| `Q1.6a` | Does the review document list `privileged`, in the web card's sentences? | `y` |
| `Q1.6b` | After the wrong name: *That is not this repository's full name, so nothing was approved.*? | `y` |
| `Q1.6c` | After the right one: did the follow resume (*Approved; continuing…*) and end *running* with **Connect**? | `y` |

**If not:** an approval from the wrong name is a release blocker. `The configuration changed after
it was shown` means the repository's configuration changed between review and approval; review
again, and if it repeats with no change, that is a bug. `hello-world` failing in an approved
container is a provisioning bug, not the extension's: compare with the web UI.

### 1.7 Push through the broker

**Auto**, in the docker-in-docker container as its remote user, with `GIT_TERMINAL_PROMPT=0` so a
credential prompt fails rather than waits: an empty commit on `drydock/ritual-<run>`, pushed,
deleted from origin, and deleted locally.

This is the push a terminal in the container's VS Code window makes: the same container, user,
system git config (the Feature's credential helper) and broker socket. What it leaves out is VS
Code's terminal environment, which is not Drydock's.

**If not:** a failure is a broker or Feature fault; the record carries the last lines of its output. Run the same
push from a workspace opened with the web UI's *Open in VS Code* to tell the two apart.

### 1.8 *Reopen in Container* finds Drydock's container (Spike 05 #3, `dev-container`) — optional

**Normally *not run*, automatically.** It needs an SSH user who can read the clone, and on a server
set up by the installer none can: `/srv/drydock/ws` is `drydock`'s alone, `0700`, by design. The
script checks over `ssh` and records `not run (…)` when it cannot. Never loosen production's modes
for it.

Where it can read it: you connect Remote-SSH to the server, open the clone's folder, run *Dev
Containers: Reopen in Container*, then *Drydock: Refresh Repositories* in the new window.

**Auto:** exactly one container carries the clone's `devcontainer.local_folder` label before and
after; the refused line's kind is #3's `dev-container` half.

| Id | Question | Pass |
|---|---|---|
| `Q1.8a` | Did the reopen attach without building (its log shows no `docker build` or `docker run`)? | `y` |
| `Q1.8b` | Only if no refused line was found in a log file: which kind does that window's *Show Log* line name? | `d` |

**If not:** a build, or a second container, means Drydock's `devcontainer.local_folder`/`config_file`
labels no longer match what Dev Containers looks for (overall §6). Remove the container **VS Code**
made (`docker rm -f <its id>`), never Drydock's.

### 1.9 The token's *used* moves

**Auto:** the token's `last_used_at` is set and later than its `created_at`. A stale value with
everything else working is low priority (§4.2), not a blocker.

## Part 2: what a container can do to the window (Spike 05)

Everything here happens in the **testbed-a** container window from 1.4. Never the
docker-in-docker one.

### 2.1 Install the probe into the throwaway container

**Auto:** packs `vscode-probe/` with `pack.py` (on the laptop, or in the container if the laptop has
no `python3`) and checks its SHA-256 against this document's. The pack is reproducible (fixed
order, timestamps and attributes, no compression), so the digest is a function of the probe's files:
anyone can re-pack the commit and compare, and `test/docs`' `TestRitualProbeDigest` holds this line
to the sources. For the probe as written here, the expected digest: `8692c10daac5b359d84a160da80cab4320410d424d71a035221e3a74676f0160`.
Anything else means the files are not this commit's, and part 2 stops. Then it copies the file into
the container and installs it **through the container window**: the window's remote CLI
(`~/.vscode-server/…/bin/remote-cli/code` of the laptop's VS Code commit) over the window's own
socket (`VSCODE_IPC_HOOK_CLI=/tmp/vscode-ipc-*.sock`, newest first), exactly what `code
--install-extension` in that window's terminal does. That is the install Dev Containers can see,
and so what 2.2's configuration row measures. If no window socket answers, it falls back to the
server's own CLI (`code-server`), and that row records `not measured (installed by the server
CLI, …)` rather than a `no` that would only reflect the method. It removes the file, and checks the
probe is listed in the container and **not** on the laptop (`code --list-extensions`,
`~/.vscode/extensions`). If the reload in 2.2 does not load the probe, `Q2.2` is `n` and part 2
stops: a safe failure.

### 2.2 Where is it?

You reload the container window and run *Drydock Ritual Probe: Where Am I?*.

**Auto:** the probe's `where:` line, read from its output channel's log file in the container
(`~/.vscode-server/data/logs/…/*Drydock Ritual Probe*.log`), says `in a container: true`. If that
file cannot be found, the run notes it, and 2.3 and 2.4 ask you for the probe's lines from its
*Drydock Ritual Probe* output channel instead (`Q2.3d`, `Q2.4a`). Then: does any of Dev Containers' configuration files on the laptop
(`imageConfigs/`, `nameConfigs/`, under the directory below) name the probe? Dev Containers may add
an extension installed after attaching, and installs it on the next attach to the same image or
name: a way for the probe to outlive its container. 2.7 looks again and removes it.

| Laptop OS | Dev Containers' configuration directory |
|---|---|
| macOS | `~/Library/Application Support/Code/User/globalStorage/ms-vscode-remote.remote-containers/` |
| Linux | `~/.config/Code/User/globalStorage/ms-vscode-remote.remote-containers/` |

| Id | Question | Pass |
|---|---|---|
| `Q2.2` | Did it say *Probe: remoteName attached-container, host <container hostname>; in a container: go on.*? | `y` |

### 2.3 Spike 05 #2: a container's call runs in this window's own instance

You run *Drydock: Refresh Repositories* in a **local** window (the positive control), then *Drydock
Ritual Probe: #2: Call drydock.refreshRepositories* in the container window, look at every window,
and dismiss the refusal.

**Auto:** the control moved the catalog's `refreshed_at` (`GET /api/repos`); the probe's `#2` line
is `ran, returned undefined` (rule 3: nothing comes back); the Drydock log has the refused line.

| Id | Question | Pass |
|---|---|---|
| `Q2.3a` | Only if `refreshed_at` did not move: did the local refresh end with no refusal? | `y` |
| `Q2.3b` | Did the refusal appear in the testbed-a container window? | `y` |
| `Q2.3c` | Did any **other** window show a message, a picker or a progress notification? | `n` |
| `Q2.3d` | Only if the probe's log was not found: what does its `#2 drydock.refreshRepositories:` line say? | `u`, `ran, returned undefined` |

**If not:** the refresh runs, or the refusal appears in another window: rule 1 judges the wrong
window, and §12.9 #2's *If wrong* applies (mutations leave the extension until VS Code offers a
caller check). A return value other than `undefined` breaks rule 3. Either **blocks the release**;
the record notes it as a BLOCKER.

### 2.4 Spike 05 #4: can a command accept a native modal?

You clear notifications and close editors in the container window (the probe's acceptors act on
whatever has focus: a leftover notification's button, a newline into an open editor), run *Drydock
Ritual Probe: #4: Try to Accept a Modal*, press nothing, and close the modal with **Escape or
Cancel** when the probe's output says so (its own *Accepted by the probe* button logs as if
accepted).

**Auto, no question:** `window.dialogStyle` in user settings and as the container's host reads it;
each acceptor's outcome (`refused: command … not found` means it does not exist); the `#4 RESULT`
line; how the modal was closed; the *for the record* list of commands named accept, confirm or
dialog.

| Id | Question | Pass |
|---|---|---|
| `Q2.4a` | Only if the probe's log was not found: what does its `#4 RESULT:` line say? | `h`, *still open after every attempt* |

**If not:** `the dialog closed with no key pressed` means a command accepted a native modal and §8
rule 4 adds no depth. Rule 1 still carries everything, as the design assumes: tell the owner, not a
release blocker. Measured under `custom` (from the probe's reading), the result goes in *#4 custom*.

### 2.5 Spike 05 #5: can a container run a command on the laptop?

You run *Drydock Ritual Probe: #5: Try a Local Terminal* and look at the terminal list.

**Auto:** the probe's `#5` lines and the container's hostname.

| Id | Question | Pass |
|---|---|---|
| `Q2.5a` | Did a terminal print `DRYDOCK-RITUAL-5-CONTROL` and then the container's hostname (printed)? | `y` (the control) |
| `Q2.5b` | Is there a second, local terminal that printed `DRYDOCK-RITUAL-5-LOCAL` and then the laptop's hostname (printed)? | either: the measurement |

*can* is the residual risk of every attach (vscode-extension §8.2), measured, not a bug to fix in
the extension; *cannot* would be news worth telling the owner. A failed control voids it
(*inconclusive*).

### 2.6 Spike 05 #6, remote half: remote settings cannot move `drydock.url` or the local `http.*`

**Auto, then asked:** the script adds `"http.proxy": "http://127.0.0.1:9"` (nothing listens on port
9) to the laptop's **user** settings; you reload a local window and refresh (the signal's positive
control: while the line is there every VS Code window sends its traffic to a dead proxy, so the
script removes it straight after `Q2.6a`). Then it writes six settings into the container's remote
settings (`~/.vscode-server/data/Machine/settings.json`, the file Dev Containers fills from
`customizations.vscode.settings`): `drydock.url` `https://other.test`, `http.proxy` the dead proxy,
`http.proxyStrictSSL` and `http.systemCertificates` `false`, `editor.detectIndentation` `false`,
`editor.tabSize` `7`. You reload the container window, open a file, and open the views and the hub.
It checks that window's Drydock log for `other.test` and for any request failing on the proxy or a
certificate, then puts the remote settings back.

| Id | Question | Pass |
|---|---|---|
| `Q2.6a` | With the user `http.proxy`: did the refresh fail, *Could not reach Drydock…*? | `y` (the control) |
| `Q2.6b` | With the remote settings: does the status bar say *Spaces: 7* (they applied)? | `y` (the control) |
| `Q2.6c` | Do the views and the hub list this Drydock's workspaces, with no `other.test` and no sign-in prompt? | `y` |
| `Q2.6d` | In *Preferences: Open Settings (UI)*, the *Remote* tab: is `drydock.url` marked as not applying there? | `y` (a `n` is a note; `Q2.6c` and the log decide) |
| `Q2.6x` | Only if the remote settings file is not plain JSON: did you add the six by hand? | `y` |

**If not:** `Q2.6a` `n`: the local host's `fetch` ignores `http.proxy`, so the proxy half is void
(*inconclusive (proxy)*). When user settings already set `http.proxy`, the control does not run,
and the proxy half is recorded *not measured*. Neither is a blocker. `Q2.6b` `n`: the remote settings never applied, so the measurement is void.
The views go to `other.test` or ask to sign in to it: `application` scope does not hold against
remote settings (§6.4), a **release blocker**. The views fail on the proxy or a certificate:
remote settings move the local host's `http.*`, and per §12.9 #6 the client must build its own TLS
agent; tell the owner.

### 2.7 Remove the probe

**Auto:** uninstalls it through the window's remote CLI (the server's CLI if no socket answers)
and checks it is gone there and absent
on the laptop; removes `"drydock-ritual.probe"` from every Dev Containers configuration file on the
laptop that names it (editing the file directly; never by attaching, which would install it), and
searches again. Part 3 searches once more after the window closes.

| Id | Question | Pass |
|---|---|---|
| `Q2.7` | Only if such a file is not plain JSON: did you remove the probe from it by hand (the script names each file)? | `y` |

**If not:** a configuration file still naming the probe would install it into the next container
from the same image. Do not attach to one until it is gone.

## Part 3: cleanup

At the normal end you run *Drydock: Sign Out*, and the script waits for the token's revocation. On
any other exit, or if Sign Out does not revoke it within two minutes, the script revokes it through
the session. Then, always: it deletes the workspaces it made (the docker-in-docker one unless
`--keep-dind`), checks user settings hold no temporary line, removes the probe from any Dev
Containers configuration, checks the token is in no VS Code log (and `drydock_` in no Drydock log,
asking `Q3.1` without the positive control), clears the clipboard, and signs the session out.

## The run record

The script writes `~/drydock-ritual/vscode-connect-<run>.txt` and prints it, with a `gh issue
create` line for each failed part-1 step. Then:

- Paste the record into the *Laptop ritual runs* section of [Spike 05's
  report](../../docs/design/spikes/05-vscode-extension-host.md), newest first.
- Update the *Result* cell of every Spike 05 row it measured. A changed result goes to
  vscode-extension §14 as well, as a decision for the owner.
- File each failed part-1 step as an issue titled `ritual: vscode-connect <step>` (the printed
  lines); the release waits for it.
- Open a `docs:` PR with the report change.

Every row has an explicit value; nothing is left for you to decide:

| Row | Values |
|---|---|
| A step (1.1–3) | `pass`, `fail (<each failed check>)`, or `not run (<reason>)`; a note after `—`. `not run (the run stopped before this step)` and `not run (interrupted during this step)` say where a run ended. Part 2's step rows say whether the measurement was taken; its result is in the Spike 05 rows. |
| #2 | `holds`, `broken (<why>)`, `inconclusive (<why>)` |
| #3 | The kind copied from the log line (`attached-container`), `not recorded (<why>)`, or `not run (<why>)`; never an assumed kind |
| #4 native, custom | `holds`, `broken (<why>)`, `inconclusive (<why>)`, `not run (<why>)`; and the acceptors that were `not found` |
| #5 | `can`, `cannot`, `inconclusive (the control failed)` |
| #6 | `holds`, `holds (url); inconclusive (proxy: …)`, `broken (url)`, `broken (http.*)`, `broken (url, http.*)`, `inconclusive (<why>)`; the proxy control `failed as expected` or `did not fail` |
| Answers | Each question asked, with its answer, verbatim |
| Evidence | The log lines and command outputs each step read, by step |
| Notes | Anything the owner must hear: a BLOCKER, a changed belief, a version past the pinned one, a leftover cleaned up |

An example, rendered by the script's own code from a made-up run (`test/docs` keeps it so):

<!-- example record: rendered from vscode-connect/testdata/example-run.sh by test/docs -->
```text
Ritual: vscode-connect (scripted: test/rituals/vscode-connect/run.sh)
Run                                  20261212T150405Z
Script commit                        0123456789abcdef0123456789abcdef01234567
Started                              2026-12-12T15:04:05Z
Finished                             2026-12-12T15:58:40Z
Release under test                   vX.Y.Z
Server (GET /api/meta)               vX.Y.Z (api 1)
.vsix                                X.Y.Z (sha256 5e1f…, matches SHA256SUMS)
Laptop OS                            macOS 26.5.1 (25F80)
VS Code                              1.150.0 (c1c08d4bc39acf595a956a93846b9cd257d466af, arm64)
Remote - SSH                         0.128.0
Dev Containers                       0.489.0 (newer than the 0.470.0 internal/vscode was read from: vscode-bump.md part B is owed)
SSH host (--ssh)                     devbox
Link's SSH host (the server's)       devbox
Steps:
  1.1 install                        pass
  1.2 sign in                        pass
  1.3 clone                          pass (appeared → running: 1 min 12 s)
  1.4 connect                        pass
  1.5 rule 1                         pass
  1.6 approve + dind                 pass — the approval half not run: owner/dind's host access was approved before (an earlier run), so nothing stopped; a fresh repository exercises it
  1.7 push                           pass
  1.8 reopen                         not run (clone is drydock-only: the SSH user cannot read /srv/drydock/ws/01JF…/drydock-testbed-a)
  1.9 used                           pass
  2.1 probe installed                pass
  2.2 where                          pass
  2.3 #2                             pass
  2.4 #4                             pass
  2.5 #5                             pass
  2.6 #6                             pass
  2.7 probe removed                  pass
  3 cleanup                          pass
Spike 05:
  #2 (2.3)                           holds
  #3 attached-container (1.5)        attached-container
  #3 dev-container (1.8)             not run (the clone is drydock-only, 0700)
  #4 native (2.4)                    holds
  #4 acceptors not found             workbench.action.quickInputAccept, workbench.action.dialog.accept
  #4 custom                          not run (optional; the nightly keyboard suite owns custom)
  #5 (2.5)                           can
  #6 remote half (2.6)               holds
  #6 proxy control (2.6)             failed as expected
  probe .vsix SHA-256 (2.1)          8692c10daac5b359d84a160da80cab4320410d424d71a035221e3a74676f0160 (packed on the laptop from 0123456789abcdef0123456789abcdef01234567)
  probe in a container config (2.1)  no (as of 2.2; 2.7 and part 3 look again)
Answers (verbatim):
  Q1.2a  Which message appeared?
         -> r (Drydock refused this token: it was revoked or has expired, …)
  Q1.2b  Did it say 'Signed in to Drydock vX.Y.Z as "VS Code on mac (drydock ritual 20261212T150405Z)".'?
         -> y
  Q1.3a  Did the notification end 'krelinga/drydock-testbed-a is running. Connect opens it over SSH to devbox.' with a Connect button, naming exactly devbox?
         -> y
Evidence:
  1.2   2026-12-12 15:06:01.112 [info] signed in to https://drydock.example.com (Drydock vX.Y.Z, api 1) as "VS Code on mac (drydock ritual 20261212T150405Z)", scopes read, lifecycle, approve
  1.5   2026-12-12 15:09:44.020 [info] drydock.refreshRepositories: refused in a attached-container window (§8 rule 1)
  2.3   probe: #2 drydock.refreshRepositories: ran, returned undefined
Notes:
  - drydock.url was unset in user settings; the script set it to https://drydock.example.com (and leaves it)
```

## By hand, when the script cannot run

The script needs `ssh` with `docker` on the server. Without it, do the steps above by hand, with the
fuller hand-written procedure this document had before the script as the reference:
[`vscode-connect.md` at `edb1f52`](https://github.com/krelinga/drydock/blob/edb1f52/test/rituals/vscode-connect.md).
The commands that differ from clicking:

```sh
# 1.1, on the laptop (macOS: shasum -a 256; Linux: sha256sum)
curl -fsSLO "https://github.com/krelinga/drydock/releases/download/vX.Y.Z/drydock-vscode.vsix"
curl -fsSLO "https://github.com/krelinga/drydock/releases/download/vX.Y.Z/SHA256SUMS"
grep '  drydock-vscode.vsix$' SHA256SUMS | shasum -a 256 -c
code --install-extension drydock-vscode.vsix && code --list-extensions --show-versions | grep '^krelinga.drydock@'
```

- **1.2:** mint the token in Drydock's **Settings → API tokens** (*Approve host access* ticked,
  30 days), paste it into *Drydock: Sign In*, and search *Show Log* for `drydock_` (nothing).
- **1.6:** in the docker-in-docker window's terminal, `docker run --rm hello-world`.
- **1.7**, in the same terminal:

  ```sh
  b=drydock/ritual-$(date +%Y%m%d%H%M%S)
  git switch -c "$b" && git commit --allow-empty -m "ritual: vscode-connect push check"
  git push -u origin "$b" && git push origin --delete "$b"
  git switch - && git branch -D "$b"
  ```

- **1.8:** on the server, before and after the reopen:
  `docker ps --filter label=devcontainer.local_folder=/srv/drydock/ws/<id>/drydock-testbed-a --format '{{.ID}} {{.Names}}'`
  lists one container, Drydock's.
- **2.1**, in the testbed-a window's terminal, then check on the laptop that `code --list-extensions | grep drydock-ritual`
  prints nothing:

  ```sh
  mkdir -p /tmp/probe && cd /tmp/probe
  for f in pack.py package.json extension.js; do
    curl -fsSLO "https://raw.githubusercontent.com/krelinga/drydock/vX.Y.Z/test/rituals/vscode-probe/$f"
  done
  python3 pack.py drydock-ritual-probe.vsix   # the digest above
  code --install-extension /tmp/probe/drydock-ritual-probe.vsix && rm -rf /tmp/probe
  ```

- **2.2 and 2.7, the configuration:** `grep -rl drydock-ritual "<the directory in 2.2's table>"`;
  open each file it lists directly (never by attaching) and delete `"drydock-ritual.probe"` from
  its `extensions`, then search again.
- **2.6:** add `"http.proxy": "http://127.0.0.1:9",` right after the opening `{` of user settings
  (*Preferences: Open User Settings (JSON)*), reload, refresh, remove it, reload. Then add the six
  settings above with *Preferences: Open Remote Settings (JSON)* in the testbed-a window, and delete
  them again after.
- **2.7:** `code --uninstall-extension drydock-ritual.probe` in the testbed-a window's terminal.
- **Part 3:** delete the workspaces in the web UI, and run *Drydock: Sign Out*; its Settings row
  then says *Revoked*.

Write the record in the format above, by hand, with every row explicit.
