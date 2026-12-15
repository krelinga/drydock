// Package stage2checks holds the checks on Spike 11b's harness: the checks
// docs/design/per-workspace-claude/per-workspace-claude-design.md requires of
// stage 2's first PR (the installer and the shim, a session from the updated
// binary, the resume rule, what "newest" picks, and the logout, L1 and L1h).
// The harness itself is shell: run.sh drives real containers, lib.sh is its
// pure half (on top of ../harness-11-per-workspace/lib.sh), claude-shim is a
// prototype of the Feature's `claude` shim and drydock-session the wrapper as
// decisions 11, 12 and 14 have it. harness_test.go lints them, pins the
// dry-run plans, keeps the record's rows and questions in step with the
// report and the README, and runs the shim and the wrapper on the host. None
// of it needs Docker or an account; run.sh's modes are what do.
package stage2checks
