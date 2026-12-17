package server

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/claudetest"
	"github.com/krelinga/drydock/internal/events"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/terminal"
)

// fakeSignIn is the sign-in terminal's launcher for the component tier:
// fakeclaude's plain interactive `claude` on the relay's PTY — a synthetic
// first run around the recorded login, started
// through subproc with its environment replaced. The container half (the
// argv, the label) is internal/login's own tests'.
type fakeSignIn struct {
	fake    *claudetest.Fake
	cfgDir  string
	removed atomic.Int32
}

func (f *fakeSignIn) Launch(_ context.Context, id, ws string, cols, rows int) (*terminal.Proc, error) {
	r := subproc.Exec{Resolver: subproc.FixedResolver{"claude": f.fake.Path}}
	return terminal.StartProc(r, subproc.Cmd{Name: "claude",
		Env: []string{"CLAUDE_CONFIG_DIR=" + f.cfgDir, "HOME=" + f.cfgDir}}, cols, rows)
}

func (f *fakeSignIn) Remove(context.Context, string, bool) error { f.removed.Add(1); return nil }

// termWS is the workspace the rig's sign-ins are opened on. No row has it:
// the fake launcher reads none, and the check the sign-in's end asks for
// finds nothing to check, which only logs.
const termWS = "01JG0TERMAAAAAAAAAAAAAAAAA"

type termRig struct {
	r       *running
	dir     string
	fake    *claudetest.Fake
	l       *fakeSignIn
	cookie  string
	logged  func() string
	ended   chan string // the workspace each ended terminal named
	heardMu sync.Mutex
	heard   bytes.Buffer // every response but the screen stream
	urls    []string
}

func newTermRig(t *testing.T, good string) *termRig {
	t.Helper()
	dir := t.TempDir()
	cfg := testConfig(t, dir)
	srv, err := New(context.Background(), cfg, sys.Production())
	if err != nil {
		t.Fatal(err)
	}
	fake := claudetest.Install(t, claudetest.Script{
		StateDir:    filepath.Join(dir, "fake-state"),
		Login:       &claudetest.Login{Mode: claudetest.LoginAnswer, AcceptSHA256: claudetest.CodeSHA256(good)},
		Interactive: true,
	})
	cfgDir := filepath.Join(dir, "claude-config")
	os.MkdirAll(cfgDir, 0o700)
	l := &fakeSignIn{fake: fake, cfgDir: cfgDir}
	srv.Terminals.Launchers = map[terminal.Kind]terminal.Launcher{terminal.KindSignIn: l, "second": l}
	var logMu sync.Mutex
	var logged bytes.Buffer
	srv.Terminals.Logf = func(f string, a ...any) { logMu.Lock(); fmt.Fprintf(&logged, f+"\n", a...); logMu.Unlock() }
	// The server's own end hook — the sign-in's check — still runs; the
	// rig records which workspace each end named.
	onEnd := srv.Terminals.OnEnd
	ended := make(chan string, 8)
	srv.Terminals.OnEnd = func(ctx context.Context, v terminal.View) {
		onEnd(ctx, v)
		if v.WorkspaceID != nil {
			select {
			case ended <- *v.WorkspaceID:
			default:
			}
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	srv.claudeImage.Run = refuseImageBuild{} // boot's image warm only logs
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() { cancel(); <-done })
	r := &running{cfg: cfg, srv: srv, client: unixClient(cfg.APISocket)}
	return &termRig{r: r, dir: dir, fake: fake, l: l, ended: ended, cookie: r.signIn(t),
		logged: func() string { logMu.Lock(); defer logMu.Unlock(); return logged.String() }}
}

// call sends q as the rig's operator (Origin on every mutation) and keeps
// what came back for the sweep.
func (g *termRig) call(t *testing.T, q req) (int, []byte) {
	t.Helper()
	if q.cookie == "" {
		q.cookie = g.cookie
	}
	if q.method != "GET" && q.origin == "" {
		q.origin = uiOrigin
	}
	g.urls = append(g.urls, q.path)
	resp := g.r.do(t, q)
	b, _ := io.ReadAll(resp.Body)
	g.heardMu.Lock()
	g.heard.Write(b)
	g.heardMu.Unlock()
	return resp.StatusCode, b
}

func (g *termRig) open(t *testing.T, cookie string) string {
	t.Helper()
	code, b := g.call(t, req{method: "POST", path: "/api/terminals", cookie: cookie, body: `{"kind":"signin","workspace_id":"` + termWS + `","cols":80,"rows":24}`})
	var v struct {
		TerminalID string `json:"terminal_id"`
	}
	json.Unmarshal(b, &v)
	if code != http.StatusAccepted || !terminal.ValidID(v.TerminalID) {
		t.Fatalf("open = %d %s", code, b)
	}
	return v.TerminalID
}

// screen is one open screen stream: its frames, as they arrive.
type screen struct {
	status int
	frames chan terminal.Frame
	cancel context.CancelFunc
	header http.Header
}

func (g *termRig) screen(t *testing.T, id, cookie string) *screen {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	hr, _ := http.NewRequestWithContext(ctx, "GET", "http://socket/api/terminals/"+id+"/screen", nil)
	hr.Host = uiHost
	hr.AddCookie(&http.Cookie{Name: "__Host-drydock", Value: cookie})
	resp, err := g.r.client.Do(hr)
	if err != nil {
		t.Fatal(err)
	}
	s := &screen{status: resp.StatusCode, frames: make(chan terminal.Frame, 1024), cancel: cancel, header: resp.Header}
	go func() {
		defer close(s.frames)
		defer resp.Body.Close()
		sc := bufio.NewScanner(resp.Body)
		sc.Buffer(make([]byte, 4<<20), 4<<20)
		for sc.Scan() {
			if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
				var f terminal.Frame
				if json.Unmarshal([]byte(d), &f) == nil {
					s.frames <- f
				}
			}
		}
	}()
	return s
}

