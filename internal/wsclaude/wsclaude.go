// Package wsclaude is the server's half of the per-workspace mode
// (per-workspace-claude design, stage 2): each workspace's own Claude Code,
// on its own config volume, signed in and run inside its own container.
//
// In this package so far:
//
//   - **The sign-in check** (Checker). `claude auth status --json`, run by
//     `devcontainer exec` in the workspace's container as its remote user —
//     through the Feature's shim, so the version the session would run — is
//     read by classify.ClassifySignIn and recorded on the workspace's row
//     (workspace.Store.SetClaudeSignIn: the row and its workspace.claude
//     event, one Commit). It runs at each start (§6 step 8 asks for it), after
//     each *Sign in* terminal ends, every Interval (six hours), and on *Check
//     now*; each ask is a request to one worker (a life.Coalescer in Serve's
//     group), never work under a caller's context. A run checks at most
//     Parallel workspaces at once, each exec bounded by Timeout on the
//     injected clock, so one wedged container costs its own slot for one
//     Timeout, never every other workspace's check a minute each. A check
//     that cannot run or whose output the classifier refuses records unknown
//     — but not over a workspace that stopped meanwhile, which keeps its last
//     state, dated. Only running workspaces are checked, and none whose
//     container is paused (Paused): Docker does not exec into a paused
//     container, so the check could only wait out its bound and say unknown
//     about a login that is still there, and the probe shares the exec's
//     bound. Every Interval, on the injected clock, a run sweeps every
//     running workspace — the interval's own run, or an asked one once the
//     sweep is due, so asks inside every window never postpone the others'
//     checks — and the checks nobody asked for carry events.SourcePeriodic,
//     which the activity feed leaves out. A check someone asked for always
//     settles: with its workspace.claude verdict, or, when it could record
//     none (a paused container, a workspace stopped before it ran), a
//     workspace.claude_checked event saying which. Boot asks for no run of its own: its resume of every running
//     workspace (provision's ResumeClaude, after reconciliation) asks for
//     each one's, so a row reconciliation is about to mark stopped is never
//     checked first. The container could fake its own answer, which harms
//     only its own card. The check after a Sign in ended (CheckAfterSignIn,
//     asked unless the terminal ended because its workspace is going:
//     StartsAfterSignIn) is the one whose signed_in verdict starts the
//     session (AfterSignIn, decision 19); no other check or verdict does.
//     The container's own `drydock signin` asks for the same check over its
//     broker socket (BrokerAnswers, broker's SIGNIN-ENDED; decision 20):
//     it only says its sign-in ended, and is spaced (SignInEnded: at most
//     one check per workspace per SignInEndedSpacing, the rest held, never
//     dropped), so a container asking in a loop cannot keep the worker busy.
//     BrokerAnswers also answers GET-CLAUDE, the recorded state.
//
//   - **Sign in** (SignInLauncher), the web terminal's signin kind for a
//     workspace (signin-without-tmux design): `devcontainer exec` on the
//     relay's PTY running the Feature's `drydock signin --web
//     <nonce>-<relay id>` (SignInArgv), no tmux between — plain interactive
//     `claude` in the workspace folder, on the workspace's own config, whose
//     first run (the theme, the login, the folder's trust) a human reads and
//     answers, then /exit. The command holds the workspace's one sign-in
//     lock: a terminal in the container asks before it takes over (the web
//     relay then ends 75), and one the page opens beside a terminal's asks
//     in the page, where typing y is the whole takeover (no button, no
//     route; declined, 73). The id's nonce is drawn once per process: every
//     end of the relay runs `drydock signin --end web-<nonce>-<relay id>`
//     (Remove, bounded by the relay), since a docker exec client can end
//     while the command it ran does not, and boot, after reconciliation and
//     before a running workspace's first check, ends an earlier process's
//     web sign-in and nothing else (EndOrphans, `--end-web-except <nonce>`,
//     a few workspaces at once, the whole pass under one bound).
//     A Feature older than --web ends 64 or 127, and the relay says to
//     rebuild the workspace: there is no tmux fallback (the owner's
//     decision). The check after a sign-in (AfterSignInEnd) is
//     CheckAfterSignIn for 0, claude's own codes, End and idle, and a plain
//     Check for 75, 73, 64 and 127, which press nothing. Only a running
//     workspace's.
//
//     The session start a Sign in sets off waits for no sign-in to be
//     running (Sessions' signInRunning, first in its job's body, before
//     anything is announced): none of this process's relays live for the
//     workspace (SignInLive), and the container's `drydock signin --probe`
//     answering 0 within ProbeTimeout on the injected clock (64 or 127, an
//     older Feature, leaves it to the relay check). Otherwise the job is
//     withheld (ErrSignInRunning, workspace.ErrJobWithheld: outcome
//     withheld, at info, not logged) — the sign-in still running ends in a
//     check of its own.
//
//     Every web-terminal tmux client (View session) starts with
//     TmuxClient's flags (fewer on a tmux before 3.2, which has no -T),
//     without which tmux (measured, 3.4, under docker exec's TERM=xterm and
//     no locale) draws Claude Code's symbols as `_`, its colours as eight,
//     and drops its OSC 8 links; and turns its session's status line off
//     before attaching.
//
//   - **The session** (Sessions; session.go): one conversation per
//     workspace, the Feature's drydock-session wrapper in the tmux session
//     drydock. New session stores a fresh lowercase uuid on the row and runs
//     `tmux new-session -d -s drydock -- drydock-session <uuid> <name>` by
//     devcontainer exec — argv only, no shell, no -e; the wrapper fetches the
//     secrets inside the pane. End sends the wrapper SIGTERM (container's
//     EndSession: it forwards it to claude, which archives its app session),
//     waits, then kills the tmux session; Restart is End then the stored
//     uuid again (the wrapper resumes the newest conversation once that
//     uuid's transcript exists). Each press is a provisioner job
//     (provision.SessionJob: one door per workspace), refused first unless
//     signed in (New, Restart), with no live session (New) or a uuid to
//     resume (Restart); each ends by reading the session and announcing it,
//     with Drydock's sentence when it did not do what was asked. A Sign in
//     that ends signed in presses New for the operator (Sessions.AfterSignIn,
//     decision 19): the same job kind, gate and body, through
//     provision.SessionJobFrom with the gate read under its lock, the job's
//     end marked events.SourceAfterSignIn, and the view's session_starting
//     set until the start settles; refused when the workspace's run has
//     moved since the sign-in ended (ErrRunChanged: the ask carries its
//     RunMark, so a check answered after a stop and start, or a rebuild,
//     starts nothing); refused (never owed) when the gate or
//     the door would refuse the press. A stop,
//     rebuild or delete ends the session as End does (EndForStop), never
//     failing the action. Every ObserveInterval (15 s) every running,
//     unpaused workspace's session is read by one docker exec (tmux
//     has-session and the wrapper's state and version files) and recorded
//     when it changed, marked periodic. View session (ViewLauncher) is the
//     terminal's session kind, a TmuxClient attached to =drydock (ViewArgv); its end
//     detaches and never ends the conversation. *Restart to apply secret
//     changes* is the view's secrets_changed (workspace.ClaudeView): derived
//     as the view is read, and fleet-wide — any secret change marks every
//     live session, as the design's "whenever the snapshot is newer" has
//     it. A secret change writes no workspace.claude event, so a client
//     following the stream derives it from the secret.* events (PR 5's
//     reducer); scoping it to the repository's grants is a later choice.
//     An observation that began before a press settled is dropped, so it
//     never writes over the press's own, later, reading.
//
// No secret is in any argv here: the sign-in and View session run no
// prelude, the check runs `claude auth status` alone, and the session's
// argv carries its uuid and name.
package wsclaude

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/krelinga/drydock/internal/classify"
	"github.com/krelinga/drydock/internal/events"
	"github.com/krelinga/drydock/internal/life"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/terminal"
	"github.com/krelinga/drydock/internal/workspace"
)

