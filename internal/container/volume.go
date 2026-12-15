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

// ClaudeConfigMountPoint is where the shared Claude credential volume (design
// §7.1) appears in every workspace's container. It is the Feature's
// CLAUDE_CONFIG_DIR, which a Feature's containerEnv cannot take from an
// option, so it is a constant paired with the Feature's as BrokerMountPoint
// is with DRYDOCK_BROKER_SOCK. The Feature's postCreateCommand refuses a
// container in which this is not the one mount at CLAUDE_CONFIG_DIR, so the
// two cannot drift apart quietly.
const ClaudeConfigMountPoint = "/home/vscode/.claude"

// LabelClaudeConfig marks, under the prefix, the shared credential volume this
// Drydock made. The identity watch reads only a volume carrying it
// (identity.LabelVolume is this constant). A volume of that name without it was made by something else —
// another Drydock with its own prefix, or a hand — and is refused rather than
// shared: every workspace's login lives in it.
const LabelClaudeConfig = "claude-config"

// SharedVolumeLabelValue is the shared volume's LabelClaudeConfig value. A
// workspace's own volume (the per-workspace mode) carries its id there
// instead, so the shared volume is recognised by this exact value, never by
// the key alone. identity.DockerSource holds the watch to the same value.
const SharedVolumeLabelValue = "true"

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

// EnsureClaudeVolume makes the shared credential volume if it is absent —
// local driver, labelled with this prefix — and checks the one it finds or
// makes: refused if foreign, or not local. Then it gives an empty volume to
// Drydock's uid and marks it, so no image's directory ever decides its owner
// (volumeowner.go), and refuses one another uid has written to
// (ErrVolumeOwner). created says whether this call made it. Safe to run concurrently and repeatedly: `docker volume create` of
// a name that exists is a no-op, and the check after it reads what is there.
//
// The volume is never removed by Drydock (Remove leaves named volumes): it
// holds the one login every workspace shares.
func (m Manager) EnsureClaudeVolume(ctx context.Context, name string) (created bool, err error) {
	if !config.ValidVolumeName(name) {
		return false, fmt.Errorf("container: %q is not a volume name", name)
	}
	exists, err := m.volumeExists(ctx, name)
	if err != nil {
		return false, err
	}
	if !exists {
		var stderr bytes.Buffer
		res := m.Run.Run(ctx, subproc.Cmd{Name: "docker",
			Args: []string{"volume", "create", "--driver", "local",
				"--label", m.key(LabelClaudeConfig) + "=" + SharedVolumeLabelValue, "--", name},
			Stdout: limit(&bytes.Buffer{}, 64<<10), Stderr: limit(&stderr, 64<<10)})
		if err := failed("docker volume create", res, &stderr); err != nil {
			return false, err
		}
		created = true
	}
	if err := m.checkClaudeVolume(ctx, name); err != nil {
		return created, err
	}
	return created, m.ensureOwner(ctx, name)
}

// WorkspaceClaudeVolume is the name of a workspace's own config volume in the
// per-workspace mode (per-workspace-claude design, *Operations*):
// <prefix>-claude-<id>. It is labelled <prefix>.claude-config=<id>, so the
// label says whose it is, where the shared volume's says only that this
// Drydock made it. The id must be a workspace id (a ULID), so the name can
// never be one an operator chose, the shared volume's included.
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

// EnsureWorkspaceClaudeVolume is §6 step 4 in the per-workspace mode: the
// workspace's own config volume (WorkspaceClaudeVolume), made if absent with
// the rules the shared volume has — the local driver, never driver options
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
// refused (ErrForeignVolume) and kept. It is never the shared volume, whose
// name is the operator's and whose label carries no workspace id. removed is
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

func (m Manager) checkClaudeVolume(ctx context.Context, name string) error {
	v, err := m.inspectVolume(ctx, name)
	if err != nil {
		return err
	}
	return m.checkVolume(v, "")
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

// checkVolume refuses a volume this Drydock did not make (no label under its
// prefix, or, for a workspace's own volume, owner not "", a label naming
// another workspace) and one that is not a plain local volume.
func (m Manager) checkVolume(v volumeInspect, owner string) error {
	name := v.Name
	got, ok := v.Labels[m.key(LabelClaudeConfig)]
	if !ok {
		return fmt.Errorf("%w: %q has no %s label", ErrForeignVolume, name, m.key(LabelClaudeConfig))
	}
	if owner != "" && got != owner {
		return fmt.Errorf("%w: %q is labelled %s=%q, not this workspace's id", ErrForeignVolume, name, m.key(LabelClaudeConfig), got)
	}
	// The shared volume's label is exactly "true": a workspace's own volume
	// carries the same key valued with its id, and is never the shared one.
	if owner == "" && got != SharedVolumeLabelValue {
		return fmt.Errorf("%w: %q is labelled %s=%q, a workspace's own volume, not the shared one", ErrForeignVolume, name, m.key(LabelClaudeConfig), got)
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
