//go:build linux

package main

import (
	"crypto/subtle"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/net/websocket"

	"github.com/krelinga/drydock/internal/pty"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/terminal"
	"github.com/krelinga/drydock/internal/web"
)

//go:embed static
var static embed.FS

// Config is one run's settings.
type Config struct {
	Cols, Rows int
	Dir        string // where claude and bash run
	Repo       string // the drydock checkout, for fakeclaude and its corpus
	TempDir    string // fakeclaude's binary and state; the caller removes it
	ClaudeBin  string
	AllowBash  bool
	NoClaude   bool
	CSP        string // drydock (web.CSP); relaxed or off for comparison only
	Idle       time.Duration
	Grace      time.Duration
	Token      string
	Clock      sys.Clock

	extra func() *exec.Cmd // a test's own program, offered as "test"
}

const (
	ringMax     = 256 << 10 // raw output kept for a late xterm.js
	killWait    = 2 * time.Second
	authWait    = 5 * time.Second
	enterPause  = 60 * time.Millisecond // between a line's text and its CR
	frameMin    = 66 * time.Millisecond // at most ~15 screen frames a second
	keepalive   = 20 * time.Second
	maxBody     = 64 << 10
	wsQueue     = 512
	tokenHeader = "X-Spike-Token"
)

// Server owns one PTY child at a time and its two renderers' feeds.
type Server struct {
	cfg  Config
	fake fakeBuild

	startMu   sync.Mutex // held for the whole of a Start
	mu        sync.Mutex
	child     *child
	screen    *terminal.Screen
	startErr  string
	ring      []byte
	ws        map[*wsClient]struct{}
	viewers   int
	graceGen  int
	changed   chan struct{}
	last      time.Time
	done      chan struct{}
	closeOnce sync.Once
	why       string
}

type child struct {
	name   string
	cmd    *exec.Cmd
	master *os.File
	in     chan []byte // nil entry: pause enterPause
	exited chan struct{}
	code   int
}

type wsClient struct {
	out  chan any // []byte output or a string control message
	gone chan struct{}
	once sync.Once
}

func (c *wsClient) drop() { c.once.Do(func() { close(c.gone) }) }

// NewServer returns a server with no child running; Start runs one.
func NewServer(cfg Config) *Server {
	if cfg.Clock == nil {
		cfg.Clock = sys.RealClock{}
	}
	s := &Server{cfg: cfg, ws: map[*wsClient]struct{}{}, changed: make(chan struct{}), done: make(chan struct{})}
	s.screen = terminal.NewScreen(cfg.Cols, cfg.Rows, nil)
	s.last = cfg.Clock.Now()
	go s.idleLoop()
	return s
}

// Done is closed when the server has shut down (idle, or Close).
func (s *Server) Done() <-chan struct{} { return s.done }

// Why says why it shut down.
func (s *Server) Why() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.why
}

// Close kills the child, drops every viewer and wipes the screen.
func (s *Server) Close(why string) {
	s.closeOnce.Do(func() {
		s.mu.Lock()
		s.why = why
		c := s.child
		s.child = nil
		for wc := range s.ws {
			wc.drop()
		}
		close(s.done)
		s.mu.Unlock()
		s.stop(c)
		s.screen.Wipe()
	})
}

func (s *Server) touch() {
	s.mu.Lock()
	s.last = s.cfg.Clock.Now()
	s.mu.Unlock()
}

// idleLoop shuts the server down once nothing has been typed, started or
// resized for cfg.Idle. Watching a stream is not activity: a phone left on
// the page must not keep a live claude running for ever.
func (s *Server) idleLoop() {
	if s.cfg.Idle <= 0 {
		return
	}
	for {
		s.mu.Lock()
		left := s.cfg.Idle - s.cfg.Clock.Since(s.last)
		s.mu.Unlock()
		if left <= 0 {
			log.Printf("idle for %s: exiting", s.cfg.Idle)
			s.Close("idle")
			return
		}
		after, stop := sys.NewTimer(s.cfg.Clock, left)
		select {
		case <-after:
		case <-s.done:
			stop()
			return
		}
	}
}

func (s *Server) notify() { // with s.mu held
	close(s.changed)
	s.changed = make(chan struct{})
}

