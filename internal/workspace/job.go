package workspace

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/krelinga/drydock/internal/events"
)

// events.KindWorkspaceJob ends a workspace job: one per job internal/provision
// runs (a create's or start's run, a stop, a rebuild, a delete, a session
// server restart, an approval's continuation), written whichever way it
// ended. data: {kind, outcome} — JobData — and a source for a job nobody
// pressed for (events.SourceAfterSignIn). It changes no entity: it is what
// tells a client that the request it pressed is over (frontend §4.2), so no
// error path has to remember to say so with an event that merely implies it.

// Job outcomes: the job did what it was asked, failed on its own, or was cut
// off — by Drydock's shutdown, or by a delete that preempted it — or
// withheld: it found it should not do what it was asked, and did nothing
// (ErrJobWithheld). A withheld job is no failure: info, and the client ends
// its in-flight mark as on ok.
const (
	JobOK        = "ok"
	JobFailed    = "failed"
	JobCancelled = "cancelled"
	JobWithheld  = "withheld"
)

// ErrJobWithheld is a job's result when it chose to do nothing: its end is
// outcome withheld, at info. A job wraps it in a sentinel of its own
// (wsclaude.ErrSignInRunning), whose message is the job's to say; one that
// could not tell whether to go ahead wraps ErrJobWithheldUnsure.
var ErrJobWithheld = errors.New("the job was withheld")

// ErrJobWithheldUnsure is ErrJobWithheld for a job that withheld itself
// because it could not tell whether it should go ahead (a probe that timed
// out or failed): the same outcome, a message that says it could not tell
// (wsclaude.ErrSignInUnknown).
var ErrJobWithheldUnsure = fmt.Errorf("could not tell whether to go ahead: %w", ErrJobWithheld)

// errJobFailed stands in for the error of a job Ending marked failed.
var errJobFailed = errors.New("the job failed")

// JobData is a workspace.job event's data.
type JobData struct {
	Kind    string `json:"kind"`
	Outcome string `json:"outcome"`
	// Source is what set off a job nobody pressed for: the session start
	// after a workspace's Sign in (events.SourceAfterSignIn). Empty for a
	// press, and then left out.
	Source string `json:"source,omitempty"`
}

// JobEnd is the one workspace.job event a job owes. The provisioner makes
// one per job and hands it down in the job's context (WithJob); where the
// job's last act is a commit this package makes — a move, an annotation, the
// row's removal — that commit carries the event (Ending), so the move and the
// end are one fact, published together. Otherwise the provisioner writes it
// in a commit of its own once the job has returned (Store.EndJob), after
// every event the job wrote. Either way it is written once.
type JobEnd struct {
	id, kind, source string
	// job is the job's own context, never one with its cancellation
	// removed: a failure while it is cancelled is a cancellation.
	job context.Context

	mu      sync.Mutex
	written bool
}

// NewJobEnd is the end owed for a job of kind on workspace id, running under
// job (the context its cancellation reaches).
func NewJobEnd(job context.Context, id, kind string) *JobEnd {
	return &JobEnd{id: id, kind: kind, job: job}
}

// NewJobEndFrom is NewJobEnd for a job nobody pressed for, its source
// carried in the event's data (JobData.Source) and its message.
func NewJobEndFrom(job context.Context, id, kind, source string) *JobEnd {
	return &JobEnd{id: id, kind: kind, source: source, job: job}
}

// Kind is the job's kind.
func (j *JobEnd) Kind() string { return j.kind }

// ID is the job's workspace.
func (j *JobEnd) ID() string { return j.id }

// Written reports whether the event has been committed.
func (j *JobEnd) Written() bool {
	j.mu.Lock()
	defer j.mu.Unlock()
	return j.written
}

// outcome is how a job whose result was err ended: a withheld job is
// withheld whatever its context, and a failure under a cancelled job context
// is the cancellation's.
func (j *JobEnd) outcome(err error) string {
	switch {
	case err == nil:
		return JobOK
	case errors.Is(err, ErrJobWithheld):
		return JobWithheld
	case j.job.Err() != nil:
		return JobCancelled
	}
	return JobFailed
}

func (j *JobEnd) event(err error) (events.Event, error) {
	o := j.outcome(err)
	level := events.Info
	if o != JobOK && o != JobWithheld {
		level = events.Warn
	}
	return events.NewEvent(j.id, level, events.KindWorkspaceJob, jobMessage(j.kind, j.source, o, errors.Is(err, ErrJobWithheldUnsure)), JobData{Kind: j.kind, Outcome: o, Source: j.source})
}

