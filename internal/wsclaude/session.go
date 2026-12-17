package wsclaude

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/krelinga/drydock/internal/container"
	"github.com/krelinga/drydock/internal/events"
	"github.com/krelinga/drydock/internal/life"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/terminal"
	"github.com/krelinga/drydock/internal/workspace"
)

// The session (per-workspace-claude design, *What the operator does*): one
// conversation per workspace, the Feature's drydock-session wrapper in the
// tmux session drydock, started, ended and restarted by the operator's
// presses — each a provisioner job — and observed every ObserveInterval.

// Bounds, on the injected clock.
const (
	// ObserveInterval is how often every running workspace's session is
	// read (*Operations*: every 15 s).
	ObserveInterval = 15 * time.Second
	// ObserveTimeout bounds one observation's exec.
	ObserveTimeout = 20 * time.Second
	// StartTimeout bounds New's and Restart's tmux new-session.
	StartTimeout = time.Minute
	// EndWait is how long End gives the wrapper, after its SIGTERM, to end
	// its session — claude archiving its app session — before the tmux
	// session is killed; EndTimeout bounds End's exec as a whole.
	EndWait    = 15
	EndTimeout = 45 * time.Second
	// endStartingTimeout bounds the write that ends a start's announcement
	// when its own settling write could not (sys.Cleanup).
	endStartingTimeout = 10 * time.Second
)

// Refusals of a session press, made before a job is admitted.
var (
	// ErrNotSignedIn: New and Restart need `auth status` to have said
	// signed_in — loggedIn with an orgId — or --remote-control would be
	// ignored silently (Spike 06 #8).
	ErrNotSignedIn = errors.New("wsclaude: the workspace's Claude Code is not signed in")
	// ErrSessionRunning: New while a session is running, backing off or
	// parked: one at a time.
	ErrSessionRunning = errors.New("wsclaude: a session is already running")
	// ErrNoSession: Restart of a workspace that never had a New session.
	ErrNoSession = errors.New("wsclaude: the workspace has no session to restart")
	// ErrRunChanged: the session start after a Sign in, refused because
	// the workspace has moved (stopped, started, rebuilt) since the sign-in
	// ended (decision 10).
	ErrRunChanged = errors.New("wsclaude: the workspace has stopped, started or rebuilt since the sign-in ended")
	// ErrSignInRunning: the session start after a Sign in, withheld in its
	// job because a sign-in is running in the workspace (a live relay, or
	// the container's `drydock signin --probe` not answering 0). Its job
	// ends withheld (workspace.ErrJobWithheld), not ok and not failed.
	ErrSignInRunning = fmt.Errorf("wsclaude: a sign-in is running in the workspace: %w", workspace.ErrJobWithheld)
	// ErrSignInUnknown: the same withheld start when the probe timed out or
	// failed, so Drydock cannot tell whether a sign-in is running: withheld
	// as well (a probe refuses rather than guesses), saying so truthfully.
	ErrSignInUnknown = fmt.Errorf("wsclaude: could not tell whether a sign-in is running in the workspace: %w", workspace.ErrJobWithheldUnsure)
)

// Session kinds, as the provisioner's job kinds name them.
const (
	JobSessionNew     = "session_new"
	JobSessionEnd     = "session_end"
	JobSessionRestart = "session_restart"
)

// Sessions runs the session presses' bodies and observes every running
// workspace's session. Set the fields, then Start it.
type Sessions struct {
	Workspaces *workspace.Store
	Clock      sys.Clock
	Random     io.Reader
	// Spec is how to exec into the workspace's container (provision's
	// SessionSpec). Containers is read per call (a test's seam).
	Spec       func(ctx context.Context, id string) (container.SessionSpec, error)
	Containers *container.Manager
	// Paused reports whether the workspace's container is paused, before an
	// observation; nil observes every running workspace.
	Paused func(ctx context.Context, id string) (bool, error)
	Logf   func(string, ...any)
	// SignInLive reports whether a sign-in relay of this process is live
	// for the workspace (terminal.Manager's Live); nil is none.
	SignInLive func(id string) bool
	// ProbeTimeout bounds the session start after a Sign in's probe; zero
	// is DefaultTimeout, the sign-in check's (and its pause probe's) bound.
	ProbeTimeout time.Duration

	c life.Coalescer[struct{}, struct{}]
	// mu orders a press's settling write against an observation's: settled
	// counts each workspace's settled presses, and an observation that
	// began before the count moved is dropped.
	mu      sync.Mutex
	settled map[string]uint64
}

