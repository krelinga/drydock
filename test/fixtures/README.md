# Fixture corpus

Recorded bytes from the things Drydock does not control, so the two
classifiers in `internal/classify` (`devcontainer up`'s result and `claude auth
status --json`) are table-driven unit tests rather than integration tests, and
the docker guard is checked against the argv the CLI really builds. See the
testing plan §7 for what this corpus proves and §11.1 for the re-record ritual.

The Claude Code PTY transcripts are **frozen rendering fixtures**. The shared
mode's supervisor and login handshake scraped them; both went with that mode
(per-workspace-claude design, stage 3). What is left is what `fakeclaude`
(`internal/claudetest`) replays for the web terminal's screen tests and Spike
11's harness: the login prompt, its invalid-code and success screens, and the
`remote-control` serve. They are no longer re-recorded, and nothing parses them.

```
transcripts/claude-2.1.289/     raw PTY bytes, escapes intact, one file per scenario (frozen)
authstatus/                     `claude auth status --json` documents, one per state
devcontainer/                   `devcontainer up` stdout -- one JSON object; there is no --json flag --
                                plus read-configuration results and lockfile-behaviour.txt, the
                                measured lockfile matrix (design §6)
repos/                          the five fixture repos (testing §6.5)
```

## Rules that make the corpus worth having

- **Raw bytes, never a cleaned-up transcript.** ANSI escapes and OSC 8
  hyperlink wrappers are the thing under test. A tidied transcript tests a
  parser against a world that does not exist.
- **A changed `auth status` schema or `devcontainer up` result is a parser
  change**, not a fixture update.
- **Every file carries a sidecar `.meta`** naming the version, the date, the
  command, the PTY width, and whether it was *recorded*, *hand-written*, or
  *synthetic*. The testing plan says "a header"; a header inside a file of raw
  PTY bytes would corrupt the thing under test, so provenance lives beside the
  bytes instead. Width is recorded because
  it is a variable worth pinning: the web terminal's screen renders
  `login-url-80col` at the width it was recorded.

## Recording it

`./record.sh [devcontainer|readconfig|dockerargv|lockfile|identity|all]` regenerates
everything but the frozen transcripts from the real binaries. Its `identity` mode *is* testing-plan
§11.1 step 3, and the ritual order matters: **re-run the per-workspace harnesses' installer rows
first** (step 2). They drive
the binary and fail loudly on a behavioural change; the recorder only records
whatever comes out, so re-recording first would bake a regression into the
fixtures and leave the parser tests green.

## Known defects in the committed transcripts

A recorder bug copied a fixture while its capture was still being written.
The affected file's `.meta` describes the bytes it actually holds: **`session-url-osc8`
is a 4,480-byte pre-shutdown prefix** of the `env-status-block` capture, not a
copy of it. `fakeclaude` replays it as exactly that prefix.

## Synthetic fixtures

Built rather than recorded, each marked `provenance: synthetic` in its `.meta`:
`session-ids-delayed` (a recorded prefix plus a later announcement) and
`login-success-after-prompt` (success on the paste prompt's own line).

## fakeclaude pins what it replays

Every file `fakeclaude` replays has its SHA-256 in `claudetest.Pinned`, and the
fake refuses (exit 3) to replay one that has changed. So re-recording this
corpus — under a new version directory or the same one — fails the fake's
contract test and every test that uses it until someone re-derives the fake's
modes from the new bytes and updates the pin. That is deliberate: a fake that
silently absorbed a re-record would keep passing while the modes built by
splitting one recording at another's length quietly stopped meaning anything.
