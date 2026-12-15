// Package config holds the settings that must not be constants.
//
// Most of this is ordinary. One field is a safety property: LabelPrefix.
//
// # Rules and details
//
// Validate refuses configurations which silently undo a design property —
// among them a UI origin, host or preview domain that is not lowercase, since
// a browser sends the Origin host lowercased and that check is exact, and a
// preview domain on the UI host's registrable domain (CrossSite: eTLD+1 by
// golang.org/x/net/publicsuffix, the list browsers decide SameSite by, so a
// parent or sibling is refused as a subdomain is; a name that is itself a
// public suffix is refused rather than guessed at). The installer asks the
// same function through `drydock check-preview-domain`.
//
// The shared Claude volume's name (ClaudeVolume, default
// drydock-claude-config), the Claude image's digest-pinned base, and the
// identity watch's interval and expiring window live here too, as does
// VSCodeSSHHost, the Open in VS Code link's SSH address: ParseSSHHost holds
// it to [user@]host[:port], since it is spliced into a URL, and the installer
// asks the same function through `drydock check-vscode-ssh-host`.
//
// ClaudeMode (--claude-mode, shared or per-workspace) is recorded at first run
// like LabelPrefix (store.ClaimInstance) and changed only by `drydock
// claude-mode` while Drydock is stopped and no workspace exists: the two
// layouts share nothing, so a switch is a clean slate.
package config

import (
	"errors"
	"fmt"
	"net"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/net/publicsuffix"
)

