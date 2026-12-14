package api

import (
	"context"
	"net/http"

	"github.com/krelinga/drydock/internal/identity"
)

// IdentityWatch is what the Claude identity routes need from
// internal/identity.
type IdentityWatch interface {
	Read(ctx context.Context) (identity.View, error)
	Trigger() error
}

// ClaudeIdentity is GET /api/auth/claude (design §5, frontend §4.5 #2): the
// stored verdict from the expiry watch (§7.3) — the five-way state, the
// account and expiry beside a login, when it was last checked, and the last
// check's failure if it failed. Signing in is the web terminal's
// (per-workspace-claude design, stage 1: /api/terminals).
type ClaudeIdentity struct {
	Identity identity.View `json:"identity"`
}

// ClaudeRoutes serves the Claude identity.
type ClaudeRoutes struct {
	Watch IdentityWatch
}

// Handlers returns the map Build consumes, keyed by route Name.
func (cr ClaudeRoutes) Handlers() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"claude.identity.read":  cr.read,
		"claude.identity.check": cr.check,
	}
}

func (cr ClaudeRoutes) read(w http.ResponseWriter, r *http.Request) {
	v, err := cr.Watch.Read(r.Context())
	if err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, "Could not read the Claude login state.", "")
		return
	}
	writeJSON(w, http.StatusOK, ClaudeIdentity{Identity: v})
}

// check is the async shape: ask for a check that begins after the request and
// answer 202. The verdict arrives as auth.identity when it changed, a failure
// as auth.identity_check_failed, and an unchanged verdict as
// auth.identity_checked: every request is answered by one of the three, which
// is what "Check now" settles on (frontend §4.2). After the watch has shut
// down nothing would answer, so the request is refused, 503 unavailable,
// rather than accepted.
func (cr ClaudeRoutes) check(w http.ResponseWriter, r *http.Request) {
	if err := cr.Watch.Trigger(); err != nil {
		WriteError(w, http.StatusServiceUnavailable, CodeUnavailable, "Drydock is shutting down.", "")
		return
	}
	writeJSON(w, http.StatusAccepted, struct{}{})
}

// wipe zeroes b: a buffer that held something typed.
func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
