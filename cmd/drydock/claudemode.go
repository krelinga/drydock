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

// claudeMode prints the recorded Claude Code mode, and nothing else. The
// setter the switch between modes used (per-workspace-claude design,
// *Operations*) is retired with the shared mode: an argument is refused,
// naming v0.26.1 (store.LastSharedRelease), whose setter still runs and knows the
// database's schema. The print may say shared: the installer asks it to
// refuse such a database before it replaces anything.
func claudeMode(args []string, stdout, stderr io.Writer) int {
	dbPath := config.Default().DatabasePath
	fs := flag.NewFlagSet("claude-mode", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&dbPath, "db", dbPath, "SQLite database path")
	fs.Usage = func() {
		fmt.Fprintln(stderr, "usage: drydock claude-mode [--db path]")
		fs.PrintDefaults()
	}
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(stderr, "drydock claude-mode: %s\n", retiredSharedMode(dbPath))
		return 2
	}

	// Never a new database: a mistyped --db must never answer "no mode
	// recorded" (or leave a file, root's under sudo, where Drydock's own
	// must be).
	if st, err := os.Stat(dbPath); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(stderr, "drydock claude-mode: there is no database at %s: give Drydock's own with --db\n", dbPath)
		} else {
			fmt.Fprintf(stderr, "drydock claude-mode: %v\n", err)
		}
		return 1
	} else if !st.Mode().IsRegular() {
		fmt.Fprintf(stderr, "drydock claude-mode: %s is not a database file: give Drydock's own with --db\n", dbPath)
		return 1
	}
	return printClaudeMode(context.Background(), dbPath, stdout, stderr)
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
		fmt.Fprintln(stderr, "No mode is recorded yet: the first drydock serve records per-workspace.")
		return 0
	}
	fmt.Fprintln(stdout, have)
	return 0
}
