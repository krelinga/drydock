package feature

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// remoteControlKillers are CLAUDE.md's five variables that silently disable
// Remote Control, each set as a server environment might carry it.
var remoteControlKillers = []string{
	"ANTHROPIC_BASE_URL=https://gateway.example.com", "DISABLE_TELEMETRY=1", "DO_NOT_TRACK=1",
	"CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "DISABLE_GROWTHBOOK=1",
}

func killerNames() []string {
	var n []string
	for _, kv := range remoteControlKillers {
		k, _, _ := strings.Cut(kv, "=")
		n = append(n, k)
	}
	return n
}

// TestSessionDropsTheRemoteControlKillers: a tmux server whose environment
// carries the five variables — one a VS Code terminal's `drydock signin`
// started, say — starts the session as Drydock does, with the stand-in as
// claude directly (not through the shim, which unsets them too), and claude
// sees none of them. The control is a harmless variable from the same
// server environment, which reaches claude.
func TestSessionDropsTheRemoteControlKillers(t *testing.T) {
	tmux := need(t, "tmux", "DRYDOCK_REQUIRE_TMUX")
	root := t.TempDir()
	bin := wrapperBin(t, root, false)
	folder, stateDir, standinDir := filepath.Join(root, "ws"), filepath.Join(root, "session"), filepath.Join(root, "standin")
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(root, "tmux.sock")
	env := append([]string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + root, "CLAUDE_CONFIG_DIR=" + filepath.Join(root, "cfg"),
		"TERM=xterm", "DRYDOCK_SESSION_DIR=" + stateDir, "STANDIN_DIR=" + standinDir, "STANDIN_PLAN=60:0",
		"DDTEST_HARMLESS=passes"}, remoteControlKillers...)
	tm := func(args ...string) (string, error) {
		cmd := exec.Command(tmux, append([]string{"-S", sock}, args...)...)
		cmd.Env = env
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	t.Cleanup(func() { tm("kill-server") })
	if out, err := tm("new-session", "-d", "-s", "drydock", "-c", folder, "--",
		abs(t, filepath.Join(src, "per-workspace", "drydock-session")), testUUID, "the name"); err != nil {
		t.Fatalf("tmux new-session: %v\n%s", err, out)
	}
	until(t, "claude running", func() bool { return read(filepath.Join(standinDir, "pid.1")) != "" },
		func() string { o, _ := tm("capture-pane", "-p", "-t", "drydock"); return o })
	got := environ(t, read(filepath.Join(standinDir, "pid.1")))
	if got["DDTEST_HARMLESS"] != "passes" {
		t.Fatalf("control: the server's harmless variable did not reach claude: %v", got)
	}
	for _, k := range killerNames() {
		if v, ok := got[k]; ok {
			t.Errorf("claude runs with %s=%q", k, v)
		}
	}
	if out, _ := tm("show-environment", "-g"); !strings.Contains(out, "DISABLE_GROWTHBOOK=1") {
		t.Errorf("control: the tmux server's environment lacks the variables:\n%s", out)
	}
}
