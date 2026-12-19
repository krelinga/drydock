package feature

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The managed-settings policy that switches claude.ai connectors off (design
// §11, "claude.ai connectors are off"): install.sh's step that writes it, and
// drydock-preflight's check that it holds. Both are run on the host against a
// directory of the test's own standing in for /etc/claude-code; the files
// are made root's with sudo, as the install (root) makes them, so the
// ownership checks are real.

const (
	policyDir = "/etc/claude-code"
	denyRule  = "mcp__claude_ai_*"
)

// needRootFiles skips (fails, with DRYDOCK_REQUIRE_SUDO) without passwordless
// sudo, and refuses to run as root: preflight's "not writable by the remote
// user" check is vacuous for root.
func needRootFiles(t *testing.T) {
	t.Helper()
	if os.Getuid() == 0 {
		if os.Getenv("DRYDOCK_REQUIRE_SUDO") != "" {
			t.Fatal("DRYDOCK_REQUIRE_SUDO is set and the test runs as root, for which every file is writable")
		}
		t.Skip("runs as root, for which every file is writable")
	}
	if err := exec.Command("sudo", "-n", "true").Run(); err != nil {
		if os.Getenv("DRYDOCK_REQUIRE_SUDO") != "" {
			t.Fatalf("DRYDOCK_REQUIRE_SUDO is set and there is no passwordless sudo, for root-owned files: %v", err)
		}
		t.Skip("no passwordless sudo, for root-owned files")
	}
	need(t, "jq", "")
}

// policyRoot is a directory for the test whose root-owned contents are
// removed by sudo before t.TempDir's own cleanup runs.
func policyRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	t.Cleanup(func() { exec.Command("sudo", "-n", "rm", "-rf", filepath.Join(root, "p")).Run() })
	return root
}

func sudo(t *testing.T, args ...string) {
	t.Helper()
	if out, err := exec.Command("sudo", append([]string{"-n"}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("sudo %v: %v\n%s", args, err, out)
	}
}

// rootFile writes content to path as root, with mode.
func rootFile(t *testing.T, path, content, mode string) {
	t.Helper()
	sudo(t, "mkdir", "-p", filepath.Dir(path))
	sudo(t, "chmod", "0755", filepath.Dir(path))
	cmd := exec.Command("sudo", "-n", "tee", path)
	cmd.Stdin = strings.NewReader(content)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sudo tee %s: %v\n%s", path, err, out)
	}
	sudo(t, "chmod", mode, path)
}

// policyStep is install.sh's policy step, between its markers, with its
// directory moved to dir, then the call.
func policyStep(t *testing.T, dir string) string {
	t.Helper()
	s := read(filepath.Join(src, "install.sh"))
	const from, to = "\n# --- claude policy: begin\n", "\n# --- claude policy: end\n"
	i, j := strings.Index(s, from), strings.Index(s, to)
	if i < 0 || j < i {
		t.Fatal("install.sh's policy step is not where the test expects it")
	}
	sec := s[i:j]
	const line = "\nCLAUDE_POLICY_DIR=" + policyDir + "\n"
	if strings.Count(sec, line) != 1 {
		t.Fatalf("install.sh's policy step does not set CLAUDE_POLICY_DIR=%s once", policyDir)
	}
	sec = strings.Replace(sec, line, "\nCLAUDE_POLICY_DIR="+shq(dir)+"\n", 1)
	return "set -eu\n" + sec + "\nwrite_claude_policy\n"
}

// runPolicyStep runs the step as root, as the install does.
func runPolicyStep(t *testing.T, dir string) (string, error) {
	t.Helper()
	script := filepath.Join(t.TempDir(), "policy.sh")
	if err := os.WriteFile(script, []byte(policyStep(t, dir)), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("sudo", "-n", "env", "PATH=/usr/local/bin:/usr/bin:/bin", "sh", script).CombinedOutput()
	return string(out), err
}

func readPolicy(t *testing.T, path string) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(read(path)), &m); err != nil {
		t.Fatalf("%s is not a JSON object: %v\n%s", path, err, read(path))
	}
	return m
}