func frameText(f terminal.Frame) string {
	if f.Screen == nil {
		return ""
	}
	var b strings.Builder
	for _, l := range f.Screen.Lines {
		for _, r := range l {
			b.WriteString(r[0].(string))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func hrefs(f terminal.Frame) []string {
	if f.Screen == nil {
		return nil
	}
	var out []string
	for _, st := range f.Screen.Styles {
		if st.Href != "" {
			out = append(out, st.Href)
		}
	}
	return out
}

func (s *screen) until(t *testing.T, what string, ok func(terminal.Frame) bool) terminal.Frame {
	t.Helper()
	deadline := time.After(15 * time.Second)
	var last terminal.Frame
	for {
		select {
		case f, open := <-s.frames:
			if !open {
				t.Fatalf("the stream ended before %s: %+v\n%s", what, last.Terminal, frameText(last))
			}
			last = f
			if ok(f) {
				return f
			}
		case <-deadline:
			t.Fatalf("never %s:\n%s", what, frameText(last))
		}
	}
}

// TestSignInTerminalEndToEnd is *Sign in* through the real gate, socket,
// routes and event stream, with fakeclaude's recorded login on the relay's
// PTY in place of the container: the open, its audit event, the screen
// stream (no-store, the opener's alone), a wrong code typed and refused, the
// right one accepted, the program's own exit ending the relay, and the
// identity watch's check that follows.
//
// Then the canary sweep (testing §4.2) over every sink but the screen
// itself, which is the program's to show: every other response, the event
// stream's transcript, every file under the temp root (the database and its
// WAL included), the service log, every request URL and every process's
// argv. The positive controls: fakeclaude confirms both codes arrived, by
// hash; and the sweep finds the terminal's id in the database and the
// responses.
func TestSignInTerminalEndToEnd(t *testing.T) {
	rnd := func() string { b := make([]byte, 16); rand.Read(b); return hex.EncodeToString(b) }
	good := "cnryGOOD" + rnd() + "#cnryGSTATE" + rnd()
	bad := "cnryBAD" + rnd() + "#cnryBSTATE" + rnd()
	g := newTermRig(t, good)

	// The event stream, transcribed for the sweep.
	evs := g.r.record(t, req{cookie: g.cookie})

	if code, _ := g.call(t, req{method: "POST", path: "/api/terminals", origin: "https://evil.example", body: `{"kind":"signin"}`}); code != http.StatusForbidden {
		t.Errorf("open from another origin = %d", code)
	}
	for _, body := range []string{`{"kind":"shell"}`, `{"kind":"signin","x":1}`, `not json`, `{"kind":"signin","cols":80,"rows":24}`,
		`{"kind":"signin","workspace_id":"` + termWS + `","cols":5,"rows":24}`} {
		if code, _ := g.call(t, req{method: "POST", path: "/api/terminals", body: body}); code != http.StatusBadRequest {
			t.Errorf("open %s = %d; want 400", body, code)
		}
	}
	id := g.open(t, "")
	code, b := g.call(t, req{method: "POST", path: "/api/terminals", body: `{"kind":"signin","workspace_id":"` + termWS + `"}`})
	if code != http.StatusConflict || !strings.Contains(string(b), `"in_progress"`) || !strings.Contains(string(b), id) {
		t.Errorf("a second open = %d %s; want 409 in_progress naming the open one", code, b)
	}

	// Another device: the stream and the input are not its; End would be.
	other := g.r.signInAgain(t)
	if s := g.screen(t, id, other); s.status != http.StatusNotFound {
		t.Errorf("another session's screen = %d", s.status)
	}
	if code, _ := g.call(t, req{method: "POST", path: "/api/terminals/" + id + "/input?type=line", cookie: other, body: bad}); code != http.StatusNotFound {
		t.Errorf("another session's input = %d", code)
	}

	s := g.screen(t, id, g.cookie)
	if s.status != http.StatusOK || s.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("screen = %d %q", s.status, s.header.Get("Cache-Control"))
	}
	s.until(t, "the style choice", func(f terminal.Frame) bool { return strings.Contains(frameText(f), "Choose the text style") })
	if code, _ := g.call(t, req{method: "POST", path: "/api/terminals/" + id + "/input?key=enter"}); code != http.StatusNoContent {
		t.Fatalf("Enter = %d", code)
	}
	s.until(t, "the login-method choice", func(f terminal.Frame) bool { return strings.Contains(frameText(f), "Select login method") })
	if code, _ := g.call(t, req{method: "POST", path: "/api/terminals/" + id + "/input?key=enter"}); code != http.StatusNoContent {
		t.Fatalf("Enter = %d", code)
	}
	f := s.until(t, "the authorize link", func(f terminal.Frame) bool {
		for _, h := range hrefs(f) {
			if strings.HasPrefix(h, "https://claude.com/cai/oauth/authorize?") {
				return true
			}
		}
		return false
	})
	if f.Terminal.ID != id || f.Terminal.State != terminal.Running {
		t.Errorf("frame: %+v", f.Terminal)
	}

	inputPath := "/api/terminals/" + id + "/input"
	if code, _ := g.r.do(t, req{method: "POST", path: inputPath + "?type=line", cookie: g.cookie, body: bad}).StatusCode, 0; code != http.StatusForbidden {
		t.Errorf("input without Origin = %d", code)
	}
	for _, q := range []string{"", "?type=line&key=up", "?type=both", "?key=up&key=down", "?type=text"} {
		if code, _ := g.call(t, req{method: "POST", path: inputPath + q}); code != http.StatusBadRequest {
			t.Errorf("input %q = %d; want 400", q, code)
		}
	}
	if code, _ := g.call(t, req{method: "POST", path: inputPath + "?key=f13"}); code != http.StatusBadRequest {
		t.Errorf("an unknown key = %d", code)
	}
	if code, _ := g.call(t, req{method: "POST", path: "/api/terminals/" + id + "/resize", body: `{"cols":100,"rows":30}`}); code != http.StatusNoContent {
		t.Errorf("resize = %d", code)
	}
	if code, _ := g.call(t, req{method: "POST", path: inputPath + "?type=line", body: bad}); code != http.StatusNoContent {
		t.Fatalf("a wrong code = %d", code)
	}
	s.until(t, "the wrong code refused", func(f terminal.Frame) bool { return strings.Contains(frameText(f), "Invalid code") })
	// argv while the program still runs: the code went in through the PTY,
	// never a process's arguments. The control: fakeclaude's own argv is
	// found by the same walk (plain `claude`, no arguments).
	var running bool
	procs, _ := os.ReadDir("/proc")
	for _, d := range procs {
		b, err := os.ReadFile(filepath.Join("/proc", d.Name(), "cmdline"))
		if err != nil {
			continue
		}
		if bytes.Equal(b, []byte("claude\x00")) {
			running = true
		}
		x, y, _ := strings.Cut(bad, "#")
		for _, part := range []string{bad, x, y} {
			if bytes.Contains(b, []byte(part)) {
				t.Errorf("a typed code is in /proc/%s/cmdline", d.Name())
			}
		}
	}
	if !running {
		t.Error("control: fakeclaude's argv is in no /proc/*/cmdline while it runs")
	}
	if code, _ := g.call(t, req{method: "POST", path: inputPath + "?type=line", body: good}); code != http.StatusNoContent {
		t.Fatalf("the right code = %d", code)
	}
	s.until(t, "the prompt after the login", func(f terminal.Frame) bool { return strings.Contains(frameText(f), "synthetic prompt") })
	if code, _ := g.call(t, req{method: "POST", path: inputPath + "?type=line", body: "/exit"}); code != http.StatusNoContent {
		t.Fatalf("/exit = %d", code)
	}
	end := s.until(t, "the end", func(f terminal.Frame) bool { return f.Terminal.State == terminal.Ended })
	if end.Screen != nil || end.Terminal.Reason == nil || *end.Terminal.Reason != terminal.ReasonExited ||
		end.Terminal.ExitCode == nil || *end.Terminal.ExitCode != 0 {
		t.Errorf("the end: %+v", end.Terminal)
	}
	if _, open := <-s.frames; open {
		t.Error("the stream went on after the end")
	}
	if g.l.removed.Load() != 1 {
		t.Errorf("removes: %d", g.l.removed.Load())
	}
	// The end reached the server's hook, naming the workspace whose check
	// it asks for (that check's verdict is TestPerWorkspaceModeEndToEnd's).
	evs.waitFor(t, string(events.KindTerminalEnded))
	select {
	case ws := <-g.ended:
		if ws != termWS {
			t.Errorf("the end named workspace %q", ws)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the sign-in's end never reached the server's hook")
	}
	if code, _ := g.call(t, req{method: "POST", path: inputPath + "?type=text", body: "x"}); code != http.StatusNotFound {
		t.Errorf("input after the end = %d", code)
	}

	// Control: both codes reached the PTY.
	subs := claudetest.Kind(g.fake.Events(t), claudetest.EventSubmission)
	if len(subs) != 2 || subs[0].SHA256 != claudetest.CodeSHA256(bad) || subs[1].SHA256 != claudetest.CodeSHA256(good) {
		t.Fatalf("control: fakeclaude saw %+v", subs)
	}
	g.fake.NoViolations(t)

	// The sweep.
	g.r.srv.DB.DB.Exec(`PRAGMA wal_checkpoint(FULL)`)
	stream := evs.text()
	g.heardMu.Lock()
	said := g.heard.String() + stream
	g.heardMu.Unlock()
	if !strings.Contains(stream, "terminal.opened") || !strings.Contains(stream, "terminal.ended") {
		t.Fatalf("control: the transcript holds no terminal events:\n%.400s", stream)
	}
	sinks := func(needle string) []string {
		var where []string
		if strings.Contains(said, needle) {
			where = append(where, "what the server sent")
		}
		if strings.Contains(g.logged(), needle) {
			where = append(where, "the service log")
		}
		if strings.Contains(strings.Join(g.urls, "\n"), needle) {
			where = append(where, "a request URL")
		}
		filepath.WalkDir(g.dir, func(p string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Type()&fs.ModeSocket != 0 {
				return nil
			}
			if b, err := os.ReadFile(p); err == nil && bytes.Contains(b, []byte(needle)) {
				where = append(where, p)
			}
			return nil
		})
		procs, _ := os.ReadDir("/proc")
		for _, d := range procs {
			if b, err := os.ReadFile(filepath.Join("/proc", d.Name(), "cmdline")); err == nil && bytes.Contains(b, []byte(needle)) {
				where = append(where, "/proc/"+d.Name()+"/cmdline")
			}
		}
		return where
	}
	for _, c := range []string{good, bad} {
		x, y, _ := strings.Cut(c, "#")
		for _, part := range []string{c, x, y} {
			if where := sinks(part); len(where) > 0 {
				t.Errorf("a typed code is in %v", where)
			}
		}
	}
	where := strings.Join(sinks(id), "\n")
	if !strings.Contains(where, "what the server sent") || !strings.Contains(where, "drydock.db") || !strings.Contains(where, "the service log") {
		t.Errorf("control: the sweep found the terminal id only in %q", where)
	}
}

// ownerOf is the terminal owner a cookie is: its auth session's id, the
// SHA-256 of the cookie (internal/auth).
func ownerOf(cookie string) string {
	sum := sha256.Sum256([]byte(cookie))
	return hex.EncodeToString(sum[:])
}

// openAs opens a terminal of the rig's second kind for cookie's session,
// past the routes (which offer one sign-in per workspace): two
// sessions each holding one is what a sign-out's reach is measured on.
func (g *termRig) openAs(t *testing.T, cookie string) string {
	t.Helper()
	v, err := g.r.srv.Terminals.Open(context.Background(), terminal.OpenRequest{Owner: ownerOf(cookie), Kind: "second"})
	if err != nil {
		t.Fatal(err)
	}
	return v.ID
}

func (g *termRig) holds(cookie string) int { return len(g.r.srv.Terminals.Current(ownerOf(cookie))) }

// waitEnded waits for terminal.ended of id with reason on the stream.
func waitEnded(t *testing.T, evs *streamRecorder, id string, reason terminal.Reason) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		for _, line := range strings.Split(evs.text(), "\n") {
			if strings.Contains(line, string(events.KindTerminalEnded)) && strings.Contains(line, id) &&
				strings.Contains(line, `"reason":"`+string(reason)+`"`) {
				return
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("terminal %s never ended %s:\n%s", id, reason, evs.text())
		}
	}
}

// Another device may End a terminal it cannot see, and only with the UI's
// Origin. A sign-out ends the terminals its own session opened and no
// other's (the control: the other session's, still open); Sign out
// everywhere ends every one.
func TestSignInTerminalEnds(t *testing.T) {
	g := newTermRig(t, "unused#unused")
	evs := g.r.record(t, req{cookie: g.cookie})
	other := g.r.signInAgain(t)
	id := g.open(t, other)
	// The list marks the opener's own, so the UI offers View there and End
	// elsewhere.
	mine := func(cookie string) []bool {
		t.Helper()
		code, b := g.call(t, req{method: "GET", path: "/api/terminals", cookie: cookie})
		var l struct {
			Terminals []struct {
				ID   string `json:"terminal_id"`
				Mine bool   `json:"mine"`
			} `json:"terminals"`
		}
		json.Unmarshal(b, &l)
		if code != 200 {
			t.Fatalf("list = %d %s", code, b)
		}
		var out []bool
		for _, x := range l.Terminals {
			if x.ID == id {
				out = append(out, x.Mine)
			}
		}
		return out
	}
	if m := mine(other); len(m) != 1 || !m[0] {
		t.Errorf("the opener's list: %v", m)
	}
	if m := mine(g.cookie); len(m) != 1 || m[0] {
		t.Errorf("another device's list: %v", m)
	}
	if code, _ := g.call(t, req{method: "DELETE", path: "/api/terminals/" + id, origin: "https://evil.example"}); code != http.StatusForbidden {
		t.Errorf("End from another origin = %d", code)
	}
	if code, _ := g.call(t, req{method: "DELETE", path: "/api/terminals/" + id}); code != http.StatusAccepted {
		t.Errorf("End from another device = %d", code)
	}
	waitEnded(t, evs, id, terminal.ReasonClosed)

	third := g.r.signInAgain(t)
	a := g.open(t, other)
	b := g.openAs(t, third)
	if code, _ := g.call(t, req{method: "DELETE", path: "/api/auth/session", cookie: other}); code != http.StatusNoContent {
		t.Fatalf("sign out = %d", code)
	}
	waitEnded(t, evs, a, terminal.ReasonSignedOut)
	if code, _ := g.call(t, req{method: "DELETE", path: "/api/terminals/" + a}); code != http.StatusNotFound {
		t.Errorf("End after the sign-out ended it = %d", code)
	}
	if g.holds(third) != 1 {
		t.Fatalf("control: another session's terminal after one device signed out: %d", g.holds(third))
	}
	c := g.open(t, g.cookie)
	if code, _ := g.call(t, req{method: "DELETE", path: "/api/auth/sessions"}); code != http.StatusNoContent {
		t.Fatalf("sign out everywhere = %d", code)
	}
	waitEnded(t, evs, b, terminal.ReasonSignedOut)
	waitEnded(t, evs, c, terminal.ReasonSignedOut)
}

// A session ended some way the sign-out route never sees — here its row
// revoked in the store, as `drydock passwd` does from another process —
// ends its terminal at the next recheck, with no screen open; the control is
// another session's terminal, which runs on.
func TestSignInTerminalEndsWithItsSession(t *testing.T) {
	g := newTermRig(t, "unused#unused")
	g.r.srv.Terminals.Recheck = 100 * time.Millisecond
	evs := g.r.record(t, req{cookie: g.cookie})
	other := g.r.signInAgain(t)
	a := g.open(t, other)
	g.openAs(t, g.cookie)
	if err := g.r.srv.Auth.Sessions.Revoke(context.Background(), ownerOf(other)); err != nil {
		t.Fatal(err)
	}
	waitEnded(t, evs, a, terminal.ReasonSignedOut)
	time.Sleep(300 * time.Millisecond) // three rechecks
	if g.holds(g.cookie) != 1 {
		t.Errorf("control: a live session's terminal ended too")
	}
}
