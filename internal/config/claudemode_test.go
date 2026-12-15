package config

import "testing"

// TestClaudeModes: both modes validate, and nothing else does — the control
// for the refusal is each accepted mode.
func TestClaudeModes(t *testing.T) {
	c := Default()
	c.UIOrigin, c.UIHost = "https://drydock.example.com", "drydock.example.com"
	for _, m := range []ClaudeMode{ClaudeShared, ClaudePerWorkspace} {
		c.ClaudeMode = m
		if err := c.Validate(); err != nil {
			t.Errorf("%s: %v", m, err)
		}
	}
	for _, m := range []ClaudeMode{"", "Shared", "per_workspace", "sideways"} {
		c.ClaudeMode = m
		if err := c.Validate(); err == nil {
			t.Errorf("%q validated", m)
		}
	}
}
