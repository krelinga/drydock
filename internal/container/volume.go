package container

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/krelinga/drydock/internal/config"
	"github.com/krelinga/drydock/internal/subproc"
)

// ClaudeConfigMountPoint is where a workspace's own Claude Code volume
// (WorkspaceClaudeVolume) appears in its container. It is the Feature's
// CLAUDE_CONFIG_DIR, which a Feature's containerEnv cannot take from an
// option, so it is a constant paired with the Feature's as BrokerMountPoint
// is with DRYDOCK_BROKER_SOCK. The Feature's postCreateCommand refuses a
// container in which this is not the one mount at CLAUDE_CONFIG_DIR, so the
// two cannot drift apart quietly.
const ClaudeConfigMountPoint = "/home/vscode/.claude"

// LabelClaudeConfig marks, under the prefix, a workspace's own Claude Code
// volume this Drydock made, valued with the workspace's id. A volume of that
// name without it, or naming another workspace, was made by something else
// and is refused rather than used. The volume the retired shared mode made
// carries the same key valued "true"; nothing here makes, mounts or removes
// it.
const LabelClaudeConfig = "claude-config"

var (
	// ErrForeignVolume: a volume of the configured name exists, and this
	// Drydock did not make it.
	ErrForeignVolume = errors.New("container: the credential volume exists but was not made by this Drydock")
	// ErrVolumeNotLocal: the volume is not a plain local Docker volume. Its
	// driver is not "local", or it has driver options, which on the local
	// driver mean it mounts something else — an NFS or CIFS export, say.
	// Claude Code's refresh lock is a mkdir(2) lock inside this volume, and
	// a network filesystem does not make mkdir atomic (Spike 00).
	ErrVolumeNotLocal = errors.New("container: the credential volume is not a plain local Docker volume")
)

// WorkspaceClaudeVolume is the name of a workspace's own config volume
// (per-workspace-claude design, *Operations*): <prefix>-claude-<id>. It is
// labelled <prefix>.claude-config=<id>, so the label says whose it is. The id
// must be a workspace id (a ULID), so the name can never be one an operator
// chose, the retired shared mode's volume included.
func (m Manager) WorkspaceClaudeVolume(id string) (string, error) {
	if !workspaceIDPattern.MatchString(id) {
		return "", fmt.Errorf("container: %q is not a workspace id", id)
	}
	if m.LabelPrefix == "" {
		return "", errors.New("container: no label prefix")
	}
	name := m.LabelPrefix + "-claude-" + id
	if !config.ValidVolumeName(name) {
		return "", fmt.Errorf("container: %q is not a volume name", name)
	}
	return name, nil
}

// EnsureWorkspaceClaudeVolume is §6 step 4: the workspace's own config volume
// (WorkspaceClaudeVolume), made if absent — the local driver, never driver options
// (Claude Code's mkdir locks still run inside it), Drydock's uid as its owner
// through the owner helper — and labelled with the workspace's id. One of
// that name whose label is absent or names another workspace is refused
// (ErrForeignVolume) rather than adopted. A rebuild keeps it; only a delete
// removes it (RemoveWorkspaceClaudeVolume).
func (m Manager) EnsureWorkspaceClaudeVolume(ctx context.Context, id string) (name string, created bool, err error) {
	name, err = m.WorkspaceClaudeVolume(id)
	if err != nil {
		return "", false, err
	}
	exists, err := m.volumeExists(ctx, name)
	if err != nil {
		return name, false, err
	}
	if !exists {
		var stderr bytes.Buffer
		res := m.Run.Run(ctx, subproc.Cmd{Name: "docker",
			Args: []string{"volume", "create", "--driver", "local",
				"--label", m.key(LabelClaudeConfig) + "=" + id, "--", name},
			Stdout: limit(&bytes.Buffer{}, 64<<10), Stderr: limit(&stderr, 64<<10)})
		if err := failed("docker volume create", res, &stderr); err != nil {
			return name, false, err
		}
		created = true
	}
	v, err := m.inspectVolume(ctx, name)
	if err != nil {
		return name, created, err
	}
	if err := m.checkVolume(v, id); err != nil {
		return name, created, err
	}
	return name, created, m.ensureOwner(ctx, name)
}