// AuthStatusArgv is the check's command, run in the workspace's container.
var AuthStatusArgv = []string{"claude", "auth", "status", "--json"}

// Exec runs argv in a running workspace's container as its remote user,
// writing its stdout to stdout, and returns its exit status. An error is a
// command that could not be run (no container, Docker refusing, cancelled).
type Exec func(ctx context.Context, workspaceID string, argv []string, stdout io.Writer) (int, error)

// Default bounds.
const (
	// DefaultTimeout bounds one check's exec. `auth status` answers in a
	// second or two; the exec's own start can take several on a busy daemon.
	DefaultTimeout = time.Minute
	// DefaultParallel is how many checks run at once: enough that a wedged
	// container or two leaves the rest prompt, few enough that a fleet's
	// checks are not a burst of devcontainer CLIs (each a Node process).
	DefaultParallel = 4
	// maxOutput bounds what a check reads.
	maxOutput = 64 << 10
)

// Checker runs and records the sign-in checks. Set the fields, then Start it.
type Checker struct {
	Workspaces *workspace.Store
	Clock      sys.Clock
	Exec       Exec
	// Interval is how often every running workspace is checked unasked
	// (six hours, config.IdentityInterval). Zero: never unasked.
	Interval time.Duration
	// Timeout bounds each exec; zero is DefaultTimeout.
	Timeout time.Duration
	// Parallel is how many checks one run makes at once; zero is
	// DefaultParallel.
	Parallel int
	// Paused reports whether a workspace's container is paused, read
	// before each check; nil checks every running workspace.
	Paused func(ctx context.Context, id string) (bool, error)
	Logf   func(string, ...any)
	// Events settles an asked check that recorded nothing
	// (workspace.claude_checked).
	Events *events.Log
	// AfterSignIn is called once a check asked by CheckAfterSignIn has
	// recorded signed_in — never for a check asked any other way, a
	// periodic one, or any other verdict (no_organization included: with
	// it --remote-control would run silently without Remote Control). The
	// server wires it to the session start after a Sign in (decision 19),
	// through provision's job door — a call, not an event subscription.
	// Under the run's context: it must only admit work, never do it. mark
	// is the workspace's run when the sign-in ended (workspace.Store's
	// RunMark), as CheckAfterSignIn was given it: the start is refused once
	// the workspace has moved since, so a check that ran after a stop and a
	// start, or a rebuild, starts nothing (decision 10).
	AfterSignIn func(ctx context.Context, id string, mark int64)

	c life.Coalescer[struct{}, ask]
	// g is the group Start ran the worker under; a held SignInEnded waits
	// under it.
	g *life.Group
	// endMu guards ended: per workspace, the container's sign-in-ended asks
	// (SignInEnded).
	endMu sync.Mutex
	ended map[string]*endedAsk
	// lastSweep is when the last sweep of every running workspace began;
	// read and written by the worker alone.
	lastSweep time.Time
}

