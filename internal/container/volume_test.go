package container

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeVolumes is a docker that keeps volumes as files: vols/<name>.json holds
// what `docker volume inspect` prints for it. create writes one only when the
// name is new — as the real create is a no-op for an existing name — so a
// test can seed a foreign or NFS-backed volume and see what Ensure does.
const fakeVolumes = `d=$(dirname "$0")/vols; mkdir -p "$d"
[ -e "$(dirname "$0")/docker-fail" ] && { echo 'Cannot connect to the Docker daemon' >&2; exit 1; }
case "$1 $2" in
"volume ls") ls "$d" | sed 's/\.json$//' ;;
"volume create")
  shift 2; label=; drv=
  while [ "$1" != -- ]; do case "$1" in --label) label=$2; shift ;; --driver) drv=$2; shift ;; esac; shift; done
  name=$2
  [ -e "$d/$name.json" ] || printf '{"Name":"%s","Driver":"%s","Labels":{"%s":"%s"},"Options":null}' \
    "$name" "$drv" "${label%%=*}" "${label#*=}" >"$d/$name.json"
  echo "$name" ;;
"volume inspect") printf '[%s]\n' "$(cat "$d/$4.json")" ;;
"volume rm") [ -e "$(dirname "$0")/rm-keeps" ] || rm "$d/$4.json" ;;
"run --rm")
  # The owner helper: its answer is the test's, from owner-exit and
  # owner-out beside the fake.
  o=$(dirname "$0")
  [ -e "$o/owner-out" ] && cat "$o/owner-out"
  [ -e "$o/owner-exit" ] && exit "$(cat "$o/owner-exit")"
  exit 0 ;;
"ps --all"|"rm --force")
  # The owner helper's listing and removal by its label (internal/ephemeral):
  # none is ever left here.
  ;;
*) exit 64 ;;
esac`

func seedVolume(t *testing.T, dir, name, json string) {
	t.Helper()
	os.MkdirAll(filepath.Join(dir, "vols"), 0o755)
	if err := os.WriteFile(filepath.Join(dir, "vols", name+".json"), []byte(json), 0o644); err != nil {
		t.Fatal(err)
	}
}

func creates(t *testing.T, dir string) [][]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "docker.argv"))
	if err != nil {
		return nil
	}
	// The recorder ends each call with a "--" line, and create's own argv
	// has one before the name: a create is the lines up to its second.
	var out [][]string
	lines := strings.Split(string(b), "\n")
	for i := 0; i+1 < len(lines); i++ {
		if lines[i] != "volume" || lines[i+1] != "create" || (i > 0 && lines[i-1] != "--") {
			continue
		}
		var call []string
		seps := 0
		for j := i; j < len(lines) && seps < 2; j++ {
			if lines[j] == "--" {
				seps++
				if seps == 2 {
					break
				}
			}
			call = append(call, lines[j])
		}
		out = append(out, call)
	}
	return out
}

const ownID = "01J00000000000000000000001"

