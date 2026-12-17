package container

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/krelinga/drydock/internal/subproc"
)

// SessionSpec is how Drydock execs into one workspace's container.
type SessionSpec struct {
	WorkspaceID string
	// Folder is the clone on the host; OverrideConfig the same
	// --override-config `up` was given (exec reads the configuration too).
	Folder         string
	OverrideConfig string
	// RemoteEnv is passed on the exec itself: `up`'s --remote-env does not
	// reach a later exec (§6, measured). CLAUDE_REMOTE_CONTROL_SESSION_NAME_PREFIX
	// goes here.
	RemoteEnv map[string]string
}

// ExecCmd is the `devcontainer exec` command that runs argv in a workspace's
// container as its remote user, in its folder, through the docker guard — for
// a caller that starts it itself: the web terminals, on a PTY
// (terminal.StartProc), and internal/wsclaude's short execs. argv is passed
// as given, never through a shell; the caller spells every word.
func (m Manager) ExecCmd(s SessionSpec, argv []string) (subproc.Cmd, error) {
	if !workspaceIDPattern.MatchString(s.WorkspaceID) || !strings.HasPrefix(s.Folder, "/") || len(argv) == 0 {
		return subproc.Cmd{}, errors.New("container: exec needs a workspace id, an absolute folder and a command")
	}
	args := []string{"exec", "--workspace-folder", s.Folder, "--id-label", m.key(LabelWorkspace) + "=" + s.WorkspaceID}
	if s.OverrideConfig != "" {
		if !strings.HasPrefix(s.OverrideConfig, "/") {
			return subproc.Cmd{}, fmt.Errorf("container: override config %q must be absolute", s.OverrideConfig)
		}
		args = append(args, "--override-config", s.OverrideConfig)
	}
	env, err := remoteEnvArgs(s.RemoteEnv)
	if err != nil {
		return subproc.Cmd{}, err
	}
	args = append(append(append(args, env...), "--"), argv...)
	dp, err := m.dockerPath(s.Folder)
	if err != nil {
		return subproc.Cmd{}, err
	}
	return subproc.Cmd{Name: "devcontainer", Args: withDockerPath(args, dp)}, nil
}

// The workspace's Claude Code session (per-workspace-claude design, stage 2):
// the Feature's drydock-session wrapper in a tmux session named drydock,
// started by devcontainer exec (ExecCmd), and observed and ended by `docker
// exec` as the remote user's uid (ClaudeUID, which the dev container CLI
// gives every remote user). Each script is a constant;
// its only parameters are integers given as positional arguments.

// TmuxSession is the session's tmux session name; its targets use the exact
// form, =drydock, never a prefix match.
const TmuxSession = "drydock"

// SessionStateDir is where the wrapper writes its state and version files
// (the Feature's drydock-session, DRYDOCK_SESSION_DIR's default).
const SessionStateDir = "/tmp/drydock-session"

// observeScript prints four lines: tmux=up|down, state=<the state file's
// first line>, version=<the version file's first line>, which=<its second>,
// each read bounded.
const observeScript = `d=` + SessionStateDir + `; ` +
	`if tmux has-session -t =` + TmuxSession + ` 2>/dev/null; then echo tmux=up; else echo tmux=down; fi; ` +
	`printf 'state=%s\n' "$(head -c 64 "$d/state" 2>/dev/null | head -n 1)"; ` +
	`printf 'version=%s\n' "$(head -c 512 "$d/version" 2>/dev/null | sed -n 1p)"; ` +
	`printf 'which=%s\n' "$(head -c 1024 "$d/version" 2>/dev/null | sed -n 2p)"`

// endScript is End session: SIGTERM to the pane's process — the wrapper,
// which stops looping and forwards it to claude, which archives its app
// session — then up to $1 seconds for the session to end by itself, then
// kill-session. Exit 3: there was no session.
const endScript = `p=$(tmux list-panes -s -t =` + TmuxSession + `: -F '#{pane_pid}' 2>/dev/null | head -n 1); ` +
	`[ -n "$p" ] || exit 3; kill -TERM "$p" 2>/dev/null; i=0; ` +
	`while tmux has-session -t =` + TmuxSession + ` 2>/dev/null && [ "$i" -lt "$1" ]; do sleep 1; i=$((i+1)); done; ` +
	`tmux kill-session -t =` + TmuxSession + ` 2>/dev/null; exit 0`

// SessionObservation is what one observation read.
type SessionObservation struct {
	// Up is whether the tmux session exists.
	Up bool
	// State is the wrapper's state file's word, as read.
	State string
	// Version is the first line of the wrapper's version file (claude
	// --version), and Which its second (drydock-claude-which).
	Version, Which string
}

// ErrNoSession: End found no session to end.
var ErrNoSession = errors.New("container: no session is running")