func (s *Sessions) logf(f string, a ...any) {
	if s.Logf != nil {
		s.Logf(f, a...)
	}
}

// Start runs the observation worker under g: every ObserveInterval, every
// running workspace. Call it once.
func (s *Sessions) Start(g *life.Group) error {
	s.c.Work = s.sweep
	s.c.Clock = s.Clock
	s.c.Interval = ObserveInterval
	return s.c.Start(g, "claude session observations")
}

// Allowed is a press's refusal, if any, read before its job: New and
// Restart need the workspace signed in; New, no session live; Restart, a
// session it can resume. End is always allowed (it ends nothing when there
// is nothing).
func (s *Sessions) Allowed(ctx context.Context, id, kind string) error {
	if kind == JobSessionEnd {
		return nil
	}
	v, err := s.Workspaces.View(ctx, id)
	if err != nil {
		return err
	}
	c := v.Claude
	if c == nil || c.SignIn == nil || *c.SignIn != "signed_in" {
		return ErrNotSignedIn
	}
	live := c.Session != nil && (*c.Session == "running" || *c.Session == "backoff" || *c.Session == "parked")
	switch kind {
	case JobSessionNew:
		if live {
			return ErrSessionRunning
		}
	case JobSessionRestart:
		sid, err := s.Workspaces.ClaudeSessionID(ctx, id)
		if err != nil {
			return err
		}
		if sid == "" {
			return ErrNoSession
		}
	default:
		return fmt.Errorf("wsclaude: %q is not a session press", kind)
	}
	return nil
}

// Body is the job a press runs, by kind.
func (s *Sessions) Body(kind string) func(ctx context.Context, id string) error {
	switch kind {
	case JobSessionNew:
		return s.New
	case JobSessionEnd:
		return s.End
	case JobSessionRestart:
		return s.Restart
	}
	return nil
}

// New starts a new conversation: a fresh uuid stored on the row, then the
// wrapper in tmux by argv — `tmux new-session -d -s drydock --
// drydock-session <uuid> <name>` — with no secret in its argv or any tmux
// -e: the wrapper fetches them inside the pane. The name is the
// repository's, which the app lists the session under.
func (s *Sessions) New(ctx context.Context, id string) error {
	uuid, err := newUUID(s.Random)
	if err != nil {
		return s.fail(ctx, id, "Drydock could not make the session's id.", err)
	}
	return s.start(ctx, id, &uuid)
}

// Jobs is the provisioner's one door per workspace, as the session start
// after a Sign in goes through it (provision.SessionJobFrom).
type Jobs interface {
	SessionJobFrom(ctx context.Context, id, kind, source string, allowed func(ctx context.Context, id string) error,
		body func(ctx context.Context, id string) error) error
}

// AfterSignIn starts the workspace's session after its Sign in ended
// signed in (per-workspace-claude design, decision 19), as if New session
// had been pressed: the same job kind (JobSessionNew), the same gate
// (Allowed — signed_in with an organization, no session running, backing
// off or parked), read under the provisioner's lock once the workspace is
// known to be running and free, and the same body (New) with its failure
// sentences — through jobs, so it never races a stop, a rebuild, a delete
// or a press. Its workspace.job end carries events.SourceAfterSignIn, and
// its first act announces the start (the view's session_starting), so the
// card shows it starting with no press of its own to mark it.
//
// It returns the door's refusal as is: the gate's (ErrNotSignedIn,
// ErrSessionRunning), provision's (not running, another job holding the
// workspace, shutting down). Each is the start not made, never owed: the
// job holding the workspace decides what it should be (a press, an End,
// a stop), and New session stays on the card.
//
// mark is the workspace's run when the sign-in ended (workspace.Store's
// RunMark), and the gate first requires it unmoved (ErrRunChanged): the
// check after a sign-in can run minutes later, behind a run in progress, by
// when the workspace may have been stopped and started, or rebuilt — and
// decision 10 says neither brings a session back by itself. Read under the
// provisioner's lock with no job holding the workspace, the mark cannot move
// between the gate and the job.
func (s *Sessions) AfterSignIn(ctx context.Context, jobs Jobs, id string, mark int64) error {
	return jobs.SessionJobFrom(ctx, id, JobSessionNew, events.SourceAfterSignIn,
		func(ctx context.Context, id string) error {
			now, err := s.Workspaces.RunMark(ctx, id)
			if err != nil {
				return err
			}
			if now != mark {
				return ErrRunChanged
			}
			return s.Allowed(ctx, id, JobSessionNew)
		},
		s.newAfterSignIn)
}