// Start replaces the running child with a new one running name.
func (s *Server) Start(name string) error {
	if _, ok := s.program(name); !ok {
		return fmt.Errorf("no program %q in this run", name)
	}
	// One Start at a time. Without this, a second Start arriving while the
	// first waits for the old child to die sees no child, spawns and
	// installs its own, and the first then overwrites it: an orphan in its
	// own session that Close, the grace kill and Ctrl-C never reach.
	s.startMu.Lock()
	defer s.startMu.Unlock()
	s.mu.Lock()
	old := s.child
	s.child = nil
	cols, rows := s.cfg.Cols, s.cfg.Rows
	s.mu.Unlock()
	s.stop(old)

	select {
	case <-s.done:
		return errShutDown
	default:
	}
	cmd, err := s.command(name)
	var master *os.File
	if err == nil {
		master, err = pty.Start(cmd, cols, rows)
	}
	var c *child
	if err == nil {
		c = &child{name: name, cmd: cmd, master: master, in: make(chan []byte, 256), exited: make(chan struct{})}
		go s.wait(c)
	}
	s.mu.Lock()
	// Close may have run while the child was being spawned: it found no
	// child to kill, so this one must not be installed.
	select {
	case <-s.done:
		s.mu.Unlock()
		s.stop(c)
		return errShutDown
	default:
	}
	defer s.mu.Unlock()
	s.screen.Wipe()
	s.ring = s.ring[:0]
	if err != nil {
		s.startErr = err.Error()
		s.screen = terminal.NewScreen(s.cfg.Cols, s.cfg.Rows, nil)
		s.child = &child{name: name, exited: closed(), code: -1}
		s.broadcastControl(map[string]any{"type": "reset", "cols": s.cfg.Cols, "rows": s.cfg.Rows})
		s.notify()
		return err
	}
	s.startErr = ""
	s.child = c
	s.screen = terminal.NewScreen(s.cfg.Cols, s.cfg.Rows, func(b []byte) { c.send(b) })
	s.broadcastControl(map[string]any{"type": "reset", "cols": s.cfg.Cols, "rows": s.cfg.Rows})
	s.notify()
	log.Printf("started %s (pid %d) at %dx%d", name, cmd.Process.Pid, s.cfg.Cols, s.cfg.Rows)
	go s.read(c, s.screen)
	go s.write(c)
	return nil
}

var errShutDown = errors.New("shut down")

func closed() chan struct{} { c := make(chan struct{}); close(c); return c }

// send queues input for the child, dropping it if the child has not read
// the last 256 writes (a wedged child must not wedge the server).
func (c *child) send(b []byte) {
	if len(b) == 0 {
		return // a nil entry is a pause
	}
	select {
	case c.in <- append([]byte(nil), b...):
	default:
	}
}

func (s *Server) write(c *child) {
	for {
		select {
		case b := <-c.in:
			if b == nil {
				after, stop := sys.NewTimer(s.cfg.Clock, enterPause)
				select {
				case <-after:
				case <-c.exited:
					stop()
					return
				}
				continue
			}
			_, err := c.master.Write(b)
			for i := range b {
				b[i] = 0
			}
			if err != nil {
				return
			}
		case <-c.exited:
			return
		}
	}
}

func (s *Server) read(c *child, scr *terminal.Screen) {
	buf := make([]byte, 32<<10)
	defer func() {
		for i := range buf {
			buf[i] = 0
		}
	}()
	for {
		n, err := c.master.Read(buf)
		if n > 0 {
			scr.Write(buf[:n])
			out := append([]byte(nil), buf[:n]...)
			s.mu.Lock()
			if s.child == c {
				s.ring = append(s.ring, out...)
				if len(s.ring) > ringMax {
					s.ring = append(s.ring[:0:0], s.ring[len(s.ring)-ringMax:]...)
				}
				for wc := range s.ws {
					wc.push(out)
				}
				s.notify()
			}
			s.mu.Unlock()
		}
		if err != nil {
			return
		}
	}
}

func (s *Server) wait(c *child) {
	err := c.cmd.Wait()
	code := 0
	if err != nil {
		code = -1
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			code = ee.ExitCode()
		}
	}
	s.mu.Lock()
	c.code = code
	close(c.exited)
	if s.child == c {
		s.broadcastControl(map[string]any{"type": "exit", "code": code})
		s.notify()
	}
	s.mu.Unlock()
	log.Printf("%s exited %d", c.name, code)
}

