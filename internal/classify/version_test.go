package classify

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/krelinga/drydock/internal/claudeimage"
)

// TestTheFeaturePinsTheRecordedVersion: the Claude Code the Feature installs
// as its fallback by default, the version its install.sh carries checksums
// for, and the version CLAUDE.md names as the pin are all the version this
// corpus was recorded against. Drydock passes claudeimage.ClaudeCodeVersion to
// the Feature explicitly and builds the logout helper's image from it, and the
// authstatus documents ClassifySignIn reads were recorded on it, so the pin
// moves only with all of them (testing §11.1). A drift between them would
// surface far from the bump that caused it; this is where it fails first.
func TestTheFeaturePinsTheRecordedVersion(t *testing.T) {
	root := filepath.Join("..", "..")
	b, err := os.ReadFile(filepath.Join(root, "feature", "src", "drydock", "devcontainer-feature.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f struct {
		Options map[string]struct {
			Default any `json:"default"`
		} `json:"options"`
	}
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatal(err)
	}
	if got := f.Options["claudeCodeVersion"].Default; got != claudeimage.ClaudeCodeVersion {
		t.Errorf("the Feature's claudeCodeVersion default is %v; the corpus is %s", got, claudeimage.ClaudeCodeVersion)
	}

	sh, err := os.ReadFile(filepath.Join(root, "feature", "src", "drydock", "install.sh"))
	if err != nil {
		t.Fatal(err)
	}
	pin := regexp.MustCompile(`(?m)^CLAUDE_PIN=(\S+)$`).FindSubmatch(sh)
	if pin == nil || string(pin[1]) != claudeimage.ClaudeCodeVersion {
		t.Errorf("install.sh's CLAUDE_PIN is %q; the corpus is %s", pin, claudeimage.ClaudeCodeVersion)
	}
	for _, p := range []string{"linux-x64", "linux-arm64", "linux-x64-musl", "linux-arm64-musl"} {
		if !regexp.MustCompile(`(?m)^\s+` + regexp.QuoteMeta(p) + `\) echo [0-9a-f]{64} ;;$`).Match(sh) {
			t.Errorf("install.sh pins no checksum for %s", p)
		}
	}

	md, err := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	if flat := strings.Join(strings.Fields(string(md)), " "); !strings.Contains(flat, "re-measured on `"+claudeimage.ClaudeCodeVersion+"`") {
		t.Errorf("CLAUDE.md does not say the spikes are re-measured on %s", claudeimage.ClaudeCodeVersion)
	}
}
