package wsclaude

import (
	"context"
	"errors"
	"sync"

	"github.com/krelinga/drydock/internal/container"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/terminal"
	"github.com/krelinga/drydock/internal/workspace"
)

// SignInSession is the tmux session *Sign in* runs in, beside the
// conversation's (drydock, stage 2's session routes).
const SignInSession = "signin"

// SignInArgv is what *Sign in* runs in the workspace's container: plain
// interactive `claude` in the workspace folder (the exec's working
// directory), in tmux, attaching to one already running.
var SignInArgv = []string{"tmux", "new-session", "-A", "-s", SignInSession, "claude"}

// signInKillArgv ends the sign-in's tmux session.
var signInKillArgv = []string{"tmux", "kill-session", "-t", SignInSession}

var _ terminal.Launcher = (*SignInLauncher)(nil)

// SignInLauncher is the per-workspace mode's terminal.Launcher for
// terminal.KindSignIn: the workspace's own container and config, never the
// shared volume and never a helper container.
type SignInLauncher struct {
	Workspaces *workspace.Store
	// Spec is how to exec into the workspace's container (provision's
	// SessionSpec: its folder, override config and remote env).
	Spec func(ctx context.Context, id string) (container.SessionSpec, error)
	// Containers is read at each launch (the provisioner's, whose Run a
	// test replaces): its Run runs the kill, and starts the exec on the
	// relay's terminal.
	Containers *container.Manager

	launched sync.Map // relay id → workspace id
}

// Launch implements terminal.Launcher. A workspace is required, and must be
// running.
func (l *SignInLauncher) Launch(ctx context.Context, id, workspaceID string, cols, rows int) (*terminal.Proc, error) {
	if workspaceID == "" {
		return nil, &LaunchError{Message: "Sign in is per workspace in this mode: open it from a workspace's card.",
			Detail: "no workspace"}
	}
	w, err := l.Workspaces.Get(ctx, workspaceID)
	if errors.Is(err, workspace.ErrNotFound) {
		return nil, &LaunchError{Message: "The workspace is gone.", Detail: err.Error()}
	}
	if err != nil {
		return nil, &LaunchError{Message: "The sign-in could not start: Drydock could not read the workspace.", Detail: err.Error()}
	}
	if w.State != workspace.Running {
		return nil, &LaunchError{Message: "The sign-in runs in the workspace's container, and the workspace is not running. Start it first.",
			Detail: errNotRunning.Error()}
	}
	spec, err := l.Spec(ctx, workspaceID)
	if err != nil {
		return nil, &LaunchError{Message: "The sign-in could not start: Drydock could not read the workspace.", Detail: err.Error()}
	}
	cmd, err := l.Containers.ExecCmd(spec, SignInArgv)
	if err != nil {
		return nil, &LaunchError{Message: "The sign-in could not start.", Detail: err.Error()}
	}
	pty, ok := subproc.Underlying(l.Containers.Run).(subproc.PTYRunner)
	if !ok {
		return nil, &LaunchError{Message: "The sign-in could not start.", Detail: "the runner cannot start a terminal"}
	}
	p, err := terminal.StartProc(pty, cmd, cols, rows)
	if err != nil {
		return nil, &LaunchError{Message: "The sign-in could not start: Drydock could not run devcontainer exec.", Detail: err.Error()}
	}
	l.launched.Store(id, workspaceID)
	return p, nil
}

// Remove implements terminal.Launcher. The relay's local exec has ended. An
// end Drydock caused ends the tmux session too, so a sign-in never runs on
// unseen; one that ended by itself (an /exit) has none left to end.
func (l *SignInLauncher) Remove(ctx context.Context, id string, killed bool) error {
	v, ok := l.launched.LoadAndDelete(id)
	if !ok || !killed {
		return nil
	}
	ws := v.(string)
	spec, err := l.Spec(ctx, ws)
	if err != nil {
		return err
	}
	cmd, err := l.Containers.ExecCmd(spec, signInKillArgv)
	if err != nil {
		return err
	}
	res := l.Containers.Run.Run(ctx, cmd)
	// Exit 1 is tmux saying there is no such session: already gone.
	if res.Err != nil {
		return res.Err
	}
	return nil
}