// Start runs the worker under g. Call it once.
func (c *Checker) Start(g *life.Group) error {
	c.c.Work = c.work
	c.c.Clock = c.Clock
	c.c.Interval = c.Interval
	c.lastSweep = c.Clock.Now()
	c.g = g
	return c.c.Start(g, "claude sign-in checks")
}

// SignInEndedSpacing is how far apart a container's own sign-in-ended asks
// (SignInEnded) become checks: at most one per workspace per spacing.
const SignInEndedSpacing = 10 * time.Second

// endedAsk is one workspace's SignInEnded bookkeeping.
type endedAsk struct {
	last time.Time // when the last one became a CheckAfterSignIn
	held bool      // one is waiting out the spacing
	mark int64     // the held one's run mark: the newest sign-in's
}

// SignInEnded is CheckAfterSignIn asked by the workspace's container itself,
// over its broker socket (`drydock signin`, decision 20), which anything in
// the container can send, in a loop. The coalescer already joins asks made
// before a run begins, and runs one at a time; this bounds the rest. One ask
// per workspace per SignInEndedSpacing becomes a check: one inside the
// spacing is held — never dropped, since it may be a second, real sign-in —
// and asked as the spacing ends, and every further one meanwhile joins it,
// keeping the newest sign-in's mark. So a looping container costs one check
// of its own workspace per spacing, and a goroutine at most, waiting under
// the checker's group. mark is as CheckAfterSignIn's.
func (c *Checker) SignInEnded(id string, mark int64) error {
	if id == "" {
		return errors.New("wsclaude: no workspace")
	}
	c.endMu.Lock()
	if c.ended == nil {
		c.ended = map[string]*endedAsk{}
	}
	e := c.ended[id]
	if e == nil {
		e = &endedAsk{}
		c.ended[id] = e
	}
	if e.held {
		e.mark = max(e.mark, mark)
		c.endMu.Unlock()
		return nil
	}
	now := c.Clock.Now()
	if e.last.IsZero() || now.Sub(e.last) >= SignInEndedSpacing {
		e.last = now
		c.endMu.Unlock()
		return c.CheckAfterSignIn(id, mark)
	}
	e.held, e.mark = true, mark
	wait := SignInEndedSpacing - now.Sub(e.last)
	c.endMu.Unlock()
	if c.g == nil {
		c.endMu.Lock()
		e.held = false
		c.endMu.Unlock()
		return life.ErrNotStarted
	}
	err := c.g.TryGo("a held sign-in-ended ask", func(ctx context.Context) {
		fired, stop := sys.NewTimer(c.Clock, wait)
		defer stop()
		select {
		case <-ctx.Done():
			return
		case <-fired:
		}
		c.endMu.Lock()
		e.held, e.last = false, c.Clock.Now()
		m := e.mark
		c.endMu.Unlock()
		if err := c.CheckAfterSignIn(id, m); err != nil {
			c.logf("drydock: workspace %s: the check after a sign-in its container reported: %v", id, err)
		}
	})
	if err != nil {
		c.endMu.Lock()
		e.held = false
		c.endMu.Unlock()
	}
	return err
}

