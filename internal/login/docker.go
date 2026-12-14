//go:build linux

package login

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"sync"
	"time"

	"github.com/krelinga/drydock/internal/config"
	"github.com/krelinga/drydock/internal/container"
	"github.com/krelinga/drydock/internal/ephemeral"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/terminal"
)

// LabelLogin is the label a login container carries, valued with its login
// id: `<prefix>.login=<id>`, ephemeral.Login's. Never `<prefix>.workspace`,
// so reconciliation never lists one (internal/ephemeral refuses it).
const LabelLogin = string(ephemeral.Login)

// MountPoint is where the shared volume appears in the login container: the
// path every workspace mounts it at (container.ClaudeConfigMountPoint, the
// Feature's CLAUDE_CONFIG_DIR), so anything Claude Code records about where
// its config lives is what the workspaces will find.
const MountPoint = container.ClaudeConfigMountPoint

var (
	imageIDPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)
	pinnedPattern  = regexp.MustCompile(`^[a-z0-9][a-z0-9./_:-]*@sha256:[0-9a-f]{64}$`)
)

// Volumes makes the shared credential volume: container.Manager's
// EnsureClaudeVolume, which creates it labelled, refuses a foreign or
// non-local one (Spike 00: the refresh lock needs mkdir to be atomic), gives
// an empty one to Drydock's uid — the uid this login runs as — and refuses
// one another uid has written to (container.ErrVolumeOwner). §6 step 4 runs
// the same call, so a login and a create can never disagree about whose the
// volume is.
type Volumes interface {
	EnsureClaudeVolume(ctx context.Context, name string) (bool, error)
}

// Images is internal/claudeimage's Builder.
type Images interface {
	Ensure(ctx context.Context) (string, error)
}

// DockerLauncher runs the login in a short-lived container (§7.2: "a tiny
// drydock-auth container that mounts only the credential volume").
//
// Why a container and not the host: the host need not have Claude Code, the
// volume's files are the daemon's to reach (internal/identity says why), and a
// container gets exactly the environment it is given — none of §2.1's
// variables can leak in from Drydock's own. Why this container: the Claude
// image the watch already builds (pinned base, exact version), the volume
// mounted read-write for this one job at the workspaces' own path, no other
// mount, no capabilities, a read-only root with a tmpfs HOME, and Drydock's
// own uid, which is the uid the dev container CLI gives every workspace's
// remote user — so the credential Claude Code writes, 0600, is theirs to
// read. Measured on 2.1.289: its one os.userInfo() call is inside a try, and
// it runs as a uid with no passwd entry.
//
// The PTY is Drydock's (internal/pty), handed to `docker run -it` as its
// terminal: the CLI makes the container's terminal from it, sizes it to it,
// and relays the stream both ways.
type DockerLauncher struct {
	// Run runs the short docker commands; PTY starts the one on a terminal
	// (subproc.Exec in production, the same PTY start the supervisor
	// uses). Nil PTY is subproc.Exec{}.
	Run         subproc.Runner
	PTY         subproc.PTYRunner
	Volumes     Volumes
	Image       Images
	Volume      string
	LabelPrefix string
	// UID and GID are Drydock's own, which the workspaces' remote user has.
	UID, GID int
	// Entrypoint is "claude" unless a test says otherwise.
	Entrypoint string
	// Extra is `docker run` options placed before the image. A test's seam
	// — fakeclaude bind-mounted in — and empty in production.
	Extra []string
	// RemoveSettle bounds Remove's wait for a killed CLI's container; zero
	// is DefaultRemoveSettle, and more than MaxRemoveSettle is
	// MaxRemoveSettle.
	RemoveSettle time.Duration
	// Clock is what a removal's bound, RemoveSettle and its relisting are
	// measured on; nil is the real clock.
	Clock sys.Clock
}

// Launch implements Launcher.
func (d DockerLauncher) Launch(ctx context.Context, id string, cols, rows int) (*Proc, error) {
	args, r, lease, err := d.prepare(ctx, id, false)
	if err != nil {
		return nil, err
	}
	// Env nil: docker inherits Drydock's own, as every other docker call
	// does; the container gets only the --env RunArgs gives it.
	p, err := StartProc(r, subproc.Cmd{Name: "docker", Args: args}, cols, rows)
	if err != nil {
		lease.End(ctx, false)
		return nil, &LaunchError{Problem: ProblemDocker, Detail: err.Error()}
	}
	leases.Store(id, lease)
	return p, nil
}

