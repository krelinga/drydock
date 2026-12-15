package container

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strconv"

	"github.com/krelinga/drydock/internal/ephemeral"
	"github.com/krelinga/drydock/internal/subproc"
)

// The per-workspace mode's logout on delete (per-workspace-claude design,
// decision 13, *Operations*), for a workspace whose container is not
// running: `claude auth logout` in Drydock's own Claude image
// (internal/claudeimage, its pinned build — never the volume's binary, which
// the workspace's agent can rewrite) over the workspace's own config volume,
// as an internal/ephemeral helper of kind logout valued with the workspace
// id. Its flags are those Spike 11b's L1 and L1h measured: Drydock's uid,
// --init (node as PID 1 ignores a SIGTERM it has no handler for), no
// capabilities, a read-only root with a tmpfs /tmp, the volume at the
// workspaces' own path, and the environment given whole — CLAUDE_CONFIG_DIR,
// HOME=/tmp, the updater off. No broker socket, no clone. A running
// workspace logs out by exec in its own container instead (the caller's).

// LogoutArgv is `claude auth logout`, as the helper's entrypoint and command
// and as an exec in a running container.
var LogoutArgv = []string{"claude", "auth", "logout"}

// ErrNoVolume: the workspace has no config volume: nothing to log out of.
var ErrNoVolume = errors.New("container: the workspace has no Claude Code volume")

var logoutImagePattern = regexp.MustCompile(`^(sha256:[0-9a-f]{64}|[a-z0-9][a-z0-9./_:-]*@sha256:[0-9a-f]{64})$`)

// LogoutArgs is the logout helper's argv, exported so it can be asserted on.
// The volume is named for the workspace (WorkspaceClaudeVolume), never the
// shared one; image is an image id or a reference pinned by digest.
func (m Manager) LogoutArgs(workspaceID, image string) ([]string, error) {
	name, err := m.WorkspaceClaudeVolume(workspaceID)
	if err != nil {
		return nil, err
	}
	if !logoutImagePattern.MatchString(image) {
		return nil, fmt.Errorf("container: %q is neither an image id nor a reference pinned by digest", image)
	}
	if m.ClaudeUID <= 0 || m.ClaudeGID < 0 {
		return nil, fmt.Errorf("container: uid %d gid %d cannot run the logout: Drydock must not run as root", m.ClaudeUID, m.ClaudeGID)
	}
	label, err := ephemeral.Label(m.LabelPrefix, ephemeral.Logout, workspaceID)
	if err != nil {
		return nil, err
	}
	return append([]string{"run", "--rm", "--init",
		"--label", label,
		"--read-only",
		"--tmpfs", "/tmp:rw,nosuid,nodev,size=64m",
		"--cap-drop", "ALL",
		"--security-opt", "no-new-privileges",
		"--user", strconv.Itoa(m.ClaudeUID) + ":" + strconv.Itoa(m.ClaudeGID),
		"--mount", "type=volume,source=" + name + ",target=" + ClaudeConfigMountPoint,
		"--workdir", "/tmp",
		"--env", "CLAUDE_CONFIG_DIR=" + ClaudeConfigMountPoint,
		"--env", "HOME=/tmp",
		"--env", "DISABLE_AUTOUPDATER=1",
		"--entrypoint", LogoutArgv[0], image}, LogoutArgv[1:]...), nil
}

// Logout runs the logout helper over the workspace's own config volume, once
// that volume is proved the workspace's — its name and its
// <prefix>.claude-config=<id> label; a volume of that name labelled for
// anything else, the shared volume's "true" included, is refused
// (ErrForeignVolume) before anything mounts it. ErrNoVolume when there is
// none. The helper is removed by its label however the run ends
// (ephemeral.Helper.Run). It returns the command's exit status.
func (m Manager) Logout(ctx context.Context, workspaceID, image string) (int, error) {
	args, err := m.LogoutArgs(workspaceID, image)
	if err != nil {
		return -1, err
	}
	name, _ := m.WorkspaceClaudeVolume(workspaceID)
	exists, err := m.volumeExists(ctx, name)
	if err != nil {
		return -1, err
	}
	if !exists {
		return -1, ErrNoVolume
	}
	v, err := m.inspectVolume(ctx, name)
	if err != nil {
		return -1, err
	}
	if err := m.checkVolume(v, workspaceID); err != nil {
		return -1, err
	}
	var stderr bytes.Buffer
	res, err := m.helper(ephemeral.Logout, workspaceID).Run(ctx, subproc.Cmd{Name: "docker", Args: args,
		Stdout: limit(&bytes.Buffer{}, 16<<10), Stderr: limit(&stderr, 16<<10)})
	if err != nil {
		return -1, fmt.Errorf("docker run (logout): %w", err)
	}
	if res.Err != nil {
		return -1, fmt.Errorf("docker run (logout): %w", res.Err)
	}
	return res.ExitCode, nil
}