// RemoveWorkspaceClaudeVolume removes a workspace's own config volume, by the
// name and label it was made with, and nothing else: a volume of that name
// labelled for another workspace, or not labelled by this Drydock, is
// refused (ErrForeignVolume) and kept. It is never the retired shared mode's
// volume, whose name is the operator's and whose label carries no workspace
// id. removed is
// false when there was none. The workspace's containers must be gone first:
// Docker refuses to remove a volume a container uses.
func (m Manager) RemoveWorkspaceClaudeVolume(ctx context.Context, id string) (removed bool, err error) {
	name, err := m.WorkspaceClaudeVolume(id)
	if err != nil {
		return false, err
	}
	exists, err := m.volumeExists(ctx, name)
	if err != nil || !exists {
		return false, err
	}
	v, err := m.inspectVolume(ctx, name)
	if err != nil {
		return false, err
	}
	if got := v.Labels[m.key(LabelClaudeConfig)]; got != id {
		return false, fmt.Errorf("%w: %q is labelled %s=%q, not this workspace's id", ErrForeignVolume, name, m.key(LabelClaudeConfig), got)
	}
	var stderr bytes.Buffer
	res := m.Run.Run(ctx, subproc.Cmd{Name: "docker", Args: []string{"volume", "rm", "--", name},
		Stdout: limit(&bytes.Buffer{}, 64<<10), Stderr: limit(&stderr, 64<<10)})
	if err := failed("docker volume rm", res, &stderr); err != nil {
		return false, err
	}
	// Docker is the truth: gone means not listed any more.
	exists, err = m.volumeExists(ctx, name)
	if err == nil && exists {
		err = fmt.Errorf("container: volume %q is still there after docker volume rm", name)
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// volumeExists lists volume names — one per line, no table — and compares
// them exactly: docker's name filter matches substrings.
func (m Manager) volumeExists(ctx context.Context, name string) (bool, error) {
	var out, stderr bytes.Buffer
	res := m.Run.Run(ctx, subproc.Cmd{Name: "docker",
		Args:   []string{"volume", "ls", "--quiet", "--filter", "name=" + name},
		Stdout: limit(&out, 1<<20), Stderr: limit(&stderr, 64<<10)})
	if err := failed("docker volume ls", res, &stderr); err != nil {
		return false, err
	}
	for _, n := range strings.Fields(out.String()) {
		if n == name {
			return true, nil
		}
	}
	return false, nil
}

type volumeInspect struct {
	Name    string
	Driver  string
	Labels  map[string]string
	Options map[string]string
}

func (m Manager) inspectVolume(ctx context.Context, name string) (volumeInspect, error) {
	var out, stderr bytes.Buffer
	res := m.Run.Run(ctx, subproc.Cmd{Name: "docker", Args: []string{"volume", "inspect", "--", name},
		Stdout: limit(&out, 1<<20), Stderr: limit(&stderr, 64<<10)})
	if err := failed("docker volume inspect", res, &stderr); err != nil {
		return volumeInspect{}, err
	}
	var vs []volumeInspect
	if err := json.Unmarshal(out.Bytes(), &vs); err != nil {
		return volumeInspect{}, fmt.Errorf("docker volume inspect: %w", err)
	}
	if len(vs) != 1 || vs[0].Name != name {
		return volumeInspect{}, fmt.Errorf("docker volume inspect: asked for %q, got %d volumes", name, len(vs))
	}
	return vs[0], nil
}

// checkVolume refuses a volume this Drydock did not make for the workspace
// owner (no label under its prefix, or one naming anything else) and one that
// is not a plain local volume.
func (m Manager) checkVolume(v volumeInspect, owner string) error {
	name := v.Name
	got, ok := v.Labels[m.key(LabelClaudeConfig)]
	if !ok {
		return fmt.Errorf("%w: %q has no %s label", ErrForeignVolume, name, m.key(LabelClaudeConfig))
	}
	if owner == "" || got != owner {
		return fmt.Errorf("%w: %q is labelled %s=%q, not this workspace's id", ErrForeignVolume, name, m.key(LabelClaudeConfig), got)
	}
	if v.Driver != "local" {
		return fmt.Errorf("%w: %q uses the %q driver", ErrVolumeNotLocal, name, v.Driver)
	}
	if len(v.Options) > 0 {
		keys := make([]string, 0, len(v.Options))
		for k := range v.Options {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		return fmt.Errorf("%w: %q has driver options %v (type %q)", ErrVolumeNotLocal, name, keys, v.Options["type"])
	}
	return nil
}