// prepare readies the volume and the image, builds the argv (the login's, or
// with signIn the sign-in terminal's), and takes the label's lease, which
// the caller hands to leases once the process has started or ends at once.
func (d DockerLauncher) prepare(ctx context.Context, id string, signIn bool) ([]string, subproc.PTYRunner, *ephemeral.Lease, error) {
	if !ValidID(id) {
		return nil, nil, nil, &LaunchError{Problem: ProblemStart, Detail: "invalid login id"}
	}
	if err := d.check(); err != nil {
		return nil, nil, nil, &LaunchError{Problem: ProblemStart, Detail: err.Error()}
	}
	if _, err := d.Volumes.EnsureClaudeVolume(ctx, d.Volume); err != nil {
		var oe *container.VolumeOwnerError
		if errors.As(err, &oe) {
			return nil, nil, nil, &LaunchError{Problem: ProblemVolumeOwner, Detail: err.Error(),
				Message: fmt.Sprintf("The login could not start: the shared Claude volume holds files that belong to %s, and Drydock runs as uid %d. Every workspace runs as Drydock's uid and must be able to read the login.", oe.OwnerName(), d.UID)}
		}
		return nil, nil, nil, &LaunchError{Problem: ProblemVolume, Detail: err.Error()}
	}
	img, err := d.Image.Ensure(ctx)
	if err != nil {
		return nil, nil, nil, &LaunchError{Problem: ProblemImage, Detail: err.Error()}
	}
	args, err := d.runArgs(img, id, signIn)
	if err != nil {
		return nil, nil, nil, &LaunchError{Problem: ProblemStart, Detail: err.Error()}
	}
	if ctx.Err() != nil {
		return nil, nil, nil, &LaunchError{Problem: ProblemStart, Detail: ctx.Err().Error()}
	}
	r := d.PTY
	if r == nil {
		r = subproc.Exec{}
	}
	// A holder of the label from here until Remove, so boot's sweep spares
	// this container (internal/ephemeral).
	lease, err := d.helper(id).Begin(ctx)
	if err != nil {
		return nil, nil, nil, &LaunchError{Problem: ProblemDocker, Detail: err.Error()}
	}
	return args, r, lease, nil
}

func (d DockerLauncher) check() error {
	if !config.ValidVolumeName(d.Volume) {
		return fmt.Errorf("%q is not a volume name", d.Volume)
	}
	if d.LabelPrefix == "" {
		return errors.New("no label prefix")
	}
	// Root would write a credential no workspace's user could read, and the
	// Feature refuses a root remote user.
	if d.UID <= 0 || d.GID < 0 {
		return fmt.Errorf("uid %d gid %d: Drydock must not run the login as root", d.UID, d.GID)
	}
	return nil
}

// RunArgs is the login container's argv, exported so it can be asserted on
// directly: it mounts the login every workspace runs on, read-write. The code
// is never in it — it is typed into the terminal.
func (d DockerLauncher) RunArgs(image, id string) ([]string, error) {
	return d.runArgs(image, id, false)
}

// SignInDir is where the sign-in terminal's `claude` runs: an empty tmpfs of
// its own, mounted there, so its first run's trust prompt records this
// folder alone — never `/`, an ancestor of every workspace path, in the
// shared .claude.json (per-workspace-claude design, S1).
const SignInDir = "/signin"

// SignInArgs is the sign-in terminal's argv: the login container's, running
// plain interactive `claude` in SignInDir rather than `claude auth login
// --claudeai`, so its first run asks the theme and the login, read by a
// human (per-workspace-claude design, S1).
func (d DockerLauncher) SignInArgs(image, id string) ([]string, error) {
	return d.runArgs(image, id, true)
}

func (d DockerLauncher) runArgs(image, id string, signIn bool) ([]string, error) {
	if err := d.check(); err != nil {
		return nil, err
	}
	if !ValidID(id) {
		return nil, fmt.Errorf("%q is not a login id", id)
	}
	if !imageIDPattern.MatchString(image) && !pinnedPattern.MatchString(image) {
		return nil, fmt.Errorf("%q is neither an image id nor a reference pinned by digest", image)
	}
	entry := d.Entrypoint
	if entry == "" {
		entry = "claude"
	}
	label, err := ephemeral.Label(d.LabelPrefix, ephemeral.Login, id)
	if err != nil {
		return nil, err
	}
	args := []string{"run", "--rm", "--interactive", "--tty",
		"--label", label,
		"--read-only",
		"--tmpfs", "/tmp:rw,nosuid,nodev,size=64m",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--user", strconv.Itoa(d.UID) + ":" + strconv.Itoa(d.GID),
		"--mount", "type=volume,source=" + d.Volume + ",target=" + MountPoint,
		// The whole environment, given: none of §2.1's variables can
		// reach it, and the auto-updater is off as in the Feature.
		"--env", "CLAUDE_CONFIG_DIR=" + MountPoint,
		"--env", "HOME=/tmp",
		"--env", "DISABLE_AUTOUPDATER=1",
	}
	if signIn {
		// Drydock's uid owns it: a tmpfs is root's otherwise (measured).
		args = append(args, "--tmpfs", SignInDir+":rw,nosuid,nodev,size=1m,mode=0700,uid="+strconv.Itoa(d.UID)+",gid="+strconv.Itoa(d.GID), "--workdir", SignInDir)
	}
	args = append(args, d.Extra...)
	args = append(args, "--entrypoint", entry, image)
	if signIn {
		return args, nil
	}
	return append(args, "auth", "login", "--claudeai"), nil
}

