package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/krelinga/drydock/internal/identity"
	"github.com/krelinga/drydock/internal/provision"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/workspace"
	"github.com/krelinga/drydock/internal/wsclaude"
)

const wsA = "01JABCDEFGHJKMNPQRSTVWXYZ0"

func wcall(t *testing.T, h http.Handler, method, path, body string) (int, string) {
	t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	var env errorEnvelope
	json.Unmarshal(w.Body.Bytes(), &env)
	return w.Code, env.Error.Code
}

// TestSignInTerminalIsPerWorkspaceByMode: in the per-workspace mode a sign-in
// is a workspace's — open needs a well-formed workspace_id and hands it to the
// manager — and in the shared mode it is fleet-wide and refuses one. Each
// refusal's control is the other mode's accepted body.
func TestSignInTerminalIsPerWorkspaceByMode(t *testing.T) {
	for _, perWorkspace := range []bool{false, true} {
		s := &stubTerminals{}
		h := Build(MuxAPI, stubGate{session: true, origin: true, host: true},
			TerminalRoutes{Terminals: s, Clock: sys.RealClock{}, PerWorkspace: perWorkspace}.Handlers())
		fleet := `{"kind":"signin","cols":80,"rows":24}`
		one := `{"kind":"signin","workspace_id":"` + wsA + `","cols":80,"rows":24}`
		bad := `{"kind":"signin","workspace_id":"../x","cols":80,"rows":24}`
		ok, refused := one, fleet
		if !perWorkspace {
			ok, refused = fleet, one
		}
		if code, _ := wcall(t, h, "POST", "/api/terminals", ok); code != http.StatusAccepted {
			t.Errorf("per-workspace %v: control: %s = %d", perWorkspace, ok, code)
		}
		for _, b := range []string{refused, bad} {
			if code, c := wcall(t, h, "POST", "/api/terminals", b); code != http.StatusBadRequest || c != CodeBadRequest {
				t.Errorf("per-workspace %v: %s = %d %s; want 400", perWorkspace, b, code, c)
			}
		}
		if len(s.opened) != 1 {
			t.Fatalf("per-workspace %v: %d opens reached the manager", perWorkspace, len(s.opened))
		}
		want := ""
		if perWorkspace {
			want = wsA
		}
		if s.opened[0].WorkspaceID != want {
			t.Errorf("per-workspace %v: opened %+v", perWorkspace, s.opened[0])
		}
	}
}

type stubWatch struct{ triggered int }

func (s *stubWatch) Read(context.Context) (identity.View, error) { return identity.View{}, nil }
func (s *stubWatch) Trigger() error                              { s.triggered++; return nil }

type stubChecker struct {
	checked []string
	err     error
}

func (s *stubChecker) Check(id string) error {
	s.checked = append(s.checked, id)
	return s.err
}

type stubWorkspaces map[string]workspace.State

func (s stubWorkspaces) Get(_ context.Context, id string) (workspace.Workspace, error) {
	st, ok := s[id]
	if !ok {
		return workspace.Workspace{}, workspace.ErrNotFound
	}
	return workspace.Workspace{ID: id, State: st}, nil
}

// TestClaudeRoutesByMode: the shared login's routes answer 409
// claude_per_workspace in the per-workspace mode and reach the watch in the
// shared mode (the control); a workspace's own check answers 409
// claude_shared in the shared mode, 409 not_running for a stopped workspace,
// 404 for none, and 202 for a running one, asking the checker for that
// workspace alone.
func TestClaudeRoutesByMode(t *testing.T) {
	gate := stubGate{session: true, origin: true, host: true}
	for _, perWorkspace := range []bool{false, true} {
		watch := &stubWatch{}
		h := Build(MuxAPI, gate, ClaudeRoutes{Watch: watch, PerWorkspace: perWorkspace}.Handlers())
		for _, rt := range []struct{ method, path string }{{"GET", "/api/auth/claude"}, {"POST", "/api/auth/claude/check"}} {
			code, c := wcall(t, h, rt.method, rt.path, "")
			if perWorkspace && (code != http.StatusConflict || c != CodeClaudePerWorkspace) {
				t.Errorf("%s %s in the per-workspace mode = %d %s", rt.method, rt.path, code, c)
			}
			if !perWorkspace && code >= 300 {
				t.Errorf("control: %s %s in the shared mode = %d %s", rt.method, rt.path, code, c)
			}
		}
		if (watch.triggered == 1) == perWorkspace {
			t.Errorf("per-workspace %v: the watch was triggered %d times", perWorkspace, watch.triggered)
		}
	}

	wss := stubWorkspaces{wsA: workspace.Running, "01JABCDEFGHJKMNPQRSTVWXYZ1": workspace.Stopped}
	shared := Build(MuxAPI, gate, WorkspaceClaudeRoutes{Workspaces: wss}.Handlers())
	if code, c := wcall(t, shared, "POST", "/api/workspaces/"+wsA+"/claude/check", ""); code != http.StatusConflict || c != CodeClaudeShared {
		t.Errorf("shared mode = %d %s", code, c)
	}
	chk := &stubChecker{}
	h := Build(MuxAPI, gate, WorkspaceClaudeRoutes{Checker: chk, Workspaces: wss}.Handlers())
	for _, c := range []struct {
		id   string
		code int
		want string
	}{
		{"01JABCDEFGHJKMNPQRSTVWXYZ1", http.StatusConflict, CodeNotRunning},
		{"01JABCDEFGHJKMNPQRSTVWXYZ2", http.StatusNotFound, CodeNotFound},
		{wsA, http.StatusAccepted, ""},
	} {
		if code, got := wcall(t, h, "POST", "/api/workspaces/"+c.id+"/claude/check", ""); code != c.code || got != c.want {
			t.Errorf("%s = %d %s; want %d %s", c.id, code, got, c.code, c.want)
		}
	}
	if len(chk.checked) != 1 || chk.checked[0] != wsA {
		t.Errorf("checked %v", chk.checked)
	}
	chk.err = errors.New("stopping")
	if code, c := wcall(t, h, "POST", "/api/workspaces/"+wsA+"/claude/check", ""); code != http.StatusServiceUnavailable || c != CodeUnavailable {
		t.Errorf("shutting down = %d %s", code, c)
	}
}

