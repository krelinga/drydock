package stage2checks

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/claudeimage"
	"github.com/krelinga/drydock/internal/config"
)

// updateGolden rewrites the dry-run goldens instead of comparing:
// DRYDOCK_UPDATE_GOLDEN=1 go test ./docs/design/spikes/harness-11b-stage2-checks.
var updateGolden = os.Getenv("DRYDOCK_UPDATE_GOLDEN") != ""

const (
	report    = "../11-phone-terminal.md"
	readme    = "README.md"
	sibling   = "../harness-11-per-workspace"
	feature   = "../../../../feature/src/drydock/bin"
	testUUID  = "0c7b4d27-9596-4e46-8092-03d200d0e524"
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
	bad := filepath.Join(t.TempDir(), "bad.sh")
	if err := os.WriteFile(bad, []byte("#!/bin/sh\nrm -rf $1/x\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if exec.Command(sc, bad).Run() == nil {
		t.Fatal("shellcheck passed a script with an unquoted expansion: the checks below would prove nothing")
	}
	for _, args := range [][]string{
		{"-x", "run.sh", "lib.sh"},
		{"-s", "sh", "claude-shim", "drydock-session"},
	} {
		if out, err := exec.Command(sc, args...).CombinedOutput(); err != nil {
			t.Errorf("shellcheck %v: %v\n%s", args, err, out)
		}
	}
}

// The dry run is the plan, per mode; its golden is reviewed like code. A dry
// run touches nothing: Docker, go and curl are never invoked, nothing is
// written to --out or HOME.
func TestDryRun(t *testing.T) {
	bash := need(t, "bash")
	for mode, args := range map[string][]string{"offline": {"offline"}, "owner": {"owner"}, "l1": {"l1"}, "l1-no-l1h": {"l1", "--no-l1h"}} {
		t.Run(mode, func(t *testing.T) {
			bin := t.TempDir()
			marker := filepath.Join(t.TempDir(), "ran")
			for _, tool := range []string{"docker", "go", "curl"} {
				if err := os.WriteFile(filepath.Join(bin, tool), []byte("#!/bin/sh\necho "+tool+" \"$@\" >> '"+marker+"'\nexit 1\n"), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			home, out := t.TempDir(), filepath.Join(t.TempDir(), "out")
			cmd := exec.Command(bash, append(append([]string{"run.sh"}, args...), "--dry-run", "--out", out)...)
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
				t.Errorf("the dry run invoked a tool: %s", b)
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

// Every question run.sh can ask is in the README's table, and the README
// names none it does not ask.
func TestQuestionsDocumented(t *testing.T) {
	script, err := os.ReadFile("run.sh")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile(readme)
	if err != nil {
		t.Fatal(err)
	}
	asked := ids(regexp.MustCompile(`\b(Q[0-9A-Z]+\.[0-9]+)\b`), script)
	documented := ids(regexp.MustCompile("`(Q[0-9A-Z]+\\.[0-9]+)`"), doc)
	if len(asked) < 5 {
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

// Every row of the record has a result row in the report's stage-2 section,
// and the section names no row the record lacks.
func TestRowsInReport(t *testing.T) {
	rows := strings.Fields(libSh(t, `printf '%s\n' "$ROWS" | cut -d'|' -f1`))
	b, err := os.ReadFile(report)
	if err != nil {
		t.Fatal(err)
	}
	doc := string(b)
	start := strings.Index(doc, "<!-- stage-2 checks rows: begin -->")
	end := strings.Index(doc, "<!-- stage-2 checks rows: end -->")
	if start < 0 || end < start {
		t.Fatal("the report has no stage-2 checks section (the begin and end comments)")
	}
	if len(rows) < 50 {
		t.Fatalf("only %d rows: ROWS is not being read", len(rows))
	}
	got := ids(regexp.MustCompile(`(?m)^\| ([A-Z][A-Za-z0-9.]*) \|`), []byte(doc[start:end]))
	sort.Strings(rows)
	if strings.Join(rows, " ") != strings.Join(got, " ") {
		t.Fatalf("lib.sh's rows %v\nthe report's rows %v", rows, got)
	}
	// The sibling's rows are untouched by this harness's: both sections stand.
	if !strings.Contains(doc, "<!-- per-workspace rows: begin -->") {
		t.Fatal("the sibling's section is gone")
	}
}

// The record renders every row with an explicit value, per mode: owner mode
// measures the l1 rows too; l1 mode only those.
func TestRecordRows(t *testing.T) {
	got := libSh(t, `
rec_set run.id 20261215T000000Z
rec_set r.C1.3 'fallback 2.1.289'
rec_set r.L1.1 '17'
answer QL1.1 'How many?' '17'
render_record owner`)
	for _, want := range []string{
		"Run                  20261215T000000Z\n",
		"not run (the offline mode measures it: run.sh offline)\n",
		"17\n",
		"not run (the run stopped before this step)\n",
		"not scripted: measured by the owner on 2026-12-15",
		"  QL1.1   How many?\n          -> 17\n",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("the owner record lacks %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "fallback 2.1.289") {
		t.Errorf("an offline row rendered in owner mode:\n%s", got)
	}
	l1 := libSh(t, `rec_set r.L1.1 '17'; rec_set r.C2.4 'x'; render_record l1`)
	if !strings.Contains(l1, "17\n") || !strings.Contains(l1, "not run (the owner mode measures it: run.sh owner)") {
		t.Errorf("l1 render:\n%s", l1)
	}
	off := libSh(t, `rec_set r.C1.3 'fallback 2.1.289'; render_record offline`)
	if !strings.Contains(off, "fallback 2.1.289\n") || !strings.Contains(off, "not run (the l1 mode measures it: run.sh l1)") {
		t.Errorf("offline render:\n%s", off)
	}
	for _, line := range strings.Split(strings.TrimSpace(got), "\n") {
		if strings.HasSuffix(line, " ") || strings.TrimSpace(line) == "" {
			t.Errorf("a blank row in the record: %q", line)
		}
	}
}

// A flag that takes a value, given last, is refused, and so is a bad version
// or a missing mode. The control: a well-formed dry sweep goes through.
func TestArgsRefused(t *testing.T) {
	bash := need(t, "bash")
	for _, args := range [][]string{
		{}, {"offline", "--out"}, {"offline", "--older"}, {"offline", "--older", "latest"},
		{"offline", "--kill-versions", "1.2.3 4.5.6"}, {"sweep", "--run", "x;rm"},
		{"offline", "--run", "20261214T193835Z"}, {"offline", "--update-wait-min", "1x"},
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
	out, err := exec.Command(bash, "run.sh", "sweep", "--run", "20261214T193835Z", "--dry-run").CombinedOutput()
	if err != nil || !strings.Contains(string(out), "run 20261214T193835Z's sessions") {
		t.Fatalf("the control was refused: %v\n%s", err, out)
	}
}

// run.sh builds L1's logout helper from claudeimage's own Dockerfile, and the
// program it runs prints exactly that text.
func TestClaudeimageIsDrydocks(t *testing.T) {
	want, err := claudeimage.Dockerfile(config.DefaultClaudeBaseImage, claudeimage.ClaudeCodeVersion)
	if err != nil {
		t.Fatal(err)
	}
	gobin := need(t, "go")
	out, err := exec.Command(gobin, "run", "./claudeimage").Output()
	if err != nil {
		t.Fatalf("go run ./claudeimage: %v", err)
	}
	if string(out) != want {
		t.Fatalf("go run ./claudeimage printed\n%s\nwant\n%s", out, want)
	}
	script, err := os.ReadFile("run.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"go run ./docs/design/spikes/harness-11b-stage2-checks/claudeimage", "--cap-drop ALL", "--read-only", "--init", "--entrypoint claude \"$CI_IMAGE\""} {
		if !bytes.Contains(script, []byte(s)) {
			t.Errorf("run.sh lacks %q", s)
		}
	}
	// The tag carries the recipe's hash, as Drydock's does, in this
	// harness's own repository: a bump of the version or the base is a new
	// tag, so an old build is never reused.
	tag, err := (&claudeimage.Builder{Base: config.DefaultClaudeBaseImage, Version: claudeimage.ClaudeCodeVersion}).Tag()
	if err != nil {
		t.Fatal(err)
	}
	gotTag, err := exec.Command(gobin, "run", "./claudeimage", "-tag").Output()
	if err != nil || strings.TrimSpace(string(gotTag)) != tag {
		t.Fatalf("go run ./claudeimage -tag = %q (%v), want %q", gotTag, err, tag)
	}
	stub := filepath.Join(t.TempDir(), "docker")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// go's own stderr (a first run's "go: downloading …") goes elsewhere, and
	// go keeps its real caches: runSh's scratch HOME would otherwise hold a
	// module cache whose read-only files TempDir cannot remove.
	goenv := []string{"PATH=" + filepath.Dir(stub) + ":" + os.Getenv("PATH")}
	for _, k := range []string{"GOPATH", "GOMODCACHE", "GOCACHE"} {
		v, err := exec.Command(gobin, "env", k).Output()
		if err != nil {
			t.Fatal(err)
		}
		goenv = append(goenv, k+"="+strings.TrimSpace(string(v)))
	}
	got := runSh(t, `ensure_ci 2> /dev/null && echo "$CI_IMAGE"`, goenv...)
	if want := "dd-spike-11b-claudeimage:" + strings.TrimPrefix(tag, "drydock-claude:") + "\n"; got != want {
		t.Fatalf("run.sh's claudeimage tag %q, want %q", got, want)
	}
}

func TestParsers(t *testing.T) {
	for _, c := range []struct{ call, want string }{
		// L1: the +1 at the sign-in is the control.
		{`l1_verdict 17 18 17`, "yes: the logout removed the login server-side (17 -> 18 -> 17)"},
		{`l1_verdict 17 18 18`, "NO: the logout left the login listed (17 -> 18 -> 18): it deleted only local files, so decision 13 does nothing at claude.ai and goes back to the owner"},
		{`l1_verdict 17 17 17`, "inconclusive: the sign-in did not add one listed login (17 -> 17), so the control failed: claude.ai may not list one entry per login, and a count that does not drop at the logout proves nothing (17 -> 17 -> 17)"},
		{`l1_verdict 17 19 18`, "inconclusive: the sign-in did not add one listed login (17 -> 19), so the control failed: claude.ai may not list one entry per login, and a count that does not drop at the logout proves nothing (17 -> 19 -> 18)"},
		{`l1_verdict 17 18 16`, "unclear: 17 -> 18 -> 16 (something else changed the list during the run)"},
		{`l1_verdict x 18 17`, "unreadable: the counts are not all numbers (x, 18, 17)"},
		// L1h: a marker the logout did not leave means something only if the control left it.
		{`marker_verdict hook y n`, "no: the logout ran no hook"},
		{`marker_verdict hook y y`, "RAN: the logout ran the hook"},
		{`marker_verdict hook n n`, "inconclusive: the control failed (the control left no hook marker), so a no proves nothing"},
		{`printf 'volume 2.1.347 /home/vscode/.local/share/claude/versions/2.1.347\n' | which_mode`, "volume 2.1.347"},
		{`printf 'fallback 2.1.289 /usr/local/drydock/claude/2.1.289/claude (no version)\n' | which_mode`, "fallback 2.1.289"},
		{`printf 'claude: no pinned build\n' | which_mode`, "unreadable"},
		{`printf '' | which_mode`, "unreadable"},
		{`printf 'drydock-claude-shim: made link /h/s\ndrydock-claude-shim: EEXIST: link /h/s made by a racing run, ours\ndrydock-claude-shim: found own link /h/t\n' | trace_counts`, "made 1, EEXIST then own 1, found own 1, left alone 0"},
		{`printf '2.1.9\n2.1.10\n2.1.10.tmp.1.2\n10.0.0.old.1\n2.0.300\n' | newest_version`, "2.1.10"},
		{`opened abc 'U=abc' 'O=def'`, "U"},
		{`opened xyz 'U=abc'`, "another conversation (xyz)"},
		{`opened '' 'U=abc'`, "unknown (no registry row)"},
	} {
		if got := strings.TrimSuffix(libSh(t, c.call), "\n"); got != c.want {
			t.Errorf("%s = %q, want %q", c.call, got, c.want)
		}
	}
}

// run.sh's L1h verdicts: one per marker, each with its control.
func TestL1hVerdicts(t *testing.T) {
	bash := need(t, "bash")
	cmd := exec.Command(bash, "-c", `DDS11_FUNCTIONS_ONLY=1 . ./run.sh offline --dry-run > /dev/null; l1h_verdicts "SessionStart SessionEnd apiKeyHelper" "SessionEnd"; l1h_verdicts "SessionStart" ""`)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := "SessionStart: no: the logout ran no SessionStart; SessionEnd: RAN: the logout ran the SessionEnd; apiKeyHelper: no: the logout ran no apiKeyHelper\n" +
		"SessionStart: no: the logout ran no SessionStart; SessionEnd: inconclusive: the control failed (the control left no SessionEnd marker), so a no proves nothing; apiKeyHelper: inconclusive: the control failed (the control left no apiKeyHelper marker), so a no proves nothing\n"
	if string(out) != want {
		t.Fatalf("got\n%s\nwant\n%s", out, want)
	}
}

// runSh sources run.sh's functions (a dry offline run's state) and runs script.
func runSh(t *testing.T, script string, env ...string) string {
	t.Helper()
	bash := need(t, "bash")
	need(t, "jq")
	cmd := exec.Command(bash, "-c", `DDS11_FUNCTIONS_ONLY=1 . ./run.sh offline --dry-run > /dev/null; `+script)
	cmd.Env = append(append(os.Environ(), "HOME="+t.TempDir(), "LC_ALL=C.UTF-8"), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return string(out)
}

// The account's e-mail and organization name reach S11_SCRUB in the shell
// that later scrubs: a sign-in check run in $(…) loses them with its
// subshell, which is how round 1 of #242 found them never scrubbed. The
// control is the e-mail regex alone, which redacts the address but not the
// organization name.
func TestSignInFeedsTheScrub(t *testing.T) {
	stub := `auth_json() { echo '{"loggedIn":true,"authMethod":"claude.ai","email":"me@example.com","orgId":"o-1","orgName":"Acme Org"}'; }; `
	got := runSh(t, stub+`check_signin x && echo "gate open: $AUTH"; printf 'Welcome, Acme Org (me@example.com)\n' | scrub`)
	want := "gate open: loggedIn=true authMethod=claude.ai orgId=present\nWelcome, <redacted> (<redacted>)\n"
	if got != want {
		t.Fatalf("got %q, want %q", got, want)
	}
	if ctl := runSh(t, `printf 'Welcome, Acme Org (me@example.com)\n' | scrub`); ctl != "Welcome, Acme Org (<redacted>)\n" {
		t.Fatalf("control: %q", ctl)
	}
	script, err := os.ReadFile("run.sh")
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`\$\(\s*(check_signin|signed_in)\b`).Match(script) {
		t.Fatal("run.sh runs the sign-in check in a subshell: its scrub list dies there")
	}
	if !bytes.Contains(script, []byte(`check_signin "$l" ||`)) || !bytes.Contains(script, []byte(`check_signin "$a" ||`)) {
		t.Fatal("run.sh's sign-ins do not call check_signin in the parent")
	}
}

// cleanupStub writes a docker that records what it is asked into d/log. It
// lists three config volumes: this run's, another run's (as a filter that
// failed would), and one whose name is not the harness's; all three hold a
// credential. With d/hang present, `auth logout` hangs ignoring SIGTERM, as
// node as PID 1 without --init does.
func cleanupStub(t *testing.T, d string) string {
	t.Helper()
	bin := filepath.Join(d, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	stub := `#!/bin/sh
D='` + d + `'
echo "$*" >> "$D/log"
case "$1 $2" in
"ps -q") [ -e "$D/stopped" ] || echo c1 ;;
"ps -aq") [ -e "$D/removed" ] || echo c1 ;;
"inspect -f") echo /ddspike11-1215000000-a ;;
"exec -u") exit 1 ;;
"stop -t") : > "$D/stopped" ;;
"rm -f") : > "$D/removed" ;;
"volume ls") [ -e "$D/vrm" ] || printf '%s\n' ddspike11-1215000000-a-cfg ddspike11-1215000001-b-cfg notours-cfg ;;
"volume inspect") eval "last=\${$#}"; case $last in ddspike11-1215000001-b-cfg) echo 20261215T000001Z ;; *) echo 20261215T000000Z ;; esac ;;
"volume rm") : > "$D/vrm" ;;
"image inspect") exit 0 ;;
"run --rm")
  case "$*" in
  *"auth logout"*)
    if [ -e "$D/hang" ]; then trap '' TERM; sleep 30 > /dev/null 2>&1 < /dev/null & wait; fi
    echo 'Successfully logged out from your Anthropic account.' ;;
  *credentials*) echo /v/.credentials.json ;;
  esac ;;
esac
exit 0
`
	if err := os.WriteFile(filepath.Join(bin, "docker"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	return "PATH=" + bin + ":" + os.Getenv("PATH")
}

// Cleanup, the exit trap's and sweep's: End the sessions, stop the
// containers, log out every config volume of this run holding a credential,
// and only then remove anything. Against a docker that records what it is
// asked. The negatives: another run's volume and a foreign-named one are
// never logged out, even listed.
func TestCleanupLogsOutBeforeRemoving(t *testing.T) {
	d := t.TempDir()
	path := cleanupStub(t, d)
	out := runSh(t, `P=ddspike11-1215999999 CI_IMAGE=dd-spike-11b-claudeimage:test; cleanup_run 20261215T000000Z`, path)
	if !strings.Contains(out, "logout of ddspike11-1215000000-a-cfg: Successfully logged out") {
		t.Fatalf("cleanup said %q", out)
	}
	if !strings.Contains(out, "logout of ddspike11-1215000001-b-cfg: refused: ddspike11-1215000001-b-cfg is not run 20261215T000000Z's") {
		t.Fatalf("another run's volume was not refused: %q", out)
	}
	b, err := os.ReadFile(filepath.Join(d, "log"))
	if err != nil {
		t.Fatal(err)
	}
	log := string(b)
	var logouts []string
	for _, l := range strings.Split(log, "\n") {
		if strings.Contains(l, "auth logout") {
			logouts = append(logouts, l)
		}
	}
	if len(logouts) != 1 || !strings.Contains(logouts[0], "source=ddspike11-1215000000-a-cfg,") || !strings.Contains(logouts[0], "--init") {
		t.Fatalf("want one logout, of this run's volume, with --init; got %q", logouts)
	}
	if strings.Contains(log, "-v notours-cfg:") {
		t.Fatalf("a foreign-named volume was even looked at:\n%s", log)
	}
	at := func(s string) int {
		i := strings.Index(log, s)
		if i < 0 {
			t.Fatalf("docker was never asked %q:\n%s", s, log)
		}
		return i
	}
	term, stop, logout, rm := at("kill -TERM"), at("stop -t"), at("auth logout"), at("volume rm")
	if !(term < stop && stop < logout && logout < at("rm -f") && logout < rm) {
		t.Fatalf("out of order (End %d, stop %d, logout %d, remove %d):\n%s", term, stop, logout, rm, log)
	}
	bash := need(t, "bash")
	dry, err := exec.Command(bash, "run.sh", "sweep", "--run", "20261215T000000Z", "--dry-run").CombinedOutput()
	if err != nil || !strings.Contains(string(dry), "log out every config volume of it still holding a credential") {
		t.Fatalf("sweep's dry run: %v\n%s", err, dry)
	}
	dry, err = exec.Command(bash, "run.sh", "sweep", "--dry-run").CombinedOutput()
	if err != nil || !strings.Contains(string(dry), "the sibling harness-11-per-workspace's alike") {
		t.Fatalf("sweep's dry run (every run) does not say it reaches the sibling's volumes: %v\n%s", err, dry)
	}
}

// A logout that hangs, ignoring SIGTERM, ends at the bound: the helper is
// removed by its name, the volume is recorded as not logged out, and the
// cleanup goes on to remove everything.
func TestCleanupBoundsAHungLogout(t *testing.T) {
	d := t.TempDir()
	path := cleanupStub(t, d)
	if err := os.WriteFile(filepath.Join(d, "hang"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	out := runSh(t, `P=ddspike11-1215999999 CI_IMAGE=dd-spike-11b-claudeimage:test; cleanup_run 20261215T000000Z`, path, "DDS11B_HELPER_TIMEOUT=1", "DDS11B_HELPER_KILL=1")
	if took := time.Since(start); took > 15*time.Second {
		t.Fatalf("cleanup took %v against a 1 s bound (+1 s kill)", took)
	}
	if !strings.Contains(out, "ddspike11-1215000000-a-cfg: NOT logged out (NOT done: timed out after 1 s") || !strings.Contains(out, "revoke its login at claude.ai by hand") {
		t.Fatalf("cleanup said %q", out)
	}
	b, err := os.ReadFile(filepath.Join(d, "log"))
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`(?m)^rm -f ddspike11-[0-9]{10}-logout-[0-9]+-[0-9]+$`).Match(b) {
		t.Fatalf("the hung helper was not removed by its name:\n%s", b)
	}
	if !strings.Contains(string(b), "volume rm ddspike11-1215000000-a-cfg") {
		t.Fatalf("the cleanup did not go on to remove the volume:\n%s", b)
	}
}

// ---- the shim, on the host ---------------------------------------------------------------

type shimEnv struct {
	t                      *testing.T
	dir, home, cfg, pinned string
	bin                    string // a PATH directory with the shim as claude and drydock-claude-which
}

func newShim(t *testing.T) *shimEnv {
	t.Helper()
	need(t, "sh")
	if os.Getuid() == 0 {
		t.Skip("the shim's guard runs root as the fallback: run these as a user")
	}
	s := &shimEnv{t: t, dir: t.TempDir()}
	s.home = filepath.Join(s.dir, "home")
	s.cfg = filepath.Join(s.dir, "cfg")
	s.bin = filepath.Join(s.dir, "bin")
	for _, d := range []string{s.home, s.cfg, s.bin, filepath.Join(s.dir, "pinned", "9.9.9")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	s.pinned = filepath.Join(s.dir, "pinned", "9.9.9", "claude")
	s.script(s.pinned, "pinned")
	for _, n := range []string{"claude", "drydock-claude-which"} {
		if err := os.Symlink(abs(t, "claude-shim"), filepath.Join(s.bin, n)); err != nil {
			t.Fatal(err)
		}
	}
	return s
}

// script writes an executable that prints its name, $0 and its arguments.
func (s *shimEnv) script(path, name string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho \""+name+" $0 $*\"\n"), 0o755); err != nil {
		s.t.Fatal(err)
	}
}

func (s *shimEnv) vol(rel string) string { return filepath.Join(s.cfg, "drydock-install", rel) }

func (s *shimEnv) run(name string, env ...string) (string, string, error) {
	s.t.Helper()
	cmd := exec.Command(filepath.Join(s.bin, name), "a b", "c")
	cmd.Env = append([]string{"PATH=" + s.bin + ":/usr/bin:/bin", "HOME=" + s.home, "CLAUDE_CONFIG_DIR=" + s.cfg, "DRYDOCK_CLAUDE_PINNED=" + s.pinned}, env...)
	var o, e bytes.Buffer
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	return strings.TrimSpace(o.String()), e.String(), err
}

func TestShimFreshVolume(t *testing.T) {
	s := newShim(t)
	w, _, err := s.run("drydock-claude-which")
	if err != nil || w != "fallback 9.9.9 "+s.pinned+" (no version in the volume yet)" {
		t.Fatalf("which = %q, %v", w, err)
	}
	for _, l := range []struct{ link, target string }{
		{filepath.Join(s.home, ".local/share/claude"), s.vol("share")},
		{filepath.Join(s.home, ".local/state/claude"), s.vol("state")},
	} {
		if got, err := os.Readlink(l.link); err != nil || got != l.target {
			t.Errorf("%s -> %q (%v), want %s", l.link, got, err, l.target)
		}
	}
	if out, _, _ := s.run("claude"); out != "pinned "+s.pinned+" a b c" {
		t.Fatalf("claude ran %q", out)
	}
	// A second run counts its own links as its own.
	_, tr, _ := s.run("drydock-claude-which", "DRYDOCK_SHIM_TRACE=1")
	if strings.Count(tr, "found own link") != 2 || strings.Contains(tr, "made link") {
		t.Fatalf("second run's trace:\n%s", tr)
	}
}

// The version rule: the launcher's, if it names one in the volume; else the
// highest exact version that is a non-empty executable; run by the link path.
func TestShimChoosesTheVersion(t *testing.T) {
	s := newShim(t)
	s.run("drydock-claude-which")
	versions := s.vol("share/versions")
	s.script(filepath.Join(versions, "1.2.3"), "v1.2.3")
	s.script(filepath.Join(versions, "1.10.0"), "v1.10.0")
	s.script(filepath.Join(versions, "1.11.0.tmp.42.1700000000000.1"), "tmp")
	if err := os.WriteFile(filepath.Join(versions, "2.0.0"), nil, 0o644); err != nil { // the installer's empty placeholder
		t.Fatal(err)
	}
	link := filepath.Join(s.home, ".local/share/claude/versions")
	w, _, _ := s.run("drydock-claude-which")
	if w != "volume 1.10.0 "+link+"/1.10.0" {
		t.Fatalf("highest: which = %q", w)
	}
	if out, _, _ := s.run("claude"); out != "v1.10.0 "+link+"/1.10.0 a b c" {
		t.Fatalf("claude ran %q: not by the link path", out)
	}
	bin := filepath.Join(s.home, ".local/bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	launcher := filepath.Join(bin, "claude")
	for _, c := range []struct{ target, want string }{
		{link + "/1.2.3", "volume 1.2.3"},               // the installer's link names it
		{s.vol("share/versions/1.2.3"), "volume 1.2.3"}, // by the volume's own path too
		{link + "/2.0.0", "volume 1.10.0"},              // an empty placeholder: the highest instead
		{"/elsewhere/9.0.0", "volume 1.10.0"},           // not in the volume
	} {
		os.Remove(launcher)
		if err := os.Symlink(c.target, launcher); err != nil {
			t.Fatal(err)
		}
		if w, _, _ := s.run("drydock-claude-which"); !strings.HasPrefix(w, c.want+" ") {
			t.Errorf("launcher -> %s: which = %q, want %s", c.target, w, c.want)
		}
	}
}

// Anything already at a link's place is left alone, and the pinned build runs.
func TestShimLeavesTheImagesOwn(t *testing.T) {
	s := newShim(t)
	own := filepath.Join(s.home, ".local/share/claude")
	if err := os.MkdirAll(own, 0o755); err != nil {
		t.Fatal(err)
	}
	w, _, _ := s.run("drydock-claude-which")
	if !strings.HasPrefix(w, "fallback 9.9.9 ") || !strings.Contains(w, "is the image's own") {
		t.Fatalf("a directory: which = %q", w)
	}
	if fi, err := os.Lstat(own); err != nil || !fi.IsDir() {
		t.Fatalf("the directory was changed: %v %v", fi, err)
	}
	if _, err := os.Stat(s.vol("share")); !os.IsNotExist(err) {
		t.Fatalf("the volume was written: %v", err)
	}
	os.Remove(own)
	if err := os.Symlink("/elsewhere", own); err != nil {
		t.Fatal(err)
	}
	if w, _, _ := s.run("drydock-claude-which"); !strings.Contains(w, "is a link elsewhere") {
		t.Fatalf("a link elsewhere: which = %q", w)
	}
}

// A uid that does not own the volume runs the pinned build and writes
// nothing. The control: the same shim on a volume it owns makes its links
// (TestShimFreshVolume).
func TestShimNotTheOwner(t *testing.T) {
	s := newShim(t)
	var notMine string
	for _, d := range []string{"/usr/share", "/usr", "/etc"} {
		if fi, err := os.Stat(d); err == nil && fi.Sys().(*syscall.Stat_t).Uid != uint32(os.Getuid()) {
			notMine = d
			break
		}
	}
	if notMine == "" {
		t.Skip("no directory here owned by another uid")
	}
	cmd := exec.Command(filepath.Join(s.bin, "drydock-claude-which"))
	cmd.Env = []string{"PATH=" + s.bin + ":/usr/bin:/bin", "HOME=" + s.home, "CLAUDE_CONFIG_DIR=" + notMine, "DRYDOCK_CLAUDE_PINNED=" + s.pinned}
	out, err := cmd.Output()
	if err != nil || !strings.Contains(string(out), "does not own the volume") || !strings.HasPrefix(string(out), "fallback ") {
		t.Fatalf("which = %q, %v", out, err)
	}
	if _, err := os.Lstat(filepath.Join(s.home, ".local")); !os.IsNotExist(err) {
		t.Fatalf("it made something under HOME: %v", err)
	}
}

// Eight first runs at once: every one succeeds and agrees, seven meet
// EEXIST (the race sleep makes them), and nothing is made inside the volume
// through a link (plain ln -s onto a link to a directory would).
func TestShimRace(t *testing.T) {
	s := newShim(t)
	var wg sync.WaitGroup
	outs := make([]string, 8)
	traces := make([]string, 8)
	errs := make([]error, 8)
	for i := range outs {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			outs[i], traces[i], errs[i] = s.run("drydock-claude-which", "DRYDOCK_SHIM_TRACE=1", "DRYDOCK_SHIM_RACE_SLEEP=0.5")
		}(i)
	}
	wg.Wait()
	for i := range outs {
		if errs[i] != nil || outs[i] != outs[0] || !strings.HasPrefix(outs[i], "fallback ") || strings.Contains(outs[i], "appeared") {
			t.Fatalf("run %d: %q %v (run 0: %q)", i, outs[i], errs[i], outs[0])
		}
	}
	got := strings.TrimSpace(libSh(t, `trace_counts <<'EOF'
`+strings.Join(traces, "")+`EOF`))
	if got != "made 2, EEXIST then own 14, found own 0, left alone 0" {
		t.Fatalf("trace: %s\n%s", got, strings.Join(traces, ""))
	}
	for _, d := range []string{"share", "state"} {
		if ents, _ := os.ReadDir(s.vol(d)); len(ents) != 0 {
			t.Errorf("%s holds %v: a link was made through a link", d, ents)
		}
	}
}

// ---- the wrapper, on the host ------------------------------------------------------------

type wrapperRun struct {
	t        *testing.T
	dir      string
	state    string
	standin  string
	cfg      string
	cmd      *exec.Cmd
	done     chan error
	exitCode int
}

func startWrapper(t *testing.T, broker string, setup func(w *wrapperRun), env ...string) *wrapperRun {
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
	if setup != nil {
		setup(w)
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
		stub = "#!/bin/sh\necho \"drydock: ${DRYDOCK_BROKER_FOR:-GitHub access} unavailable: no broker socket at /run/drydock/broker.sock\" >&2\nexit 69\n"
	}
	if err := os.WriteFile(filepath.Join(bin, "drydock-broker"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "which-stub"), []byte("#!/bin/sh\necho 'volume 2.1.347 /home/vscode/.local/share/claude/versions/2.1.347'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// The bounds are failure detectors, as the sibling's: a wrapper run forks
	// a score of processes, seconds each on a loaded runner.
	ctx, cancel := context.WithTimeout(context.Background(), 3*wrapperBound)
	t.Cleanup(cancel)
	w.cmd = exec.CommandContext(ctx, abs(t, "drydock-session"), testUUID, "the name")
	w.cmd.Env = append(os.Environ(),
		"PATH="+bin+":"+os.Getenv("PATH"),
		"DRYDOCK_SESSION_DIR="+w.state,
		"DDS11_STANDIN_DIR="+w.standin,
		"CLAUDE_CONFIG_DIR="+w.cfg,
		"DDS11_CLAUDE="+abs(t, filepath.Join(sibling, "standin-claude")),
		"DDS11_WHICH="+filepath.Join(bin, "which-stub"),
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

// wrapperBound is how long wait and until allow.
const wrapperBound = 60 * time.Second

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

// transcript writes <cfg>/projects/<dir>/<id>.jsonl, aged by age.
func (w *wrapperRun) transcript(dir, id string, age time.Duration) {
	w.t.Helper()
	p := filepath.Join(w.cfg, "projects", dir, id+".jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("{}\n"), 0o644); err != nil {
		w.t.Fatal(err)
	}
	ts := time.Now().Add(-age)
	if err := os.Chtimes(p, ts, ts); err != nil {
		w.t.Fatal(err)
	}
}

// New session: --session-id, the record holds claude --version and which.
func TestWrapperNewSessionAndRecord(t *testing.T) {
	w := startWrapper(t, "up", nil, "DDS11_STANDIN_PLAN=0:0")
	if rc := w.wait(); rc != 0 || !w.stateIs("ended") {
		t.Fatalf("exit %d, state %q", rc, w.file(w.state, "state"))
	}
	if got, want := w.file(w.standin, "argv.1"), "--session-id\n"+testUUID+"\n--remote-control\nthe name\n"; got != want {
		t.Fatalf("argv %q, want %q", got, want)
	}
	if got := w.file(w.state, "version"); got != "0.0.0 (standin-claude)\nvolume 2.1.347 /home/vscode/.local/share/claude/versions/2.1.347\n" {
		t.Fatalf("version record %q", got)
	}
}

// Decision 12: once <uuid>.jsonl exists, --continue; until then --session-id,
// even with an older conversation's transcript in the folder (a New session
// whose first claude crashes before its transcript starts the same new
// conversation again).
func TestWrapperChoosesByTranscript(t *testing.T) {
	w := startWrapper(t, "up", func(w *wrapperRun) { w.transcript("-ws", "11111111-1111-4111-8111-111111111111", time.Hour) },
		"DDS11_STANDIN_PLAN=0:1,1:1,0:0") // run 2 lasts a second: the transcript appears during it
	w.until("run 2", func() bool { return w.file(w.standin, "argv.2") != "" })
	if got := w.file(w.standin, "argv.2"); !strings.HasPrefix(got, "--session-id\n"+testUUID+"\n") {
		t.Fatalf("run 2 with no <uuid>.jsonl, beside an older transcript: %q", got)
	}
	w.transcript("-ws", testUUID, 0)
	if rc := w.wait(); rc != 0 {
		t.Fatalf("exit %d", rc)
	}
	if got := w.file(w.standin, "argv.3"); got != "--continue\n--remote-control\nthe name\n" {
		t.Fatalf("run 3 once <uuid>.jsonl exists: %q", got)
	}
}

// The design's fallback: --resume with the newest transcript's id, by mtime.
func TestWrapperResumeNewest(t *testing.T) {
	newest := "22222222-2222-4222-8222-222222222222"
	w := startWrapper(t, "up", func(w *wrapperRun) {
		w.transcript("-ws", testUUID, 2*time.Hour)
		w.transcript("-ws", newest, time.Minute)
		w.transcript("-ws", "33333333-3333-4333-8333-333333333333", time.Hour)
	}, "DDS11_STANDIN_PLAN=0:0", "DRYDOCK_SESSION_RESUME=newest")
	if rc := w.wait(); rc != 0 {
		t.Fatalf("exit %d", rc)
	}
	if got := w.file(w.standin, "argv.1"); got != "--resume\n"+newest+"\n--remote-control\nthe name\n" {
		t.Fatalf("argv %q", got)
	}
}

// Decision 14: a broker outage parks, open, with the prelude's line and the
// wrapper's sentence; claude never starts; End ends it.
func TestWrapperOutageParksOpen(t *testing.T) {
	w := startWrapper(t, "down", nil, "DDS11_STANDIN_PLAN=0:0")
	w.until("parked", func() bool { return w.stateIs("parked") })
	time.Sleep(300 * time.Millisecond)
	select {
	case err := <-w.done:
		t.Fatalf("the wrapper exited on 69 (%v): its tmux session would take the message with it", err)
	default:
	}
	if _, err := os.Stat(filepath.Join(w.standin, "count")); !os.IsNotExist(err) {
		t.Fatal("claude started without its secrets")
	}
	for _, want := range []string{"drydock: secrets unavailable: no broker socket", "drydock-session: parked: the session could not start, because its secrets could not be fetched"} {
		if !strings.Contains(w.file(w.dir, "stderr"), want) {
			t.Errorf("the pane lacks %q: %s", want, w.file(w.dir, "stderr"))
		}
	}
	if err := w.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if rc := w.wait(); rc != 0 || !w.stateIs("ended") {
		t.Fatalf("End while parked: exit %d, state %q", rc, w.file(w.state, "state"))
	}
}

// 69 after the fetch marker is claude's own status: a crash, resumed. The
// control is the outage above, which parks.
func TestWrapper69AfterTheFetchIsACrash(t *testing.T) {
	w := startWrapper(t, "up", nil, "DDS11_STANDIN_PLAN=0:69,0:0")
	if rc := w.wait(); rc != 0 {
		t.Fatalf("exit %d; log:\n%s", rc, w.file(w.state, "log"))
	}
	log := w.file(w.state, "log")
	if !strings.Contains(log, "exit 1 status=69") || !strings.Contains(log, "backoff 2s after crash 1 of 5") || strings.Contains(log, "parked") {
		t.Fatalf("log:\n%s", log)
	}
}

func TestWrapperParksOnTheFifthCrash(t *testing.T) {
	w := startWrapper(t, "up", nil, "DDS11_STANDIN_PLAN=0:1")
	w.until("parked", func() bool { return w.stateIs("parked") })
	if n := strings.TrimSpace(w.file(w.standin, "count")); n != "5" {
		t.Fatalf("parked after %s runs", n)
	}
	if !strings.Contains(w.file(w.dir, "stderr"), "parked: claude crashed 5 times in a row (last exit status 1)") {
		t.Fatalf("stderr: %s", w.file(w.dir, "stderr"))
	}
	_ = w.cmd.Process.Signal(syscall.SIGTERM)
	if rc := w.wait(); rc != 0 || !w.stateIs("ended") {
		t.Fatalf("End while parked: exit %d", rc)
	}
}

func TestWrapperEndForwardsSIGTERM(t *testing.T) {
	w := startWrapper(t, "up", nil, "DDS11_STANDIN_PLAN=20:0")
	// ready.1, not pid.1: the stand-in writes its pid before it traps SIGTERM.
	w.until("the stand-in's SIGTERM trap", func() bool { return w.file(w.standin, "ready.1") != "" })
	start := time.Now()
	if err := w.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if rc := w.wait(); rc != 0 {
		t.Fatalf("exit %d", rc)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Fatalf("End took %v", d)
	}
	if strings.TrimSpace(w.file(w.standin, "term.1")) != "TERM" || !w.stateIs("ended") {
		t.Fatalf("term.1 %q, state %q", w.file(w.standin, "term.1"), w.file(w.state, "state"))
	}
}
