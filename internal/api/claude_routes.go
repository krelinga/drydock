package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/krelinga/drydock/internal/identity"
	"github.com/krelinga/drydock/internal/provision"
	"github.com/krelinga/drydock/internal/workspace"
	"github.com/krelinga/drydock/internal/wsclaude"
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
	// Sessions and Jobs are the session presses: nil in the shared mode.
	Sessions SessionPresses
	Jobs     SessionJobs
}

// SessionPresses is what the session routes need from internal/wsclaude.
type SessionPresses interface {
	Allowed(ctx context.Context, id, kind string) error
	Body(kind string) func(ctx context.Context, id string) error
}

// SessionJobs runs a press as a provisioner job.
type SessionJobs interface {
	SessionJob(ctx context.Context, id, kind string, body func(ctx context.Context, id string) error) error
}

// Stable codes for the session presses.
const (
	// CodeNotSignedIn: New or Restart session before `auth status` said
	// the workspace is signed in with an organization.
	CodeNotSignedIn = "not_signed_in"
	// CodeNoSession: Restart of a workspace that never had a New session.
	CodeNoSession = "no_session"
)

// Handlers returns the map Build consumes, keyed by route Name.
func (wr WorkspaceClaudeRoutes) Handlers() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"workspaces.claude.check":    wr.check,
		"workspaces.session.new":     wr.press(wsclaude.JobSessionNew),
		"workspaces.session.end":     wr.press(wsclaude.JobSessionEnd),
		"workspaces.session.restart": wr.press(wsclaude.JobSessionRestart),
	}
}

// press is New, End or Restart session (per-workspace-claude design, *What
// the operator does*): refused before anything runs when it cannot work —
// New and Restart without a sign-in, New beside a live session, Restart
// with nothing to resume — then a provisioner job, one per workspace at a
// time. 202; settled by its workspace.job event, with the session's
// workspace.claude event before it.
func (wr WorkspaceClaudeRoutes) press(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if wr.Sessions == nil || wr.Jobs == nil {
			WriteError(w, http.StatusConflict, CodeClaudeShared, "Every workspace runs a session server in this mode, not a session of its own.", "")
			return
		}
		id := r.PathValue("id")
		err := wr.Sessions.Allowed(r.Context(), id, kind)
		if err == nil {
			err = wr.Jobs.SessionJob(r.Context(), id, kind, wr.Sessions.Body(kind))
		}
		switch {
		case err == nil:
			writeJSON(w, http.StatusAccepted, struct{}{})
		case errors.Is(err, workspace.ErrNotFound):
			WriteError(w, http.StatusNotFound, CodeNotFound, "No such workspace.", "")
		case errors.Is(err, wsclaude.ErrNotSignedIn):
			WriteError(w, http.StatusConflict, CodeNotSignedIn, "Claude Code is not signed in in this workspace: press Sign in first.", "")
		case errors.Is(err, wsclaude.ErrSessionRunning):
			WriteError(w, http.StatusConflict, CodeInProgress, "A session is already running in this workspace: View, End or Restart it.", "")
		case errors.Is(err, wsclaude.ErrNoSession):
			WriteError(w, http.StatusConflict, CodeNoSession, "This workspace has no session to restart: press New session.", "")
		case errors.Is(err, workspace.ErrInProgress):
			WriteError(w, http.StatusConflict, CodeInProgress, "Something is already happening to this workspace.", "")
		case errors.Is(err, provision.ErrNotRunning):
			WriteError(w, http.StatusConflict, CodeNotRunning, "The session runs in the workspace's container, and the workspace is not running.", "")
		case errors.Is(err, provision.ErrShuttingDown), errors.Is(err, provision.ErrNotStarted):
			WriteError(w, http.StatusServiceUnavailable, CodeUnavailable, "Drydock is shutting down.", "")
		default:
			WriteError(w, http.StatusInternalServerError, CodeInternal, "Could not do that.", "")
		}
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
