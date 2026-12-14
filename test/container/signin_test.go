package container_test

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/krelinga/drydock/internal/claudetest"
	"github.com/krelinga/drydock/internal/config"
	"github.com/krelinga/drydock/internal/ephemeral"
	"github.com/krelinga/drydock/internal/events"
	"github.com/krelinga/drydock/internal/life"
	"github.com/krelinga/drydock/internal/login"
	"github.com/krelinga/drydock/internal/store"
	"github.com/krelinga/drydock/internal/subproc"
	"github.com/krelinga/drydock/internal/sys"
	"github.com/krelinga/drydock/internal/terminal"
)

// pinnedImage stands in for the Claude image: the sign-in container's image
// is whatever Images returns, and fakeclaude, built static, runs in busybox.
type pinnedImage string

func (p pinnedImage) Ensure(context.Context) (string, error) { return string(p), nil }

// fakeInContainer builds fakeclaude static and scripts it — plain
// interactive `claude` around the recorded login — with paths as the
// container sees them: the binary and its script at /opt/fake, the corpus at
// /fixtures, its state at /state. It returns the docker options that mount
// them and a Fake whose event log the test can read from the host.
func fakeInContainer(t *testing.T, accept string) ([]string, *claudetest.Fake) {
	t.Helper()
	dir, state := t.TempDir(), t.TempDir()
	bin := filepath.Join(dir, "claude")
	build := exec.Command("go", "build", "-o", bin, "github.com/krelinga/drydock/internal/claudetest/fakeclaude")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("building fakeclaude: %v\n%s", err, out)
	}
	s := claudetest.Script{Corpus: "/fixtures", StateDir: "/state", Interactive: true,
		Login: &claudetest.Login{Mode: claudetest.LoginAnswer, AcceptSHA256: claudetest.CodeSHA256(accept)}}
	js, _ := json.Marshal(s)
	if err := os.WriteFile(bin+".json", js, 0o644); err != nil {
		t.Fatal(err)
	}
	// The state directory is written by Drydock's uid in the container.
	os.Chmod(state, 0o777)
	corpus, _ := filepath.Abs(filepath.Join("..", "fixtures"))
	extra := []string{
		"--mount", "type=bind,source=" + dir + ",target=/opt/fake,readonly",
		"--mount", "type=bind,source=" + corpus + ",target=/fixtures,readonly",
		"--mount", "type=bind,source=" + state + ",target=/state",
	}
	return extra, &claudetest.Fake{Dir: dir, Path: bin, Script: claudetest.Script{StateDir: state}}
}

func signInLauncher(p, vol string, extra []string) login.SignInLauncher {
	run := subproc.Exec{}
	return login.SignInLauncher{Docker: login.DockerLauncher{Run: run, Volumes: manager(p),
		Image:  pinnedImage(config.DefaultCleanupImage),
		Volume: vol, LabelPrefix: p, UID: os.Getuid(), GID: os.Getgid(),
		Entrypoint: "/opt/fake/claude", Extra: extra}}
}

func loginCode() string {
	a, b := make([]byte, 12), make([]byte, 12)
	rand.Read(a)
	rand.Read(b)
	return "cnryC" + hex.EncodeToString(a) + "#cnryS" + hex.EncodeToString(b)
}

func newTerminalID() string {
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}

// term reads a Proc's PTY into a buffer the test can wait on.
type term struct {
	mu  sync.Mutex
	out bytes.Buffer
}

func readTerm(p *terminal.Proc) *term {
	tm := &term{}
	go func() {
		b := make([]byte, 4096)
		for {
			n, err := p.Master.Read(b)
			tm.mu.Lock()
			tm.out.Write(b[:n])
			tm.mu.Unlock()
			if err != nil {
				return
			}
		}
	}()
	return tm
}

func (tm *term) bytes() []byte {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	return bytes.Clone(tm.out.Bytes())
}