// Check asks for workspace id's check, and returns at once: the result is its
// workspace.claude event. ErrNotStarted or ErrStopping refuse it.
func (c *Checker) Check(id string) error {
	return c.ask(ask{id: id})
}

// CheckAfterSignIn is Check for the check after a workspace's *Sign in*
// terminal ended: the one check whose signed_in verdict also calls
// AfterSignIn. A Check of the same workspace coalesced into the same run
// takes nothing from it: the run began after the sign-in ended either way.
// mark is the workspace's run when the sign-in ended (RunMark), handed to
// AfterSignIn; of two such asks in one run, the newer sign-in's (the larger
// mark) is kept.
func (c *Checker) CheckAfterSignIn(id string, mark int64) error {
	return c.ask(ask{id: id, afterSignIn: true, mark: mark})
}

// ask is one request for a workspace's check.
type ask struct {
	id          string
	afterSignIn bool
	mark        int64
}

func (c *Checker) ask(a ask) error {
	if a.id == "" {
		return errors.New("wsclaude: no workspace")
	}
	_, err := c.c.TriggerWith(a)
	return err
}

// StartsAfterSignIn reports whether a Sign in terminal that ended for
// reason asks for the check after it (CheckAfterSignIn), rather than a
// plain Check. Every end the sign-in itself reached does — an /exit, End
// (a takeover's included), idle, its owner signing out: the verdict, not
// how the terminal ended, says whether the workspace is signed in, and a
// login completed before an End is a login. Not one whose workspace is
// stopping, rebuilding or being deleted (the session must not come back by
// itself after a stop or rebuild, decision 10, and the check could land
// after the rebuild), nor one that never started.
func StartsAfterSignIn(reason terminal.Reason) bool {
	switch reason {
	case terminal.ReasonWorkspace, terminal.ReasonFailed, terminal.ReasonShutdown:
		return false
	}
	return true
}

// AfterSignInEnd is StartsAfterSignIn for a whole ended relay
// (signin-without-tmux design, *Ends*): an exit code drydock signin gives
// for an end that is not this sign-in's own — 75, taken over by a terminal
// in the container (whose sign-in asks when it ends); 73, declined beside
// another; 64 or 127, a Feature too old for --web (whose relay says to
// rebuild) — asks a plain Check, never the check that presses New. Any
// other end is StartsAfterSignIn's: 0, claude's own codes and 137 included.
func AfterSignInEnd(v terminal.View) bool {
	if v.ExitCode != nil {
		switch *v.ExitCode {
		case terminal.ExitTakenOver, terminal.ExitDeclined, terminal.ExitUsage, terminal.ExitNoCommand:
			return false
		}
	}
	return v.Reason != nil && StartsAfterSignIn(*v.Reason)
}

// Asked is how many runs have been asked for, for a test.
func (c *Checker) Asked() life.Ticket { return c.c.Asked() }

func (c *Checker) logf(f string, a ...any) {
	if c.Logf != nil {
		c.Logf(f, a...)
	}
}

