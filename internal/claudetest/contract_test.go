//go:build linux

package claudetest_test

// The contract test for fakeclaude (testing §6.1). A fake encodes a belief
// about the real thing, so two things are pinned here:
//
//   - what fakeclaude writes, on a real PTY, is byte-for-byte the recorded
//     corpus for every mode that has a recording, and structurally the corpus
//     for the ones that are synthetic — so a re-recorded corpus fails here
//     until the fake is brought into line;
//   - the replays are frozen rendering fixtures (per-workspace-claude design,
//     stage 3): the terminal's Screen tests and Spike 11's harness replay
//     them, so they are bytes for a VT subset, not claims about today's
//     Claude Code. The shared mode's remote-control refusals, hangs and
//     crash went with its supervisor.
//
// Every negative here has its positive control in the same function
// (testing §4.1): a changed recording beside an unchanged one, a violation
// beside a clean submission.

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/claudeimage"
	"github.com/krelinga/drydock/internal/claudetest"
)

const (
	// settle bounds anything that should happen promptly.
	settle = 10 * time.Second
	// hangWindow is how long a hang has to stay hung to count as one. It is
	// the assertion's own timeout, not a claim about the real binary.
	hangWindow = 1500 * time.Millisecond
)

func tr(t *testing.T, name string) []byte { return claudetest.Transcript(t, name) }

func meta(t *testing.T, name string) map[string]string { return sidecar(t, name+".meta") }

// sidecar reads a `key: value` file: a .meta, or a refusal's .exit.
func sidecar(t *testing.T, file string) map[string]string {
	t.Helper()
	b := tr(t, file)
	m := map[string]string{}
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		if k, v, ok := strings.Cut(sc.Text(), ":"); ok {
			m[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	return m
}

// diverges says where a stream parts from the recording, with a little of
// each side, rather than dumping kilobytes of escapes.
func diverges(got, want []byte) string {
	i := 0
	for i < len(got) && i < len(want) && got[i] == want[i] {
		i++
	}
	if i == len(got) && i == len(want) {
		return "identical"
	}
	return fmt.Sprintf("diverges from the recording at byte %d (got %d bytes, want %d): got %q, want %q",
		i, len(got), len(want), got[i:min(len(got), i+40)], want[i:min(len(want), i+40)])
}

// reaches is a WaitOutput condition: the stream is as long as want, or has
// already diverged from it — so a wrong byte fails at once, with the stream
// in hand, rather than as a timeout.
func reaches(want []byte) func([]byte) bool {
	return func(b []byte) bool { return len(b) >= len(want) || !bytes.HasPrefix(want, b) }
}

// --- the version ------------------------------------------------------------

func TestVersionIsThePinnedOneAndNoOther(t *testing.T) {
	if claudetest.Version != claudeimage.ClaudeCodeVersion {
		t.Fatalf("fakeclaude impersonates %s but the classifiers are pinned to %s: re-derive the fake from the new corpus",
			claudetest.Version, claudeimage.ClaudeCodeVersion)
	}

	// Positive: it answers --version exactly as 2.1.289 does.
	f := claudetest.Install(t, claudetest.Script{})
	out, err := f.Command("--version").Output()
	if err != nil || string(out) != claudetest.VersionLine || claudetest.VersionLine != "2.1.289 (Claude Code)\n" {
		t.Fatalf("--version = %q, %v", out, err)
	}

	// Negative: asked to be another version, it refuses every command
	// rather than pretend.
	g := claudetest.Install(t, claudetest.Script{Version: "2.1.300", RemoteControl: []claudetest.Step{{Mode: claudetest.RCServe}}})
	for _, args := range [][]string{{"--version"}, {"remote-control"}} {
		var stdout, stderr bytes.Buffer
		cmd := g.Command(args...)
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		err := cmd.Run()
		if cmd.ProcessState.ExitCode() != 2 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "refusing to impersonate 2.1.300") {
			t.Errorf("%v as 2.1.300: exit %d, stdout %q, stderr %q, err %v", args, cmd.ProcessState.ExitCode(), stdout.String(), stderr.String(), err)
		}
	}
}

// A corpus recorded for a newer version than the fake impersonates is a bump
// the fake has not followed. This is what fails first after §11.1's re-record.
func TestNoNewerCorpusThanTheFake(t *testing.T) {
	dirs, err := filepath.Glob(filepath.Join(claudetest.CorpusRoot(t), "transcripts", "claude-*"))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, d := range dirs {
		v := strings.TrimPrefix(filepath.Base(d), "claude-")
		entries, _ := os.ReadDir(d)
		if v == claudetest.Version {
			found = len(entries) > 0
			continue
		}
		if len(entries) > 0 && newer(v, claudetest.Version) {
			t.Errorf("the corpus has %s, newer than fakeclaude's %s: re-derive the fake", v, claudetest.Version)
		}
	}
	if !found {
		t.Fatalf("no corpus for %s itself", claudetest.Version)
	}
}

func newer(a, b string) bool {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")
	for i := 0; i < max(len(pa), len(pb)); i++ {
		var x, y int
		if i < len(pa) {
			x, _ = strconv.Atoi(pa[i])
		}
		if i < len(pb) {
			y, _ = strconv.Atoi(pb[i])
		}
		if x != y {
			return x > y
		}
	}
	return false
}

// Every file the fake replays carries a .meta for this version, and the ones
// it synthesizes say so.
func TestEveryReplayedFixtureIsLabelled(t *testing.T) {
	synthetic := []string{claudetest.FixtureLoginSuccess, claudetest.FixtureDelayedSession}
	recorded := []string{claudetest.FixtureLoginPrompt80, claudetest.FixtureLoginPrompt, claudetest.FixtureLoginInvalid,
		claudetest.FixtureServe, claudetest.FixtureServeRunning}
	for _, n := range append(slices.Clone(synthetic), recorded...) {
		m := meta(t, n)
		if m["claude_version"] != claudetest.Version {
			t.Errorf("%s.meta: claude_version %q", n, m["claude_version"])
		}
		want := "recorded"
		if slices.Contains(synthetic, n) {
			want = "synthetic"
		}
		if m["provenance"] != want {
			t.Errorf("%s.meta: provenance %q, want %q", n, m["provenance"], want)
		}
	}
}

// The pins are the corpus as it stands. When this fails after a re-record,
// the fix is not to paste the new hashes: it is to re-run this file against
// the new bytes, re-derive whatever mode was built from the changed file, and
// then update the pin.
func TestPinsAreTheCorpus(t *testing.T) {
	root := claudetest.CorpusRoot(t)
	for rel, want := range claudetest.Pinned {
		b, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			t.Errorf("%s: %v", rel, err)
			continue
		}
		if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != want {
			t.Errorf("%s has changed since fakeclaude was derived from it", rel)
		}
	}
}

