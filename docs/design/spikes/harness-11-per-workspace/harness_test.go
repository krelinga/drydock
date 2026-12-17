package perworkspace

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"syscall"
	"testing"
	"time"
)

// updateGolden rewrites the dry-run goldens instead of comparing:
// DRYDOCK_UPDATE_GOLDEN=1 go test ./docs/design/spikes/harness-11-per-workspace.
var updateGolden = os.Getenv("DRYDOCK_UPDATE_GOLDEN") != ""

const (
	report    = "../11-phone-terminal.md"
	readme    = "README.md"
	feature   = "../../../../feature/src/drydock/bin"
	testUUID  = "0c7b4d27-9596-4e46-8092-03d200d0e524"
	oddName   = `ddspike11 it's "$HOME" ;x`
	canary    = "DDS11CANARYtest"
	quotedVal = "it's a value"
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
		{"-s", "sh", "drydock-session", "standin-claude", "broker-standin"},
	} {
		if out, err := exec.Command(sc, args...).CombinedOutput(); err != nil {
			t.Errorf("shellcheck %v: %v\n%s", args, err, out)
		}
	}
}

// The dry run is the plan: every automatic step and every question, in
// order, per mode. Its golden is reviewed like code, so a new prompt is seen
// in review. A dry run touches nothing: Docker is never invoked, nothing is
// written to --out or HOME.
func TestDryRun(t *testing.T) {
	bash := need(t, "bash")
	for _, mode := range []string{"owner", "offline"} {
		t.Run(mode, func(t *testing.T) {
			bin := t.TempDir()
			marker := filepath.Join(t.TempDir(), "docker-ran")
			if err := os.WriteFile(filepath.Join(bin, "docker"), []byte("#!/bin/sh\necho \"$@\" >> '"+marker+"'\nexit 1\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			home, out := t.TempDir(), filepath.Join(t.TempDir(), "out")
			cmd := exec.Command(bash, "run.sh", mode, "--dry-run", "--out", out)
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "HOME="+home, "LC_ALL=C.UTF-8")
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
		})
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
	asked := ids(regexp.MustCompile(`\b(Q[0-9]+\.[0-9]+)\b`), script)
	documented := ids(regexp.MustCompile("`(Q[0-9]+\\.[0-9]+)`"), doc)
	if len(asked) < 20 {
		t.Fatalf("found only %d question ids in run.sh: the pattern is wrong", len(asked))
	}
	if strings.Join(asked, " ") != strings.Join(documented, " ") {
		t.Fatalf("run.sh asks %v\nREADME.md documents %v", asked, documented)
	}
}

// libSh runs script after sourcing lib.sh with a fresh S11_STATE.
func libSh(t *testing.T, script string) string {
	t.Helper()
	bash := need(t, "bash")
	need(t, "jq")
	cmd := exec.Command(bash, "-c", `set -u; . "$1"; S11_STATE=$2; `+script, "bash", abs(t, "lib.sh"), t.TempDir())
	cmd.Env = append(os.Environ(), "LC_ALL=C.UTF-8")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("bash: %v\n%s\n%s", err, out.String(), errb.String())
	}
	return out.String()
}

// Every row of the record has a result row in the report, by id, and the
// report's per-workspace tables name no row the record lacks.
func TestRowsInReport(t *testing.T) {
	rows := libSh(t, `printf '%s\n' "$ROWS" | cut -d'|' -f1`)
	b, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	start := strings.Index(doc, "<!-- per-workspace rows: begin -->")
	end := strings.Index(doc, "<!-- per-workspace rows: end -->")
	if start < 0 || end < start {
		t.Fatal("the report has no per-workspace rows section (the begin and end comments)")
	}
	section := doc[start:end]
	want := strings.Fields(rows)
	if len(want) < 60 {
		t.Fatalf("only %d rows: ROWS is not being read", len(want))
	}
	got := ids(regexp.MustCompile(`(?m)^\| ([0-9]+\.[0-9]+) \|`), []byte(section))
	sort.Strings(want)
	if strings.Join(want, " ") != strings.Join(got, " ") {
		t.Fatalf("lib.sh's rows %v\nthe report's rows %v", want, got)
	}
}

// The record renders every row with an explicit value: a row this mode did
// not reach says the run stopped, one the other mode measures says which.
func TestRecordRows(t *testing.T) {
	got := libSh(t, `
rec_set run.id 20261214T000000Z
rec_set r.4.1 'loggedIn=false authMethod=none orgId=absent'
rec_set r.5.3 'A: yes'
rec_add r.5.3 'B: yes'
answer Q5.4 'Is there a session named exactly x?' 'y (yes, exactly that name)'
render_record owner`)
	for _, want := range []string{
		"Run                  20261214T000000Z\n",
		"Cleanup              not run (the run stopped before this step)\n",
		"--remote-control <name> accepted (A, B)",
		"A: yes; B: yes\n",
		"not run (the offline mode measures it: run.sh offline)\n",
		"not scripted: a week of a real deployment",
		"  Q5.4    Is there a session named exactly x?\n          -> y (yes, exactly that name)\n",
		"Evidence:\n  none\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the record lacks %q:\n%s", want, got)
		}
	}
	// The offline row set in owner mode is never the owner's value.
	if strings.Contains(got, "loggedIn=false authMethod=none") {
		t.Errorf("an offline row rendered a value in owner mode:\n%s", got)
	}
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		if strings.HasSuffix(line, " ") || strings.TrimSpace(line) == "" {
			t.Errorf("a blank row in the record: %q", line)
		}
	}
	off := libSh(t, `rec_set r.4.1 'loggedIn=false'; render_record offline`)
	if !strings.Contains(off, "loggedIn=false\n") || !strings.Contains(off, "not run (the owner mode measures it: run.sh owner)") {
		t.Errorf("offline render:\n%s", off)
	}
}

