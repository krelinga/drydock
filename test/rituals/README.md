# test/rituals — procedures run on an event

A ritual is what testing §11 calls a test that is triggered by an event, never by a commit, and that
needs something CI does not have: a real laptop, a real Remote-SSH connection, another OS. Each step
gives the action, the expected result, what a failure means, and where the result is recorded.

Where a ritual can be scripted, it is: the script does every step that needs no judgement, asks the
person only what a person has to look at (a yes/no or a one-letter choice, each with an id), and
writes the run record itself, every row explicit. The document beside it stays the source of *why*.
The others are checklists with the exact commands, so someone who has forgotten the details can
still run them.

| Ritual | Run it when | Covers |
|---|---|---|
| [`vscode-connect.md`](vscode-connect.md), run by [`vscode-connect/run.sh`](vscode-connect/run.sh) | Before each release that changes `extension/`; in the release smoke test (testing §11.4); in the bump ritual | The extension end to end on the owner's laptop over Remote-SSH, and Spike 05 #2, #3, #4 (native dialogs), #5 and #6's remote half in a throwaway container window |
| [`vscode-keymap.md`](vscode-keymap.md) | A default keybinding changes; the pinned VS Code moves | The hub's chord and `notification.acceptPrimaryAction` on macOS and Windows (Spike 05 #8) |
| [`vscode-bump.md`](vscode-bump.md) | The pinned VS Code moves; Remote - SSH or Dev Containers updates past the version `internal/vscode` was read from | The new pin, Spike 05 re-measured, the attach authority re-read, and the other two rituals |

`vscode-probe/` is the throwaway extension `vscode-connect.md` part 2 installs into a throwaway
container. It plays a hostile workspace extension, and it is never installed on the laptop.

`vscode-connect/` is the connect ritual's script: `run.sh` (the laptop's entry point; it reaches
the server over `ssh` and the containers with `docker exec` there) and `lib.sh` (its pure half: the
record, the verdicts, the parsers). `test/docs`' `ritual_connect_test.go` lints both with
`shellcheck`, pins `--dry-run`'s plan to `testdata/dry-run.golden`, tests the helpers against
stand-ins (a local shell for `ssh`, an HTTP server for Drydock, fixture `docker inspect` output and
log trees), keeps every question id the script can ask documented in `vscode-connect.md`, and
requires the document's example record to be the script's own rendering of
`testdata/example-run.sh`. `DRYDOCK_UPDATE_GOLDEN=1 go test ./test/docs` rewrites the two
goldens.

Results are written down where the design looks for them. Spike 05's items go in its report,
[`docs/design/spikes/05-vscode-extension-host.md`](../../docs/design/spikes/05-vscode-extension-host.md):
the row's *Result* in *Answers so far*, plus the run record in *Laptop ritual runs*. A failed connect step is
an issue titled `ritual: vscode-connect <step>`, and the release it was run for waits for it.

The other rituals in testing §11 (Claude Code bump, the GitHub App contract, the reboot drill, the
Chromium bump) are described there and have no file here yet.
