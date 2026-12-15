package classify

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func authStatus(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", FixtureRoot, "authstatus", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// TestClassifySignIn reads the recorded corpus (valid, absent, blanked) and
// refuses what it cannot read. The refusals sit beside the recorded control:
// the same classifier reads valid.json as signed in, so a refusal is about
// the input, not a classifier that refuses everything.
func TestClassifySignIn(t *testing.T) {
	for _, c := range []struct {
		name string
		in   []byte
		want SignIn
	}{
		{"valid.json", authStatus(t, "valid.json"), SignedIn},
		{"absent.json", authStatus(t, "absent.json"), SignedOut},
		{"blanked.json", authStatus(t, "blanked.json"), SignedOut},
		{"no orgId", []byte(`{"loggedIn":true,"authMethod":"claude.ai"}`), NoOrganization},
		{"null orgId", []byte(`{"loggedIn":true,"orgId":null}`), NoOrganization},
		{"empty orgId", []byte(`{"loggedIn":true,"orgId":""}`), NoOrganization},
		{"signed out with an org", []byte(`{"loggedIn":false,"orgId":"x"}`), SignedOut},
	} {
		got, err := ClassifySignIn(c.in)
		if err != nil || got != c.want {
			t.Errorf("%s: %q, %v; want %q", c.name, got, err, c.want)
		}
	}
	for _, bad := range []string{"", "null", "[]", `"loggedIn"`, `{}`, `{"loggedIn":"true","orgId":"x"}`,
		`{"loggedIn":1}`, `{"loggedIn":null}`, `{"loggedIn":true,"orgId":7}`, `{"loggedIn":true,`, "Not logged in"} {
		if got, err := ClassifySignIn([]byte(bad)); !errors.Is(err, ErrSignInUnreadable) {
			t.Errorf("%q: %q, %v; want ErrSignInUnreadable", bad, got, err)
		}
	}
}