// A changed recording stops the fake. Control: the same copy of the corpus,
// unchanged, is replayed.
func TestTheFakeRefusesAChangedRecording(t *testing.T) {
	for _, tamper := range []bool{false, true} {
		root := t.TempDir()
		dir := filepath.Join(root, "authstatus")
		os.MkdirAll(dir, 0o755)
		os.MkdirAll(filepath.Join(root, "transcripts", "claude-"+claudetest.Version), 0o755) // the fake's version check
		b, err := os.ReadFile(filepath.Join(claudetest.CorpusRoot(t), "authstatus", "valid.json"))
		if err != nil {
			t.Fatal(err)
		}
		if tamper {
			b = bytes.Replace(b, []byte(`"loggedIn": true`), []byte(`"loggedIn": true, "tampered": true`), 1)
		}
		os.WriteFile(filepath.Join(dir, "valid.json"), b, 0o644)

		f := claudetest.Install(t, claudetest.Script{Corpus: root, AuthStatus: &claudetest.AuthStatus{Shape: "valid"}})
		cmd := f.Command("auth", "status", "--json")
		var stderr bytes.Buffer
		cmd.Stderr = &stderr
		out, _ := cmd.Output()
		switch rc := cmd.ProcessState.ExitCode(); {
		case !tamper && (rc != 0 || !bytes.Equal(out, b)):
			t.Fatalf("control: an unchanged copy was not replayed: exit %d %q %s", rc, out, stderr.Bytes())
		case tamper && (rc != 3 || bytes.Contains(out, []byte("tampered")) || len(f.Violations(t)) != 1):
			t.Fatalf("a changed recording was replayed: exit %d %q", rc, out)
		}
	}
}

// --- synthetic fixtures are structurally the recordings ---------------------

func TestSyntheticFixturesHaveTheRecordedShape(t *testing.T) {
	if !bytes.HasPrefix(tr(t, claudetest.FixtureServe), tr(t, claudetest.FixtureServeRunning)) {
		t.Errorf("%s is no longer a prefix of %s", claudetest.FixtureServeRunning, claudetest.FixtureServe)
	}
	for _, n := range []string{claudetest.FixtureDelayedSession} {
		if !bytes.HasPrefix(tr(t, n), tr(t, claudetest.FixtureServeRunning)) {
			t.Errorf("%s no longer starts with the recorded serve", n)
		}
	}
	prompt := tr(t, claudetest.FixtureLoginPrompt)
	for _, n := range []string{claudetest.FixtureLoginInvalid, claudetest.FixtureLoginSuccess} {
		if !bytes.HasPrefix(tr(t, n), prompt) {
			t.Errorf("%s no longer starts with %s", n, claudetest.FixtureLoginPrompt)
		}
	}
}

// --- login ------------------------------------------------------------------

const code = "fixturecodeAAAA#fixturestateBBBB"

// What the recorded login says at each stage, as text in the stream: the
// authorize URL's start, the refusal and the success (the recordings
// themselves are compared byte for byte below; these name the stage).
const (
	authorizePrefix = "https://claude.com/cai/oauth/authorize?"
	invalidLine     = "Invalid code"
	successLine     = "Login successful"
)

func loginFake(t *testing.T, l claudetest.Login) *claudetest.Fake {
	return claudetest.Install(t, claudetest.Script{Login: &l})
}

func promptFor(t *testing.T, width int) []byte {
	if width == 80 {
		return tr(t, claudetest.FixtureLoginPrompt80)
	}
	return tr(t, claudetest.FixtureLoginPrompt)
}

func suffix(t *testing.T, name string) []byte {
	return bytes.TrimPrefix(tr(t, name), tr(t, claudetest.FixtureLoginPrompt))
}

// A wrong code, then the right one, on the same PTY at both widths. At 1000
// columns the stream is byte-for-byte the recording at every stage.
func TestLoginInvalidCodeThenSuccess(t *testing.T) {
	for _, width := range []int{1000, 80} {
		t.Run(strconv.Itoa(width), func(t *testing.T) {
			f := loginFake(t, claudetest.Login{Mode: claudetest.LoginAnswer, AcceptSHA256: claudetest.CodeSHA256(code)})
			tm := f.Start(t, width, "auth", "login", "--claudeai")

			prompt := promptFor(t, width)
			out, err := tm.WaitOutput(settle, reaches(prompt))
			if err != nil || !bytes.Equal(out, prompt) {
				t.Fatalf("prompt: %v: %s", err, diverges(out, prompt))
			}
			if !bytes.Contains(out, []byte(authorizePrefix)) || bytes.Contains(out, []byte(invalidLine)) {
				t.Fatalf("at the prompt: %q", out)
			}

			if err := tm.Write([]byte("wrongcode#wrongstate\r")); err != nil {
				t.Fatal(err)
			}
			want := append(slices.Clone(prompt), suffix(t, claudetest.FixtureLoginInvalid)...)
			out, err = tm.WaitOutput(settle, reaches(want))
			if err != nil || !bytes.Equal(out, want) {
				t.Fatalf("after a wrong code: %v: %s", err, diverges(out, want))
			}
			if width == 1000 && !bytes.Equal(out, tr(t, claudetest.FixtureLoginInvalid)) {
				t.Fatal("at 1000 columns the invalid-code stream is not the recording")
			}
			if !bytes.Contains(out, []byte(invalidLine)) || !bytes.HasPrefix(out, prompt) {
				t.Fatalf("after a wrong code: %q", out)
			}
			// Still at the prompt: no teardown needed (Spike 01).
			if exited, _, _ := tm.Wait(300 * time.Millisecond); exited {
				t.Fatal("a wrong code ended the login")
			}

			if err := tm.Write([]byte(code + "\r")); err != nil {
				t.Fatal(err)
			}
			exited, rc, out := tm.Wait(settle)
			want = append(want, suffix(t, claudetest.FixtureLoginSuccess)...)
			if !exited || rc != 0 || !bytes.Equal(out, want) {
				t.Fatalf("after the right code: exited %v rc %d\n got %q\nwant %q", exited, rc, out, want)
			}
			if !bytes.Contains(out, []byte(successLine)) {
				t.Fatalf("after the right code: %q", out)
			}

			evs := f.Events(t)
			starts := claudetest.Kind(evs, claudetest.EventStart)
			if len(starts) != 1 || starts[0].Width != width || !starts[0].TTY {
				t.Fatalf("the fake did not see a %d-column terminal: %+v", width, starts)
			}
			subs := claudetest.Kind(evs, claudetest.EventSubmission)
			if len(subs) != 2 || subs[0].Verdict != "rejected" || subs[1].Verdict != "accepted" || subs[1].SHA256 != claudetest.CodeSHA256(code) {
				t.Fatalf("submissions: %+v", subs)
			}
			f.NoViolations(t)
			assertNoCanary(t, code, f.Dir, f.Script.StateDir)
		})
	}
}

