package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/krelinga/drydock/internal/provision"
	"github.com/krelinga/drydock/internal/workspace"
	"github.com/krelinga/drydock/internal/wsclaude"
)

// CodeNotRunning: a workspace route that needs its container running.
const CodeNotRunning = "not_running"

// SignInChecker is what a workspace's own sign-in check needs from
// internal/wsclaude.
type SignInChecker interface {
	Check(id string) error
}

// WorkspaceClaudeRoutes serves a workspace's own Claude Code
// (per-workspace-claude design, stage 2).
type WorkspaceClaudeRoutes struct {
	Checker    SignInChecker
	Workspaces interface {
		Get(ctx context.Context, id string) (workspace.Workspace, error)
	}
	// Sessions and Jobs are the session presses.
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
