package main

import (
	"bytes"
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/config"
	"github.com/krelinga/drydock/internal/store"
)

// TestClaudeModeCommand: claude-mode only reads. It prints the recorded mode
// — shared included, which the installer must be able to read to refuse it —
// and refuses any argument, the retired setter, naming v0.26.1. Each refusal
// has its control in the same function: the read going through on the same
// database, which the refusal left as it was.
func TestClaudeModeCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "drydock.db")
	ctx := context.Background()
	run := func(args ...string) (int, string, string) {
		var out, errOut bytes.Buffer
		rc := claudeMode(append([]string{"--db", path}, args...), &out, &errOut)
		return rc, out.String(), errOut.String()
	}

	// No database at the path: the read is refused, and nothing is created
	// there — no database, no lock file.
	if rc, out, errOut := run(); rc != 1 || out != "" || !strings.Contains(errOut, "there is no database at "+path) {
		t.Errorf("claude-mode with no database = %d %q %q, want a refusal", rc, out, errOut)
	}
	// An argument is refused before anything is looked at, database or not.
	for _, args := range [][]string{{"shared"}, {"per-workspace"}, {"sideways"}} {
		if rc, out, errOut := run(args...); rc != 2 || out != "" || !strings.Contains(errOut, "retired after v0.26.1") ||
			!strings.Contains(errOut, "drydock claude-mode --db "+path+" per-workspace") {
			t.Errorf("claude-mode %v = %d %q %q, want the retired setter's refusal", args, rc, out, errOut)
		}
	}
	if left, _ := filepath.Glob(path + "*"); len(left) != 0 {
		t.Fatalf("a refused claude-mode left %v", left)
	}
	// A path that is not a file (a directory typed for the database) is
	// refused, and nothing is made inside it.
	dir := t.TempDir()
	var out, errOut bytes.Buffer
	if rc := claudeMode([]string{"--db", dir}, &out, &errOut); rc != 1 || !strings.Contains(errOut.String(), "is not a database file") {
		t.Errorf("claude-mode on a directory = %d %q, want a refusal", rc, errOut.String())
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

	// A database v0.26.1 left recording shared, beside a running server
	// holding the lock: read as shared (the installer's question).
	running, err := store.Open(ctx, path) // stands in for a live `drydock serve`
	if err != nil {
		t.Fatal(err)
	}
	if err := running.ClaimInstance(ctx, "drydock", "shared", time.Now()); err != nil {
		t.Fatal(err)
	}
	if rc, out, errOut := run(); rc != 0 || out != "shared\n" {
		t.Errorf("print while serving = %d %q %q, want shared", rc, out, errOut)
	}
	running.Close()
	// The setter is refused on it, and the mode it recorded stays.
	if rc, _, errOut := run("per-workspace"); rc != 2 || !strings.Contains(errOut, "retired after v0.26.1") {
		t.Errorf("the setter on a shared database = %d %q, want a refusal", rc, errOut)
	}
	if rc, out, _ := run(); rc != 0 || out != "shared\n" {
		t.Errorf("print after the refused setter = %d %q, want shared still", rc, out)
	}
}

