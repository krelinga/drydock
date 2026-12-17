package provision

import (
	"context"
	"errors"
	"testing"

	"github.com/krelinga/drydock/internal/events"
	"github.com/krelinga/drydock/internal/workspace"
)

// TestASecondStartAfterSignInSaysSo: when a web Sign in and the container's
// drydock signin end together, the second start after a Sign in finds the
// first holding the workspace and is refused as ErrSameStartInProgress
// (still workspace.ErrInProgress), so the server can stay quiet about it.
// The controls: any other holder — a press of the same kind, an End — is a
// plain in_progress, which the server logs. Mutation-checked: without the
// same-start case the first row fails.
func TestASecondStartAfterSignInSaysSo(t *testing.T) {
	ctx := context.Background()
	e := lifecycleEnv(t)
	v := e.running(t, alpha)
	for _, holder := range []struct {
		kind, source string
		same         bool
	}{
		{kindNew, events.SourceAfterSignIn, true},
		{kindNew, "", false},
		{"session_end", "", false},
	} {
		held := &startSeam{p: e.p, entered: make(chan struct{}), release: make(chan struct{})}
		if err := e.p.SessionJobFrom(ctx, v.ID, holder.kind, holder.source, nil, held.body); err != nil {
			t.Fatal(err)
		}
		<-held.entered
		s := &startSeam{p: e.p}
		err := e.p.SessionJobFrom(ctx, v.ID, kindNew, events.SourceAfterSignIn, s.gate, s.body)
		close(held.release)
		e.p.idle()
		if !errors.Is(err, workspace.ErrInProgress) || errors.Is(err, ErrSameStartInProgress) != holder.same {
			t.Errorf("beside %s from %q: %v, want in_progress, same start %v", holder.kind, holder.source, err, holder.same)
		}
		if len(s.runs()) != 0 {
			t.Errorf("beside %s from %q: a second start ran", holder.kind, holder.source)
		}
	}
}
