package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func validConfig() Config {
	c := Default()
	c.UIOrigin = "https://drydock.example.com"
	c.UIHost = "drydock.example.com"
	return c
}

// TestThePerWorkspaceModeIsGated: until stage 2's PR 5, Validate refuses
// --claude-mode per-workspace (ErrClaudeModeNotBuilt), and so does
// CheckClaudeModeBuilt, which `drydock claude-mode` asks. The controls: the
// shared mode passes, and the per-workspace mode passes once a test lifts the
// gate, which the restore puts back.
func TestThePerWorkspaceModeIsGated(t *testing.T) {
	c := validConfig()
	if err := c.Validate(); err != nil {
		t.Fatalf("control: the shared mode: %v", err)
	}
	c.ClaudeMode = ClaudePerWorkspace
	if err := c.Validate(); !errors.Is(err, ErrClaudeModeNotBuilt) {
		t.Fatalf("per-workspace: %v; want ErrClaudeModeNotBuilt", err)
	}
	restore := AllowUnbuiltPerWorkspaceForTests()
	if err := c.Validate(); err != nil {
		t.Errorf("control: per-workspace with the gate lifted: %v", err)
	}
	restore()
	if err := CheckClaudeModeBuilt(ClaudePerWorkspace); !errors.Is(err, ErrClaudeModeNotBuilt) {
		t.Errorf("after the restore: %v; want the gate back", err)
	}
	c.ClaudeMode = "sideways"
	if err := c.Validate(); err == nil {
		t.Error("a mode that is neither was accepted")
	}
}

// TestTheGateIsTestOnly: no non-test Go file in the module calls the
// override, so nothing an operator runs can lift the gate. Its control is
// this test file itself, which the same walk must find calling it.
func TestTheGateIsTestOnly(t *testing.T) {
	root := filepath.Join("..", "..")
	const name = "AllowUnbuiltPerWorkspaceForTests("
	var inTests bool
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		s := string(b)
		switch {
		case strings.HasSuffix(p, "_test.go"):
			inTests = inTests || strings.Contains(s, name)
		case filepath.Base(p) == "config.go" && filepath.Base(filepath.Dir(p)) == "config":
			// The definition.
			if strings.Count(s, name) != 1 {
				t.Errorf("%s names the override %d times; want only its definition", p, strings.Count(s, name))
			}
		case strings.Contains(s, name):
			t.Errorf("%s calls %s outside a test", p, name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !inTests {
		t.Error("control: the walk found no test calling the override, so it would find no other call either")
	}
}