// helper is the login container as an ephemeral helper: its label, and how
// it is removed.
func (d DockerLauncher) helper(id string) ephemeral.Helper {
	settle := d.RemoveSettle
	if settle <= 0 {
		settle = DefaultRemoveSettle
	}
	if settle > MaxRemoveSettle {
		settle = MaxRemoveSettle
	}
	return ephemeral.Helper{Docker: d.Run, Prefix: d.LabelPrefix, Kind: ephemeral.Login, Value: id,
		Clock: d.Clock, Settle: settle, RemoveTimeout: removeTimeout}
}

// DefaultRemoveSettle is how long Remove keeps looking for the container of
// a killed `docker run` that is not listed yet. A `docker run` killed during
// its create leaves the create to finish without it, and the container is
// listed only then: on an idle Docker 29.8.2, 9 kills in 80 left a
// container that appeared 29–95 ms after the client was gone. Whatever lands
// later still goes, at the next login's sweep.
const DefaultRemoveSettle = 3 * time.Second

// MaxRemoveSettle is the longest Remove will wait for a killed CLI's
// container, whatever RemoveSettle says. A removal has 15 s in all
// (removeTimeout), and after the settle Remove still lists once more and
// runs docker rm: a settle as long as the removal's bound would run that
// bound out first, and the end would log an error instead of removing. This
// leaves those two commands 5 s; a test pins the arithmetic.
const MaxRemoveSettle = 10 * time.Second

// Remove implements Launcher: the end of the login container's holder
// (ephemeral.Helper.End), so every container carrying this login's label
// goes, by full id, under its own bound on the injected clock. When the CLI
// was killed and nothing is listed yet, it keeps looking until RemoveSettle
// has passed, since the CLI's create may still be landing; once something is
// listed it is removed, and that is the one container the CLI's one create
// could make.
func (d DockerLauncher) Remove(ctx context.Context, id string, killed bool) error {
	if !ValidID(id) {
		return fmt.Errorf("%q is not a login id", id)
	}
	if l, ok := leases.LoadAndDelete(id); ok {
		_, err := l.(*ephemeral.Lease).End(ctx, killed)
		return err
	}
	// No Launch got as far as a start: remove what carries the label all the
	// same, unless something in this process holds it.
	_, err := d.helper(id).Remove(ctx, killed)
	return err
}

// leases are the login containers this process started, by login id, each
// ended by its Remove. A login id is never reused.
var leases sync.Map

// Sweep implements Launcher: every login container but keep's and any this
// process is running (ephemeral's Sweep of the login kind).
func (d DockerLauncher) Sweep(ctx context.Context, keep string) (int, error) {
	if d.LabelPrefix == "" {
		return 0, errors.New("login: no label prefix")
	}
	gone, err := ephemeral.Default.Sweep(ctx, d.Run, d.LabelPrefix, []ephemeral.Kind{ephemeral.Login},
		func(f ephemeral.Found) bool { return keep != "" && f.Value == keep })
	return len(gone), err
}

// SignInLauncher is the sign-in terminal's terminal.Launcher (per-workspace-
// claude design, S1): the login container, labelled `<prefix>.login=<id>`
// with the terminal's id, running plain `claude` on the terminal's PTY. It
// sweeps nothing at launch — a login handshake may be running beside it
// during the move — and leaves what an earlier process left to boot's sweep
// of every helper kind, which spares the labels this process holds.
type SignInLauncher struct {
	Docker DockerLauncher
}

// Launch implements terminal.Launcher. The sign-in is fleet-wide under the
// shared layout, so a workspace id is refused.
func (s SignInLauncher) Launch(ctx context.Context, id, workspaceID string, cols, rows int) (*terminal.Proc, error) {
	if workspaceID != "" {
		return nil, errors.New("login: the sign-in terminal is fleet-wide")
	}
	args, r, lease, err := s.Docker.prepare(ctx, id, true)
	if err != nil {
		return nil, err
	}
	p, err := terminal.StartProc(r, subproc.Cmd{Name: "docker", Args: args}, cols, rows)
	if err != nil {
		lease.End(ctx, false)
		return nil, &LaunchError{Problem: ProblemDocker, Detail: err.Error()}
	}
	leases.Store(id, lease)
	return p, nil
}

// Remove implements terminal.Launcher: the container goes by its label, as
// a login's does (DockerLauncher.Remove).
func (s SignInLauncher) Remove(ctx context.Context, id string, killed bool) error {
	return s.Docker.Remove(ctx, id, killed)
}
