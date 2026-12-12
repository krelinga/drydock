//go:build linux

package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	neturl "net/url"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"golang.org/x/net/websocket"

	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/web"
)

const testToken = "0123456789abcdef0123456789abcdef"

// newTest serves a Server whose only program is prog, under sh.
func newTest(t *testing.T, clock sys.Clock, prog string, mod func(*Config)) (*Server, *httptest.Server) {
	t.Helper()
	cfg := Config{Cols: 40, Rows: 10, Dir: t.TempDir(), TempDir: t.TempDir(), CSP: "drydock", Token: testToken,
		Clock: clock, NoClaude: true, extra: func() *exec.Cmd { return exec.Command("sh", "-c", prog) }}
	if mod != nil {
		mod(&cfg)
	}
	s := NewServer(cfg)
	hs := httptest.NewServer(s.Handler())
	t.Cleanup(func() { hs.Close(); s.Close("test end") })
	return s, hs
}

// do sends a request as the page would: a POST carries its own origin.
func do(t *testing.T, method, url, token, body string) int {
	t.Helper()
	h := http.Header{}
	if method == http.MethodPost {
		u, _ := neturl.Parse(url)
		h.Set("Origin", u.Scheme+"://"+u.Host)
	}
	return doWith(t, method, url, token, body, h)
}

func doWith(t *testing.T, method, url, token, body string, h http.Header) int {
	t.Helper()
	req, _ := http.NewRequest(method, url, strings.NewReader(body))
	for k, v := range h {
		req.Header[k] = v
	}
	if token != "" {
		req.Header.Set(tokenHeader, token)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	resp, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return 200 // a stream that stayed open: it was let in
		}
		t.Fatal(err)
	}
	resp.Body.Close()
	return resp.StatusCode
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func eventually(t *testing.T, what string, f func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if f() {
			return
		}
	}
	t.Fatalf("timed out waiting for %s", what)
}

// Every route that reaches the PTY refuses a missing or wrong token, and the
// same request with the right one is let in (the positive control). The
// page itself needs none: it holds nothing until the fragment's token is
// presented.
func TestTokenRequired(t *testing.T) {
	_, hs := newTest(t, sys.RealClock{}, "exec sleep 600", nil)
	routes := []struct{ method, path, body string }{
		{"GET", "/api/info", ""},
		{"POST", "/api/start", `{"mode":"test"}`},
		{"POST", "/api/input", `{"key":"enter"}`},
		{"POST", "/api/resize", `{"cols":50,"rows":12}`},
	}
	for _, r := range routes {
		for _, tok := range []string{"", "wrong", strings.ToUpper(testToken)} {
			if got := do(t, r.method, hs.URL+r.path, tok, r.body); got != http.StatusForbidden {
				t.Errorf("%s %s with token %q: %d, want 403", r.method, r.path, tok, got)
			}
		}
		if got := do(t, r.method, hs.URL+r.path, testToken, r.body); got == http.StatusForbidden || got >= 400 {
			t.Errorf("%s %s with the token: %d (positive control)", r.method, r.path, got)
		}
	}
	// The screen stream: refused at once without the token; held open with it.
	if got := do(t, "GET", hs.URL+"/api/screen", "", ""); got != http.StatusForbidden {
		t.Errorf("screen without token: %d", got)
	}
	if got := do(t, "GET", hs.URL+"/api/screen", testToken, ""); got != http.StatusOK {
		t.Errorf("screen with token: %d", got)
	}
	if got := do(t, "GET", hs.URL+"/", "", ""); got != http.StatusOK {
		t.Errorf("the page: %d", got)
	}

	// The websocket: the token is its first message.
	wsURL := "ws" + strings.TrimPrefix(hs.URL, "http") + "/ws"
	for _, c := range []struct {
		tok  string
		want string
	}{{"wrong", "forbidden"}, {testToken, "reset"}} {
		ws, err := websocket.Dial(wsURL, "", hs.URL)
		if err != nil {
			t.Fatal(err)
		}
		websocket.Message.Send(ws, c.tok)
		var m string
		if err := websocket.Message.Receive(ws, &m); err != nil {
			t.Fatalf("ws %q: %v", c.tok, err)
		}
		if !strings.Contains(m, `"type":"`+c.want+`"`) {
			t.Errorf("ws with %q: first message %s, want %s", c.tok, m, c.want)
		}
		if c.want == "forbidden" {
			if err := websocket.Message.Receive(ws, &m); err == nil {
				t.Errorf("ws with a wrong token stayed open: %s", m)
			}
		}
		ws.Close()
	}
}

