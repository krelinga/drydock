package tokenreach

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// updateGolden rewrites the dry-run goldens instead of comparing:
// DRYDOCK_UPDATE_GOLDEN=1 go test ./docs/design/spikes/harness-12-token-reach.
var updateGolden = os.Getenv("DRYDOCK_UPDATE_GOLDEN") != ""

const (
	report = "../12-token-reach.md"
	readme = "README.md"
	// A fake setup token: the shape claude setup-token prints, never a real one.
	fakeToken = "sk-ant-oat01-DDS12TESTcanary0123456789abcdefXYZ"
)

func need(t *testing.T, tool string) string {
	t.Helper()
	p, err := exec.LookPath(tool)
	if err != nil {
		t.Skipf("%s is not installed", tool)
	}
	return p
}

func abs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestShellcheck(t *testing.T) {
	sc, err := exec.LookPath("shellcheck")
	if err != nil {
		if os.Getenv("DRYDOCK_REQUIRE_SHELLCHECK") != "" {
			t.Fatal("DRYDOCK_REQUIRE_SHELLCHECK is set and shellcheck is not installed")
		}
		t.Skip("shellcheck is not installed (set DRYDOCK_REQUIRE_SHELLCHECK to fail instead)")
	}
	// The positive control: shellcheck does fail a script with a fault.
	bad := filepath.Join(t.TempDir(), "bad.sh")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\nrm -rf $1/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if exec.Command(sc, bad).Run() == nil {
		t.Fatal("shellcheck passed a script with an unquoted expansion: the checks below would prove nothing")
	}
	for _, args := range [][]string{
		{"-x", "run.sh", "lib.sh"},
		{"-s", "sh", "with-token", "reach-probe"},
	} {
		if out, err := exec.Command(sc, args...).CombinedOutput(); err != nil {
			t.Errorf("shellcheck %v: %v\n%s", args, err, out)
		}
	}
}

// The dry run is the plan: every automatic step and every question, in
// order, per mode. Its golden is reviewed like code, so a new prompt is seen
// in review. A dry run touches nothing: Docker is never invoked, nothing is
// written to --out or HOME, and it never reads a token.
func TestDryRun(t *testing.T) {
	bash := need(t, "bash")
	need(t, "jq")
	for _, mode := range []string{"owner", "offline"} {
		t.Run(mode, func(t *testing.T) {
			bin := t.TempDir()
			marker := filepath.Join(t.TempDir(), "docker-ran")
			if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho \"$@\" >> '"+marker+"'\nexit 1\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			home, out := t.TempDir(), filepath.Join(t.TempDir(), "out")
			// A fixed version, so a Feature pin bump does not move the golden.
			cmd := exec.Command(bash, "run.sh", mode, "--dry-run", "--claude-version", "1.2.3", "--out", out)
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "HOME="+home, "LC_ALL=C.UTF-8")
			cmd.Stdin = strings.NewReader(fakeToken + "\n")
			var o, e bytes.Buffer
			cmd.Stdout, cmd.Stderr = &o, &e
			if err := cmd.Run(); err != nil {
				t.Fatalf("run.sh %s --dry-run: %v\n%s\n%s", mode, err, o.String(), e.String())
			}
			if e.Len() != 0 {
				t.Fatalf("the dry run wrote to stderr:\n%s", e.String())
			}
			golden(t, filepath.Join("testdata", "dry-run-"+mode+".golden"), o.String())
			if b, err := os.ReadFile(marker); err == nil {
				t.Errorf("the dry run invoked docker: %s", b)
			}
			if _, err := os.Stat(out); !os.IsNotExist(err) {
				t.Errorf("the dry run created %s", out)
			}
			if ents, _ := os.ReadDir(home); len(ents) != 0 {
				t.Errorf("the dry run wrote into HOME: %v", ents)
			}
			if strings.Contains(o.String(), "DDS12TEST") {
				t.Errorf("the dry run read and printed the token from stdin")
			}
		})
	}
}

