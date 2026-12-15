package server

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/api"
	"github.com/krelinga/drydock/internal/config"
	"github.com/krelinga/drydock/internal/github/githubtest"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/sys"
)

// perWorkspaceFakes is a devcontainer and a docker for the per-workspace
// mode: the recorded read-configuration and up, a probe that passes, the
// Feature's per-workspace record, `claude auth status` signed in, and a
// sign-in that stays up until killed; docker keeps volumes, labels as given.
// Every devcontainer call is one line of dir/calls.
func perWorkspaceFakes(t *testing.T, origin string) (subproc.Runner, string) {
	t.Helper()
	read := func(name string) string {
		b, err := os.ReadFile(filepath.Join("..", "..", "test", "fixtures", name))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	dir := t.TempDir()
	calls := filepath.Join(dir, "calls")
	script := "#!/bin/sh\necho \"$*\" >> '" + calls + "'\ncase \"$1\" in\n" +
		"read-configuration) sed \"s#/srv/drydock/ws/FIXTURE/alpha#$3#g\" <<'EOF'\n" + read("devcontainer/read-configuration-merged-ok.json") + "\nEOF\n;;\n" +
		"up) cat <<'EOF'\n" + read("devcontainer/up-ok.json") + "\nEOF\n;;\n" +
		"exec) case \" $* \" in\n" +
		"  *\" remote -v \"*) printf 'origin\\t%s (fetch)\\n' '" + origin + "' ;;\n" +
		"  *\" cat /usr/local/drydock/etc/feature.env \"*) printf 'REQUIRE_BROKER=true\\nCLAUDE_MODE=per-workspace\\n' ;;\n" +
		"  *\" claude --version \"*) echo '2.1.400 (Claude Code)' ;;\n" +
		"  *\" claude auth status --json \"*) cat <<'EOF'\n" + read("authstatus/valid.json") + "\nEOF\n;;\n" +
		"  *\" tmux new-session \"*) exec sleep 60 ;;\n" +
		"  esac ;;\n" +
		"*) exit 64 ;;\nesac\n"
	p := filepath.Join(dir, "devcontainer")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	d := filepath.Join(dir, "docker")
	if err := os.WriteFile(d, []byte(`#!/bin/sh
v=$(dirname "$0")/vols; mkdir -p "$v"
case "$1" in ps|stop|rm|run) exit 0 ;; esac
case "$1 $2" in
"volume ls") ls "$v" | sed 's/\.json$//' ;;
"volume create")
  shift 2; label=
  while [ "$1" != -- ]; do [ "$1" = --label ] && { label=$2; shift; }; shift; done
  [ -e "$v/$2.json" ] || printf '{"Name":"%s","Driver":"local","Labels":{"%s":"%s"}}' "$2" "${label%%=*}" "${label#*=}" >"$v/$2.json"
  echo "$2" ;;
"volume inspect") printf '[%s]\n' "$(cat "$v/$4.json")" ;;
*) exit 64 ;;
esac
`), 0o755); err != nil {
		t.Fatal(err)
	}
	return subproc.Exec{Resolver: subproc.FixedResolver{"devcontainer": p, "docker": d}, WaitDelay: time.Second}, calls
}

// TestPerWorkspaceModeEndToEnd drives the per-workspace mode's server half
// through the real server and socket (the gate lifted, as only a test can):
//
//   - /api/meta says the mode, and the shared login's routes answer 409;
//   - a workspace reaches running with the Feature asked for claudeMode
//     per-workspace, a step 7 that takes any Claude Code version, and a
//     step 8 that starts no server but asks for its sign-in check, whose
//     verdict reaches the view as `claude`;
//   - *Check now* is 202 and checks again;
//   - *Sign in* opens a terminal on that workspace, running `tmux new-session
//     -A -s signin claude` in its container, and a fleet-wide one is refused;
//   - a stop closes the workspace's terminal, saying why, and kills the tmux
//     session.
//
// The shared mode's version of each is the rest of this package's tests.
func TestPerWorkspaceModeEndToEnd(t *testing.T) {
	t.Cleanup(config.AllowUnbuiltPerWorkspaceForTests())
	dir := t.TempDir()
	cfg := testConfig(t, dir)
	cfg.ClaudeMode = config.ClaudePerWorkspace
	f := githubtest.New(t, 5189455, time.Now)
	f.Installations = []githubtest.Installation{{ID: 77, Account: "krelinga", Repos: []githubtest.Repo{
		{ID: 1, FullName: "krelinga/alpha", DefaultBranch: "main", PushedAt: time.Now(),
			Files: []string{".devcontainer/devcontainer.json"}},
	}}}
	f.EnableGit(t)
	keyPath := filepath.Join(dir, "app.pem")
	os.WriteFile(keyPath, githubtest.KeyPEM(t), 0o400)
	cfg.GitHubAppID, cfg.GitHubAppKey, cfg.GitHubAPI = 5189455, keyPath, f.URL
	srv, err := New(context.Background(), cfg, sys.Production())
	if err != nil {
		t.Fatal(err)
	}
	if srv.SignIns == nil {
		t.Fatal("no sign-in checker in the per-workspace mode")
	}
	srv.Provisioner.Cloner.BaseURL = f.URL
	run, calls := perWorkspaceFakes(t, f.URL+"/krelinga/alpha.git")
	srv.Provisioner.Containers.Run = run
	// A row a crash left running whose container is gone: boot
	// reconciliation marks it stopped, and no sign-in check may run in it
	// first, or write it unknown.
	const gone = "01JG0NEAAAAAAAAAAAAAAAAAAA"
	for _, q := range []string{
		`INSERT INTO repository (id, installation_id, full_name, default_branch) VALUES (9, 77, 'krelinga/gone', 'main')`,
		`INSERT INTO workspace (id, repository_id, host_path, branch, state) VALUES ('` + gone + `', 9, '` +
			filepath.Join(cfg.WorkspaceRoot, gone, "gone") + `', 'main', 'running')`,
	} {
		if _, err := srv.DB.ExecContext(context.Background(), q); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	r := &running{cfg: cfg, srv: srv, client: unixClient(cfg.APISocket)}
	r.client.Timeout = 30 * time.Second
	cookie := r.signIn(t)
	do := func(method, path, b string) *httpResp {
		resp := r.do(t, req{method: method, path: path, origin: uiOrigin, cookie: cookie, body: b})
		return &httpResp{resp.StatusCode, readBody(t, resp)}
	}
	var id struct{ ID string }
	waitUntil := func(what string, cond func() bool) {
		t.Helper()
		deadline := time.Now().Add(20 * time.Second)
		for !cond() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out: %s; workspace %s", what, do("GET", "/api/workspaces/"+id.ID, "").body)
			}
			time.Sleep(25 * time.Millisecond)
		}
	}

	if got := do("GET", "/api/meta", ""); got.status != 200 || !strings.Contains(got.body, `"claude_mode":"per-workspace"`) {
		t.Errorf("meta: %+v", got)
	}
	for _, rt := range [][2]string{{"GET", "/api/auth/claude"}, {"POST", "/api/auth/claude/check"}} {
		if got := do(rt[0], rt[1], ""); got.status != 409 || !strings.Contains(got.body, api.CodeClaudePerWorkspace) {
			t.Errorf("%s %s: %+v", rt[0], rt[1], got)
		}
	}
	if got := do("POST", "/api/terminals", `{"kind":"signin","cols":80,"rows":24}`); got.status != 400 {
		t.Errorf("a fleet-wide sign-in: %+v", got)
	}

	waitUntil("the catalog", func() bool {
		return strings.Contains(do("GET", "/api/repos", "").body, `"krelinga/alpha"`)
	})
	<-srv.reconciled
	created := do("POST", "/api/workspaces", `{"repository_id":1}`)
	if created.status != 202 || json.Unmarshal([]byte(created.body), &id) != nil {
		t.Fatalf("create: %+v", created)
	}
	type view struct {
		State  string
		Steps  map[string]struct{ Status, Detail string }
		Claude *struct {
			SignIn  string    `json:"signin"`
			Checked time.Time `json:"signin_checked_at"`
		}
	}
	get := func() (v view) {
		json.Unmarshal([]byte(do("GET", "/api/workspaces/"+id.ID, "").body), &v)
		return v
	}
	var v view
	waitUntil("running and signed in", func() bool {
		v = get()
		return v.State == "failed" || (v.State == "running" && v.Claude != nil)
	})
	if v.State != "running" || v.Claude == nil || v.Claude.SignIn != "signed_in" {
		t.Fatalf("view %+v", v)
	}
	if d := v.Steps["session_server"].Detail; !strings.Contains(d, "press New session") {
		t.Errorf("step 8 says %q", d)
	}
	callsNow := func() string { b, _ := os.ReadFile(calls); return string(b) }
	if c := callsNow(); !strings.Contains(c, `"claudeMode":"per-workspace"`) || strings.Contains(c, "remote-control") {
		t.Errorf("devcontainer calls:\n%s", c)
	}
	checks := strings.Count(callsNow(), "claude auth status --json")
	if got := do("POST", "/api/workspaces/"+id.ID+"/claude/check", ""); got.status != 202 {
		t.Fatalf("check now: %+v", got)
	}
	waitUntil("the second check", func() bool { return strings.Count(callsNow(), "claude auth status --json") > checks })
	// The boot row: stopped by reconciliation, and never checked — the
	// control is the workspace above, checked twice by the same worker.
	var goneState string
	var goneSignIn *string
	srv.DB.QueryRowContext(context.Background(), `SELECT state, claude_signin FROM workspace WHERE id = ?`, gone).Scan(&goneState, &goneSignIn)
	if goneState != "stopped" || goneSignIn != nil || strings.Contains(callsNow(), "workspace="+gone) {
		t.Errorf("the row reconciliation stopped: %s, sign-in %v; calls:\n%s", goneState, goneSignIn, callsNow())
	}

	opened := do("POST", "/api/terminals", `{"kind":"signin","workspace_id":"`+id.ID+`","cols":80,"rows":24}`)
	var term struct {
		ID string `json:"terminal_id"`
	}
	if opened.status != 202 || json.Unmarshal([]byte(opened.body), &term) != nil {
		t.Fatalf("sign in: %+v", opened)
	}
	waitUntil("the sign-in's exec", func() bool {
		return strings.Contains(callsNow(), "--id-label drydock.test.server.workspace="+id.ID) &&
			strings.Contains(callsNow(), "-- tmux new-session -A -s signin claude")
	})
	listed := func() string { return do("GET", "/api/terminals", "").body }
	waitUntil("the terminal running", func() bool { return strings.Contains(listed(), `"state":"running"`) })
	if !strings.Contains(listed(), `"workspace_id":"`+id.ID+`"`) {
		t.Errorf("terminals: %s", listed())
	}

	if got := do("POST", "/api/workspaces/"+id.ID+"/stop", ""); got.status != 202 {
		t.Fatalf("stop: %+v", got)
	}
	waitUntil("the terminal closed by the stop", func() bool { return !strings.Contains(listed(), term.ID) })
	waitUntil("the tmux session killed", func() bool { return strings.Contains(callsNow(), "-- tmux kill-session -t signin") })
}
