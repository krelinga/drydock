package feature

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// alpineImage is an image whose flock(1) is busybox's, with no -w.
const alpineImage = "alpine:3.20"

// installPackagesSection is install.sh's package step, from install_packages
// to the line before the downloads: everything that decides and installs
// flock(1), and the check after it.
func installPackagesSection(t *testing.T) string {
	t.Helper()
	s := read(filepath.Join(src, "install.sh"))
	const from, to = "\ninstall_packages() {\n", "\n# Every download goes through fetch"
	i, j := strings.Index(s, from), strings.Index(s, to)
	if i < 0 || j < i {
		t.Fatal("install.sh's package step is not where the test expects it")
	}
	sec := s[i:j]
	if !strings.Contains(sec, "flock") {
		t.Fatal("install.sh's package step no longer mentions flock")
	}
	return "set -eu\nsay() { echo \"drydock feature: $*\"; }\n" + sec
}

// TestInstallAddsAFlockWithWait: on Alpine, whose busybox flock has no -w,
// install.sh's package step installs one that has it, so drydock signin
// runs there. The control: the same image before that step has a flock
// that refuses -w, so the image is the case the step's capability check
// (not a check for the command's name) exists for.
func TestInstallAddsAFlockWithWait(t *testing.T) {
	need(t, "docker", "DRYDOCK_REQUIRE_DOCKER")
	if err := exec.Command("docker", "info").Run(); err != nil {
		if os.Getenv("DRYDOCK_REQUIRE_DOCKER") != "" {
			t.Fatalf("docker is unavailable and DRYDOCK_REQUIRE_DOCKER is set: %v", err)
		}
		t.Skip("docker is unavailable")
	}
	step := filepath.Join(t.TempDir(), "packages.sh")
	if err := os.WriteFile(step, []byte(installPackagesSection(t)), 0o644); err != nil {
		t.Fatal(err)
	}
	const check = `flock -s -w 0 /dev/null true >/dev/null 2>&1 && echo flock-w=yes || echo flock-w=no`
	// stdout alone: docker's pull progress, when the image is not cached,
	// goes to stderr and must not land ahead of the first check's line.
	cmd := exec.Command("docker", "run", "--rm", "-v", step+":/packages.sh:ro", alpineImage, "sh", "-c",
		check+"\nsh /packages.sh >/tmp/log 2>&1 || { echo install-failed; cat /tmp/log; exit 0; }\n"+check)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	o := string(out)
	if err != nil {
		t.Fatalf("docker run: %v\n%s\nstderr:\n%s", err, o, stderr.String())
	}
	// Control: busybox's flock, before the step, has no -w.
	if !strings.HasPrefix(o, "flock-w=no\n") {
		t.Fatalf("control: %s's own flock is not busybox's without -w:\n%s", alpineImage, o)
	}
	if strings.Contains(o, "install-failed") || !strings.HasSuffix(o, "flock-w=yes\n") {
		t.Errorf("install.sh's package step on %s left no flock with -w:\n%s", alpineImage, o)
	}
}
