// Package perworkspace holds the checks on Spike 11's per-workspace harness
// (items 2-10 of docs/design/per-workspace-claude/per-workspace-claude-design.md's
// Spike 11 plan). The harness itself is shell: run.sh drives real containers,
// lib.sh is its pure half, and drydock-session is the stand-in for the
// per-workspace mode's wrapper. harness_test.go lints them, pins the dry-run
// plan, keeps the run record's rows and questions in step with the report and
// the README, and runs the wrapper stand-in against standin-claude and the
// Feature's own drydock-secrets on the host. None of it needs Docker or an
// account; run.sh's offline and owner modes are what do.
package perworkspace
