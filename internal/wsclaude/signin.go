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

// TmuxClient starts each tmux client the web terminal runs (Sign in, View
// session) and declares what the relay's terminal (internal/terminal's
// Screen) can draw, which tmux cannot learn by itself: the exec's TERM is
// docker's xterm, whose terminfo has eight colours and no hyperlinks, and
// the container may have no UTF-8 locale. Without these, measured on tmux
// 3.4 (TestTmuxClientDraws), tmux redraws Claude Code's truecolour and
// 256-colour text in the nearest of eight colours, drops its OSC 8 links
// (the sign-in URL among them), and with no UTF-8 locale draws box drawing
// and symbols as `_` and DEC line-drawing letters (`qqqq`).
//
//   - -u: the client is UTF-8, whatever the locale.
//   - -T 256,RGB,hyperlinks: the client's terminal features, as
//     terminal-features would give them, for this client alone. tmux 3.3a
//     (Debian bookworm) ignores hyperlinks, a feature it does not have, and
//     drops OSC 8 still; Screen links the bare URL then (terminal's
//     bareLinks).
//
// -T is tmux 3.2's: an older tmux (Debian bullseye's 3.1c, Ubuntu 20.04's
// 3.0a) refuses it, `unknown option -- T`, before running anything. So the
// client is started by tmuxClientScript, which asks the container's own tmux
// whether it takes -T and, if not, starts it with -2 -u (256 colours, UTF-8;
// truecolour becomes the nearest of 256, and links are bare-URL ones). The
// question is a feature test, not a version parse, and costs no exec of its
// own; it works with every Feature already in a container.
//
// Each client also turns its session's status line off before it attaches
// (attachArgs), since the line would take a row of the page and show the
// container's hostname.
var TmuxClient = []string{"sh", "-c", tmuxClientScript, "tmux"}

// tmuxClientScript is a constant: its only parameters are tmux's arguments,
// passed as positional ones ("$@"), each one word as Drydock spelled it.
const tmuxClientScript = `if tmux -T 256 -V >/dev/null 2>&1; then exec tmux -u -T 256,RGB,hyperlinks "$@"; fi; exec tmux -2 -u "$@"`

// attachArgs is a TmuxClient's commands after first (which leaves the
// session existing): the session's status line off, for that session alone
// — not -g, so a tmux session of the user's own in the container keeps its
// — then attach. Commands are chained by a ";" argument (argv, no shell).
// Off before the attach, not after: set after `new-session -A` attaches, it
// was measured to leave the line drawn now and then (TestTmuxClientDraws).
func attachArgs(session string, first ...string) []string {
	argv := append(append([]string(nil), TmuxClient...), first...)
	if len(first) > 0 {
		argv = append(argv, ";")
	}
	// set-option's -t is a pane target, so the session's exact form needs
	// its colon (=name: — bare =name is "no such session").
	return append(argv, "set-option", "-t", "="+session+":", "status", "off", ";", "attach-session", "-t", "="+session)
}

// SignInArgv is what *Sign in* runs in the workspace's container: plain
// interactive `claude` in the workspace folder (the exec's working
// directory), in tmux, attaching to one already running: `new-session -A -d`
// creates the session, or does nothing to one that exists.
var SignInArgv = attachArgs(SignInSession, "new-session", "-A", "-d", "-s", SignInSession, "claude")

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
