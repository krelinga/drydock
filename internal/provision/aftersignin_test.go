package provision

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/krelinga/drydock/internal/events"
	"github.com/krelinga/drydock/internal/workspace"
)

// The session start after a Sign in (per-workspace-claude design, decision
// 19) is SessionJobFrom: the New session press's door, with its gate read
// under the lock and its end marked. These tests hold it to that door; the
// gate and the body are stand-ins here (internal/wsclaude's own tests run
// the real ones).

const kindNew = "session_new" // wsclaude.JobSessionNew

// startSeam is a gate and a body for SessionJobFrom that record, as they
// run, whether the provisioner's lock is held (the gate must be read under
// it) and which job holds the workspace (the body must run as its own job).
type startSeam struct {
	p       *Provisioner
	refuse  error
	entered chan struct{}
	release chan struct{}

	mu        sync.Mutex
	gated     int
	gateUnder bool
	ran       []string // the kind of the job holding the workspace, per body run
	cancelled bool
}

func (s *startSeam) gate(context.Context, string) error {
	held := !s.p.mu.TryLock()
	if !held {
		s.p.mu.Unlock()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.gated++
	s.gateUnder = held
	return s.refuse
}

func (s *startSeam) body(ctx context.Context, id string) error {
	s.p.mu.Lock()
	j := s.p.active[id]
	s.p.mu.Unlock()
	s.mu.Lock()
	k := ""
	if j != nil {
		k = j.kind
	}
	s.ran = append(s.ran, k)
	s.mu.Unlock()
	if s.entered != nil {
		close(s.entered)
	}
	if s.release != nil {
		select {
		case <-s.release:
		case <-ctx.Done():
			s.mu.Lock()
			s.cancelled = true
			s.mu.Unlock()
			return ctx.Err() // nothing started: the tmux start never ran
		}
	}
	return nil
}

func (s *startSeam) runs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.ran...)
}

// jobAfter is the first workspace.job event's data and message after since.
func (e *env) jobAfter(t *testing.T, id string, since int64) (workspace.JobData, string) {
	t.Helper()
	var d workspace.JobData
	for _, ev := range e.allEvents(t, id) {
		if ev.Kind == events.KindWorkspaceJob && ev.ID > since {
			d = workspace.JobData{}
			if err := json.Unmarshal(ev.Data, &d); err != nil {
				t.Fatal(err)
			}
			return d, ev.Message
		}
	}
	return d, ""
}