// sessionExec runs a constant script by docker exec as the remote user's uid
// in the workspace's one running container.
func (m Manager) sessionExec(ctx context.Context, workspaceID, script string, stdout io.Writer, args ...string) (subproc.Result, error) {
	if !workspaceIDPattern.MatchString(workspaceID) {
		return subproc.Result{}, fmt.Errorf("container: %q is not a workspace id", workspaceID)
	}
	if m.ClaudeUID <= 0 {
		return subproc.Result{}, errors.New("container: no remote user uid")
	}
	ids, err := m.findRunning(ctx, workspaceID)
	if err != nil {
		return subproc.Result{}, err
	}
	switch len(ids) {
	case 0:
		return subproc.Result{}, ErrNotRunning
	case 1:
	default:
		return subproc.Result{}, ErrAmbiguous
	}
	var stderr bytes.Buffer
	argv := append([]string{"exec", "-u", strconv.Itoa(m.ClaudeUID), "--", ids[0], "sh", "-c", script, "sh"}, args...)
	res := m.Run.Run(ctx, subproc.Cmd{Name: "docker", Args: argv, Stdout: stdout, Stderr: limit(&stderr, 16<<10)})
	if res.Err != nil {
		return res, fmt.Errorf("docker exec: %w", res.Err)
	}
	return res, nil
}

// ObserveSession reads the session's tmux and the wrapper's files: one exec.
// The container's answer is its own to forge, which harms only its card.
func (m Manager) ObserveSession(ctx context.Context, workspaceID string) (SessionObservation, error) {
	var out bytes.Buffer
	res, err := m.sessionExec(ctx, workspaceID, observeScript, limit(&out, 4<<10))
	if err != nil {
		return SessionObservation{}, err
	}
	if res.ExitCode != 0 {
		return SessionObservation{}, fmt.Errorf("docker exec: the session observation exited %d", res.ExitCode)
	}
	var o SessionObservation
	seen := false
	for _, line := range strings.Split(out.String(), "\n") {
		k, v, _ := strings.Cut(line, "=")
		v = strings.TrimSpace(v)
		switch k {
		case "tmux":
			// Refuse rather than guess: only the script's two words.
			if v != "up" && v != "down" {
				return SessionObservation{}, fmt.Errorf("container: the session observation said tmux=%q", v)
			}
			o.Up, seen = v == "up", true
		case "state":
			o.State = v
		case "version":
			o.Version = v
		case "which":
			o.Which = v
		}
	}
	if !seen {
		return SessionObservation{}, errors.New("container: the session observation printed nothing")
	}
	return o, nil
}

// EndSession is End session: the wrapper is sent SIGTERM and given wait
// seconds to end its session, then the tmux session is killed.
// ErrNoSession when none was running.
func (m Manager) EndSession(ctx context.Context, workspaceID string, wait int) error {
	if wait < 0 || wait > 120 {
		return fmt.Errorf("container: wait %d is out of range", wait)
	}
	res, err := m.sessionExec(ctx, workspaceID, endScript, io.Discard, strconv.Itoa(wait))
	switch {
	case err != nil:
		return err
	case res.ExitCode == 3:
		return ErrNoSession
	case res.ExitCode != 0:
		return fmt.Errorf("docker exec: ending the session exited %d", res.ExitCode)
	}
	return nil
}

// Paused returns the id of every paused container carrying the workspace's
// label — found by label, never a cached id.
func (m Manager) Paused(ctx context.Context, workspaceID string) ([]string, error) {
	return m.findByStatus(ctx, workspaceID, "paused")
}

// Unpause unpauses these containers (full ids, after "--"). A rebuild
// unpauses the workspace's paused containers before ending its Claude Code
// session (internal/provision), since that end is a docker exec Docker
// refuses into a paused container. A session press alone never unpauses:
// that must not change the container's state.
func (m Manager) Unpause(ctx context.Context, ids []string) error {
	return m.each(ctx, "unpause", []string{"unpause"}, ids)
}

// Repause pauses again those of ids that are running now and still carry
// the workspace's label — the containers an action unpaused and then did not
// end — and returns how many it paused. One the action ended (stopped,
// removed) is not running and is left alone.
func (m Manager) Repause(ctx context.Context, workspaceID string, ids []string) (int, error) {
	running, err := m.findRunning(ctx, workspaceID)
	if err != nil {
		return 0, err
	}
	var again []string
	for _, id := range running {
		if slices.Contains(ids, id) {
			again = append(again, id)
		}
	}
	return len(again), m.each(ctx, "pause", []string{"pause"}, again)
}

// findRunning is Find restricted to running containers. Docker's
// status=running excludes a paused container (whose State.Running is still
// true): see findByStatus.
func (m Manager) findRunning(ctx context.Context, workspaceID string) ([]string, error) {
	return m.findByStatus(ctx, workspaceID, "running")
}

// findByStatus is Find restricted to containers in one Docker status.
func (m Manager) findByStatus(ctx context.Context, workspaceID, status string) ([]string, error) {
	if !workspaceIDPattern.MatchString(workspaceID) {
		return nil, fmt.Errorf("container: %q is not a workspace id", workspaceID)
	}
	var out, stderr bytes.Buffer
	res := m.Run.Run(ctx, subproc.Cmd{Name: "docker",
		Args: []string{"ps", "--quiet", "--no-trunc", "--filter", "status=" + status,
			"--filter", "label=" + m.key(LabelWorkspace) + "=" + workspaceID},
		Stdout: limit(&out, 64<<10), Stderr: limit(&stderr, 64<<10)})
	if err := failed("docker ps", res, &stderr); err != nil {
		return nil, err
	}
	ids := strings.Fields(out.String())
	for _, id := range ids {
		if !containerID.MatchString(id) {
			return nil, fmt.Errorf("docker ps: %q is not a container id", id)
		}
	}
	return ids, nil
}
