//go:build linux

// Package login is the container *Sign in* runs in (per-workspace-claude
// design, stage 1, S1): a short-lived helper on the shared credential volume
// running plain interactive `claude` on the web terminal's PTY
// (internal/terminal), whose first run — the text style, the login method,
// the login — a human reads and answers. It replaced the code-paste
// handshake (design §7.2 as it stood), which scraped `claude auth login`'s
// URL and typed a pasted code; that was retired once the terminal could do
// the same with a human reading the screen (S7).
//
// # Rules and details
//
// SignInLauncher is the terminal.Launcher for terminal.KindSignIn.
// DockerLauncher readies what it needs: EnsureClaudeVolume first — §6 step
// 4's own call, which makes the volume labelled (a docker run would create it
// unlabelled), gives an empty one to Drydock's uid and refuses one another uid
// has written to (ProblemVolumeOwner, both uids named) — then the Claude
// image, then `docker run --rm -it` of it as **Drydock's own uid** (the uid
// every workspace's remote user gets; the credential is 0600), the volume
// read-write at /home/vscode/.claude, --cap-drop ALL, a read-only root, a
// tmpfs of its own at SignInDir as the working folder (so a trust answered
// there records that folder alone, never `/`), the label <prefix>.login=<the
// terminal's id> — never .workspace — as an internal/ephemeral helper. A
// killed docker CLI leaves its container running (measured), hence removal
// by label; one killed during its create leaves a container the daemon
// finishes creating after the CLI is gone, so Remove is told whether
// Drydock killed the CLI and then keeps listing for up to RemoveSettle (3 s).
// Boot's sweep of every helper kind removes what an earlier process left,
// sparing a sign-in this process is running.
//
// A failure says Drydock's own sentence (LaunchError.Sentence, a
// terminal.Sentencer), never a subprocess's output: the volume-owner refusal
// names both uids, so the terminal page shows the operator what to fix.
package login

import (
	"fmt"

	"github.com/krelinga/drydock/internal/terminal"
)

// A LaunchError says the operator's sentence to the relay.
var _ terminal.Sentencer = (*LaunchError)(nil)

// Problem names why a sign-in could not start, for the sentence the operator
// reads.
type Problem string

const (
	ProblemDocker      Problem = "docker"       // Docker could not be run, or refused
	ProblemVolume      Problem = "volume"       // the shared volume could not be made or checked
	ProblemVolumeOwner Problem = "volume_owner" // the volume belongs to a uid that is not Drydock's
	ProblemImage       Problem = "image"        // the Claude image could not be built
	ProblemStart       Problem = "start"        // the process did not start
)

// LaunchError is a launch that failed, with the problem it is. Detail is for
// the service log and carries no subprocess output; Message, when set,
// replaces the problem's standard sentence.
type LaunchError struct {
	Problem Problem
	Detail  string
	Message string
}

func (e *LaunchError) Error() string { return "login: " + string(e.Problem) + ": " + e.Detail }

// Sentence is the operator's sentence for the failure (terminal.Sentencer):
// Message when set, else the problem's standard one. Never Detail.
func (e *LaunchError) Sentence() string {
	if e.Message != "" {
		return e.Message
	}
	return message(e.Problem)
}

// message is the sentence for a problem. Never built from a stream.
func message(p Problem) string {
	switch p {
	case ProblemDocker:
		return "The sign-in could not start: Docker did not answer."
	case ProblemVolume:
		return "The sign-in could not start: Drydock could not create or check the shared Claude volume."
	case ProblemImage:
		return "The sign-in could not start: the image Claude Code runs in could not be built. Its first build needs the network."
	case ProblemStart:
		return "The sign-in container did not start."
	}
	return "The sign-in could not start."
}

// volumeOwnerMessage names both uids for a volume another uid has written to.
func volumeOwnerMessage(owner string, uid int) string {
	return fmt.Sprintf("The sign-in could not start: the shared Claude volume holds files that belong to %s, and Drydock runs as uid %d. Every workspace runs as Drydock's uid and must be able to read the login.", owner, uid)
}
