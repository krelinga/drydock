package docs

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"
)

// The connect ritual is a script (test/rituals/vscode-connect/run.sh) and a
// document (test/rituals/vscode-connect.md) that says why each step exists.
// These tests keep the two together and the script's pure half honest; the
// live half needs a laptop, VS Code and a real server, and is the ritual.

const (
	connectDir = "test/rituals/vscode-connect"
	connectDoc = "test/rituals/vscode-connect.md"
)

// updateGolden rewrites the goldens (and the document's example record)
// instead of comparing: DRYDOCK_UPDATE_GOLDEN=1 go test ./test/docs.
var updateGolden = os.Getenv("DRYDOCK_UPDATE_GOLDEN") != ""

func needBash(t *testing.T) string {
	t.Helper()
	b, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("bash is not installed")
	}
	return b
}

// libSh runs script after sourcing lib.sh with a fresh RITUAL_STATE.
func libSh(t *testing.T, script string) string {
	t.Helper()
	bash := needBash(t)
	lib, err := filepath.Abs(filepath.Join(root, connectDir, "lib.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bash, "-c", `set -u; . "$1"; RITUAL_STATE=$2; `+script, "bash", lib, t.TempDir())
	cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("bash: %v\n%s\n%s", err, out.String(), errb.String())
	}
	return out.String()
}

func TestRitualConnectShellcheck(t *testing.T) {
	sc, err := exec.LookPath("shellcheck")
	if err != nil {
		if os.Getenv("DRYDOCK_REQUIRE_SHELLCHECK") != "" {
			t.Fatal("DRYDOCK_REQUIRE_SHELLCHECK is set and shellcheck is not installed")
		}
		t.Skip("shellcheck is not installed (set DRYDOCK_REQUIRE_SHELLCHECK to fail instead)")
	}
	// The positive control: shellcheck does fail a script with a fault.
	bad := filepath.Join(t.TempDir(), "bad.sh")
	if err := os.WriteFile(bad, []byte("#!/usr/bin/env bash\nrm -rf $1/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if exec.Command(sc, bad).Run() == nil {
		t.Fatal("shellcheck passed a script with an unquoted expansion: the check below would prove nothing")
	}
	cmd := exec.Command(sc, "-x", "run.sh", "lib.sh", "testdata/example-run.sh")
	cmd.Dir = filepath.Join(root, connectDir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("shellcheck: %v\n%s", err, out)
	}
}

// The dry run is the plan: every automatic step and every question, in
// order. Its golden is reviewed like code, so a new prompt is seen in review.
func TestRitualConnectDryRun(t *testing.T) {
	bash := needBash(t)
	home := t.TempDir()
	out := filepath.Join(t.TempDir(), "out")
	data := filepath.Join(t.TempDir(), "vscode")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command(bash, append([]string{filepath.Join(root, connectDir, "run.sh"), "--dry-run",
			"--url", "https://drydock.example.com", "--ssh", "me@devbox", "--release", "vX.Y.Z",
			"--out", out, "--vscode-data", data}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+home, "DRYDOCK_RITUAL_OS=macos", "LC_ALL=C.UTF-8")
		var o, e bytes.Buffer
		cmd.Stdout, cmd.Stderr = &o, &e
		if err := cmd.Run(); err != nil {
			t.Fatalf("run.sh --dry-run: %v\n%s\n%s", err, o.String(), e.String())
		}
		if e.Len() != 0 {
			t.Fatalf("run.sh --dry-run wrote to stderr:\n%s", e.String())
		}
		return strings.NewReplacer(out, "<out>", data, "<vscode-data>").Replace(o.String())
	}
	got := run("--dind-repo", "owner/dind")
	golden(t, filepath.Join(root, connectDir, "testdata/dry-run.golden"), got)

	// Without a docker-in-docker repository, 1.6 and 1.7 say they are not run.
	if plain := run(); !strings.Contains(plain, "auto: not run: no --dind-repo") || strings.Contains(plain, "Q1.6") {
		t.Errorf("without --dind-repo the plan still asks 1.6's questions:\n%s", plain)
	}
	// A dry run touches nothing: no record directory, no VS Code data, nothing in HOME.
	for _, p := range []string{out, data} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Errorf("the dry run created %s", p)
		}
	}
	if ents, _ := os.ReadDir(home); len(ents) != 0 {
		t.Errorf("the dry run wrote into HOME: %v", ents)
	}
}

