package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/store"
)

// TestClaudeModeCommand: claude-mode prints the recorded mode and changes it,
// and refuses the change while Drydock runs (the instance lock) and while any
// workspace exists. Each refusal is followed by its control: the same change
// going through once the server has stopped and the workspace is gone.
func TestClaudeModeCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drydock.db")
	ctx := context.Background()
	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		rc := claudeMode(append([]string{"--db", path}, args...), &out, &errOut)
		return rc, out.String(), errOut.String()
	}

	// No database at the path: refused, printing or setting, and nothing is
	// created there — no database, no lock file.
	for _, args := range [][]string{nil, {"shared"}, {"per-workspace"}} {
		if rc, out, errOut := run(args...); rc != 1 || out != "" || !strings.Contains(errOut, "there is no database at "+path) {
			t.Errorf("claude-mode %v with no database = %d %q %q, want a refusal", args, rc, out, errOut)
		}
	}
	if left, _ := filepath.Glob(path + "*"); len(left) != 0 {
		t.Fatalf("a refused claude-mode left %v", left)
	}
	// A path that is not a file (a directory typed for the database) is
	// refused too, by both forms, and nothing is made inside it.
	dir := t.TempDir()
	for _, args := range [][]string{nil, {"per-workspace"}} {
		var out, errOut bytes.Buffer
		if rc := claudeMode(append([]string{"--db", dir}, args...), &out, &errOut); rc != 1 || !strings.Contains(errOut.String(), "is not a database file") {
			t.Errorf("claude-mode %v on a directory = %d %q, want a refusal", args, rc, errOut.String())
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*")); len(left) != 0 {
		t.Fatalf("a refused claude-mode left %v", left)
	}
	// Control: a database that exists, never started on, is read.
	fresh, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	fresh.Close()
	if rc, out, errOut := run(); rc != 0 || out != "" || !strings.Contains(errOut, "No mode is recorded yet") {
		t.Fatalf("before the first boot = %d %q %q; want nothing on stdout", rc, out, errOut)
	}
	if rc, _, _ := run("sideways"); rc != 2 {
		t.Errorf("a mode that is neither = %d, want 2", rc)
	}

	running, err := store.Open(ctx, path) // stands in for a live `drydock serve`
	if err != nil {
		t.Fatal(err)
	}
	if err := running.ClaimInstance(ctx, "drydock", "shared", time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := running.ExecContext(ctx, `INSERT INTO repository (id, installation_id, full_name, default_branch) VALUES (1, 1, 'o/r', 'main')`); err != nil {
		t.Fatal(err)
	}
	if _, err := running.ExecContext(ctx, `INSERT INTO workspace (id, repository_id, host_path, branch, state)
		VALUES ('01J0000000000000000000000A', 1, '/x', 'main', 'stopped')`); err != nil {
		t.Fatal(err)
	}
	if rc, _, errOut := run("per-workspace"); rc != 1 || !strings.Contains(errOut, "stop it first") {
		t.Errorf("while serving = %d %q, want a refusal naming the running server", rc, errOut)
	}
	// The read is the installer's question, asked beside a running server.
	if rc, out, errOut := run(); rc != 0 || out != "shared\n" {
		t.Errorf("print while serving = %d %q %q, want shared", rc, out, errOut)
	}
	running.Close()

	if rc, out, _ := run(); rc != 0 || strings.TrimSpace(out) != "shared" {
		t.Errorf("print = %d %q, want shared", rc, out)
	}
	if rc, _, errOut := run("per-workspace"); rc != 1 || !strings.Contains(errOut, "1 workspace(s) exist") {
		t.Errorf("with a workspace = %d %q, want a refusal", rc, errOut)
	}
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.ExecContext(ctx, `DELETE FROM workspace`); err != nil {
		t.Fatal(err)
	}
	db.Close()
	if rc, out, errOut := run("per-workspace"); rc != 0 || !strings.Contains(out, "--claude-mode per-workspace") {
		t.Fatalf("control: with none = %d %q %q", rc, out, errOut)
	}
	if rc, out, _ := run(); rc != 0 || strings.TrimSpace(out) != "per-workspace" {
		t.Errorf("print after the change = %d %q", rc, out)
	}
	if rc, out, _ := run("per-workspace"); rc != 0 || !strings.Contains(out, "already per-workspace") {
		t.Errorf("the same mode again = %d %q", rc, out)
	}
}