func (c *Checker) work(ctx context.Context, all []ask) (struct{}, error) {
	var asks []string
	afterSignIn := map[string]int64{} // workspace → its sign-in's run mark
	for _, a := range all {
		asks = append(asks, a.id)
		if m, ok := afterSignIn[a.id]; a.afterSignIn && (!ok || a.mark > m) {
			afterSignIn[a.id] = a.mark
		}
	}
	// A sweep of every running workspace: the interval's own run, or an
	// asked one once Interval has passed since the last sweep. The
	// coalescer re-arms its interval after every run, asked ones included,
	// so without this a workspace asked about within every window would
	// postpone every other workspace's check for good.
	now := c.Clock.Now()
	sweep := len(asks) == 0 || (c.Interval > 0 && now.Sub(c.lastSweep) >= c.Interval)
	if sweep {
		c.lastSweep = now
	}
	ws, err := c.Workspaces.List(ctx)
	if err != nil {
		return struct{}{}, err
	}
	n := c.Parallel
	if n <= 0 {
		n = DefaultParallel
	}
	slots := make(chan struct{}, n)
	var wg sync.WaitGroup
	for _, w := range ws {
		if ctx.Err() != nil {
			break
		}
		asked := slices.Contains(asks, w.ID)
		if !sweep && !asked {
			continue
		}
		if w.State != workspace.Running {
			if asked {
				c.skipped(ctx, w.ID, "not_running")
			}
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		mark, afterSignIn := afterSignIn[w.ID]
		go func(id string, afterSignIn bool, mark int64) {
			defer func() { <-slots; wg.Done() }()
			state, why := c.checkOne(ctx, id, !asked)
			if why != "" && asked && ctx.Err() == nil {
				c.skipped(ctx, id, why)
			}
			if why == "" && state == string(classify.SignedIn) && afterSignIn && c.AfterSignIn != nil && ctx.Err() == nil {
				c.AfterSignIn(ctx, id, mark)
			}
		}(w.ID, afterSignIn, mark)
	}
	// The run ends with its checks: a ticket is answered only once the
	// checks it asked for are recorded.
	wg.Wait()
	return struct{}{}, nil
}

// skipped settles an asked check that recorded nothing, saying why.
func (c *Checker) skipped(ctx context.Context, id, why string) {
	if c.Events == nil {
		return
	}
	msg := "Drydock did not check Claude Code's sign-in: the workspace is not running."
	switch why {
	case "paused":
		msg = "Drydock did not check Claude Code's sign-in: the workspace's container is paused."
	case "not_recorded":
		msg = "Drydock checked Claude Code's sign-in but could not record the check."
	}
	if _, err := c.Events.Emit(ctx, id, events.Info, events.KindWorkspaceClaudeChecked, msg, map[string]any{"reason": why}); err != nil {
		c.logf("drydock: workspace %s: settling its sign-in check: %v", id, err)
	}
}

// checkOne runs one workspace's check and records it. It returns the
// verdict it recorded and "", or "" and why it recorded none: paused,
// not_running, not_recorded (the database refused the write), or shutdown.
func (c *Checker) checkOne(ctx context.Context, id string, periodic bool) (string, string) {
	d := c.Timeout
	if d <= 0 {
		d = DefaultTimeout
	}
	// One bound for the probe and the exec: a daemon that stops answering
	// costs this slot one Timeout, never the run.
	cctx, cancel := sys.WithTimeout(ctx, c.Clock, d)
	defer cancel()
	if c.Paused != nil {
		paused, err := c.Paused(cctx, id)
		if err != nil {
			c.logf("drydock: workspace %s: whether its container is paused: %v", id, err)
		}
		if ctx.Err() != nil {
			return "", "shutdown"
		}
		if paused {
			return "", "paused" // keeps its last state; no exec reaches a paused container
		}
	}
	out := &capped{n: maxOutput}
	_, err := c.Exec(cctx, id, AuthStatusArgv, out)
	timedOut := sys.TimedOut(cctx)
	if ctx.Err() != nil {
		return "", "shutdown" // no verdict
	}
	state := "unknown"
	switch {
	case timedOut:
		c.logf("drydock: workspace %s: claude auth status: timed out after %s", id, d)
	case err != nil:
		c.logf("drydock: workspace %s: claude auth status: %v", id, err)
	default:
		// The exit status is not read: `auth status` may exit non-zero
		// signed out, and the classifier refuses what it cannot read.
		s, err := classify.ClassifySignIn(bytes.TrimSpace(out.b.Bytes()))
		if err != nil {
			c.logf("drydock: workspace %s: claude auth status: %v", id, err)
		} else {
			state = string(s)
		}
	}
	if state == "unknown" {
		// A check that could not read anything says nothing about a
		// workspace that stopped meanwhile: it keeps its last state.
		if w, err := c.Workspaces.Get(ctx, id); err != nil || w.State != workspace.Running {
			return "", "not_running"
		}
	}
	if err := c.Workspaces.SetClaudeSignIn(ctx, id, state, c.Clock.Now(), periodic); err != nil {
		if errors.Is(err, workspace.ErrNotFound) {
			return "", "not_running"
		}
		c.logf("drydock: workspace %s: recording its sign-in: %v", id, err)
		return "", "not_recorded"
	}
	return state, ""
}

// capped keeps the first n bytes written and drops the rest.
type capped struct {
	b bytes.Buffer
	n int
}

func (w *capped) Write(p []byte) (int, error) {
	if room := w.n - w.b.Len(); room > 0 {
		if len(p) > room {
			w.b.Write(p[:room])
		} else {
			w.b.Write(p)
		}
	}
	return len(p), nil
}

// LaunchError is a sign-in that could not start, with Drydock's sentence
// (terminal.Sentencer). Detail goes to the service log only.
type LaunchError struct {
	Message string
	Detail  string
}

func (e *LaunchError) Error() string    { return "wsclaude: " + e.Detail }
func (e *LaunchError) Sentence() string { return e.Message }

var errNotRunning = fmt.Errorf("the workspace is not running")
