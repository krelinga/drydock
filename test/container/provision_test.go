package container_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/classify"
	"github.com/krelinga/drydock/internal/config"
	"github.com/krelinga/drydock/internal/container"
	"github.com/krelinga/drydock/internal/github/githubtest"
	"github.com/krelinga/drydock/internal/provision"
	"github.com/krelinga/drydock/internal/secrets"
)

// TestCreateWorkspaceThroughTheServer is Phase 2's deliverable in the
// container tier (design §14: "the button produces a running container you
// can devcontainer exec into"): POST /api/workspaces through the real server,
// over its Unix socket and signed in, against the fake GitHub and its git
// remote, with the real devcontainer CLI and Drydock's Feature from this
// checkout, served by a local registry. Two repositories at once — one with
// a devcontainer.json, one without — and both reach running, with the
// container found again by its label.
//
// Three more exercise the repository's devcontainer-lock.json (design §6),
// with a Feature from the same registry whose versions are told apart inside
// the container: one commits a lockfile pinning the older version and gets
// it; the control, the same config with no lockfile, gets the newer. The
// pinned one's lockfile is in sync, as VS Code writes it, and `up` leaves it
// byte for byte — Drydock's Feature has no dependsOn to write into it — so
// those clones are left as cloned. The third commits a stale lockfile, which
// `up` rewrites as VS Code would; Drydock leaves the rewrite and says so.
//
// Two test-only settings, both because the fake GitHub listens on the
// host's loopback: the containers run with --network=host (in the repository's
// config and in the minimal one), and DRYDOCK_GITHUB_HOST is set through the
// remote env. Neither changes what is under test.
func TestCreateWorkspaceThroughTheServer(t *testing.T) {
	needDevcontainer(t)
	pullImage(t, provision.DefaultImage)
	p := prefix(t)

	f := githubtest.New(t, 4242, time.Now)
	hostNetConfig := `{"image":"` + provision.DefaultImage + `","runArgs":["--network=host"]}`
	// alpha declares two ports, one another Compose service's (skipped), and
	// labels one: the port registry's declared rows (PF §13 step 4).
	alphaConfig := `{"image":"` + provision.DefaultImage + `","runArgs":["--network=host"],` +
		`"forwardPorts":[5173,"db:5432"],"portsAttributes":{"5173":{"label":"vite"}}}`
	reg := newFeatureRegistry(t, "1.0.0", "1.1.0")
	markerConfig := `{"image":"` + provision.DefaultImage + `","runArgs":["--network=host"],"features":{"` + reg.Ref + `":{}}}`
	locked := func(id int64, name, lock string) githubtest.Repo {
		r := githubtest.Repo{ID: id, FullName: name, DefaultBranch: "main", PushedAt: time.Now(),
			Files:    []string{"README.md", ".devcontainer/devcontainer.json"},
			Contents: map[string]string{".devcontainer/devcontainer.json": markerConfig}}
		if lock != "" {
			r.Files = append(r.Files, ".devcontainer/devcontainer-lock.json")
			r.Contents[".devcontainer/devcontainer-lock.json"] = lock
		}
		return r
	}
	f.Installations = []githubtest.Installation{{ID: 77, Account: "krelinga", Repos: []githubtest.Repo{
		{ID: 101, FullName: "krelinga/alpha", DefaultBranch: "main", PushedAt: time.Now(),
			Files:    []string{"README.md", ".devcontainer/devcontainer.json"},
			Contents: map[string]string{".devcontainer/devcontainer.json": alphaConfig}},
		{ID: 102, FullName: "krelinga/plain", DefaultBranch: "main", PushedAt: time.Now(),
			Files: []string{"README.md"}},
		locked(103, "krelinga/pinned", reg.lockfile("1.0.0")),
		// A name in GitHub's whole charset, capitals included: the clone
		// keeps its case, and the CLI lowercases only the image's name.
		locked(104, "krelinga/Un.Pinned_Repo", ""),
		// Stale: written before the configuration declared the marker.
		locked(105, "krelinga/stale", "{\n  \"features\": {}\n}\n"),
		// docker-in-docker: its Feature sets privileged, which is host root
		// (§13.4), so the create stops for an approval, and runs once given.
		{ID: 106, FullName: "krelinga/dind", DefaultBranch: "main", PushedAt: time.Now(),
			Files: []string{"README.md", ".devcontainer/devcontainer.json"},
			Contents: map[string]string{".devcontainer/devcontainer.json": `{"image":"` + provision.DefaultImage +
				`","runArgs":["--network=host"],"features":{"ghcr.io/devcontainers/features/docker-in-docker:2":{"moby":false}}}`}},
	}}}
	f.EnableGit(t)

	// Short paths: a Unix socket's path is limited to 108 bytes.
	dir, err := os.MkdirTemp("", "ddp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	u, _ := user.Current()
	g, _ := user.LookupGroupId(u.Gid)
	key := filepath.Join(dir, "app.pem")
	os.WriteFile(key, githubtest.KeyPEM(t), 0o400)
	secretsKey := filepath.Join(dir, "secrets.key")
	masterKey := make([]byte, secrets.KeySize)
	rand.Read(masterKey)
	os.WriteFile(secretsKey, masterKey, 0o400)
	cfg := config.Default()
	// The shared mode, retired at serve's boundary (cmd/drydock) but still
	// run by the server package until the flag goes (stage 3's PR 3).
	cfg.ClaudeMode = config.ClaudeShared
	// Not a test of the disk: the runner's own fill must never refuse its creates (design §12).
	cfg.DiskLimitPercent = 100
	cfg.SecretsKey = secretsKey
	cfg.UIOrigin, cfg.UIHost = "https://drydock.test", "drydock.test"
	cfg.DatabasePath = filepath.Join(dir, "drydock.db")
	cfg.APISocket, cfg.PreviewSocket = filepath.Join(dir, "http.sock"), filepath.Join(dir, "preview.sock")
	cfg.BrokerDir, cfg.WorkspaceRoot = filepath.Join(dir, "sock"), filepath.Join(dir, "ws")
	cfg.SocketGroup, cfg.LabelPrefix = g.Name, p
	cfg.GitHubAppID, cfg.GitHubAppKey, cfg.GitHubAPI = 4242, key, f.URL
	cfg.BotName, cfg.BotEmail = "krelinga-drydock-dev[bot]", botEmail
	cfg.Feature = reg.Drydock
	cfg.ClaudeVolume = claudeVolume(p)

	srv, err := newServer(context.Background(), cfg)
	if err != nil {
		t.Fatal(err)
	}
	srv.Provisioner.Cloner.BaseURL = f.URL
	srv.Provisioner.Config = []byte(hostNetConfig)
	// The runArgs the test needs (above) is host access: approved, as the
	// operator would, before anything runs (design §6).
	approveHostNetwork(t, srv.DB.DB, 101, 102, 103, 104, 105)
	srv.Provisioner.RemoteEnv = map[string]string{"DRYDOCK_GITHUB_HOST": strings.TrimPrefix(f.URL, "http://")}
	noLogin(t, srv.DB.DB, cfg.ClaudeVolume)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-done })

	c := &client{t: t, sock: cfg.APISocket}
	if err := srv.Auth.SetPassword(context.Background(), "correct horse battery staple"); err != nil {
		t.Fatal(err)
	}
	c.cookie = c.signIn("correct horse battery staple")

	// The catalog fills at boot.
	deadline := time.Now().Add(10 * time.Second)
	for {
		var repos struct{ Repos []struct{ ID int64 } }
		c.get("/api/repos", &repos)
		if len(repos.Repos) == 6 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the catalog never filled")
		}
		time.Sleep(50 * time.Millisecond)
	}

	// A secret granted to the configured repository alone, so a provisioned
	// container's broker socket answers GET-SECRETS as well as GET-TOKEN.
	canary := fmt.Sprintf("Pv%x", time.Now().UnixNano())
	if _, err := srv.Secrets.Put(context.Background(), "PROVISION_CANARY", canary, "nothing; a test value", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := srv.Secrets.SetGrants(context.Background(), "PROVISION_CANARY", []int64{101}, false); err != nil {
		t.Fatal(err)
	}

	ids := map[string]string{}
	// Each repository's clone folder: its name without the owner.
	folders := map[string]string{"101": "alpha", "102": "plain", "103": "pinned", "104": "Un.Pinned_Repo", "105": "stale", "106": "dind"}
	for _, repo := range []string{"101", "102", "103", "104", "105", "106"} {
		status, body := c.post("/api/workspaces", `{"repository_id":`+repo+`}`)
		var created struct{ ID string }
		if status != 202 || json.Unmarshal([]byte(body), &created) != nil || created.ID == "" {
			t.Fatalf("create %s: %d %s", repo, status, body)
		}
		ids[repo] = created.ID
	}

	type view struct {
		State       string
		StateDetail *string `json:"state_detail"`
		ContainerID *string `json:"container_id"`
		Steps       map[string]struct{ Status, Detail string }
		Events      []runEvent
		Supervisor  *struct{ State, Reason string }
		Approval    *struct {
			Hash  string
			Added []struct{ Field, Source string }
		}
	}

	// docker-in-docker waits, stopped, for the operator: its request names
	// the Feature's privileged — the approved runArgs is a different subset
	// once privileged joins it, so that is asked again too — and nothing was
	// built. Approved, it runs privileged.
	deadline = time.Now().Add(5 * time.Minute)
	var dind view
	for dind.Approval == nil {
		if time.Now().After(deadline) {
			t.Fatalf("docker-in-docker never asked for an approval: %+v", dind)
		}
		time.Sleep(time.Second)
		dind = view{}
		c.get("/api/workspaces/"+ids["106"], &dind)
		if dind.State == "running" || dind.State == "failed" {
			t.Fatalf("docker-in-docker ran without an approval: %s (%s)", dind.State, deref(dind.StateDetail))
		}
	}
	var added []string
	for _, a := range dind.Approval.Added {
		added = append(added, a.Field+"/"+a.Source)
	}
	if dind.State != "stopped" || strings.Join(added, " ") != "privileged/feature_or_image runArgs/repository" ||
		dind.Steps["resolve_config"].Status != "needs_approval" || dind.Steps["up"].Status != "" {
		t.Errorf("docker-in-docker's request: %s %v %+v", dind.State, added, dind.Steps)
	}
	if got := docker(t, "ps", "-aq", "--filter", "label="+p+".workspace="+ids["106"]); got != "" {
		t.Errorf("a container exists before the approval: %q", got)
	}
	if status, body := c.post("/api/workspaces/"+ids["106"]+"/config-approval", `{"hash":"`+dind.Approval.Hash+`"}`); status != 202 {
		t.Fatalf("approve docker-in-docker: %d %s", status, body)
	}
	t.Cleanup(func() {
		// Its Feature's named volume, which no delete takes: after the
		// container, so it is free.
		out, _ := exec.Command("docker", "ps", "-aq", "--filter", "label="+p+".workspace="+ids["106"]).Output()
		for _, cid := range strings.Fields(string(out)) {
			vols, _ := exec.Command("docker", "inspect", "-f", `{{range .Mounts}}{{if eq .Type "volume"}}{{.Name}} {{end}}{{end}}`, cid).Output()
			exec.Command("docker", "rm", "-f", cid).Run()
			for _, v := range strings.Fields(string(vols)) {
				if strings.HasPrefix(v, "dind-var-lib-docker-") {
					exec.Command("docker", "volume", "rm", "-f", v).Run()
				}
			}
		}
	})

	views := map[string]view{}
	deadline = time.Now().Add(15 * time.Minute)
	for len(views) < len(ids) {
		if time.Now().After(deadline) {
			t.Fatalf("not all settled in time: %+v", views)
		}
		time.Sleep(time.Second)
		for repo, id := range ids {
			var v view
			c.get("/api/workspaces/"+id, &v)
			if settled(t, v.State, v.Events) {
				views[repo] = v
			}
		}
	}
	for repo, v := range views {
		if v.State != "running" {
			t.Errorf("repository %s: %s (%s); steps %+v", repo, v.State, deref(v.StateDetail), v.Steps)
			continue
		}
		// Step 8 handed the workspace to the supervisor, which — no one
		// being signed in on the test volume — started no server and waits.
		if st := v.Steps["session_server"]; st.Status != "done" {
			t.Errorf("repository %s: session_server %+v", repo, st)
		}
		if v.Supervisor == nil || v.Supervisor.State != "awaiting_login" || v.Supervisor.Reason != "signed_out" {
			t.Errorf("repository %s: supervisor %+v; want awaiting_login/signed_out", repo, v.Supervisor)
		}
		// Docker is the truth: the container the row names is the one
		// carrying this workspace's label, and it is running.
		found := docker(t, "ps", "-q", "--no-trunc", "--filter", "label="+p+".workspace="+ids[repo])
		if v.ContainerID == nil || found != *v.ContainerID {
			t.Errorf("repository %s: row says %v, docker says %q", repo, v.ContainerID, found)
		}
	}
	if t.Failed() {
		return
	}
	// Each clone is named after its repository, in the repository's case
	// (design §6 step 2): the folder the container is labelled with and
	// mounts, the workspace folder the CLI made of it, /workspaces/<name>,
	// and the image the CLI built, vsc-<name lowercased>-<hash>, one of the
	// names container.BuiltImages computes for the folder — so the VS Code
	// window's title starts with the repository.
	for repo, name := range folders {
		clone := filepath.Join(cfg.WorkspaceRoot, ids[repo], name)
		cid := *views[repo].ContainerID
		if got := docker(t, "inspect", "-f", `{{index .Config.Labels "devcontainer.local_folder"}}`, cid); got != clone {
			t.Errorf("repository %s: local_folder %q; want %q", repo, got, clone)
		}
		if got := docker(t, "inspect", "-f", `{{range .Mounts}}{{if eq .Source "`+clone+`"}}{{.Destination}}{{end}}{{end}}`, cid); got != "/workspaces/"+name {
			t.Errorf("repository %s: the clone is mounted at %q; want /workspaces/%s", repo, got, name)
		}
		built, err := container.BuiltImages(clone)
		image := docker(t, "inspect", "-f", "{{.Config.Image}}", cid)
		if err != nil || !strings.HasPrefix(image, "vsc-"+strings.ToLower(name)+"-") || !slices.Contains(built, image) {
			t.Errorf("repository %s: image %q; want one of %q (%v)", repo, image, built, err)
		}
	}
	if d := views["102"].Steps["resolve_config"].Detail; !strings.Contains(d, "minimal configuration") {
		t.Errorf("the plain repository's resolve_config says %q", d)
	}
	if d := views["101"].Steps["resolve_config"].Detail; !strings.Contains(d, "host access the operator approved for this repository: runArgs.") {
		t.Errorf("the configured repository's resolve_config says %q", d)
	}
	// The ports alpha's configuration declares, read through the real CLI's
	// read-configuration, are listed — declared, labelled, off — and the
	// other Compose service's is not; the plain repository, on Drydock's
	// minimal configuration, declares none (the control).
	type portList struct {
		Ports []struct {
			ContainerPort int     `json:"container_port"`
			Label         *string `json:"label"`
			Enabled       bool    `json:"enabled"`
			Declared      bool    `json:"declared"`
			URL           *string `json:"url"`
		} `json:"ports"`
	}
	var alphaPorts, plainPorts portList
	c.get("/api/workspaces/"+ids["101"]+"/ports", &alphaPorts)
	c.get("/api/workspaces/"+ids["102"]+"/ports", &plainPorts)
	if ps := alphaPorts.Ports; len(ps) != 1 || ps[0].ContainerPort != 5173 || ps[0].Label == nil || *ps[0].Label != "vite" ||
		!ps[0].Declared || ps[0].Enabled || ps[0].URL != nil {
		t.Errorf("alpha's declared ports = %+v; want 5173, vite, declared and off", ps)
	}
	if len(plainPorts.Ports) != 0 {
		t.Errorf("the plain repository lists ports %+v", plainPorts.Ports)
	}
	cid := docker(t, "ps", "-q", "--no-trunc", "--filter", "label="+p+".workspace="+ids["106"])
	if got := docker(t, "inspect", "-f", "{{.HostConfig.Privileged}}", cid); got != "true" {
		t.Errorf("the approved docker-in-docker container: privileged=%s", got)
	}

	// Usable: devcontainer exec into each, as the remote user, in the clone.
	execIn := func(repo, script string) (string, error) {
		id := ids[repo]
		args := []string{"exec", "--workspace-folder", filepath.Join(cfg.WorkspaceRoot, id, folders[repo]),
			"--id-label", p + ".workspace=" + id}
		if repo == "102" {
			args = append(args, "--override-config", filepath.Join(cfg.WorkspaceRoot, id, ".drydock", "devcontainer.json"))
		}
		out, err := exec.Command("devcontainer", append(args, "--", "sh", "-c", script)...).Output()
		return string(out), err
	}
	for repo := range views {
		out, err := execIn(repo, "whoami; git log -1 --format=%s; git config user.email")
		if err != nil || !strings.Contains(out, "vscode\nfixture\n"+botEmail) {
			t.Errorf("repository %s: exec %v:\n%s", repo, err, out)
		}
	}
	// The Feature installed is this checkout's, which records where gh came
	// from (the published one before 0.3.0 does not), and gh is there.
	if out, err := execIn("101", "grep GH_INSTALLED_BY= /usr/local/drydock/etc/feature.env && /usr/local/drydock/real/gh --version 2>/dev/null || /usr/bin/gh --version"); err != nil || !strings.Contains(out, "gh version") {
		t.Errorf("the workspace's Feature: exec %v:\n%s", err, out)
	}

	// Claude Code (design §7.1, §11). In every workspace: the pinned version
	// is the claude found, a login shell included; CLAUDE_CONFIG_DIR is the
	// one mount at the Feature's path; and postCreate wrote the two keys
	// whose absence hangs a headless remote-control, for the workspace
	// folder — step 7's, /workspaces/<repository name> in the name's own
	// case, which every one of these has, and where exec (and so the
	// session server) runs.
	for repo := range views {
		folder := "/workspaces/" + folders[repo]
		wantClaude := classify.ClaudeCodeVersion + " (Claude Code)\n" + classify.ClaudeCodeVersion + " (Claude Code)\n" +
			"1\n/home/vscode/.claude\n1\n[true,true]\n" + folder + "\n"
		out, err := execIn(repo, `claude --version; bash -lc 'claude --version'; echo "$DISABLE_AUTOUPDATER"; echo "$CLAUDE_CONFIG_DIR"
awk '$5 == "/home/vscode/.claude"' /proc/self/mountinfo | wc -l
jq -c --arg ws "`+folder+`" '[.remoteDialogSeen, .projects[$ws].hasTrustDialogAccepted]' "$CLAUDE_CONFIG_DIR/.claude.json"
pwd`)
		if err != nil || out != wantClaude {
			t.Errorf("repository %s: Claude Code in the container: exec %v:\n%s\nwant:\n%s", repo, err, out, wantClaude)
		}
	}
	// And it is one volume, the configured one, in all of them — Docker's
	// answer, not the container's — and local and labelled as step 4 made
	// it. The sharing itself, seen from inside: what one workspace writes
	// there, another reads.
	for repo, id := range ids {
		cid := docker(t, "ps", "-q", "--no-trunc", "--filter", "label="+p+".workspace="+id)
		if got := docker(t, "inspect", "-f", `{{range .Mounts}}{{if eq .Destination "/home/vscode/.claude"}}{{.Type}} {{.Name}}{{end}}{{end}}`, cid); got != "volume "+claudeVolume(p) {
			t.Errorf("repository %s: /home/vscode/.claude is %q", repo, got)
		}
	}
	if got := docker(t, "volume", "inspect", "-f", `{{.Driver}} {{index .Labels "`+p+`.claude-config"}} {{len .Options}}`, claudeVolume(p)); got != "local true 0" {
		t.Errorf("the shared volume: %q", got)
	}
	shared := fmt.Sprintf("shared-%x", time.Now().UnixNano())
	if _, err := execIn("101", `echo `+shared+` > "$CLAUDE_CONFIG_DIR/drydock-test-shared"`); err != nil {
		t.Fatal(err)
	}
	if out, err := execIn("102", `cat "$CLAUDE_CONFIG_DIR/drydock-test-shared"`); err != nil || strings.TrimSpace(out) != shared {
		t.Errorf("what one workspace wrote to the shared volume, another read as %q (%v)", out, err)
	}

	// Secrets reach a provisioned container the way Claude Code would run a
	// command: the Feature's CLAUDE_ENV_FILE, then the command. The granted
	// repository's container gets the value; the other's prelude succeeds,
	// silently, with nothing — its socket is its own, and the grant is not.
	prelude := `eval "$(cat "$CLAUDE_ENV_FILE")" && printf '[%s]' "${PROVISION_CANARY-unset}"`
	if out, err := execIn("101", prelude); err != nil || out != "["+canary+"]" {
		t.Errorf("the granted workspace: exec %v, got %q", err, out)
	}
	if out, err := execIn("102", prelude); err != nil || out != "[unset]" {
		t.Errorf("the ungranted workspace: exec %v, got %q", err, out)
	}

	// The committed lockfile was honoured: the pinned version is installed,
	// where the same configuration without a lockfile gets the newest. The
	// control is what makes the pin's assertion mean something — a registry
	// whose major tag served 1.0.0 would pass it vacuously.
	for repo, want := range map[string]string{"103": "1.0.0", "104": "1.1.0", "105": "1.1.0"} {
		if out, err := execIn(repo, "cat "+markerPath); err != nil || strings.TrimSpace(out) != want {
			t.Errorf("repository %s: the Feature installed %q (%v); want %s", repo, strings.TrimSpace(out), err, want)
		}
	}
	if d := views["103"].Steps["resolve_config"].Detail; !strings.Contains(d, "lockfile") {
		t.Errorf("the pinned repository's resolve_config says %q", d)
	}

	// No clone was touched but the stale one's. For the plain repository the
	// minimal config is beside the clone, never in it; where no lockfile is
	// committed `up` created none (it does with no lockfile flag, measured);
	// and an in-sync lockfile is byte for byte as cloned, with nothing put
	// back — Drydock no longer puts anything back. The stale lockfile is the
	// control: the same comparison does see a rewrite, which `up` left and
	// the up step names.
	for repo, id := range ids {
		clone := filepath.Join(cfg.WorkspaceRoot, id, folders[repo])
		want := ""
		if repo == "105" {
			want = " M .devcontainer/devcontainer-lock.json\n"
		}
		if out, err := exec.Command("git", "-C", clone, "status", "--porcelain", "--ignored").CombinedOutput(); err != nil || string(out) != want {
			t.Errorf("repository %s: the clone's status is %q (%v); want %q", repo, out, err, want)
		}
		d := views[repo].Steps["up"].Detail
		if (repo == "105") != strings.Contains(d, `rewrote ".devcontainer/devcontainer-lock.json"`) {
			t.Errorf("repository %s: the up step says %q", repo, d)
		}
	}
	if b, err := os.ReadFile(filepath.Join(cfg.WorkspaceRoot, ids["105"], "stale", ".devcontainer", "devcontainer-lock.json")); err != nil || !strings.Contains(string(b), reg.Ref) {
		t.Errorf("the stale lockfile was rewritten to %q (%v); want an entry for %s", b, err, reg.Ref)
	}

	// The canary sweep (testing §4.2): no installation token in the
	// workspace tree, its .git/config, or the database's raw bytes — the
	// event log lives there. The control is that the same sweep finds the
	// marker it should: the README in the clone, and a workspace id in the
	// database.
	tokens := f.IssuedTokens()
	if len(tokens) == 0 {
		t.Fatal("no token was issued, so the sweep would prove nothing")
	}
	var corpus bytes.Buffer
	filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Type().IsRegular() {
			b, _ := os.ReadFile(path)
			corpus.Write(b)
		}
		return nil
	})
	for _, marker := range []string{"README.md\n", ids["101"]} {
		if !bytes.Contains(corpus.Bytes(), []byte(marker)) {
			t.Fatalf("the sweep missed the marker %q", marker)
		}
	}
	for _, tok := range tokens {
		if bytes.Contains(corpus.Bytes(), []byte(tok)) {
			t.Errorf("an installation token survived in the workspace tree or the database")
		}
	}
	if bytes.Contains(corpus.Bytes(), []byte(canary)) {
		t.Errorf("the secret's value is in plain text in the workspace tree or the database")
	}
}

