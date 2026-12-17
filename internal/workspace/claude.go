package workspace

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/krelinga/drydock/internal/events"
)

// A workspace's own Claude Code, in the per-workspace mode
// (per-workspace-claude design, stage 2): its sign-in, from `claude auth
// status`, and its session — the conversation in tmux, from the wrapper's
// state and version files and `tmux has-session` — on the workspace's row.
// Every change is one Commit with its workspace.claude event, which carries
// the whole ClaudeView, so a card kept live from the stream and one read
// from the list are the same card.

// ClaudeSignInStates are the sign-in states the row holds: the classifier's
// three (classify.SignIn) and unknown, for a check that could not read one.
var ClaudeSignInStates = []string{"signed_in", "signed_out", "no_organization", "unknown"}

// ClaudeSessionStates are the session states the row holds: none (no tmux
// session), the wrapper's running, backoff and parked (its own `ended` is
// gone with its tmux session), and unknown (a tmux session whose state file
// says nothing this reads).
var ClaudeSessionStates = []string{"none", "running", "backoff", "parked", "unknown"}

// ClaudeView is a workspace's own Claude Code state, as the view and its
// workspace.claude events carry it. Every field is null until first known.
type ClaudeView struct {
	// SignIn is the latest sign-in check (ClaudeSignInStates), and
	// SignInCheckedAt when it ran: a stopped workspace keeps its last, dated.
	SignIn          *string    `json:"signin"`
	SignInCheckedAt *time.Time `json:"signin_checked_at"`
	// Session is the latest observation (ClaudeSessionStates).
	Session *string `json:"session"`
	// SessionStartedAt is when Drydock last started or restarted the
	// session (New or Restart session): what a secret change is compared
	// with.
	SessionStartedAt *time.Time `json:"session_started_at"`
	// SessionDetail is Drydock's sentence for why the last New, End or
	// Restart did not do what was asked; null when it did.
	SessionDetail *string `json:"session_detail"`
	// Version is `claude --version` as the session's wrapper recorded it at
	// its last start, and VersionFallback whether the shim ran the Feature's
	// pinned build rather than the workspace's own updating install (*The
	// updater*: the sign that updates stopped).
	Version         *string `json:"version"`
	VersionFallback bool    `json:"version_fallback"`
	// SecretsChanged: a secret was created, rotated, re-granted or deleted
	// since the live session started, so the session's environment may not
	// hold the broker's current set: *Restart to apply secret changes*.
	// Compared with the moment Drydock started the session, never the
	// session's own last fetch, which anything in the container can trigger
	// (per-workspace-claude design, *Secrets*). Derived as the view is read.
	SecretsChanged bool `json:"secrets_changed"`
	// SessionStarting: Drydock is starting the session by itself after a
	// Sign in (decision 19), so a card shows it starting with no press of
	// its own to mark it. From the start's first write until the write that
	// settles it (ClaudeWrite.StartingAfterSignIn); held in memory, never in
	// the row, so a restart, which cuts the start off, forgets it. Omitted
	// when false.
	SessionStarting bool `json:"session_starting,omitempty"`
}

// claudeColumns are the row's Claude columns, in claudeRow's order.
const claudeColumns = `w.claude_signin, w.claude_signin_at, w.claude_session, w.claude_session_started_at,
	w.claude_session_detail, w.claude_version, w.claude_version_fallback`

// claudeRow is the row's Claude columns as scanned.
type claudeRow struct {
	signin, signinAt, session, startedAt, detail, version sql.NullString
	fallback                                              sql.NullBool
}

func (c *claudeRow) dests() []any {
	return []any{&c.signin, &c.signinAt, &c.session, &c.startedAt, &c.detail, &c.version, &c.fallback}
}