// newAfterSignIn is AfterSignIn's job: the start announced, then New, whose
// settling write ends the announcement; one that could not be written (the
// job cut off) is ended here, under a bound of its own, so no card shows a
// start that is over.
//
// Before all of that, the gate (signin-without-tmux design, *Decision 19's
// New waits*): no live sign-in relay for the workspace, and the container's
// `drydock signin --probe` answering 0 — else ErrSignInRunning (or
// ErrSignInUnknown, when the probe could not answer), with
// nothing announced. A Feature older than --probe (64, 127) has no lock to
// probe, and the relay check alone decides. It runs here, in the job, not in
// AfterSignIn's allowed, which runs under the provisioner's lock, where an
// exec would hold every other workspace's door.
func (s *Sessions) newAfterSignIn(ctx context.Context, id string) error {
	if err := s.signInRunning(ctx, id); err != nil {
		return err
	}
	defer func() {
		cctx, cancel := sys.Cleanup(ctx, s.Clock, endStartingTimeout)
		defer cancel()
		if err := s.Workspaces.EndSessionStarting(cctx, id); err != nil {
			s.logf("drydock: workspace %s: ending the announced session start: %v", id, err)
		}
	}()
	if err := s.writeHow(ctx, id, workspace.ClaudeUpdate{}, workspace.ClaudeWrite{Always: true, StartingAfterSignIn: true}); err != nil && ctx.Err() == nil {
		s.logf("drydock: workspace %s: announcing the session start after Sign in: %v", id, err)
	}
	return s.New(ctx, id)
}

// signInRunning is newAfterSignIn's gate: nil when no sign-in is running
// that Drydock can see, ErrSignInRunning for a live relay or a probe
// answering anything but 0 (1, which is also drydock's refusal),
// ErrSignInUnknown for a probe that timed out or failed: a probe refuses rather than guesses. A cut-off job
// returns its context's error.
func (s *Sessions) signInRunning(ctx context.Context, id string) error {
	if s.SignInLive != nil && s.SignInLive(id) {
		return ErrSignInRunning
	}
	d := s.ProbeTimeout
	if d <= 0 {
		d = DefaultTimeout
	}
	pctx, cancel := sys.WithTimeout(ctx, s.Clock, d)
	defer cancel()
	code, err := s.probe(pctx, id)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch {
	case sys.TimedOut(pctx):
		s.logf("drydock: workspace %s: drydock signin --probe: timed out after %s", id, d)
		return ErrSignInUnknown
	case err != nil:
		s.logf("drydock: workspace %s: drydock signin --probe: %v", id, err)
		return ErrSignInUnknown
	case code == 0, oldFeature(code):
		return nil
	}
	return ErrSignInRunning
}

// probe runs `drydock signin --probe` in the workspace's container and
// returns its exit code.
func (s *Sessions) probe(ctx context.Context, id string) (int, error) {
	spec, err := s.Spec(ctx, id)
	if err != nil {
		return 0, err
	}
	cmd, err := s.Containers.ExecCmd(spec, ProbeArgv)
	if err != nil {
		return 0, err
	}
	res := s.Containers.Run.Run(ctx, cmd)
	return res.ExitCode, res.Err
}