// Config is Drydock's runtime configuration. Nothing here is a credential —
// the App private key and the secrets master key are mode-0400 files read once
// at startup and never placed in a struct that something might log (§13.5).
type Config struct {
	// Version is the release this binary was built from (main.version,
	// "dev" for a local build), answered by GET /api/meta. Not a flag.
	Version string

	// UIOrigin is the exact origin string the Origin allowlist compares
	// against — "https://drydock.example.com", with no trailing slash and
	// never a suffix pattern (§13.3).
	UIOrigin string
	// UIHost is the hostname Drydock validates the Host header against,
	// independently of Caddy's site block (§13.3).
	UIHost string
	// PreviewDomain is the separate registrable domain previews are served
	// from — "drydock-preview.net". It must not share UIHost's registrable
	// domain (eTLD+1): not equal, not a subdomain, not a parent, not a
	// sibling. The whole cross-site boundary rests on these being different
	// sites, and Validate refuses the mistake (CrossSite).
	PreviewDomain string

	// APISocket and PreviewSocket are the two Unix sockets. Drydock binds
	// no TCP port at all (§13.5).
	APISocket     string
	PreviewSocket string
	// SocketGroup owns both sockets at mode 0660, and Caddy is its only
	// other member.
	SocketGroup string

	// WorkspaceRoot is where clones live: /srv/drydock/ws/<id>/<name>, the
	// repository's name without its owner (workspace.ClonePath).
	WorkspaceRoot string
	// BrokerDir holds one token-broker socket per workspace (§6 step 5),
	// each bind-mounted into its own container. Drydock makes it 0700:
	// that directory, not the sockets' mode, is what keeps host users out.
	BrokerDir string
	// DatabasePath is the SQLite file. An advisory lock on it refuses a
	// second Drydock — though see LabelPrefix for what that does *not*
	// cover.
	DatabasePath string

	// LabelPrefix is configuration rather than a constant, and that is a
	// non-negotiable rather than a nicety (§13.5, testing §5.4).
	//
	// Reconciliation adopts, stops, and deletes containers found by
	// `label=<prefix>.workspace`, so whichever Drydock owns a prefix owns
	// those containers — including their delete path. A second instance on
	// the same daemon pointed at the same prefix will adopt the first's
	// work and can destroy it. The SQLite advisory lock does not help,
	// because the second instance has its own database file.
	//
	// That second instance is not hypothetical: it is what a test run is.
	// Tests use "drydock.test.<run-id>", and reconciliation refuses to
	// adopt a container carrying a prefix other than its own.
	LabelPrefix string

	// SupervisorCapacity is what --capacity is set to for each
	// `remote-control` server. Note the pre-created session counts toward
	// it, so 4 buys three on-demand sessions (Spike 02).
	SupervisorCapacity int

	// ContainerCap is how many workspaces may hold a container, or be
	// building one, at once (§1: 5–15, bounded by the dev server's RAM). A
	// create beyond it is refused rather than queued: nothing here stops a
	// workspace on its own, so the operator chooses what to stop.
	ContainerCap int

	// DiskLimitPercent is how full the filesystem holding WorkspaceRoot may
	// be before a create, start or rebuild is refused (design §12, *Disk
	// full*): at or above it, the pre-flight check refuses rather than let a
	// clone or an image build fail part-way. 100 turns the check off.
	DiskLimitPercent int

	// GitHubAppID and GitHubAppKey are the GitHub App (§9): its numeric App
	// ID — not the Client ID — and the path of its private key, a file
	// readable by Drydock alone (mode 0400, §13.5). Never the key itself and
	// never an environment variable. Both or neither: without them Drydock
	// serves, but has no repository list.
	GitHubAppID  int64
	GitHubAppKey string
	// GitHubAPI is the REST API's base URL; a test points it at a fake.
	GitHubAPI string

	// SecretsKey is the path of the secrets master key (§10.2): 32 raw
	// bytes in a file readable by Drydock alone (mode 0400, §13.5), read
	// once at startup. Never the key and never an environment variable.
	// Empty means no secrets can be stored; the secret routes say so. Lose
	// the file and every stored value is unreadable — there is no recovery
	// but storing each one again.
	SecretsKey string
	// Feature is the devcontainer Feature every workspace gets through
	// --additional-features (§6 step 6, §11): an OCI reference, by major
	// tag so a compatible Feature release reaches new containers without a
	// Drydock release. Configuration rather than a constant so a staging
	// Drydock can point at a pre-release Feature.
	Feature string
	// BotName and BotEmail are the Feature's botName and botEmail options:
	// the GitHub App's bot identity, which commits made in a workspace carry
	// (§9.3). The email is built from the bot USER id, not the App ID, and
	// both depend on which App this is — so they are configuration, with the
	// production App's values as the default. Empty leaves git's identity
	// unset in the container.
	BotName  string
	BotEmail string
	// ProvisionTimeout bounds one provisioning run, clone to probe. An image
	// build is the long part; a run past this is failed and named, never
	// left building forever (testing §6.5's "slow" fixture).
	ProvisionTimeout time.Duration
	// CleanupImage is the image a delete runs, as root with no network, to
	// remove what the drydock user cannot: files a root process in the
	// container left in the clone (design §6). Pinned by digest, and
	// Validate refuses anything that is not, for the reason the Feature's
	// Claude Code version is pinned (§11): it runs as root with a host
	// directory mounted, and a tag can be moved to different content.
	// Configuration so a host with a registry mirror can name its own copy.
	CleanupImage string

	// ClaudeVolume is the shared Claude credential volume (§7.1): the local
	// Docker volume every workspace container mounts at its CLAUDE_CONFIG_DIR
	// (§6 step 4) — one login, shared by all of them — and the one the
	// identity watch reads (§7.3). Step 4 creates it with the local driver
	// and labels it with LabelPrefix, and refuses one of this name that lacks
	// the label or is not a plain local volume — the refresh lock inside it
	// needs mkdir to be atomic, which NFS and CIFS do not give (Spike 00);
	// the watch refuses to read one without the label. Configuration so a
	// test Drydock, with its own prefix, never touches the real login. Where
	// it is mounted is not configuration: it is the Feature's
	// CLAUDE_CONFIG_DIR (container.ClaudeConfigMountPoint).
	ClaudeVolume string
	// ClaudeBaseImage is the image Drydock builds its Claude image from —
	// the short-lived container that runs `claude auth status --json`
	// against the volume, read-only (§7.3), and that the login handshake
	// will reuse (§7.2). Pinned by digest, as CleanupImage is; Claude Code
	// itself is pinned by version (classify.ClaudeCodeVersion).
	ClaudeBaseImage string
	// IdentityInterval is how often the identity watch reads the volume
	// (§7.3: six hours). It also runs at boot and on demand.
	IdentityInterval time.Duration
	// IdentityExpiringWindow is §7.3's warning window: a login whose
	// refresh token (Claude Code's refreshTokenExpiresAt) expires within it
	// is `expiring` rather than `ok`. Three days, which is when Claude Code
	// itself starts warning (§2.4). Never measured against the access
	// token's expiresAt, which a real login sets about eight hours out.
	IdentityExpiringWindow time.Duration
	// IdentityCheckTimeout bounds each read an identity check makes (the
	// credential file, `auth status`): each is a container that should be
	// done in seconds, and every workspace can write the file it reads, so
	// one made never to end must cost one failed check, not the watch
	// (§7.3). The Claude image's first build has its own, longer bound.
	IdentityCheckTimeout time.Duration
	// PreviewMaxConnections bounds how many requests the preview socket
	// serves at once, an upgraded connection (an HMR websocket) counting
	// for its whole life, and the handshake's redirects counting too (PF
	// §10.7, §11). Past it, a plain 503.
	PreviewMaxConnections int
	// PreviewIdleTimeout closes an upgraded preview connection after this
	// long with no byte in either direction (PF §10.7).
	PreviewIdleTimeout time.Duration

	// ClaudeMode is how workspaces run Claude Code (per-workspace-claude
	// design): ClaudeShared, every workspace on one login in the shared
	// volume with a `claude remote-control` server each, or
	// ClaudePerWorkspace, each workspace on its own config volume with its
	// own login and one conversation in tmux. Recorded at first run, like
	// LabelPrefix, and a boot with another is refused
	// (store.ClaimInstance): the two layouts share no containers, rows or
	// volumes, so the switch is a clean slate, made by `drydock
	// claude-mode` while no workspace exists.
	ClaudeMode ClaudeMode

	// VSCodeSSHHost is where the operator's VS Code reaches this server
	// over Remote-SSH, [user@]host[:port] (ParseSSHHost): with it each
	// running workspace's card carries an *Open in VS Code* link
	// (internal/vscode), attached to its container over that connection.
	// The SSH user needs Docker access on this host. Empty is no link, and
	// the workspace page says how to enable it.
	VSCodeSSHHost string
}

