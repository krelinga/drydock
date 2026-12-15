package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/krelinga/drydock/internal/auth"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/terminal"
	"github.com/krelinga/drydock/internal/workspace"
)

// TerminalManager is what the web terminal's routes need from
// internal/terminal.
type TerminalManager interface {
	Open(ctx context.Context, req terminal.OpenRequest) (terminal.View, error)
	Watch(id, owner string) (*terminal.Watcher, error)
	Input(id, owner string, in terminal.Input) error
	Resize(id, owner string, cols, rows int) error
	Close(id, by string) error
	List(asker string) []terminal.Listed
}

// TerminalRoutes serves the web terminal (per-workspace-claude design,
// *Stage 1, as decided*): open, the screen stream, input, resize and End.
//
// The owner is the auth session's id (the SHA-256 of its cookie), taken from
// the credential the gate attached; the routes are session-scoped, so no
// token reaches them, and a credential that is not a cookie session is
// refused here again rather than trusted to the scope step alone.
//
// Redact by default: the input route reads the body into a buffer it zeroes
// and hands the manager those bytes; no refusal is built from them, and the
// text is never in the URL (only ?type= and ?key= are) or a JSON string.
type TerminalRoutes struct {
	Terminals TerminalManager
	Clock     sys.Clock
	// Heartbeat is the gap between `: ping` comments. A session that ends
	// some way the sign-out route never sees is the relay's to notice
	// (terminal.Manager.OwnerAlive), stream or no stream; the stream ends
	// with the relay's last frame.
	Heartbeat time.Duration
	// PerWorkspace is the per-workspace mode: a sign-in is a workspace's,
	// and open requires its workspace_id; in the shared mode it refuses one.
	PerWorkspace bool
}

// Handlers returns the map Build consumes, keyed by route Name.
func (tr TerminalRoutes) Handlers() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"terminals.list":   tr.list,
		"terminals.open":   tr.open,
		"terminals.screen": tr.screen,
		"terminals.input":  tr.input,
		"terminals.resize": tr.resize,
		"terminals.close":  tr.close,
	}
}

// Stable codes for the terminal's refusals.
const (
	// CodeTooManyTerminals: this device already holds as many terminals as
	// one may. Unreachable under the shared layout, whose one kind is one
	// key (in_progress comes first); stage 2's per-workspace kind reaches it.
	CodeTooManyTerminals = "too_many_terminals"
	// CodeTerminalNotRunning: the program has not started yet; try again.
	CodeTerminalNotRunning = "terminal_not_running"
	// CodeTerminalBacklog: the program is not reading what was typed.
	CodeTerminalBacklog = "terminal_backlog"
)

// frameGap bounds the stream to about fifteen frames a second.
const frameGap = 66 * time.Millisecond

// maxInputBody bounds one input's body: past it the route refuses (400);
// between terminal.MaxInput and it, the manager does (503 terminal_backlog).
const maxInputBody = 17 << 10

func owner(r *http.Request) (string, bool) {
	c, ok := CredentialFrom(r.Context())
	if !ok || c.Kind != auth.CredentialSession || c.ID == "" {
		return "", false
	}
	return c.ID, true
}

// list is every open terminal, mine marked: {terminals: [...]}.
func (tr TerminalRoutes) list(w http.ResponseWriter, r *http.Request) {
	who, ok := owner(r)
	if !ok {
		WriteError(w, http.StatusForbidden, CodeForbiddenScope, "This credential may not do that.", "")
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Terminals []terminal.Listed `json:"terminals"`
	}{tr.Terminals.List(who)})
}