func deref(s *string) string {
	if s == nil {
		return "<nil>"
	}
	return *s
}

// client is a signed-in browser, minus the browser: requests over the API
// socket with the Host, Origin and forwarded address Caddy would send.
type client struct {
	t      *testing.T
	sock   string
	cookie string
}

func (c *client) do(method, path, body string) (int, string, *http.Response) {
	c.t.Helper()
	hc := &http.Client{Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
		var d net.Dialer
		return d.DialContext(ctx, "unix", c.sock)
	}}}
	req, _ := http.NewRequest(method, "http://drydock.test"+path, strings.NewReader(body))
	req.Header.Set("Origin", "https://drydock.test")
	req.Header.Set("X-Forwarded-For", "192.0.2.10")
	if c.cookie != "" {
		req.AddCookie(&http.Cookie{Name: "__Host-drydock", Value: c.cookie})
	}
	resp, err := hc.Do(req)
	if err != nil {
		c.t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp
}

func (c *client) signIn(password string) string {
	c.t.Helper()
	status, body, resp := c.do("POST", "/api/auth/session", fmt.Sprintf(`{"password":%q}`, password))
	if status != 204 {
		c.t.Fatalf("sign-in: %d %s", status, body)
	}
	for _, ck := range resp.Cookies() {
		if ck.Name == "__Host-drydock" {
			return ck.Value
		}
	}
	c.t.Fatal("no session cookie")
	return ""
}

