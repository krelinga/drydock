package config

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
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

// TestTheGateIsTestOnly: no non-test Go file in the module refers to the
// override at all — called, aliased into a variable or passed as a value,
// any identifier or selector naming it counts, found by go/ast rather than
// by text — and the flag it sets, perWorkspaceAllowed, is referred to only in
// config.go. So nothing an operator runs can lift the gate. Its controls: the
// same walk must find this package's test referring to the override, and
// config.go referring to the flag.
func TestTheGateIsTestOnly(t *testing.T) {
	root := filepath.Join("..", "..")
	const override, flag = "AllowUnbuiltPerWorkspaceForTests", "perWorkspaceAllowed"
	var inTests, flagInConfig bool
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "node_modules" || d.Name() == ".git" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") {
			return nil
		}
		f, err := parser.ParseFile(fset, p, nil, parser.SkipObjectResolution)
		if err != nil {
			return fmt.Errorf("%s: %w", p, err)
		}
		isTest := strings.HasSuffix(p, "_test.go")
		isConfig := filepath.Base(p) == "config.go" && filepath.Base(filepath.Dir(p)) == "config"
		var defs int
		ast.Inspect(f, func(n ast.Node) bool {
			id, ok := n.(*ast.Ident)
			if !ok {
				return true // a selector's Sel is an *ast.Ident, visited below it
			}
			switch id.Name {
			case override:
				switch {
				case isTest:
					inTests = true
				case isConfig:
					defs++
				default:
					t.Errorf("%s: refers to %s outside a test", fset.Position(id.Pos()), override)
				}
			case flag:
				if isConfig {
					flagInConfig = true
				} else {
					t.Errorf("%s: refers to %s outside config.go", fset.Position(id.Pos()), flag)
				}
			}
			return true
		})
		if isConfig && defs != 1 {
			t.Errorf("%s names %s %d times; want only its definition", p, override, defs)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if !inTests || !flagInConfig {
		t.Errorf("control: the walk found the override in a test %v, the flag in config.go %v; it would find nothing else either", inTests, flagInConfig)
	}
}
