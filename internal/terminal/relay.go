//go:build linux

package terminal

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"
	"time"

	"github.com/krelinga/drydock/internal/events"
	"github.com/krelinga/drydock/internal/life"
	"github.com/krelinga/drydock/internal/pty"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/sys"
)

// Kind is what a relay runs.
type Kind string

const (
	// KindSignIn is *Sign in*: plain interactive `claude`, whose first run
	// asks the theme, the login and (in a folder) the trust, read by a human
	// (per-workspace-claude design, *What the operator does*). Under the
	// shared layout it is fleet-wide: one login covers every workspace.
	KindSignIn Kind = "signin"
	// KindSession is *View session* (the per-workspace mode): attached to a
	// workspace's conversation in tmux. Ending the terminal detaches; it
	// never ends the session.
	KindSession Kind = "session"
)

// State is where a relay has got to.
type State string

const (
	Starting State = "starting"
	Running  State = "running"
	Ended    State = "ended"
)

// Reason says why a relay ended.
type Reason string

const (
	ReasonExited    Reason = "exited"     // the program ended by itself (an `/exit`)
	ReasonClosed    Reason = "closed"     // its owner closed it
	ReasonSignedOut Reason = "signed_out" // its owner's auth session ended
	ReasonIdle      Reason = "idle"       // nothing typed for Idle
	ReasonShutdown  Reason = "shutdown"   // Drydock shut down
	ReasonFailed    Reason = "failed"     // the program could not be started
	// ReasonWorkspace: its workspace is stopping, rebuilding or being
	// deleted (CloseWorkspace), so the container it ran in is going.
	ReasonWorkspace Reason = "workspace"
)

// Exit codes a KindSignIn relay's program — the Feature's `drydock signin
// --web` (signin-without-tmux design) — ends with that Drydock reads, each
// with its own ended sentence (message) and its own check (the server's
// OnEnd).
const (
	// ExitTakenOver: a terminal in the container took the sign-in over.
	ExitTakenOver = 75
	// ExitDeclined: another sign-in held the lock and was not taken over
	// (the prompt answered no, or the other was still starting).
	ExitDeclined = 73
	// ExitUsage: a Feature before 2.1.0, which does not know --web.
	ExitUsage = 64
	// ExitNoCommand: no drydock in the container at all.
	ExitNoCommand = 127
)

// View is a relay as its events and the routes carry it. There is no field
// for anything typed or shown, and none for the owner.
type View struct {
	ID          string     `json:"terminal_id"`
	Kind        Kind       `json:"kind"`
	WorkspaceID *string    `json:"workspace_id"`
	State       State      `json:"state"`
	StartedAt   time.Time  `json:"started_at"`
	EndedAt     *time.Time `json:"ended_at"`
	Reason      *Reason    `json:"reason"`
	// ExitCode is the local process's status once it exited by itself.
	ExitCode *int `json:"exit_code"`
	// Message is Drydock's sentence. Shown, never parsed.
	Message string `json:"message"`
}

// String keeps a View out of a %v printed somewhere unplanned.
func (v View) String() string { return fmt.Sprintf("terminal %s %s %s", v.ID, v.Kind, v.State) }

// Errors the routes turn into refusals.
var (
	// ErrNotFound is an unknown id, or another owner's: the same answer.
	ErrNotFound = errors.New("terminal: no such terminal")
	// ErrInProgress is an Open of a key already held. When the caller holds
	// it, Open also returns its View.
	ErrInProgress = errors.New("terminal: one is already open")
	ErrTooMany    = errors.New("terminal: too many terminals open for this session")
	ErrEnded      = errors.New("terminal: the terminal has ended")
	ErrNotRunning = errors.New("terminal: the program is not running yet")
	ErrBacklog    = errors.New("terminal: the program is not reading its input")
	ErrBadSize    = errors.New("terminal: size out of range")
	ErrBadKey     = errors.New("terminal: unknown key")
	ErrBadInput   = errors.New("terminal: input is one of a line, text or a key")
	ErrNoKind     = errors.New("terminal: nothing runs that kind")
	ErrShutdown   = errors.New("terminal: Drydock is shutting down")
	ErrNotStarted = errors.New("terminal: not started")
)

// Proc is a program on a PTY Drydock owns.
type Proc struct {
	// Master is the PTY: the relay reads the stream and writes input here.
	Master *os.File
	proc   subproc.Process
	exited chan struct{}
	code   int
}