// TestTheStartAfterSignInGoesThroughTheJobDoor: SessionJobFrom admits the
// start as the workspace's session_new job — the gate read under the
// provisioner's lock, the body run holding the workspace — and its
// workspace.job end carries source after_sign_in and says the session
// started after Sign in, so the feed never reads it as a press (the
// control: SessionJob, the press, ends with no source). The refusals start
// nothing and write nothing: the gate's (a session already running, not
// signed in), a stopped workspace's (the gate not even read), and a
// workspace another job holds — not owed either: when that job ends, no
// start follows it.
func TestTheStartAfterSignInGoesThroughTheJobDoor(t *testing.T) {
	ctx := context.Background()
	e := lifecycleEnv(t)
	v := e.running(t, alpha)
	s := &startSeam{p: e.p}

	mark := e.latest(t)
	if err := e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, s.gate, s.body); err != nil {
		t.Fatal(err)
	}
	e.p.idle()
	if runs := s.runs(); len(runs) != 1 || runs[0] != kindNew || !s.gateUnder {
		t.Fatalf("body runs %v (gate under the lock: %v), want one, as the workspace's session_new job", runs, s.gateUnder)
	}
	e.endsOnce(t, v.ID, mark, kindNew, workspace.JobOK)
	if d, msg := e.jobAfter(t, v.ID, mark); d.Source != events.SourceAfterSignIn || msg != "Started the Claude Code session after Sign in." {
		t.Errorf("the start's end: %+v %q", d, msg)
	}
	// The control: the press, through the same door, carries no source.
	mark = e.latest(t)
	if err := e.p.SessionJob(ctx, v.ID, kindNew, s.body); err != nil {
		t.Fatal(err)
	}
	e.p.idle()
	if d, msg := e.jobAfter(t, v.ID, mark); d.Kind != kindNew || d.Source != "" || msg == "Started the Claude Code session after Sign in." {
		t.Errorf("a press's end: %+v %q", d, msg)
	}

	// The gate refuses: no job, no event.
	for _, refusal := range []error{errors.New("a session is already running"), errors.New("not signed in")} {
		s.refuse = refusal
		mark = e.latest(t)
		before := len(s.runs())
		if err := e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, s.gate, s.body); !errors.Is(err, refusal) {
			t.Errorf("a refused gate: %v", err)
		}
		e.p.idle()
		if len(s.runs()) != before || len(e.jobEnds(t, v.ID, mark)) != 0 {
			t.Errorf("a refused gate started %v, ended %+v", s.runs()[before:], e.jobEnds(t, v.ID, mark))
		}
	}
	s.refuse = nil

	// Busy: a press holds the workspace. Refused, and not owed.
	held := &startSeam{p: e.p, entered: make(chan struct{}), release: make(chan struct{})}
	var once sync.Once
	free := func() { once.Do(func() { close(held.release) }) }
	defer free()
	if err := e.p.SessionJob(ctx, v.ID, "session_end", held.body); err != nil {
		t.Fatal(err)
	}
	<-held.entered
	mark = e.latest(t)
	before := len(s.runs())
	if err := e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, s.gate, s.body); !errors.Is(err, workspace.ErrInProgress) {
		t.Errorf("beside another job: %v, want in_progress", err)
	}
	free()
	e.p.idle()
	if len(s.runs()) != before {
		t.Errorf("a start refused for a busy workspace ran later: %v", s.runs()[before:])
	}
	if ends := e.jobEnds(t, v.ID, mark); len(ends) != 1 || ends[0].Kind != "session_end" {
		t.Errorf("job ends %+v, want the End's alone", ends)
	}

	// Stopped: refused before the gate is read.
	if err := e.p.Stop(ctx, v.ID); err != nil {
		t.Fatal(err)
	}
	e.p.idle()
	gated := s.gated
	mark = e.latest(t)
	if err := e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, s.gate, s.body); !errors.Is(err, ErrNotRunning) {
		t.Errorf("a stopped workspace: %v", err)
	}
	e.p.idle()
	if s.gated != gated || len(s.runs()) != before || len(e.jobEnds(t, v.ID, mark)) != 0 {
		t.Errorf("a stopped workspace's start: gate read %d times, ran %v, ended %+v", s.gated-gated, s.runs()[before:], e.jobEnds(t, v.ID, mark))
	}
}

