package container_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/config"
	"github.com/krelinga/drydock/internal/github/githubtest"
	"github.com/krelinga/drydock/internal/provision"
	"github.com/krelinga/drydock/internal/subproc"
)

// TestThePerWorkspaceModeEndToEnd is the per-workspace mode
// (per-workspace-claude design), the only one, through the real server, the
// real devcontainer CLI and this checkout's Feature, with no login anywhere —
// never a real one:
//
//   - the workspace reaches running: step 7 read the Feature's own record of
//     its mode, and refuses a mismatch;
//   - its config volume is its own — named and labelled for it — and mounted
//     at the container's CLAUDE_CONFIG_DIR;
//   - its sign-in check ran the pinned claude's `auth status` in its own
//     container and recorded signed_out, through the view;
//   - New session is refused not_signed_in, beside End, which is allowed
//     (the control: the route and the gate are live, the refusal is the
//     sign-in's);
//   - the fleet-wide sign-in the shared mode had is no route;
//   - drydock signin's exit codes cross devcontainer exec on a PTY as
//     themselves, and the real claude started as drydock signin starts it
//     (in the background, from bash) has its SigIgn recorded beside a
//     foreground start's, and a web End (the exec client killed, then
//     --end of its id) leaves no sign-in running and the lock free
//     (signin-without-tmux's Feature rows);
//   - a delete logs out (by exec: the container is running), then removes the
//     workspace's volume and nothing else, and the row.
func TestThePerWorkspaceModeEndToEnd(t *testing.T) {
	needDevcontainer(t)
	pullImage(t, provision.DefaultImage)
	p := prefix(t)

	f := githubtest.New(t, 4242, time.Now)
	f.Installations = []githubtest.Installation{{ID: 77, Account: "krelinga", Repos: []githubtest.Repo{
		{ID: 102, FullName: "krelinga/plain", DefaultBranch: "main", PushedAt: time.Now(), Files: []string{"README.md"}},
	}}}
	f.EnableGit(t)
	reg := newFeatureRegistry(t)

	dir, err := os.MkdirTemp("", "ddw")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	u, _ := user.Current()
	g, _ := user.LookupGroupId(u.Gid)
	key := filepath.Join(dir, "app.pem")
	os.WriteFile(key, githubtest.KeyPEM(t), 0o400)
	cfg := config.Default()
	cfg.DiskLimitPercent = 100
	cfg.UIOrigin, cfg.UIHost = "https://drydock.test", "drydock.test"
	cfg.DatabasePath = filepath.Join(dir, "drydock.db")
	cfg.APISocket, cfg.PreviewSocket = filepath.Join(dir, "http.sock"), filepath.Join(dir, "preview.sock")
	cfg.BrokerDir, cfg.WorkspaceRoot = filepath.Join(dir, "sock"), filepath.Join(dir, "ws")
	cfg.SocketGroup, cfg.LabelPrefix = g.Name, p
	cfg.GitHubAppID, cfg.GitHubAppKey, cfg.GitHubAPI = 4242, key, f.URL
	cfg.BotName, cfg.BotEmail = "krelinga-drydock-dev[bot]", botEmail
	cfg.Feature = reg.Drydock

	srv, err := newServer(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv.Provisioner.Cloner.BaseURL = f.URL
	srv.Provisioner.Config = []byte(`{"image":"` + provision.DefaultImage + `","runArgs":["--network=host"]}`)
	approveHostNetwork(t, srv.DB.DB, 102)
	srv.Provisioner.RemoteEnv = map[string]string{"DRYDOCK_GITHUB_HOST": strings.TrimPrefix(f.URL, "http://")}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	c := &client{t: t, sock: cfg.APISocket}
	if err := srv.Auth.SetPassword(context.Background(), "correct horse battery staple"); err != nil {
		t.Fatal(err)
	}
	c.cookie = c.signIn("correct horse battery staple")
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var repos struct{ Repos []struct{ ID int64 } }
		c.get("/api/repos", &repos)
		if len(repos.Repos) == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the catalog never filled")
		}
	}

	status, body := c.post("/api/workspaces", `{"repository_id":102}`)
	var created struct{ ID string }
	if status != 202 || json.Unmarshal([]byte(body), &created) != nil || created.ID == "" {
		t.Fatalf("create: %d %s", status, body)
	}
	id := created.ID

	type view struct {
		State       string
		StateDetail *string `json:"state_detail"`
		ContainerID *string `json:"container_id"`
		Steps       map[string]struct{ Status, Detail string }
		Events      []runEvent
		Claude      *struct {
			SignIn *string `json:"signin"`
		}
	}
	var v view
	for deadline := time.Now().Add(15 * time.Minute); ; time.Sleep(time.Second) {
		v = view{}
		c.get("/api/workspaces/"+id, &v)
		if settled(t, v.State, v.Events) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("never settled: %+v", v)
		}
	}
	if v.State != "running" || v.ContainerID == nil {
		t.Fatalf("%s (%s); steps %+v", v.State, deref(v.StateDetail), v.Steps)
	}

	// The workspace's own volume, mounted at CLAUDE_CONFIG_DIR.
	vols := strings.Fields(docker(t, "volume", "ls", "-q", "--filter", "label="+p+".claude-config="+id))
	if len(vols) != 1 {
		t.Fatalf("the workspace's volumes %q; want one", vols)
	}
	cid := *v.ContainerID
	configDir := docker(t, "exec", cid, "sh", "-c", `printf %s "$CLAUDE_CONFIG_DIR"`)
	if got := docker(t, "inspect", "-f", `{{range .Mounts}}{{if eq .Name "`+vols[0]+`"}}{{.Destination}}{{end}}{{end}}`, cid); got == "" || got != configDir {
		t.Errorf("the volume is mounted at %q; CLAUDE_CONFIG_DIR is %q", got, configDir)
	}

	// The start's sign-in check: the pinned claude, no login, signed_out.
	for deadline := time.Now().Add(3 * time.Minute); ; time.Sleep(time.Second) {
		v = view{}
		c.get("/api/workspaces/"+id, &v)
		if v.Claude != nil && deref(v.Claude.SignIn) != "" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the sign-in check never recorded: %+v", v.Claude)
		}
	}
	if got := deref(v.Claude.SignIn); got != "signed_out" {
		t.Errorf("sign-in %q; want signed_out", got)
	}

	// The gate: New refused for the sign-in; End (the control) accepted.
	if status, body := c.post("/api/workspaces/"+id+"/session", ``); status != http.StatusConflict || !strings.Contains(body, "not_signed_in") {
		t.Errorf("New while signed out: %d %s", status, body)
	}
	if status, body, _ := c.do("DELETE", "/api/workspaces/"+id+"/session", ""); status != http.StatusAccepted {
		t.Errorf("control: End: %d %s", status, body)
	}
	if status, body, _ := c.do("GET", "/api/auth/claude", ""); status != http.StatusNotFound {
		t.Errorf("the fleet sign-in: %d %s", status, body)
	}

	// signin-without-tmux's two Feature rows, through the real devcontainer
	// exec on a PTY, as the web terminal runs `drydock signin`.
	spec, err := srv.Provisioner.SessionSpec(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	onPTY := func(argv ...string) (int, string) {
		t.Helper()
		cmd, err := srv.Provisioner.Containers.ExecCmd(spec, argv)
		if err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithTimeout(context.Background(), 2*time.Minute)
		defer stop()
		proc, master, err := subproc.Exec{}.StartPTY(ctx, cmd, 80, 24)
		if err != nil {
			t.Fatal(err)
		}
		defer master.Close()
		out := make(chan string, 1)
		go func() { b, _ := io.ReadAll(master); out <- string(b) }()
		r := proc.Wait()
		master.Close()
		if r.Err != nil {
			t.Fatalf("%q: %v", argv, r.Err)
		}
		return r.ExitCode, <-out
	}

	// Exit codes cross the transport: each of drydock signin's statuses
	// arrives as itself. Control: 1 arrives as 1, so a transport mapping
	// every failure to one value cannot pass.
	for _, code := range []int{75, 73, 64, 0, 1} {
		if got, out := onPTY("sh", "-c", `exit "$1"`, "sh", strconv.Itoa(code)); got != code {
			t.Errorf("exit %d crossed devcontainer exec as %d\n%s", code, got, out)
		}
	}

	// And drydock signin's own usage status arrives as itself: an older
	// Feature's 64 is what tells Drydock to say rebuild.
	if got, out := onPTY("drydock", "signin", "--bogus", "x"); got != 64 {
		t.Errorf("drydock signin --bogus x crossed devcontainer exec as %d, want 64\n%s", got, out)
	}

	// A web End leaves nothing in the container: the relay kills its exec
	// client, then Remove runs `drydock signin --end web-<nonce>-<relay id>`.
	// The Feature half, on the real claude with no credential, left at its
	// first screen (no login begun). Controls: an --end of another id, and
	// an --end-web-except of this nonce, leave it running; the probe sees it
	// held before and free after.
	ctx, stopWeb := context.WithTimeout(context.Background(), 3*time.Minute)
	defer stopWeb()
	webCmd, err := srv.Provisioner.Containers.ExecCmd(spec, []string{"drydock", "signin", "--web", "n1-r1"})
	if err != nil {
		t.Fatal(err)
	}
	web, webMaster, err := subproc.Exec{}.StartPTY(ctx, webCmd, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	defer webMaster.Close()
	go func() { _, _ = io.Copy(io.Discard, webMaster) }()
	field := func(k string) string {
		t.Helper()
		_, out := onPTY("sh", "-c", `cat "$CLAUDE_CONFIG_DIR/.drydock-signin.holder" 2>/dev/null; echo`)
		for _, l := range strings.Split(out, "\n") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(l), k+"="); ok {
				return v
			}
		}
		return ""
	}
	var cpid, wpid string
	for deadline := time.Now().Add(90 * time.Second); ; time.Sleep(time.Second) {
		if field("id") == "web-n1-r1" {
			if cpid, wpid = field("cpid"), field("wpid"); cpid != "" {
				break
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("drydock signin --web n1-r1 never recorded its claude")
		}
	}
	alive := func(pid string) bool {
		t.Helper()
		code, _ := onPTY("sh", "-c", `kill -0 "$1" 2>/dev/null`, "sh", pid)
		return code == 0
	}
	if code, out := onPTY("drydock", "signin", "--probe"); code != 1 {
		t.Errorf("control: --probe with a web sign-in running: %d\n%s", code, out)
	}
	onPTY("drydock", "signin", "--end", "web-n1-r2")
	onPTY("drydock", "signin", "--end-web-except", "n1")
	if !alive(cpid) || !alive(wpid) {
		t.Errorf("control: an --end of another id or --end-web-except of its own nonce ended web-n1-r1")
	}
	_ = web.Signal(subproc.SignalKill)
	web.Wait()
	// Control: the client's end ended neither, so the End below is what does.
	if !alive(cpid) || !alive(wpid) {
		t.Fatalf("control: killing the exec client ended the web sign-in itself (claude %s alive %v, wrapper %s alive %v)",
			cpid, alive(cpid), wpid, alive(wpid))
	}
	if code, out := onPTY("drydock", "signin", "--end", "web-n1-r1"); code != 0 {
		t.Errorf("--end web-n1-r1: %d\n%s", code, out)
	}
	for deadline := time.Now().Add(15 * time.Second); alive(cpid) || alive(wpid); time.Sleep(500 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("a web End left the sign-in running (claude %s alive %v, wrapper %s alive %v)",
				cpid, alive(cpid), wpid, alive(wpid))
		}
	}
	if code, out := onPTY("drydock", "signin", "--probe"); code != 0 {
		t.Errorf("--probe after a web End: %d, want 0 (the lock free)\n%s", code, out)
	}

	// Background start's ignored signals, measured on the Feature's real
	// claude with no credential, left at its first screen (no login begun)
	// and killed: started as drydock signin starts it (`claude 0<&0 &` from
	// bash), then in the foreground as the control. Recorded, not asserted
	// (on 2.1.289 neither stays ignored: claude resets both; were they
	// ignored, an outside kill -INT would be, and ^C, a byte in claude's raw
	// mode, would be unaffected).
	sigIgn := func(script string) uint64 {
		t.Helper()
		_, out := onPTY("bash", "-c", script)
		_, hex, ok := strings.Cut(out, "SigIgn:")
		if !ok {
			t.Fatalf("no SigIgn read:\n%s", out)
		}
		f := strings.Fields(hex)
		if len(f) == 0 {
			t.Fatalf("no SigIgn read:\n%s", out)
		}
		v, err := strconv.ParseUint(f[0], 16, 64)
		if err != nil {
			t.Fatalf("SigIgn %q: %v", f[0], err)
		}
		return v
	}
	const sigint, sigquit = 1 << (2 - 1), 1 << (3 - 1)
	read := `sleep 8; s=$(grep '^SigIgn' /proc/$pid/status); kill -KILL $pid; wait $pid; printf '\n%s\n' "$s"`
	bg := sigIgn(`claude 0<&0 & pid=$!; ` + read)
	fg := sigIgn(`(sleep 8; grep '^SigIgn' /proc/$$/status >/dev/tty 2>&1; kill -KILL $$) & exec claude`)
	if fg&(sigint|sigquit) != 0 {
		t.Errorf("control: the foreground claude ignores SIGINT/SIGQUIT (SigIgn %x)", fg)
	}
	t.Logf("background claude: SIGINT ignored %v, SIGQUIT ignored %v (SigIgn %x; foreground %x)",
		bg&sigint != 0, bg&sigquit != 0, bg, fg)

	// The delete: the logout by exec, then the volume, then the row.
	for deadline := time.Now().Add(time.Minute); ; time.Sleep(500 * time.Millisecond) {
		status, body, _ := c.do("DELETE", "/api/workspaces/"+id+"?confirm="+url.QueryEscape("krelinga/plain"), "")
		if status == http.StatusAccepted {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("delete: %d %s", status, body)
		}
	}
	for deadline := time.Now().Add(5 * time.Minute); ; time.Sleep(time.Second) {
		status, _, _ := c.do("GET", "/api/workspaces/"+id, "")
		if status == http.StatusNotFound {
			break
		}
		if time.Now().After(deadline) {
			var w view
			c.get("/api/workspaces/"+id, &w)
			t.Fatalf("the delete never finished: %s (%s)", w.State, deref(w.StateDetail))
		}
	}
	if left := docker(t, "volume", "ls", "-q", "--filter", "label="+p+".claude-config="+id); left != "" {
		t.Errorf("the workspace's volume outlived its delete: %q", left)
	}
	var logout string
	evs, err := srv.Events.ForWorkspace(context.Background(), id, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for _, ev := range evs {
		if strings.Contains(string(ev.Data), `"step":"claude_logout"`) && strings.Contains(string(ev.Data), `"status":"done"`) {
			logout = string(ev.Data)
		}
	}
	if logout == "" {
		t.Error("the delete ran no claude_logout")
	}
}