// A child's output reaches both renderers; input reaches the child; and
// shutting down kills it and what it started, through the process group.
func TestSpawnStreamKill(t *testing.T) {
	// The grandchild ignores SIGHUP, as a daemonising tool might, so only the
	// process group's SIGKILL can end it once the child has gone.
	s, hs := newTest(t, sys.RealClock{}, `(trap '' HUP; exec sleep 600) & echo "GRANDCHILD=$!"; read line; echo "GOT:$line"; wait`, nil)
	if err := s.Start("test"); err != nil {
		t.Fatal(err)
	}

	// The websocket gets raw bytes.
	ws, err := websocket.Dial("ws"+strings.TrimPrefix(hs.URL, "http")+"/ws", "", hs.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	websocket.Message.Send(ws, testToken)
	var raw strings.Builder
	for !strings.Contains(raw.String(), "GRANDCHILD=") {
		var b []byte
		if err := websocket.Message.Receive(ws, &b); err != nil {
			t.Fatalf("ws: %v (so far %q)", err, raw.String())
		}
		raw.Write(b)
	}

	// The server renderer's stream gets rendered rows, and a line typed
	// into the input route reaches the child.
	req, _ := http.NewRequest("GET", hs.URL+"/api/screen", nil)
	req.Header.Set(tokenHeader, testToken)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	resp, err := http.DefaultClient.Do(req.WithContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if do(t, "POST", hs.URL+"/api/input", testToken, `{"line":"hello"}`) != http.StatusNoContent {
		t.Fatal("input refused")
	}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	var text string
	for sc.Scan() {
		l := sc.Text()
		if !strings.HasPrefix(l, "data: ") {
			continue
		}
		var f frame
		if err := json.Unmarshal([]byte(l[6:]), &f); err != nil {
			t.Fatal(err)
		}
		var b strings.Builder
		for _, line := range f.Screen.Lines {
			for _, r := range line {
				b.WriteString(r[0].(string))
			}
			b.WriteByte('\n')
		}
		text = b.String()
		if strings.Contains(text, "GOT:hello") {
			break
		}
	}
	if !strings.Contains(text, "GOT:hello") {
		t.Fatalf("the server renderer never showed the echoed line:\n%s", text)
	}
	m := regexp.MustCompile(`GRANDCHILD=(\d+)`).FindStringSubmatch(text)
	if m == nil {
		t.Fatalf("no grandchild pid on screen:\n%s", text)
	}
	grandchild, _ := strconv.Atoi(m[1])
	s.mu.Lock()
	pid := s.child.cmd.Process.Pid
	s.mu.Unlock()
	if !alive(pid) || !alive(grandchild) {
		t.Fatal("the child and its grandchild should be running before the stop (positive control)")
	}

	s.Close("test")
	if alive(pid) {
		t.Errorf("child %d survived Close", pid)
	}
	eventually(t, "the grandchild to go", func() bool { return !alive(grandchild) })
}

// With no input for Idle, the server shuts down; input before then defers it.
func TestIdleExit(t *testing.T) {
	clock := sys.NewFakeClock(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	s, hs := newTest(t, clock, "exec sleep 600", func(c *Config) { c.Idle = 10 * time.Minute })
	if err := s.Start("test"); err != nil {
		t.Fatal(err)
	}
	waiting := func() {
		eventually(t, "the idle timer", func() bool { return clock.WaitingFor(10*time.Minute) > 0 || clock.Waiting() > 0 })
	}
	done := func() bool {
		select {
		case <-s.Done():
			return true
		default:
			return false
		}
	}

	waiting()
	clock.Advance(9 * time.Minute)
	if do(t, "POST", hs.URL+"/api/input", testToken, `{"key":"enter"}`) != http.StatusNoContent {
		t.Fatal("input refused")
	}
	clock.Advance(time.Minute) // ten minutes since start, one since the input
	time.Sleep(50 * time.Millisecond)
	if done() {
		t.Fatal("shut down although there was input a minute ago (the control)")
	}
	s.mu.Lock()
	pid := s.child.cmd.Process.Pid
	s.mu.Unlock()

	waiting()
	clock.Advance(9 * time.Minute)
	eventually(t, "the idle shutdown", done)
	if s.Why() != "idle" {
		t.Fatalf("why: %q", s.Why())
	}
	eventually(t, "the child to go", func() bool { return !alive(pid) })
}

// Once no page has been connected for Grace, the child is killed; a page
// that comes back in time keeps it.
func TestGraceKillsUnwatchedChild(t *testing.T) {
	clock := sys.NewFakeClock(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
	s, _ := newTest(t, clock, "exec sleep 600", func(c *Config) { c.Grace = time.Minute })
	if err := s.Start("test"); err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	c := s.child
	s.mu.Unlock()
	exited := func() bool {
		select {
		case <-c.exited:
			return true
		default:
			return false
		}
	}

	s.viewerJoin()
	s.viewerLeave()
	eventually(t, "the grace timer", func() bool { return clock.Waiting() > 0 })
	s.viewerJoin() // back before the grace ran out
	clock.Advance(time.Minute)
	time.Sleep(50 * time.Millisecond)
	if exited() {
		t.Fatal("killed although a viewer came back (the control)")
	}

	s.viewerLeave()
	eventually(t, "the grace timer", func() bool { return clock.Waiting() > 0 })
	clock.Advance(time.Minute)
	// The kill's SIGHUP ends sleep at once; killWait is on the fake clock.
	eventually(t, "the unwatched child to be killed", exited)
}

// A browser on another origin is refused even with the token; the page's own
// origin, direct or through the preview proxy (X-Forwarded-Host), is let in.
func TestOriginChecked(t *testing.T) {
	s, hs := newTest(t, sys.RealClock{}, "exec sleep 600", nil)
	if err := s.Start("test"); err != nil {
		t.Fatal(err)
	}
	self := hs.URL // http://127.0.0.1:<port>
	hdr := func(kv ...string) http.Header {
		h := http.Header{}
		for i := 0; i < len(kv); i += 2 {
			h.Add(kv[i], kv[i+1])
		}
		return h
	}
	cases := []struct {
		name   string
		method string
		h      http.Header
		want   int
	}{
		{"POST, own origin (control)", "POST", hdr("Origin", self), http.StatusNoContent},
		{"POST, no Origin", "POST", hdr(), http.StatusForbidden},
		{"POST, other origin", "POST", hdr("Origin", "https://evil.example"), http.StatusForbidden},
		{"POST, Origin twice", "POST", hdr("Origin", self, "Origin", self), http.StatusForbidden},
		{"POST via proxy, preview host (control)", "POST", hdr("X-Forwarded-Host", "a1.preview.example", "Origin", "https://a1.preview.example"), http.StatusNoContent},
		{"POST via proxy, sibling preview host", "POST", hdr("X-Forwarded-Host", "a1.preview.example", "Origin", "https://b2.preview.example"), http.StatusForbidden},
		{"POST via proxy, Host's origin", "POST", hdr("X-Forwarded-Host", "a1.preview.example", "Origin", self), http.StatusForbidden},
		{"GET, no Origin (control)", "GET", hdr(), http.StatusOK},
		{"GET, other origin", "GET", hdr("Origin", "https://evil.example"), http.StatusForbidden},
	}
	for _, c := range cases {
		url, body := hs.URL+"/api/input", `{"key":"enter"}`
		if c.method == "GET" {
			url, body = hs.URL+"/api/info", ""
		}
		if got := doWith(t, c.method, url, testToken, body, c.h); got != c.want {
			t.Errorf("%s: %d, want %d", c.name, got, c.want)
		}
	}

	wsURL := "ws" + strings.TrimPrefix(hs.URL, "http") + "/ws"
	if ws, err := websocket.Dial(wsURL, "", "https://evil.example"); err == nil {
		ws.Close()
		t.Error("a websocket from another origin was accepted")
	}
	ws, err := websocket.Dial(wsURL, "", self)
	if err != nil {
		t.Fatalf("a websocket from the page's own origin (control): %v", err)
	}
	ws.Close()
}

func TestRelaxedCSPRelaxes(t *testing.T) {
	p, err := relaxedCSP()
	if err != nil {
		t.Fatal(err)
	}
	if p == web.CSP || !strings.Contains(p, "style-src 'self' 'unsafe-inline';") {
		t.Fatalf("relaxed is not a relaxation of web.CSP: %q", p)
	}
	s := &Server{cfg: Config{CSP: "drydock"}}
	if s.csp() != web.CSP {
		t.Fatal("the default is not web.CSP")
	}
}

// Two Starts at once must leave one child, and Close must reach it: without
// startMu, the second Start installed a child while the first was still
// stopping the old one, and the first then overwrote it, leaving an orphan
// in its own session.
func TestOverlappingStartsLeaveNoOrphan(t *testing.T) {
	var mu sync.Mutex
	var cmds []*exec.Cmd
	s, _ := newTest(t, sys.RealClock{}, "", func(c *Config) {
		c.extra = func() *exec.Cmd {
			// Ignores SIGHUP, so each stop takes killWait: the window.
			cmd := exec.Command("sh", "-c", "trap '' HUP; echo READY; exec sleep 600")
			mu.Lock()
			cmds = append(cmds, cmd)
			mu.Unlock()
			return cmd
		}
	})
	pids := func() []int {
		mu.Lock()
		defer mu.Unlock()
		var out []int
		for _, c := range cmds {
			if c.Process != nil {
				out = append(out, c.Process.Pid)
			}
		}
		return out
	}
	t.Cleanup(func() {
		for _, p := range pids() {
			syscall.Kill(-p, syscall.SIGKILL)
		}
	})
	if err := s.Start("test"); err != nil {
		t.Fatal(err)
	}
	// Only once the first child ignores SIGHUP is the stop slow enough to
	// open the window every time.
	eventually(t, "the first child to ignore SIGHUP", func() bool {
		s.mu.Lock()
		scr := s.screen
		s.mu.Unlock()
		return strings.Contains(scr.Text(), "READY")
	})
	var wg sync.WaitGroup
	for i := 0; i < 2; i++ {
		wg.Add(1)
		go func() { defer wg.Done(); s.Start("test") }()
	}
	wg.Wait()
	if n := len(pids()); n != 3 {
		t.Fatalf("%d children started, want 3", n)
	}
	running := 0
	for _, p := range pids() {
		if alive(p) {
			running++
		}
	}
	if running == 0 {
		t.Fatal("nothing running after the Starts (the control)")
	}
	s.Close("test")
	for _, p := range pids() {
		eventually(t, "every child to be gone after Close", func() bool { return !alive(p) })
	}
}

// A Close that lands while a Start is spawning leaves nothing running.
func TestCloseDuringStart(t *testing.T) {
	var cmd *exec.Cmd
	var s *Server
	s, _ = newTest(t, sys.RealClock{}, "", func(c *Config) {
		c.extra = func() *exec.Cmd {
			s.Close("test") // after Start's done check, before the install
			cmd = exec.Command("sh", "-c", "exec sleep 600")
			return cmd
		}
	})
	t.Cleanup(func() {
		if cmd != nil && cmd.Process != nil {
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
	})
	if err := s.Start("test"); err == nil {
		t.Fatal("a Start that Close overtook succeeded")
	}
	if cmd == nil || cmd.Process == nil {
		t.Fatal("the child was never started (the control)")
	}
	eventually(t, "the child spawned during Close to be gone", func() bool { return !alive(cmd.Process.Pid) })
}