// stop ends a child and everything in its session: SIGHUP (what closing a
// terminal sends), then SIGKILL to the process group after killWait.
func (s *Server) stop(c *child) {
	if c == nil || c.cmd == nil {
		return
	}
	pid := c.cmd.Process.Pid
	select {
	case <-c.exited:
	default:
		_ = syscall.Kill(-pid, syscall.SIGHUP)
		after, stop := sys.NewTimer(s.cfg.Clock, killWait)
		select {
		case <-c.exited:
			stop()
		case <-after:
		}
	}
	// The child may be gone while something it started still holds the
	// terminal; the group goes either way.
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	c.master.Close()
	<-c.exited
}

func (wc *wsClient) push(m any) { // with s.mu held
	select {
	case wc.out <- m:
	default:
		wc.drop() // too slow: it reconnects and gets the ring
	}
}

func (s *Server) broadcastControl(m map[string]any) { // with s.mu held
	b, _ := json.Marshal(m)
	for wc := range s.ws {
		wc.push(string(b))
	}
}

func (s *Server) viewerJoin() {
	s.mu.Lock()
	s.viewers++
	s.graceGen++
	s.mu.Unlock()
}

// viewerLeave kills the child once no viewer has come back for cfg.Grace: a
// phone that locks drops its connections, and a child nobody watches is a
// child nobody can stop.
func (s *Server) viewerLeave() {
	s.mu.Lock()
	s.viewers--
	if s.viewers > 0 || s.cfg.Grace <= 0 {
		s.mu.Unlock()
		return
	}
	s.graceGen++
	gen := s.graceGen
	s.mu.Unlock()
	go func() {
		after, stop := sys.NewTimer(s.cfg.Clock, s.cfg.Grace)
		select {
		case <-after:
		case <-s.done:
			stop()
			return
		}
		s.mu.Lock()
		if s.viewers > 0 || s.graceGen != gen || s.child == nil {
			s.mu.Unlock()
			return
		}
		c := s.child
		s.mu.Unlock()
		log.Printf("no viewer for %s: stopping %s", s.cfg.Grace, c.name)
		s.stop(c)
	}()
}

// --- HTTP ---------------------------------------------------------------------

// Handler is the whole surface. Everything that touches the PTY needs the
// run's token in the X-Spike-Token header (or, for the websocket, as its
// first message); the token travels in the page URL's fragment, which a
// browser never sends, so it reaches no access log.
func (s *Server) Handler() http.Handler {
	mux := http.NewServeMux()
	sub, _ := fs.Sub(static, "static")
	files := http.FileServer(http.FS(sub))
	mux.Handle("GET /", s.headers(files))
	mux.Handle("GET /api/info", s.auth(http.HandlerFunc(s.info)))
	mux.Handle("GET /api/screen", s.auth(http.HandlerFunc(s.screenStream)))
	mux.Handle("POST /api/start", s.auth(http.HandlerFunc(s.start)))
	mux.Handle("POST /api/input", s.auth(http.HandlerFunc(s.input)))
	mux.Handle("POST /api/resize", s.auth(http.HandlerFunc(s.resize)))
	mux.Handle("GET /ws", websocket.Server{
		// The token is the first message; the Origin is checked here.
		Handshake: func(_ *websocket.Config, r *http.Request) error {
			if !originOK(r, true) {
				return errors.New("origin refused")
			}
			return nil
		},
		Handler: s.serveWS,
	})
	return mux
}

// csp is the policy the page is served under. The default is Drydock UI's
// own, web.CSP, by reference so it cannot drift: the open question (#217,
// #221) is whether xterm.js works under exactly that. The other two are for
// comparison only, and the page says so while either is on.
func (s *Server) csp() string {
	switch s.cfg.CSP {
	case "relaxed":
		p, _ := relaxedCSP() // main refuses to start when it errs
		return p
	case "off":
		return ""
	}
	return web.CSP
}

// relaxedCSP is web.CSP with 'unsafe-inline' added to style-src. It fails if
// web.CSP no longer has the text it edits, rather than quietly serving the
// unrelaxed policy as the comparison.
func relaxedCSP() (string, error) {
	const from, to = "style-src 'self';", "style-src 'self' 'unsafe-inline';"
	if strings.Count(web.CSP, from) != 1 {
		return "", fmt.Errorf("-csp relaxed: web.CSP no longer contains %q once; update relaxedCSP", from)
	}
	return strings.Replace(web.CSP, from, to, 1), nil
}

func (s *Server) headers(h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if p := s.csp(); p != "" {
			w.Header().Set("Content-Security-Policy", p)
		}
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "no-referrer")
		w.Header().Set("Cache-Control", "no-store")
		h.ServeHTTP(w, r)
	})
}