// TestServeRefusesTheSharedMode: serve's boundary, after its flags and
// before store.Open, refuses --claude-mode shared and a database that
// recorded shared — v0.26.1's, or one from before migration 10 with an
// instance row — without touching the file. Its controls, in the same
// function: no file (fresh), a fresh database, one recording per-workspace
// and one from before migration 10 with no instance row all pass.
func TestServeRefusesTheSharedMode(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	check := func(path string, mode config.ClaudeMode) error {
		cfg := config.Default()
		cfg.DatabasePath = path
		cfg.ClaudeMode = mode
		return checkClaudeModeBoundary(ctx, cfg)
	}
	claimed := func(name, mode string) string {
		p := filepath.Join(dir, name)
		db, err := store.Open(ctx, p)
		if err != nil {
			t.Fatal(err)
		}
		if mode != "" {
			if err := db.ClaimInstance(ctx, "drydock", mode, time.Now()); err != nil {
				t.Fatal(err)
			}
		}
		db.Close()
		return p
	}
	old := func(name string, stmts ...string) string {
		p := filepath.Join(dir, name)
		raw, err := sql.Open("sqlite", "file:"+p)
		if err != nil {
			t.Fatal(err)
		}
		defer raw.Close()
		for _, s := range append([]string{`CREATE TABLE instance (id INTEGER PRIMARY KEY)`}, stmts...) {
			if _, err := raw.ExecContext(ctx, s); err != nil {
				t.Fatal(err)
			}
		}
		return p
	}

	missing := filepath.Join(dir, "none.db")
	for _, c := range []struct {
		name string
		path string
		mode config.ClaudeMode
		want string // "" passes
	}{
		{"no file: fresh", missing, config.ClaudePerWorkspace, ""},
		{"a fresh database", claimed("fresh.db", ""), config.ClaudePerWorkspace, ""},
		{"recorded per-workspace", claimed("pw.db", "per-workspace"), config.ClaudePerWorkspace, ""},
		{"before migration 10, no instance row", old("old-empty.db"), config.ClaudePerWorkspace, ""},
		{"--claude-mode shared, no file", missing, config.ClaudeShared, "retired after v0.26.1"},
		{"--claude-mode shared, per-workspace database", filepath.Join(dir, "pw.db"), config.ClaudeShared, "retired after v0.26.1"},
		{"recorded shared", claimed("shared.db", "shared"), config.ClaudePerWorkspace, "This database records the shared Claude Code mode"},
		{"before migration 10, an instance row", old("old-row.db", `INSERT INTO instance (id) VALUES (1)`), config.ClaudePerWorkspace, "This database records the shared Claude Code mode"},
	} {
		var before []byte
		if _, err := os.Stat(c.path); err == nil {
			if before, err = os.ReadFile(c.path); err != nil {
				t.Fatal(err)
			}
		}
		err := check(c.path, c.mode)
		switch {
		case c.want == "" && err != nil:
			t.Errorf("%s: refused: %v", c.name, err)
		case c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)):
			t.Errorf("%s: = %v, want a refusal saying %q", c.name, err, c.want)
		case c.want != "" && !strings.Contains(err.Error(), "--db "+c.path+" per-workspace"):
			t.Errorf("%s: the refusal does not name the database: %v", c.name, err)
		}
		// Never a file made or changed by the check.
		after, err := os.ReadFile(c.path)
		if before == nil {
			if err == nil {
				t.Errorf("%s: the check created %s", c.name, c.path)
			}
		} else if !bytes.Equal(before, after) {
			t.Errorf("%s: the check changed the database", c.name)
		}
	}
	if left, _ := filepath.Glob(missing + "*"); len(left) != 0 {
		t.Errorf("the check on no file left %v", left)
	}

	// A path that cannot be stat-ed for any reason but absence refuses,
	// never reads as fresh.
	notDir := filepath.Join(dir, "file")
	if err := os.WriteFile(notDir, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := check(filepath.Join(notDir, "drydock.db"), config.ClaudePerWorkspace); err == nil ||
		!strings.Contains(err.Error(), "could not read the Claude Code mode") {
		t.Errorf("an unstat-able path = %v, want a refusal", err)
	}
}

// TestServeRefusesBeforeOpening: the boundary runs inside serve, after the
// flags and before store.Open — a refused database is left as it was, with
// no lock file or migration — and the default is per-workspace.
func TestServeRefusesBeforeOpening(t *testing.T) {
	if config.Default().ClaudeMode != config.ClaudePerWorkspace {
		t.Fatalf("config.Default().ClaudeMode = %q, want per-workspace", config.Default().ClaudeMode)
	}
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "drydock.db")
	db, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.ClaimInstance(ctx, "drydock", "shared", time.Now()); err != nil {
		t.Fatal(err)
	}
	db.Close()
	run := func(args ...string) (int, string) {
		var errOut bytes.Buffer
		rc := serve(args, &errOut)
		return rc, errOut.String()
	}
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if rc, errOut := run("--db", path); rc != 1 || !strings.Contains(errOut, "This database records the shared Claude Code mode") {
		t.Errorf("serve on a shared database = %d %q, want the refusal", rc, errOut)
	}
	if rc, errOut := run("--db", filepath.Join(dir, "other.db"), "--claude-mode", "shared"); rc != 1 || !strings.Contains(errOut, "retired after v0.26.1") {
		t.Errorf("serve --claude-mode shared = %d %q, want the refusal", rc, errOut)
	}
	// The read-only check leaves the database's bytes as they were and
	// creates no database where there was none. (Reading a cleanly closed
	// WAL database makes SQLite create its -shm and an empty -wal, as
	// count-secrets' read does; those are not the database.)
	if after, _ := os.ReadFile(path); !bytes.Equal(before, after) {
		t.Error("a refused serve changed the database")
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "other.db*")); len(left) != 0 {
		t.Errorf("a refused serve left %v", left)
	}
	// Control: --claude-mode per-workspace with no database passes the
	// boundary and is stopped by the next check, the config's (no
	// --ui-origin), before anything is opened.
	if rc, errOut := run("--db", filepath.Join(dir, "other.db"), "--claude-mode", "per-workspace"); rc != 1 ||
		!strings.Contains(errOut, "drydock serve: config:") || strings.Contains(errOut, "Claude Code mode") {
		t.Errorf("control: serve --claude-mode per-workspace = %d %q, want past the boundary to the config check", rc, errOut)
	}
	ro, err := store.OpenReadOnly(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	defer ro.Close()
	if m, err := ro.RecordedClaudeMode(ctx); err != nil || m != "shared" {
		t.Errorf("after the refusal the database says %q, %v", m, err)
	}
}