func denyOf(m map[string]any) []any {
	p, _ := m["permissions"].(map[string]any)
	d, _ := p["deny"].([]any)
	return d
}

func statOwnerMode(t *testing.T, path string) string {
	t.Helper()
	out, err := exec.Command("stat", "-c", "%u %a", path).Output()
	if err != nil {
		t.Fatalf("stat %s: %v", path, err)
	}
	return strings.TrimSpace(string(out))
}

// TestPolicyFreshInstall: on an image with no managed settings, the step
// writes one that turns connectors off and denies their tools, root's and
// not writable by anyone else, in a directory that is root's; a second run
// (a rebuild's) adds nothing twice; and preflight, run as the remote user
// would, finds nothing to say about it — neither the connectors check nor
// the env-block check, which reads the same file.
func TestPolicyFreshInstall(t *testing.T) {
	needRootFiles(t)
	dir := filepath.Join(policyRoot(t), "p", "claude-code")
	if out, err := runPolicyStep(t, dir); err != nil {
		t.Fatalf("the policy step failed on a fresh image: %v\n%s", err, out)
	}
	f := filepath.Join(dir, "managed-settings.json")
	m := readPolicy(t, f)
	if m["disableClaudeAiConnectors"] != true {
		t.Errorf("disableClaudeAiConnectors is %v, not true", m["disableClaudeAiConnectors"])
	}
	if d := denyOf(m); !reflect.DeepEqual(d, []any{denyRule}) {
		t.Errorf("permissions.deny is %v, not [%s]", d, denyRule)
	}
	if got := statOwnerMode(t, f); got != "0 644" {
		t.Errorf("the file is %q (uid mode), not root's 0644", got)
	}
	if got := statOwnerMode(t, dir); got != "0 755" {
		t.Errorf("its directory is %q (uid mode), not root's 0755", got)
	}
	if left, _ := filepath.Glob(filepath.Join(dir, ".managed-settings.*")); len(left) != 0 {
		t.Errorf("the step left temporary files: %v", left)
	}
	if out, err := runPolicyStep(t, dir); err != nil {
		t.Fatalf("the policy step failed run again: %v\n%s", err, out)
	}
	if d := denyOf(readPolicy(t, f)); !reflect.DeepEqual(d, []any{denyRule}) {
		t.Errorf("run again, permissions.deny is %v, not [%s] once", d, denyRule)
	}
	if lines := policyLines(t, dir); len(lines) != 0 {
		t.Errorf("preflight refuses the policy the install wrote:\n%s", strings.Join(lines, "\n"))
	}
}

// TestPolicyMergesAnImagesFile: an image's own managed settings keep every
// key — its env, its other permissions, its other deny rules, keys the step
// knows nothing of — and gain the two; a false it set is made true. The
// control is the key the image set to false: it is in the file before the
// step, so the step did read the image's file, not write a new one beside it.
func TestPolicyMergesAnImagesFile(t *testing.T) {
	needRootFiles(t)
	dir := filepath.Join(policyRoot(t), "p", "claude-code")
	f := filepath.Join(dir, "managed-settings.json")
	const image = `{"disableClaudeAiConnectors": false, "env": {"FOO": "1"}, "companyAnnouncements": ["hello"],
		"permissions": {"allow": ["Bash(ls)"], "deny": ["Bash(rm -rf *)"], "defaultMode": "default"}}`
	rootFile(t, f, image, "0644")
	if m := readPolicy(t, f); m["disableClaudeAiConnectors"] != false {
		t.Fatalf("control: the image's file does not set the key false: %v", m)
	}
	if out, err := runPolicyStep(t, dir); err != nil {
		t.Fatalf("the policy step failed on an image's valid file: %v\n%s", err, out)
	}
	m := readPolicy(t, f)
	if m["disableClaudeAiConnectors"] != true {
		t.Errorf("disableClaudeAiConnectors is %v, not true", m["disableClaudeAiConnectors"])
	}
	if !reflect.DeepEqual(m["env"], map[string]any{"FOO": "1"}) || !reflect.DeepEqual(m["companyAnnouncements"], []any{"hello"}) {
		t.Errorf("the image's own keys did not survive: %v", m)
	}
	p, _ := m["permissions"].(map[string]any)
	if !reflect.DeepEqual(p["allow"], []any{"Bash(ls)"}) || p["defaultMode"] != "default" {
		t.Errorf("the image's permissions did not survive: %v", p)
	}
	if d := denyOf(m); !reflect.DeepEqual(d, []any{"Bash(rm -rf *)", denyRule}) {
		t.Errorf("permissions.deny is %v, not the image's rule then %s", d, denyRule)
	}
}