// Restart is End, then the wrapper started again with the stored uuid: it
// resumes the newest conversation in the folder once that uuid's transcript
// exists (decision 12). What puts an update or a secret change into effect.
func (s *Sessions) Restart(ctx context.Context, id string) error {
	if err := s.end(ctx, id); err != nil && !errors.Is(err, container.ErrNoSession) {
		return s.fail(ctx, id, "Drydock could not end the session, so it did not start it again.", err)
	}
	return s.start(ctx, id, nil)
}

// End ends the session: SIGTERM to the wrapper, which forwards it to claude
// (archiving the app session cleanly), then the tmux session.
func (s *Sessions) End(ctx context.Context, id string) error {
	if err := s.end(ctx, id); err != nil && !errors.Is(err, container.ErrNoSession) {
		return s.fail(ctx, id, "Drydock could not end the session.", err)
	}
	return s.settle(ctx, id, nil)
}

// EndForStop is End for a stop, rebuild or delete: the same signal, never
// failing the action (the container step ends what is left), and saying
// what happened. It records `none` whatever the signal did — the container
// goes next, and the session with it — as a press does (settled, so an
// observation begun before it never writes `running` back), never reading
// the session again: a stopped workspace's card shows no live session and
// no *Restart to apply secret changes*, and the next start's New is not
// refused for a session that went with the container.
func (s *Sessions) EndForStop(ctx context.Context, id string) string {
	err := s.end(ctx, id)
	none, clear := "none", ""
	if werr := s.write(ctx, id, workspace.ClaudeUpdate{Session: &none, SessionDetail: &clear}); werr != nil && ctx.Err() == nil {
		s.logf("drydock: workspace %s: recording the ended session: %v", id, werr)
	}
	switch {
	case err == nil:
		return "Ended the Claude Code session, SIGTERM first, so its app session is archived."
	case errors.Is(err, container.ErrNoSession), errors.Is(err, container.ErrNotRunning):
		return "No Claude Code session was running."
	}
	s.logf("drydock: workspace %s: ending the session: %v", id, err)
	return "The Claude Code session could not be ended cleanly, so it ends with the container."
}

func (s *Sessions) end(ctx context.Context, id string) error {
	ectx, cancel := sys.WithTimeout(ctx, s.Clock, EndTimeout)
	defer cancel()
	return s.Containers.EndSession(ectx, id, EndWait)
}

// start runs the wrapper in tmux; uuid nil reuses the stored one.
func (s *Sessions) start(ctx context.Context, id string, uuid *string) error {
	if uuid == nil {
		sid, err := s.Workspaces.ClaudeSessionID(ctx, id)
		if err != nil || sid == "" {
			return s.fail(ctx, id, "The workspace has no session to restart: press New session.", err)
		}
		uuid = &sid
	}
	spec, err := s.Spec(ctx, id)
	if err != nil {
		return s.fail(ctx, id, "Drydock could not read the workspace.", err)
	}
	cmd, err := s.Containers.ExecCmd(spec, StartArgv(*uuid, sessionName(spec)))
	if err != nil {
		return s.fail(ctx, id, "Drydock could not start the session.", err)
	}
	var stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = io.Discard, &capWriter{b: &stderr, n: 4 << 10}
	sctx, cancel := sys.WithTimeout(ctx, s.Clock, StartTimeout)
	res := s.Containers.Run.Run(sctx, cmd)
	cancel()
	if res.Err != nil || res.ExitCode != 0 {
		s.logf("drydock: workspace %s: tmux new-session exited %d: %v: %s", id, res.ExitCode, res.Err, strings.TrimSpace(stderr.String()))
		return s.fail(ctx, id, "Drydock could not start the session in the workspace's container.",
			fmt.Errorf("tmux new-session exited %d: %v", res.ExitCode, res.Err))
	}
	now := s.Clock.Now()
	return s.settle(ctx, id, &workspace.ClaudeUpdate{SessionID: uuid, SessionStartedAt: &now})
}

// StartArgv is the session's tmux argv: no shell, no -e, no secret.
func StartArgv(uuid, name string) []string {
	return []string{"tmux", "new-session", "-d", "-s", container.TmuxSession, "--", "drydock-session", uuid, name}
}