// The success path alone is the synthetic success fixture, byte for byte.
func TestLoginSuccessIsTheFixture(t *testing.T) {
	f := loginFake(t, claudetest.Login{Mode: claudetest.LoginAnswer, AcceptSHA256: claudetest.CodeSHA256(code)})
	tm := f.Start(t, 1000, "auth", "login", "--claudeai")
	if _, err := tm.WaitFor(settle, []byte("prompted > ")); err != nil {
		t.Fatal(err)
	}
	tm.Write([]byte(code + "\r"))
	exited, rc, out := tm.Wait(settle)
	if !exited || rc != 0 || !bytes.Equal(out, tr(t, claudetest.FixtureLoginSuccess)) {
		t.Fatalf("exited %v rc %d: %q", exited, rc, out)
	}
	f.NoViolations(t)
}

// Timeout is an absence: the prompt, a submission, and then nothing. The
// verdict is the caller's clock. Control: the answering mode, given the same
// submission, answers.
func TestLoginTimeoutNeverAnswers(t *testing.T) {
	for _, mode := range []claudetest.LoginMode{claudetest.LoginAnswer, claudetest.LoginTimeout} {
		f := loginFake(t, claudetest.Login{Mode: mode, AcceptSHA256: claudetest.CodeSHA256(code)})
		tm := f.Start(t, 1000, "auth", "login", "--claudeai")
		prompt := tr(t, claudetest.FixtureLoginPrompt)
		if _, err := tm.WaitOutput(settle, reaches(prompt)); err != nil {
			t.Fatal(err)
		}
		tm.Write([]byte(code + "\r"))
		exited, _, out := tm.Wait(hangWindow)
		switch mode {
		case claudetest.LoginAnswer:
			if !exited || !bytes.Contains(out, []byte(successLine)) {
				t.Fatalf("control: the answering mode did not answer: %q", out)
			}
		case claudetest.LoginTimeout:
			if exited || !bytes.Equal(out, prompt) {
				t.Fatalf("timeout mode answered: exited %v, %q", exited, out)
			}
			subs := claudetest.Kind(f.Events(t), claudetest.EventSubmission)
			if len(subs) != 1 || subs[0].Verdict != "unanswered" {
				t.Fatalf("the submission was not received: %+v", subs)
			}
		}
	}
}

// fakeclaude asserts on what it receives: the code once, framed by one
// carriage return. The clean case comes first, and must raise nothing — or
// every row below could be passing on a fake that complains about everything.
func TestLoginSubmissionFraming(t *testing.T) {
	for _, tc := range []struct {
		name, write, violation string
		accept                 bool
	}{
		{"clean", code + "\r", "", true},
		{"twice in one write", code + "\r" + code + "\r", "after the accepted code", true},
		{"a wrong code twice", "bad#code\rbad#code\r", "more than once", false},
		{"LF", code + "\n", "LF, not CR", false},
		{"CRLF", "bad#code\r\n", "LF, not CR", false},
		{"trailing space", code + " \r", "whitespace or control", false},
		{"empty", "\r", "empty submission", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := loginFake(t, claudetest.Login{Mode: claudetest.LoginAnswer, AcceptSHA256: claudetest.CodeSHA256(code)})
			tm := f.Start(t, 1000, "auth", "login", "--claudeai")
			if _, err := tm.WaitFor(settle, []byte("prompted > ")); err != nil {
				t.Fatal(err)
			}
			tm.Write([]byte(tc.write))
			if tc.accept {
				if exited, rc, _ := tm.Wait(settle); !exited || rc != 0 {
					t.Fatalf("not accepted: exited %v rc %d", exited, rc)
				}
			}
			// The log is the observable, not the terminal; poll it.
			var got []string
			for deadline := time.Now().Add(settle); ; time.Sleep(20 * time.Millisecond) {
				got = got[:0]
				for _, v := range f.Violations(t) {
					got = append(got, v.What)
				}
				if tc.violation == "" || len(got) > 0 || time.Now().After(deadline) {
					break
				}
			}
			if tc.violation == "" {
				if len(got) != 0 {
					t.Fatalf("a clean submission raised %q", got)
				}
				return
			}
			if !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, tc.violation) }) {
				t.Fatalf("want a violation containing %q, got %q", tc.violation, got)
			}
		})
	}
}

