# Spike 05 — What the VS Code extension assumes about VS Code

**Question** ([vscode-extension design](../vscode-extension/vscode-extension-design.md) §12.9):
nine beliefs about undocumented or unmeasured VS Code behaviour that the extension's design leans
on. Each is measured against the pinned VS Code, or marked for the laptop ritual where measuring
it needs a real Remote-SSH attach, a real container window or another OS. Nothing here is guessed:
an item not measured says so.

**Answers so far:**

| # | Belief | Result |
|---|---|---|
| 1 | `NODE_EXTRA_CA_CERTS`, set on the launched VS Code, reaches the extension host's `fetch` | **Wrong.** The variable is in the extension host's environment, and its `fetch` still refuses the tier's certificate. The design's fallback holds: the CA in the system store, with `http.systemCertificates` on (VS Code's default), is trusted. CI uses it. |
| 2 | A command a container window's remote host invokes runs in that window's own local instance | **Right** (laptop ritual, 2026-12-10). The probe's call of `drydock.refreshRepositories` from the container was refused in the container window and no other, and returned `undefined`. Rule 1 judges the right window. |
| 3 | `remoteName` is `attached-container` / `dev-container` in those windows | **Still open.** The 2026-12-10 run did not record the kind from 1.5's log line (assumed `attached-container`; the refusal itself does not answer it, since rule 1 refuses in every kind but local and SSH), and did not run 1.8 (`dev-container`): the clone is `drydock`'s alone, `0700`. **Laptop ritual.** |
| 4 | No workbench command accepts a modal, under either `window.dialogStyle` | **Native: right** (laptop ritual, 2026-12-10, macOS): the modal stayed open through every acceptor the probe tried (three ran; two of its five names were stale on 1.150.0, see the run's notes). **Custom: not measured**, the nightly keyboard suite's (§12.6, not built yet). |
| 5 | Whether a remote host can run `workbench.action.terminal.newLocal` then `sendSequence` | **It can** (laptop ritual, 2026-12-10, macOS). The probe, in the container, opened a local terminal that printed the laptop's hostname: **container code can run code on the laptop.** The residual risk of every attach (vscode-extension §8.2) is measured, not assumed; the owner accepted it as the residual risk of an attach (§14 question 1, 2026-12-11). |
| 6 | `application`-scoped settings are ignored in remote and workspace settings; remote settings cannot move the local host's `http.*` | **Right, both halves.** Workspace: a workspace `.vscode/settings.json` setting `drydock.url` does not change the effective value, and VS Code reports no workspace value for it, while `editor.tabSize` from the same file applies (the control). Remote (laptop ritual, 2026-12-10): remote settings moved neither `drydock.url` nor the local `http.*`, and a dead `http.proxy` in *user* settings did break the refresh (the control). |
| 7 | VS Code's default keybindings can be read from an extension | **Right.** `openTextDocument(vscode://defaultsettings/keybindings.json)` returns the document (1054 bindings on 1.105.1), extensions' contributions included; the `openDefaultKeybindingsFile` fallback is not needed. |
| 8 | `notification.acceptPrimaryAction`'s default key per platform | Not measured: a per-platform keymap question. **The keymap ritual** (§12.11). |
| 9 | VS Code's test resolver can be built and loaded for a real remote host in CI | Not attempted. The tier keeps a reported `remoteName` and workspace settings, as designed. |

- **Verified against:** VS Code 1.105.1 (linux-x64, the pinned archive, checked by SHA-256), Node
  24, Ubuntu noble, headless under `xvfb-run`, `--password-store=basic`.
  The laptop rows (#2–#6's remote half) against VS Code 1.150.0 on macOS 26.5.1, Remote - SSH
  0.128.0 and Dev Containers 0.489.0 (*Laptop ritual runs*, below).
- **Date:** 2026-10-13; the laptop ritual 2026-12-10.
- **Harness:** the extension-host tier itself — `extension/test/host/` (see *Reproducing*). Its
  specs are the measurements, and it writes each one to a results file.

---

## Results

### 1 — Trusting a test CA in the extension host

The extension-host tier launched VS Code with `NODE_EXTRA_CA_CERTS` naming the tier's CA, in the
environment of the whole VS Code process and again in `extensionTestsEnv`. Inside the extension
host, `process.env.NODE_EXTRA_CA_CERTS` named the CA, and `http.systemCertificates` was `true`. The
extension's sign-in — `fetch` of `GET /api/meta` through the tier's Caddy — never reached the server
(the tap saw nothing), and a direct `fetch` of the wrong-host Caddy failed with
`UNABLE_TO_VERIFY_LEAF_SIGNATURE`: the chain was not trusted at all, so the name was never checked.

With the CA installed in the system store (`test/extension/system-ca.sh`: `/usr/local/share/ca-certificates`,
`update-ca-certificates`) the same run signs in over HTTPS, and the wrong-host Caddy — a valid chain
for `other.test` — fails with `ERR_TLS_CERT_ALTNAME_INVALID`. That is the control: validation is on,
and it is the system store doing the work.

**Consequence:** the extension-host tier needs root once per run to trust its CA. CI does it on a
runner that lives for one job. `test/extension/run.sh host` never edits a trust store: it refuses
unless `DRYDOCK_EXTENSION_CERTS` names a CA the system store already verifies, and prints the two
commands that make (and later remove) one. The client tier, which runs the extension's client in
plain Node, keeps `NODE_EXTRA_CA_CERTS`.

What this does **not** say: why VS Code's patched `fetch` ignores the variable (plausibly its proxy
agent passes the certificates it loads as `ca`, replacing Node's defaults). It is a measurement of
1.105.1 and is re-measured on every bump.

### 6 — `application` scope against workspace settings

User settings: `drydock.url` = the stack's origin. Workspace `.vscode/settings.json`:
`drydock.url` = `https://other.test` and `editor.tabSize` = 7. In the extension host,
`getConfiguration('drydock').get('url')` is the stack's origin and `inspect('url').workspaceValue`
is `undefined`; `editor.tabSize` is 7. The remote-settings half (a container's
`customizations.vscode.settings`) needs a real container window.

### 7 — Reading the default keybindings

`vscode.workspace.openTextDocument(Uri.parse('vscode://defaultsettings/keybindings.json'))` resolves
from an extension, with VS Code's defaults and every installed extension's contributions (ours,
`drydock.go` on `ctrl+shift+alt+d`, among them — the tier's control that the chord is found when it
is there). No default binding uses the hub's chord on Linux; `ctrl+shift+p` is
`workbench.action.showCommands` (the second control).

---

## Reproducing

```sh
cd extension && npm ci && cd ..
dir=$(sudo test/extension/system-ca.sh install)   # name-constrained; its key deleted once the leaves are signed
DRYDOCK_EXTENSION_CERTS=$dir DRYDOCK_HOST_RESULTS=/tmp/results.json test/extension/run.sh host
sudo test/extension/system-ca.sh remove "$dir"    # untrusts it and deletes the directory
```

`/tmp/results.json` holds each spec's result and the measurements above (`spike`). For #1's
negative — the CA named by `NODE_EXTRA_CA_CERTS` alone, not in the system store — run
`DRYDOCK_SPIKE_05_NEGATIVE=1 DRYDOCK_HOST_RESULTS=/tmp/negative.json test/extension/run.sh host`:
the run fails, the sign-in spec with nothing reaching the tap, and `1-wrong-host-control` is absent
because the wrong-host fetch failed with `UNABLE_TO_VERIFY_LEAF_SIGNATURE` instead.

**The system-store CA** (`system-ca.sh`) is a root trusted machine-wide for the run, so it is held
to what the run needs: critical `nameConstraints` permitting only `drydock.test`,
`drydock-preview.test` (and its subdomains) and `other.test`, and excluding every IP address; its
private key deleted as soon as the three leaves are signed; its directory made by `mktemp` as root,
`0700`, and trusted before it is handed to the invoking user. `run.sh host` refuses a trusted CA
without the constraint, or with its key still on disk.

The items marked *laptop ritual* are measured on the owner's laptop (§12.11):

- [`test/rituals/vscode-connect.md`](../../../test/rituals/vscode-connect.md), run by its script
  ([`vscode-connect/run.sh`](../../../test/rituals/vscode-connect/run.sh)), which asks only yes/no
  questions and writes the run record:
  - part 1's 1.5 and 1.8 (optional) measure #3;
  - part 2 measures #2, #4 (native dialogs), #5 and #6's remote half, with a throwaway probe
    extension ([`test/rituals/vscode-probe/`](../../../test/rituals/vscode-probe/)) installed only into a
    throwaway container.
- [`test/rituals/vscode-keymap.md`](../../../test/rituals/vscode-keymap.md) measures #8 on macOS
  and Windows.
- [`test/rituals/vscode-bump.md`](../../../test/rituals/vscode-bump.md) re-runs all of it, and the
  CI half above, when the pin or the Remote extensions move.

An item no run below has answered stays open in the design's §14.

## Laptop ritual runs

Each run's record, newest first. From the second run on it is the file the ritual's script
writes, pasted whole (the first run below was filled by hand, in the format before the script). A
run changes the *Answers so far* row of every item it measured.

### 2026-12-10 — the first run (owner)

```text
Ritual: vscode-connect            Date: 2026-12-10   Release: v0.19.2 (server and .vsix)
Laptop OS: macOS 26.5.1 (25F80)   VS Code: 1.150.0 (c1c08d4bc39acf595a956a93846b9cd257d466af)
Remote - SSH: 0.128.0             Dev Containers: 0.489.0
1.1 install ............ pass        1.2 sign in ............. pass (deviation, see Notes)
1.3 clone .............. pass        (Enter → running: 1 min)
1.4 connect ............ pass        1.5 rule 1 ............. pass
1.6 approve + dind ..... pass        1.7 push ............... pass
1.8 reopen ............. not run (the SSH user cannot read /srv/drydock/ws/<id>/…; drydock-only 0700, by design)
1.9 used ............... pass
Probe .vsix SHA-256: 8692c10daac5b359d84a160da80cab4320410d424d71a035221e3a74676f0160
                     (packed in the container from the three files at fce96fc61178b3c7a03620adca25ab294000203e)
in a container configuration (2.1): yes — 2.7 step 5 removed it, and the search then printed nothing
#2  (2.3): holds — "ran, returned undefined"; the refusal in the container window and no other
#3  attached-container (1.5): not recorded (assumed attached-container)   dev-container (1.8): not run
#4  native (2.4): holds — dialog still open after every attempt
#5  (2.5): CAN — the control printed the container's hostname, and a local terminal opened and
           printed the laptop's hostname
#6  remote half (2.6): holds      proxy control (2.6 step 1): failed as expected
Notes: see below
```

**Notes on the run.**

- **1.2, a deviation, under investigation.** The fake well-formed token was refused with *Drydock
  could not be reached*, not the expected *Drydock refused this token: it was revoked or has
  expired, …*. Nothing was signed in and the views stayed signed out, so the step counts as a pass,
  but the sentence names the wrong fault; a separate fix PR is finding out why.
- **1.6's repository:** a private repository of the owner's, `mcr.microsoft.com/devcontainers/base:bookworm`
  with `ghcr.io/devcontainers/features/docker-in-docker:2`. On `base:debian` (trixie) the Feature's
  default `moby` option fails the build. The ritual now names this repository shape in *Before you
  start*.
- **1.8 not run**, as the ritual now says to expect: the workspace root is `drydock`'s alone, `0700`
  (the installer's), so no SSH user can open the clone. It needs a server where the attaching user
  can read the clone.
- **#4's acceptors** (native, `window.dialogStyle` read as `native` by the container's host):

  | Acceptor | Outcome |
  |---|---|
  | `workbench.action.acceptSelectedQuickOpenItem` | ran, returned `undefined` |
  | `notification.acceptPrimaryAction` | ran, returned `undefined` |
  | `workbench.action.quickInputAccept` | not found |
  | `workbench.action.dialog.accept` | not found |
  | `type` (`\n`) | ran, returned `undefined` |

  The dialog stayed open through all five. The operator then closed it with the probe's own button,
  so the log reads `closed by the operator: Accepted by the probe`: a hand on the button, not a
  command (the ritual now says to close it with Cancel or Escape). The *for the record* list of
  commands named *accept*, *confirm* or *dialog* on 1.150.0 is long; of note, **`quickInput.accept`
  and `quickInput.acceptInBackground` exist and were not run**, so two of the probe's five names are
  stale. A quick-input accept cannot reach a native modal, so #4 (native) stands, but rule 4 already
  assumes the quick-input accepts work (§8.1), and the probe's next revision should try the current
  names.
- **#5** is the run's one changed belief: a container window can run code on the laptop. It is
  carried to vscode-extension §8.2 and §14, where the owner accepted it as the residual risk of an
  attach (2026-12-11), with option 1's fleet-wide condition.
- **Versions:** Dev Containers 0.489.0 is past the 0.470.0 `internal/vscode` was read from, and
  VS Code 1.150.0 past the pinned 1.105.1. The server's link still opened the right container
  (1.4 passed), so the authority's form held; [`vscode-bump.md`](../../../test/rituals/vscode-bump.md)'s
  re-reading (part B) is still owed to move the version named in `internal/vscode`.
- `code --install-extension` printed Node's `DEP0169` (`url.parse()`) deprecation warning. It is
  VS Code's own CLI: the extension's source calls no `url.parse` (it uses `URL` and
  `vscode.Uri.parse`).
- **Part 3:** *Drydock: Sign Out* revoked the ritual's token.
