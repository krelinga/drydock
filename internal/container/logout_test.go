package container

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const testImageID = "sha256:" + "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// TestLogoutArgs: the logout helper is Drydock's uid with --init, no
// capabilities, a read-only root, its own logout label (never the
// workspace's), the workspace's own volume at the Feature's
// CLAUDE_CONFIG_DIR and nothing else mounted, the environment given whole,
// and the image's own `claude auth logout`. Refused: root, an unpinned
// image, a malformed workspace id. The control is the argv itself.
func TestLogoutArgs(t *testing.T) {
	const id = "01JABCDEFGHJKMNPQRSTVWXYZ0"
	m := Manager{LabelPrefix: "drydock.test.lo", ClaudeUID: 998, ClaudeGID: 997}
	args, err := m.LogoutArgs(id, testImageID)
	if err != nil {
		t.Fatal(err)
	}
	want := "run --rm --init --label drydock.test.lo.logout=" + id + " --read-only --tmpfs /tmp:rw,nosuid,nodev,size=64m " +
		"--cap-drop ALL --security-opt no-new-privileges --user 998:997 " +
		"--mount type=volume,source=drydock.test.lo-claude-" + id + ",target=/home/vscode/.claude --workdir /tmp " +
		"--env CLAUDE_CONFIG_DIR=/home/vscode/.claude --env HOME=/tmp --env DISABLE_AUTOUPDATER=1 " +
		"--entrypoint claude " + testImageID + " auth logout"
	if got := strings.Join(args, " "); got != want {
		t.Errorf("argv\n got %s\nwant %s", got, want)
	}
	if slices.ContainsFunc(args, func(a string) bool { return strings.Contains(a, ".workspace") }) {
		t.Error("the helper carries the workspace label")
	}
	for _, bad := range []struct {
		m         Manager
		id, image string
	}{
		{Manager{LabelPrefix: "drydock", ClaudeUID: 0, ClaudeGID: 0}, id, testImageID},
		{m, id, "node:22"},
		{m, id, "ubuntu@sha256:abc"},
		{m, "../x", testImageID},
	} {
		if _, err := bad.m.LogoutArgs(bad.id, bad.image); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
}

// TestLogoutRunsOnlyOnTheWorkspacesOwnVolume: the logout mounts the
// workspace's volume only once its name and label prove it the workspace's;
// a volume of that name labelled as the shared one, or for another
// workspace, is refused before any helper runs, and no volume is
// ErrNoVolume. The control is the workspace's own volume, whose helper runs
// and whose exit status comes back.
func TestLogoutRunsOnlyOnTheWorkspacesOwnVolume(t *testing.T) {
	const id = "01JABCDEFGHJKMNPQRSTVWXYZ0"
	ctx := context.Background()
	vol := "drydock.test.lo-claude-" + id
	for _, c := range []struct {
		name, label string
		want        error
	}{
		{"none", "", ErrNoVolume},
		{"the shared volume's label", "true", ErrForeignVolume},
		{"another workspace's", "01JABCDEFGHJKMNPQRSTVWXYZ1", ErrForeignVolume},
	} {
		run, dir := fakes(t, map[string]string{"docker": fakeVolumes})
		if c.label != "" {
			seedVolume(t, dir, vol, `{"Name":"`+vol+`","Driver":"local","Labels":{"drydock.test.lo.claude-config":"`+c.label+`"}}`)
		}
		m := Manager{Run: run, LabelPrefix: "drydock.test.lo", ClaudeUID: 998, ClaudeGID: 997}
		if _, err := m.Logout(ctx, id, testImageID); !errors.Is(err, c.want) {
			t.Errorf("%s: %v; want %v", c.name, err, c.want)
		}
		if strings.Contains(dockerLog(t, dir), "\nrun\n") {
			t.Errorf("%s: a helper ran", c.name)
		}
	}
	run, dir := fakes(t, map[string]string{"docker": fakeVolumes})
	seedVolume(t, dir, vol, `{"Name":"`+vol+`","Driver":"local","Labels":{"drydock.test.lo.claude-config":"`+id+`"}}`)
	os.WriteFile(filepath.Join(dir, "owner-exit"), []byte("3"), 0o644)
	m := Manager{Run: run, LabelPrefix: "drydock.test.lo", ClaudeUID: 998, ClaudeGID: 997}
	code, err := m.Logout(ctx, id, testImageID)
	if err != nil || code != 3 {
		t.Fatalf("control: %d, %v; want the helper's exit 3", code, err)
	}
	if !strings.Contains(dockerLog(t, dir), "\nrun\n--rm\n--init\n--label\ndrydock.test.lo.logout="+id+"\n") {
		t.Errorf("the helper's run:\n%s", dockerLog(t, dir))
	}
}
