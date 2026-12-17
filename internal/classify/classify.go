// Package classify turns foreign bytes into Drydock states.
//
// Two places in the system read output produced by something Drydock does not
// control and decide something from it, and each must be callable without the
// thing that produced the bytes (testing §5.5): ClassifyContainer reads the
// one JSON object `devcontainer up` prints, and ClassifySignIn reads
// `claude auth status --json` (`loggedIn` and `orgId`) for the per-workspace
// mode's sign-in gate. That turns two brittle dependencies into table-driven
// unit tests over a recorded corpus. The shared mode's three — the login
// handshake's scrape, the server's session discovery and refusals, and the
// credential file's identity — went with that mode (per-workspace-claude
// design, stage 3).
//
// Every function here is `func(input) (state, error)` with no clock, no
// filesystem, and no process. One classifier per file, deliberately: they are
// the most parallelizable work in the project, and a shared file would make
// independent jobs collide.
//
// What the corpus proves and does not: it proves the parser handles the
// recorded bytes, not that the bytes are still what the tool emits. Only a
// live run shows that, which is why re-recording is a ritual (testing §11.1)
// and why the spike harnesses exist.
package classify

// FixtureRoot is where recorded bytes live; transcripts go one directory per
// Claude Code version.
//
//	test/fixtures/authstatus/valid.json
//	test/fixtures/devcontainer/up-success.json
//	test/fixtures/transcripts/claude-2.1.289/login-url-80col
//
// Each transcript file is **raw PTY bytes, escapes intact** — never a cleaned
// up transcript — with a sidecar `.meta` naming the version, the date, the
// command, the PTY width, and whether it was recorded or synthetic. The
// transcripts are now frozen rendering fixtures: no classifier reads them, but
// fakeclaude replays them for the web terminal's screen tests and Spike 11's
// harness.
const FixtureRoot = "test/fixtures"
