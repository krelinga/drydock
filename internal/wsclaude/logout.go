package wsclaude

import (
	"context"
	"errors"
	"io"
	"time"

	"github.com/krelinga/drydock/internal/container"
	"github.com/krelinga/drydock/internal/provision"
	"github.com/krelinga/drydock/internal/sys"
)

// LogoutTimeout bounds the logout on delete, as a whole: the delete job's
// context, which shutdown cancels, and this, whichever ends first (decision
// 13). It covers the Claude image's Ensure too, which the server warms at
// boot; an image not built yet costs the logout, never the delete.
const LogoutTimeout = 30 * time.Second

// Logout is the per-workspace mode's logout on delete (per-workspace-claude
// design, decision 13): `claude auth logout` with the workspace's own
// config — by exec in its running container, through the Feature's shim,
// after End has archived the app session; otherwise by the logout helper,
// claudeimage's pinned build over the workspace's volume (container.Logout).
// Never the shared volume: the helper refuses any volume not named and
// labelled for the workspace, and the shared mode runs no logout at all.
// Best effort: its outcome — ok, failed, timed_out, or none (no volume) — is
// recorded with Drydock's sentence, and the delete goes on.
type Logout struct {
	Containers *container.Manager
	Spec       func(ctx context.Context, id string) (container.SessionSpec, error)
	Image      interface {
		Ensure(ctx context.Context) (string, error)
	}
	Clock sys.Clock
	// Timeout is LogoutTimeout when zero.
	Timeout time.Duration
	Logf    func(string, ...any)
}

func (l *Logout) logf(f string, a ...any) {
	if l.Logf != nil {
		l.Logf(f, a...)
	}
}

// Run is provision's ClaudeLogout: an Outcome, or ctx's error when the
// delete itself was cut off.
func (l *Logout) Run(ctx context.Context, id string, inContainer bool) error {
	d := l.Timeout
	if d <= 0 {
		d = LogoutTimeout
	}
	lctx, cancel := sys.WithTimeout(ctx, l.Clock, d)
	defer cancel()
	exit, err := l.run(lctx, id, inContainer)
	timedOut := sys.TimedOut(lctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch {
	case timedOut:
		l.logf("drydock: workspace %s: claude auth logout: timed out after %s", id, d)
		return provision.Outcome{Word: "timed_out",
			Sentence: "Logging the workspace's Claude Code out timed out, so its login may still be listed at claude.ai; the delete goes on."}
	case errors.Is(err, container.ErrNoVolume):
		return provision.Outcome{Word: "none", Sentence: "The workspace has no Claude Code volume, so there was no login to log out."}
	case err != nil:
		l.logf("drydock: workspace %s: claude auth logout: %v", id, err)
		return provision.Outcome{Word: "failed",
			Sentence: "Drydock could not log the workspace's Claude Code out, so its login may still be listed at claude.ai; the delete goes on."}
	case exit != 0:
		l.logf("drydock: workspace %s: claude auth logout exited %d", id, exit)
		return provision.Outcome{Word: "failed",
			Sentence: "Claude Code's logout did not succeed, so its login may still be listed at claude.ai; the delete goes on."}
	}
	return provision.Outcome{Word: "ok", Sentence: "Logged the workspace's Claude Code out of its account."}
}

func (l *Logout) run(ctx context.Context, id string, inContainer bool) (int, error) {
	if !inContainer {
		image, err := l.Image.Ensure(ctx)
		if err != nil {
			return -1, err
		}
		return l.Containers.Logout(ctx, id, image)
	}
	spec, err := l.Spec(ctx, id)
	if err != nil {
		return -1, err
	}
	cmd, err := l.Containers.ExecCmd(spec, container.LogoutArgv)
	if err != nil {
		return -1, err
	}
	cmd.Stdout, cmd.Stderr = io.Discard, io.Discard
	res := l.Containers.Run.Run(ctx, cmd)
	return res.ExitCode, res.Err
}
