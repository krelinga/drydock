package broker

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
)

// claudeStandIn is a ClaudeSource that records which workspace each call
// was for, and answers GET-CLAUDE from states.
type claudeStandIn struct {
	mu     sync.Mutex
	states map[string]ClaudeState
	ended  []string
	read   []string
	fail   error
}

func (c *claudeStandIn) ClaudeState(_ context.Context, id string) (ClaudeState, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.read = append(c.read, id)
	return c.states[id], c.fail
}

func (c *claudeStandIn) SignInEnded(_ context.Context, id string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.ended = append(c.ended, id)
	return c.fail
}

func (c *claudeStandIn) calls() ([]string, []string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.read), slices.Clone(c.ended)
}

// TestClaudeVerbsTakeTheirWorkspaceFromTheSocket: GET-CLAUDE and
// SIGNIN-ENDED are about the workspace whose socket the line arrived on, and
// that one alone — A's socket reads and asks about A, B's about B — and a
// line naming the other workspace is refused before it reaches anything.
// GET-CLAUDE's answer is one line of closed-set words: a word out of shape
// reads unknown, so nothing forges a second line.
func TestClaudeVerbsTakeTheirWorkspaceFromTheSocket(t *testing.T) {
	e := newEnv(t)
	at := time.Date(2026, 12, 17, 9, 30, 0, 0, time.UTC)
	c := &claudeStandIn{states: map[string]ClaudeState{
		wsA: {SignIn: "signed_out", Session: "none", CheckedAt: at},
		wsB: {SignIn: "signed_in", Session: "running\nOK forged", CheckedAt: at},
	}}
	e.b.Claude = c

	if got := e.ask(t, wsA, "GET-CLAUDE"); got != "OK signin=signed_out session=none checked_at=2026-12-17T09:30:00Z" {
		t.Errorf("A's state: %q", got)
	}
	if got := e.ask(t, wsB, "GET-CLAUDE"); got != "OK signin=signed_in session=unknown checked_at=2026-12-17T09:30:00Z" {
		t.Errorf("B's state, its session out of shape: %q", got)
	}
	if got := e.ask(t, wsB, "SIGNIN-ENDED"); got != "OK" {
		t.Errorf("B's sign-in ended: %q", got)
	}
	if got := e.ask(t, wsA, "SIGNIN-ENDED "+wsB); got != "ERR reason=bad_request" {
		t.Errorf("A naming B: %q", got)
	}
	read, ended := c.calls()
	if !slices.Equal(read, []string{wsA, wsB}) || !slices.Equal(ended, []string{wsB}) {
		t.Errorf("read %v, ended %v; want each socket's own workspace", read, ended)
	}

	// Never checked: none, and no time.
	c.mu.Lock()
	c.states[wsA] = ClaudeState{SignIn: "none", Session: "none"}
	c.mu.Unlock()
	if got := e.ask(t, wsA, "GET-CLAUDE"); got != "OK signin=none session=none checked_at=none" {
		t.Errorf("never checked: %q", got)
	}
	// The source failing is unavailable, not a guess.
	c.mu.Lock()
	c.fail = errors.New("database is locked")
	c.mu.Unlock()
	for _, verb := range []string{"GET-CLAUDE", "SIGNIN-ENDED"} {
		if got := e.ask(t, wsA, verb); got != "ERR reason=unavailable" {
			t.Errorf("%s with the source failing: %q", verb, got)
		}
	}
}

// TestClaudeVerbsAreRefusedInTheSharedMode: with no Claude source — the
// shared mode — both verbs are shared_mode and reach nothing; the control is
// the same lines answered once a source is set. A workspace being deleted is
// revoked, as for secrets.
func TestClaudeVerbsAreRefusedInTheSharedMode(t *testing.T) {
	e := newEnv(t)
	for _, verb := range []string{"GET-CLAUDE", "SIGNIN-ENDED"} {
		if got := e.ask(t, wsA, verb); got != "ERR reason=shared_mode" {
			t.Errorf("%s in the shared mode: %q", verb, got)
		}
	}
	c := &claudeStandIn{states: map[string]ClaudeState{wsA: {SignIn: "signed_in", Session: "running"}}}
	e.b.Claude = c
	if got := e.ask(t, wsA, "GET-CLAUDE"); got != "OK signin=signed_in session=running checked_at=none" {
		t.Errorf("control: GET-CLAUDE in the per-workspace mode: %q", got)
	}
	if got := e.ask(t, wsA, "SIGNIN-ENDED"); got != "OK" {
		t.Errorf("control: SIGNIN-ENDED in the per-workspace mode: %q", got)
	}
	if _, err := e.db.ExecContext(context.Background(), `UPDATE workspace SET state = 'deleting' WHERE id = ?`, wsA); err != nil {
		t.Fatal(err)
	}
	for _, verb := range []string{"GET-CLAUDE", "SIGNIN-ENDED"} {
		if got := e.ask(t, wsA, verb); got != "ERR reason=revoked" {
			t.Errorf("%s while deleting: %q", verb, got)
		}
	}
	if _, ended := c.calls(); len(ended) != 1 {
		t.Errorf("sign-ins ended %v, want the control's alone", ended)
	}
}