// sessionName is the name the app lists the session under.
//
// It is the clone's folder name, recorded on the row at create
// (workspace.ClonePath): the repository's name with any leading character
// other than a letter or digit dropped. The wrapper passes it as `claude
// --remote-control "<name>"`, so a raw repository name starting with `-`
// would reach claude as an option; the folder's name never starts with one.
func sessionName(spec container.SessionSpec) string {
	name := filepath.Base(spec.Folder)
	if name == "" || name == "." || name == "/" || !startsAlnum(name) {
		return "workspace"
	}
	return name
}

func startsAlnum(s string) bool {
	r := []rune(s)[0]
	return unicode.IsLetter(r) || unicode.IsDigit(r)
}

// fail records the press's sentence and returns its error, so the job ends
// failed and the card says why.
func (s *Sessions) fail(ctx context.Context, id, sentence string, err error) error {
	if err == nil {
		err = errors.New(sentence)
	}
	s.settle(ctx, id, &workspace.ClaudeUpdate{SessionDetail: &sentence})
	return fmt.Errorf("%s: %w", sentence, err)
}

// settle observes the session now and records it, announced whether or not
// it changed, with u's changes and the detail cleared unless u sets one.
func (s *Sessions) settle(ctx context.Context, id string, u *workspace.ClaudeUpdate) error {
	up := workspace.ClaudeUpdate{}
	if u != nil {
		up = *u
	}
	if up.SessionDetail == nil {
		clear := ""
		up.SessionDetail = &clear
	}
	if obs, ok := s.observe(ctx, id); ok {
		up.Session, up.Version, up.VersionFallback = obs.Session, obs.Version, obs.VersionFallback
	}
	return s.write(ctx, id, up)
}

// write records up, announced, as a press's settling: the counter moves, so
// an observation begun before it drops what it read.
func (s *Sessions) write(ctx context.Context, id string, up workspace.ClaudeUpdate) error {
	return s.writeHow(ctx, id, up, workspace.ClaudeWrite{Always: true})
}

func (s *Sessions) writeHow(ctx context.Context, id string, up workspace.ClaudeUpdate, how workspace.ClaudeWrite) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err := s.Workspaces.UpdateClaude(ctx, id, up, how)
	if s.settled == nil {
		s.settled = map[string]uint64{}
	}
	s.settled[id]++
	return err
}

// settledSeq is how many presses have settled for the workspace.
func (s *Sessions) settledSeq(id string) uint64 {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.settled[id]
}

// observe reads the session, bounded; ok false when it could not.
func (s *Sessions) observe(ctx context.Context, id string) (workspace.ClaudeUpdate, bool) {
	octx, cancel := sys.WithTimeout(ctx, s.Clock, ObserveTimeout)
	defer cancel()
	if s.Paused != nil {
		if p, err := s.Paused(octx, id); err != nil || p {
			return workspace.ClaudeUpdate{}, false
		}
	}
	o, err := s.Containers.ObserveSession(octx, id)
	if err != nil {
		if ctx.Err() == nil && !errors.Is(err, container.ErrNotRunning) {
			s.logf("drydock: workspace %s: observing the session: %v", id, err)
		}
		return workspace.ClaudeUpdate{}, false
	}
	return fromObservation(o), true
}

// fromObservation reads an observation into the row's terms. The container
// wrote every byte, so nothing is trusted beyond its own card: an unknown
// state is unknown, a version is kept only as a short printable line.
func fromObservation(o container.SessionObservation) workspace.ClaudeUpdate {
	state := "none"
	if o.Up {
		state = "unknown"
		switch o.State {
		case "running", "backoff", "parked":
			state = o.State
		}
	}
	u := workspace.ClaudeUpdate{Session: &state}
	if v := printable(o.Version, 128); v != "" && v != "unknown" {
		u.Version = &v
		fallback := strings.HasPrefix(o.Which, "fallback ")
		u.VersionFallback = &fallback
	}
	return u
}

func printable(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) > n {
		return ""
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return ""
		}
	}
	return s
}