// With S11_RECORD set, every write re-renders the record at once, so a run
// killed at any point leaves what it had; without it nothing is written.
func TestRecordIsWrittenAsItGoes(t *testing.T) {
	rec := filepath.Join(t.TempDir(), "record.txt")
	got := libSh(t, `S11_RECORD='`+rec+`' S11_MODE=owner
rec_set r.2.1 'first value'; cat "$S11_RECORD" | grep -c 'first value'
answer Q2.3 'q' 'y'; grep -c 'Q2.3' "$S11_RECORD"
rec_add r.2.1 'second'; grep -c 'first value; second' "$S11_RECORD"
note 'a note'; grep -c 'a note' "$S11_RECORD"`)
	if got != "1\n1\n1\n1\n" {
		t.Fatalf("the record did not follow each write: %q", got)
	}
	if out := libSh(t, `rec_set r.2.1 x; ls "$S11_STATE" | grep -c record || true`); out != "0\n" {
		t.Fatalf("a record was written with S11_RECORD unset: %q", out)
	}
}

// A flag that takes a value, given last, is refused at once (it once looped
// forever), and so is a --run that is not a run id.
func TestArgsRefused(t *testing.T) {
	bash := need(t, "bash")
	for _, args := range [][]string{
		{"--soak-min"}, {"offline", "--out"}, {"--update-wait-min"}, {"sweep", "--run"},
		{"sweep", "--run", "x;rm"}, {"offline", "--run", "20261214T193835Z"}, {"--soak-min", "1x"},
	} {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		cmd := exec.CommandContext(ctx, bash, append([]string{"run.sh"}, args...)...)
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
		out, err := cmd.CombinedOutput()
		cancel()
		ee, ok := err.(*exec.ExitError)
		if !ok || ee.ExitCode() != 2 {
			t.Errorf("run.sh %v: %v (want exit 2)\n%s", args, err, out)
		}
	}
	// The control: a well-formed dry sweep of one run goes through.
	out, err := exec.Command(bash, "run.sh", "sweep", "--run", "20261214T193835Z", "--dry-run").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "run 20261214T193835Z's containers") {
		t.Fatalf("the control was refused: %v\n%s", err, out)
	}
}