// TestEnsureWorkspaceClaudeVolumeRefusesNetworkVolumes: a workspace's volume
// that is not a plain local volume — a different driver, or the local driver
// mounting an NFS or CIFS export through its options — is never used, and
// never created over; nor is one with an empty label value. The control is
// the same volume labelled and plain, which is accepted. Docker's own failure
// is reported with its message.
func TestEnsureWorkspaceClaudeVolumeRefusesNetworkVolumes(t *testing.T) {
	const label = `"Labels":{"drydock.claude-config":"` + ownID + `"}`
	const name = "drydock-claude-" + ownID
	for _, c := range []struct {
		name, json string
		want       error
	}{
		{"accepted", `{"Name":"` + name + `","Driver":"local",` + label + `,"Options":null}`, nil},
		{"accepted with empty options", `{"Name":"` + name + `","Driver":"local",` + label + `,"Options":{}}`, nil},
		{"an empty value", `{"Name":"` + name + `","Driver":"local","Labels":{"drydock.claude-config":""}}`, ErrForeignVolume},
		{"nfs through the local driver", `{"Name":"` + name + `","Driver":"local",` + label + `,"Options":{"type":"nfs","o":"addr=10.0.0.2,rw","device":":/export/claude"}}`, ErrVolumeNotLocal},
		{"cifs through the local driver", `{"Name":"` + name + `","Driver":"local",` + label + `,"Options":{"type":"cifs","device":"//nas/claude"}}`, ErrVolumeNotLocal},
		{"another driver", `{"Name":"` + name + `","Driver":"rclone",` + label + `}`, ErrVolumeNotLocal},
	} {
		t.Run(c.name, func(t *testing.T) {
			run, dir := fakes(t, map[string]string{"docker": fakeVolumes})
			seedVolume(t, dir, name, c.json)
			_, created, err := Manager{Run: run, LabelPrefix: "drydock", CleanupImage: testCleanupImage, ClaudeUID: 1000, ClaudeGID: 1000}.EnsureWorkspaceClaudeVolume(context.Background(), ownID)
			if c.want == nil && err != nil {
				t.Fatalf("refused: %v", err)
			}
			if c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("err %v; want %v", err, c.want)
			}
			if created || len(creates(t, dir)) != 0 {
				t.Error("an existing volume was created over")
			}
		})
	}
	run, dir := fakes(t, map[string]string{"docker": fakeVolumes})
	os.WriteFile(filepath.Join(dir, "docker-fail"), nil, 0o644)
	if _, _, err := (Manager{Run: run, LabelPrefix: "drydock"}).EnsureWorkspaceClaudeVolume(context.Background(), ownID); err == nil || !strings.Contains(err.Error(), "Cannot connect") {
		t.Errorf("err %v; want docker's message", err)
	}
}

func TestArgsMountTheClaudeVolume(t *testing.T) {
	m := Manager{LabelPrefix: "drydock"}
	s := spec()
	s.ClaudeVolume = "drydock-claude-" + ownID
	args, err := m.Args(s)
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(args, " "); !strings.Contains(got, "--mount type=volume,source=drydock-claude-"+ownID+",target=/home/vscode/.claude") {
		t.Errorf("argv lacks the volume mount:\n%s", got)
	}
	for _, bad := range []string{"v,target=/etc", "v=1", "-v"} {
		s.ClaudeVolume = bad
		if _, err := m.Args(s); err == nil {
			t.Errorf("volume name %q accepted into --mount", bad)
		}
	}
}