// StartProc starts c on a fresh PTY cols × rows through r, and reaps it in
// the background. The process is not tied to a context — subproc would
// SIGTERM it when one ended, and a relay's end is the relay's to decide (it
// kills, then the Launcher removes) — so it lives until it exits or is
// killed; the relay that holds it runs in a life.Group, so shutdown still
// ends it.
func StartProc(r subproc.PTYRunner, c subproc.Cmd, cols, rows int) (*Proc, error) {
	proc, m, err := r.StartPTY(context.Background(), c, cols, rows)
	if err != nil {
		return nil, err
	}
	p := &Proc{Master: m, proc: proc, exited: make(chan struct{})}
	go func() {
		res := proc.Wait()
		p.code = res.ExitCode
		if res.Err != nil {
			p.code = -1
		}
		close(p.exited)
	}()
	return p, nil
}

// Pid is the local process's id.
func (p *Proc) Pid() int { return p.proc.Pid() }

// Exited is closed when the local process has exited.
func (p *Proc) Exited() <-chan struct{} { return p.exited }

// kill kills the local process and waits up to wait for it to be reaped,
// reporting whether it had to (false: it had already exited).
func (p *Proc) kill(c sys.Clock, wait time.Duration) bool {
	select {
	case <-p.exited:
		return false
	default:
	}
	p.proc.Signal(subproc.SignalKill)
	gone, stop := sys.NewTimer(c, wait)
	defer stop()
	select {
	case <-p.exited:
	case <-gone:
	}
	return true
}

// Sentencer is a launch error that carries the sentence the operator reads
// — one written by Drydock, never a subprocess's output — such as which two
// users own a volume. A failed relay's View says it instead of the generic
// "could not start".
type Sentencer interface {
	error
	Sentence() string
}

// Launcher starts a Kind's program and removes what it started.
type Launcher interface {
	// Launch readies what the program needs and starts it on a fresh PTY
	// cols × rows. id names the relay, for labels; workspaceID is "" for a
	// fleet-wide kind. Cancelling ctx abandons a launch that has not yet
	// started the program.
	Launch(ctx context.Context, id, workspaceID string, cols, rows int) (*Proc, error)
	// Remove removes everything Launch made for id; the local process has
	// ended. killed says Drydock killed it rather than it exiting by
	// itself. Idempotent.
	Remove(ctx context.Context, id string, killed bool) error
}

// Defaults, each configurable on Manager.
const (
	// DefaultIdle ends a relay nobody has typed into or resized for this
	// long. Long enough to sign in at claude.ai in another tab and come back.
	DefaultIdle = 15 * time.Minute
	// DefaultMaxPerOwner bounds the relays one auth session holds. Under
	// the shared layout there is one key, so it is never reached until
	// stage 2's per-workspace kind.
	DefaultMaxPerOwner = 2
	// DefaultRecheck is how often a running relay asks whether its owner's
	// auth session still holds (OwnerAlive), stream or no stream.
	DefaultRecheck = 30 * time.Second
	// DefaultCols × DefaultRows is the PTY until the page says its size.
	DefaultCols = 80
	DefaultRows = 24
)

// MaxInput is the most one Input may carry: a line or text longer is
// ErrBacklog.
const MaxInput = 16 << 10

// Size bounds, for Open and Resize.
const (
	MinCols, MaxCols = 10, 500
	MinRows, MaxRows = 4, 200
)

const (
	// enterPause is a line's gap between its text and its CR.
	enterPause = 60 * time.Millisecond
	// inQueue bounds input not yet written.
	inQueue = 256
	// maxInput bounds one write (MaxInput).
	maxInput = MaxInput
	// killWait is how long a killed process is given to be reaped.
	killWait = 5 * time.Second
	// RemoveTimeout bounds the Launcher's Remove, owed after a shutdown. A
	// Launcher's own wait inside Remove must fit it (internal/login's
	// settleFitsTheRelay).
	RemoveTimeout = 15 * time.Second
	// emitTimeout bounds writing one event, owed after a shutdown.
	emitTimeout = 5 * time.Second
	// ownerAliveTimeout bounds one OwnerAlive; one that runs out is no
	// verdict, and the relay runs on to the next recheck.
	ownerAliveTimeout = 5 * time.Second
)