func TestParsers(t *testing.T) {
	for _, c := range []struct{ call, want string }{
		// The account's email and names never come out, and false is not "absent".
		{`echo '{"loggedIn":true,"authMethod":"claude.ai","email":"me@example.com","orgId":"o-1","orgName":"Me"}' | auth_summary`, "loggedIn=true authMethod=claude.ai orgId=present"},
		{`echo '{"loggedIn":false,"authMethod":"none"}' | auth_summary`, "loggedIn=false authMethod=none orgId=absent"},
		{`echo '{"authMethod":"claude.ai","orgId":""}' | auth_summary`, "loggedIn=absent authMethod=claude.ai orgId=absent"},
		{`echo 'Error: x' | auth_summary`, "unreadable (not a JSON object)"},
		{`echo '{"loggedIn":true,"orgId":"o"}' | gate_open && echo open`, "open"},
		{`echo '{"loggedIn":true}' | gate_open || echo shut`, "shut"},
		{`echo '{"loggedIn":false,"orgId":"o"}' | gate_open || echo shut`, "shut"},
		{`printf 'x https://claude.ai/code/session_01AB y\n/remote-control is active https://claude.ai/code/session_01CD\n' | rc_session_id`, "session_01CD"},
		{`printf 'nothing\n' | rc_session_id`, ""},
		{`tmux_argv_verdict 'a b|$HOME|;echo INJECTED|' 'sleep 300'`, "direct: each argument reached the program verbatim, and the pane process is the program (no sh -c)"},
		{`tmux_argv_verdict "$(printf 'a b|/home/x|\nINJECTED')" 'sh -c sleep 300'`, "through a shell: the arguments were re-parsed (pane: a b|/home/x| INJECTED, argv: sh -c sleep 300)"},
		{`tmux_argv_verdict '' ''`, "unclear (pane: , argv: )"},
		{`valid_uuid ` + testUUID + ` && echo ok`, "ok"},
		{`valid_uuid 0C7B4D27-9596-4E46-8092-03D200D0E524 || echo no`, "no"},
		{`valid_uuid '-rf' || echo no`, "no"},
		{`ours_name ddspike11-1214192803-a-cfg && echo ok`, "ok"},
		{`ours_name drydock-claude-config || echo no`, "no"},
		{`ours_name ddspike11-1214192803-drydock-claude-config || echo no`, "no"},
		{`ours_name ddspike11-x-a || echo no`, "no"},
		{`ours_name my-workspace || echo no`, "no"},
		{`typed $'\e[?1016;2$yyes, both'`, "yes, both"},
		{`typed 'plain [text]'`, "plain [text]"},
		// A negative with its control: inconclusive unless the control worked.
		{`controlled y y YES NO ctl`, "YES"},
		{`controlled y n YES NO ctl`, "NO"},
		{`controlled n n YES NO 'own not listed'`, "inconclusive: the control failed (own not listed), so a no proves nothing"},
		{`controlled n y YES NO 'own not listed'`, "inconclusive: the control failed (own not listed), so a no proves nothing"},
		// Row 2.3: a refresh is the only thing that sees a revoked refresh token.
		{`refresh_verdict 1000 1797300000000 1797200000 y`, "yes: A refreshed (expiresAt into the future) and answered: B's sign-in left A's refresh token working"},
		{`refresh_verdict 1000 1000 1797200000 y`, "NO REFRESH: expiresAt unchanged; answered: y"},
		{`refresh_verdict 1000 0 1797200000 n`, "REFRESH FAILED: no expiresAt afterwards (blanked or gone); answered: n"},
		{`refresh_verdict 1000 '' 1797200000 n`, "REFRESH FAILED: no expiresAt afterwards (blanked or gone); answered: n"},
		{`refresh_verdict 1000 2000 1797200000 n`, "REFRESH FAILED: expiresAt moved but is still past; answered: n"},
		{`refresh_verdict 1000 1797300000000 1797200000 n`, "refreshed, but did NOT answer"},
		// The set failed (the starting expiry still in the future, or unread): never "NO REFRESH".
		{`refresh_verdict 1797300000000 1797300000000 1797200000 y`, "inconclusive: setting the expiry into the past failed (it was still in the future), so no refresh was forced; answered: y"},
		{`refresh_verdict '' 1797300000000 1797200000 y`, "inconclusive: the expiry could not be read before the request, so no refresh was forced; answered: y"},
		// A teleport fetched the session: any case, as the screen is gathered.
		{`teleport_fetched 'Fetched 3 events' ''`, "y"},
		{`teleport_fetched '' 'This terminal now has its own copy of the session'`, "y"},
		{`teleport_fetched '' 'THIS TERMINAL NOW HAS ITS OWN COPY'`, "y"},
		{`teleport_fetched 'Fetched 0 events' 'Error: session not found'`, "n"},
		{`teleport_fetched '' ''`, "n"},
		// A wrapper whose first run is still going has ended no run: 0, not blank.
		{`printf '' | budget_summary`, "still running after 0 runs; runs: none; backoffs (s): none"},
		// Pane text is scrubbed of addresses and the account's own names.
		{`printf 'Welcome back, me@example.com (Acme Org)\n' | S11_SCRUB=$'me@example.com\nAcme Org' scrub`, "Welcome back, <redacted> (<redacted>)"},
		{`printf 'x a.b+c@d.co.uk y\n' | scrub`, "x <redacted> y"},
		{`printf 'plain line, no address\n' | S11_SCRUB='' scrub`, "plain line, no address"},
	} {
		if got := strings.TrimSuffix(libSh(t, c.call), "\n"); got != c.want {
			t.Errorf("%s = %q, want %q", c.call, got, c.want)
		}
	}
}