// TestPolicyRefusesAFileItCannotMerge: an image's managed settings that are
// not JSON, are empty, are not an object, are several objects (which jq would
// filter one by one and Claude Code cannot parse), or carry a permissions or a deny
// of the wrong shape fail the install by name and are left exactly as they
// were, with no temporary file beside them. The control, in the same
// function and directory: a valid file is merged and the step succeeds.
func TestPolicyRefusesAFileItCannotMerge(t *testing.T) {
	needRootFiles(t)
	dir := filepath.Join(policyRoot(t), "p", "claude-code")
	f := filepath.Join(dir, "managed-settings.json")
	rootFile(t, f, `{"env": {}}`, "0644")
	if out, err := runPolicyStep(t, dir); err != nil {
		t.Fatalf("control: the policy step failed on a valid file: %v\n%s", err, out)
	}
	if readPolicy(t, f)["disableClaudeAiConnectors"] != true {
		t.Fatal("control: the valid file was not merged")
	}
	for _, bad := range []string{"not json", "", "[]", "{\"a\": 1}\n{\"b\": 2}", `"a string"`, `{"permissions": []}`, `{"permissions": {"deny": "Bash"}}`} {
		rootFile(t, f, bad, "0644")
		out, err := runPolicyStep(t, dir)
		if err == nil {
			t.Errorf("the policy step accepted %q", bad)
		} else if !strings.Contains(out, "drydock feature: "+f+", which this image ships, is not a single JSON object") {
			t.Errorf("the policy step failed on %q without naming the file:\n%s", bad, out)
		}
		if got := read(f); got != bad {
			t.Errorf("the policy step changed %q to %q", bad, got)
		}
		if left, _ := filepath.Glob(filepath.Join(dir, ".managed-settings.*")); len(left) != 0 {
			t.Errorf("the step left temporary files after %q: %v", bad, left)
		}
	}
}

// TestPolicyRefusesALinkedDirectory: an image whose managed-settings
// directory is a symbolic link fails the install by name, and neither the
// link nor what it points at is touched (chown and chmod would follow it).
// The control, in the same function: the same step on a plain directory
// beside it succeeds.
func TestPolicyRefusesALinkedDirectory(t *testing.T) {
	needRootFiles(t)
	p := filepath.Join(policyRoot(t), "p")
	if out, err := runPolicyStep(t, filepath.Join(p, "plain", "claude-code")); err != nil {
		t.Fatalf("control: the policy step failed on a plain directory: %v\n%s", err, out)
	}
	target := t.TempDir()
	before := statOwnerMode(t, target)
	link := filepath.Join(p, "claude-code")
	sudo(t, "ln", "-s", target, link)
	out, err := runPolicyStep(t, link)
	if err == nil {
		t.Error("the policy step accepted a directory that is a symbolic link")
	} else if !strings.Contains(out, "drydock feature: "+link+", which this image ships, is a symbolic link") {
		t.Errorf("the policy step failed on a linked directory without naming it:\n%s", out)
	}
	if got := statOwnerMode(t, target); got != before || !strings.HasPrefix(got, userID()+" ") {
		t.Errorf("the link's target is %q (uid mode), not left the user's %q", got, before)
	}
	if left, _ := os.ReadDir(target); len(left) != 0 {
		t.Errorf("the step wrote into the link's target: %v", left)
	}
}

