package wsclaude

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/container"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/terminal"
	"github.com/krelinga/drydock/internal/workspace"
)

// fakeDevcontainer records each invocation's argv, one call per line, and
// stays up when it runs tmux new-session (a sign-in in progress).
func fakeDevcontainer(t *testing.T) (subproc.Exec, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\ncase \" $* \" in *\" new-session \"*) exec sleep 30 ;; esac\nexit 0\n"
	p := filepath.Join(dir, "devcontainer")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return subproc.Exec{Resolver: subproc.FixedResolver{"devcontainer": p}, WaitDelay: time.Second}, log
}

// calls is the log's complete lines. The shell creates the file at its `>>`
// before echo writes the line, so a file that exists may still be empty, and
// a fake killed in between never writes its line at all: a test waits for
// the line itself (waitCalls), never for the file (#282).
func calls(log string) []string {
	b, _ := os.ReadFile(log)
	s := string(b)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return strings.Split(s[:i], "\n")
	}
	return nil
}

// waitCalls waits until the log holds n complete lines.
func waitCalls(t *testing.T, log string, n int) {
	t.Helper()
	waitFor(t, fmt.Sprintf("devcontainer call %d", n), func() bool { return len(calls(log)) >= n })
}

// TestSignInLauncher: Sign in runs `tmux new-session -A -s signin claude` by
// devcontainer exec in the workspace's own container — its id-label, its
// folder, its remote env — and an end Drydock caused kills that tmux session,
// while one that ended by itself (an /exit) runs nothing more. A workspace
// that is not running, or none, is refused with Drydock's sentence before
// anything runs (the control is the running one, which starts).
func TestSignInLauncher(t *testing.T) {
	f := newFixture(t)
	running := f.workspace(t, 1, workspace.Running)
	stopped := f.workspace(t, 2, workspace.Stopped)
	run, log := fakeDevcontainer(t)
	l := &SignInLauncher{Workspaces: f.ws,
		Containers: &container.Manager{Run: run, LabelPrefix: "drydock.test.wsc"},
		Spec: func(ctx context.Context, id string) (container.SessionSpec, error) {
			return container.SessionSpec{WorkspaceID: id, Folder: "/srv/drydock/ws/" + id + "/r",
				RemoteEnv: map[string]string{"DRYDOCK_WORKSPACE": id}}, nil
		}}
	ctx := context.Background()

	for _, c := range []struct{ ws, says string }{
		{"", "per workspace"},
		{stopped, "is not running"},
		{"01JABCDEFGHJKMNPQRSTVWXYZ0", "The workspace is gone."},
	} {
		_, err := l.Launch(ctx, "t-refused", c.ws, 80, 24)
		var s terminal.Sentencer
		if !errors.As(err, &s) || !strings.Contains(s.Sentence(), c.says) {
			t.Errorf("workspace %q: %v; want a sentence saying %q", c.ws, err, c.says)
		}
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("a refused launch ran devcontainer: %v", calls(log))
	}

	p, err := l.Launch(ctx, "t1", running, 80, 24)
	if err != nil {
		t.Fatalf("control: %v", err)
	}
	waitCalls(t, log, 1)
	got := calls(log)[0]
	for _, want := range []string{"exec --workspace-folder /srv/drydock/ws/" + running + "/r",
		"--id-label drydock.test.wsc.workspace=" + running, "--remote-env DRYDOCK_WORKSPACE=" + running,
		"-- sh -c " + tmuxClientScript + " tmux new-session -A -d -s signin claude ; set-option -t =signin: status off ; attach-session -t =signin"} {
		if !strings.Contains(got, want) {
			t.Errorf("argv %q lacks %q", got, want)
		}
	}
	if !strings.HasSuffix(got, "-- sh -c "+tmuxClientScript+" tmux new-session -A -d -s signin claude ; set-option -t =signin: status off ; attach-session -t =signin") {
		t.Errorf("argv %q does not end with the sign-in", got)
	}
	kill(t, p)

	// Ended by itself: nothing more runs.
	if err := l.Remove(ctx, "t1", false); err != nil {
		t.Fatal(err)
	}
	if n := len(calls(log)); n != 1 {
		t.Errorf("an /exit's end ran %v", calls(log))
	}
	// Ended by Drydock: the tmux session is killed in the same container.
	p2, err := l.Launch(ctx, "t2", running, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer kill(t, p2)
	waitCalls(t, log, 2)
	if err := l.Remove(ctx, "t2", true); err != nil {
		t.Fatal(err)
	}
	cs := calls(log)
	if len(cs) != 3 || !strings.HasSuffix(cs[2], "-- tmux kill-session -t signin") ||
		!strings.Contains(cs[2], "--id-label drydock.test.wsc.workspace="+running) {
		t.Errorf("End ran %v", cs)
	}
	if err := l.Remove(ctx, "t2", true); err != nil || len(calls(log)) != 3 {
		t.Errorf("a second Remove: %v, %v", err, calls(log))
	}
}

// kill ends a launched process, as the relay does before Remove.
func kill(t *testing.T, p *terminal.Proc) {
	t.Helper()
	if proc, err := os.FindProcess(p.Pid()); err == nil {
		proc.Kill()
	}
	<-p.Exited()
}
