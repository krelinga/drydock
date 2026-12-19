// Package tokenreach holds the checks on Spike 12's harness: what the
// inference-only setup token (CLAUDE_CODE_OAUTH_TOKEN) can reach of an
// account's other Claude Code sessions and connectors
// (docs/design/prompt-injection/prompt-injection-design.md, section 6). The
// harness itself is shell: run.sh drives real containers, lib.sh is its pure
// half, reach-probe and with-token run inside the containers, and capture.py
// is the capture proxy's addon. harness_test.go lints them, pins the dry-run
// plans, keeps the run record's rows and questions in step with the report
// and the README, and checks the scrubbing and the credential paths (never in
// an argv, never in a recorded line) against fakes. None of it needs Docker
// or an account; run.sh's offline and owner modes are what do.
package tokenreach