// waitFor waits until the stream holds want.
func (tm *term) waitFor(t *testing.T, want string) {
	t.Helper()
	for deadline := time.Now().Add(60 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if bytes.Contains(tm.bytes(), []byte(want)) {
			return
		}
	}
	t.Fatalf("never %q; %d bytes", want, len(tm.bytes()))
}

func signInContainers(t *testing.T, p string) string {
	t.Helper()
	return docker(t, "ps", "-aq", "--filter", "label="+p+"."+login.LabelLogin)
}

// signInContainer is the one container carrying terminal id's label, polled
// for until a deadline. Seeing the container's output does not mean a
// listing shows it yet: the daemon starts the process, whose output reaches
// the attached CLI, and only then records the container as running (moby's
// containerStart), and a busy daemon widens that gap. An empty listing is
// "not yet", never an id. It lists with --all, as the launcher's own list
// does.
func signInContainer(t *testing.T, p, id string) string {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		ids := strings.Fields(docker(t, "ps", "--all", "--quiet", "--no-trunc", "--filter", "label="+p+"."+login.LabelLogin+"="+id))
		switch {
		case len(ids) == 1:
			return ids[0]
		case len(ids) > 1:
			t.Fatalf("sign-in %s has %d containers: %v", id, len(ids), ids)
		case time.Now().After(deadline):
			t.Fatalf("sign-in %s: no container listed within 30s", id)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// terminals runs a terminal manager with *Sign in* on l, in a group of its
// own, as Serve's work.Child("terminal") runs it, stopped and waited for at
// the test's end; every end is sent on the returned channel.
func terminals(t *testing.T, l terminal.Launcher) (*terminal.Manager, chan terminal.View) {
	t.Helper()
	db, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "drydock.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	ended := make(chan terminal.View, 16)
	m := &terminal.Manager{Launchers: map[terminal.Kind]terminal.Launcher{terminal.KindSignIn: l},
		Events: events.New(db.DB, sys.RealClock{}), Clock: sys.RealClock{},
		OnEnd: func(_ context.Context, v terminal.View) { ended <- v }}
	g := life.NewGroup(context.Background())
	if err := m.Start(g); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if late := g.Wait(time.After(60 * time.Second)); late != nil {
			t.Errorf("the terminals' group did not end: %v", late)
		}
	})
	return m, ended
}

func waitEnded(t *testing.T, ended chan terminal.View) terminal.View {
	t.Helper()
	select {
	case v := <-ended:
		return v
	case <-time.After(90 * time.Second):
		t.Fatal("the sign-in never ended")
	}
	return terminal.View{}
}

// screenHas waits until owner's relay id shows want.
func screenHas(t *testing.T, m *terminal.Manager, id, owner, want string) {
	t.Helper()
	w, err := m.Watch(id, owner)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(90 * time.Second)
	for {
		f, changed := w.Next(-1)
		var text strings.Builder
		if f.Screen != nil {
			for _, l := range f.Screen.Lines {
				for _, r := range l {
					text.WriteString(r[0].(string))
				}
				text.WriteByte('\n')
			}
		}
		if strings.Contains(text.String(), want) {
			return
		}
		if changed == nil {
			t.Fatalf("the sign-in ended before %q: %+v", want, f.Terminal)
		}
		select {
		case <-changed:
		case <-deadline:
			t.Fatalf("never %q:\n%s", want, text.String())
		}
	}
}