// preflightAt is drydock-preflight with its managed-settings directory moved
// to dir.
func preflightAt(t *testing.T, dir string) string {
	t.Helper()
	s := read(filepath.Join(src, "bin", "drydock-preflight"))
	const line = "\nmanaged_dir=" + policyDir + "\n"
	if strings.Count(s, line) != 1 {
		t.Fatalf("drydock-preflight does not set managed_dir=%s once", policyDir)
	}
	if strings.Count(s, policyDir) != 1 {
		t.Fatalf("drydock-preflight names %s other than through managed_dir", policyDir)
	}
	p := filepath.Join(t.TempDir(), "drydock-preflight")
	if err := os.WriteFile(p, []byte(strings.Replace(s, line, "\nmanaged_dir="+shq(dir)+"\n", 1)), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// policyLines runs preflight, as the test's user, against dir and returns
// its lines about the managed settings. CLAUDE_CONFIG_DIR is set elsewhere
// than the Feature's, so one later check always fails and preflight's last
// line is always printed: the run is asserted to have got there, so an empty
// result is preflight having checked and found nothing, not having stopped.
func policyLines(t *testing.T, dir string) []string {
	t.Helper()
	cmd := exec.Command(preflightAt(t, dir))
	cmd.Dir = t.TempDir()
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "CLAUDE_CONFIG_DIR=/nonexistent/claude"}
	out, err := cmd.CombinedOutput()
	if !strings.Contains(string(out), "this container is not fit to run") {
		t.Fatalf("preflight did not run to its end (%v):\n%s", err, out)
	}
	var lines []string
	for _, l := range strings.Split(string(out), "\n") {
		if strings.Contains(l, dir) || strings.Contains(l, "claude.ai connectors") {
			lines = append(lines, l)
		}
	}
	return lines
}

// TestPreflightRefusesConnectorsOn: preflight refuses, by name, a container
// whose managed settings are missing, set the key false, leave it out, are
// not JSON, are the remote user's, are writable by the remote user, or sit
// in a directory the remote user owns or can write.
// It refuses, too, a drop-in that sets the key to anything but true (a later
// policy document's false replaces the main file's), a file of several JSON
// documents, a drop-in or drop-in directory that is the remote user's —
// owned read-only included, which only the owner check catches — and a
// symbolic link anywhere among them, dangling included. The control
// comes first in the same function: the policy as the install writes it,
// root's, beside root's drop-ins that set the key true or leave it out,
// draws no line at all.
func TestPreflightRefusesConnectorsOn(t *testing.T) {
	needRootFiles(t)
	root := policyRoot(t)
	const good = `{"disableClaudeAiConnectors": true, "permissions": {"deny": ["mcp__claude_ai_*"]}}`
	cases := []struct {
		name  string
		setup func(dir, f string)
		want  string
	}{
		{"missing", func(dir, f string) { sudo(t, "mkdir", "-p", dir) }, f0 + " is missing, so claude.ai connectors would be on"},
		{"false", func(dir, f string) { rootFile(t, f, `{"disableClaudeAiConnectors": false}`, "0644") },
			f0 + " does not set disableClaudeAiConnectors to true"},
		{"left out", func(dir, f string) { rootFile(t, f, `{"permissions": {"deny": ["mcp__claude_ai_*"]}}`, "0644") },
			f0 + " does not set disableClaudeAiConnectors to true"},
		{"a string", func(dir, f string) { rootFile(t, f, `{"disableClaudeAiConnectors": "true"}`, "0644") },
			f0 + " does not set disableClaudeAiConnectors to true"},
		{"not json", func(dir, f string) { rootFile(t, f, `{`, "0644") }, f0 + " does not set disableClaudeAiConnectors to true"},
		// The good document first: without the length guard, .[0] would pass
		// a file Claude Code cannot parse.
		{"two documents", func(dir, f string) { rootFile(t, f, good+"\n{}", "0644") },
			f0 + " does not set disableClaudeAiConnectors to true"},
		{"the user's file", func(dir, f string) {
			rootFile(t, f, good, "0644")
			sudo(t, "chown", userID(), f)
		}, f0 + " is not root's alone"},
		// 0444: not writable, so only the owner check catches it (the owner can chmod it back).
		{"the user's read-only file", func(dir, f string) {
			rootFile(t, f, good, "0444")
			sudo(t, "chown", userID(), f)
		}, f0 + " is not root's alone"},
		{"writable by the user", func(dir, f string) { rootFile(t, f, good, "0666") }, f0 + " is not root's alone"},
		{"the user's directory", func(dir, f string) {
			rootFile(t, f, good, "0644")
			sudo(t, "chown", userID(), dir)
		}, d0 + " is not root's alone"},
		{"a directory the user can write", func(dir, f string) {
			rootFile(t, f, good, "0644")
			sudo(t, "chmod", "0777", dir)
		}, d0 + " is not root's alone"},
		{"the user's read-only directory", func(dir, f string) {
			rootFile(t, f, good, "0644")
			sudo(t, "chown", userID(), dir)
			sudo(t, "chmod", "0555", dir)
		}, d0 + " is not root's alone"},
		// A later policy document's value replaces an earlier one's (2.1.289's merge).
		{"a drop-in's false", func(dir, f string) {
			rootFile(t, f, good, "0644")
			rootFile(t, filepath.Join(dir, "managed-settings.d", "50-x.json"), `{"disableClaudeAiConnectors": false}`, "0644")
		}, x0 + " sets disableClaudeAiConnectors to something other than true"},
		// Not an override (an invalid value of a restrictive key is read as
		// true), but refused all the same: not true.
		{"a drop-in's null", func(dir, f string) {
			rootFile(t, f, good, "0644")
			rootFile(t, filepath.Join(dir, "managed-settings.d", "50-x.json"), `{"disableClaudeAiConnectors": null}`, "0644")
		}, x0 + " sets disableClaudeAiConnectors to something other than true"},
		// The harmless document first, so only the length guard catches it.
		{"a drop-in of two documents", func(dir, f string) {
			rootFile(t, f, good, "0644")
			rootFile(t, filepath.Join(dir, "managed-settings.d", "50-x.json"), "{}\n{\"disableClaudeAiConnectors\": false}", "0644")
		}, x0 + " sets disableClaudeAiConnectors to something other than true"},
		{"the user's drop-in", func(dir, f string) {
			rootFile(t, f, good, "0644")
			rootFile(t, filepath.Join(dir, "managed-settings.d", "50-x.json"), `{}`, "0444")
			sudo(t, "chown", userID(), filepath.Join(dir, "managed-settings.d", "50-x.json"))
		}, x0 + " is not root's alone"},
		{"the user's drop-in directory", func(dir, f string) {
			rootFile(t, f, good, "0644")
			sudo(t, "mkdir", "-p", filepath.Join(dir, "managed-settings.d"))
			sudo(t, "chown", userID(), filepath.Join(dir, "managed-settings.d"))
			sudo(t, "chmod", "0555", filepath.Join(dir, "managed-settings.d"))
		}, d0 + "/managed-settings.d is not root's alone"},
		{"a drop-in directory the user can write", func(dir, f string) {
			rootFile(t, f, good, "0644")
			sudo(t, "mkdir", "-p", filepath.Join(dir, "managed-settings.d"))
			sudo(t, "chmod", "0777", filepath.Join(dir, "managed-settings.d"))
		}, d0 + "/managed-settings.d is not root's alone"},
		// Symbolic links, root's: stat reads the link, and a dangling one
		// looks absent, so only the link check catches these.
		{"a link to the user's drop-in", func(dir, f string) {
			rootFile(t, f, good, "0644")
			target := userFile(t, `{}`, 0o444)
			rootDir(t, filepath.Join(dir, "managed-settings.d"))
			sudo(t, "ln", "-s", target, filepath.Join(dir, "managed-settings.d", "50-x.json"))
		}, x0 + " is a symbolic link"},
		{"a dangling drop-in link", func(dir, f string) {
			rootFile(t, f, good, "0644")
			rootDir(t, filepath.Join(dir, "managed-settings.d"))
			sudo(t, "ln", "-s", filepath.Join(t.TempDir(), "later.json"), filepath.Join(dir, "managed-settings.d", "50-x.json"))
		}, x0 + " is a symbolic link"},
		{"a link to the user's drop-in directory", func(dir, f string) {
			rootFile(t, f, good, "0644")
			target := t.TempDir()
			if err := os.Chmod(target, 0o555); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(target, 0o755) })
			sudo(t, "ln", "-s", target, filepath.Join(dir, "managed-settings.d"))
		}, d0 + "/managed-settings.d is a symbolic link"},
		{"a link as the main file", func(dir, f string) {
			target := filepath.Join(filepath.Dir(dir), "real", "managed-settings.json")
			rootFile(t, target, good, "0644")
			rootDir(t, dir)
			sudo(t, "ln", "-s", target, f)
		}, f0 + " is a symbolic link"},
		{"a link as the directory", func(dir, f string) {
			target := filepath.Join(filepath.Dir(dir), "real")
			rootFile(t, filepath.Join(target, "managed-settings.json"), good, "0644")
			sudo(t, "ln", "-s", target, dir)
		}, d0 + " is a symbolic link"},
	}

	// The control: the policy as installed, root's.
	ok := filepath.Join(root, "p", "ok", "claude-code")
	rootFile(t, filepath.Join(ok, "managed-settings.json"), good, "0644")
	rootFile(t, filepath.Join(ok, "managed-settings.d", "10-true.json"), `{"disableClaudeAiConnectors": true}`, "0644")
	rootFile(t, filepath.Join(ok, "managed-settings.d", "20-other.json"), `{"env": {"FOO": "1"}}`, "0644")
	if lines := policyLines(t, ok); len(lines) != 0 {
		t.Fatalf("control: preflight refuses the policy as installed:\n%s", strings.Join(lines, "\n"))
	}

	for i, c := range cases {
		dir := filepath.Join(root, "p", string(rune('a'+i)), "claude-code")
		f := filepath.Join(dir, "managed-settings.json")
		c.setup(dir, f)
		want := strings.NewReplacer(f0, f, d0, dir, x0, filepath.Join(dir, "managed-settings.d", "50-x.json")).Replace(c.want)
		lines := policyLines(t, dir)
		found := false
		for _, l := range lines {
			found = found || strings.Contains(l, "drydock feature: "+want)
		}
		if !found {
			t.Errorf("%s: preflight did not say %q; its lines about the policy:\n%s", c.name, want, strings.Join(lines, "\n"))
		}
	}
}

