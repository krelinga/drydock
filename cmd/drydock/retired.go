package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/krelinga/drydock/internal/store"
)

// retiredSharedMode is what any argument to `drydock claude-mode` is refused
// with: the switch is v0.26.1's (store.LastSharedRelease), which knows the
// database's schema.
func retiredSharedMode(dbPath string) string {
	return fmt.Sprintf("The shared Claude Code mode was retired after %[1]s; switch on %[1]s (`drydock claude-mode --db %[2]s per-workspace`, then %[1]s's installer again from its versioned URL with `--claude-mode per-workspace`), then upgrade.", store.LastSharedRelease, dbPath)
}

// checkClaudeModeBoundary is serve's refusal of a database that recorded the
// shared mode, after its flags are parsed and before store.Open migrates or
// locks anything (store.Open's migration refuses the same database, with the
// same sentence, as a belt for every other caller). The database is read
// read-only (store.OpenReadOnly), so the check never migrates, locks or
// creates a file. No file at all is a fresh database; any other error
// stat-ing it refuses, since a file serve cannot see is not one that recorded
// nothing. A database from before migration 10 with an instance row reads as
// shared (store.RecordedClaudeMode), and is refused too.
func checkClaudeModeBoundary(ctx context.Context, dbPath string) error {
	if _, err := os.Stat(dbPath); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("could not read the Claude Code mode %s recorded: %w", dbPath, err)
	}
	db, err := store.OpenReadOnly(ctx, dbPath)
	if err != nil {
		return fmt.Errorf("could not read the Claude Code mode %s recorded: %w", dbPath, err)
	}
	defer db.Close()
	mode, err := db.RecordedClaudeMode(ctx)
	if err != nil {
		return fmt.Errorf("could not read the Claude Code mode %s recorded: %w", dbPath, err)
	}
	if mode == "shared" {
		return &store.SharedModeError{Path: dbPath}
	}
	return nil
}