// view is the row as a ClaudeView, nil when nothing is recorded.
func (c *claudeRow) view() (*ClaudeView, error) {
	if !c.signin.Valid && !c.session.Valid && !c.startedAt.Valid && !c.version.Valid && !c.detail.Valid {
		return nil, nil
	}
	v := &ClaudeView{VersionFallback: c.fallback.Valid && c.fallback.Bool}
	str := func(n sql.NullString) *string {
		if !n.Valid {
			return nil
		}
		s := n.String
		return &s
	}
	tm := func(n sql.NullString, what string) (*time.Time, error) {
		if !n.Valid {
			return nil, nil
		}
		t, err := time.Parse(time.RFC3339Nano, n.String)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", what, err)
		}
		return &t, nil
	}
	var err error
	v.SignIn, v.Session, v.SessionDetail, v.Version = str(c.signin), str(c.session), str(c.detail), str(c.version)
	if v.SignInCheckedAt, err = tm(c.signinAt, "claude_signin_at"); err != nil {
		return nil, err
	}
	if v.SessionStartedAt, err = tm(c.startedAt, "claude_session_started_at"); err != nil {
		return nil, err
	}
	return v, nil
}

// secretKinds are the events after which a session's environment may not
// hold the broker's current set.
var secretKinds = []any{string(events.KindSecretCreated), string(events.KindSecretRotated),
	string(events.KindSecretGrants), string(events.KindSecretDeleted)}

// secretsChangedAt is the time of the newest secret change, or zero.
func secretsChangedAt(ctx context.Context, q querier) (time.Time, error) {
	var at sql.NullString
	if err := q.QueryRowContext(ctx, `SELECT max(id), at FROM event WHERE kind IN (?, ?, ?, ?)`, secretKinds...).Scan(new(sql.NullInt64), &at); err != nil {
		return time.Time{}, err
	}
	if !at.Valid {
		return time.Time{}, nil
	}
	return time.Parse(time.RFC3339Nano, at.String)
}

// live reports whether the view's session is one a secret change reaches
// only through a restart.
func (v *ClaudeView) live() bool {
	return v != nil && v.Session != nil && slices.Contains([]string{"running", "backoff", "parked"}, *v.Session)
}

func (v *ClaudeView) markSecrets(changed time.Time) {
	if v.live() && v.SessionStartedAt != nil && !changed.IsZero() {
		v.SecretsChanged = changed.After(*v.SessionStartedAt)
	}
}

// markSecretsChanged sets SecretsChanged on the views read.
func markSecretsChanged(ctx context.Context, q querier, vs []View) error {
	var any bool
	for _, v := range vs {
		any = any || v.Claude.live()
	}
	if !any {
		return nil
	}
	changed, err := secretsChangedAt(ctx, q)
	if err != nil {
		return err
	}
	for i := range vs {
		vs[i].Claude.markSecrets(changed)
	}
	return nil
}

// ClaudeUpdate is what one write changes; nil leaves a field as it is.
type ClaudeUpdate struct {
	SignIn          *string
	SignInCheckedAt *time.Time
	Session         *string
	Version         *string
	VersionFallback *bool
	// SessionID is the uuid a New session names its conversation with.
	SessionID        *string
	SessionStartedAt *time.Time
	// SessionDetail "" clears it.
	SessionDetail *string
}

// ClaudeWrite says how UpdateClaude announces itself.
type ClaudeWrite struct {
	// Always writes and announces even when nothing changed: a check or an
	// observation someone asked for is settled by its event.
	Always bool
	// Periodic marks the event events.SourcePeriodic: work nobody asked
	// for, which the activity feed leaves out.
	Periodic bool
	// StartingAfterSignIn announces the session start a Sign in set off
	// (decision 19): the view's SessionStarting, and the event marked
	// events.SourceAfterSignIn. It writes no column of its own. The mark
	// lasts until a write that changes the session (its state, detail or
	// id: the start's own settling write, or anything after it) or
	// EndSessionStarting.
	StartingAfterSignIn bool
	// startingEnded clears the mark with nothing else (EndSessionStarting).
	startingEnded bool
}