// Placeholders for a case's file and directory, replaced once each case's
// own paths are known.
const f0, d0, x0 = "\x00file", "\x00dir", "\x00drop-in"

// rootDir makes dir, root's, 0755.
func rootDir(t *testing.T, dir string) {
	t.Helper()
	sudo(t, "mkdir", "-p", dir)
	sudo(t, "chmod", "0755", dir)
}

// userFile is a file of the test's user, outside any policy directory.
func userFile(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "x.json")
	if err := os.WriteFile(p, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
	return p
}

func userID() string {
	return strings.TrimSpace(func() string { o, _ := exec.Command("id", "-u").Output(); return string(o) }())
}

// TestPreflightReadsTheDropIns: Claude Code applies the env block of every
// managed drop-in (managed-settings.d/*.json) as it does the main file's, so
// preflight checks them too: one that sets DISABLE_GROWTHBOOK is refused by
// name. The control is a drop-in with a harmless env beside the same main
// file, which draws no line.
func TestPreflightReadsTheDropIns(t *testing.T) {
	needRootFiles(t)
	dir := filepath.Join(policyRoot(t), "p", "claude-code")
	rootFile(t, filepath.Join(dir, "managed-settings.json"), `{"disableClaudeAiConnectors": true}`, "0644")
	drop := filepath.Join(dir, "managed-settings.d", "10-image.json")
	rootFile(t, drop, `{"env": {"FOO": "1"}}`, "0644")
	if lines := policyLines(t, dir); len(lines) != 0 {
		t.Fatalf("control: preflight refuses a harmless drop-in:\n%s", strings.Join(lines, "\n"))
	}
	rootFile(t, drop, `{"env": {"FOO": "1", "DISABLE_GROWTHBOOK": "1"}}`, "0644")
	want := "drydock feature: DISABLE_GROWTHBOOK is set in the env block of " + drop
	lines := policyLines(t, dir)
	if len(lines) != 1 || !strings.Contains(lines[0], want) {
		t.Errorf("preflight did not say %q, and only that:\n%s", want, strings.Join(lines, "\n"))
	}
}