// TestAStopOrDeleteBesideTheStartAfterSignInWinsCleanly: a stop or a delete
// asked at the moment the start lands never runs beside it, and nothing is
// left half-started.
//
//   - The stop first: the start is refused (in_progress while the stop holds
//     the workspace, not running after), and nothing starts after the stop.
//   - The start first: a stop is in_progress until the start has ended,
//     as beside any press; then the stop stops.
//   - A delete while the start holds the workspace: the start is cut off
//     (its body sees the cancellation before anything started, its end is
//     cancelled), and the delete runs after it.
//   - Both at once, many times: each pair ends one of those ways.
func TestAStopOrDeleteBesideTheStartAfterSignInWinsCleanly(t *testing.T) {
	ctx := context.Background()

	t.Run("stop first", func(t *testing.T) {
		e := lifecycleEnv(t)
		v := e.running(t, alpha)
		entered, release := make(chan struct{}), make(chan struct{})
		var once sync.Once
		free := func() { once.Do(func() { close(release) }) }
		defer free()
		e.p.StopClaude = func(ctx context.Context, w workspace.Workspace) error {
			close(entered)
			<-release
			return nil
		}
		s := &startSeam{p: e.p}
		mark := e.latest(t)
		if err := e.p.Stop(ctx, v.ID); err != nil {
			t.Fatal(err)
		}
		<-entered
		if err := e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, s.gate, s.body); !errors.Is(err, workspace.ErrInProgress) {
			t.Errorf("the start beside a stop: %v", err)
		}
		free()
		e.p.idle()
		if err := e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, s.gate, s.body); !errors.Is(err, ErrNotRunning) {
			t.Errorf("the start after the stop: %v", err)
		}
		e.p.idle()
		if runs := s.runs(); len(runs) != 0 {
			t.Fatalf("a start ran: %v", runs)
		}
		if ends := e.jobEnds(t, v.ID, mark); len(ends) != 1 || ends[0].Kind != JobStop || ends[0].Outcome != workspace.JobOK {
			t.Fatalf("job ends %+v, want the stop's alone", ends)
		}
		if got := e.view(t, v.ID); got.State != workspace.Stopped {
			t.Fatalf("state %s", got.State)
		}
	})

	t.Run("start first", func(t *testing.T) {
		e := lifecycleEnv(t)
		v := e.running(t, alpha)
		s := &startSeam{p: e.p, entered: make(chan struct{}), release: make(chan struct{})}
		var once sync.Once
		free := func() { once.Do(func() { close(s.release) }) }
		defer free()
		mark := e.latest(t)
		if err := e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, s.gate, s.body); err != nil {
			t.Fatal(err)
		}
		<-s.entered
		if err := e.p.Stop(ctx, v.ID); !errors.Is(err, workspace.ErrInProgress) {
			t.Errorf("a stop beside the start: %v", err)
		}
		free()
		e.p.idle()
		if err := e.p.Stop(ctx, v.ID); err != nil {
			t.Fatal(err)
		}
		e.p.idle()
		ends := e.jobEnds(t, v.ID, mark)
		if len(ends) != 2 || ends[0].Kind != kindNew || ends[0].Outcome != workspace.JobOK || ends[1].Kind != JobStop {
			t.Fatalf("job ends %+v, want the start's then the stop's", ends)
		}
	})

	t.Run("delete", func(t *testing.T) {
		e := lifecycleEnv(t)
		v := e.running(t, alpha)
		s := &startSeam{p: e.p, entered: make(chan struct{}), release: make(chan struct{})}
		mark := e.latest(t)
		if err := e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, s.gate, s.body); err != nil {
			t.Fatal(err)
		}
		<-s.entered
		if err := e.p.Delete(ctx, v.ID, "krelinga/alpha"); err != nil {
			t.Fatal(err)
		}
		e.p.idle()
		s.mu.Lock()
		cancelled := s.cancelled
		s.mu.Unlock()
		if !cancelled {
			t.Error("the start was not cut off by the delete")
		}
		ends := e.jobEnds(t, v.ID, mark)
		if len(ends) != 2 || ends[0].Kind != kindNew || ends[0].Outcome != workspace.JobCancelled ||
			ends[1].Kind != JobDelete || ends[1].Outcome != workspace.JobOK {
			t.Fatalf("job ends %+v, want session_new:cancelled then delete:ok", ends)
		}
		if d, msg := e.jobAfter(t, v.ID, ends[0].ID-1); d.Source != events.SourceAfterSignIn ||
			msg != "Starting the Claude Code session after Sign in was cut off." {
			t.Errorf("the cut-off start's end: %+v %q", d, msg)
		}
	})

	t.Run("at once", func(t *testing.T) {
		e := lifecycleEnv(t)
		for i := 0; i < 8; i++ {
			v := e.running(t, alpha)
			// The start, if admitted, holds the workspace until both asks
			// have answered: "both admitted" can then only mean beside.
			s := &startSeam{p: e.p, release: make(chan struct{})}
			mark := e.latest(t)
			var wg sync.WaitGroup
			var startErr, stopErr error
			gate := make(chan struct{})
			wg.Add(2)
			go func() {
				defer wg.Done()
				<-gate
				startErr = e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, s.gate, s.body)
			}()
			go func() {
				defer wg.Done()
				<-gate
				stopErr = e.p.Stop(ctx, v.ID)
			}()
			close(gate)
			wg.Wait()
			close(s.release)
			e.p.idle()
			ends := e.jobEnds(t, v.ID, mark)
			switch {
			case startErr == nil && stopErr == nil:
				t.Fatalf("round %d: both admitted: %+v", i, ends)
			case startErr == nil:
				// The start won: it ran, ended ok, and the stop was refused.
				if !errors.Is(stopErr, workspace.ErrInProgress) || len(s.runs()) != 1 || len(ends) != 1 || ends[0].Kind != kindNew || ends[0].Outcome != workspace.JobOK {
					t.Fatalf("round %d: start won, stop %v, runs %v, ends %+v", i, stopErr, s.runs(), ends)
				}
			case stopErr == nil:
				// The stop won: nothing started, ever.
				if !(errors.Is(startErr, workspace.ErrInProgress) || errors.Is(startErr, ErrNotRunning)) || len(s.runs()) != 0 ||
					len(ends) != 1 || ends[0].Kind != JobStop || e.view(t, v.ID).State != workspace.Stopped {
					t.Fatalf("round %d: stop won, start %v, runs %v, ends %+v", i, startErr, s.runs(), ends)
				}
			default:
				t.Fatalf("round %d: neither admitted: %v, %v", i, startErr, stopErr)
			}
			if err := e.p.Delete(ctx, v.ID, "krelinga/alpha"); err != nil {
				t.Fatal(err)
			}
			e.p.idle()
		}
	})
}

