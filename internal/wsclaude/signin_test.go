package wsclaude

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/container"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/terminal"
	"github.com/krelinga/drydock/internal/workspace"
)

// fakeDevcontainer records each invocation's argv, one call per line, and
// runs what follows its "--" as a stand-in `drydock signin` over a set of
// holder files in dir/holders (the real command's one lock, as ids): --web
// X holds web-X until its file is removed (by --end: then it exits 75, as
// one taken over does) or dir/web-exit says what to exit at once;
// --end ID ends ID; --end-web-except N ends each web- holder not carrying
// N; --probe answers 1 while anything holds, else 0. dir/force-exit, if
// present, is every signin's exit code at once (64 or 127: an older
// Feature); dir/hang makes every signin hang, as a wedged daemon's exec
// does. Anything else exits 0.
func fakeDevcontainer(t *testing.T) (subproc.Exec, string, string) {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	h := filepath.Join(dir, "holders")
	if err := os.Mkdir(h, 0o700); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\n" +
		"while [ $# -gt 0 ] && [ \"$1\" != -- ]; do shift; done\nshift\n" +
		"[ \"$1 $2\" = 'drydock signin' ] || exit 0\nshift 2\n" +
		"[ -e '" + dir + "/force-exit' ] && exit \"$(cat '" + dir + "/force-exit')\"\n" +
		"[ -e '" + dir + "/hang' ] && exec sleep 60\n" +
		"H='" + h + "'\n" +
		"case \"$1\" in\n" +
		"--web) [ -e '" + dir + "/web-exit' ] && exit \"$(cat '" + dir + "/web-exit')\"\n" +
		"  touch \"$H/web-$2\"; while [ -e \"$H/web-$2\" ]; do sleep 0.02; done; exit 75 ;;\n" +
		"--end) rm -f \"$H/$2\" ;;\n" +
		"--end-web-except) for f in \"$H\"/web-*; do [ -e \"$f\" ] || continue\n" +
		"  case \"${f##*/}\" in \"web-$2-\"*) ;; *) rm -f \"$f\" ;; esac; done ;;\n" +
		"--probe) [ -n \"$(ls \"$H\")\" ] && exit 1 ;;\n" +
		"*) exit 64 ;;\n" +
		"esac\nexit 0\n"
	p := filepath.Join(dir, "devcontainer")
	if err := os.WriteFile(p, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return subproc.Exec{Resolver: subproc.FixedResolver{"devcontainer": p}, WaitDelay: time.Second}, log, dir
}

// holders is the stand-in's ids holding its lock, sorted.
func holders(dir string) []string {
	es, _ := os.ReadDir(filepath.Join(dir, "holders"))
	var out []string
	for _, e := range es {
		out = append(out, e.Name())
	}
	return out
}

// calls is the log's complete lines. The shell creates the file at its `>>`
// before echo writes the line, so a file that exists may still be empty, and
// a fake killed in between never writes its line at all: a test waits for
// the line itself (waitCalls), never for the file (#282).
func calls(log string) []string {
	b, _ := os.ReadFile(log)
	s := string(b)
	if i := strings.LastIndexByte(s, '\n'); i >= 0 {
		return strings.Split(s[:i], "\n")
	}
	return nil
}

// waitCalls waits until the log holds n complete lines.
func waitCalls(t *testing.T, log string, n int) {
	t.Helper()
	waitFor(t, fmt.Sprintf("devcontainer call %d", n), func() bool { return len(calls(log)) >= n })
}

const testNonce = "a1b2c3d4e5f6"

func newSignInLauncher(f *fixture, run subproc.Runner) *SignInLauncher {
	return &SignInLauncher{Workspaces: f.ws, Nonce: testNonce, Clock: f.clock,
		Containers: &container.Manager{Run: run, LabelPrefix: "drydock.test.wsc"},
		Spec: func(ctx context.Context, id string) (container.SessionSpec, error) {
			return container.SessionSpec{WorkspaceID: id, Folder: "/srv/drydock/ws/" + id + "/r",
				RemoteEnv: map[string]string{"DRYDOCK_WORKSPACE": id}}, nil
		}}
}

// TestSignInLauncher (signin-without-tmux design): Sign in runs `drydock
// signin --web <nonce>-<relay id>` by devcontainer exec straight on the
// relay's terminal in the workspace's own container — its id-label, its
// folder, its remote env — with no tmux anywhere in the argv. Every end,
// killed or natural, runs `drydock signin --end web-<nonce>-<relay id>`
// there. Negative and control in the same function: killing the exec client
// leaves the stand-in's sign-in holding until Remove's --end (the reason
// --end exists); a natural end's Remove runs --end too. A workspace that is
// not running, or none, or a launcher with no nonce, is refused with
// Drydock's sentence before anything runs.
func TestSignInLauncher(t *testing.T) {
	f := newFixture(t)
	running := f.workspace(t, 1, workspace.Running)
	stopped := f.workspace(t, 2, workspace.Stopped)
	run, log, dir := fakeDevcontainer(t)
	l := newSignInLauncher(f, run)
	ctx := context.Background()

	for _, c := range []struct{ ws, says string }{
		{"", "per workspace"},
		{stopped, "is not running"},
		{"01JABCDEFGHJKMNPQRSTVWXYZ0", "The workspace is gone."},
	} {
		_, err := l.Launch(ctx, "t-refused", c.ws, 80, 24)
		var s terminal.Sentencer
		if !errors.As(err, &s) || !strings.Contains(s.Sentence(), c.says) {
			t.Errorf("workspace %q: %v; want a sentence saying %q", c.ws, err, c.says)
		}
	}
	unnonced := newSignInLauncher(f, run)
	unnonced.Nonce = ""
	if _, err := unnonced.Launch(ctx, "t-refused", running, 80, 24); err == nil {
		t.Error("a launcher with no nonce launched")
	}
	if _, err := os.Stat(log); !os.IsNotExist(err) {
		t.Fatalf("a refused launch ran devcontainer: %v", calls(log))
	}

	p, err := l.Launch(ctx, "t1", running, 80, 24)
	if err != nil {
		t.Fatalf("control: %v", err)
	}
	waitCalls(t, log, 1)
	got := calls(log)[0]
	for _, want := range []string{"exec --workspace-folder /srv/drydock/ws/" + running + "/r",
		"--id-label drydock.test.wsc.workspace=" + running, "--remote-env DRYDOCK_WORKSPACE=" + running} {
		if !strings.Contains(got, want) {
			t.Errorf("argv %q lacks %q", got, want)
		}
	}
	if !strings.HasSuffix(got, " -- drydock signin --web "+testNonce+"-t1") || strings.Contains(got, "tmux") {
		t.Errorf("argv %q: want it to end with the sign-in, and no tmux", got)
	}
	waitFor(t, "the sign-in holding", func() bool { return slices.Equal(holders(dir), []string{"web-" + testNonce + "-t1"}) })

	// Killed (End, idle, shutdown): the exec client is gone, and the
	// sign-in in the container is still holding — until --end.
	kill(t, p)
	if h := holders(dir); len(h) != 1 {
		t.Fatalf("control: the killed client's sign-in is gone before --end: %v", h)
	}
	if err := l.Remove(ctx, "t1", true); err != nil {
		t.Fatal(err)
	}
	cs := calls(log)
	if len(cs) != 2 || !strings.HasSuffix(cs[1], " -- drydock signin --end web-"+testNonce+"-t1") ||
		!strings.Contains(cs[1], "--id-label drydock.test.wsc.workspace="+running) {
		t.Errorf("End ran %v", cs)
	}
	if h := holders(dir); len(h) != 0 {
		t.Errorf("after --end, holding: %v", h)
	}
	if err := l.Remove(ctx, "t1", true); err != nil || len(calls(log)) != 2 {
		t.Errorf("a second Remove: %v, %v", err, calls(log))
	}

	// Ended by itself (an /exit): --end runs all the same.
	os.WriteFile(filepath.Join(dir, "web-exit"), []byte("0"), 0o600)
	p2, err := l.Launch(ctx, "t2", running, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	<-p2.Exited()
	if err := l.Remove(ctx, "t2", false); err != nil {
		t.Fatal(err)
	}
	if cs := calls(log); len(cs) != 4 || !strings.HasSuffix(cs[3], " -- drydock signin --end web-"+testNonce+"-t2") {
		t.Errorf("a natural end ran %v", cs)
	}
}

// TestBootEndsOnlyEarlierWebSignIns (signin-without-tmux design, *Boot*):
// EndOrphans ends a web sign-in whose id carries another nonce — an earlier
// process's, which no relay survived to end — and nothing else: not one of
// this process's (started meanwhile), nor one from a terminal in the
// container. An older Feature's 64 or 127 is nothing to end, not an
// error; the control is a 1, which is.
func TestBootEndsOnlyEarlierWebSignIns(t *testing.T) {
	f := newFixture(t)
	id := f.workspace(t, 1, workspace.Running)
	run, log, dir := fakeDevcontainer(t)
	l := newSignInLauncher(f, run)
	ctx := context.Background()
	for _, h := range []string{"web-0f0f0f0f0f0f-t9", "tty-4242", "web-" + testNonce + "-t3"} {
		os.WriteFile(filepath.Join(dir, "holders", h), nil, 0o600)
	}
	if err := l.EndOrphans(ctx, []string{id}); err != nil {
		t.Fatal(err)
	}
	if h := holders(dir); !slices.Equal(h, []string{"tty-4242", "web-" + testNonce + "-t3"}) {
		t.Errorf("after boot's sweep, holding %v; want the terminal's and this process's", h)
	}
	if cs := calls(log); len(cs) != 1 || !strings.HasSuffix(cs[0], " -- drydock signin --end-web-except "+testNonce) ||
		!strings.Contains(cs[0], "--id-label drydock.test.wsc.workspace="+id) {
		t.Errorf("the sweep ran %v", cs)
	}

	for _, c := range []struct {
		code string
		ok   bool
	}{{"64", true}, {"127", true}, {"1", false}} {
		os.WriteFile(filepath.Join(dir, "force-exit"), []byte(c.code), 0o600)
		if err := l.EndOrphans(ctx, []string{id}); (err == nil) != c.ok {
			t.Errorf("exit %s: %v", c.code, err)
		}
	}
}

// TestBootSweepIsOneBoundedPass: boot's EndOrphans over many workspaces
// under a wedged daemon runs OrphanParallel at once, never more, under one
// OrphanTimeout for the whole pass: one Advance releases every end, the ones
// not yet begun are not begun, and each is named in the error. The control,
// the same workspaces with nothing wedged: every one ended, no error.
func TestBootSweepIsOneBoundedPass(t *testing.T) {
	f := newFixture(t)
	var ids []string // the pass reads no row: its caller chose them
	for i := range OrphanParallel + 3 {
		ids = append(ids, fmt.Sprintf("01JG0NEAAAAAAAAAAAAAAAAAA%d", i))
	}
	run, log, dir := fakeDevcontainer(t)
	l := newSignInLauncher(f, run)
	ctx := context.Background()

	if err := l.EndOrphans(ctx, ids); err != nil {
		t.Fatalf("control: %v", err)
	}
	if n := len(calls(log)); n != len(ids) {
		t.Fatalf("control: %d ends for %d workspaces: %v", n, len(ids), calls(log))
	}
	os.Remove(log)

	os.WriteFile(filepath.Join(dir, "hang"), nil, 0o600)
	done := make(chan error, 1)
	go func() { done <- l.EndOrphans(ctx, ids) }()
	waitCalls(t, log, OrphanParallel)
	time.Sleep(200 * time.Millisecond) // a fifth, were one begun, would be logged by now
	if n := len(calls(log)); n != OrphanParallel {
		t.Errorf("%d ends at once under a wedged daemon; want %d", n, OrphanParallel)
	}
	if n := f.clock.WaitingFor(OrphanTimeout); n != 1 {
		t.Errorf("%d timers of OrphanTimeout; want one for the whole pass", n)
	}
	f.clock.Advance(OrphanTimeout)
	select {
	case err := <-done:
		for _, id := range ids {
			if err == nil || !strings.Contains(err.Error(), "workspace "+id+":") {
				t.Errorf("the pass's error does not name %s: %v", id, err)
			}
		}
		// Each, begun or not, says the pass ran out, not only that a
		// context was canceled.
		if n := strings.Count(fmt.Sprint(err), ErrOrphanPassRanOut.Error()); n != len(ids) {
			t.Errorf("%d of %d errors say the pass ran out: %v", n, len(ids), err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("one OrphanTimeout did not end the pass")
	}
	if n := len(calls(log)); n != OrphanParallel {
		t.Errorf("%d ends begun after the budget; want %d", n, OrphanParallel)
	}
}

// TestAfterSignInEnd (signin-without-tmux design, *Ends*): a sign-in relay
// that drydock signin ended 75 (taken over) or 73 (declined), or a Feature
// too old for it ended 64 or 127, asks a plain Check, never the check after
// a sign-in that presses New. Control, same function: 0, claude's own 3 and
// 137 (a SIGKILLed victim), and an End or idle with no code, ask the check
// after a sign-in; a workspace going asks neither.
func TestAfterSignInEnd(t *testing.T) {
	code := func(c int) *int { return &c }
	reason := func(r terminal.Reason) *terminal.Reason { return &r }
	for _, c := range []struct {
		v    terminal.View
		want bool
	}{
		{terminal.View{Reason: reason(terminal.ReasonExited), ExitCode: code(75)}, false},
		{terminal.View{Reason: reason(terminal.ReasonExited), ExitCode: code(73)}, false},
		{terminal.View{Reason: reason(terminal.ReasonExited), ExitCode: code(64)}, false},
		{terminal.View{Reason: reason(terminal.ReasonExited), ExitCode: code(127)}, false},
		{terminal.View{Reason: reason(terminal.ReasonExited), ExitCode: code(0)}, true},
		{terminal.View{Reason: reason(terminal.ReasonExited), ExitCode: code(3)}, true},
		{terminal.View{Reason: reason(terminal.ReasonExited), ExitCode: code(137)}, true},
		{terminal.View{Reason: reason(terminal.ReasonClosed)}, true},
		{terminal.View{Reason: reason(terminal.ReasonIdle)}, true},
		{terminal.View{Reason: reason(terminal.ReasonWorkspace)}, false},
		{terminal.View{}, false},
	} {
		if got := AfterSignInEnd(c.v); got != c.want {
			r, x := "none", "none"
			if c.v.Reason != nil {
				r = string(*c.v.Reason)
			}
			if c.v.ExitCode != nil {
				x = fmt.Sprint(*c.v.ExitCode)
			}
			t.Errorf("reason %s, exit %s: %v, want %v", r, x, got, c.want)
		}
	}
}

// TestAnOlderFeatureSaysRebuild (signin-without-tmux design, owner's
// decision 1: no tmux fallback): a container whose drydock answers --web
// with 64 (it predates the flag) or 127 (no drydock) ends the relay with
// that code, which the relay turns into the rebuild sentence and OnEnd into
// a plain Check (TestAfterSignInEnd); nothing else is launched — no tmux —
// and Remove's --end, answered 64 or 127 too, is no error. Control: a 1
// from --end is one.
func TestAnOlderFeatureSaysRebuild(t *testing.T) {
	f := newFixture(t)
	id := f.workspace(t, 1, workspace.Running)
	run, log, dir := fakeDevcontainer(t)
	l := newSignInLauncher(f, run)
	ctx := context.Background()
	for i, c := range []string{"64", "127"} {
		os.WriteFile(filepath.Join(dir, "force-exit"), []byte(c), 0o600)
		rid := fmt.Sprintf("old%d", i)
		p, err := l.Launch(ctx, rid, id, 80, 24)
		if err != nil {
			t.Fatal(err)
		}
		<-p.Exited()
		if err := l.Remove(ctx, rid, false); err != nil {
			t.Errorf("exit %s: Remove: %v", c, err)
		}
	}
	cs := calls(log)
	if len(cs) != 4 || strings.Contains(strings.Join(cs, "\n"), "tmux") {
		t.Errorf("an older Feature ran %v; want --web and --end twice, and no tmux", cs)
	}
	os.WriteFile(filepath.Join(dir, "force-exit"), []byte("1"), 0o600)
	p, err := l.Launch(ctx, "new1", id, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	<-p.Exited()
	if err := l.Remove(ctx, "new1", false); err == nil {
		t.Error("control: --end exiting 1 is no error")
	}
}

// kill ends a launched process, as the relay does before Remove.
func kill(t *testing.T, p *terminal.Proc) {
	t.Helper()
	if proc, err := os.FindProcess(p.Pid()); err == nil {
		proc.Kill()
	}
	<-p.Exited()
}
