package wsclaude

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/krelinga/drydock/internal/container"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/terminal"
	"github.com/krelinga/drydock/internal/workspace"
)

// TmuxClient starts each tmux client the web terminal runs (View session) and declares what the relay's terminal (internal/terminal's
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

// The sign-in (signin-without-tmux design): the Feature's `drydock signin`
// run straight on the relay's terminal by devcontainer exec, no tmux between,
// so Claude Code's OSC 8 sign-in link reaches the Screen whole. The command
// holds the workspace's one sign-in lock in the container: a second sign-in,
// from the page or a terminal in the container, asks before it takes over.
//
// Each web sign-in's id is web-<boot nonce>-<relay id> (WebID): the nonce,
// drawn once per process, tells this process's sign-ins from an earlier
// one's, which boot ends (EndOrphans). `--web` is given the id without its
// web- prefix, which the command adds.

// WebID is a web sign-in's id in the container, as `--end` names it.
func WebID(nonce, relayID string) string { return "web-" + nonce + "-" + relayID }

// SignInArgv is what *Sign in* runs in the workspace's container, its
// working directory the workspace folder: `drydock signin --web
// <nonce>-<relay id>`. Its exit code is the relay's: 0 or claude's own, 75
// taken over (terminal.ExitTakenOver), 73 declined (terminal.ExitDeclined),
// and 64 or 127 a Feature older than --web (terminal.ExitUsage,
// terminal.ExitNoCommand), whose relay says to rebuild: there is no tmux
// fallback (the owner's decision, 2026-12-17).
func SignInArgv(nonce, relayID string) []string {
	return []string{"drydock", "signin", "--web", nonce + "-" + relayID}
}

// signInEndArgv ends the sign-in id names if it holds the lock, and nothing
// else: after a takeover, the taker runs on.
func signInEndArgv(webID string) []string { return []string{"drydock", "signin", "--end", webID} }

// endWebExceptArgv ends a web sign-in holding the lock whose id does not
// carry nonce, and nothing else: not this process's, not a terminal's.
func endWebExceptArgv(nonce string) []string {
	return []string{"drydock", "signin", "--end-web-except", nonce}
}

// ProbeArgv asks whether a sign-in is running in the container: 0 no, 1 one
// is (or drydock refused), 64 or 127 a Feature older than the command.
var ProbeArgv = []string{"drydock", "signin", "--probe"}

// oldFeature is an exit code meaning the container's Feature predates
// `drydock signin`'s flags: 64, it does not know them; 127, no drydock.
func oldFeature(code int) bool {
	return code == terminal.ExitUsage || code == terminal.ExitNoCommand
}

// OrphanTimeout bounds boot's whole pass of ending earlier web sign-ins
// (EndOrphans), every workspace's together: a wedged daemon holds the first
// checks back by this much, never by this much per workspace.
const OrphanTimeout = 30 * time.Second

// OrphanParallel is how many workspaces EndOrphans ends at once.
const OrphanParallel = 4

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
	// test replaces): its Run runs the ends, and starts the exec on the
	// relay's terminal.
	Containers *container.Manager
	// Nonce is this process's boot nonce, in every web sign-in's id: [0-9a-f]+.
	Nonce string
	// Clock bounds EndOrphans.
	Clock sys.Clock

	launched sync.Map // relay id → workspace id
}