// EndBound is the longest one relay's end can take once shutdown has cut it
// off, which the server's shutdown wait must hold (internal/server's
// terminalFits). One of: the kill's wait for a running program, or — for a
// launch abandoned before it had one — its cancelled docker commands winding
// down (subproc's WaitDelay); then the Launcher's Remove, plus a WaitDelay
// for a docker command still running when its bound fires; then the
// announcement. OnEnd's own work is the callee's to bound.
const EndBound = max(killWait, subproc.DefaultWaitDelay) + RemoveTimeout + subproc.DefaultWaitDelay + emitTimeout

// Keys are the named keys Input accepts: the key row of Spike 11's page.
// The four arrows are their final byte; Input prefixes ESC [ or, in the
// program's application cursor mode, ESC O.
var Keys = map[string]string{
	"enter": "\r", "esc": "\x1b", "tab": "\t", "backtab": "\x1b[Z", "backspace": "\x7f",
	"ctrl-c": "\x03", "ctrl-d": "\x04", "ctrl-l": "\x0c", "ctrl-r": "\x12", "ctrl-o": "\x0f",
	"up": "A", "down": "B", "right": "C", "left": "D",
	"pgup": "\x1b[5~", "pgdn": "\x1b[6~",
}

// Manager holds every open relay.
type Manager struct {
	// Launchers is what runs each Kind. A Kind with none is ErrNoKind.
	Launchers map[Kind]Launcher
	Events    *events.Log
	Clock     sys.Clock
	// Random makes relay ids. Nil is crypto/rand.
	Random      io.Reader
	Idle        time.Duration
	MaxPerOwner int
	// Logf is the service log: lifecycle sentences, never a byte of the
	// stream or of input.
	Logf func(string, ...any)
	// OnEnd, when set, is called with the final View once the end is
	// announced, under the relay's context (which may have ended: the
	// callee bounds its own work).
	OnEnd func(ctx context.Context, v View)
	// OwnerAlive, when set, is asked every Recheck while a relay runs
	// whether its owner's auth session still holds; one that does not ends
	// the relay (signed_out). It covers every way a session ends that the
	// sign-out route never sees — `drydock passwd`, an expiry — whether or
	// not a screen stream is open. An error is no verdict: the relay runs on.
	OwnerAlive func(ctx context.Context, owner string) (bool, error)
	// Recheck is OwnerAlive's interval; zero is DefaultRecheck.
	Recheck time.Duration

	mu    sync.Mutex
	g     *life.Group
	terms map[string]*relay

	// afterLaunch is a test's seam: run between a launch that started the
	// program and drive (export_test.go).
	afterLaunch func()
	// noBareLinks is a test's seam: each relay's Screen finds no bare URLs
	// (export_test.go).
	noBareLinks bool
}

// Start runs the manager's relays under g until g stops; each relay and its
// helpers are g's goroutines, so g's Stop ends every relay (shutdown) and
// g's Wait waits for those ends.
func (m *Manager) Start(g *life.Group) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.g != nil {
		return errors.New("terminal: already started")
	}
	m.g = g
	return nil
}

func (m *Manager) logf(f string, a ...any) {
	if m.Logf != nil {
		m.Logf(f, a...)
	}
}

func (m *Manager) idle() time.Duration {
	if m.Idle > 0 {
		return m.Idle
	}
	return DefaultIdle
}

// ValidID reports whether s could be a relay id: 24 lowercase hex.
func ValidID(s string) bool {
	if len(s) != 24 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}