// sessionStarting reports the workspace's SessionStarting mark.
func (s *Store) sessionStarting(id string) bool {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	return s.starting[id]
}

func (s *Store) setSessionStarting(id string, on bool) {
	s.startMu.Lock()
	defer s.startMu.Unlock()
	if !on {
		delete(s.starting, id)
		return
	}
	if s.starting == nil {
		s.starting = map[string]bool{}
	}
	s.starting[id] = true
}

// RunMark names the workspace's current run: the id of its newest
// workspace.state event, 0 when it has none. Every move writes one — a stop,
// a start, a rebuild's building and running — so a mark read while running
// and read again unchanged means no move came between: the same run. The
// session start after a Sign in carries the mark read when the sign-in
// ended, and is refused when it moved (decision 19: never a session started
// by itself after a stop and start or a rebuild, decision 10).
func (s *Store) RunMark(ctx context.Context, id string) (int64, error) {
	var mark sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT max(id) FROM event WHERE workspace_id = ? AND kind = ?`,
		id, string(events.KindWorkspaceState)).Scan(&mark)
	return mark.Int64, err
}

// EndSessionStarting clears a SessionStarting mark the start's own writes
// left — a settling write that failed — announcing it, so no card shows the
// session starting after its job has ended. With no mark it writes nothing.
func (s *Store) EndSessionStarting(ctx context.Context, id string) error {
	if !s.sessionStarting(id) {
		return nil
	}
	_, err := s.UpdateClaude(ctx, id, ClaudeUpdate{}, ClaudeWrite{Always: true, startingEnded: true})
	if errors.Is(err, ErrNotFound) {
		s.setSessionStarting(id, false)
		return nil
	}
	return err
}

// UpdateClaude changes a workspace's Claude state and announces it: the row
// and its workspace.claude event, carrying the whole ClaudeView, are one
// Commit. Without Always, a write that changes nothing writes nothing and
// returns false.
func (s *Store) UpdateClaude(ctx context.Context, id string, u ClaudeUpdate, how ClaudeWrite) (bool, error) {
	if u.SignIn != nil && !slices.Contains(ClaudeSignInStates, *u.SignIn) {
		return false, fmt.Errorf("workspace: %q is not a sign-in state", *u.SignIn)
	}
	if u.Session != nil && !slices.Contains(ClaudeSessionStates, *u.Session) {
		return false, fmt.Errorf("workspace: %q is not a session state", *u.Session)
	}
	wrote := false
	var starting bool
	_, err := s.Events.CommitThen(ctx, func(tx *sql.Tx) ([]events.Event, error) {
		// The mark this write leaves (under the log's lock, as is every
		// write of it): set by the start's announcement, cleared by anything
		// that changes the session, kept by the rest (a sign-in check).
		starting = s.sessionStarting(id)
		switch {
		case how.StartingAfterSignIn:
			starting = true
		case how.startingEnded, u.Session != nil, u.SessionDetail != nil, u.SessionID != nil:
			starting = false
		}
		var cr claudeRow
		var sessionID sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT `+claudeColumns+`, w.claude_session_id FROM workspace w WHERE w.id = ?`, id).
			Scan(append(cr.dests(), &sessionID)...)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		before := cr
		set := func(n *sql.NullString, v *string) {
			if v != nil {
				*n = sql.NullString{String: *v, Valid: true}
			}
		}
		setT := func(n *sql.NullString, v *time.Time) {
			if v != nil {
				*n = sql.NullString{String: v.UTC().Format(time.RFC3339Nano), Valid: true}
			}
		}
		set(&cr.signin, u.SignIn)
		setT(&cr.signinAt, u.SignInCheckedAt)
		set(&cr.session, u.Session)
		set(&cr.version, u.Version)
		if u.VersionFallback != nil {
			cr.fallback = sql.NullBool{Bool: *u.VersionFallback, Valid: true}
		}
		setT(&cr.startedAt, u.SessionStartedAt)
		if u.SessionDetail != nil {
			cr.detail = sql.NullString{String: *u.SessionDetail, Valid: *u.SessionDetail != ""}
		}
		set(&sessionID, u.SessionID)
		if !how.Always && cr == before && u.SessionID == nil {
			return nil, nil
		}
		if _, err := tx.ExecContext(ctx, `UPDATE workspace SET claude_signin = ?, claude_signin_at = ?, claude_session = ?,
			claude_session_started_at = ?, claude_session_detail = ?, claude_version = ?, claude_version_fallback = ?,
			claude_session_id = ? WHERE id = ?`,
			cr.signin, cr.signinAt, cr.session, cr.startedAt, cr.detail, cr.version, cr.fallback, sessionID, id); err != nil {
			return nil, err
		}
		v, err := cr.view()
		if err != nil {
			return nil, err
		}
		if v.live() {
			changed, err := secretsChangedAt(ctx, tx)
			if err != nil {
				return nil, err
			}
			v.markSecrets(changed)
		}
		level, msg := claudeMessage(u, v)
		data := map[string]any{"claude": v}
		if how.Periodic {
			data["source"] = events.SourcePeriodic
		}
		v.SessionStarting = starting
		if how.StartingAfterSignIn {
			level, msg = events.Info, "Claude Code is signed in: starting the session."
			data["source"] = events.SourceAfterSignIn
		}
		e, err := events.NewEvent(id, level, events.KindWorkspaceClaude, msg, data)
		if err != nil {
			return nil, err
		}
		wrote = true
		return []events.Event{e}, nil
	}, func([]events.Event) {
		if wrote {
			s.setSessionStarting(id, starting)
		}
	})
	return wrote, err
}

