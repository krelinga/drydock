package container_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"os/user"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/config"
	"github.com/krelinga/drydock/internal/github/githubtest"
	"github.com/krelinga/drydock/internal/provision"
)

// TestThePerWorkspaceModeEndToEnd is the per-workspace mode
// (per-workspace-claude design) through the real server, the real
// devcontainer CLI and this checkout's Feature in that mode, with no login
// anywhere — never a real one:
//
//   - the workspace reaches running: step 7 read the Feature's own record of
//     its mode, and refuses a mismatch;
//   - its config volume is its own — named and labelled for it — and mounted
//     at the container's CLAUDE_CONFIG_DIR, and no shared volume exists;
//   - its sign-in check ran the pinned claude's `auth status` in its own
//     container and recorded signed_out, through the view;
//   - New session is refused not_signed_in, beside End, which is allowed
//     (the control: the route and the gate are live, the refusal is the
//     sign-in's);
//   - the fleet-wide sign-in answers claude_per_workspace;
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
	cfg.ClaudeVolume = claudeVolume(p)
	cfg.ClaudeMode = config.ClaudePerWorkspace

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

	// The workspace's own volume, mounted at CLAUDE_CONFIG_DIR; no shared one.
	vols := strings.Fields(docker(t, "volume", "ls", "-q", "--filter", "label="+p+".claude-config="+id))
	if len(vols) != 1 {
		t.Fatalf("the workspace's volumes %q; want one", vols)
	}
	cid := *v.ContainerID
	configDir := docker(t, "exec", cid, "sh", "-c", `printf %s "$CLAUDE_CONFIG_DIR"`)
	if got := docker(t, "inspect", "-f", `{{range .Mounts}}{{if eq .Name "`+vols[0]+`"}}{{.Destination}}{{end}}{{end}}`, cid); got == "" || got != configDir {
		t.Errorf("the volume is mounted at %q; CLAUDE_CONFIG_DIR is %q", got, configDir)
	}
	if shared := docker(t, "volume", "ls", "-q", "--filter", "name=^"+cfg.ClaudeVolume+"$"); shared != "" {
		t.Errorf("a shared volume exists in the per-workspace mode: %q", shared)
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
	if status, body, _ := c.do("GET", "/api/auth/claude", ""); status != http.StatusConflict || !strings.Contains(body, "claude_per_workspace") {
		t.Errorf("the fleet sign-in: %d %s", status, body)
	}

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