// TestSignInPTYThroughDocker measures what the sign-in relies on, through
// the path Drydock takes — its own PTY handed to `docker run -it` — with
// fakeclaude's plain interactive `claude` in the container around the
// 2.1.289 login recordings:
//
//   - the container's terminal is a TTY sized to Drydock's PTY, at the
//     width chosen, from the start (fakeclaude records what it saw), and
//     its working folder is the sign-in's own tmpfs;
//   - the authorize URL arrives unbroken: the recording's, at 80 columns
//     and at 1000;
//   - the typed code is not echoed by either terminal: neither the code nor
//     either half is anywhere in the stream Drydock reads back, while the
//     verdict for it is (the control);
//   - the code arrives framed as typed, once, CR-terminated — fakeclaude
//     judges it — and is in no `docker inspect` of the running container;
//   - on `/exit` the container exits and removes itself.
func TestSignInPTYThroughDocker(t *testing.T) {
	needDocker(t)
	pullImage(t, config.DefaultCleanupImage)
	for _, cols := range []int{80, 1000} {
		t.Run(strconv.Itoa(cols), func(t *testing.T) {
			p := prefix(t)
			vol := claudeVolume(p)
			good, bad := loginCode(), loginCode()
			extra, fake := fakeInContainer(t, good)
			s := signInLauncher(p, vol, extra)
			id := newTerminalID()
			ctx := context.Background()
			proc, err := s.Launch(ctx, id, "", cols, 50)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { syscall.Kill(proc.Pid(), syscall.SIGKILL); s.Remove(ctx, id, true) })
			tm := readTerm(proc)

			tm.waitFor(t, "Choose the text style")
			proc.Master.Write([]byte("\r"))
			tm.waitFor(t, "Select login method")
			proc.Master.Write([]byte("\r"))
			tm.waitFor(t, "Paste code here")
			fixture := claudetest.FixtureLoginPrompt
			if cols == 80 {
				fixture = claudetest.FixtureLoginPrompt80
			}
			rec := claudetest.Transcript(t, fixture)
			url := regexp.MustCompile(`https://claude\.com/cai/oauth/authorize\?[^\s\x07\x1b]+`).Find(rec)
			if url == nil || !bytes.Contains(tm.bytes(), url) {
				t.Errorf("the recording's URL is not unbroken through docker")
			}
			starts := claudetest.Kind(fake.Events(t), claudetest.EventStart)
			if len(starts) != 1 || !starts[0].TTY || starts[0].Width != cols || starts[0].Height != 50 {
				t.Errorf("the container's terminal: %+v; want a TTY %dx50", starts, cols)
			}
			ctr := signInContainer(t, p, id)
			if wd := docker(t, "inspect", "-f", "{{.Config.WorkingDir}}", ctr); wd != login.SignInDir {
				t.Errorf("working folder %q; want %s", wd, login.SignInDir)
			}

			before := len(tm.bytes())
			proc.Master.Write([]byte(bad + "\r"))
			tm.waitFor(t, "Invalid code")
			if inspect := docker(t, "inspect", ctr); strings.Contains(inspect, bad) {
				t.Error("the code is in docker inspect")
			}
			proc.Master.Write([]byte(good + "\r"))
			tm.waitFor(t, "synthetic prompt")
			proc.Master.Write([]byte("/exit\r"))
			select {
			case <-proc.Exited():
			case <-time.After(30 * time.Second):
				t.Fatal("docker run did not exit after /exit")
			}
			out := tm.bytes()
			if !bytes.Contains(out[before:], []byte("Invalid code")) {
				t.Fatalf("control: the stream after the first code holds no verdict:\n%q", out[before:])
			}
			for _, c := range []string{good, bad} {
				x, y, _ := strings.Cut(c, "#")
				for _, part := range []string{c, x, y} {
					if bytes.Contains(out, []byte(part)) {
						t.Errorf("a typed code was echoed into the stream Drydock reads")
					}
				}
			}
			subs := claudetest.Kind(fake.Events(t), claudetest.EventSubmission)
			if len(subs) != 2 || subs[0].SHA256 != claudetest.CodeSHA256(bad) || subs[1].Verdict != "accepted" {
				t.Errorf("fakeclaude saw %+v", subs)
			}
			fake.NoViolations(t)
			for i := 0; signInContainers(t, p) != ""; i++ {
				if i > 100 {
					t.Fatalf("the sign-in container outlived its process: %s", signInContainers(t, p))
				}
				time.Sleep(100 * time.Millisecond)
			}
		})
	}
}

