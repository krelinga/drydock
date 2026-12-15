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
//     about a login that is still there. A run nobody asked for (the interval)
//     marks its events events.SourcePeriodic, which the activity feed leaves
//     out. Boot asks for no run of its own: its resume of every running
//     workspace (provision's ResumeSupervisors, after reconciliation) asks for
//     each one's, so a row reconciliation is about to mark stopped is never
//     checked first. The container could fake its own answer, which harms
//     only its own card.
//   - **Sign in** (SignInLauncher), the web terminal's signin kind for a
//     workspace: `devcontainer exec` on the relay's PTY running `tmux
//     new-session -A -s signin claude` — plain interactive `claude` in the
//     workspace folder, on the workspace's own config, whose first run (the
//     theme, the login, the folder's trust) a human reads and answers, then
//     /exit. tmux holds it if the relay's process is lost; opening the
//     terminal again attaches to it. An end Drydock caused (End, idle, sign
//     out, the workspace stopping, shutdown) kills the tmux session too; an
//     /exit has ended it already. Only a running workspace's.
//
// No secret is in any argv here: the sign-in runs no prelude, and the check
// runs `claude auth status` alone.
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
	"github.com/krelinga/drydock/internal/life"
	"github.com/krelinga/drydock/internal/sys"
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

	c life.Coalescer[struct{}, string]
}

// Start runs the worker under g. Call it once.
func (c *Checker) Start(g *life.Group) error {
	c.c.Work = c.work
	c.c.Clock = c.Clock
	c.c.Interval = c.Interval
	return c.c.Start(g, "claude sign-in checks")
}

// Check asks for workspace id's check, and returns at once: the result is its
// workspace.claude event. ErrNotStarted or ErrStopping refuse it.
func (c *Checker) Check(id string) error {
	if id == "" {
		return errors.New("wsclaude: no workspace")
	}
	_, err := c.c.TriggerWith(id)
	return err
}

// Asked is how many runs have been asked for, for a test.
func (c *Checker) Asked() life.Ticket { return c.c.Asked() }

func (c *Checker) logf(f string, a ...any) {
	if c.Logf != nil {
		c.Logf(f, a...)
	}
}

func (c *Checker) work(ctx context.Context, asks []string) (struct{}, error) {
	// Nobody asked: the interval's run, over every running workspace.
	periodic := len(asks) == 0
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
		if w.State != workspace.Running || (!periodic && !slices.Contains(asks, w.ID)) {
			continue
		}
		slots <- struct{}{}
		wg.Add(1)
		go func(id string) {
			defer func() { <-slots; wg.Done() }()
			c.checkOne(ctx, id, periodic)
		}(w.ID)
	}
	// The run ends with its checks: a ticket is answered only once the
	// checks it asked for are recorded.
	wg.Wait()
	return struct{}{}, nil
}

// checkOne runs one workspace's check and records it.
func (c *Checker) checkOne(ctx context.Context, id string, periodic bool) {
	if c.Paused != nil {
		paused, err := c.Paused(ctx, id)
		if err != nil {
			c.logf("drydock: workspace %s: whether its container is paused: %v", id, err)
		}
		if paused {
			return // keeps its last state; no exec reaches a paused container
		}
	}
	d := c.Timeout
	if d <= 0 {
		d = DefaultTimeout
	}
	cctx, cancel := sys.WithTimeout(ctx, c.Clock, d)
	out := &capped{n: maxOutput}
	_, err := c.Exec(cctx, id, AuthStatusArgv, out)
	timedOut := sys.TimedOut(cctx)
	cancel()
	if ctx.Err() != nil {
		return // shutting down: no verdict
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
			return
		}
	}
	if err := c.Workspaces.SetClaudeSignIn(ctx, id, state, c.Clock.Now(), periodic); err != nil && !errors.Is(err, workspace.ErrNotFound) {
		c.logf("drydock: workspace %s: recording its sign-in: %v", id, err)
	}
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