func (c *client) get(path string, v any) {
	c.t.Helper()
	status, body, _ := c.do("GET", path, "")
	if status != 200 || json.Unmarshal([]byte(body), v) != nil {
		c.t.Fatalf("GET %s: %d %s", path, status, body)
	}
}

func (c *client) post(path, body string) (int, string) {
	c.t.Helper()
	status, b, _ := c.do("POST", path, body)
	return status, b
}

// runEvent is one of the detail view's events, as far as settled reads it.
type runEvent struct {
	ID   int64           `json:"id"`
	Kind string          `json:"kind"`
	Data json.RawMessage `json:"data"`
}

// settled reports whether a provisioning run has ended: failed, or running
// with *this run's* step 8 ended — an end written after the newest move into
// running. Running is entered before step 8 runs (design §6), and until step
// 8 returns the run is in flight and a stop or rebuild is refused
// in_progress; the view's steps are the newest per step across the
// workspace's history, so on a start or a rebuild a read just after the move
// shows the previous run's step 8 done. A view that says running with no
// move among its events (the newest 50) had the move pushed out of that
// window, and the rule fails the test saying so (Fatal: a panic would take
// the rest of the container tier with it) rather than report a false "never
// settled" at the deadline. internal/server's settled (step8_test.go) holds
// the same rule and pins its cases; change both together.
func settledRule(state string, evs []runEvent) (bool, error) {
	if state == "failed" {
		return true, nil
	}
	var moved, ended int64
	for _, e := range evs {
		var d struct{ State, From, Step, Status string }
		if json.Unmarshal(e.Data, &d) != nil {
			continue
		}
		switch {
		case e.Kind == "workspace.state" && d.State == "running" && d.From != "running":
			moved = max(moved, e.ID)
		case e.Kind == "workspace.step" && d.Step == "session_server" && (d.Status == "done" || d.Status == "failed"):
			ended = max(ended, e.ID)
		}
	}
	if state == "running" && moved == 0 {
		return false, fmt.Errorf("settled: running, but no move into running among the view's %d events: "+
			"more than the detail view's window were written since, so this run's step 8 cannot be told apart; "+
			"read the workspace's events from /api/events instead", len(evs))
	}
	return state == "running" && ended > moved, nil
}

// settled is settledRule for a test: a view it cannot judge ends the test
// (Fatal, not a panic, which would take every later test in the package
// with it).
func settled(t testing.TB, state string, evs []runEvent) bool {
	t.Helper()
	ok, err := settledRule(state, evs)
	if err != nil {
		t.Fatal(err)
	}
	return ok
}
