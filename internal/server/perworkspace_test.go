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
	"github.com/krelinga/drydock/internal/claudeimage"
	"github.com/krelinga/drydock/internal/github/githubtest"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/sys"
)

// canary is the session test's secret value: it must reach no argv.
const canary = "DDSESSIONCANARYq7Zp3"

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
		// A check is held while dir/hold-auth exists.
		"  *\" claude auth status --json \"*) while [ -e '" + dir + "/hold-auth' ]; do sleep 0.05; done; cat <<'EOF'\n" + read("authstatus/valid.json") + "\nEOF\n;;\n" +
		"  *\" tmux new-session -d -s drydock \"*) touch '" + dir + "/session' ;;\n" +
		// A web sign-in runs until killed, or exits with the code a test
		// writes to dir/exit-<its --web argument> (<nonce>-<relay id>).
		"  *\" drydock signin --web \"*) for a; do w=$a; done; f='" + dir + "/exit-'$w; i=0\n" +
		"    while [ ! -e \"$f\" ] && [ $i -lt 1200 ]; do sleep 0.05; i=$((i+1)); done\n" +
		"    [ -e \"$f\" ] && exit \"$(cat \"$f\")\"; exit 0 ;;\n" +
		"  *\" drydock signin --\"*) exit 0 ;;\n" +
		"  esac ;;\n" +
		"*) exit 64 ;;\nesac\n"
	p := filepath.Join(dir, "devcontainer")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	d := filepath.Join(dir, "docker")
	if err := os.WriteFile(d, []byte(`#!/bin/sh
v=$(dirname "$0")/vols; mkdir -p "$v"
d=$(dirname "$0")
echo "docker $*" >> "$d/calls"
case "$1" in
ps) case "$*" in *status=paused*) [ -e "$d/paused-ws" ] && case "$*" in *"=$(cat "$d/paused-ws")") cat "$d/paused-container" ;; esac ;;
  *status=running*) [ -e "$d/session-container" ] && echo 2d6aa4580d9140d295314c8214f67e4a4f4429cf53ac2324379b6d8ff595f7e3 ;;
  *" label=drydock.test.server.workspace") [ -e "$d/boot-container" ] && cat "$d/boot-container" ;; esac; exit 0 ;;
inspect) [ -e "$d/boot-container" ] && case "$*" in *" $(head -n 1 "$d/boot-container")"*) cat "$d/boot-inspect"; exit 0 ;; esac; exit 64 ;;
exec) case "$*" in
  *list-panes*) [ -e "$d/session" ] || exit 3; rm -f "$d/session"; exit 0 ;;
  *has-session*) if [ -e "$d/session" ]; then printf 'tmux=up\nstate=running\nversion=2.1.400 (Claude Code)\nwhich=volume 2.1.400 /h/.local/share/claude/versions/2.1.400\n'; else echo tmux=down; fi; exit 0 ;;
  esac; exit 64 ;;
stop|rm|run) exit 0 ;;
esac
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
//   - /api/meta names no mode, and the shared login's routes are gone (404);
//   - a workspace reaches running with the Feature asked for its
//     claudeCodeVersion and no claudeMode (Feature 2 has one mode), a step
//     7 that takes any Claude Code version, and a
//     step 8 that starts no server but asks for its sign-in check, whose
//     verdict reaches the view as `claude`;
//   - *Check now* is 202 and checks again;
//   - *Sign in* opens a terminal on that workspace, running `drydock signin
//     --web <nonce>-<relay id>` in its container (no tmux), and a fleet-wide
//     one is refused;
//   - a stop closes the workspace's terminal, saying why, and ends its
//     sign-in in the container (`--end web-<nonce>-<relay id>`).
func TestPerWorkspaceModeEndToEnd(t *testing.T) {
	dir := t.TempDir()
	cfg := testConfig(t, dir)
	f := githubtest.New(t, 5189455, time.Now)
	f.Installations = []githubtest.Installation{{ID: 77, Account: "krelinga", Repos: []githubtest.Repo{
		{ID: 1, FullName: "krelinga/alpha", DefaultBranch: "main", PushedAt: time.Now(),
			Files: []string{".devcontainer/devcontainer.json"}},
	}}}
	f.EnableGit(t)
	keyPath := filepath.Join(dir, "app.pem")
	os.WriteFile(keyPath, githubtest.KeyPEM(t), 0o400)
	cfg.GitHubAppID, cfg.GitHubAppKey, cfg.GitHubAPI = 5189455, keyPath, f.URL
	cfg.SecretsKey = filepath.Join(dir, "secrets.key")
	if err := os.WriteFile(cfg.SecretsKey, []byte(strings.Repeat("k", 32)), 0o400); err != nil {
		t.Fatal(err)
	}
	srv, err := New(context.Background(), cfg, sys.Production())
	if err != nil {
		t.Fatal(err)
	}
	srv.Provisioner.Cloner.BaseURL = f.URL
	run, calls := perWorkspaceFakes(t, f.URL+"/krelinga/alpha.git")
	srv.Provisioner.Containers.Run = run
	// Boot reconciliation lists through the same fake, so the kept row's
	// container is found running and adopted.
	srv.Reconciler.Containers = srv.Provisioner.Containers
	// The logout helper's image, warmed at boot: the fake docker refuses
	// the build, as an offline host would, which only logs.
	srv.claudeImage.Run = run
	// A row a crash left running whose container is gone: boot
	// reconciliation marks it stopped, and no sign-in check may run in it
	// first, or write it unknown.
	const gone = "01JG0NEAAAAAAAAAAAAAAAAAAA"
	// And a row whose container is running, adopted: boot ends an earlier
	// process's web sign-in in it (--end-web-except this process's nonce)
	// before its first check.
	const kept = "01JG0KEPTAAAAAAAAAAAAAAAAA"
	keptContainer := strings.Repeat("b00c", 16)
	// And a running row whose container is paused, adopted: no exec
	// reaches a paused container, so boot's sweep skips it (kept is the
	// control, swept by the same pass).
	const frozen = "01JG0PAVSEDAAAAAAAAAAAAAAA"
	frozenContainer := strings.Repeat("f00c", 16)
	fdir := filepath.Dir(calls)
	os.WriteFile(filepath.Join(fdir, "boot-container"), []byte(keptContainer+"\n"+frozenContainer+"\n"), 0o600)
	os.WriteFile(filepath.Join(fdir, "paused-ws"), []byte(frozen), 0o600)
	os.WriteFile(filepath.Join(fdir, "paused-container"), []byte(frozenContainer+"\n"), 0o600)
	os.WriteFile(filepath.Join(fdir, "boot-inspect"), []byte(`[{"Id":"`+keptContainer+`","Name":"/kept","State":{"Status":"running","Running":true},`+
		`"Config":{"Labels":{"drydock.test.server.workspace":"`+kept+`","drydock.test.server.repository-id":"10",`+
		`"drydock.test.server.repo":"krelinga/kept","drydock.test.server.branch":"main"}},"Mounts":[]},`+
		`{"Id":"`+frozenContainer+`","Name":"/frozen","State":{"Status":"paused","Running":true,"Paused":true},`+
		`"Config":{"Labels":{"drydock.test.server.workspace":"`+frozen+`","drydock.test.server.repository-id":"11",`+
		`"drydock.test.server.repo":"krelinga/frozen","drydock.test.server.branch":"main"}},"Mounts":[]}]`), 0o600)
	for _, q := range []string{
		`INSERT INTO repository (id, installation_id, full_name, default_branch) VALUES (9, 77, 'krelinga/gone', 'main')`,
		`INSERT INTO workspace (id, repository_id, host_path, branch, state) VALUES ('` + gone + `', 9, '` +
			filepath.Join(cfg.WorkspaceRoot, gone, "gone") + `', 'main', 'running')`,
		`INSERT INTO repository (id, installation_id, full_name, default_branch) VALUES (10, 77, 'krelinga/kept', 'main')`,
		`INSERT INTO workspace (id, repository_id, host_path, branch, state) VALUES ('` + kept + `', 10, '` +
			filepath.Join(cfg.WorkspaceRoot, kept, "kept") + `', 'main', 'running')`,
		`INSERT INTO repository (id, installation_id, full_name, default_branch) VALUES (11, 77, 'krelinga/frozen', 'main')`,
		`INSERT INTO workspace (id, repository_id, host_path, branch, state) VALUES ('` + frozen + `', 11, '` +
			filepath.Join(cfg.WorkspaceRoot, frozen, "frozen") + `', 'main', 'running')`,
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

	if got := do("GET", "/api/meta", ""); got.status != 200 || strings.Contains(got.body, "claude_mode") || !strings.Contains(got.body, `"api"`) {
		t.Errorf("meta: %+v", got)
	}
	for _, rt := range [][2]string{{"GET", "/api/auth/claude"}, {"POST", "/api/auth/claude/check"}} {
		if got := do(rt[0], rt[1], ""); got.status != 404 {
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
	if c := callsNow(); !strings.Contains(c, `"claudeCodeVersion":"`+claudeimage.ClaudeCodeVersion+`"`) || strings.Contains(c, "claudeMode") || strings.Contains(c, "remote-control") {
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
	// The adopted row: an earlier process's web sign-in ended in it, by
	// this process's nonce, before its first check (the control: that
	// check ran, and the stopped row above got no sweep).
	firstLine := func(all ...string) int {
	lines:
		for i, l := range strings.Split(callsNow(), "\n") {
			for _, s := range all {
				if !strings.Contains(l, s) {
					continue lines
				}
			}
			return i
		}
		return -1
	}
	waitUntil("the adopted workspace's check", func() bool {
		return firstLine("workspace="+kept, "-- claude auth status --json") >= 0
	})
	if sweep, check := firstLine("workspace="+kept, "-- drydock signin --end-web-except "+srv.signIn.Nonce),
		firstLine("workspace="+kept, "-- claude auth status --json"); sweep < 0 || sweep > check {
		t.Errorf("boot's sign-in sweep at line %d, the first check at %d; calls:\n%s", sweep, check, callsNow())
	}
	// The paused row: adopted, still running, and never swept (the
	// control is kept's sweep, just asserted).
	var frozenState string
	srv.DB.QueryRowContext(context.Background(), `SELECT state FROM workspace WHERE id = ?`, frozen).Scan(&frozenState)
	if frozenState != "running" || firstLine("workspace="+frozen, "drydock signin") >= 0 {
		t.Errorf("the paused row: %s; calls:\n%s", frozenState, callsNow())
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
			strings.Contains(callsNow(), " -- drydock signin --web "+srv.signIn.Nonce+"-")
	})
	listed := func() string { return do("GET", "/api/terminals", "").body }
	waitUntil("the terminal running", func() bool { return strings.Contains(listed(), `"state":"running"`) })
	if !strings.Contains(listed(), `"workspace_id":"`+id.ID+`"`) {
		t.Errorf("terminals: %s", listed())
	}

	// ---- the session (PR 3b) -------------------------------------------
	// The container is up for docker exec from here on.
	os.WriteFile(filepath.Join(filepath.Dir(calls), "session-container"), nil, 0o600)
	ctxb := context.Background()
	if _, err := srv.Secrets.Put(ctxb, "DD_SESSION_CANARY", canary, "nothing: a test value", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Secrets.SetGrants(ctxb, "DD_SESSION_CANARY", []int64{1}, false); err != nil {
		t.Fatal(err)
	}
	entries, err := srv.Secrets.Resolve(ctxb, 1)
	if err != nil || len(entries) != 1 || entries[0].Value != canary {
		t.Fatalf("control: the canary is not the repository's secret: %+v, %v", entries, err)
	}
	type claudeView struct {
		State  string
		Claude *struct {
			Session        *string    `json:"session"`
			StartedAt      *time.Time `json:"session_started_at"`
			Version        *string    `json:"version"`
			Fallback       bool       `json:"version_fallback"`
			SecretsChanged bool       `json:"secrets_changed"`
		}
	}
	cv := func() (v claudeView) {
		json.Unmarshal([]byte(do("GET", "/api/workspaces/"+id.ID, "").body), &v)
		return v
	}
	session := func() string {
		if c := cv().Claude; c != nil && c.Session != nil {
			return *c.Session
		}
		return ""
	}
	if got := do("POST", "/api/workspaces/"+id.ID+"/session/restart", ""); got.status != 409 || !strings.Contains(got.body, api.CodeNoSession) {
		t.Errorf("Restart before any New: %+v", got)
	}
	if got := do("POST", "/api/workspaces/"+id.ID+"/session", ""); got.status != 202 {
		t.Fatalf("New session: %+v", got)
	}
	waitUntil("the session running", func() bool { return session() == "running" })
	if c := cv().Claude; c.StartedAt == nil || c.Version == nil || *c.Version != "2.1.400 (Claude Code)" || c.Fallback || c.SecretsChanged {
		t.Errorf("after New: %+v", c)
	}
	if got := do("POST", "/api/workspaces/"+id.ID+"/session", ""); got.status != 409 || !strings.Contains(got.body, api.CodeInProgress) {
		t.Errorf("a second New: %+v", got)
	}
	if _, err := srv.Secrets.Put(ctxb, "DD_SESSION_CANARY", canary+"2", "nothing: a test value", ""); err != nil {
		t.Fatal(err)
	}
	waitUntil("Restart to apply secret changes", func() bool { return cv().Claude.SecretsChanged })
	time.Sleep(10 * time.Millisecond) // the restart's start must come after the rotation, to the nanosecond
	if got := do("POST", "/api/workspaces/"+id.ID+"/session/restart", ""); got.status != 202 {
		t.Fatalf("Restart session: %+v", got)
	}
	waitUntil("the restart to apply the secrets", func() bool { return !cv().Claude.SecretsChanged && session() == "running" })
	if n := strings.Count(callsNow(), "-- tmux new-session -d -s drydock -- drydock-session "); n != 2 || !strings.Contains(callsNow(), "list-panes") {
		t.Errorf("after Restart: %d starts\n%s", n, callsNow())
	}
	if got := do("DELETE", "/api/workspaces/"+id.ID+"/session", ""); got.status != 202 {
		t.Fatalf("End session: %+v", got)
	}
	waitUntil("the session ended", func() bool { return session() == "none" })
	starts := strings.Count(callsNow(), "-- tmux new-session -d -s drydock -- drydock-session ")
	startsNow := func() int { return strings.Count(callsNow(), "-- tmux new-session -d -s drydock -- drydock-session ") }
	jobEnds := func(outcome string) (msgs []string) {
		evs, err := srv.Events.ForWorkspace(ctxb, id.ID, 200)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if ev.Kind == "workspace.job" && strings.Contains(string(ev.Data), `"kind":"session_new"`) &&
				strings.Contains(string(ev.Data), `"source":"after_sign_in"`) && strings.Contains(string(ev.Data), `"outcome":"`+outcome+`"`) {
				msgs = append(msgs, ev.Message)
			}
		}
		return msgs
	}
	exitWith := func(termID, code string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(fdir, "exit-"+srv.signIn.Nonce+"-"+termID), []byte(code), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	openSignIn := func(what string) string {
		t.Helper()
		opened := do("POST", "/api/terminals", `{"kind":"signin","workspace_id":"`+id.ID+`","cols":80,"rows":24}`)
		var tm struct {
			ID string `json:"terminal_id"`
		}
		if opened.status != 202 || json.Unmarshal([]byte(opened.body), &tm) != nil {
			t.Fatalf("%s: %+v", what, opened)
		}
		waitUntil(what+" running", func() bool {
			return strings.Contains(listed(), `"terminal_id":"`+tm.ID+`"`) && strings.Contains(callsNow(), " -- drydock signin --web "+srv.signIn.Nonce+"-"+tm.ID)
		})
		return tm.ID
	}
	// The Sign in, ended, its check held; another sign-in opened before
	// the check answers: the start the check would make is withheld, since
	// a sign-in relay is live for the workspace (SignInLive) — the probe
	// in the container answers 0 here, so only the relay check holds it.
	os.WriteFile(filepath.Join(fdir, "hold-auth"), nil, 0o600)
	checks = strings.Count(callsNow(), "claude auth status --json")
	if got := do("DELETE", "/api/terminals/"+term.ID, ""); got.status != 202 {
		t.Fatalf("End the sign-in: %+v", got)
	}
	waitUntil("the check after the sign-in, held", func() bool { return strings.Count(callsNow(), "claude auth status --json") > checks })
	term.ID = openSignIn("a sign-in beside the held check")
	os.Remove(filepath.Join(fdir, "hold-auth"))
	waitUntil("the start withheld while a sign-in is live", func() bool { return len(jobEnds("withheld")) == 1 })
	if m := jobEnds("withheld"); m[0] != "The Claude Code session was not started: a sign-in is running." || startsNow() != starts || session() != "none" {
		t.Errorf("a start beside a live sign-in: %q, %d starts (want %d), session %q", m, startsNow(), starts, session())
	}
	// That sign-in, taken over in the container (exit 75): a plain check,
	// which starts nothing, though it finds the workspace signed in, no
	// session and no sign-in running (AfterSignInEnd).
	checks = strings.Count(callsNow(), "claude auth status --json")
	exitWith(term.ID, "75")
	waitUntil("the check after the takeover", func() bool { return strings.Count(callsNow(), "claude auth status --json") > checks })
	waitUntil("the taken-over relay ended", func() bool { return !strings.Contains(listed(), term.ID) })
	time.Sleep(200 * time.Millisecond) // a start, were one made, would follow the check at once
	if startsNow() != starts || len(jobEnds("ok"))+len(jobEnds("withheld")) != 1 || session() != "none" {
		t.Errorf("after a takeover: %d starts (want %d), job ends ok %q withheld %q, session %q",
			startsNow(), starts, jobEnds("ok"), jobEnds("withheld"), session())
	}
	// The control for both: a sign-in that ends by itself (exit 0), with
	// the check after it signed in and no session: the session starts by
	// itself, as New session would (decision 19), its job's end marked
	// after_sign_in.
	term.ID = openSignIn("the third sign-in")
	exitWith(term.ID, "0")
	waitUntil("the session started after Sign in", func() bool { return session() == "running" })
	if n := strings.Count(callsNow(), "-- tmux new-session -d -s drydock -- drydock-session "); n != starts+1 {
		t.Errorf("after Sign in: %d starts, want %d", n, starts+1)
	}
	waitUntil("the start's job end", func() bool {
		evs, err := srv.Events.ForWorkspace(ctxb, id.ID, 50)
		if err != nil {
			t.Fatal(err)
		}
		for _, ev := range evs {
			if ev.Kind == "workspace.job" && strings.Contains(string(ev.Data), `"kind":"session_new"`) &&
				strings.Contains(string(ev.Data), `"source":"after_sign_in"`) && strings.Contains(string(ev.Data), `"outcome":"ok"`) {
				return ev.Message == "Started the Claude Code session after Sign in."
			}
		}
		return false
	})
	// A second sign-in, signed in beside the running session: not started twice.
	opened = do("POST", "/api/terminals", `{"kind":"signin","workspace_id":"`+id.ID+`","cols":80,"rows":24}`)
	if opened.status != 202 || json.Unmarshal([]byte(opened.body), &term) != nil {
		t.Fatalf("sign in again: %+v", opened)
	}
	waitUntil("the second terminal running", func() bool { return strings.Contains(listed(), `"state":"running"`) })
	checks = strings.Count(callsNow(), "claude auth status --json")
	if got := do("DELETE", "/api/terminals/"+term.ID, ""); got.status != 202 {
		t.Fatalf("End the second sign-in: %+v", got)
	}
	waitUntil("the check after the second sign-in", func() bool { return strings.Count(callsNow(), "claude auth status --json") > checks })
	time.Sleep(200 * time.Millisecond) // a start, were one made, would follow the check at once
	if n := strings.Count(callsNow(), "-- tmux new-session -d -s drydock -- drydock-session "); n != starts+1 || session() != "running" {
		t.Errorf("a sign-in beside a running session: %d starts, session %q", n, session())
	}
	// The terminal the stop below closes.
	opened = do("POST", "/api/terminals", `{"kind":"signin","workspace_id":"`+id.ID+`","cols":80,"rows":24}`)
	if opened.status != 202 || json.Unmarshal([]byte(opened.body), &term) != nil {
		t.Fatalf("sign in a third time: %+v", opened)
	}
	waitUntil("the third terminal running", func() bool { return strings.Contains(listed(), `"state":"running"`) })
	signinKills := strings.Count(callsNow(), "-- drydock signin --end web-"+srv.signIn.Nonce+"-")
	// View session: the web terminal attached to the conversation, in the
	// workspace's container; the shared kind refuses no kind here.
	if got := do("POST", "/api/terminals", `{"kind":"session","workspace_id":"`+id.ID+`","cols":80,"rows":24}`); got.status != 202 {
		t.Fatalf("View session: %+v", got)
	}
	waitUntil("the view's exec", func() bool {
		return strings.Contains(callsNow(), " tmux set-option -t =drydock: status off ; attach-session -t =drydock")
	})
	if session() != "running" {
		t.Error("viewing the session changed it")
	}
	ends := strings.Count(callsNow(), "list-panes")
	// No secret in any argv Drydock gave docker or the dev container CLI —
	// tmux's included, which carries no -e — though the canary is the
	// repository's secret (the control above).
	for _, l := range strings.Split(callsNow(), "\n") {
		if strings.Contains(l, canary) {
			t.Errorf("an argv carries the secret: %s", l)
		}
		if strings.Contains(l, "tmux new-session -d") && strings.Contains(l, " -e ") {
			t.Errorf("tmux was given an environment: %s", l)
		}
	}

	if got := do("POST", "/api/workspaces/"+id.ID+"/stop", ""); got.status != 202 {
		t.Fatalf("stop: %+v", got)
	}
	waitUntil("the stop ending the session as End does", func() bool { return strings.Count(callsNow(), "list-panes") > ends })
	waitUntil("the terminal closed by the stop", func() bool { return !strings.Contains(listed(), term.ID) })
	waitUntil("the sign-in ended in the container", func() bool {
		return strings.Count(callsNow(), "-- drydock signin --end web-"+srv.signIn.Nonce+"-") > signinKills
	})
}
