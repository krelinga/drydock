package container

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// tmuxDocker is a docker for ObserveSession and EndSession on the host: ps
// lists one running container, and exec runs its `sh -c <script> sh <args>`
// here, with the session's state directory moved under the test's root and
// tmux on a server of the test's own (TMUX_TMPDIR), never the user's.
func tmuxDocker(t *testing.T, root string) map[string]string {
	t.Helper()
	return map[string]string{"docker": `export TMUX_TMPDIR='` + root + `/tmux'
case "$1" in
ps) echo 2d6aa4580d9140d295314c8214f67e4a4f4429cf53ac2324379b6d8ff595f7e3 ;;
exec)
  while [ "$1" != sh ]; do shift; done; shift; [ "$1" = -c ] && shift
  script=$(printf '%s' "$1" | sed 's#` + SessionStateDir + `#` + root + `/state#g'); shift
  exec sh -c "$script" "$@" ;;
*) exit 64 ;;
esac`}
}

// TestObserveAndEndTheSessionInTmux runs the observation and End scripts
// against a real tmux: the session found up with the wrapper's state and
// version read, then End sends the pane's process SIGTERM and the session is
// gone, and a second End finds none. Exact targets: a session merely named
// drydock-other is not the session (the control for "up").
func TestObserveAndEndTheSessionInTmux(t *testing.T) {
	tmux, err := exec.LookPath("tmux")
	if err != nil {
		if os.Getenv("DRYDOCK_REQUIRE_TMUX") != "" {
			t.Fatal("DRYDOCK_REQUIRE_TMUX is set and tmux is not installed")
		}
		t.Skip("tmux is not installed")
	}
	root := t.TempDir()
	os.MkdirAll(filepath.Join(root, "tmux"), 0o700)
	os.MkdirAll(filepath.Join(root, "state"), 0o700)
	run, _ := fakes(t, tmuxDocker(t, root))
	m := Manager{Run: run, LabelPrefix: "drydock.test.tm", ClaudeUID: 1000}
	ctx := context.Background()
	const id = "01JABCDEFGHJKMNPQRSTVWXYZ0"
	tm := func(args ...string) error {
		cmd := exec.Command(tmux, args...)
		cmd.Env = append(os.Environ(), "TMUX_TMPDIR="+filepath.Join(root, "tmux"))
		return cmd.Run()
	}
	t.Cleanup(func() { tm("kill-server") })

	if err := tm("new-session", "-d", "-s", "drydock-other", "sleep", "60"); err != nil {
		t.Fatal(err)
	}
	if o, err := m.ObserveSession(ctx, id); err != nil || o.Up {
		t.Fatalf("with only drydock-other: %+v, %v; want down", o, err)
	}
	if err := m.EndSession(ctx, id, 1); !errors.Is(err, ErrNoSession) {
		t.Errorf("End with no session: %v", err)
	}

	// The pane's process records the TERM End sends it, as the wrapper
	// forwards it to claude, and exits.
	marker := filepath.Join(root, "termed")
	if err := tm("new-session", "-d", "-s", "drydock", "--", "sh", "-c",
		`trap 'touch `+marker+`; exit 0' TERM; while :; do sleep 0.1; done`); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(root, "state", "state"), []byte("parked\n"), 0o600)
	os.WriteFile(filepath.Join(root, "state", "version"), []byte("2.1.400 (Claude Code)\nvolume 2.1.400 /home/u/.local/share/claude/versions/2.1.400\n"), 0o600)
	o, err := m.ObserveSession(ctx, id)
	if err != nil || !o.Up || o.State != "parked" || o.Version != "2.1.400 (Claude Code)" || !strings.HasPrefix(o.Which, "volume 2.1.400 ") {
		t.Fatalf("observed %+v, %v", o, err)
	}
	start := time.Now()
	if err := m.EndSession(ctx, id, 5); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(marker); err != nil {
		t.Errorf("the pane's process was not sent SIGTERM: %v", err)
	}
	if tm("has-session", "-t", "=drydock") == nil {
		t.Error("the session survived End")
	}
	if time.Since(start) > 4*time.Second {
		t.Errorf("End waited %v for a session that ended at once", time.Since(start))
	}
	if tm("has-session", "-t", "=drydock-other") != nil {
		t.Error("End took another session with it")
	}
	if o, err := m.ObserveSession(ctx, id); err != nil || o.Up {
		t.Errorf("after End: %+v, %v", o, err)
	}
	if err := m.EndSession(ctx, id, 99999); err == nil {
		t.Error("a wait out of range was accepted")
	}
}

// TestObserveSessionRefusesAnUnknownAnswer: the observation reads only the
// script's two words for tmux; anything else is an error, never "down".
// The control is the same fake answering down, which reads as down.
func TestObserveSessionRefusesAnUnknownAnswer(t *testing.T) {
	const id = "01JABCDEFGHJKMNPQRSTVWXYZ0"
	for answer, wantErr := range map[string]bool{"tmux=down": false, "tmux=up": false, "tmux=maybe": true, "tmux=": true, "state=running": true} {
		run, _ := fakes(t, map[string]string{"docker": `case "$1" in
ps) echo 2d6aa4580d9140d295314c8214f67e4a4f4429cf53ac2324379b6d8ff595f7e3 ;;
exec) echo '` + answer + `' ;;
esac`})
		m := Manager{Run: run, LabelPrefix: "drydock.test.tm", ClaudeUID: 1000}
		o, err := m.ObserveSession(context.Background(), id)
		if (err != nil) != wantErr {
			t.Errorf("%q: %+v, %v; want error %v", answer, o, err, wantErr)
		}
	}
}
