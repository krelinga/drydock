package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/krelinga/drydock/internal/config"
	"github.com/krelinga/drydock/internal/store"
)

// claudeMode prints the recorded Claude Code mode, or changes it. The change
// is the per-workspace-claude design's switch (*Operations*): a clean slate
// in either direction, so it is refused while any workspace exists, and it
// holds the instance lock, so it is refused while Drydock runs. Nothing is
// carried over: the shared volume is left for the operator to remove by hand
// (decision 8).
func claudeMode(args []string, stdout, stderr io.Writer) int {
	dbPath := config.Default().DatabasePath
	fs := flag.NewFlagSet("claude-mode", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&dbPath, "db", dbPath, "SQLite database path")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: drydock claude-mode [--db path] [shared|per-workspace]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 1 {
		fs.Usage()
		return 2
	}
	var want config.ClaudeMode
	if fs.NArg() == 1 {
		m, err := config.ParseClaudeMode(fs.Arg(0))
		if err != nil {
			fmt.Fprintf(stderr, "drydock claude-mode: %v\n", err)
			return 2
		}
		want = m
	}

	// Never a new database: store.Open would create, migrate and lock one,
	// root's when run under sudo, where Drydock's own must be. A mode for
	// a database no server has started on is the first serve's flag.
	// Both forms: a mistyped --db must never become a new, empty database
	// that answers "no mode recorded".
	if st, err := os.Stat(dbPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(stderr, "drydock claude-mode: there is no database at %s: give Drydock's own with --db, or, before the first start, pass --claude-mode to drydock serve instead\n", dbPath)
		} else {
			fmt.Fprintf(stderr, "drydock claude-mode: %v\n", err)
		}
		return 1
	} else if !st.Mode().IsRegular() {
		fmt.Fprintf(stderr, "drydock claude-mode: %s is not a database file: give Drydock's own with --db\n", dbPath)
		return 1
	}

	ctx := context.Background()
	if want == "" {
		return printClaudeMode(ctx, dbPath, stdout, stderr)
	}
	// With the instance lock: a running server keeps the mode it booted in.
	db, err := store.Open(ctx, dbPath)
	if errors.Is(err, store.ErrLocked) {
		fmt.Fprintln(stderr, "drydock claude-mode: Drydock is running against this database; stop it first (systemctl stop drydock)")
		return 1
	}
	if err != nil {
		fmt.Fprintf(stderr, "drydock claude-mode: %v\n", err)
		return 1
	}
	defer db.Close()
	have, err := db.ClaudeMode(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "drydock claude-mode: %v\n", err)
		return 1
	}
	changed, err := db.SetClaudeMode(ctx, string(want))
	var we *store.WorkspacesExistError
	switch {
	case errors.As(err, &we):
		fmt.Fprintf(stderr, "drydock claude-mode: %d workspace(s) exist. Switching the Claude Code mode is a clean slate: push your work, delete every workspace in Drydock's UI, then run this again.\n", we.Count)
		return 1
	case err != nil:
		fmt.Fprintf(stderr, "drydock claude-mode: %v\n", err)
		return 1
	case have == "":
		fmt.Fprintf(stdout, "No mode is recorded yet: the first drydock serve records its --claude-mode, so start it with --claude-mode %s.\n", want)
	case !changed:
		fmt.Fprintf(stdout, "The Claude Code mode is already %s.\n", want)
	default:
		fmt.Fprintf(stdout, "The Claude Code mode is now %s. Start Drydock with --claude-mode %s.\n", want, want)
	}
	return 0
}

// printClaudeMode prints the recorded mode, the one word alone on stdout, so
// the installer can ask it (deploy/install.sh): read-only, so it answers
// beside a running server and never migrates a database an older server
// still owns. With nothing recorded, stdout is empty and the sentence goes
// to stderr. Anything it cannot read is an error, never a mode.
func printClaudeMode(ctx context.Context, dbPath string, stdout, stderr io.Writer) int {
	db, err := store.OpenReadOnly(ctx, dbPath)
	if err != nil {
		fmt.Fprintf(stderr, "drydock claude-mode: %v\n", err)
		return 1
	}
	defer db.Close()
	have, err := db.RecordedClaudeMode(ctx)
	if err != nil {
		fmt.Fprintf(stderr, "drydock claude-mode: %v\n", err)
		return 1
	}
	if have == "" {
		fmt.Fprintln(stderr, "No mode is recorded yet: the first drydock serve records its --claude-mode.")
		return 0
	}
	fmt.Fprintln(stdout, have)
	return 0
}