type stubPresses struct{ refuse error }

func (s stubPresses) Allowed(context.Context, string, string) error { return s.refuse }
func (s stubPresses) Body(string) func(context.Context, string) error {
	return func(context.Context, string) error { return nil }
}

type stubJobs struct {
	err error
	ran []string
}

func (s *stubJobs) SessionJob(_ context.Context, id, kind string, _ func(context.Context, string) error) error {
	if s.err != nil {
		return s.err
	}
	s.ran = append(s.ran, kind+" "+id)
	return nil
}

// TestSessionPressRoutes: each press's refusal is its own code, before any
// job; one allowed is a job of its kind, 202; the shared mode has none. The
// control is the allowed press of each kind.
func TestSessionPressRoutes(t *testing.T) {
	gate := stubGate{session: true, origin: true, host: true}
	shared := Build(MuxAPI, gate, WorkspaceClaudeRoutes{}.Handlers())
	if code, c := wcall(t, shared, "POST", "/api/workspaces/"+wsA+"/session", ""); code != http.StatusConflict || c != CodeClaudeShared {
		t.Errorf("shared mode = %d %s", code, c)
	}
	for _, c := range []struct {
		refuse, jobErr error
		code           int
		want           string
	}{
		{wsclaude.ErrNotSignedIn, nil, http.StatusConflict, CodeNotSignedIn},
		{wsclaude.ErrSessionRunning, nil, http.StatusConflict, CodeInProgress},
		{wsclaude.ErrNoSession, nil, http.StatusConflict, CodeNoSession},
		{workspace.ErrNotFound, nil, http.StatusNotFound, CodeNotFound},
		{nil, provision.ErrNotRunning, http.StatusConflict, CodeNotRunning},
		{nil, workspace.ErrInProgress, http.StatusConflict, CodeInProgress},
		{nil, provision.ErrShuttingDown, http.StatusServiceUnavailable, CodeUnavailable},
	} {
		jobs := &stubJobs{err: c.jobErr}
		h := Build(MuxAPI, gate, WorkspaceClaudeRoutes{Sessions: stubPresses{c.refuse}, Jobs: jobs}.Handlers())
		if code, got := wcall(t, h, "POST", "/api/workspaces/"+wsA+"/session", ""); code != c.code || got != c.want {
			t.Errorf("%v %v = %d %s; want %d %s", c.refuse, c.jobErr, code, got, c.code, c.want)
		}
		if len(jobs.ran) != 0 {
			t.Errorf("a refused press ran %v", jobs.ran)
		}
	}
	jobs := &stubJobs{}
	h := Build(MuxAPI, gate, WorkspaceClaudeRoutes{Sessions: stubPresses{}, Jobs: jobs}.Handlers())
	for _, rt := range [][2]string{{"POST", "/session"}, {"DELETE", "/session"}, {"POST", "/session/restart"}} {
		if code, c := wcall(t, h, rt[0], "/api/workspaces/"+wsA+rt[1], ""); code != http.StatusAccepted {
			t.Errorf("control: %s %s = %d %s", rt[0], rt[1], code, c)
		}
	}
	want := []string{"session_new " + wsA, "session_end " + wsA, "session_restart " + wsA}
	if strings.Join(jobs.ran, ",") != strings.Join(want, ",") {
		t.Errorf("jobs %v; want %v", jobs.ran, want)
	}
}