// TestEnsureWorkspaceClaudeVolumeSetsItsOwner: after the volume is made and checked,
// the owner helper runs over it — every time, since a workspace or a hand may
// have emptied it — and its refusal (exit 4, the owner printed) is
// ErrVolumeOwner naming both uids; any other failure is an error that is not
// that one. The control is the helper exiting 0, which is no error. A foreign
// or non-local volume is refused before any helper mounts it.
func TestEnsureWorkspaceClaudeVolumeSetsItsOwner(t *testing.T) {
	ctx := context.Background()
	run, dir := fakes(t, map[string]string{"docker": fakeVolumes})
	m := Manager{Run: run, LabelPrefix: "drydock", CleanupImage: testCleanupImage, ClaudeUID: 998, ClaudeGID: 997}
	if _, _, err := m.EnsureWorkspaceClaudeVolume(ctx, ownID); err != nil {
		t.Fatalf("control: %v", err)
	}
	if n := strings.Count(dockerLog(t, dir), "\nrun\n"); n != 1 {
		t.Fatalf("owner helper ran %d times; want once", n)
	}

	os.WriteFile(filepath.Join(dir, "owner-out"), []byte("1000\n"), 0o644)
	os.WriteFile(filepath.Join(dir, "owner-exit"), []byte("4"), 0o644)
	_, _, err := m.EnsureWorkspaceClaudeVolume(ctx, ownID)
	var oe *VolumeOwnerError
	if !errors.Is(err, ErrVolumeOwner) || !errors.As(err, &oe) || oe.OwnerName() != "uid 1000" || oe.UID != 998 {
		t.Fatalf("a volume another uid wrote to: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "owner-out"), []byte("--privileged\n"), 0o644)
	if _, _, err := m.EnsureWorkspaceClaudeVolume(ctx, ownID); !errors.As(err, &oe) || oe.OwnerName() != "another uid" {
		t.Errorf("an owner that is not a uid: %v", err)
	}
	os.WriteFile(filepath.Join(dir, "owner-exit"), []byte("5"), 0o644)
	if _, _, err := m.EnsureWorkspaceClaudeVolume(ctx, ownID); err == nil || errors.Is(err, ErrVolumeOwner) {
		t.Errorf("the helper failing: %v; want an error that is not ErrVolumeOwner", err)
	}

	// Foreign: refused before the helper mounts anything.
	run, dir = fakes(t, map[string]string{"docker": fakeVolumes})
	seedVolume(t, dir, "drydock-claude-"+ownID, `{"Name":"drydock-claude-`+ownID+`","Driver":"local","Labels":null}`)
	m.Run = run
	if _, _, err := m.EnsureWorkspaceClaudeVolume(ctx, ownID); !errors.Is(err, ErrForeignVolume) {
		t.Fatalf("foreign: %v", err)
	}
	if strings.Contains(dockerLog(t, dir), "\nrun\n") {
		t.Error("the owner helper mounted a foreign volume")
	}
}

// TestWorkspaceClaudeVolume: each workspace gets a
// volume of its own, <prefix>-claude-<id>, labelled with its id, made once,
// given to Drydock's uid by the owner helper, and removed by a delete. A
// volume of that name labelled for another workspace, or with no label of
// this Drydock's, is refused both ways — never adopted, never removed — and
// so is one that is not a plain local volume. The controls are the
// workspace's own volume, accepted and then removed.
func TestWorkspaceClaudeVolume(t *testing.T) {
	const id = "01J00000000000000000000001"
	const other = "01J00000000000000000000002"
	ctx := context.Background()
	run, dir := fakes(t, map[string]string{"docker": fakeVolumes})
	m := Manager{Run: run, LabelPrefix: "drydock.test.v", CleanupImage: testCleanupImage, ClaudeUID: 1000, ClaudeGID: 1000}

	for _, bad := range []string{"", "x", "01J0000000000000000000000a", "../01J00000000000000000000", "-rm"} {
		if _, err := m.WorkspaceClaudeVolume(bad); err == nil {
			t.Errorf("workspace id %q accepted", bad)
		}
	}
	name, created, err := m.EnsureWorkspaceClaudeVolume(ctx, id)
	if err != nil || !created || name != "drydock.test.v-claude-"+id {
		t.Fatalf("first: %q created %v, err %v", name, created, err)
	}
	if _, created, err := m.EnsureWorkspaceClaudeVolume(ctx, id); err != nil || created {
		t.Fatalf("again: created %v, err %v", created, err)
	}
	c := creates(t, dir)
	if len(c) != 1 {
		t.Fatalf("volume create ran %d times: %v", len(c), c)
	}
	if got, want := strings.Join(c[0], " "), "volume create --driver local --label drydock.test.v.claude-config="+id+" -- drydock.test.v-claude-"+id; got != want {
		t.Errorf("create argv\n got %s\nwant %s", got, want)
	}
	if n := strings.Count(dockerLog(t, dir), "\nrun\n"); n != 2 {
		t.Errorf("owner helper ran %d times; want once per ensure", n)
	}

	// Another workspace's id, no label, another prefix, not local: refused,
	// and none is removed.
	for _, c := range []struct {
		name, json string
		want       error
	}{
		{"another workspace's", `{"Name":"%s","Driver":"local","Labels":{"drydock.test.v.claude-config":"` + other + `"}}`, ErrForeignVolume},
		{"the retired shared volume's label", `{"Name":"%s","Driver":"local","Labels":{"drydock.test.v.claude-config":"true"}}`, ErrForeignVolume},
		{"no label", `{"Name":"%s","Driver":"local","Labels":null}`, ErrForeignVolume},
		{"another prefix", `{"Name":"%s","Driver":"local","Labels":{"drydock.claude-config":"` + id + `"}}`, ErrForeignVolume},
		{"nfs", `{"Name":"%s","Driver":"local","Labels":{"drydock.test.v.claude-config":"` + id + `"},"Options":{"type":"nfs"}}`, ErrVolumeNotLocal},
	} {
		t.Run(c.name, func(t *testing.T) {
			run, dir := fakes(t, map[string]string{"docker": fakeVolumes})
			m := m
			m.Run = run
			n, _ := m.WorkspaceClaudeVolume(id)
			seedVolume(t, dir, n, strings.Replace(c.json, "%s", n, 1))
			if _, _, err := m.EnsureWorkspaceClaudeVolume(ctx, id); !errors.Is(err, c.want) {
				t.Errorf("ensure: %v; want %v", err, c.want)
			}
			if strings.Contains(dockerLog(t, dir), "\nrun\n") {
				t.Error("the owner helper mounted a volume that was refused")
			}
			if c.want == ErrForeignVolume {
				if removed, err := m.RemoveWorkspaceClaudeVolume(ctx, id); removed || !errors.Is(err, ErrForeignVolume) {
					t.Errorf("remove: removed %v, %v; want a refusal", removed, err)
				}
				if strings.Contains(dockerLog(t, dir), "\nvolume\nrm\n") {
					t.Error("docker volume rm ran on a volume that is not the workspace's")
				}
			}
		})
	}

	// Removal: the workspace's own volume goes, and only it.
	seedVolume(t, dir, "drydock-claude-config", `{"Name":"drydock-claude-config","Driver":"local","Labels":{"drydock.test.v.claude-config":"true"}}`)
	removed, err := m.RemoveWorkspaceClaudeVolume(ctx, id)
	if err != nil || !removed {
		t.Fatalf("control: remove: removed %v, %v", removed, err)
	}
	if !strings.Contains(dockerLog(t, dir), "\nvolume\nrm\n--\ndrydock.test.v-claude-"+id+"\n") {
		t.Errorf("rm argv not as expected:\n%s", dockerLog(t, dir))
	}
	if _, err := os.Stat(filepath.Join(dir, "vols", "drydock-claude-config.json")); err != nil {
		t.Error("removing a workspace's volume touched the retired shared one")
	}
	if removed, err := m.RemoveWorkspaceClaudeVolume(ctx, id); err != nil || removed {
		t.Errorf("a second remove: removed %v, %v; want nothing to remove", removed, err)
	}

	// A volume docker says it removed but still lists is an error.
	if _, _, err := m.EnsureWorkspaceClaudeVolume(ctx, id); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "rm-keeps"), nil, 0o644)
	if removed, err := m.RemoveWorkspaceClaudeVolume(ctx, id); err == nil || removed {
		t.Errorf("a volume still listed after rm: removed %v, %v", removed, err)
	}
}