// assertNoCanary is a small form of the canary sweep (testing §4.2) over the
// fake's own files: the event log and the script must not hold the code.
func assertNoCanary(t *testing.T, canary string, dirs ...string) {
	t.Helper()
	files := 0
	for _, d := range dirs {
		filepath.WalkDir(d, func(p string, e os.DirEntry, err error) error {
			if err != nil || e.IsDir() {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			files++
			if bytes.Contains(b, []byte(canary)) {
				t.Errorf("the login code is in %s", p)
			}
			return nil
		})
	}
	if files < 3 { // binary, script, events at least: a sweep of nothing proves nothing
		t.Fatalf("the sweep saw only %d files", files)
	}
}

// --- remote-control: serving ------------------------------------------------

func rcFake(t *testing.T, steps ...claudetest.Step) *claudetest.Fake {
	return claudetest.Install(t, claudetest.Script{RemoteControl: steps})
}

var serveArgs = []string{"remote-control", "--verbose", "--spawn", "worktree", "--capacity", "4"}

const recordedSession = "session_01AZLp4a8noWuZ5eRHrecDgz"

// Serving, then SIGTERM: the whole stream is env-status-block, byte for byte.
func TestServeThenSIGTERMIsTheRecording(t *testing.T) {
	f := rcFake(t, claudetest.Step{Mode: claudetest.RCServe})
	tm := f.Start(t, 200, serveArgs...)
	running := tr(t, claudetest.FixtureServeRunning)
	out, err := tm.WaitOutput(settle, func(b []byte) bool { return len(b) >= len(running) })
	if err != nil || !bytes.Equal(out, running) {
		t.Fatalf("serving: %v: not the recording", err)
	}
	if exited, _, _ := tm.Wait(300 * time.Millisecond); exited {
		t.Fatal("the server exited on its own")
	}
	tm.Signal(syscall.SIGTERM)
	exited, rc, out := tm.Wait(settle)
	if !exited || rc != 0 || !bytes.Equal(out, tr(t, claudetest.FixtureServe)) {
		t.Fatalf("after SIGTERM: exited %v rc %d, %d bytes", exited, rc, len(out))
	}
	if !bytes.Contains(out, []byte("Environment preserved")) {
		t.Fatal("the clean stop did not say the environment was preserved")
	}
	f.NoViolations(t)
}

// The session is held back by a caller-chosen delay: before it arrives the
// stream is connected and announces no session; after, it is the recording.
func TestServeHoldsTheSessionBack(t *testing.T) {
	f := rcFake(t, claudetest.Step{Mode: claudetest.RCServe, SessionDelay: claudetest.Duration(time.Second)})
	tm := f.Start(t, 200, serveArgs...)
	running := tr(t, claudetest.FixtureServeRunning)
	early, err := tm.WaitFor(settle, []byte("Connected"))
	if err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	early = tm.Output()
	if bytes.Contains(early, []byte(recordedSession)) || !bytes.HasPrefix(running, early) {
		t.Fatalf("before the delay: %d bytes, the session already announced or not the recording", len(early))
	}
	out, err := tm.WaitOutput(settle, reaches(running))
	if err != nil || !bytes.Equal(out, running) {
		t.Fatalf("after the delay: %v: %s", err, diverges(out, running))
	}
	if !bytes.Contains(out, []byte(recordedSession)) {
		t.Fatal("after the delay: the recorded session is not announced")
	}
}

// A SIGTERM that lands before the fake has written all it holds still ends in
// a recording, byte for byte, and exit 0: env-status-block, the one stream
// the corpus has a SIGTERM in. It is never a silent exit, and never a
// shutdown of a session the stream has not announced. Each early case proves it was early from what had
// arrived when it signalled; the held ones hold for a minute, so the SIGTERM
// wins deterministically. The control signals while serving.
func TestServeEarlySIGTERMIsStillTheRecording(t *testing.T) {
	running := tr(t, claudetest.FixtureServeRunning)
	whole := tr(t, claudetest.FixtureServe)
	const envID = "env_01SWWUTySnsAEuAGMd6azA24"
	held := claudetest.Duration(time.Minute)
	contains := func(s string) func([]byte) bool {
		return func(b []byte) bool { return bytes.Contains(b, []byte(s)) }
	}
	for _, c := range []struct {
		name  string
		step  claudetest.Step
		pace  claudetest.Pace
		until func([]byte) bool // signal once the output satisfies this
		early func([]byte) bool // what had arrived then shows the signal was early
	}{
		// The session held back: signalled once connected, before it.
		{"session held back", claudetest.Step{Mode: claudetest.RCServe, SessionDelay: held}, claudetest.Pace{},
			contains("Connected"), func(b []byte) bool { return !bytes.Contains(b, []byte("Session started")) }},
		// Paced, no hold: signalled once the
		// environment has registered, while the startup is still being
		// written — less than half of it has arrived.
		{"mid-write", claudetest.Step{Mode: claudetest.RCServe}, claudetest.Pace{Chunk: 16, Delay: claudetest.Duration(2 * time.Millisecond)},
			contains(envID), func(b []byte) bool { return len(b) < len(running)/2 }},
		{"second session held back", claudetest.Step{Mode: claudetest.RCServeDelayedSession, SessionDelay: held}, claudetest.Pace{},
			reaches(running), func(b []byte) bool { return !bytes.Contains(b, []byte("SYNTHETICDELAYED")) }},
		{"control: serving", claudetest.Step{Mode: claudetest.RCServe}, claudetest.Pace{},
			reaches(running), func([]byte) bool { return true }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := claudetest.Install(t, claudetest.Script{Pace: c.pace, RemoteControl: []claudetest.Step{c.step}})
			tm := f.Start(t, 200, serveArgs...)
			at, err := tm.WaitOutput(settle, c.until)
			if err != nil {
				t.Fatal(err)
			}
			if err := tm.Signal(syscall.SIGTERM); err != nil {
				t.Fatal(err)
			}
			if !c.early(at) {
				t.Fatalf("signalled too late to test an early SIGTERM (%d bytes had arrived)", len(at))
			}
			exited, rc, out := tm.Wait(settle)
			if !exited || rc != 0 {
				t.Fatalf("after SIGTERM: exited %v rc %d", exited, rc)
			}
			if !bytes.Equal(out, whole) {
				t.Fatalf("not env-status-block: %s", diverges(out, whole))
			}
			f.NoViolations(t)
		})
	}
}