// NewNonce draws a boot nonce from r: 12 hex digits.
func NewNonce(r io.Reader) (string, error) {
	var b [6]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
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
	if l.Nonce == "" {
		return nil, &LaunchError{Message: "The sign-in could not start.", Detail: "no boot nonce"}
	}
	spec, err := l.Spec(ctx, workspaceID)
	if err != nil {
		return nil, &LaunchError{Message: "The sign-in could not start: Drydock could not read the workspace.", Detail: err.Error()}
	}
	cmd, err := l.Containers.ExecCmd(spec, SignInArgv(l.Nonce, id))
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

// Remove implements terminal.Launcher. The relay's local exec has ended, by
// itself or killed: either way `drydock signin --end <its id>` runs in the
// container, since a docker exec client can end while the command it ran
// does not, which would leave claude running unseen. It ends nothing when
// the id no longer holds the lock (after a takeover, or once it ended), and
// a Feature older than --end (64, 127) has nothing of this relay's to end.
// The relay bounds it (terminal.RemoveTimeout) and logs its error.
func (l *SignInLauncher) Remove(ctx context.Context, id string, _ bool) error {
	v, ok := l.launched.LoadAndDelete(id)
	if !ok {
		return nil
	}
	return l.run(ctx, v.(string), signInEndArgv(WebID(l.Nonce, id)))
}

// EndOrphans is boot's, for the running workspaces given, after
// reconciliation and before their first check: in each it ends a web
// sign-in an earlier process started — no relay survives a restart, so
// nothing would end it — and nothing else: not a sign-in this process
// started (its nonce), nor a terminal's. At most OrphanParallel run at
// once, and the whole pass is bounded by one OrphanTimeout on Clock; a
// workspace not begun by then is not begun. It returns once every end it
// began has returned, its failures joined, each naming its workspace; an
// older Feature's 64 or 127 is nothing to end, not a failure. When the
// budget is what stopped one, its error says so (ErrOrphanPassRanOut), not
// only the context's cancellation.
func (l *SignInLauncher) EndOrphans(ctx context.Context, workspaceIDs []string) error {
	octx, cancel := sys.WithTimeout(ctx, l.Clock, OrphanTimeout)
	defer cancel()
	var (
		mu   sync.Mutex
		errs []error
		wg   sync.WaitGroup
	)
	slots := make(chan struct{}, OrphanParallel)
	for _, id := range workspaceIDs {
		select {
		case slots <- struct{}{}:
		case <-octx.Done():
		}
		if octx.Err() != nil {
			mu.Lock()
			errs = append(errs, fmt.Errorf("workspace %s: not begun: %w", id, orphanCause(octx)))
			mu.Unlock()
			continue
		}
		wg.Add(1)
		go func() {
			defer func() { <-slots; wg.Done() }()
			if err := l.run(octx, id, endWebExceptArgv(l.Nonce)); err != nil {
				if errors.Is(context.Cause(octx), sys.ErrTimedOut) {
					err = fmt.Errorf("%w: %w", ErrOrphanPassRanOut, err)
				}
				mu.Lock()
				errs = append(errs, fmt.Errorf("workspace %s: %w", id, err))
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	return errors.Join(errs...)
}

// ErrOrphanPassRanOut is why an end of boot's pass was cut off or never
// begun when its one OrphanTimeout ran out.
var ErrOrphanPassRanOut = fmt.Errorf("boot's %s pass to end earlier sign-ins ran out", OrphanTimeout)

// orphanCause is why octx ended: ErrOrphanPassRanOut when its budget ran
// out, else its parent's cause.
func orphanCause(octx context.Context) error {
	if c := context.Cause(octx); !errors.Is(c, sys.ErrTimedOut) {
		return c
	}
	return ErrOrphanPassRanOut
}

// run execs argv in the workspace's container, its output discarded (a nil
// Stdout is the null device: no pipe for a straggler to hold open).
func (l *SignInLauncher) run(ctx context.Context, workspaceID string, argv []string) error {
	spec, err := l.Spec(ctx, workspaceID)
	if err != nil {
		return err
	}
	cmd, err := l.Containers.ExecCmd(spec, argv)
	if err != nil {
		return err
	}
	res := l.Containers.Run.Run(ctx, cmd)
	switch {
	case res.Err != nil:
		return fmt.Errorf("%s: %w", strings.Join(argv, " "), res.Err)
	case res.ExitCode != 0 && !oldFeature(res.ExitCode):
		return fmt.Errorf("%s: exited %d", strings.Join(argv, " "), res.ExitCode)
	}
	return nil
}