func (tr TerminalRoutes) open(w http.ResponseWriter, r *http.Request) {
	who, ok := owner(r)
	if !ok {
		WriteError(w, http.StatusForbidden, CodeForbiddenScope, "This credential may not do that.", "")
		return
	}
	var req struct {
		Kind        string `json:"kind"`
		WorkspaceID string `json:"workspace_id"`
		Cols        int    `json:"cols"`
		Rows        int    `json:"rows"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 4<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, CodeBadRequest, `The body must be {"kind": "signin", "cols": n, "rows": n}.`, "")
		return
	}
	kind := terminal.Kind(req.Kind)
	switch {
	case kind == terminal.KindSignIn:
	case kind == terminal.KindSession && tr.PerWorkspace:
	case tr.PerWorkspace:
		WriteError(w, http.StatusBadRequest, CodeBadRequest, `A terminal is "signin" or "session".`, "")
		return
	default:
		WriteError(w, http.StatusBadRequest, CodeBadRequest, `The only terminal is "signin".`, "")
		return
	}
	// The shared mode's sign-in is fleet-wide; the per-workspace mode's is a
	// workspace's, in its own container.
	switch {
	case tr.PerWorkspace && !workspace.ValidID(req.WorkspaceID):
		WriteError(w, http.StatusBadRequest, CodeBadRequest, `Terminals are per workspace in this mode: give its "workspace_id".`, "")
		return
	case !tr.PerWorkspace && req.WorkspaceID != "":
		WriteError(w, http.StatusBadRequest, CodeBadRequest, "Sign in is fleet-wide in this mode: it takes no workspace.", "")
		return
	}
	v, err := tr.Terminals.Open(r.Context(), terminal.OpenRequest{Owner: who, Kind: kind, WorkspaceID: req.WorkspaceID,
		Cols: req.Cols, Rows: req.Rows})
	switch {
	case errors.Is(err, terminal.ErrInProgress):
		WriteError(w, http.StatusConflict, CodeInProgress, "That terminal is already open.", v.ID)
	case errors.Is(err, terminal.ErrTooMany):
		WriteError(w, http.StatusConflict, CodeTooManyTerminals, "This device has too many terminals open. End one first.", "")
	case errors.Is(err, terminal.ErrBadSize):
		WriteError(w, http.StatusBadRequest, CodeBadRequest,
			fmt.Sprintf("The size must be %d–%d columns by %d–%d rows.", terminal.MinCols, terminal.MaxCols, terminal.MinRows, terminal.MaxRows), "")
	case errors.Is(err, terminal.ErrShutdown), errors.Is(err, terminal.ErrNotStarted):
		WriteError(w, http.StatusServiceUnavailable, CodeUnavailable, "Drydock is shutting down.", "")
	case err != nil:
		WriteError(w, http.StatusInternalServerError, CodeInternal, "Could not open a terminal.", "")
	default:
		writeJSON(w, http.StatusAccepted, struct {
			TerminalID string `json:"terminal_id"`
		}{v.ID})
	}
}

// refuse answers a manager error from a route that names a terminal.
func refuse(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, terminal.ErrNotFound), errors.Is(err, terminal.ErrEnded):
		WriteError(w, http.StatusNotFound, CodeNotFound, "No such terminal.", "")
	case errors.Is(err, terminal.ErrNotRunning):
		WriteError(w, http.StatusConflict, CodeTerminalNotRunning, "The terminal is still starting.", "")
	case errors.Is(err, terminal.ErrBacklog):
		WriteError(w, http.StatusServiceUnavailable, CodeTerminalBacklog, "The program is not reading what is typed, or that was too much at once.", "")
	case errors.Is(err, terminal.ErrBadKey), errors.Is(err, terminal.ErrBadInput):
		WriteError(w, http.StatusBadRequest, CodeBadRequest, "Send ?type=line or ?type=text with the text as the body, or ?key=<name>.", "")
	case errors.Is(err, terminal.ErrBadSize):
		WriteError(w, http.StatusBadRequest, CodeBadRequest,
			fmt.Sprintf("The size must be %d–%d columns by %d–%d rows.", terminal.MinCols, terminal.MaxCols, terminal.MinRows, terminal.MaxRows), "")
	default:
		WriteError(w, http.StatusInternalServerError, CodeInternal, "The terminal could not do that.", "")
	}
}

// tid is the path's terminal id, or "" for one that cannot be a relay's.
func tid(r *http.Request) string {
	id := r.PathValue("tid")
	if !terminal.ValidID(id) {
		return ""
	}
	return id
}

func (tr TerminalRoutes) input(w http.ResponseWriter, r *http.Request) {
	who, ok := owner(r)
	id := tid(r)
	if !ok || id == "" {
		WriteError(w, http.StatusNotFound, CodeNotFound, "No such terminal.", "")
		return
	}
	q := r.URL.Query()
	body, buf, err := readBounded(http.MaxBytesReader(w, r.Body, maxInputBody))
	defer wipe(buf)
	if err != nil {
		WriteError(w, http.StatusBadRequest, CodeBadRequest, "The text was too long, or could not be read.", "")
		return
	}
	var in terminal.Input
	switch {
	case len(q) == 1 && q.Has("key") && len(q["key"]) == 1 && len(body) == 0:
		in.Key = q.Get("key")
	case len(q) == 1 && len(q["type"]) == 1 && q.Get("type") == "line":
		in.Line = body
		if in.Line == nil {
			in.Line = []byte{}
		}
	case len(q) == 1 && len(q["type"]) == 1 && q.Get("type") == "text" && len(body) > 0:
		in.Text = body
	default:
		WriteError(w, http.StatusBadRequest, CodeBadRequest, "Send ?type=line or ?type=text with the text as the body, or ?key=<name>.", "")
		return
	}
	if err := tr.Terminals.Input(id, who, in); err != nil {
		refuse(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// readBounded reads r into one buffer allocated once at its bound, so no
// copy of what is typed is left behind by a growing slice; the caller wipes
// buf (all of it), and body is buf's filled part. r is a MaxBytesReader at
// maxInputBody, which refuses more.
func readBounded(r io.Reader) (body, buf []byte, err error) {
	buf = make([]byte, maxInputBody+1)
	n := 0
	for {
		k, err := r.Read(buf[n:])
		n += k
		if err == io.EOF {
			return buf[:n], buf, nil
		}
		if err != nil {
			return nil, buf, err
		}
		if n == len(buf) {
			return nil, buf, errors.New("input too long")
		}
	}
}

func (tr TerminalRoutes) resize(w http.ResponseWriter, r *http.Request) {
	who, ok := owner(r)
	id := tid(r)
	if !ok || id == "" {
		WriteError(w, http.StatusNotFound, CodeNotFound, "No such terminal.", "")
		return
	}
	var req struct {
		Cols int `json:"cols"`
		Rows int `json:"rows"`
	}
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<10))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, CodeBadRequest, `The body must be {"cols": n, "rows": n}.`, "")
		return
	}
	if err := tr.Terminals.Resize(id, who, req.Cols, req.Rows); err != nil {
		refuse(w, err)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusNoContent)
}

// close is *End*. Any session's: Drydock has one operator.
func (tr TerminalRoutes) close(w http.ResponseWriter, r *http.Request) {
	who, ok := owner(r)
	id := tid(r)
	if !ok || id == "" {
		WriteError(w, http.StatusNotFound, CodeNotFound, "No such terminal.", "")
		return
	}
	if err := tr.Terminals.Close(id, who); err != nil {
		refuse(w, err)
		return
	}
	writeJSON(w, http.StatusAccepted, struct{}{})
}

// screen is the rendered frames, as SSE: `data:` lines of terminal.Frame,
// unnamed and without ids (a reconnect starts from the current screen, which
// is all there is), at most one per frameGap, a `: ping` every heartbeat,
// and a last frame carrying the ended View, after which the response ends.
func (tr TerminalRoutes) screen(w http.ResponseWriter, r *http.Request) {
	who, ok := owner(r)
	id := tid(r)
	if !ok || id == "" {
		WriteError(w, http.StatusNotFound, CodeNotFound, "No such terminal.", "")
		return
	}
	wt, err := tr.Terminals.Watch(id, who)
	if err != nil {
		refuse(w, err)
		return
	}
	beat := tr.Heartbeat
	if beat <= 0 {
		beat = DefaultHeartbeat
	}
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-store")
	h.Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)
	rc := http.NewResponseController(w)
	tick, stopTick := sys.NewTimer(tr.Clock, beat)
	defer func() { stopTick() }()
	sbv := -1
	for {
		f, changed := wt.Next(sbv)
		if f.Screen != nil {
			sbv = f.Screen.SBVersion
		}
		b, err := json.Marshal(f)
		if err != nil {
			return
		}
		_, err = fmt.Fprintf(w, "data: %s\n\n", b)
		wipe(b)
		if err != nil || rc.Flush() != nil || changed == nil {
			return
		}
	wait:
		for {
			select {
			case <-changed:
				break wait
			case <-tick:
				tick, stopTick = sys.NewTimer(tr.Clock, beat)
				if _, err := io.WriteString(w, ": ping\n\n"); err != nil || rc.Flush() != nil {
					return
				}
			case <-r.Context().Done():
				return
			}
		}
		gap, stop := sys.NewTimer(tr.Clock, frameGap)
		select {
		case <-gap:
		case <-r.Context().Done():
			stop()
			return
		}
	}
}