// TestAWithheldStartIsNoFailure: a start after Sign in whose body withholds
// it (wsclaude.ErrSignInRunning wraps workspace.ErrJobWithheld) ends
// withheld, at info, saying the session was not started because a sign-in
// is running, and logs nothing. The control, in the same function: a body
// that fails ends failed, at warn, and is logged.
func TestAWithheldStartIsNoFailure(t *testing.T) {
	ctx := context.Background()
	e := lifecycleEnv(t)
	v := e.running(t, alpha)
	var mu sync.Mutex
	var journal []string
	e.p.Logf = func(f string, a ...any) {
		mu.Lock()
		defer mu.Unlock()
		journal = append(journal, fmt.Sprintf(f, a...))
	}
	logged := func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), journal...)
	}
	end := func(t *testing.T, since int64) events.Event {
		t.Helper()
		for _, ev := range e.allEvents(t, v.ID) {
			if ev.Kind == events.KindWorkspaceJob && ev.ID > since {
				return ev
			}
		}
		t.Fatal("no workspace.job")
		return events.Event{}
	}

	withheld := fmt.Errorf("a sign-in is running: %w", workspace.ErrJobWithheld)
	mark := e.latest(t)
	if err := e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, nil,
		func(context.Context, string) error { return withheld }); err != nil {
		t.Fatal(err)
	}
	e.p.idle()
	e.endsOnce(t, v.ID, mark, kindNew, workspace.JobWithheld)
	if ev := end(t, mark); ev.Level != events.Info || ev.Message != "The Claude Code session was not started: a sign-in is running." {
		t.Errorf("a withheld start's end: %s %q", ev.Level, ev.Message)
	}
	if l := logged(); len(l) != 0 {
		t.Errorf("a withheld start was logged: %q", l)
	}

	// Withheld because the probe could not answer: the same outcome, and a
	// message that says Drydock could not tell (never "a sign-in is running").
	unsure := fmt.Errorf("could not tell: %w", workspace.ErrJobWithheldUnsure)
	mark = e.latest(t)
	if err := e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, nil,
		func(context.Context, string) error { return unsure }); err != nil {
		t.Fatal(err)
	}
	e.p.idle()
	e.endsOnce(t, v.ID, mark, kindNew, workspace.JobWithheld)
	if ev := end(t, mark); ev.Level != events.Info ||
		ev.Message != "The Claude Code session was not started: Drydock could not tell whether a sign-in is running." {
		t.Errorf("an unsure withheld start's end: %s %q", ev.Level, ev.Message)
	}

	// The control: a failure is warn, and logged.
	mark = e.latest(t)
	if err := e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, nil,
		func(context.Context, string) error { return errors.New("tmux refused") }); err != nil {
		t.Fatal(err)
	}
	e.p.idle()
	e.endsOnce(t, v.ID, mark, kindNew, workspace.JobFailed)
	if ev := end(t, mark); ev.Level != events.Warn {
		t.Errorf("a failed start's end is %s", ev.Level)
	}
	if l := logged(); len(l) != 1 || !strings.Contains(l[0], "tmux refused") {
		t.Errorf("a failed start's journal: %q", l)
	}
}