// TestSignInAgainstRealDocker is the relay over the real launcher: a fresh
// volume made labelled and given to Drydock's uid; a container killed
// mid-sign-in ends the terminal and leaves nothing; End removes the
// container; a docker CLI killed alone leaves its container running —
// measured, and the reason Remove and the boot sweep go by label — and the
// sweep removes it; a sign-in ended by `/exit` leaves nothing; and a volume
// another uid owns is refused, in Drydock's own sentence naming both uids,
// before anything is written into it.
func TestSignInAgainstRealDocker(t *testing.T) {
	needDocker(t)
	pullImage(t, config.DefaultCleanupImage)
	p := prefix(t)
	vol := claudeVolume(p)
	good := loginCode()
	extra, _ := fakeInContainer(t, good)
	s := signInLauncher(p, vol, extra)
	m, ended := terminals(t, s)
	ctx := context.Background()
	const owner = "operator"
	open := func() string {
		t.Helper()
		v, err := m.Open(ctx, terminal.OpenRequest{Owner: owner, Kind: terminal.KindSignIn, Cols: 80, Rows: 24})
		if err != nil {
			t.Fatal(err)
		}
		return v.ID
	}

	// A container killed mid-sign-in.
	id := open()
	screenHas(t, m, id, owner, "Choose the text style")
	if got := docker(t, "volume", "inspect", "-f", `{{index .Labels "`+p+`.claude-config"}}`, vol); got != "true" {
		t.Errorf("the volume the sign-in made is not labelled: %q", got)
	}
	ownerOf := docker(t, "run", "--rm", "--network", "none", "--mount", "type=volume,source="+vol+",target=/v,readonly",
		"--entrypoint", "stat", config.DefaultCleanupImage, "-c", "%u:%g %a", "/v")
	if want := strconv.Itoa(os.Getuid()) + ":" + strconv.Itoa(os.Getgid()) + " 700"; ownerOf != want {
		t.Errorf("the fresh volume is %q; want %q, as a workspace's first mount would leave it", ownerOf, want)
	}
	docker(t, append([]string{"kill"}, strings.Fields(signInContainers(t, p))...)...)
	if v := waitEnded(t, ended); v.ID != id || *v.Reason != terminal.ReasonExited {
		t.Errorf("killed: %+v", v)
	}
	if left := signInContainers(t, p); left != "" {
		t.Errorf("left behind: %s", left)
	}

	// End.
	id = open()
	screenHas(t, m, id, owner, "Choose the text style")
	m.Close(id, owner)
	if v := waitEnded(t, ended); *v.Reason != terminal.ReasonClosed {
		t.Errorf("End: %+v", v)
	}
	if left := signInContainers(t, p); left != "" {
		t.Errorf("End left %s", left)
	}

	// The CLI killed alone: the container stays — so Drydock removes by
	// label, and boot sweeps.
	tid := newTerminalID()
	proc, err := s.Launch(ctx, tid, "", 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	tm := readTerm(proc)
	tm.waitFor(t, "Choose the text style")
	syscall.Kill(proc.Pid(), syscall.SIGKILL)
	<-proc.Exited()
	time.Sleep(time.Second)
	if signInContainers(t, p) == "" {
		t.Error("measured: with the docker CLI killed, its container went too — the sweep would be unneeded")
	}
	// Boot's sweep in a process that has just started: its own registry,
	// holding nothing.
	if gone, err := (&ephemeral.Registry{}).Sweep(ctx, subproc.Exec{}, p, ephemeral.Kinds, nil); err != nil || len(gone) != 1 {
		t.Errorf("sweep: %v, %v; want 1", gone, err)
	}
	if left := signInContainers(t, p); left != "" {
		t.Errorf("the sweep left %s", left)
	}
	s.Remove(ctx, tid, true) // its lease

	// A sign-in to the end.
	id = open()
	screenHas(t, m, id, owner, "Choose the text style")
	m.Input(id, owner, terminal.Input{Key: "enter"})
	screenHas(t, m, id, owner, "Select login method")
	m.Input(id, owner, terminal.Input{Key: "enter"})
	screenHas(t, m, id, owner, "Paste code here")
	m.Input(id, owner, terminal.Input{Line: []byte(good)})
	screenHas(t, m, id, owner, "synthetic prompt")
	m.Input(id, owner, terminal.Input{Line: []byte("/exit")})
	if v := waitEnded(t, ended); *v.Reason != terminal.ReasonExited || v.ExitCode == nil || *v.ExitCode != 0 {
		t.Errorf("after /exit: %+v", v)
	}
	if left := signInContainers(t, p); left != "" {
		t.Errorf("after the sign-in: %s", left)
	}

	// A volume another uid owns: refused in Drydock's sentence, and nothing
	// written.
	other := vol + ".other"
	t.Cleanup(func() { exec.Command("docker", "volume", "rm", "-f", other).Run() })
	if _, err := (manager(p)).EnsureClaudeVolume(ctx, other); err != nil {
		t.Fatal(err)
	}
	docker(t, "run", "--rm", "--network", "none", "--mount", "type=volume,source="+other+",target=/v",
		"--entrypoint", "sh", config.DefaultCleanupImage, "-c", "touch /v/.claude.json && chown -R 4242:4242 /v")
	_, err = signInLauncher(p, other, extra).Launch(ctx, newTerminalID(), "", 80, 24)
	var le *login.LaunchError
	if !errors.As(err, &le) || le.Problem != login.ProblemVolumeOwner || !strings.Contains(le.Sentence(), "uid 4242") {
		t.Errorf("a foreign-owned volume: %v", err)
	}
	if got := docker(t, "run", "--rm", "--network", "none", "--mount", "type=volume,source="+other+",target=/v,readonly",
		"--entrypoint", "stat", config.DefaultCleanupImage, "-c", "%u", "/v"); got != "4242" {
		t.Errorf("the refusal changed the owner to %s", got)
	}
}

// slowCreate is a docker whose `run` creates its container late, from a
// process the CLI's death does not reach, while the CLI itself hangs. That is
// a `docker run` killed with its create request in flight, which the daemon
// finishes anyway (measured on Docker 29.8.2: the container lists tens of
// milliseconds after the CLI is gone, longer on a busy daemon). It writes
// dir/started when `run` is asked for, and dir/created, holding the
// container's id, once the late create has landed.
//
// The CLI is the session leader of the sign-in's PTY, so its death hangs up
// the terminal and SIGHUPs the terminal's foreground process group, which is
// the wrapper's own. A child forked with `&` stays in that group until setsid
// moves it out. So `started` is written only after the late create's process
// has reported from its own session through dir/ready, a FIFO the wrapper
// blocks on. Writing `started` before the fork let a cancel that arrived in
// the gap kill the child along with the CLI, and the create never ran. That
// was CI's `created never appeared; create said ""`. The wrapper sleeps
// before the fork on purpose. The sleep stands in for a slow fork on a busy
// runner, so every run depends on the handshake instead of usually winning
// the race.
//
// Each stage leaves a file (ready, detached, creating, create.err), so a
// failure says how far the late create got.
func slowCreate(t *testing.T, delay time.Duration) (bin, dir string) {
	t.Helper()
	real, err := exec.LookPath("docker")
	if err != nil {
		t.Fatal(err)
	}
	dir = t.TempDir()
	bin = filepath.Join(t.TempDir(), "docker")
	// The detached part: $0 is dir, $1 the delay, the rest the run's args.
	// The write to ready is bounded. A wrapper killed before it opened ready
	// would otherwise leave this process blocked in open(2) for good, in its
	// own session where no cleanup reaches it. Unread, it exits without
	// creating anything, rather than landing a container after the test's
	// own cleanup has run.
	late := `: >"$0/detached"; echo ok | timeout 30 tee "$0/ready" >/dev/null || exit 0; ` +
		`sleep "$1"; shift; : >"$0/creating"; ` +
		real + ` create "$@" >"$0/created.tmp" 2>"$0/create.err" && mv "$0/created.tmp" "$0/created"`
	script := `#!/bin/sh
d=` + dir + `
if [ "$1" = run ]; then
	shift
	mkfifo "$d/ready" || exit 125
	(sleep 0.2; exec setsid sh -c '` + late + `' "$d" ` +
		strconv.FormatFloat(delay.Seconds(), 'f', 3, 64) + ` "$@" </dev/null >/dev/null 2>&1) &
	read -r _ <"$d/ready"
	: >"$d/started"
	exec sleep 600
fi
exec ` + real + ` "$@"
`
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, dir
}

// waitFile waits for path to exist and returns its contents. At the
// deadline it says which of slowCreate's stages were reached and what the
// create wrote to stderr.
func waitFile(t *testing.T, path string, within time.Duration) string {
	t.Helper()
	for deadline := time.Now().Add(within); ; time.Sleep(20 * time.Millisecond) {
		if b, err := os.ReadFile(path); err == nil {
			return strings.TrimSpace(string(b))
		}
		if time.Now().After(deadline) {
			d := filepath.Dir(path)
			var reached []string
			for _, stage := range []string{"ready", "detached", "started", "creating"} {
				if _, err := os.Stat(filepath.Join(d, stage)); err == nil {
					reached = append(reached, stage)
				}
			}
			said := "nothing (no create.err)"
			if errs, err := os.ReadFile(filepath.Join(d, "create.err")); err == nil {
				said = strconv.Quote(string(errs))
			}
			t.Fatalf("%s never appeared within %s; stages reached %v; create said %s", path, within, reached, said)
		}
	}
}

// TestSignInEndDuringCreate: a sign-in ended while its `docker run` is still
// creating the container leaves nothing behind. The CLI is killed and the
// create lands after it, so the Remove that follows the kill must wait for
// it; otherwise the container, created but never started (--rm needs a
// start), holds the shared volume until something sweeps it. The control is
// the late create itself: a container carrying this sign-in's label was made
// after the kill.
func TestSignInEndDuringCreate(t *testing.T) {
	needDocker(t)
	pullImage(t, config.DefaultCleanupImage)
	p := prefix(t)
	vol := claudeVolume(p)
	extra, _ := fakeInContainer(t, loginCode())
	ctx := context.Background()

	bin, dir := slowCreate(t, time.Second)
	slow := subproc.Exec{Resolver: subproc.FixedResolver{"docker": bin}}
	s := signInLauncher(p, vol, extra)
	s.Docker.Run, s.Docker.PTY = slow, slow
	// Far past the late create, which lands about a second after the End,
	// so a slow daemon's `docker create` cannot outlast it. Remove stops
	// waiting once the container lists, so a passing run pays nothing.
	s.Docker.RemoveSettle = login.MaxRemoveSettle
	m, ended := terminals(t, s)
	v, err := m.Open(ctx, terminal.OpenRequest{Owner: "operator", Kind: terminal.KindSignIn, Cols: 80, Rows: 24})
	if err != nil {
		t.Fatal(err)
	}
	waitFile(t, filepath.Join(dir, "started"), 60*time.Second)
	if err := m.Close(v.ID, "operator"); err != nil {
		t.Fatal(err)
	}
	waitEnded(t, ended)
	created := waitFile(t, filepath.Join(dir, "created"), 2*time.Minute)
	if !regexp.MustCompile(`^[0-9a-f]{64}$`).MatchString(created) {
		t.Fatalf("control: the late create made %q", created)
	}
	if left := signInContainers(t, p); left != "" {
		t.Errorf("a sign-in ended during its create left %s, created after its CLI was killed", left)
	}
}
