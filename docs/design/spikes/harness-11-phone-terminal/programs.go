//go:build linux

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/krelinga/drydock/internal/claudetest"
)

// DemoLoginCode is the code the replayed login accepts. Anything else gets
// the recorded `Invalid code` and stays at the prompt, as 2.1.289 does.
const DemoLoginCode = "demo-code"

// Program is one thing the page can run on the PTY.
type Program struct {
	Name  string `json:"name"`
	Label string `json:"label"`
	// Kind is replay, demo, claude or bash; the page warns on the last two.
	Kind string `json:"kind"`
	Note string `json:"note,omitempty"`
}

// replay modes: each is fakeclaude, scripted, replaying the recorded corpus.
type replayMode struct {
	Program
	argv   []string
	script func(s *claudetest.Script)
}

// pace is "real speed" as far as the corpus allows: it holds no timing, so
// every recording is written 24 bytes at a time, 12 ms apart, which makes the
// longest (env-status-block, 6.7 KB) arrive over about three seconds.
var pace = claudetest.Pace{Chunk: 24, Delay: claudetest.Duration(12 * time.Millisecond)}

var replays = []replayMode{
	{
		Program: Program{Name: "replay:login", Label: "Replay: claude auth login (type demo-code)",
			Note: "Recorded at 80 or 1000 columns (the nearer is replayed). Any line but demo-code gets Invalid code."},
		argv: []string{"auth", "login", "--claudeai"},
		script: func(s *claudetest.Script) {
			sum := sha256.Sum256([]byte(DemoLoginCode))
			s.Login = &claudetest.Login{Mode: claudetest.LoginAnswer, AcceptSHA256: hex.EncodeToString(sum[:]),
				VerdictDelay: claudetest.Duration(time.Second), AllowRepeat: true}
		},
	},
	rc("replay:serve", "Replay: remote-control status block", claudetest.Step{Mode: claudetest.RCServe, SessionDelay: claudetest.Duration(3 * time.Second)}),
	rc("replay:serve-delayed", "Replay: remote-control, a second session later", claudetest.Step{Mode: claudetest.RCServeDelayedSession, SessionDelay: claudetest.Duration(5 * time.Second)}),
	rc("replay:hang-trust", "Replay: Trust <dir>? [y/N] (hangs)", claudetest.Step{Mode: claudetest.RCHangTrust}),
	rc("replay:hang-remote-dialog", "Replay: Enable Remote Control? (y/n) (hangs, synthetic)", claudetest.Step{Mode: claudetest.RCHangRemoteDialog}),
	rc("replay:refuse-wait", "Replay: refusal, already served by a terminal", claudetest.Step{Mode: claudetest.RCRefuseWaitRegistration, ExitAfter: claudetest.Duration(5 * time.Second)}),
	rc("replay:refuse-not-trusted", "Replay: refusal, workspace not trusted", claudetest.Step{Mode: claudetest.RCRefuseNotTrusted, ExitAfter: claudetest.Duration(2 * time.Second)}),
	rc("replay:refuse-no-org", "Replay: refusal, no organization", claudetest.Step{Mode: claudetest.RCRefuseNoOrganization, ExitAfter: claudetest.Duration(2 * time.Second)}),
	rc("replay:crash", "Replay: crash after start (synthetic)", claudetest.Step{Mode: claudetest.RCCrash, ExitAfter: claudetest.Duration(3 * time.Second)}),
}

func rc(name, label string, st claudetest.Step) replayMode {
	return replayMode{
		Program: Program{Name: name, Label: label, Note: "Recorded at 200 columns: narrower, the recorded repaint wraps where the real one would re-lay itself out."},
		argv:    []string{"remote-control", "--verbose", "--spawn", "worktree", "--capacity", "4"},
		script:  func(s *claudetest.Script) { s.RemoteControl = []claudetest.Step{st} },
	}
}