func (m *Manager) newID() (string, error) {
	r := m.Random
	if r == nil {
		r = rand.Reader
	}
	var b [12]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

// relay is one open terminal.
type relay struct {
	m        *Manager
	owner    string
	key      string
	launcher Launcher
	view     View // guarded by m.mu

	begun     chan struct{}
	closeReq  chan Reason // buffered 1: the first reason wins
	closeOnce sync.Once
	done      chan struct{}

	mu     sync.Mutex // guards what follows
	proc   *Proc
	screen *Screen
	in     chan []byte // a nil entry is a line's pause
	// failSentence is a failed launch's own sentence (Sentencer), if any.
	failSentence string
	// writeDone is closed when the writer has stopped; finish waits for it
	// after closing the master.
	writeDone chan struct{}
	changed   chan struct{}
	last      time.Time // the last input or resize
	cols      int
	rows      int
}

// OpenRequest is what Open needs.
type OpenRequest struct {
	// Owner is the auth session that opens the relay; only it may watch,
	// type into, resize or close it. Never shown or announced.
	Owner string
	Kind  Kind
	// WorkspaceID is "" for a fleet-wide kind.
	WorkspaceID string
	Cols, Rows  int
}

func key(k Kind, ws string) string { return string(k) + "/" + ws }

// Open starts a relay and returns its first View, already announced as
// terminal.opened. A key already held is ErrInProgress with that relay's
// View: its owner re-attaches, and another session may End it (Close).
func (m *Manager) Open(ctx context.Context, req OpenRequest) (View, error) {
	if req.Owner == "" {
		return View{}, ErrNotFound
	}
	if req.Cols == 0 && req.Rows == 0 {
		req.Cols, req.Rows = DefaultCols, DefaultRows
	}
	if !sizeOK(req.Cols, req.Rows) {
		return View{}, ErrBadSize
	}
	l, ok := m.Launchers[req.Kind]
	if !ok || l == nil {
		return View{}, ErrNoKind
	}
	id, err := m.newID()
	if err != nil {
		return View{}, err
	}
	k := key(req.Kind, req.WorkspaceID)
	now := m.Clock.Now().UTC()
	m.mu.Lock()
	if m.g == nil {
		m.mu.Unlock()
		return View{}, ErrNotStarted
	}
	held := 0
	for _, t := range m.terms {
		if t.key == k {
			v := t.view
			m.mu.Unlock()
			return v, ErrInProgress
		}
		if t.owner == req.Owner {
			held++
		}
	}
	max := m.MaxPerOwner
	if max <= 0 {
		max = DefaultMaxPerOwner
	}
	if held >= max {
		m.mu.Unlock()
		return View{}, ErrTooMany
	}
	t := &relay{m: m, owner: req.Owner, key: k, launcher: l,
		begun: make(chan struct{}), closeReq: make(chan Reason, 1), done: make(chan struct{}),
		changed: make(chan struct{}), last: m.Clock.Now(), cols: req.Cols, rows: req.Rows,
		view: View{ID: id, Kind: req.Kind, State: Starting, StartedAt: now, Message: message(req.Kind, Starting, "", nil)}}
	if req.WorkspaceID != "" {
		ws := req.WorkspaceID
		t.view.WorkspaceID = &ws
	}
	// Under m.mu, so a relay is listed only if its goroutine runs in the
	// group: once the group is stopping nothing opens.
	if err := m.g.TryGo("terminal "+id, t.run); err != nil {
		m.mu.Unlock()
		return View{}, ErrShutdown
	}
	if m.terms == nil {
		m.terms = map[string]*relay{}
	}
	m.terms[id] = t
	v := t.view
	m.mu.Unlock()
	// Before the 202, and before the relay does anything, so no later
	// state can reach the stream first.
	m.emit(ctx, events.KindTerminalOpened, v)
	close(t.begun)
	m.logf("drydock: terminal %s (%s) opened", id, req.Kind)
	return v, nil
}

func sizeOK(cols, rows int) bool {
	return cols >= MinCols && cols <= MaxCols && rows >= MinRows && rows <= MaxRows
}

// find returns owner's relay id.
func (m *Manager) find(id, owner string) (*relay, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	t, ok := m.terms[id]
	if !ok || owner == "" || t.owner != owner {
		return nil, ErrNotFound
	}
	return t, nil
}

// Current is owner's open relays.
func (m *Manager) Current(owner string) []View {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []View
	for _, t := range m.terms {
		if owner != "" && t.owner == owner {
			out = append(out, t.view)
		}
	}
	return out
}

// Live reports whether a relay of kind k for workspace ws is open: begun
// and not yet ended (an ended relay has left the registry before its OnEnd
// runs).
func (m *Manager) Live(k Kind, ws string) bool {
	kk := key(k, ws)
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, t := range m.terms {
		if t.key == kk {
			return true
		}
	}
	return false
}

// Listed is a relay as the list route shows it: its View, and whether the
// asking session opened it (Mine), which only that session can watch.
type Listed struct {
	View
	Mine bool `json:"mine"`
}

// List is every open relay, each marked for whether asker opened it. Any
// session may End any of them; only its owner may watch one.
func (m *Manager) List(asker string) []Listed {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := []Listed{}
	for _, t := range m.terms {
		out = append(out, Listed{View: t.view, Mine: asker != "" && t.owner == asker})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].StartedAt.Before(out[j].StartedAt) })
	return out
}