// ClaudeSessionID is the uuid the workspace's last New session named its
// conversation with, or "".
func (s *Store) ClaudeSessionID(ctx context.Context, id string) (string, error) {
	var sid sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT claude_session_id FROM workspace WHERE id = ?`, id).Scan(&sid)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return sid.String, err
}

// SetClaudeSignIn records a sign-in check (the per-workspace mode): always
// written and announced, the state unchanged or not, since the time moves
// and a check someone asked for is settled by its event. periodic marks a
// check nobody asked for.
func (s *Store) SetClaudeSignIn(ctx context.Context, id, state string, at time.Time, periodic bool) error {
	_, err := s.UpdateClaude(ctx, id, ClaudeUpdate{SignIn: &state, SignInCheckedAt: &at},
		ClaudeWrite{Always: true, Periodic: periodic})
	return err
}

// claudeMessage is the event's prose and level; nothing parses either.
func claudeMessage(u ClaudeUpdate, v *ClaudeView) (events.Level, string) {
	if u.SessionDetail != nil && *u.SessionDetail != "" {
		return events.Warn, *u.SessionDetail
	}
	if u.SignIn != nil {
		switch *u.SignIn {
		case "signed_in":
			return events.Info, "Claude Code is signed in."
		case "signed_out":
			return events.Warn, "Claude Code is signed out. Sign in from the workspace's card."
		case "no_organization":
			return events.Warn, "Claude Code is signed in without an organization, so Remote Control would not start. Sign in again with your Claude subscription."
		}
		return events.Warn, "Drydock could not tell whether Claude Code is signed in."
	}
	if v.Session != nil {
		switch *v.Session {
		case "running":
			return events.Info, "The Claude Code session is running."
		case "backoff":
			return events.Warn, "The Claude Code session crashed and restarts shortly."
		case "parked":
			return events.Warn, "Session parked. View session shows why."
		case "none":
			return events.Info, "No Claude Code session is running."
		}
		return events.Warn, "Drydock could not read the Claude Code session's state."
	}
	return events.Info, "The workspace's Claude Code state changed."
}