func jobMessage(kind, source, outcome string, unsure bool) string {
	if source == events.SourceAfterSignIn {
		// The session start a Sign in set off (decision 19): what the
		// activity feed reads, so it never looks like a press.
		switch outcome {
		case JobOK:
			return "Started the Claude Code session after Sign in."
		case JobCancelled:
			return "Starting the Claude Code session after Sign in was cut off."
		case JobWithheld:
			if unsure {
				return "The Claude Code session was not started: Drydock could not tell whether a sign-in is running."
			}
			return "The Claude Code session was not started: a sign-in is running."
		}
		return "The Claude Code session did not start after Sign in."
	}
	what := map[string]string{
		"create": "The create", "start": "The start", "rebuild": "The rebuild", "approve": "The approved run",
		"stop": "The stop", "delete": "The delete",
	}[kind]
	if what == "" {
		what = "The job"
	}
	switch outcome {
	case JobOK:
		return what + " finished."
	case JobCancelled:
		return what + " was cut off."
	case JobWithheld:
		return what + " was withheld."
	}
	return what + " failed."
}

type jobKey struct{}

// WithJob carries end in ctx, for Ending to find. A nil end hides the job
// from Ending: for work whose last move is not the job's last event.
func WithJob(ctx context.Context, end *JobEnd) context.Context {
	return context.WithValue(ctx, jobKey{}, end)
}

type endingKey struct{}

type ending struct {
	end    *JobEnd
	failed bool
}

// Ending marks ctx for the job's last act: the next Move, Annotate, Remove
// or approval stop made with it carries the job's workspace.job event in its
// own commit — outcome ok, or failed (cancelled, if the job's context is) —
// and a commit that is refused carries nothing, leaving the end to
// Store.EndJob. Without a JobEnd in ctx it changes nothing.
func Ending(ctx context.Context, failed bool) context.Context {
	end, _ := ctx.Value(jobKey{}).(*JobEnd)
	if end == nil {
		return ctx
	}
	return context.WithValue(ctx, endingKey{}, ending{end, failed})
}

// trailer is what a commit for workspace id made under ctx appends: the
// job's end when ctx is marked Ending for it and it is not yet written, and
// the function to call once the commit has succeeded.
func trailer(ctx context.Context, id string) ([]events.Event, func(), error) {
	e, ok := ctx.Value(endingKey{}).(ending)
	if !ok || e.end.id != id {
		return nil, func() {}, nil
	}
	e.end.mu.Lock()
	written := e.end.written
	e.end.mu.Unlock()
	if written {
		return nil, func() {}, nil
	}
	var result error
	if e.failed {
		result = errJobFailed
	}
	ev, err := e.end.event(result)
	if err != nil {
		return nil, nil, err
	}
	return []events.Event{ev}, func() {
		e.end.mu.Lock()
		e.end.written = true
		e.end.mu.Unlock()
	}, nil
}

// EndJob writes the job's workspace.job event in a commit of its own, unless
// its last act already carried it: the provisioner calls it once the job
// has returned, so the event follows every event the job wrote. err is the
// job's result: ErrJobWithheld (wrapped) is withheld, at info; any other
// error under a cancelled job context is a cancellation, else a failure.
//
// Only the job's own goroutine ends it, so the check and the write need no
// lock held across them (and holding end's across the event log's would
// invert trailer's order).
func (s *Store) EndJob(ctx context.Context, end *JobEnd, err error) error {
	if end.Written() {
		return nil
	}
	ev, eerr := end.event(err)
	if eerr != nil {
		return eerr
	}
	if _, eerr = s.Events.Append(ctx, ev); eerr != nil {
		return eerr
	}
	end.mu.Lock()
	end.written = true
	end.mu.Unlock()
	return nil
}

// withEnd is the tail of a commit's function for workspace id: es, plus the
// job's end when ctx is marked Ending for it, with *done set to what marks
// it written once the commit succeeds.
func withEnd(ctx context.Context, id string, done *func(), es []events.Event, err error) ([]events.Event, error) {
	if err != nil {
		return nil, err
	}
	more, ok, err := trailer(ctx, id)
	if err != nil {
		return nil, err
	}
	*done = ok
	return append(es, more...), nil
}

// ended marks the job's end written, after a commit that carried it.
func ended(done func(), err error) {
	if err == nil && done != nil {
		done()
	}
}