// Programs lists what this run offers, in the page's order.
func (s *Server) Programs() []Program {
	var out []Program
	for _, r := range replays {
		p := r.Program
		p.Kind = "replay"
		out = append(out, p)
	}
	out = append(out, Program{Name: "demo", Kind: "demo", Label: "Synthetic TUI (not Claude Code): boxes, colour, wide chars, a spinner, a menu",
		Note: "Lays itself out to the PTY's width, as Ink does. Type a line to see a spinner and a menu."})
	if !s.cfg.NoClaude {
		out = append(out, Program{Name: "claude", Kind: "claude", Label: "LIVE claude (real account)",
			Note: "The real Claude Code, signed in as this environment already is. Quit with /exit."})
	}
	if s.cfg.AllowBash {
		out = append(out, Program{Name: "bash", Kind: "bash", Label: "bash (a shell for whoever passes the preview gate)"})
	}
	if s.cfg.extra != nil {
		out = append(out, Program{Name: "test", Kind: "test", Label: "test"})
	}
	return out
}

func (s *Server) program(name string) (Program, bool) {
	for _, p := range s.Programs() {
		if p.Name == name {
			return p, true
		}
	}
	return Program{}, false
}

// command builds the child for a program name.
func (s *Server) command(name string) (*exec.Cmd, error) {
	term := []string{"TERM=xterm-256color", "COLORTERM=truecolor"}
	for _, r := range replays {
		if r.Name == name {
			return s.replayCommand(r, term)
		}
	}
	switch name {
	case "demo":
		exe, err := os.Executable()
		if err != nil {
			return nil, err
		}
		cmd := exec.Command(exe, "-demo-child")
		cmd.Env = append(minimalEnv(), term...)
		return cmd, nil
	case "claude":
		if s.cfg.NoClaude {
			break
		}
		bin, err := exec.LookPath(s.cfg.ClaudeBin)
		if err != nil {
			return nil, fmt.Errorf("claude not found: %w", err)
		}
		// The environment is inherited whole, so claude finds the login
		// this environment already has (in a Drydock workspace, the shared
		// CLAUDE_CONFIG_DIR). Nothing is added but the terminal type.
		cmd := exec.Command(bin)
		cmd.Dir = s.cfg.Dir
		cmd.Env = append(withoutTerm(os.Environ()), term...)
		return cmd, nil
	case "bash":
		if !s.cfg.AllowBash {
			break
		}
		cmd := exec.Command("bash")
		cmd.Dir = s.cfg.Dir
		cmd.Env = append(withoutTerm(os.Environ()), term...)
		return cmd, nil
	case "test":
		if s.cfg.extra != nil {
			return s.cfg.extra(), nil
		}
	}
	return nil, fmt.Errorf("no program %q in this run", name)
}

func minimalEnv() []string {
	var env []string
	for _, k := range []string{"PATH", "HOME", "LANG", "LC_ALL"} {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func withoutTerm(env []string) []string {
	var out []string
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if k == "TERM" || k == "COLORTERM" {
			continue
		}
		out = append(out, kv)
	}
	return out
}

// fakeclaude is built once per run, into the run's temporary directory.
type fakeBuild struct {
	once sync.Once
	path string
	err  error
}

func (s *Server) replayCommand(r replayMode, term []string) (*exec.Cmd, error) {
	if s.cfg.Repo == "" {
		return nil, errors.New("replay needs the drydock checkout (-repo)")
	}
	s.fake.once.Do(func() {
		s.fake.path = filepath.Join(s.cfg.TempDir, "fakeclaude")
		b := exec.Command("go", "build", "-o", s.fake.path, "./internal/claudetest/fakeclaude")
		b.Dir = s.cfg.Repo
		if out, err := b.CombinedOutput(); err != nil {
			s.fake.err = fmt.Errorf("building fakeclaude: %v: %s", err, out)
		}
	})
	if s.fake.err != nil {
		return nil, s.fake.err
	}
	state, err := os.MkdirTemp(s.cfg.TempDir, "state-")
	if err != nil {
		return nil, err
	}
	sc := claudetest.Script{Version: claudetest.Version, Corpus: filepath.Join(s.cfg.Repo, "test", "fixtures"), StateDir: state, Pace: pace}
	r.script(&sc)
	b, err := json.Marshal(sc)
	if err != nil {
		return nil, err
	}
	scriptPath := filepath.Join(state, "script.json")
	if err := os.WriteFile(scriptPath, b, 0o600); err != nil {
		return nil, err
	}
	cmd := exec.Command(s.fake.path, r.argv...)
	cmd.Env = append(append(minimalEnv(), term...), claudetest.ScriptEnv+"="+scriptPath)
	cmd.Dir = state
	return cmd, nil
}