func dockerLog(t *testing.T, dir string) string {
	t.Helper()
	b, _ := os.ReadFile(filepath.Join(dir, "docker.argv"))
	return "\n" + string(b)
}

// TestOwnerArgs: the owner helper is root with exactly CHOWN, FOWNER and
// DAC_OVERRIDE, no network, a read-only root, the volume alone, its own
// label (never the workspace's), the uid and gid as integers in its
// environment, and the constant script. Refused: root as the owner, an
// unpinned image, a volume name that could add mount options. The control is
// the argv itself.
func TestOwnerArgs(t *testing.T) {
	m := Manager{LabelPrefix: "drydock", CleanupImage: testCleanupImage, ClaudeUID: 998, ClaudeGID: 997}
	args, err := m.OwnerArgs("drydock-claude-config")
	if err != nil {
		t.Fatal(err)
	}
	want := "run --rm --label drydock.volume-owner=drydock-claude-config --network none --read-only" +
		" --cap-drop ALL --cap-add CHOWN --cap-add FOWNER --cap-add DAC_OVERRIDE --security-opt no-new-privileges" +
		" --user 0:0 --mount type=volume,source=drydock-claude-config,target=/claude" +
		" --env DRYDOCK_UID=998 --env DRYDOCK_GID=997 --entrypoint sh " + testCleanupImage + " -c " + ownerScript
	if got := strings.Join(args, " "); got != want {
		t.Errorf("argv\n got %s\nwant %s", got, want)
	}
	for name, mut := range map[string]func(*Manager, *string){
		"root":       func(m *Manager, _ *string) { m.ClaudeUID = 0 },
		"no uid":     func(m *Manager, _ *string) { m.ClaudeUID = -1 },
		"unpinned":   func(m *Manager, _ *string) { m.CleanupImage = "busybox:latest" },
		"no prefix":  func(m *Manager, _ *string) { m.LabelPrefix = "" },
		"bad volume": func(_ *Manager, v *string) { *v = "v,target=/etc" },
	} {
		mm, v := m, "drydock-claude-config"
		mut(&mm, &v)
		if _, err := mm.OwnerArgs(v); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