// Every question the script can ask has a row in the document, and the
// document names no question the script does not ask.
func TestRitualConnectQuestionsDocumented(t *testing.T) {
	script, err := os.ReadFile(filepath.Join(root, connectDir, "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile(filepath.Join(root, connectDoc))
	if err != nil {
		t.Fatal(err)
	}
	asked := ids(regexp.MustCompile(`\b(Q[0-9]\.[0-9][a-z]?)\b`), script)
	documented := ids(regexp.MustCompile("`(Q[0-9]\\.[0-9][a-z]?)`"), doc)
	if len(asked) < 20 {
		t.Fatalf("found only %d question ids in run.sh: the pattern is wrong", len(asked))
	}
	if strings.Join(asked, " ") != strings.Join(documented, " ") {
		t.Fatalf("run.sh asks %v\nvscode-connect.md documents %v", asked, documented)
	}
}

func ids(re *regexp.Regexp, b []byte) []string {
	seen := map[string]bool{}
	for _, m := range re.FindAllSubmatch(b, -1) {
		seen[string(m[1])] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// The document's example record is lib.sh's rendering of
// testdata/example-run.sh, so the format the document describes is the one
// the script writes.
func TestRitualConnectExampleRecord(t *testing.T) {
	fixture, err := filepath.Abs(filepath.Join(root, connectDir, "testdata/example-run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	got := libSh(t, `. "`+fixture+`"; render_record`)
	path := filepath.Join(root, connectDoc)
	doc, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	re := regexp.MustCompile("(?s)(<!-- example record: rendered from vscode-connect/testdata/example-run.sh by test/docs -->\n```text\n)(.*?)(```\n)")
	m := re.FindSubmatchIndex(doc)
	if m == nil {
		t.Fatal("vscode-connect.md has no example record block")
	}
	if updateGolden {
		doc = append(append(append([]byte{}, doc[:m[3]]...), got...), doc[m[5]:]...)
		if err := os.WriteFile(path, doc, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	if want := string(doc[m[4]:m[5]]); want != got {
		t.Fatalf("vscode-connect.md's example record is not what lib.sh renders (DRYDOCK_UPDATE_GOLDEN=1 rewrites it):\n--- doc\n%s\n--- rendered\n%s", want, got)
	}
	// Every row is explicit: nothing renders blank.
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		if strings.HasSuffix(line, " ") || strings.TrimSpace(line) == "" {
			t.Errorf("a blank row in the record: %q", line)
		}
	}
}

func TestRitualConnectRecordRows(t *testing.T) {
	got := libSh(t, `
check 1.1 ok version; finish 1.1
check 1.2 ok refused; check 1.2 fail 'the fake token signed in (release blocker)'; check 1.2 fail 'no Signed in message'; finish 1.2
check 1.3 ok notification
skip 1.6 'no --dind-repo given'
check 1.9 ok used; finish 1.9; step_note 1.9 'a note'
render_record`)
	for _, want := range []string{
		"  1.1 install                        pass\n",
		"  1.2 sign in                        fail (the fake token signed in (release blocker); no Signed in message)\n",
		"  1.3 clone                          not run (interrupted during this step)\n",
		"  1.4 connect                        not run (the run stopped before this step)\n",
		"  1.6 approve + dind                 not run (no --dind-repo given)\n",
		"  1.9 used                           pass — a note\n",
		"  #2 (2.3)                           not run (the run stopped before this step)\n",
		"Answers (verbatim):\n  none\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the record lacks %q:\n%s", want, got)
		}
	}
}

func TestRitualConnectVerdicts(t *testing.T) {
	for _, c := range []struct{ call, want string }{
		{`verdict_2 y n 'ran, returned undefined' attached-container`, "holds"},
		{`verdict_2 y n 'ran, returned undefined' ''`, "holds — but no refused line was found in a Drydock log"},
		{`verdict_2 y y 'ran, returned undefined' attached-container`, "broken (something showed in another window)"},
		{`verdict_2 n n 'ran, returned undefined' ''`, "broken (no refusal in the container window)"},
		{`verdict_2 y n 'ran, returned true' attached-container`, "broken (the call ran, returned true)"},
		{`verdict_2 y n 'no answer within 60000 ms' attached-container`, "inconclusive (the refusal was not dismissed within the probe's minute)"},
		{`verdict_2 y n '' attached-container`, "inconclusive (the probe logged no #2 result)"},
		{`verdict_3 attached-container`, "attached-container"},
		{`verdict_3 ''`, "not recorded (no refused line was found in a Drydock log)"},
		{`verdict_4 'the dialog is still open after every attempt (the belief holds). Close it yourself now.'`, "holds"},
		{`verdict_4 'the dialog closed with no key pressed: dismissed (the belief is WRONG)'`, "broken (the dialog closed with no key pressed)"},
		{`verdict_4 ''`, "inconclusive (the probe logged no #4 result)"},
		{`verdict_5 y y`, "can"},
		{`verdict_5 y n`, "cannot"},
		{`verdict_5 n y`, "inconclusive (the control failed)"},
		{`verdict_6 y y y n n`, "holds"},
		{`verdict_6 n y y n n`, "holds (url); inconclusive (proxy: the control did not fail)"},
		{`verdict_6 y n y n n`, "inconclusive (the remote settings did not apply: no Spaces: 7)"},
		{`verdict_6 y y n n n`, "broken (url)"},
		{`verdict_6 y y y y n`, "broken (url)"},
		{`verdict_6 y y y n y`, "broken (http.*)"},
		{`verdict_6 y y n n y`, "broken (url, http.*)"},
		{`verdict_6_control y`, "failed as expected"},
		{`verdict_6_control n`, "did not fail"},
	} {
		if got := strings.TrimSuffix(libSh(t, c.call), "\n"); got != c.want {
			t.Errorf("%s = %q, want %q", c.call, got, c.want)
		}
	}
}

func TestRitualConnectParsers(t *testing.T) {
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	for _, c := range []struct{ call, want string }{
		// internal/vscode.Authority's two forms: a bare lowercase host, and hex JSON.
		{`link_ssh_host 'vscode://vscode-remote/attached-container+7b7d@ssh-remote+devbox/workspaces/x'`, "devbox"},
		{`link_ssh_host 'vscode://vscode-remote/attached-container+7b7d@ssh-remote+7b22686f73744e616d65223a22646576626f78222c2275736572223a226d65222c22706f7274223a323232327d/workspaces/x'`, "me@devbox:2222"},
		{`link_ssh_host 'vscode://vscode-remote/attached-container+7b7d@ssh-remote+deadbeef/workspaces/x'`, "deadbeef"},
		{`link_ssh_host 'https://example.com/'`, ""},
		// A host the server should never send is dropped, not handed to ssh: {"hostName":"-oProxyCommand=x"}.
		{`link_ssh_host 'vscode://vscode-remote/attached-container+7b7d@ssh-remote+7b22686f73744e616d65223a222d6f50726f7879436f6d6d616e643d78227d/w'`, ""},
		{`valid_ssh_host 'me@devbox:2222' && echo yes`, "yes"},
		{`valid_ssh_host '-oProxyCommand=x' || echo no`, "no"},
		{`valid_ssh_host 'devbox:0' || echo no`, "no"},
		{`printf '2026-12-12 10:00:00.001 [info] a\n2026-12-12 10:05:00.000 [info] b\n' | vscode_log_since '2026-12-12 10:01:00'`, "2026-12-12 10:05:00.000 [info] b"},
		{`printf '%s\n' '2026-12-12 10:00:00.001 [info] drydock.refreshRepositories: refused in a attached-container window (§8 rule 1)' '2026-12-12 10:01:00.001 [info] drydock.refreshRepositories: refused in a dev-container window (§8 rule 1)' | refused_kind`, "dev-container"},
		{`printf 'x\n' | refused_kind`, ""},
		{`probe_2_return < "$PROBE"`, "ran, returned undefined"},
		{`probe_4_result < "$PROBE"`, "the dialog is still open after every attempt (the belief holds). Close it yourself now."},
		{`probe_4_closed < "$PROBE"`, "dismissed"},
		{`probe_4_dialogstyle < "$PROBE"`, "native"},
		{`probe_4_notfound < "$PROBE"`, "workbench.action.quickInputAccept, workbench.action.dialog.accept"},
		{`printf 'x\n' | probe_4_notfound`, "none"},
		{`probe_4_acceptors < "$PROBE" | wc -l | tr -d ' '`, "5"},
		{`probe_where < "$PROBE"`, `{"remoteName":"attached-container","platform":"linux","hostname":"0123456789ab","dockerenv":true}; in a container: true`},
		{`probe_5_hostname < "$PROBE"`, "0123456789ab"},
		{`probe_5_lines < "$PROBE" | wc -l | tr -d ' '`, "5"},
	} {
		got := strings.TrimSuffix(libSh(t, `PROBE=`+shq(filepath.Join(root, connectDir, "testdata/probe.log"))+`; `+c.call), "\n")
		if got != c.want {
			t.Errorf("%s = %q, want %q", c.call, got, c.want)
		}
	}
}

func shq(s string) string {
	abs, _ := filepath.Abs(s)
	return "'" + strings.ReplaceAll(abs, "'", `'\''`) + "'"
}

// The laptop's settings.json is JSON with comments, and the script edits it
// in place: one marked line in, and exactly that line out again.
func TestRitualConnectSettingsEdits(t *testing.T) {
	// restored is what the remove leaves: the bytes before, but for `{}`,
	// which the insert opened onto two lines.
	for _, c := range []struct{ name, before, want, restored string }{
		{"object", "{\n  \"a\": 1\n}\n", "{\n  \"http.proxy\": \"x\", // M\n  \"a\": 1\n}\n", ""},
		{"empty object", "{}\n", "{\n  \"http.proxy\": \"x\" // M\n}\n", "{\n}\n"},
		{"empty object with space", "{\n}\n", "{\n  \"http.proxy\": \"x\" // M\n}\n", ""},
		{"comment first", "// mine\n{\n  // \"a\": 2,\n  \"a\": 1,\n}\n", "// mine\n{\n  \"http.proxy\": \"x\", // M\n  // \"a\": 2,\n  \"a\": 1,\n}\n", ""},
		{"a brace in a leading comment", "// {not this one\n{\n  \"a\": 1\n}\n", "// {not this one\n{\n  \"http.proxy\": \"x\", // M\n  \"a\": 1\n}\n", ""},
		{"one line", "{\"a\": 1}\n", "{\n  \"http.proxy\": \"x\", // M\n\"a\": 1}\n", "{\n\"a\": 1}\n"},
		{"missing", "", "{\n  \"http.proxy\": \"x\" // M\n}\n", "{\n}\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			f := filepath.Join(dir, "settings.json")
			if c.before != "" {
				if err := os.WriteFile(f, []byte(c.before), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			libSh(t, `jsonc_insert `+shq(f)+` '"http.proxy": "x"' '// M'`)
			if b, _ := os.ReadFile(f); string(b) != c.want {
				t.Fatalf("after the insert:\n%s\nwant:\n%s", b, c.want)
			}
			if got := libSh(t, `jsonc_string `+shq(f)+` http.proxy`); got != "x\n" {
				t.Fatalf("jsonc_string read %q", got)
			}
			libSh(t, `jsonc_remove `+shq(f)+` '// M'`)
			want := c.before
			if c.restored != "" {
				want = c.restored
			}
			if b, _ := os.ReadFile(f); string(b) != want {
				t.Fatalf("after the remove:\n%q\nwant:\n%q", b, want)
			}
			if libSh(t, `jsonc_has `+shq(f)+` http.proxy && echo yes || echo no`) != "no\n" {
				t.Fatal("jsonc_has still finds the removed key")
			}
		})
	}
	// A commented-out key is not a setting.
	f := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(f, []byte("{\n  // \"drydock.url\": \"https://old.example\",\n  \"drydock.url\": \"https://drydock.example.com\"\n}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := libSh(t, `jsonc_string `+shq(f)+` drydock.url`); got != "https://drydock.example.com\n" {
		t.Fatalf("jsonc_string read %q", got)
	}
	// A symlinked settings.json (dotfiles) stays a symlink.
	dir := t.TempDir()
	real := filepath.Join(dir, "real.json")
	link := filepath.Join(dir, "settings.json")
	if err := os.WriteFile(real, []byte("{}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	libSh(t, `jsonc_insert `+shq(link)+` '"k": 1' '// M'`)
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("settings.json is no longer a symlink: %v", err)
	}
	if b, _ := os.ReadFile(real); !strings.Contains(string(b), `"k": 1 // M`) {
		t.Fatalf("the symlink's target was not edited:\n%s", b)
	}
}

func golden(t *testing.T, path, got string) {
	t.Helper()
	if updateGolden {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (DRYDOCK_UPDATE_GOLDEN=1 writes it)", err)
	}
	if string(want) != got {
		t.Fatalf("%s differs (DRYDOCK_UPDATE_GOLDEN=1 rewrites it):\n--- golden\n%s\n--- got\n%s", path, want, got)
	}
}

// runSh sources run.sh's functions (DRYDOCK_RITUAL_FUNCTIONS_ONLY: nothing
// runs) and then script, with stdin, in dir.
func runSh(t *testing.T, script, stdin string) string {
	t.Helper()
	bash := needBash(t)
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq is not installed")
	}
	run, err := filepath.Abs(filepath.Join(root, connectDir, "run.sh"))
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bash, "-c", `r=$1 d=$2; set -- --dry-run; . "$r"; rm -rf "$TMP"; TMP=$d; MARK=$d/mark; `+script, "bash", run, t.TempDir())
	cmd.Env = append(os.Environ(), "DRYDOCK_RITUAL_FUNCTIONS_ONLY=1", "HOME="+t.TempDir(), "LC_ALL=C.UTF-8")
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("bash: %v\n%s\n%s", err, out.String(), errb.String())
	}
	return out.String()
}

// What the server runs is exactly the argv the script meant: each argument
// quoted for the remote shell, whatever it holds. A local sh stands in for
// ssh, which hands the remote shell one string the same way.
func TestRitualConnectRemoteQuoting(t *testing.T) {
	got := runSh(t, `ssh_cmd() { sh -c "$1"; }
remote printf '%s|' 'a b' "it's" '$HOME' '*' '"q"' ';echo no' ''
echo
printf 'piped' | remote cat`, "")
	want := "a b|it's|$HOME|*|\"q\"|;echo no||\npiped"
	if got != want {
		t.Fatalf("remote round trip = %q, want %q", got, want)
	}
	// The positive control: unquoted, the same text is not what was meant.
	if bad := runSh(t, `ssh_cmd() { sh -c "$1"; }; ssh_cmd "printf '%s|' a b;echo no"`, ""); !strings.Contains(bad, "no") {
		t.Fatalf("the control did not misbehave: %q", bad)
	}
}

// The facts the script reads from `docker inspect`: the remote user is the
// last metadata entry's, the folder is the clone's mount, never another's.
func TestRitualConnectInspect(t *testing.T) {
	fixture, err := filepath.Abs(filepath.Join(root, connectDir, "testdata/inspect.json"))
	if err != nil {
		t.Fatal(err)
	}
	got := runSh(t, `inspect() { cat `+shq(fixture)+`; }
c_user x; c_folder x; c_name x; c_hostname x; c_label x devcontainer.local_folder; c_label x nope; echo end`, "")
	want := "dev\n/workspaces/drydock-testbed-a\ndrydock-drydock-testbed-a-3k9xq2-7h2m\n4f1c01234567\n/srv/drydock/ws/01JF0000000000000000000000/drydock-testbed-a\nend\n"
	if got != want {
		t.Fatalf("inspect facts:\n%s\nwant:\n%s", got, want)
	}
	if got := runSh(t, `inspect() { echo '[{"Config":{"Labels":{}},"Mounts":[]}]'; }; c_user x; c_folder x; echo end`, ""); got != "root\nend\n" {
		t.Fatalf("with no metadata: %q", got)
	}
}

// api sends the body on stdin with the exact Origin, keeps the session's
// cookie, and splits status from body; a 4xx is a failure with its body kept.
func TestRitualConnectAPI(t *testing.T) {
	if _, err := exec.LookPath("curl"); err != nil {
		t.Skip("curl is not installed")
	}
	var origins, bodies []string
	var sawCookie bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origins = append(origins, strings.Join(r.Header.Values("Origin"), ","))
		switch r.URL.Path {
		case "/api/auth/session":
			b, _ := io.ReadAll(r.Body)
			bodies = append(bodies, string(b)+" "+r.Header.Get("Content-Type"))
			http.SetCookie(w, &http.Cookie{Name: "s", Value: "v", Path: "/"})
			w.WriteHeader(http.StatusNoContent)
		case "/api/meta":
			_, sawCookie = r.Header["Cookie"]
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, "{\"version\":\n\"vX.Y.Z\"}")
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"code":"not_found"}`)
		}
	}))
	defer srv.Close()
	got := runSh(t, `URL=`+srv.URL+`; JAR=$TMP/jar
api POST /api/auth/session '{"password": "p w"}'; echo "rc=$? $API_STATUS [$API_BODY]"
api GET /api/meta; echo "rc=$? $API_STATUS $(printf '%s' "$API_BODY" | jq -r .version)"
api GET /api/workspaces/nope; echo "rc=$? $API_STATUS $API_BODY"
ws_gone nope && echo gone`, "")
	want := "rc=0 204 []\nrc=0 200 vX.Y.Z\nrc=1 404 {\"code\":\"not_found\"}\ngone\n"
	if got != want {
		t.Fatalf("api:\n%s\nwant:\n%s", got, want)
	}
	if len(bodies) != 1 || bodies[0] != `{"password": "p w"} application/json` {
		t.Errorf("the sign-in body: %q", bodies)
	}
	if !sawCookie {
		t.Error("the session cookie was not sent back")
	}
	for _, o := range origins {
		if o != srv.URL {
			t.Errorf("Origin %q, want exactly %q", o, srv.URL)
		}
	}
}

// The script reads only this run's Drydock logs (files written since it
// started, lines stamped since a step began), from every window.
func TestRitualConnectDrydockLog(t *testing.T) {
	data := filepath.Join(t.TempDir(), "Application Support", "Code")
	write := func(rel, body string, old bool) {
		p := filepath.Join(data, "logs", rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if old {
			then := time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC)
			if err := os.Chtimes(p, then, then); err != nil {
				t.Fatal(err)
			}
		}
	}
	got := runSh(t, `VSC_DATA=`+shq(data)+`; : > "$MARK"; touch -t 200501010000 "$MARK"; `+
		`for f in `+`"$VSC_DATA"/logs/*/*/exthost/krelinga.drydock/Drydock.log; do :; done; drydock_log '2026-12-12 10:00:00'`, "")
	if got != "" {
		t.Fatalf("with no logs: %q", got)
	}
	write("20261212T090000/window1/exthost/krelinga.drydock/Drydock.log",
		"2026-12-12 09:59:59.000 [info] before\n2026-12-12 10:00:02.000 [info] one\n", false)
	write("20261212T090000/window2/exthost/krelinga.drydock/Drydock.log",
		"2026-12-12 10:00:01.000 [info] two\n", false)
	write("20261101T090000/window1/exthost/krelinga.drydock/Drydock.log",
		"2026-12-12 10:00:03.000 [info] an old file\n", true)
	write("20261212T090000/window1/exthost/vscode.git/Git.log", "2026-12-12 10:00:04.000 [info] git\n", false)
	got = runSh(t, `VSC_DATA=`+shq(data)+`; touch -t 200501010000 "$MARK"; drydock_log '2026-12-12 10:00:00'`, "")
	want := "2026-12-12 10:00:01.000 [info] two\n2026-12-12 10:00:02.000 [info] one\n"
	if got != want {
		t.Fatalf("drydock_log:\n%s\nwant:\n%s", got, want)
	}
}

// The probe comes out of Dev Containers' configuration files on the laptop,
// in a directory with a space in its path (macOS's); a file jq cannot read
// is named for the operator, not guessed at.
func TestRitualConnectDevContainersConfig(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "Application Support", "globalStorage")
	for name, body := range map[string]string{
		"imageConfigs/a.json":    `{"extensions":["ms-python.python","drydock-ritual.probe"],"settings":{"x":1}}`,
		"nameConfigs/b.json":     `{"extensions":["drydock-ritual.probe"]}`,
		"nameConfigs/c.json":     "// a comment\n{\"extensions\":[\"drydock-ritual.probe\"]}",
		"nameConfigs/clean.json": `{"extensions":["ms-python.python"]}`,
	} {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	got := runSh(t, `DC_STORAGE=`+shq(dir)+`; echo "before: $(dc_configs | wc -l | tr -d ' ')"; echo "left:$(dc_clean)"; echo "after: $(dc_configs | sed 's#.*/##')"`, "")
	want := "before: 3\nleft: " + filepath.Join(dir, "nameConfigs/c.json") + "\nafter: c.json\n"
	if got != want {
		t.Fatalf("dc_clean:\n%s\nwant:\n%s", got, want)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "imageConfigs/a.json"))
	if !strings.Contains(string(b), `"ms-python.python"`) || strings.Contains(string(b), "drydock-ritual") || !strings.Contains(string(b), `"x": 1`) {
		t.Fatalf("a.json after the clean:\n%s", b)
	}
}

// #6 over every combination of what 2.6 observes: the record says BLOCKER
// exactly when drydock.url moved (the views went elsewhere, or the log
// names other.test) with the remote settings applied, and never because the
// proxy control failed to fail or did not run.
func TestRitualConnectVerdict6Combinations(t *testing.T) {
	got := libSh(t, `for c in y n x; do for s in y n; do for v in y n; do for o in y n; do for f in y n; do
  r=$(verdict_6 $c $s $v $o $f); printf '%s %s %s %s %s|%s|%s\n' $c $s $v $o $f "$(classify_6 "$r")" "$r"
done; done; done; done; done`)
	lines := strings.Split(strings.TrimSpace(got), "\n")
	if len(lines) != 48 {
		t.Fatalf("%d combinations, want 48:\n%s", len(lines), got)
	}
	for _, l := range lines {
		parts := strings.SplitN(l, "|", 3)
		in := strings.Fields(parts[0])
		control, spaces, views, other, failed := in[0], in[1], in[2], in[3], in[4]
		class, verdict := parts[1], parts[2]
		want := "measured"
		switch {
		case spaces != "y":
			want = "inconclusive"
		case views != "y" || other == "y":
			want = "blocker"
		case failed == "y":
			want = "tell"
		}
		if class != want {
			t.Errorf("%s: %q classified %s, want %s", parts[0], verdict, class, want)
		}
		if want == "measured" {
			wantV := map[string]string{
				"y": "holds",
				"n": "holds (url); inconclusive (proxy: the control did not fail)",
				"x": "holds (url); not measured (proxy: the control did not run)",
			}[control]
			if verdict != wantV {
				t.Errorf("%s: %q, want %q", parts[0], verdict, wantV)
			}
		}
	}
	if got := libSh(t, `verdict_6_control x`); got != "not run (user settings already set http.proxy)\n" {
		t.Errorf("a control that did not run reads %q", got)
	}
}

// The redaction canary passes only with its positive control: the log holds
// this run's sign-in line. An empty or foreign log proves nothing, and a
// search that could not run is a failure.
func TestRitualConnectCanary(t *testing.T) {
	const url = "https://drydock.example.com"
	signed := `2026-12-12 10:00:00.000 [info] signed in to ` + url + ` (Drydock vX.Y.Z, api 1) as "x", scopes read`
	for _, c := range []struct{ log, want string }{
		{signed, "ok"},
		{signed + "\n2026-12-12 10:00:01.000 [warning] sign in: drydock_AAAAAAAAAAAA", "hit"},
		{"", "nocontrol"},
		{"2026-12-12 10:00:00.000 [info] connecting to workspace x", "nocontrol"},
		{"2026-12-12 10:00:00.000 [info] signed in to https://drydock.example.community (Drydock vX.Y.Z, api 1)", "nocontrol"},
	} {
		if got := libSh(t, `printf '%s\n' `+shq0(c.log)+` | canary_judge `+url); got != c.want+"\n" {
			t.Errorf("canary_judge on %q = %q, want %s", c.log, got, c.want)
		}
	}
	for status, want := range map[string]string{"0": "hit", "1": "ok", "2": "error (grep exit 2)"} {
		if got := libSh(t, `grep_judge `+status); got != want+"\n" {
			t.Errorf("grep_judge %s = %q, want %q", status, got, want)
		}
	}
	// End to end, through run.sh's canary: a VS Code data directory that is
	// not there is a failure, never a pass.
	state := t.TempDir()
	runSh(t, `RITUAL_STATE=`+shq(state)+`; URL=`+url+`; VSC_DATA=/nonexistent-ddr; OUT=/nonexistent-ddr-out; TOKEN=drydock_secretsecret; canary 3 ''`, "")
	b, _ := os.ReadFile(filepath.Join(state, "c.3"))
	if !strings.Contains(string(b), "fail|could not search for the token") || strings.Contains(string(b), "ok|") {
		t.Fatalf("with no VS Code data the canary recorded:\n%s", b)
	}
	n, _ := os.ReadFile(filepath.Join(state, "n.3"))
	if !strings.Contains(string(n), "drydock_ not checked") {
		t.Fatalf("with no log, drydock_ was not noted as unchecked: %q", n)
	}
	// And with the log there: a pass, then the token found is a failure.
	data := t.TempDir()
	logf := filepath.Join(data, "logs", "1", "window1", "exthost", "krelinga.drydock", "Drydock.log")
	if err := os.MkdirAll(filepath.Dir(logf), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(logf, []byte(signed+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ extra, want string }{
		{"", "ok|no drydock_ in this run's Drydock log\nok|the token is in no VS Code log and no run record\n"},
		{"leaked TOKENVALUE123\n", "ok|no drydock_ in this run's Drydock log\nfail|the token itself is in a VS Code log file or a run record\n"},
	} {
		if c.extra != "" {
			if err := os.WriteFile(filepath.Join(data, "logs", "other.log"), []byte(c.extra), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		state := t.TempDir()
		runSh(t, `RITUAL_STATE=`+shq(state)+`; URL=`+url+`; VSC_DATA=`+shq(data)+`; OUT=/nonexistent-ddr-out; TOKEN=TOKENVALUE123; touch -t 200001010000 "$MARK"; canary 1.2 Q1.2e`, "")
		if b, _ := os.ReadFile(filepath.Join(state, "c.1.2")); string(b) != c.want {
			t.Errorf("canary with %q recorded:\n%s\nwant:\n%s", c.extra, b, c.want)
		}
	}
}

func shq0(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }
