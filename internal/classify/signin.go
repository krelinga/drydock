package classify

import (
	"encoding/json"
	"errors"
	"fmt"
)

// SignIn is a workspace's Claude Code sign-in in the per-workspace mode, read
// from `claude auth status --json` run in its own container
// (per-workspace-claude design, *Operations*, *Sign-in state*). It is the
// gate on *New session*, and a convenience, not a guarantee: `loggedIn`
// stays true past an access token's expiry and past refreshTokenExpiresAt
// (Spike 01; Spike 11, 4.5), so a lapsed login reads as signed in until a
// session fails in its pane.
type SignIn string

const (
	// SignedIn: loggedIn and an orgId. Remote Control can start.
	SignedIn SignIn = "signed_in"
	// SignedOut: loggedIn false, whether never signed in or signed out.
	// Unlike the shared mode, the credential file is not read, so blanked
	// and absent are one state here: each workspace's *Sign in* fixes both.
	SignedOut SignIn = "signed_out"
	// NoOrganization: loggedIn true with no orgId — no account record, or
	// one without organizationUuid — where `--remote-control` would be
	// ignored and the session would run silently without Remote Control
	// (Spike 06 #8, Spike 11 4.x). New session stays off.
	NoOrganization SignIn = "no_organization"
)

// ErrSignInUnreadable is auth status output ClassifySignIn will not guess
// at. The caller records the state as unknown.
var ErrSignInUnreadable = errors.New("classify: auth status output is not one this classifier reads")

// ClassifySignIn reads `claude auth status --json`. Its keys are
// undocumented, so it refuses rather than guesses: anything but a JSON object
// with a boolean `loggedIn` is ErrSignInUnreadable, and so is an `orgId` that
// is present but not a string. Only a non-empty string orgId with loggedIn
// true is SignedIn.
func ClassifySignIn(authStatusJSON []byte) (SignIn, error) {
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(authStatusJSON, &raw); err != nil || raw == nil {
		return "", fmt.Errorf("%w: not a JSON object", ErrSignInUnreadable)
	}
	var loggedIn *bool
	if v, ok := raw["loggedIn"]; !ok || json.Unmarshal(v, &loggedIn) != nil || loggedIn == nil {
		return "", fmt.Errorf("%w: no boolean loggedIn", ErrSignInUnreadable)
	}
	org := ""
	if v, ok := raw["orgId"]; ok && string(v) != "null" {
		if err := json.Unmarshal(v, &org); err != nil {
			return "", fmt.Errorf("%w: orgId is not a string", ErrSignInUnreadable)
		}
	}
	switch {
	case !*loggedIn:
		return SignedOut, nil
	case org == "":
		return NoOrganization, nil
	}
	return SignedIn, nil
}