func TestBudgetAndTranscript(t *testing.T) {
	log := `2026-12-14T00:00:00Z wrapper uuid=u name=n pid=1
2026-12-14T00:00:00Z start 1 new version=0.0.0
2026-12-14T00:01:20Z exit 1 status=1 after=80s
2026-12-14T00:01:20Z backoff 2s after crash 1 of 5
2026-12-14T00:02:42Z exit 2 status=1 after=80s
2026-12-14T00:02:42Z backoff 4s after crash 2 of 5
2026-12-14T00:04:06Z exit 3 status=137 after=80s
2026-12-14T00:04:06Z parked: 3 crashes in a row, last status 137
`
	got := strings.TrimSpace(libSh(t, "budget_summary <<'EOF'\n"+log+"EOF"))
	want := "parked after 3 runs; runs: exit 1 after 80s, exit 1 after 80s, exit 137 after 80s; backoffs (s): 2,4"
	if got != want {
		t.Errorf("budget_summary = %q, want %q", got, want)
	}
	if got := strings.TrimSpace(libSh(t, `printf '2026 start 1 new\n2026 exit 1 status=0 after=3s\n2026 ended: claude exited 0\n' | budget_summary`)); got != "ended (claude exited 0) after 1 runs; runs: exit 0 after 3s; backoffs (s): none" {
		t.Errorf("budget_summary on a clean end = %q", got)
	}
	for _, c := range []struct{ before, after, want string }{
		{"a\nb\n", "a\nb\nc\n", "kept: all 2 earlier records, in order, +1 new"},
		{"a\nb\nc\n", "a\nx\n", "REWRITTEN: 2 of 3 earlier records gone (after: 2)"},
		{"a\nb\n", "b\na\nc\n", "REORDERED: all 2 earlier records present, not in their order (after: 3)"},
		{"", "a\n", "no records before (after: 1)"},
	} {
		d := t.TempDir()
		b, a := filepath.Join(d, "b"), filepath.Join(d, "a")
		if err := os.WriteFile(b, []byte(c.before), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(a, []byte(c.after), 0o644); err != nil {
			t.Fatal(err)
		}
		if got := strings.TrimSpace(libSh(t, `tx_kept '`+b+`' '`+a+`'`)); got != c.want {
			t.Errorf("tx_kept %q -> %q = %q, want %q", c.before, c.after, got, c.want)
		}
	}
}

// ---- the wrapper stand-in, on the host ---------------------------------------------------

type wrapperRun struct {
	t       *testing.T
	dir     string // the root of this run's files
	state   string // DRYDOCK_SESSION_DIR
	standin string // DDS11_STANDIN_DIR
	cfg     string // CLAUDE_CONFIG_DIR
	cmd     *exec.Cmd
	// stderr goes to <dir>/stderr, a file, not a pipe: a SIGKILLed stand-in's orphaned
	// sleep would hold a pipe open and Wait with it.
	done     chan error
	exitCode int
}

// startWrapper runs drydock-session with standin-claude as claude, the
// Feature's own drydock-secrets, and a drydock-broker stand-in that answers
// (broker "up") or fails as the real client does on an outage ("down").
func startWrapper(t *testing.T, broker, name string, env ...string) *wrapperRun {
	t.Helper()
	need(t, "sh")
	w := &wrapperRun{t: t, dir: t.TempDir(), done: make(chan error, 1)}
	w.state = filepath.Join(w.dir, "state")
	w.standin = filepath.Join(w.dir, "standin")
	w.cfg = filepath.Join(w.dir, "cfg")
	bin := filepath.Join(w.dir, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	secrets, err := os.ReadFile(filepath.Join(feature, "drydock-secrets"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "drydock-secrets"), secrets, 0o755); err != nil {
		t.Fatal(err)
	}
	stub := "#!/bin/sh\nprintf 'OK count=2\\nDDSPIKE11_CANARY " + canary + "\\nDDSPIKE11_QUOTED %s\\nEND\\n' \"" + quotedVal + "\"\n"
	if broker == "down" {
		// drydock-broker's own outage line and status (feature/src/drydock/bin/drydock-broker).
		stub = "#!/bin/sh\necho \"drydock: ${DRYDOCK_BROKER_FOR:-GitHub access} unavailable: no broker socket at /run/drydock/broker.sock\" >&2\nexit 69\n"
	}
	if err := os.WriteFile(filepath.Join(bin, "drydock-broker"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	// Every bound here is a failure detector, never a measurement: a run of
	// the wrapper forks a score of processes (the secrets fetch, --version,
	// the stand-in's own), and a loaded CI runner was seen taking 4-9 s over
	// one near-instant run, which timed out a 10 s wait for five runs. So the
	// bounds are generous; a passing test never waits on them.
	ctx, cancel := context.WithTimeout(context.Background(), 3*wrapperBound)
	t.Cleanup(cancel)
	w.cmd = exec.CommandContext(ctx, abs(t, "drydock-session"), testUUID, name)
	w.cmd.Env = append(os.Environ(),
		"PATH="+bin+":"+os.Getenv("PATH"),
		"DRYDOCK_SESSION_DIR="+w.state,
		"DDS11_STANDIN_DIR="+w.standin,
		"CLAUDE_CONFIG_DIR="+w.cfg,
		"DDS11_CLAUDE="+abs(t, "standin-claude"),
		"DDS11_SLEEP=true",
	)
	w.cmd.Env = append(w.cmd.Env, env...)
	errf, err := os.Create(filepath.Join(w.dir, "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { errf.Close() })
	w.cmd.Stderr = errf
	if err := w.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { w.done <- w.cmd.Wait() }()
	return w
}

// wrapperBound is how long wait and until allow (see startWrapper).
const wrapperBound = 60 * time.Second

// wait for the wrapper to exit; its status.
func (w *wrapperRun) wait() int {
	w.t.Helper()
	select {
	case err := <-w.done:
		if ee, ok := err.(*exec.ExitError); ok {
			return ee.ExitCode()
		} else if err != nil {
			w.t.Fatalf("wrapper: %v", err)
		}
		return 0
	case <-time.After(wrapperBound):
		w.t.Fatalf("the wrapper did not exit within %v; log:\n%s", wrapperBound, w.file(w.state, "log"))
		return -1
	}
}

func (w *wrapperRun) file(dir, name string) string {
	b, _ := os.ReadFile(filepath.Join(dir, name))
	return string(b)
}

// until polls cond for up to wrapperBound.
func (w *wrapperRun) until(what string, cond func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(wrapperBound); time.Now().Before(deadline); {
		if cond() {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	if cond() {
		return
	}
	w.t.Fatalf("timed out waiting for %s after %v; log:\n%s", what, wrapperBound, w.file(w.state, "log"))
}

func (w *wrapperRun) stateIs(s string) bool { return strings.TrimSpace(w.file(w.state, "state")) == s }

func TestWrapperExit0Ends(t *testing.T) {
	w := startWrapper(t, "up", oddName, "DDS11_STANDIN_PLAN=0:0")
	if rc := w.wait(); rc != 0 {
		t.Fatalf("exit %d, want 0; stderr: %s", rc, w.file(w.dir, "stderr"))
	}
	if !w.stateIs("ended") || !strings.Contains(w.file(w.state, "log"), "ended: claude exited 0") {
		t.Fatalf("state %q, log:\n%s", w.file(w.state, "state"), w.file(w.state, "log"))
	}
	// The argv the design gives claude, the name intact whatever it holds.
	want := "--session-id\n" + testUUID + "\n--remote-control\n" + oddName + "\n"
	if got := w.file(w.standin, "argv.1"); got != want {
		t.Fatalf("argv:\n%q\nwant\n%q", got, want)
	}
	if v := strings.TrimSpace(w.file(w.state, "version")); v != "0.0.0 (standin-claude)" {
		t.Fatalf("version file %q", v)
	}
	env := w.file(w.standin, "env.1")
	if !strings.Contains(env, "DDSPIKE11_CANARY="+canary+"\n") || !strings.Contains(env, "DDSPIKE11_QUOTED="+quotedVal+"\n") {
		t.Fatalf("the secrets did not reach claude's environment exactly:\n%s", env)
	}
}

// The design's budget: consecutive crashes, backoff 2 s doubling, the fifth
// parks; the parked session stays (the wrapper runs) until End.
func TestWrapperParksOnTheFifthCrash(t *testing.T) {
	w := startWrapper(t, "up", "n", "DDS11_STANDIN_PLAN=0:1")
	w.until("parked", func() bool { return w.stateIs("parked") })
	time.Sleep(300 * time.Millisecond)
	select {
	case err := <-w.done:
		t.Fatalf("a parked wrapper exited (%v): the session would close and View session show nothing", err)
	default:
	}
	// A run's duration is whole seconds of the wall clock, from before the
	// secrets fetch, so a near-instant run logs 1s across a second boundary
	// and more on a loaded machine (2s seen at one core): the durations are
	// not compared, only the count, the statuses and the backoffs.
	sum := strings.TrimSpace(libSh(t, `budget_summary < '`+filepath.Join(w.state, "log")+`'`))
	re := regexp.MustCompile(`^parked after 5 runs; runs: (exit 1 after [0-9]+s, ){4}exit 1 after [0-9]+s; backoffs \(s\): 2,4,8,16$`)
	if !re.MatchString(sum) {
		t.Fatalf("budget: %q\nwant     %s", sum, re)
	}
	if !strings.Contains(w.file(w.dir, "stderr"), "parked: claude crashed 5 times in a row (last exit status 1)") {
		t.Fatalf("no park message on the pane (stderr): %q", w.file(w.dir, "stderr"))
	}
	if err := w.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if rc := w.wait(); rc != 0 || !w.stateIs("ended") {
		t.Fatalf("End while parked: exit %d, state %q", rc, w.file(w.state, "state"))
	}
}

// A run that lasts the reset time resets the count: crashes 1-4, a long
// crash (the count goes back to one), three more, then a clean exit, never
// parks. The control: the same plan without the reset parks at run five.
func TestWrapperResetsAfterALongRun(t *testing.T) {
	// The reset is 2 s and the long run 2.3 s: a run is timed in whole
	// seconds, so on an idle machine a near-instant run reads 0 or 1 s and
	// only the long one (2 or 3) resets the count. On a loaded one a
	// near-instant run can read 2 s too and reset it as well, which only
	// makes a park less likely: the half that must not park still holds, and
	// the control, at the design's 600 s, still parks at run five.
	plan := "DDS11_STANDIN_PLAN=0:1,0:1,0:1,0:1,2.3:1,0:1,0:1,0:1,0:0"
	w := startWrapper(t, "up", "n", plan, "DDS11_RESET_AFTER=2")
	if rc := w.wait(); rc != 0 {
		t.Fatalf("exit %d; log:\n%s", rc, w.file(w.state, "log"))
	}
	log := w.file(w.state, "log")
	if strings.Contains(log, "parked") || strings.TrimSpace(w.file(w.standin, "count")) != "9" {
		t.Fatalf("with the reset: runs %s, log:\n%s", w.file(w.standin, "count"), log)
	}
	c := startWrapper(t, "up", "n", plan)
	c.until("parked (the control)", func() bool { return c.stateIs("parked") })
	if n := strings.TrimSpace(c.file(c.standin, "count")); n != "5" {
		t.Fatalf("the control parked after %s runs, want 5", n)
	}
	_ = c.cmd.Process.Signal(syscall.SIGTERM)
	c.wait()
}

// A broker outage: the Feature's drydock-secrets prints exit 69, the start
// fails with 69, and claude never starts.
func TestWrapperBrokerOutage(t *testing.T) {
	w := startWrapper(t, "down", "n", "DDS11_STANDIN_PLAN=0:0")
	if rc := w.wait(); rc != 69 {
		t.Fatalf("exit %d, want 69; stderr: %s", rc, w.file(w.dir, "stderr"))
	}
	if _, err := os.Stat(filepath.Join(w.standin, "count")); !os.IsNotExist(err) {
		t.Fatal("claude started without its secrets")
	}
	if !w.stateIs("ended") {
		t.Fatalf("state %q", w.file(w.state, "state"))
	}
	for _, want := range []string{"drydock: secrets unavailable: no broker socket", "ended: the session could not start (exit 69"} {
		if !strings.Contains(w.file(w.dir, "stderr"), want) {
			t.Errorf("stderr lacks %q: %s", want, w.file(w.dir, "stderr"))
		}
	}
}

// End session: SIGTERM to the wrapper reaches claude, and the wrapper ends.
func TestWrapperEndForwardsSIGTERM(t *testing.T) {
	w := startWrapper(t, "up", "n", "DDS11_STANDIN_PLAN=20:0")
	// ready.1, not pid.1: the stand-in writes its pid before it traps
	// SIGTERM, and a loaded machine was seen landing the signal between.
	w.until("the stand-in's SIGTERM trap", func() bool { return w.file(w.standin, "ready.1") != "" })
	start := time.Now()
	if err := w.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if rc := w.wait(); rc != 0 {
		t.Fatalf("exit %d", rc)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("End took %v: SIGTERM waited for claude instead of reaching it", d)
	}
	if strings.TrimSpace(w.file(w.standin, "term.1")) != "TERM" || !w.stateIs("ended") {
		t.Fatalf("term.1 %q, state %q", w.file(w.standin, "term.1"), w.file(w.state, "state"))
	}
}

// The transcript decides the flag: --session-id until <uuid>.jsonl exists,
// then --resume; and a SIGKILLed claude is a crash the wrapper resumes.
func TestWrapperChoiceAndSIGKILL(t *testing.T) {
	w := startWrapper(t, "up", "n", "DDS11_STANDIN_TRANSCRIPT=1", "DDS11_STANDIN_PLAN=20:0")
	w.until("run 1", func() bool { return w.file(w.standin, "pid.1") != "" })
	time.Sleep(200 * time.Millisecond)
	pid := strings.TrimSpace(w.file(w.standin, "pid.1"))
	if err := exec.Command("kill", "-KILL", pid).Run(); err != nil {
		t.Fatal(err)
	}
	w.until("run 2", func() bool { return w.file(w.standin, "pid.2") != "" })
	if got := strings.Fields(libSh(t, `standin_starts '`+w.standin+`'`)); strings.Join(got, " ") != "1:new 2:resume" {
		t.Fatalf("starts %v, want 1:new 2:resume", got)
	}
	if !strings.Contains(w.file(w.state, "log"), "exit 1 status=137") {
		t.Fatalf("the SIGKILL was not a crash:\n%s", w.file(w.state, "log"))
	}
	_ = w.cmd.Process.Signal(syscall.SIGTERM)
	w.wait()
}

func TestWrapperRefusesABadUUID(t *testing.T) {
	cmd := exec.Command(abs(t, "drydock-session"), "--resume", "n")
	if err := cmd.Run(); err == nil {
		t.Fatal("accepted --resume as a uuid")
	} else if ee, ok := err.(*exec.ExitError); !ok || ee.ExitCode() != 64 {
		t.Fatalf("exit %v, want 64", err)
	}
}