// Close ends relay id. Any auth session may End a relay, never watch or
// type into another's: Drydock has one operator, and a sign-in left open on
// a phone in a pocket must not hold every other device's *Sign in* until it
// idles out.
func (m *Manager) Close(id, by string) error {
	m.mu.Lock()
	t, ok := m.terms[id]
	m.mu.Unlock()
	if !ok || by == "" {
		return ErrNotFound
	}
	t.end(ReasonClosed)
	return nil
}

// CloseOwner ends every relay owner opened: its auth session has ended.
func (m *Manager) CloseOwner(owner string) {
	m.mu.Lock()
	var ts []*relay
	for _, t := range m.terms {
		if owner != "" && t.owner == owner {
			ts = append(ts, t)
		}
	}
	m.mu.Unlock()
	for _, t := range ts {
		t.end(ReasonSignedOut)
	}
}

// CloseWorkspace ends every relay of workspace ws, whoever opened it: the
// workspace is stopping, rebuilding or going, and its container with it.
func (m *Manager) CloseWorkspace(ws string) {
	if ws == "" {
		return
	}
	m.mu.Lock()
	var ts []*relay
	for _, t := range m.terms {
		if t.view.WorkspaceID != nil && *t.view.WorkspaceID == ws {
			ts = append(ts, t)
		}
	}
	m.mu.Unlock()
	for _, t := range ts {
		t.end(ReasonWorkspace)
	}
}

// CloseAllOwners ends every relay: every auth session has ended.
func (m *Manager) CloseAllOwners() {
	m.mu.Lock()
	ts := make([]*relay, 0, len(m.terms))
	for _, t := range m.terms {
		ts = append(ts, t)
	}
	m.mu.Unlock()
	for _, t := range ts {
		t.end(ReasonSignedOut)
	}
}

func (t *relay) end(r Reason) {
	t.closeOnce.Do(func() { t.closeReq <- r })
}

// Input is one thing typed: exactly one of Line, Text or Key.
type Input struct {
	// Line is text and then Enter (CR, after a pause).
	Line []byte
	// Text is text with no Enter.
	Text []byte
	// Key is one of Keys' names.
	Key string
}

// Input types in into owner's relay. The bytes are the caller's and are
// read, never kept: the relay writes copies and zeroes them.
func (m *Manager) Input(id, owner string, in Input) error {
	t, err := m.find(id, owner)
	if err != nil {
		return err
	}
	var parts [][]byte
	n := 0
	for _, f := range []bool{in.Line != nil, in.Text != nil, in.Key != ""} {
		if f {
			n++
		}
	}
	if n != 1 {
		return ErrBadInput
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.proc == nil {
		if t.ended() {
			return ErrEnded
		}
		return ErrNotRunning
	}
	switch {
	case in.Line != nil:
		if len(in.Line) > maxInput {
			return ErrBacklog
		}
		parts = [][]byte{in.Line, nil, []byte("\r")}
	case in.Text != nil:
		if len(in.Text) > maxInput {
			return ErrBacklog
		}
		parts = [][]byte{in.Text}
	default:
		k, ok := Keys[in.Key]
		if !ok {
			return ErrBadKey
		}
		if len(k) == 1 && k[0] >= 'A' && k[0] <= 'D' {
			if t.screen.AppCursor() {
				k = "\x1bO" + k
			} else {
				k = "\x1b[" + k
			}
		}
		parts = [][]byte{[]byte(k)}
	}
	if cap(t.in)-len(t.in) < len(parts) {
		return ErrBacklog
	}
	for _, p := range parts {
		if p == nil {
			t.in <- nil
			continue
		}
		if len(p) == 0 {
			continue
		}
		t.in <- append([]byte(nil), p...)
	}
	t.last = m.Clock.Now()
	return nil
}

// Resize changes owner's relay's terminal size.
func (m *Manager) Resize(id, owner string, cols, rows int) error {
	if !sizeOK(cols, rows) {
		return ErrBadSize
	}
	t, err := m.find(id, owner)
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended() {
		return ErrEnded
	}
	t.cols, t.rows = cols, rows
	t.last = m.Clock.Now()
	if t.screen != nil {
		t.screen.Resize(cols, rows)
	}
	if t.proc != nil {
		if err := pty.SetSize(t.proc.Master, cols, rows); err != nil {
			return err
		}
	}
	t.notify()
	return nil
}

// ended reports whether the relay has ended. With t.mu held or not.
func (t *relay) ended() bool {
	select {
	case <-t.done:
		return true
	default:
		return false
	}
}

func (t *relay) notify() { // t.mu held
	close(t.changed)
	t.changed = make(chan struct{})
}

// Frame is one rendered update.
type Frame struct {
	Terminal View `json:"terminal"`
	// Screen is nil before the program starts and after it ends.
	Screen *Snapshot `json:"screen"`
}

// Watcher reads one relay's frames. It holds the relay itself, so the frame
// after the end is still readable once the relay has left the manager.
type Watcher struct{ t *relay }

// Watch is owner's view of relay id.
func (m *Manager) Watch(id, owner string) (*Watcher, error) {
	t, err := m.find(id, owner)
	if err != nil {
		return nil, err
	}
	return &Watcher{t: t}, nil
}

// Next returns the current frame and a channel closed at the next change.
// The scrollback is included only when its version differs from sbv. Once
// the relay has ended the frame carries no screen, and the channel is one
// that never closes: there is nothing more.
func (w *Watcher) Next(sbv int) (Frame, <-chan struct{}) {
	t := w.t
	t.mu.Lock()
	defer t.mu.Unlock()
	t.m.mu.Lock()
	v := t.view
	t.m.mu.Unlock()
	f := Frame{Terminal: v}
	if v.State == Ended {
		return f, nil
	}
	if t.screen != nil {
		s := t.screen.Snapshot(sbv)
		f.Screen = &s
	}
	return f, t.changed
}

// Done is closed once the relay has ended and announced it.
func (w *Watcher) Done() <-chan struct{} { return w.t.done }

// emit announces v. Owed whether or not the context it was made under has
// ended, so it is written under sys.Cleanup.
func (m *Manager) emit(ctx context.Context, kind events.Kind, v View) {
	if m.Events == nil {
		return
	}
	ectx, cancel := sys.Cleanup(ctx, m.Clock, emitTimeout)
	defer cancel()
	level := events.Info
	if v.Reason != nil && *v.Reason == ReasonFailed {
		level = events.Warn
	}
	ws := ""
	if v.WorkspaceID != nil {
		ws = *v.WorkspaceID
	}
	if _, err := m.Events.Emit(ectx, ws, level, kind, v.Message, map[string]any{"terminal": v}); err != nil {
		m.logf("drydock: terminal %s: recording %s: %v", v.ID, kind, err)
	}
}

// message is the sentence for a relay's state. Never built from the stream.
// code is a natural end's exit code, nil for any other end.
func message(k Kind, s State, r Reason, code *int) string {
	what := "The terminal"
	switch k {
	case KindSignIn:
		what = "The sign-in terminal"
	case KindSession:
		what = "The session view"
	}
	switch s {
	case Starting:
		switch k {
		case KindSignIn:
			return "Starting Claude Code to sign in. Follow its prompts, then type /exit."
		case KindSession:
			return "Attaching to the Claude Code session."
		}
		return "Starting the terminal."
	case Running:
		return what + " is running."
	}
	switch r {
	case ReasonExited:
		if k == KindSignIn && code != nil {
			switch *code {
			case ExitTakenOver:
				return "This sign-in was ended from a terminal in the workspace's container."
			case ExitDeclined:
				return what + " ended: another sign-in is running in this workspace, and it was left running."
			case ExitUsage, ExitNoCommand:
				return "Rebuild the workspace to update its Drydock Feature."
			}
		}
		if k == KindSession {
			return what + " ended: the session is gone, or there was none."
		}
		return what + " ended: Claude Code exited."
	case ReasonClosed:
		return what + " was closed."
	case ReasonSignedOut:
		return what + " was closed: the device that opened it signed out."
	case ReasonIdle:
		return what + " was closed after nothing was typed for a while."
	case ReasonShutdown:
		return what + " was closed: Drydock shut down."
	case ReasonFailed:
		return what + " could not start."
	case ReasonWorkspace:
		return what + " was closed: its workspace is stopping or going."
	}
	return what + " ended."
}

// run is the relay: one goroutine in the manager's group, whose context its
// Stop ends.
func (t *relay) run(ctx context.Context) {
	m := t.m
	<-t.begun
	proc, why, killed := t.launch(ctx)
	if proc != nil && m.afterLaunch != nil {
		m.afterLaunch()
	}
	if proc != nil {
		why = t.drive(ctx, proc)
		killed = proc.kill(m.Clock, killWait)
	}
	t.finish(ctx, proc, why, killed)
}

// launch starts the program, abandoning it on a close or shutdown, and says
// whether it killed what an abandoned launch had started.
func (t *relay) launch(ctx context.Context) (*Proc, Reason, bool) {
	m := t.m
	lctx, abandon := context.WithCancel(ctx)
	defer abandon()
	type launched struct {
		p   *Proc
		err error
	}
	lc := make(chan launched, 1)
	ws := ""
	if t.view.WorkspaceID != nil {
		ws = *t.view.WorkspaceID
	}
	t.mu.Lock()
	cols, rows := t.cols, t.rows
	t.mu.Unlock()
	if err := m.g.TryGo("terminal launch "+t.view.ID, func(context.Context) {
		p, err := t.launcher.Launch(lctx, t.view.ID, ws, cols, rows)
		lc <- launched{p, err}
	}); err != nil {
		return nil, ReasonShutdown, false
	}
	var why Reason
	select {
	case l := <-lc:
		if l.err != nil {
			m.logf("drydock: terminal %s: the program did not start: %v", t.view.ID, l.err)
			var s Sentencer
			if errors.As(l.err, &s) {
				t.mu.Lock()
				t.failSentence = s.Sentence()
				t.mu.Unlock()
			}
			return nil, ReasonFailed, false
		}
		return l.p, "", false
	case why = <-t.closeReq:
	case <-ctx.Done():
		why = ReasonShutdown
	}
	abandon()
	killed := false
	if l := <-lc; l.p != nil {
		killed = l.p.kill(m.Clock, killWait)
		l.p.Master.Close()
	}
	return nil, why, killed
}

// drive runs the program until it exits or the relay is ended.
func (t *relay) drive(ctx context.Context, p *Proc) Reason {
	m := t.m
	t.mu.Lock()
	// The size may have changed while the program was starting.
	if c, r, err := pty.Size(p.Master); err == nil && (c != t.cols || r != t.rows) {
		pty.SetSize(p.Master, t.cols, t.rows)
	}
	t.in = make(chan []byte, inQueue)
	in := t.in
	t.screen = NewScreen(t.cols, t.rows, func(b []byte) {
		// Called with the screen's lock held: never block.
		select {
		case in <- append([]byte(nil), b...):
		default:
		}
	})
	t.screen.noBareLinks = m.noBareLinks
	t.proc = p
	t.notify()
	t.mu.Unlock()
	t.m.mu.Lock()
	t.view.State, t.view.Message = Running, message(t.view.Kind, Running, "", nil)
	t.m.mu.Unlock()

	readDone := make(chan struct{})
	writeStop := make(chan struct{})
	writeDone := make(chan struct{})
	// Either helper refused means the group is stopping: shut down, and
	// let run kill the program. Never wait on a reader that never started.
	if err := m.g.TryGo("terminal read "+t.view.ID, func(context.Context) { t.read(p, readDone) }); err != nil {
		return ReasonShutdown
	}
	if err := m.g.TryGo("terminal write "+t.view.ID, func(context.Context) { t.write(p, in, writeStop, writeDone) }); err != nil {
		return ReasonShutdown
	}
	// The writer is told to stop here and waited for in finish, after the
	// master is closed: a write to a program that reads nothing blocks once
	// the PTY's buffer is full, and only the close releases it (the master
	// is registered with Go's poller).
	t.mu.Lock()
	t.writeDone = writeDone
	t.mu.Unlock()
	defer close(writeStop)

	// wait is for the other half of an end (the stream's last bytes after
	// an exit, or the exit after the stream ends); a close or shutdown
	// still wins, so run can always kill.
	wait := func(c <-chan struct{}, why Reason) Reason {
		select {
		case <-c:
			return why
		case r := <-t.closeReq:
			return r
		case <-ctx.Done():
			return ReasonShutdown
		}
	}
	for {
		t.mu.Lock()
		left := m.idle() - m.Clock.Since(t.last)
		t.mu.Unlock()
		if left <= 0 {
			return ReasonIdle
		}
		idle, stopIdle := sys.NewTimer(m.Clock, left)
		var recheck <-chan time.Time
		stopRecheck := func() {}
		if m.OwnerAlive != nil {
			every := m.Recheck
			if every <= 0 {
				every = DefaultRecheck
			}
			recheck, stopRecheck = sys.NewTimer(m.Clock, every)
		}
		stop := func() { stopIdle(); stopRecheck() }
		select {
		case <-idle:
			stopRecheck()
			continue
		case <-recheck:
			stopIdle()
			actx, cancel := sys.WithTimeout(ctx, m.Clock, ownerAliveTimeout)
			alive, err := m.OwnerAlive(actx, t.owner)
			cancel()
			if err == nil && !alive {
				return ReasonSignedOut
			}
			continue
		case <-p.Exited():
			stop()
			// The stream's last bytes are the program's last words.
			return wait(readDone, ReasonExited)
		case <-readDone:
			stop()
			return wait(p.Exited(), ReasonExited)
		case why := <-t.closeReq:
			stop()
			return why
		case <-ctx.Done():
			stop()
			return ReasonShutdown
		}
	}
}

// read feeds the PTY's stream to the screen until it ends.
func (t *relay) read(p *Proc, done chan<- struct{}) {
	defer close(done)
	buf := make([]byte, 32<<10)
	defer wipe(buf)
	for {
		n, err := p.Master.Read(buf)
		if n > 0 {
			t.mu.Lock()
			if t.screen != nil {
				t.screen.Write(buf[:n])
				t.notify()
			}
			t.mu.Unlock()
			wipe(buf[:n])
		}
		if err != nil {
			return
		}
	}
}

// write types the queue into the PTY, zeroing each buffer once written.
func (t *relay) write(p *Proc, in chan []byte, stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)
	defer func() {
		// Whatever was never written is zeroed too.
		for {
			select {
			case b := <-in:
				wipe(b)
			default:
				return
			}
		}
	}()
	for {
		select {
		case b := <-in:
			if b == nil {
				pause, cancel := sys.NewTimer(t.m.Clock, enterPause)
				select {
				case <-pause:
				case <-stop:
					cancel()
					return
				}
				continue
			}
			_, err := p.Master.Write(b)
			wipe(b)
			if err != nil {
				return
			}
		case <-stop:
			return
		}
	}
}