func TestServeDelayedSecondSessionIsTheFixture(t *testing.T) {
	f := rcFake(t, claudetest.Step{Mode: claudetest.RCServeDelayedSession, SessionDelay: claudetest.Duration(300 * time.Millisecond)})
	tm := f.Start(t, 200, serveArgs...)
	want := tr(t, claudetest.FixtureDelayedSession)
	out, err := tm.WaitOutput(settle, reaches(want))
	if err != nil || !bytes.Equal(out, want) {
		t.Fatalf("%v: %s", err, diverges(out, want))
	}
	tm.Signal(syscall.SIGTERM)
	if exited, rc, _ := tm.Wait(settle); !exited || rc != 0 {
		t.Fatalf("SIGTERM: exited %v rc %d", exited, rc)
	}
}

// A keystroke to a serving remote-control is a command, and the fake reports
// one. Control: no write, no complaint.
func TestServeReportsInput(t *testing.T) {
	for _, write := range []bool{false, true} {
		f := rcFake(t, claudetest.Step{Mode: claudetest.RCServe})
		tm := f.Start(t, 200, serveArgs...)
		if _, err := tm.WaitFor(settle, []byte("Capacity")); err != nil {
			t.Fatal(err)
		}
		if write {
			tm.Write([]byte("w"))
			if !awaitViolation(t, f) {
				t.Fatal("a keystroke to a serving remote-control went unreported")
			}
			continue
		}
		time.Sleep(300 * time.Millisecond)
		if got := len(f.Violations(t)); got != 0 {
			t.Fatalf("no write, yet %d violations", got)
		}
	}
}