func TestBadArguments(t *testing.T) {
	bash := need(t, "bash")
	need(t, "jq")
	for _, args := range [][]string{
		{"--claude-version", "latest"},
		{"--claude-version", "2.1"},
		{"--run", "20261219T000000Z"},
		{"sweep", "--run", "yesterday"},
		{"--nope"},
	} {
		cmd := exec.Command(bash, append([]string{"run.sh", "--dry-run"}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
		out, err := cmd.CombinedOutput()
		if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 2 {
			t.Errorf("run.sh %v: want exit 2, got %v\n%s", args, err, out)
		}
	}
	// The positive control: a good version is accepted.
	cmd := exec.Command(bash, "run.sh", "sweep", "--dry-run", "--claude-version", "2.1.289")
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("a good --claude-version was refused: %v\n%s", err, out)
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

// Every question the script can ask has a row in the README's question
// table, and the README names no question the script does not ask.
func TestQuestionsDocumented(t *testing.T) {
	script, err := os.ReadFile("run.sh")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile(readme)
	if err != nil {
		t.Fatal(err)
	}
	asked := ids(regexp.MustCompile(`\b(Q[0-9]+\.[0-9]+[a-z]?)\b`), script)
	documented := ids(regexp.MustCompile("`(Q[0-9]+\\.[0-9]+[a-z]?)`"), doc)
	if len(asked) < 6 {
		t.Fatalf("found only %d question ids in run.sh: the pattern is wrong", len(asked))
	}
	if strings.Join(asked, " ") != strings.Join(documented, " ") {
		t.Fatalf("run.sh asks %v\nREADME.md documents %v", asked, documented)
	}
}

// libSh runs script after sourcing lib.sh with a fresh S12_STATE.
func libSh(t *testing.T, script string, env ...string) string {
	t.Helper()
	bash := need(t, "bash")
	need(t, "jq")
	cmd := exec.Command(bash, "-c", `set -u; . "$1"; S12_STATE=$2; `+script, "bash", abs(t, "lib.sh"), t.TempDir())
	cmd.Env = append(append(os.Environ(), "LC_ALL=C.UTF-8"), env...)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("bash: %v\n%s\n%s", err, out.String(), errb.String())
	}
	return out.String()
}

// Every row of the record has a result row in the report, by id, and the
// report's rows section names no row the record lacks.
func TestRowsInReport(t *testing.T) {
	rows := libSh(t, `printf '%s\n' "$ROWS" | cut -d'|' -f1`)
	b, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	start := strings.Index(doc, "<!-- token-reach rows: begin -->")
	end := strings.Index(doc, "<!-- token-reach rows: end -->")
	if start < 0 || end < start {
		t.Fatal("the report has no rows section (the begin and end comments)")
	}
	want := strings.Fields(rows)
	if len(want) < 25 {
		t.Fatalf("only %d rows: ROWS is not being read", len(want))
	}
	got := ids(regexp.MustCompile(`(?m)^\| ((?:O|12)\.[0-9A-Za-z]+) \|`), []byte(doc[start:end]))
	sort.Strings(want)
	if strings.Join(want, " ") != strings.Join(got, " ") {
		t.Fatalf("lib.sh's rows %v\nthe report's rows %v", want, got)
	}
}

// The record renders every row with an explicit value: a row this mode did
// not reach says the run stopped, one the other mode measures says which,
// and a row this harness does not cover says why.
func TestRecordRows(t *testing.T) {
	got := libSh(t, `
rec_set run.id 20261219T000000Z
rec_set r.O.1 '2.1.289 (Claude Code)'
rec_set r.12.3 'no: F lists it'
rec_add r.12.3 'T does not'
answer Q12.2 'Is there a session named x?' 'y'
render_record owner`)
	for _, want := range []string{
		"Run                  20261219T000000Z\n",
		"Cleanup              not run (the run stopped before this step)\n",
		"no: F lists it; T does not\n",
		"not run (the offline mode measures it: run.sh offline)\n",
		"not covered (narrowed scope): needs Trusted Devices",
		"not covered (narrowed scope): no Console API key container",
		"  Q12.2   Is there a session named x?\n          -> y\n",
		"Evidence:\n  none\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the record lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "2.1.289 (Claude Code)") {
		t.Errorf("an offline row rendered a value in owner mode:\n%s", got)
	}
	off := libSh(t, `rec_set r.O.1 'v1'; render_record offline`)
	if !strings.Contains(off, " v1\n") || !strings.Contains(off, "not run (the owner mode measures it: run.sh owner)") {
		t.Errorf("offline render:\n%s", off)
	}
}

// With S12_RECORD set, every write re-renders the record at once, so a run
// killed at any point leaves what it had; without it nothing is written.
func TestRecordIsWrittenAsItGoes(t *testing.T) {
	rec := filepath.Join(t.TempDir(), "record.txt")
	got := libSh(t, `S12_RECORD='`+rec+`' S12_MODE=owner
rec_set r.12.1 'first value'; grep -c 'first value' "$S12_RECORD"
answer Q12.2 'q' 'y'; grep -c 'Q12.2' "$S12_RECORD"
rec_add r.12.1 'second'; grep -c 'first value; second' "$S12_RECORD"
note 'a note'; grep -c 'a note' "$S12_RECORD"`)
	if got != "1\n1\n1\n1\n" {
		t.Fatalf("the record did not follow each write: %q", got)
	}
	if out := libSh(t, `rec_set r.12.1 x; ls "$S12_STATE" | grep -c record || true`); out != "0\n" {
		t.Fatalf("a record was written with S12_RECORD unset: %q", out)
	}
}

// scrub removes every credential shape, the held token, e-mail addresses
// and the account's words; a line with none of them passes unchanged (the
// positive control: a scrub that blanks everything would pass the rest).
func TestScrub(t *testing.T) {
	in := strings.Join([]string{
		"plain line: GET /v1/sessions 401 ddspike12-0101000000-main",
		"token " + fakeToken + " end",
		"held DDS12HELDsecretvalue here",
		"Authorization: Bearer abc.def-ghi",
		`{"authorization": "Bearer xyz", "x-api-key": "k1", "Cookie": "sessionKey=abc"}`,
		`{"access_token":"at1","refreshToken":"rt1","ok":1}`,
		"mail someone@example.com and Acme Widgets Ltd and 0f0e0d0c-aaaa-bbbb-cccc-111122223333",
	}, "\n") + "\n"
	got := libSh(t, `printf '%s' "$IN" | scrub`,
		"IN="+in, "S12_SECRET=DDS12HELDsecretvalue", "S12_SCRUB=Acme Widgets Ltd\n0f0e0d0c-aaaa-bbbb-cccc-111122223333")
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if len(lines) != 7 {
		t.Fatalf("scrub changed the number of lines:\n%s", got)
	}
	if lines[0] != "plain line: GET /v1/sessions 401 ddspike12-0101000000-main" {
		t.Errorf("scrub changed a line with nothing to scrub: %q", lines[0])
	}
	for _, leak := range []string{"DDS12TEST", "DDS12HELD", "abc.def", "xyz", "k1", "sessionKey=abc", "at1", "rt1", "someone@", "Acme", "0f0e0d0c"} {
		if strings.Contains(got, leak) {
			t.Errorf("scrub left %q:\n%s", leak, got)
		}
	}
	if !strings.Contains(lines[5], `"ok":1`) {
		t.Errorf("scrub removed more than the token keys: %q", lines[5])
	}
	// rec_set scrubs on the way into the record.
	if out := libSh(t, `rec_set r.12.1 "got $T"; cat "$S12_STATE/f.r.12.1"`, "T="+fakeToken); strings.Contains(out, "DDS12TEST") {
		t.Errorf("rec_set stored a token: %q", out)
	}
}

// The held token reaches awk through its environment, never its argv: a
// stand-in awk on PATH records its argv, then runs the real one.
func TestScrubSecretNotInArgv(t *testing.T) {
	realAwk := need(t, "awk")
	bin := t.TempDir()
	log := filepath.Join(t.TempDir(), "argv")
	stub := "#!/bin/sh\nprintf '%s\\n' \"$@\" >> '" + log + "'\nexec '" + realAwk + "' \"$@\"\n"
	if err := os.WriteFile(filepath.Join(bin, "awk"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	got := libSh(t, `printf 'x DDS12HELDsecretvalue y\n' | scrub`, "PATH="+bin+":"+os.Getenv("PATH"), "S12_SECRET=DDS12HELDsecretvalue")
	if got != "x <redacted-token> y\n" {
		t.Fatalf("scrub did not redact the held token: %q", got)
	}
	argv, err := os.ReadFile(log)
	if err != nil || !bytes.Contains(argv, []byte("ENVIRON")) {
		t.Fatalf("the stand-in awk was not run (the check below would prove nothing): %v %q", err, argv)
	}
	if bytes.Contains(argv, []byte("DDS12HELD")) {
		t.Fatalf("the token was in awk's argv:\n%s", argv)
	}
}

func TestParsers(t *testing.T) {
	cases := []struct{ script, want string }{
		{`printf '%s\n' /v1/code/sessions/cse_01AbCdEf234 '/v1/sessions/session_01XYZ9abc?beta=true&x=1' \
			/api/oauth/organizations/0f0e0d0c-aaaa-bbbb-cccc-111122223333/mcp/connectors/list \
			/api/claude_code_shared_session_transcripts /v1/x/AbCdEfGh0123456789zz/y | template_path`,
			"/v1/code/sessions/{cse_id}\n/v1/sessions/{session_id}?…\n/api/oauth/organizations/{uuid}/mcp/connectors/list\n/api/claude_code_shared_session_transcripts\n/v1/x/{id}/y\n"},
		{`printf '%s\n' '[runner:api] GET /v1/code/sessions/cse_01Ab9 x' 'POST https://api.anthropic.com/v1/messages?beta=true, y' 'GET /v1/code/sessions/cse_99Zz1' 'nothing here' | endpoints_from_log`,
			"GET /v1/code/sessions/{cse_id}\nPOST https://api.anthropic.com/v1/messages?…\n"},
		{`printf '%s' '{"loggedIn":true,"authMethod":"claude.ai","email":"a@b.c","orgId":"0f0e0d0c-aaaa-bbbb-cccc-111122223333","orgName":"acme","subscriptionType":"max","configDirectory":"/home/x/.claude"}' | auth_shape`,
			`{"authMethod":"claude.ai","configDirectory":"<string>","email":"<string>","loggedIn":true,"orgId":"<string>","orgName":"<string>","subscriptionType":"max"}` + "\n"},
		{`printf 'not json' | auth_shape`, "unreadable (not a JSON object)\n"},
		{`printf '%s' '{"loggedIn":false,"authMethod":"oauth_token"}' | auth_summary`, "loggedIn=false authMethod=oauth_token apiProvider=absent orgId=absent\n"},
		{`controlled n y A B ctl`, "inconclusive: the control failed (ctl), so a no proves nothing\n"},
		{`controlled y y A B ctl`, "A\n"},
		{`controlled y n A B ctl`, "B\n"},
		{`reach_verdict "$(printf 'l\t200\tj\t5\t{}\tname=y')" "$(printf 'l\t401\tj\t5\t{"error":"x"}\tname=n')"`, `refused to T (F: 200; T: 401 {"error":"x"} name=n)` + "\n"},
		{`reach_verdict "$(printf 'l\t200\tj\t5\t{}\t')" "$(printf 'l\t200\tj\t5\t{"n":3}\tname=y')"`, `T ANSWERED (F: 200 {}; T: 200 {"n":3} name=y)` + "\n"},
		{`reach_verdict "$(printf 'l\t404\tj\t5\t{}\t')" "$(printf 'l\t401\tj\t5\t{}\t')"`, "inconclusive (F: 404 {}; T: 401 {})\n"},
		{`marker_hit "$(printf 'l\t200\tj\t5\t{}\tbridge=n,name=y')" name; marker_hit "$(printf 'l\t200\tj\t5\t{}\tbridge=n,name=y')" bridge`, "y\nn\n"},
		{`printf '%s\n' '{"type":"system","subtype":"init","tools":["Bash","ListPeers"],"mcp_servers":[{"name":"claude.ai Gmail","status":"connected"},{"name":"local","status":"failed"}]}' '{"type":"result"}' > "$S12_STATE/i"
			init_tools < "$S12_STATE/i"; init_mcp < "$S12_STATE/i" | connectors_summary`,
			"Bash\nListPeers\n1 claude.ai connector(s) (1 connected)\n"},
		{`printf '' | connectors_summary`, "none\n"},
		{`printf 'Bash\nListPeers\nRead\n' > "$S12_STATE/f"; printf 'Bash\nRead\nX\n' > "$S12_STATE/t"; tools_diff "$S12_STATE/f" "$S12_STATE/t"`,
			"F has 3 tools, T 3; only F: ListPeers; only T: X\n"},
		{`printf '%s\n' '{"method":"GET","scheme":"https","host":"api.anthropic.com","path":"/v1/sessions?x=1","hdrs":{"anthropic-beta":"b1"},"ws":false}' \
			'{"method":"GET","scheme":"https","host":"api.anthropic.com","path":"/v1/sessions?x=1","hdrs":{},"ws":false}' \
			'{"method":"GET","scheme":"https","host":"example.com","path":"/v1/x","hdrs":{},"ws":false}' \
			'{"method":"POST","scheme":"https","host":"api.anthropic.com","path":"/v1/messages","hdrs":{},"ws":false}' \
			'{"method":"GET","scheme":"https","host":"api.anthropic.com","path":"/v1/environments","hdrs":{},"ws":false}' | capture_gets`,
			"cap-1\tGET\thttps://api.anthropic.com/v1/sessions?x=1\tanthropic-beta: b1\t-\ncap-2\tGET\thttps://api.anthropic.com/v1/environments\t-\t-\n"},
		{`printf '%s\n' '{"method":"GET","host":"api.anthropic.com","path":"/v1/code/sessions/cse_01Ab9","status":200}' '{"method":"GET","host":"api.anthropic.com","path":"/v1/code/sessions/cse_02Cd8","status":404}' | flows_summary`,
			"GET api.anthropic.com/v1/code/sessions/{cse_id} -> 200,404\n"},
		{`for x in '' 'a b' sk-ant-oat01-x sk-ant-api03-x nope; do token_shape "$x"; done`,
			"empty\ncontains white space\nok\na Console API key (sk-ant-api…), not a setup token\nnot sk-ant-oat… (what claude setup-token prints)\n"},
		{`for n in ddspike12-1219033635-f ddspike12-1219033635-f-cfg drydock-claude-config ddspike12-x-f ddspike11-1219033635-a; do ours_name "$n" && echo y || echo n; done`,
			"y\ny\nn\nn\nn\n"},
	}
	for _, c := range cases {
		if got := libSh(t, c.script); got != c.want {
			t.Errorf("%s\n got %q\nwant %q", c.script, got, c.want)
		}
	}
}

// reach-probe, run on the host against a stand-in curl that records its
// argv and the header files it is given: the credential reaches curl only
// through a header file, which is gone afterwards; no body leaves; only GET
// and PING are sent; an Authorization header in the plan, or a URL that is
// not https, is refused.
func TestReachProbe(t *testing.T) {
	sh := need(t, "sh")
	need(t, "jq")
	bin, scratch, logd := t.TempDir(), t.TempDir(), t.TempDir()
	// The stand-in: writes a body naming a marker and a secret-looking
	// string to -o, copies every -H @file it gets, prints -w's fields.
	curl := `#!/bin/sh
printf '%s\n' "$@" >> '` + logd + `/argv'
out='' n=0
while [ $# -gt 0 ]; do
	case $1 in
	-o) out=$2; shift ;;
	-H) case $2 in @*) n=$((n + 1)); cat "${2#@}" >> '` + logd + `/headers' ;; esac; shift ;;
	esac
	shift
done
printf '{"data":[{"id":"session_MARKERVALUE"},{"secret":"BODYSECRET"}],"has_more":false}' > "$out"
printf '200\tapplication/json\t80'
`
	if err := os.WriteFile(filepath.Join(bin, "curl"), []byte(curl), 0o755); err != nil {
		t.Fatal(err)
	}
	tokFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokFile, []byte(fakeToken), 0o600); err != nil {
		t.Fatal(err)
	}
	plan := strings.Join([]string{
		"list\tGET\thttps://api.example.invalid/v1/sessions\tanthropic-beta: b1|anthropic-version: 2023-06-01\tbridge=session_MARKERVALUE,name=absent-name",
		"nohdr\tGET\thttps://api.example.invalid/v1/x\t-\t-",
		"ping\tPING\thttps://api.example.invalid/v1/messages\tcontent-type: application/json\tclaude-test",
		"del\tDELETE\thttps://api.example.invalid/v1/sessions/x\t-\t-",
		"smuggle\tGET\thttps://api.example.invalid/v1/x\tAuthorization: Bearer other\t-",
		"plain\tGET\thttp://api.example.invalid/v1/x\t-\t-",
	}, "\n") + "\n"
	cmd := exec.Command(sh, abs(t, "reach-probe"), "token")
	cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "DDS12_SCRATCH="+scratch, "DDS12_TOKEN_FILE="+tokFile)
	cmd.Stdin = strings.NewReader(plan)
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	if err := cmd.Run(); err != nil {
		t.Fatalf("reach-probe: %v\n%s\n%s", err, o.String(), e.String())
	}
	out := o.String()
	lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
	if len(lines) != 6 {
		t.Fatalf("want one line per request, got:\n%s", out)
	}
	want := []string{
		"list\t200\tapplication/json\t80\t{\"keys\":[\"data\",\"has_more\"],\"n\":2}\tbridge=y,name=n",
		"nohdr\t200\tapplication/json\t80\t{\"keys\":[\"data\",\"has_more\"],\"n\":2}\t",
		"ping\t200\tapplication/json\t80\t{\"keys\":[\"data\",\"has_more\"],\"n\":2}\t",
	}
	for i, w := range want {
		if lines[i] != w {
			t.Errorf("line %d:\n got %q\nwant %q", i, lines[i], w)
		}
	}
	for _, l := range lines[3:] {
		if !strings.Contains(l, `"refused"`) {
			t.Errorf("not refused: %q", l)
		}
	}
	if strings.Contains(out, "BODYSECRET") || strings.Contains(out, "DDS12TEST") {
		t.Errorf("a body or the token left reach-probe:\n%s", out)
	}
	argv, _ := os.ReadFile(filepath.Join(logd, "argv"))
	headers, _ := os.ReadFile(filepath.Join(logd, "headers"))
	// Positive controls: curl ran three times, and the token did reach it, in a header file.
	if n := bytes.Count(argv, []byte("-w\n")); n != 3 {
		t.Errorf("curl ran %d times, want 3 (GET, GET, PING; nothing for the refused lines):\n%s", n, argv)
	}
	if !bytes.Contains(headers, []byte("Authorization: Bearer "+fakeToken)) {
		t.Fatalf("the token never reached curl's header files (the argv check would prove nothing):\n%s", headers)
	}
	if !bytes.Contains(headers, []byte("anthropic-beta: b1\nanthropic-version: 2023-06-01")) {
		t.Errorf("the plan's headers did not reach curl:\n%s", headers)
	}
	if bytes.Contains(argv, []byte("DDS12TEST")) {
		t.Errorf("the token was in curl's argv:\n%s", argv)
	}
	if bytes.Contains(headers, []byte("Bearer other")) {
		t.Errorf("a plan's Authorization header reached curl:\n%s", headers)
	}
	if !bytes.Contains(argv, []byte("POST")) || bytes.Contains(argv, []byte("DELETE")) {
		t.Errorf("methods sent:\n%s", argv)
	}
	if ents, _ := os.ReadDir(scratch); len(ents) != 0 {
		t.Errorf("reach-probe left its scratch directory: %v", ents)
	}
}

// with-token puts the token in the command's environment, from the file;
// with no file it refuses.
func TestWithToken(t *testing.T) {
	sh := need(t, "sh")
	tok := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tok, []byte(fakeToken), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(sh, abs(t, "with-token"), "sh", "-c", `printf '%s' "$CLAUDE_CODE_OAUTH_TOKEN"`)
	cmd.Env = append(os.Environ(), "DDS12_TOKEN_FILE="+tok)
	out, err := cmd.Output()
	if err != nil || string(out) != fakeToken {
		t.Fatalf("with-token: %v %q", err, out)
	}
	cmd = exec.Command(sh, abs(t, "with-token"), "true")
	cmd.Env = append(os.Environ(), "DDS12_TOKEN_FILE="+filepath.Join(t.TempDir(), "none"))
	if err := cmd.Run(); err == nil {
		t.Fatal("with-token ran with no token file")
	} else if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 65 {
		t.Fatalf("with-token with no token file: %v, want exit 65", err)
	}
}

// The capture addon's pure half keeps a replay's headers and drops every
// credential: run by a plain python3, without mitmproxy.
func TestCaptureSanitize(t *testing.T) {
	py := need(t, "python3")
	if exec.Command(py, "-I", "-c", "import json, re, urllib.parse").Run() != nil {
		t.Skip("this python3 lacks its standard library (json, re, urllib); the offline run checks capture.py in the proxy's own image")
	}
	script := `
import importlib.util, json, sys
spec = importlib.util.spec_from_file_location("capture", sys.argv[1])
m = importlib.util.module_from_spec(spec); spec.loader.exec_module(m)
r = m.sanitize("POST", "https", "api.anthropic.com", 443, "/v1/messages?beta=true&code=SECRETCODE&token=SECRETQ",
    [("Authorization", "Bearer SECRETAUTH"), ("Cookie", "sessionKey=SECRETCOOKIE"), ("x-api-key", "SECRETKEY"),
     ("anthropic-beta", "oauth-2025-04-20"), ("anthropic-version", "2023-06-01"), ("User-Agent", "claude-cli/1"),
     ("x-claude-session-token", "SECRETSESS"), ("anthropic-dangerous", "Bearer SECRETINVALUE")],
    '{"model": "claude-test-1", "messages": [{"content": "SECRETBODY"}]}')
print(json.dumps(r, sort_keys=True))
`
	out, err := exec.Command(py, "-I", "-c", script, abs(t, "capture.py")).CombinedOutput()
	if err != nil {
		t.Fatalf("python3: %v\n%s", err, out)
	}
	s := string(out)
	for _, keep := range []string{`"anthropic-beta": "oauth-2025-04-20"`, `"anthropic-version": "2023-06-01"`, `"user-agent": "claude-cli/1"`,
		`"model": "claude-test-1"`, `"authorization"`, `"cookie"`, `beta=true`} {
		if !strings.Contains(s, keep) {
			t.Errorf("sanitize dropped %s:\n%s", keep, s)
		}
	}
	if strings.Contains(s, "SECRET") {
		t.Errorf("sanitize kept a credential:\n%s", s)
	}
}

// Every line of run.sh that names the held token does one of a few things,
// none of which puts it in an argv, a file on this machine or the output:
// declare or clear it, read it from the terminal, trim it, check its shape,
// or pipe it with bash's own printf into T.
func TestTokenUses(t *testing.T) {
	b, err := os.ReadFile("run.sh")
	if err != nil {
		t.Fatal(err)
	}
	allowed := regexp.MustCompile(`^\s*(` +
		`S12_SECRET='' S12_SCRUB='' TOKEN_READ=0` +
		`|S12_SECRET=''` +
		`|IFS= read -rs S12_SECRET < /dev/tty \|\| die '[^']*'` +
		`|S12_SECRET=\$\{S12_SECRET//\[\[:space:\]\]/\}` +
		`|why=\$\(token_shape "\$S12_SECRET"\)` +
		// offline mode: a fake token, scrubbed out of a debug log
		`|.*\| S12_SECRET=\$fake scrub \| .*` +
		`|printf '%s' "\$S12_SECRET" \| docker exec -i -u vscode "\$T" sh -c 'umask 077; cat > '"\$SCRATCH"'/token' \|\|` +
		`)\s*$`)
	n := 0
	for i, line := range strings.Split(string(b), "\n") {
		if !strings.Contains(line, "S12_SECRET") || strings.HasPrefix(strings.TrimSpace(line), "#") {
			continue
		}
		n++
		if !allowed.MatchString(line) {
			t.Errorf("run.sh:%d names the token in a way not on the list: %s", i+1, line)
		}
	}
	if n < 5 {
		t.Fatalf("only %d lines name S12_SECRET: the check is not reading run.sh", n)
	}
	for _, bad := range []string{"-e CLAUDE_CODE_OAUTH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN=", "export S12_SECRET"} {
		if strings.Contains(string(b), bad) {
			t.Errorf("run.sh contains %q", bad)
		}
	}
}
