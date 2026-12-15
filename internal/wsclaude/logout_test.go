package wsclaude

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/container"
	"github.com/krelinga/drydock/internal/provision"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/sys"
)

type fixedImage struct{ id string }

func (f fixedImage) Ensure(context.Context) (string, error) { return f.id, nil }

const logoutImage = "sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

// logoutFakes: devcontainer exits as dir/dc-exit says (default 0), or hangs
// with dir/dc-hang; docker keeps one volume, labelled with dir/label, and
// answers the helper's run with dir/run-exit.
func logoutFakes(t *testing.T) (subproc.Runner, string) {
	t.Helper()
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	dc := "#!/bin/sh\necho \"devcontainer $*\" >> '" + calls + "'\n" +
		"[ -e '" + dir + "/dc-hang' ] && exec sleep 30\n" +
		"exit \"$(cat '" + dir + "/dc-exit' 2>/dev/null || echo 0)\"\n"
	dk := "#!/bin/sh\necho \"docker $*\" >> '" + calls + "'\n" +
		"case \"$1 $2\" in\n" +
		"\"volume ls\") [ -e '" + dir + "/label' ] && echo \"$(cat '" + dir + "/name')\"; exit 0 ;;\n" +
		"\"volume inspect\") printf '[{\"Name\":\"%s\",\"Driver\":\"local\",\"Labels\":{\"drydock.test.wsl.claude-config\":\"%s\"}}]\\n' \"$(cat '" + dir + "/name')\" \"$(cat '" + dir + "/label')\" ;;\n" +
		"\"run --rm\") exit \"$(cat '" + dir + "/run-exit' 2>/dev/null || echo 0)\" ;;\n" +
		"\"ps --all\"|\"rm --force\") ;;\n" +
		"*) exit 64 ;;\nesac\n"
	for name, body := range map[string]string{"devcontainer": dc, "docker": dk} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return subproc.Exec{Resolver: subproc.FixedResolver{"devcontainer": filepath.Join(dir, "devcontainer"), "docker": filepath.Join(dir, "docker")},
		WaitDelay: time.Second}, dir
}

// TestLogoutOutcomes: the logout runs in the container when it is running
// (`claude auth logout` by devcontainer exec, the workspace's own shim), and
// otherwise in the helper on the workspace's own volume; every outcome is a
// provision.Outcome, so the delete goes on: ok, failed (a non-zero exit, a
// volume not the workspace's — never mounted), timed_out (on the injected
// clock), none (no volume). A cut-off delete is its context's error. The
// controls are the ok rows of each path.
func TestLogoutOutcomes(t *testing.T) {
	const id = "01JABCDEFGHJKMNPQRSTVWXYZ0"
	setup := func(t *testing.T) (*Logout, string, *sys.FakeClock) {
		run, dir := logoutFakes(t)
		os.WriteFile(filepath.Join(dir, "name"), []byte("drydock.test.wsl-claude-"+id), 0o600)
		clock := sys.NewFakeClock(time.Date(2026, 12, 15, 0, 0, 0, 0, time.UTC))
		return &Logout{Containers: &container.Manager{Run: run, LabelPrefix: "drydock.test.wsl", ClaudeUID: 998, ClaudeGID: 997},
			Image: fixedImage{logoutImage}, Clock: clock,
			Spec: func(ctx context.Context, id string) (container.SessionSpec, error) {
				return container.SessionSpec{WorkspaceID: id, Folder: "/srv/drydock/ws/" + id + "/alpha"}, nil
			}}, dir, clock
	}
	word := func(err error) string {
		var o provision.Outcome
		if !errors.As(err, &o) {
			return "not an Outcome: " + err.Error()
		}
		return o.Word
	}
	ctx := context.Background()

	// In the container.
	l, dir, _ := setup(t)
	if w := word(l.Run(ctx, id, true)); w != "ok" {
		t.Errorf("in the container: %s", w)
	}
	if c := read(filepath.Join(dir, "calls")); !strings.Contains(c, "--id-label drydock.test.wsl.workspace="+id+" -- claude auth logout") || strings.Contains(c, "docker run") {
		t.Errorf("calls %q", c)
	}
	os.WriteFile(filepath.Join(dir, "dc-exit"), []byte("1"), 0o600)
	if w := word(l.Run(ctx, id, true)); w != "failed" {
		t.Errorf("a failed exec: %s", w)
	}

	// The helper.
	l, dir, _ = setup(t)
	if w := word(l.Run(ctx, id, false)); w != "none" {
		t.Errorf("no volume: %s", w)
	}
	os.WriteFile(filepath.Join(dir, "label"), []byte("true"), 0o600) // the shared volume's
	if w := word(l.Run(ctx, id, false)); w != "failed" || strings.Contains(read(filepath.Join(dir, "calls")), "docker run") {
		t.Errorf("a volume labelled as the shared one: %s, calls %q", w, read(filepath.Join(dir, "calls")))
	}
	os.WriteFile(filepath.Join(dir, "label"), []byte(id), 0o600)
	if w := word(l.Run(ctx, id, false)); w != "ok" {
		t.Errorf("control: the helper on the workspace's volume: %s", w)
	}
	if !strings.Contains(read(filepath.Join(dir, "calls")), "docker run --rm --init --label drydock.test.wsl.logout="+id) {
		t.Errorf("calls %q", read(filepath.Join(dir, "calls")))
	}
	os.WriteFile(filepath.Join(dir, "run-exit"), []byte("1"), 0o600)
	if w := word(l.Run(ctx, id, false)); w != "failed" {
		t.Errorf("a helper that exited 1: %s", w)
	}

	// Timed out, on the injected clock; and cut off by the delete.
	l, dir, clock := setup(t)
	os.WriteFile(filepath.Join(dir, "dc-hang"), nil, 0o600)
	done := make(chan error, 1)
	go func() { done <- l.Run(ctx, id, true) }()
	waitFor(t, "the bound to be armed", func() bool { return clock.WaitingFor(LogoutTimeout) > 0 })
	clock.Advance(LogoutTimeout)
	if w := word(<-done); w != "timed_out" {
		t.Errorf("a hung logout: %s", w)
	}
	cctx, cancel := context.WithCancel(ctx)
	go func() { done <- l.Run(cctx, id, true) }()
	waitFor(t, "the second bound", func() bool { return clock.WaitingFor(LogoutTimeout) > 0 })
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Errorf("a cut-off delete: %v; want its context's error", err)
	}
}