func (s *Server) tokenOK(got string) bool {
	return got != "" && subtle.ConstantTimeCompare([]byte(got), []byte(s.cfg.Token)) == 1
}

func (s *Server) auth(h http.Handler) http.Handler {
	return s.headers(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.tokenOK(r.Header.Get(tokenHeader)) || !originOK(r, r.Method != http.MethodGet) {
			http.Error(w, "forbidden", http.StatusForbidden)
			return
		}
		h.ServeHTTP(w, r)
	}))
}

// originOK is a belt behind the token, against a browser on another origin:
// a sibling preview host is same-site with this one, so its page's websocket
// to this host carries the preview cookie and passes the preview gate. The
// page's own origin is the host the browser used: X-Forwarded-Host when
// Drydock's preview proxy forwarded the request (it rewrites Host to
// localhost:<port>), else Host. Exact match, no case folding; an Origin sent
// twice is refused. A POST and the websocket must carry one (browsers always
// send it there); a same-origin GET may not, and is left to the token.
//
// It stops browsers only. Anything that is not a browser (another workspace
// container on the Docker bridge, a process on the host) sets whatever
// headers it likes; for those the token is the only guard.
func originOK(r *http.Request, required bool) bool {
	vals := r.Header.Values("Origin")
	if len(vals) == 0 {
		return !required
	}
	if len(vals) > 1 {
		return false
	}
	if fh := r.Header.Values("X-Forwarded-Host"); len(fh) > 0 {
		return len(fh) == 1 && vals[0] == "https://"+fh[0]
	}
	return vals[0] == "http://"+r.Host || vals[0] == "https://"+r.Host
}

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	if err := json.NewDecoder(io.LimitReader(r.Body, maxBody)).Decode(v); err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return false
	}
	return true
}

func (s *Server) info(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	cols, rows := s.cfg.Cols, s.cfg.Rows
	s.mu.Unlock()
	json.NewEncoder(w).Encode(map[string]any{
		"programs": s.Programs(), "cols": cols, "rows": rows, "csp": s.cfg.CSP,
		"idle": s.cfg.Idle.String(), "grace": s.cfg.Grace.String(), "loginCode": DemoLoginCode,
	})
}

func (s *Server) start(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode string `json:"mode"`
	}
	if !decode(w, r, &req) {
		return
	}
	s.touch()
	if err := s.Start(req.Mode); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// keys are the named keys the page's buttons send.
var keys = map[string]string{
	"enter": "\r", "esc": "\x1b", "tab": "\t", "backtab": "\x1b[Z", "backspace": "\x7f",
	"ctrl-c": "\x03", "ctrl-d": "\x04", "ctrl-l": "\x0c", "ctrl-r": "\x12", "ctrl-o": "\x0f",
	"up": "A", "down": "B", "right": "C", "left": "D",
	"pgup": "\x1b[5~", "pgdn": "\x1b[6~",
}

// input sends one line (text, a pause, then CR), raw text with no Enter, or
// one named key. Never logged: a line may be a login code.
func (s *Server) input(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Line *string `json:"line"`
		Text *string `json:"text"`
		Key  string  `json:"key"`
	}
	if !decode(w, r, &req) {
		return
	}
	s.touch()
	s.mu.Lock()
	c := s.child
	app := s.screen.AppCursor()
	s.mu.Unlock()
	if c == nil || c.in == nil {
		http.Error(w, "nothing running", http.StatusConflict)
		return
	}
	switch {
	case req.Line != nil:
		c.send([]byte(*req.Line))
		select {
		case c.in <- nil:
		default:
		}
		c.send([]byte("\r"))
		*req.Line = ""
	case req.Text != nil:
		c.send([]byte(*req.Text))
		*req.Text = ""
	case req.Key != "":
		k, ok := keys[req.Key]
		if !ok {
			http.Error(w, "unknown key", http.StatusBadRequest)
			return
		}
		if len(k) == 1 && k[0] >= 'A' && k[0] <= 'D' {
			if app {
				k = "\x1bO" + k
			} else {
				k = "\x1b[" + k
			}
		}
		c.send([]byte(k))
	default:
		http.Error(w, "nothing to send", http.StatusBadRequest)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) resize(w http.ResponseWriter, r *http.Request) {
	var req struct{ Cols, Rows int }
	if !decode(w, r, &req) {
		return
	}
	if req.Cols < 10 || req.Cols > 500 || req.Rows < 4 || req.Rows > 200 {
		http.Error(w, "size out of range", http.StatusBadRequest)
		return
	}
	s.touch()
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.Cols, s.cfg.Rows = req.Cols, req.Rows
	if s.child != nil && s.child.master != nil {
		_ = pty.SetSize(s.child.master, req.Cols, req.Rows)
	}
	s.screen.Resize(req.Cols, req.Rows)
	s.broadcastControl(map[string]any{"type": "size", "cols": req.Cols, "rows": req.Rows})
	s.notify()
	w.WriteHeader(http.StatusNoContent)
}

