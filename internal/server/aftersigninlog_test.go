package server

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/krelinga/drydock/internal/provision"
	"github.com/krelinga/drydock/internal/workspace"
	"github.com/krelinga/drydock/internal/wsclaude"
)

// TestAfterSignInLogStaysQuietBesideTheSameStart: a second start after a
// Sign in refused beside the first (a web Sign in and the container's
// drydock signin ending together) writes no journal line, so the owner's
// journal check does not fail on it; the controls are another holder's
// in_progress and an unexpected error, which are logged. Mutation-checked:
// dropping the ErrSameStartInProgress case logs it.
func TestAfterSignInLogStaysQuietBesideTheSameStart(t *testing.T) {
	same := fmt.Errorf("%w: %w", workspace.ErrInProgress, provision.ErrSameStartInProgress)
	if line := afterSignInLog("W", same); line != "" {
		t.Errorf("beside the same start: %q", line)
	}
	if line := afterSignInLog("W", workspace.ErrInProgress); !strings.Contains(line, "another job held the workspace") {
		t.Errorf("control: another holder: %q", line)
	}
	if line := afterSignInLog("W", errors.New("boom")); !strings.Contains(line, "boom") {
		t.Errorf("control: an unexpected error: %q", line)
	}
	for _, quiet := range []error{nil, wsclaude.ErrSessionRunning, wsclaude.ErrRunChanged, provision.ErrNotRunning} {
		if line := afterSignInLog("W", quiet); line != "" {
			t.Errorf("%v: %q", quiet, line)
		}
	}
}
