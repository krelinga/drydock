package wsclaude

import (
	"context"

	"github.com/krelinga/drydock/internal/broker"
	"github.com/krelinga/drydock/internal/workspace"
)

var _ broker.ClaudeSource = BrokerAnswers{}

// BrokerAnswers is the per-workspace mode's broker.ClaudeSource: what the
// in-container `drydock` command asks over its workspace's broker socket
// (per-workspace-claude design, decision 20), about that workspace alone.
type BrokerAnswers struct {
	Workspaces *workspace.Store
	Checker    *Checker
}

// ClaudeState is the workspace's recorded sign-in and session, read from its
// view: never a new check.
func (a BrokerAnswers) ClaudeState(ctx context.Context, id string) (broker.ClaudeState, error) {
	v, err := a.Workspaces.View(ctx, id)
	if err != nil {
		return broker.ClaudeState{}, err
	}
	st := broker.ClaudeState{SignIn: "none", Session: "none"}
	if c := v.Claude; c != nil {
		if c.SignIn != nil {
			st.SignIn = *c.SignIn
		}
		if c.SignInCheckedAt != nil {
			st.CheckedAt = *c.SignInCheckedAt
		}
		if c.Session != nil {
			st.Session = *c.Session
		}
		if c.SessionStarting && (st.Session == "none" || st.Session == "unknown") {
			st.Session = "starting"
		}
	}
	return st, nil
}

// SignInEnded is the web terminal's end of a Sign in, said by the
// container: the workspace's run is read now, as the server reads it when a
// Sign in terminal ends, and the check after a sign-in is asked through
// Checker.SignInEnded, which spaces a container's asks.
func (a BrokerAnswers) SignInEnded(ctx context.Context, id string) error {
	mark, err := a.Workspaces.RunMark(ctx, id)
	if err != nil {
		return err
	}
	return a.Checker.SignInEnded(id, mark)
}
