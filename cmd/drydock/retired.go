package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/krelinga/drydock/internal/config"
	"github.com/krelinga/drydock/internal/store"
)

// lastSharedRelease is the last release that runs the shared Claude Code
// mode, and so the one the switch out of it runs on (per-workspace-claude
// design, *Stage 3, as planned*): its `drydock claude-mode` setter and its
// installer's --claude-mode are the way out of a shared database. With
// releases suspended between the two (decision 2), no other release comes
// between it and the one that refuses.
const lastSharedRelease = "v0.26.1"

// retiredSharedMode is what serve's --claude-mode shared and any argument
// to `drydock claude-mode` are refused with: the switch is v0.26.1's, which
// knows the database's schema.
func retiredSharedMode(dbPath string) string {
	return fmt.Sprintf("The shared Claude Code mode was retired after %[1]s; switch on %[1]s (`drydock claude-mode --db %[2]s per-workspace`, then %[1]s's installer again from its versioned URL with `--claude-mode per-workspace`), then upgrade.", lastSharedRelease, dbPath)
}

// recordedSharedSentence is serve's refusal of a database that recorded the
// shared mode.
func recordedSharedSentence(dbPath string) string {
	return fmt.Sprintf("This database records the shared Claude Code mode, which this Drydock no longer runs. On %[1]s: push your work, delete every workspace, stop Drydock, run `drydock claude-mode --db %[2]s per-workspace`, run %[1]s's installer again from its versioned URL with `--claude-mode per-workspace`, then upgrade. See docs/deploy/first-deployment.md#upgrading-to-v0270.", lastSharedRelease, dbPath)
}

// checkClaudeModeBoundary is serve's refusal of the shared mode, after its
// flags are parsed and before store.Open migrates or locks anything: a
// --claude-mode shared, then a database that recorded shared. The database
// is read read-only (store.OpenReadOnly), so the check never migrates,
// locks or creates a file. No file at all is a fresh database; any other
// error stat-ing it refuses, since a file serve cannot see is not one that
// recorded nothing. A database from before migration 10 with an instance row
// reads as shared (store.RecordedClaudeMode), and is refused too.
func checkClaudeModeBoundary(ctx context.Context, cfg config.Config) error {
	if cfg.ClaudeMode == config.ClaudeShared {
		return errors.New("--claude-mode shared: " + retiredSharedMode(cfg.DatabasePath))
	}
	if _, err := os.Stat(cfg.DatabasePath); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return fmt.Errorf("could not read the Claude Code mode %s recorded: %w", cfg.DatabasePath, err)
	}
	db, err := store.OpenReadOnly(ctx, cfg.DatabasePath)
	if err != nil {
		return fmt.Errorf("could not read the Claude Code mode %s recorded: %w", cfg.DatabasePath, err)
	}
	defer db.Close()
	mode, err := db.RecordedClaudeMode(ctx)
	if err != nil {
		return fmt.Errorf("could not read the Claude Code mode %s recorded: %w", cfg.DatabasePath, err)
	}
	if mode == string(config.ClaudeShared) {
		return errors.New(recordedSharedSentence(cfg.DatabasePath))
	}
	return nil
}