// awaitViolation polls the fake's log for a complaint, up to settle.
func awaitViolation(t *testing.T, f *claudetest.Fake) bool {
	t.Helper()
	for deadline := time.Now().Add(settle); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if len(f.Violations(t)) > 0 {
			return true
		}
	}
	return false
}

// Serving needs a PTY; over a pipe the fake refuses and says why, rather than
// quietly replaying a stream the real binary would not have written.
func TestServeRequiresAPTY(t *testing.T) {
	f := rcFake(t, claudetest.Step{Mode: claudetest.RCServe})
	cmd := f.Command(serveArgs...)
	out, _ := cmd.CombinedOutput()
	if cmd.ProcessState.ExitCode() != 2 || !strings.Contains(string(out), "needs a PTY") {
		t.Fatalf("over a pipe: exit %d, %q", cmd.ProcessState.ExitCode(), out)
	}
	if v := f.Violations(t); len(v) != 1 {
		t.Fatalf("violations: %+v", v)
	}
}

// --- auth status ------------------------------------------------------------

func TestAuthStatusShapes(t *testing.T) {
	root := claudetest.CorpusRoot(t)
	for _, shape := range []string{"absent", "valid", "expired", "blanked"} {
		f := claudetest.Install(t, claudetest.Script{AuthStatus: &claudetest.AuthStatus{Shape: shape}})
		out, err := f.Command("auth", "status", "--json").Output()
		want, _ := os.ReadFile(filepath.Join(root, "authstatus", shape+".json"))
		if err != nil || !bytes.Equal(out, want) {
			t.Errorf("%s: %v %q", shape, err, out)
		}
	}
	f := claudetest.Install(t, claudetest.Script{AuthStatus: &claudetest.AuthStatus{Shape: "valid"}})
	if err := f.Command("auth", "status").Run(); err == nil {
		t.Error("auth status without --json was answered; only the JSON form is recorded")
	}
}

// Unscripted argv is a violation and an exit 2, never a guess.
func TestUnscriptedCommandIsRefused(t *testing.T) {
	f := claudetest.Install(t, claudetest.Script{})
	for _, args := range [][]string{{"doctor"}, {"auth", "login"}, {"remote-control"}} {
		cmd := f.Command(args...)
		if err := cmd.Run(); err == nil || cmd.ProcessState.ExitCode() != 2 {
			t.Errorf("%v: %v", args, err)
		}
	}
	if n := len(f.Violations(t)); n != 3 {
		t.Fatalf("%d violations for three unscripted commands", n)
	}
	// Control: a scripted one is answered.
	g := claudetest.Install(t, claudetest.Script{AuthStatus: &claudetest.AuthStatus{Shape: "absent"}})
	if err := g.Command("auth", "status", "--json").Run(); err != nil {
		t.Fatal(err)
	}
}

// A PTY read can end anywhere, so a paced stream is read at every prefix:
// each arrives as a prefix of its recording at every read. The control is
// the end of each stream, where the whole recording must appear.
func TestEveryReadOfAPacedStreamIsAPrefix(t *testing.T) {
	pace := claudetest.Pace{Chunk: 1, Delay: claudetest.Duration(100 * time.Microsecond)}

	f := claudetest.Install(t, claudetest.Script{Pace: pace, Login: &claudetest.Login{Mode: claudetest.LoginTimeout}})
	tm := f.Start(t, 1000, "auth", "login", "--claudeai")
	full := tr(t, claudetest.FixtureLoginPrompt)
	reads := 0
	if _, err := tm.WaitOutput(settle, func(b []byte) bool {
		reads++
		if !bytes.HasPrefix(full, b) {
			t.Fatalf("after %d bytes the stream is not a prefix of the recording", len(b))
		}
		return bytes.Equal(b, full)
	}); err != nil {
		t.Fatal(err)
	}
	if reads < 100 {
		t.Fatalf("only %d reads: the stream was not paced", reads)
	}

	g := claudetest.Install(t, claudetest.Script{Pace: pace, RemoteControl: []claudetest.Step{{Mode: claudetest.RCServe}}})
	tm = g.Start(t, 200, serveArgs...)
	running := tr(t, claudetest.FixtureServeRunning)
	if _, err := tm.WaitOutput(settle, func(b []byte) bool {
		if !bytes.HasPrefix(running, b) {
			t.Fatalf("after %d bytes the serve is not a prefix of the recording", len(b))
		}
		return bytes.Equal(b, running)
	}); err != nil {
		t.Fatal(err)
	}
}