// SSHHost is where VS Code's Remote-SSH reaches the Drydock host: an ssh
// config alias or a host name, with an optional user and port.
type SSHHost struct {
	User string
	Host string
	Port int
}

var (
	sshUser = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,31}$`)
	// A host name or an ssh config alias: letters, digits, '.', '-', '_',
	// beginning and ending with a letter or digit — never '-' first, which
	// ssh would read as an option.
	sshHostName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9._-]{0,251}[A-Za-z0-9])?$`)
	sshPort     = regexp.MustCompile(`^[1-9][0-9]{0,4}$`)
)

// ParseSSHHost reads VSCodeSSHHost: [user@]host[:port]. Anything else — a
// scheme, a space, a second '@', an IPv6 literal, a leading '-', a path — is
// refused rather than guessed at, since the value is spliced into a URL the
// operator's VS Code opens. The installer asks the same function through
// `drydock check-vscode-ssh-host`.
func ParseSSHHost(s string) (SSHHost, error) {
	var h SSHHost
	rest := s
	if u, after, ok := strings.Cut(rest, "@"); ok {
		if !sshUser.MatchString(u) {
			return SSHHost{}, fmt.Errorf("the SSH user in %q must be letters, digits, '_', '.' or '-', starting with a letter, digit or '_'", s)
		}
		h.User, rest = u, after
	}
	if hp, port, ok := strings.Cut(rest, ":"); ok {
		n, err := strconv.Atoi(port)
		if !sshPort.MatchString(port) || err != nil || n > 65535 {
			return SSHHost{}, fmt.Errorf("the SSH port in %q must be a number from 1 to 65535", s)
		}
		h.Port, rest = n, hp
	}
	if !sshHostName.MatchString(rest) {
		return SSHHost{}, fmt.Errorf("%q must be [user@]host[:port], the host a name or an ssh config alias (letters, digits, '.', '-', '_')", s)
	}
	h.Host = rest
	return h, nil
}

func (h SSHHost) String() string {
	s := h.Host
	if h.User != "" {
		s = h.User + "@" + s
	}
	if h.Port != 0 {
		s += ":" + strconv.Itoa(h.Port)
	}
	return s
}

// ClaudeMode is the instance's Claude Code layout (Config.ClaudeMode).
type ClaudeMode string

const (
	// ClaudeShared is today's layout and the default: one login on the
	// shared volume (ClaudeVolume) for every workspace.
	ClaudeShared ClaudeMode = "shared"
	// ClaudePerWorkspace gives each workspace a config volume and a login
	// of its own (per-workspace-claude design, stage 2).
	ClaudePerWorkspace ClaudeMode = "per-workspace"
)

// ParseClaudeMode reads a --claude-mode value, refusing anything but the two
// spellings.
func ParseClaudeMode(s string) (ClaudeMode, error) {
	switch m := ClaudeMode(s); m {
	case ClaudeShared, ClaudePerWorkspace:
		return m, nil
	}
	return "", fmt.Errorf("claude mode %q must be %q or %q", s, ClaudeShared, ClaudePerWorkspace)
}

// ErrClaudeModeNotBuilt: the per-workspace mode is refused until it works.
// Stage 2 lands in several PRs; until the one that brings the wrapper, the
// shim and the per-workspace sign-in gate (stage 2's PR 5, which lifts this),
// a per-workspace instance would give each workspace an empty config volume
// while *Sign in* and the identity watch still use the shared one, so no
// session could ever run, and the only way back is the clean slate.
var ErrClaudeModeNotBuilt = errors.New("config: the per-workspace Claude Code mode is not built yet")

// perWorkspaceAllowed is the gate's test-only override
// (AllowUnbuiltPerWorkspaceForTests). Nothing an operator passes reaches it.
var perWorkspaceAllowed atomic.Bool

// CheckClaudeModeBuilt refuses the per-workspace mode while it is not built
// (ErrClaudeModeNotBuilt). Validate and `drydock claude-mode` ask it.
func CheckClaudeModeBuilt(m ClaudeMode) error {
	if m == ClaudePerWorkspace && !perWorkspaceAllowed.Load() {
		return fmt.Errorf("%w: --claude-mode per-workspace arrives with stage 2 of the per-workspace-claude design; use shared", ErrClaudeModeNotBuilt)
	}
	return nil
}

// AllowUnbuiltPerWorkspaceForTests lifts the gate for a test, which restores
// it with the returned function (t.Cleanup). No non-test file may call it:
// TestTheGateIsTestOnly reads every one. It goes with the gate, in stage 2's
// PR 5.
func AllowUnbuiltPerWorkspaceForTests() (restore func()) {
	was := perWorkspaceAllowed.Swap(true)
	return func() { perWorkspaceAllowed.Store(was) }
}

// String is the flag's spelling.
func (m ClaudeMode) String() string { return string(m) }

// Set reads the flag (flag.Value).
func (m *ClaudeMode) Set(s string) error {
	v, err := ParseClaudeMode(s)
	if err != nil {
		return err
	}
	*m = v
	return nil
}

// PerWorkspace reports whether each workspace has its own Claude config.
func (m ClaudeMode) PerWorkspace() bool { return m == ClaudePerWorkspace }

// DefaultClaudeVolume is the shared Claude credential volume's name (§6).
const DefaultClaudeVolume = "drydock-claude-config"

// DefaultClaudeBaseImage is node 22 on bookworm-slim by its multi-arch index
// digest: npm is how Claude Code is installed at an exact version, and the
// binary it installs needs glibc.
const DefaultClaudeBaseImage = "node:22-bookworm-slim@sha256:43ac6c60b8f89723f746e8a92ce91abd5017e627ce1ddfe4238355d3a30b772c"

// volumeNamePattern is Docker's own rule for a volume name, and so nothing
// that could read as an option or a second --mount field.
var volumeNamePattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]+$`)

// ValidVolumeName reports whether name can be the shared credential volume.
// The one rule: Validate, step 4 (internal/container) and the identity watch
// all ask it.
func ValidVolumeName(name string) bool { return volumeNamePattern.MatchString(name) }

// DefaultCleanupImage is busybox 1.37.0 by its multi-arch index digest. The
// helper needs only `find` with -mindepth and -delete.
const DefaultCleanupImage = "busybox:1.37.0@sha256:bdf57e528e45e4433820e045b29b4597825a1c9e38353532d90a01445013f82e"

var cleanupImagePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9./_:-]*@sha256:[0-9a-f]{64}$`)

// DefaultFeature is the published Feature, by major tag. Major 1 is the
// Feature with Claude Code (§11): it refuses a container without the shared
// credential volume this Drydock mounts, so a Drydock from before it, which
// mounts none, stays on :0.
const DefaultFeature = "ghcr.io/krelinga/drydock/drydock:1"

// WorkspaceLabel is the full label key used for adoption and deletion.
func (c Config) WorkspaceLabel() string { return c.LabelPrefix + ".workspace" }

var labelPrefixPattern = regexp.MustCompile(`^[a-z][a-z0-9.-]*[a-z0-9]$`)

// Default returns the production defaults. LabelPrefix is "drydock", which is
// recorded at first run and thereafter compared rather than re-defaulted —
// changing it on an existing install orphans every container.
func Default() Config {
	return Config{
		APISocket:          "/run/drydock/http.sock",
		PreviewSocket:      "/run/drydock/preview.sock",
		SocketGroup:        "drydock",
		WorkspaceRoot:      "/srv/drydock/ws",
		BrokerDir:          "/run/drydock/sock",
		DatabasePath:       "/var/lib/drydock/drydock.db",
		LabelPrefix:        "drydock",
		SupervisorCapacity: 4,
		ContainerCap:       10,
		DiskLimitPercent:   90,
		Feature:            DefaultFeature,
		// The production App, krelinga-drydock (App ID 5189455), whose bot
		// user is 337840004 — measured, §9.3.
		BotName:          "krelinga-drydock[bot]",
		BotEmail:         "337840004+krelinga-drydock[bot]@users.noreply.github.com",
		ProvisionTimeout: 30 * time.Minute,
		CleanupImage:     DefaultCleanupImage,

		ClaudeMode:             ClaudeShared,
		ClaudeVolume:           DefaultClaudeVolume,
		ClaudeBaseImage:        DefaultClaudeBaseImage,
		IdentityInterval:       6 * time.Hour,
		IdentityExpiringWindow: 72 * time.Hour,
		IdentityCheckTimeout:   2 * time.Minute,

		PreviewMaxConnections: 512,
		PreviewIdleTimeout:    30 * time.Minute,
	}
}

// Validate refuses a configuration that would quietly undo a design property.
// Each check here corresponds to something that otherwise fails silently.
func (c Config) Validate() error {
	if c.LabelPrefix == "" || !labelPrefixPattern.MatchString(c.LabelPrefix) {
		return fmt.Errorf("label prefix %q must match %s", c.LabelPrefix, labelPrefixPattern)
	}
	if c.UIOrigin == "" || c.UIHost == "" {
		return fmt.Errorf("UIOrigin and UIHost are required: the Origin check is exact-match, so there is no safe default")
	}
	if !strings.HasPrefix(c.UIOrigin, "https://") {
		return fmt.Errorf("UIOrigin %q must be https: the session cookie is Secure and __Host- prefixed", c.UIOrigin)
	}
	if strings.HasSuffix(c.UIOrigin, "/") {
		return fmt.Errorf("UIOrigin %q must not end in /: it is compared as an exact string against the Origin header", c.UIOrigin)
	}
	// Lowercase, all three. A browser serializes an origin's host in
	// lowercase and the Origin check is an exact string comparison, so an
	// origin configured as https://Drydock.Example.com refuses every sign-in
	// with forbidden_origin while the case-insensitive Host check lets the
	// same requests through. And CrossSite below compares registrable
	// domains as exact strings, which a difference in case would slip past.
	for _, f := range []struct{ name, flag, value string }{
		{"UIOrigin", "--ui-origin", c.UIOrigin},
		{"UIHost", "--ui-host", c.UIHost},
		{"preview domain", "--preview-domain", c.PreviewDomain},
	} {
		if f.value != strings.ToLower(f.value) {
			return fmt.Errorf("%s %q must be lowercase (%s %s): browsers send hostnames lowercased and the Origin check is exact, so every sign-in would be refused", f.name, f.value, f.flag, strings.ToLower(f.value))
		}
	}
	if c.PreviewDomain != "" {
		// The cross-site boundary is the whole mechanism (PF §4, §10.2).
		// A preview domain that is a subdomain of the UI host makes
		// previews same-site, and SameSite stops separating repository
		// code from the control plane — silently, with everything still
		// appearing to work.
		if err := CrossSite(c.UIHost, c.PreviewDomain); err != nil {
			return err
		}
	}
	if c.APISocket == c.PreviewSocket {
		return fmt.Errorf("the API and preview muxes must not share a socket: their separation is what keeps repository code off the control plane")
	}
	if c.SupervisorCapacity < 1 {
		return fmt.Errorf("supervisor capacity must be at least 1")
	}
	if c.ContainerCap < 1 {
		return fmt.Errorf("container cap must be at least 1")
	}
	if c.DiskLimitPercent < 1 || c.DiskLimitPercent > 100 {
		return fmt.Errorf("the disk limit is a percentage from 1 to 100 (100 turns the check off)")
	}
	if (c.GitHubAppID != 0) != (c.GitHubAppKey != "") {
		return fmt.Errorf("the GitHub App needs both its App ID and its private key path, or neither")
	}
	if c.GitHubAppID < 0 {
		return fmt.Errorf("GitHub App ID %d must be positive", c.GitHubAppID)
	}
	// The Feature is what gives a workspace its broker clients; without it
	// the socket is mounted and nothing in the container can use it.
	if c.Feature == "" || strings.ContainsAny(c.Feature, " \t\n\"") {
		return fmt.Errorf("feature %q must be a devcontainer Feature reference", c.Feature)
	}
	if strings.ContainsAny(c.BotName+c.BotEmail, "\n\r\x00") {
		return fmt.Errorf("the bot name and email must be single-line")
	}
	if c.ProvisionTimeout < time.Minute {
		return fmt.Errorf("provision timeout %s is shorter than any image build", c.ProvisionTimeout)
	}
	if !cleanupImagePattern.MatchString(c.CleanupImage) {
		return fmt.Errorf("cleanup image %q must be pinned by digest (name@sha256:<64 hex>): it runs as root with a host directory mounted", c.CleanupImage)
	}
	if _, err := ParseClaudeMode(string(c.ClaudeMode)); err != nil {
		return err
	}
	if err := CheckClaudeModeBuilt(c.ClaudeMode); err != nil {
		return err
	}
	// Without the shared volume every workspace would need its own login,
	// and the Feature refuses a container with nothing at CLAUDE_CONFIG_DIR.
	if !ValidVolumeName(c.ClaudeVolume) {
		return fmt.Errorf("claude volume %q must be a Docker volume name", c.ClaudeVolume)
	}
	// The Claude image reads the login every container runs on, as root
	// with DAC_READ_SEARCH; a tag can be moved to different content.
	if !cleanupImagePattern.MatchString(c.ClaudeBaseImage) {
		return fmt.Errorf("claude base image %q must be pinned by digest (name@sha256:<64 hex>): it reads the shared login", c.ClaudeBaseImage)
	}
	if c.IdentityInterval < time.Minute {
		return fmt.Errorf("identity interval %s is shorter than a minute: each check starts a container", c.IdentityInterval)
	}
	// Zero would make `expiring` unreachable, and the banner would go from
	// nothing straight to "signed out" — the one warning §2.4 says to give.
	if c.IdentityExpiringWindow <= 0 {
		return fmt.Errorf("identity expiring window %s must be positive", c.IdentityExpiringWindow)
	}
	// Zero would be no bound at all — the hang it exists for — and a few
	// seconds would fail a healthy check on a busy daemon.
	if c.IdentityCheckTimeout < 10*time.Second {
		return fmt.Errorf("identity check timeout %s is shorter than ten seconds: each read starts a container", c.IdentityCheckTimeout)
	}
	// Zero would refuse every preview request (or, read as "no cap", undo
	// the bound §10.7 requires); a timeout under a minute would close a
	// healthy HMR socket between two saves, and Vite reloads the page when
	// its socket drops.
	if c.PreviewMaxConnections < 1 {
		return fmt.Errorf("preview max connections %d must be at least 1", c.PreviewMaxConnections)
	}
	if c.PreviewIdleTimeout < time.Minute {
		return fmt.Errorf("preview idle timeout %s is shorter than a minute: a dev server's HMR socket is quiet between saves", c.PreviewIdleTimeout)
	}
	if c.VSCodeSSHHost != "" {
		if _, err := ParseSSHHost(c.VSCodeSSHHost); err != nil {
			return fmt.Errorf("--vscode-ssh-host: %w", err)
		}
	}
	return nil
}