// frame is one server-rendered update.
type frame struct {
	Mode    string            `json:"mode"`
	Running bool              `json:"running"`
	Exit    *int              `json:"exit,omitempty"`
	Error   string            `json:"error,omitempty"`
	Screen  terminal.Snapshot `json:"screen"`
}

func (s *Server) frame(sbv int) (frame, <-chan struct{}) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f := frame{Error: s.startErr, Screen: s.screen.Snapshot(sbv)}
	if c := s.child; c != nil {
		f.Mode = c.name
		select {
		case <-c.exited:
			code := c.code
			f.Exit = &code
		default:
			f.Running = true
		}
	}
	return f, s.changed
}

// screenStream is the server-side renderer's feed: Server-Sent Events, read
// by fetch() so the token can ride in a header (EventSource cannot set one).
func (s *Server) screenStream(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "no streaming", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("X-Accel-Buffering", "no")
	s.viewerJoin()
	defer s.viewerLeave()
	sbv := -1
	for {
		f, changed := s.frame(sbv)
		sbv = f.Screen.SBVersion
		b, _ := json.Marshal(f)
		if _, err := fmt.Fprintf(w, "data: %s\n\n", b); err != nil {
			return
		}
		fl.Flush()
		ka, stopKA := sys.NewTimer(s.cfg.Clock, keepalive)
	wait:
		for {
			select {
			case <-changed:
				break wait
			case <-ka:
				if _, err := io.WriteString(w, ": keepalive\n\n"); err != nil {
					return
				}
				fl.Flush()
				ka, stopKA = sys.NewTimer(s.cfg.Clock, keepalive)
			case <-r.Context().Done():
				stopKA()
				return
			case <-s.done:
				stopKA()
				return
			}
		}
		stopKA()
		after, stop := sys.NewTimer(s.cfg.Clock, frameMin)
		select {
		case <-after:
		case <-r.Context().Done():
			stop()
			return
		}
	}
}

// serveWS is xterm.js's feed: raw PTY bytes out as binary frames, keystrokes
// in as text frames. The first message must be the token.
func (s *Server) serveWS(ws *websocket.Conn) {
	defer ws.Close()
	authed := make(chan struct{})
	go func() {
		after, stop := sys.NewTimer(s.cfg.Clock, authWait)
		select {
		case <-authed:
			stop()
		case <-after:
			ws.Close()
		}
	}()
	var tok string
	if err := websocket.Message.Receive(ws, &tok); err != nil || !s.tokenOK(tok) {
		websocket.Message.Send(ws, `{"type":"forbidden"}`)
		close(authed)
		return
	}
	close(authed)
	s.viewerJoin()
	defer s.viewerLeave()

	wc := &wsClient{out: make(chan any, wsQueue), gone: make(chan struct{})}
	s.mu.Lock()
	b, _ := json.Marshal(map[string]any{"type": "reset", "cols": s.cfg.Cols, "rows": s.cfg.Rows})
	wc.out <- string(b)
	if len(s.ring) > 0 {
		wc.out <- append([]byte(nil), s.ring...)
	}
	if c := s.child; c != nil {
		select {
		case <-c.exited:
			b, _ := json.Marshal(map[string]any{"type": "exit", "code": c.code})
			wc.out <- string(b)
		default:
		}
	}
	s.ws[wc] = struct{}{}
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.ws, wc)
		s.mu.Unlock()
		wc.drop()
	}()

	go func() {
		for {
			select {
			case m := <-wc.out:
				if err := websocket.Message.Send(ws, m); err != nil {
					wc.drop()
					return
				}
			case <-wc.gone:
				ws.Close()
				return
			}
		}
	}()
	for {
		var in string
		if err := websocket.Message.Receive(ws, &in); err != nil {
			return
		}
		s.touch()
		s.mu.Lock()
		c := s.child
		s.mu.Unlock()
		if c != nil && c.in != nil {
			c.send([]byte(in))
		}
		in = ""
	}
}