// sweep is one observation round: every running workspace, a few at once,
// each recorded only when it changed, marked periodic.
func (s *Sessions) sweep(ctx context.Context, _ []struct{}) (struct{}, error) {
	ws, err := s.Workspaces.List(ctx)
	if err != nil {
		return struct{}{}, err
	}
	slots := make(chan struct{}, DefaultParallel)
	var wg sync.WaitGroup
	for _, w := range ws {
		if ctx.Err() != nil {
			break
		}
		if w.State != workspace.Running {
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		go func(id string) {
			defer func() { <-slots; wg.Done() }()
			// An observation that began before a press settled says
			// nothing the press's own, later, reading did not: it is
			// dropped rather than written over it (a New's running read
			// back as none, or an End's none undone).
			began := s.settledSeq(id)
			u, ok := s.observe(ctx, id)
			if !ok || ctx.Err() != nil {
				return
			}
			s.mu.Lock()
			defer s.mu.Unlock()
			if s.settled[id] != began {
				return
			}
			if _, err := s.Workspaces.UpdateClaude(ctx, id, u, workspace.ClaudeWrite{Periodic: true}); err != nil && !errors.Is(err, workspace.ErrNotFound) {
				s.logf("drydock: workspace %s: recording its session: %v", id, err)
			}
		}(w.ID)
	}
	wg.Wait()
	return struct{}{}, nil
}

// newUUID is a random (version 4) UUID, lowercase, as the wrapper requires.
func newUUID(r io.Reader) (string, error) {
	var b [16]byte
	if _, err := io.ReadFull(r, b[:]); err != nil {
		return "", err
	}
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

type capWriter struct {
	b *bytes.Buffer
	n int
}

func (w *capWriter) Write(p []byte) (int, error) {
	if room := w.n - w.b.Len(); room > 0 {
		if len(p) > room {
			w.b.Write(p[:room])
		} else {
			w.b.Write(p)
		}
	}
	return len(p), nil
}

// ViewArgv is *View session*: the web terminal attached to the session.
// It is a tmux client like Sign in's (TmuxClient).
var ViewArgv = attachArgs(container.TmuxSession)

var _ terminal.Launcher = (*ViewLauncher)(nil)

// ViewLauncher is the terminal.KindSession launcher: ViewArgv (a TmuxClient
// attached to =drydock) by devcontainer exec in the workspace's running
// container.
// Its end never touches the session: a viewer leaving, idle or signed out,
// detaches; only End session ends the conversation.
type ViewLauncher struct {
	Workspaces *workspace.Store
	Spec       func(ctx context.Context, id string) (container.SessionSpec, error)
	Containers *container.Manager
}

// Launch implements terminal.Launcher.
func (l *ViewLauncher) Launch(ctx context.Context, id, workspaceID string, cols, rows int) (*terminal.Proc, error) {
	if workspaceID == "" {
		return nil, &LaunchError{Message: "View session is a workspace's: open it from its card.", Detail: "no workspace"}
	}
	w, err := l.Workspaces.Get(ctx, workspaceID)
	if err != nil {
		return nil, &LaunchError{Message: "The workspace is gone.", Detail: err.Error()}
	}
	if w.State != workspace.Running {
		return nil, &LaunchError{Message: "The session runs in the workspace's container, and the workspace is not running.", Detail: errNotRunning.Error()}
	}
	spec, err := l.Spec(ctx, workspaceID)
	if err != nil {
		return nil, &LaunchError{Message: "Drydock could not read the workspace.", Detail: err.Error()}
	}
	cmd, err := l.Containers.ExecCmd(spec, ViewArgv)
	if err != nil {
		return nil, &LaunchError{Message: "The session could not be opened.", Detail: err.Error()}
	}
	pty, ok := subproc.Underlying(l.Containers.Run).(subproc.PTYRunner)
	if !ok {
		return nil, &LaunchError{Message: "The session could not be opened.", Detail: "the runner cannot start a terminal"}
	}
	p, err := terminal.StartProc(pty, cmd, cols, rows)
	if err != nil {
		return nil, &LaunchError{Message: "The session could not be opened: Drydock could not run devcontainer exec.", Detail: err.Error()}
	}
	return p, nil
}

// Remove implements terminal.Launcher: nothing — the conversation outlives
// every viewer.
func (l *ViewLauncher) Remove(context.Context, string, bool) error { return nil }