// finish wipes the screen, removes what the launcher made, and only then
// announces the end.
func (t *relay) finish(ctx context.Context, p *Proc, why Reason, killed bool) {
	m := t.m
	t.mu.Lock()
	if t.screen != nil {
		t.screen.Wipe()
		t.screen = nil
	}
	t.proc = nil
	// Input queued after the writer stopped was never written: zeroed.
	for t.in != nil && len(t.in) > 0 {
		wipe(<-t.in)
	}
	wd := t.writeDone
	t.mu.Unlock()
	if p != nil {
		p.Master.Close()
	}
	if wd != nil {
		<-wd
	}
	rctx, cancel := sys.Cleanup(ctx, m.Clock, RemoveTimeout)
	if err := t.launcher.Remove(rctx, t.view.ID, killed); err != nil {
		m.logf("drydock: terminal %s: removing what it started: %v", t.view.ID, err)
	}
	cancel()

	now := m.Clock.Now().UTC()
	m.mu.Lock()
	t.view.State = Ended
	t.view.EndedAt = &now
	r := why
	t.view.Reason = &r
	if why == ReasonExited && p != nil && !killed {
		code := p.code
		t.view.ExitCode = &code
	}
	t.view.Message = message(t.view.Kind, Ended, why, t.view.ExitCode)
	t.mu.Lock()
	if why == ReasonFailed && t.failSentence != "" {
		t.view.Message = t.failSentence
	}
	t.mu.Unlock()
	v := t.view
	delete(m.terms, t.view.ID)
	m.mu.Unlock()

	m.emit(ctx, events.KindTerminalEnded, v)
	m.logf("drydock: terminal %s ended (%s)", v.ID, why)
	t.mu.Lock()
	close(t.done)
	t.notify()
	t.mu.Unlock()
	if m.OnEnd != nil {
		m.OnEnd(ctx, v)
	}
}

func wipe(b []byte) {
	for i := range b {
		b[i] = 0
	}
}
