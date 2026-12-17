package container_test

import (
	"context"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/workspace"
)

// devcontainerInit is PID 1 as the devcontainer CLI runs it in a container
// whose image has no entrypoint of its own: exit 0 on SIGTERM, otherwise
// wait for ever. Here it also starts $0, the stand-in session, as its child —
// not PID 1, as the real session is not.
const devcontainerInit = `trap "exit 0" 15
sh -c "$0" &
while sleep 1 & wait $!; do :; done`

// standInPidFile is where the stand-in session writes its pid.
const standInPidFile = "/tmp/standin.pid"

// standIn is a stand-in session: its pid in standInPidFile, and a TERM
// handler that says so on the container's log, as a real session's wind-down
// (the wrapper's, then claude's own) would happen in its own.
const standIn = `echo $$ > ` + standInPidFile + `; exec sh -c 'trap "echo got-TERM; exit 0" TERM; while :; do sleep 0.1; done'`

// TestUnpauseLetsTheSessionHaveItsSIGTERM: against real Docker, a paused
// workspace container refuses `docker exec` — the only way Drydock reaches
// the session (container.EndSession) — and one container.Unpause has
// unpaused takes the session's SIGTERM by exec, the stand-in's TERM handler
// running, which is why a workspace stop, rebuild or delete unpauses first
// (internal/provision). The control is the same paused container ended as it
// was before, by `docker stop` alone: Docker thaws the container to deliver
// its SIGTERM to PID 1 (measured, Docker 29.8.2: the stop is quick, exit 0),
// PID 1 exits, and the session is SIGKILLed with the rest of the container —
// its TERM handler never runs. Unpause of a workspace with nothing paused
// unpauses nothing and is no error.
func TestUnpauseLetsTheSessionHaveItsSIGTERM(t *testing.T) {
	needDocker(t)
	ctx := context.Background()
	p := prefix(t)
	m := manager(p)
	start := func() (string, string) {
		ws, err := workspace.NewID(time.Now(), sys.CryptoRandom{})
		if err != nil {
			t.Fatal(err)
		}
		id := labelled(t, p, ws, "sh", "-c", devcontainerInit, standIn)
		deadline := time.Now().Add(20 * time.Second)
		for {
			if exec.Command("docker", "exec", id, "sh", "-c", `kill -0 "$(cat `+standInPidFile+`)"`).Run() == nil {
				return ws, id
			}
			if time.Now().After(deadline) {
				t.Fatal("the stand-in session never came up")
			}
			time.Sleep(200 * time.Millisecond)
		}
	}

	ws, id := start()
	if ids, err := m.Paused(ctx, ws); len(ids) != 0 || err != nil {
		t.Errorf("control: a running workspace's paused containers: %v, %v; want none and no error", ids, err)
	}
	docker(t, "pause", id)
	t.Cleanup(func() { exec.Command("docker", "unpause", id).Run() })
	if out, err := exec.Command("docker", "exec", id, "true").CombinedOutput(); err == nil {
		t.Errorf("docker exec into a paused container succeeded: %s", out)
	}
	unpause := func() []string {
		t.Helper()
		ids, err := m.Paused(ctx, ws)
		if err == nil {
			err = m.Unpause(ctx, ids)
		}
		if len(ids) != 1 || err != nil {
			t.Fatalf("unpausing the paused workspace: %v, %v", ids, err)
		}
		if st := docker(t, "inspect", "-f", "{{.State.Status}}", id); st != "running" {
			t.Fatalf("after Unpause the container is %q", st)
		}
		return ids
	}
	ids := unpause()
	// An action that stops short pauses it again; the session is untouched.
	if n, err := m.Repause(ctx, ws, ids); n != 1 || err != nil {
		t.Fatalf("Repause: %d, %v", n, err)
	}
	if st := docker(t, "inspect", "-f", "{{.State.Status}}", id); st != "paused" {
		t.Fatalf("after Repause the container is %q", st)
	}
	unpause()
	if out, err := exec.Command("docker", "exec", id, "sh", "-c", `kill -TERM "$(cat `+standInPidFile+`)"`).CombinedOutput(); err != nil {
		t.Fatalf("SIGTERM by exec after unpausing: %v: %s", err, out)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(docker(t, "logs", id), "got-TERM") {
		if time.Now().After(deadline) {
			t.Fatal("the session's TERM handler did not run after the unpause")
		}
		time.Sleep(100 * time.Millisecond)
	}

	// The control: paused, and ended by docker stop alone.
	_, id2 := start()
	docker(t, "pause", id2)
	t.Cleanup(func() { exec.Command("docker", "unpause", id2).Run() })
	began := time.Now()
	docker(t, "stop", "-t", "5", id2)
	took := time.Since(began)
	st := docker(t, "inspect", "-f", "{{.State.Status}} {{.State.ExitCode}}", id2)
	t.Logf("docker stop of the paused container took %v and left it %q", took, st)
	if st != "exited 0" {
		t.Errorf("control: a paused container after docker stop is %q, want exited 0 (PID 1 had its SIGTERM)", st)
	}
	if logs := docker(t, "logs", id2); strings.Contains(logs, "got-TERM") {
		t.Errorf("control: the session's TERM handler ran without an unpause; logs %q", logs)
	}
}
