package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/krelinga/drydock/internal/identity"
	"github.com/krelinga/drydock/internal/workspace"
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
	// PerWorkspace is the per-workspace mode: there is no fleet-wide login,
	// so both routes answer 409 claude_per_workspace, and each workspace's
	// sign-in is on its row (WorkspaceClaudeRoutes).
	PerWorkspace bool
}

// CodeClaudePerWorkspace: the shared login's routes in the per-workspace
// mode, which has none.
const CodeClaudePerWorkspace = "claude_per_workspace"

// CodeClaudeShared: a workspace's own Claude route in the shared mode, which
// has one login for every workspace.
const CodeClaudeShared = "claude_shared"

// CodeNotRunning: a workspace route that needs its container running.
const CodeNotRunning = "not_running"

func perWorkspaceRefusal(w http.ResponseWriter) {
	WriteError(w, http.StatusConflict, CodeClaudePerWorkspace,
		"Each workspace has its own Claude Code sign-in in this mode: see its card.", "")
}

// Handlers returns the map Build consumes, keyed by route Name.
func (cr ClaudeRoutes) Handlers() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"claude.identity.read":  cr.read,
		"claude.identity.check": cr.check,
	}
}

func (cr ClaudeRoutes) read(w http.ResponseWriter, r *http.Request) {
	if cr.PerWorkspace {
		perWorkspaceRefusal(w)
		return
	}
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
	if cr.PerWorkspace {
		perWorkspaceRefusal(w)
		return
	}
	if err := cr.Watch.Trigger(); err != nil {
		WriteError(w, http.StatusServiceUnavailable, CodeUnavailable, "Drydock is shutting down.", "")
		return
	}
	writeJSON(w, http.StatusAccepted, struct{}{})
}

// SignInChecker is what a workspace's own sign-in check needs from
// internal/wsclaude.
type SignInChecker interface {
	Check(id string) error
}

// WorkspaceClaudeRoutes serves a workspace's own Claude Code in the
// per-workspace mode (per-workspace-claude design, stage 2). Checker is nil in
// the shared mode, whose routes answer 409 claude_shared.
type WorkspaceClaudeRoutes struct {
	Checker    SignInChecker
	Workspaces interface {
		Get(ctx context.Context, id string) (workspace.Workspace, error)
	}
}

// Handlers returns the map Build consumes, keyed by route Name.
func (wr WorkspaceClaudeRoutes) Handlers() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"workspaces.claude.check": wr.check,
	}
}

// check is *Check now* on a workspace's card: a check of its sign-in, by
// `claude auth status --json` in its container, that begins after the
// request. 202; the verdict is its workspace.claude event. Only a running
// workspace has a container to ask (409 not_running).
func (wr WorkspaceClaudeRoutes) check(w http.ResponseWriter, r *http.Request) {
	if wr.Checker == nil {
		WriteError(w, http.StatusConflict, CodeClaudeShared, "Every workspace shares one Claude Code login in this mode.", "")
		return
	}
	ws, err := wr.Workspaces.Get(r.Context(), r.PathValue("id"))
	switch {
	case errors.Is(err, workspace.ErrNotFound):
		WriteError(w, http.StatusNotFound, CodeNotFound, "No such workspace.", "")
		return
	case err != nil:
		WriteError(w, http.StatusInternalServerError, CodeInternal, "Could not read the workspace.", "")
		return
	case ws.State != workspace.Running:
		WriteError(w, http.StatusConflict, CodeNotRunning, "The sign-in is checked in the workspace's container, and the workspace is not running.", "")
		return
	}
	if err := wr.Checker.Check(ws.ID); err != nil {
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