// CrossSite refuses a preview domain that is same-site with the UI host: one
// whose registrable domain (eTLD+1, by the Public Suffix List browsers use to
// decide SameSite) is the UI host's. Equal, subdomain, parent and sibling are
// all the same mistake. preview.example.com beside drydock.example.com is
// same-site, so the session cookie's SameSite=Lax stops separating repository
// code from the control plane, silently (PF §4, §10.5; overall §13.3). A name
// whose site cannot be decided (a public suffix itself, or empty) is refused
// rather than guessed at; an IP address is its own site. Both names are
// expected lowercase, which Validate checks first. The installer asks this
// through `drydock check-preview-domain` rather than reimplementing the list.
func CrossSite(uiHost, previewDomain string) error {
	ui, err := site(uiHost)
	if err != nil {
		return fmt.Errorf("UI host %q %v, so no preview domain can be proved cross-site with it", uiHost, err)
	}
	pv, err := site(previewDomain)
	if err != nil {
		return fmt.Errorf("preview domain %q %v", previewDomain, err)
	}
	if ui == pv {
		return fmt.Errorf("preview domain %q must be a different registrable domain from %q: both are on %q, which makes previews same-site with the UI", previewDomain, uiHost, ui)
	}
	return nil
}

// site is a host's registrable domain: the unit SameSite compares.
func site(host string) (string, error) {
	host = strings.TrimSuffix(host, ".")
	if host == "" {
		return "", fmt.Errorf("is empty")
	}
	if net.ParseIP(host) != nil {
		return host, nil
	}
	s, err := publicsuffix.EffectiveTLDPlusOne(host)
	if err != nil {
		return "", fmt.Errorf("has no registrable domain (%v)", err)
	}
	return s, nil
}
