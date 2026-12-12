//go:build linux

// Command harness-11-phone-terminal is Spike 11's harness: a program on a PTY,
// shown in a phone's browser through two renderers — xterm.js over a
// websocket, and a server-side emulator sending rendered rows — so the owner
// can see what Claude Code's terminal looks like at phone width. See
// README.md beside it; ../11-phone-terminal.md is the report.
//
// It is a spike, not product code: it lives under docs/, nothing imports it,
// and it binds a TCP port, which Drydock itself never does. It is meant to
// run inside a workspace container and be reached only through Drydock's
// preview front door.
package main

import (
	"crypto/rand"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/krelinga/drydock/internal/sys"
)

func main() {
	var (
		host      = flag.String("host", "0.0.0.0", "address to bind; 0.0.0.0 so Drydock's preview proxy can reach it (127.0.0.1 for a desktop check)")
		port      = flag.Int("port", 8080, "port to bind")
		mode      = flag.String("mode", "replay:login", "program to start with (see the page's list); claude and bash are never started by default")
		cols      = flag.Int("cols", 80, "initial PTY columns (the page usually resizes on load)")
		rows      = flag.Int("rows", 30, "initial PTY rows")
		dir       = flag.String("dir", ".", "working directory for live claude and bash")
		repo      = flag.String("repo", "", "the drydock checkout holding test/fixtures (default: found above the working directory)")
		claudeBin = flag.String("claude", "claude", "the claude binary for live mode")
		allowBash = flag.Bool("allow-bash", false, "offer bash: a shell for whoever passes the preview gate")
		noClaude  = flag.Bool("no-claude", false, "do not offer live claude")
		csp       = flag.String("csp", "drydock", "drydock: the Drydock UI's own Content-Security-Policy (internal/web.CSP); for COMPARISON ONLY: relaxed (adds 'unsafe-inline' to style-src) or off (no policy)")
		idle      = flag.Duration("idle", 30*time.Minute, "exit after this long with no input, start or resize")
		grace     = flag.Duration("grace", 2*time.Minute, "kill the child after this long with no page connected")
		demo      = flag.Bool("demo-child", false, "internal: run the synthetic TUI on this terminal")
	)
	flag.Parse()
	if *demo {
		os.Exit(runDemo())
	}
	log.SetFlags(0)
	log.SetPrefix("spike11: ")
	if *csp != "drydock" && *csp != "relaxed" && *csp != "off" {
		log.Fatalf("-csp must be drydock, relaxed or off")
	}
	if *csp == "relaxed" {
		if _, err := relaxedCSP(); err != nil {
			log.Fatal(err)
		}
	}
	if *csp != "drydock" {
		log.Printf("-csp %s: FOR COMPARISON ONLY, not the policy Drydock's UI sends", *csp)
	}
	if (*mode == "bash" && !*allowBash) || (*mode == "claude" && *noClaude) {
		log.Fatalf("-mode %s is not offered by this run's flags", *mode)
	}
	abs, err := filepath.Abs(*dir)
	if err != nil {
		log.Fatal(err)
	}
	if *repo == "" {
		*repo = findRepo()
	}
	tmp, err := os.MkdirTemp("", "spike11-")
	if err != nil {
		log.Fatal(err)
	}
	defer os.RemoveAll(tmp)

	tok, err := newToken()
	if err != nil {
		log.Fatal(err)
	}
	cfg := Config{Cols: *cols, Rows: *rows, Dir: abs, Repo: *repo, TempDir: tmp, ClaudeBin: *claudeBin,
		AllowBash: *allowBash, NoClaude: *noClaude, CSP: *csp, Idle: *idle, Grace: *grace,
		Token: tok, Clock: sys.RealClock{}}
	srv := NewServer(cfg)
	if _, ok := srv.program(*mode); !ok {
		log.Fatalf("no program %q; one of: %s", *mode, names(srv.Programs()))
	}

	ln, err := net.Listen("tcp", net.JoinHostPort(*host, fmt.Sprint(*port)))
	if err != nil {
		log.Fatal(err)
	}
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go hs.Serve(ln)

	if err := srv.Start(*mode); err != nil {
		log.Printf("start %s: %v (pick another program on the page)", *mode, err)
	}
	fmt.Printf("\nSpike 11 listening on %s. Open, adding the fragment to the preview URL:\n\n", ln.Addr())
	fmt.Printf("    <preview URL>/#t=%s     (or type %s when the page asks)\n\n", cfg.Token, cfg.Token)
	if *host == "127.0.0.1" || *host == "localhost" {
		fmt.Printf("    or locally: http://127.0.0.1:%d/#t=%s\n\n", *port, cfg.Token)
	}
	fmt.Printf("Exits after %s with no input, or on Ctrl-C here.\n\n", *idle)

	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	select {
	case s := <-sig:
		srv.Close(s.String())
	case <-srv.Done():
	}
	hs.Close()
	log.Printf("stopped (%s)", srv.Why())
}

// newToken is twelve characters from a 32-letter alphabet with no 0/o or
// 1/l, in three groups: 60 bits, typeable on a phone. It dies with the
// process. Through the preview front door it is a second guard; to other
// containers on the bridge, the host and sibling preview hosts it is the only
// one (README, Security).
func newToken() (string, error) {
	const alphabet = "abcdefghijkmnpqrstuvwxyz23456789"
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	var s strings.Builder
	for i, c := range b {
		if i > 0 && i%4 == 0 {
			s.WriteByte('-')
		}
		s.WriteByte(alphabet[c&31])
	}
	return s.String(), nil
}

func names(ps []Program) string {
	var n []string
	for _, p := range ps {
		n = append(n, p.Name)
	}
	return strings.Join(n, ", ")
}

// findRepo walks up from the working directory to the drydock checkout.
func findRepo() string {
	d, err := os.Getwd()
	if err != nil {
		return ""
	}
	for {
		if b, err := os.ReadFile(filepath.Join(d, "go.mod")); err == nil && strings.Contains(string(b), "module github.com/krelinga/drydock\n") {
			return d
		}
		up := filepath.Dir(d)
		if up == d {
			return ""
		}
		d = up
	}
}
