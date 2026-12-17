// Command drydock is the whole server: one binary, seven subcommands.
//
//	drydock serve         [flags]   run the front door on its two Unix sockets
//	drydock passwd        [flags]   set the operator password
//	drydock count-secrets [flags]   print how many secrets are stored (read-only)
//	drydock claude-mode   [flags]   print the recorded Claude Code mode (read-only)
//	drydock check-preview-domain [flags]
//	                                refuse a preview domain same-site with the UI
//	drydock check-vscode-ssh-host [flags]
//	                                refuse a --vscode-ssh-host serve would refuse
//	drydock version                print the release this binary was built from
//
// Run under the name "docker", by the link a workspace's --docker-path names,
// it is the docker guard instead: it checks the docker command it was given
// against the run's approved host access and either refuses it or execs the
// real docker (internal/dockerguard).
//
// There is deliberately nothing else. In particular there is no flag that binds a
// TCP port (design §13.5), and no way to set the password except from a shell
// on the host (§13.2) — which removes the "unauthenticated bootstrap endpoint
// left enabled" class of bug by not having the endpoint.
//
// # Rules and details
//
// count-secrets --db prints how many secrets are stored, for the installer's
// key-replacement guard: through store.OpenReadOnly (SQLite mode=ro), so no
// lock, no migration — the server it asks about may be an older binary — and
// no database created; a missing file or a schema without the secret table is
// 0, anything unreadable an error, never 0 — and so is an **empty file**,
// which Drydock never leaves (it migrates on open): a botched restore's 0-byte
// database is not "no secrets", since the real one may come back. It writes
// nothing to the database, but reading a cleanly closed WAL database makes
// SQLite create its -shm and an empty -wal, which is why the installer asks as
// drydock, never as root.
//
// passwd deliberately skips the instance lock so it works while the server
// runs; --if-unset makes it a no-op that never reads stdin once a password
// exists, which is what keeps an installer re-run from signing everyone out.
//
// claude-mode --db prints the recorded Claude Code mode, read-only (as
// count-secrets reads), which may be shared: the installer asks it before it
// replaces anything. The shared mode was retired after v0.26.1
// (per-workspace-claude design, *Stage 3, as planned*), so any argument — the
// setter the switch used — is refused, naming v0.26.1, which still has it and
// knows the database's schema. serve refuses the same boundary twice, after
// its flags are parsed and before store.Open: a --claude-mode shared, and a
// database that recorded shared (read through store.OpenReadOnly; no file is
// a fresh one, any other error stat-ing it a refusal). A --db that does not
// exist is refused rather than created.
//
// check-preview-domain --ui-host H --preview-domain D exits 0 only when
// config.CrossSite passes, 1 naming why, 2 on a malformed call;
// check-vscode-ssh-host --vscode-ssh-host V likewise asks config.ParseSSHHost,
// so a value the installer writes into drydock.env is one serve starts with.
// version is stamped by -ldflags -X main.version=. serve --secrets-key takes the master
// key's *path*.
package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/krelinga/drydock/internal/auth"
	"github.com/krelinga/drydock/internal/config"
	"github.com/krelinga/drydock/internal/dockerguard"
	"github.com/krelinga/drydock/internal/server"
	"github.com/krelinga/drydock/internal/store"
	"github.com/krelinga/drydock/internal/sys"
)

// version is the release this binary was built from, stamped at release time
// with -ldflags "-X main.version=v1.2.3". A local build says "dev".
var version = "dev"

func main() {
	// Run as "docker" — the link a workspace's --docker-path names — the
	// binary is the docker guard (design §6, "The docker guard"), with
	// docker's arguments rather than a subcommand.
	if dockerguard.IsGuard(os.Args[0]) {
		os.Exit(dockerguard.Main(os.Args[0], os.Args[1:], os.Stderr))
	}
	if len(os.Args) < 2 {
		usage(os.Stderr)
		os.Exit(2)
	}
	switch os.Args[1] {
	case "serve":
		os.Exit(serve(os.Args[2:], os.Stderr))
	case "passwd":
		os.Exit(passwd(os.Args[2:], os.Stdin, os.Stdout, os.Stderr))
	case "count-secrets":
		os.Exit(countSecrets(os.Args[2:], os.Stdout, os.Stderr))
	case "claude-mode":
		os.Exit(claudeMode(os.Args[2:], os.Stdout, os.Stderr))
	case "check-preview-domain":
		os.Exit(checkPreviewDomain(os.Args[2:], os.Stderr))
	case "check-vscode-ssh-host":
		os.Exit(checkVSCodeSSHHost(os.Args[2:], os.Stderr))
	case "version", "--version":
		fmt.Println(version)
	case "-h", "--help", "help":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "drydock: unknown command %q\n", os.Args[1])
		usage(os.Stderr)
		os.Exit(2)
	}
}

func usage(w io.Writer) {
	fmt.Fprint(w, `usage:
  drydock serve         [flags]   run the front door on its two Unix sockets
  drydock passwd        [flags]   set the operator password (ends every session)
  drydock count-secrets [flags]   print how many secrets are stored (read-only; for the installer)
  drydock claude-mode   [flags]   print the recorded Claude Code mode (read-only; for the installer)
  drydock check-preview-domain [flags]
                                  refuse a preview domain same-site with the UI host (for the installer)
  drydock check-vscode-ssh-host [flags]
                                  refuse a --vscode-ssh-host serve would refuse (for the installer)
  drydock version              print the release this binary was built from

Run any of them with -h for its flags.
`)
}

func serve(args []string, stderr io.Writer) int {
	cfg := config.Default()
	cfg.Version = version
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&cfg.UIOrigin, "ui-origin", "", "the exact origin the UI is served from, e.g. https://drydock.example.com (required)")
	fs.StringVar(&cfg.UIHost, "ui-host", "", "the hostname the UI answers to (required)")
	fs.StringVar(&cfg.PreviewDomain, "preview-domain", "", "the separate registrable domain previews are served from")
	fs.StringVar(&cfg.APISocket, "api-socket", cfg.APISocket, "Unix socket for the UI and API")
	fs.StringVar(&cfg.PreviewSocket, "preview-socket", cfg.PreviewSocket, "Unix socket for previews")
	fs.StringVar(&cfg.SocketGroup, "socket-group", cfg.SocketGroup, "group owning both sockets; Caddy must be its only other member")
	fs.StringVar(&cfg.DatabasePath, "db", cfg.DatabasePath, "SQLite database path")
	fs.StringVar(&cfg.WorkspaceRoot, "workspace-root", cfg.WorkspaceRoot, "where clones live")
	fs.StringVar(&cfg.BrokerDir, "broker-dir", cfg.BrokerDir, "directory for the per-workspace token broker sockets (made 0700)")
	fs.StringVar(&cfg.LabelPrefix, "label-prefix", cfg.LabelPrefix, "workspace container label prefix (never shared with another Drydock)")
	fs.Int64Var(&cfg.GitHubAppID, "github-app-id", 0, "the GitHub App's numeric App ID (not its Client ID)")
	fs.StringVar(&cfg.GitHubAppKey, "github-app-key", "", "path of the GitHub App's private key, mode 0400 (never the key itself)")
	fs.StringVar(&cfg.SecretsKey, "secrets-key", "", "path of the secrets master key, 32 raw bytes, mode 0400 (never the key itself)")
	fs.IntVar(&cfg.ContainerCap, "container-cap", cfg.ContainerCap, "how many workspaces may hold or build a container at once")
	fs.IntVar(&cfg.DiskLimitPercent, "disk-limit-percent", cfg.DiskLimitPercent, "refuse a create, start or rebuild while the workspace filesystem is at least this full (100: never)")
	fs.StringVar(&cfg.Feature, "feature", cfg.Feature, "the devcontainer Feature every workspace gets")
	fs.StringVar(&cfg.BotName, "bot-name", cfg.BotName, "git user.name in workspaces: the GitHub App's bot")
	fs.StringVar(&cfg.BotEmail, "bot-email", cfg.BotEmail, "git user.email in workspaces: <bot-user-id>+<app-slug>[bot]@users.noreply.github.com")
	fs.DurationVar(&cfg.ProvisionTimeout, "provision-timeout", cfg.ProvisionTimeout, "how long one clone-to-running run may take")
	fs.StringVar(&cfg.CleanupImage, "cleanup-image", cfg.CleanupImage, "image, pinned by digest, a delete runs as root to remove files the drydock user cannot")
	fs.Var(&cfg.ClaudeMode, "claude-mode", "how workspaces run Claude Code: per-workspace (a config volume and login each), the default and the only mode this release runs; shared was retired after "+lastSharedRelease+" and is refused")
	fs.StringVar(&cfg.ClaudeVolume, "claude-volume", cfg.ClaudeVolume, "the shared Claude credential volume every workspace mounts and the identity watch reads (a local Docker volume, never NFS; made if absent)")
	fs.StringVar(&cfg.ClaudeBaseImage, "claude-base-image", cfg.ClaudeBaseImage, "image, pinned by digest, Drydock builds its Claude Code image from")
	fs.DurationVar(&cfg.IdentityInterval, "identity-interval", cfg.IdentityInterval, "how often to check the shared Claude login")
	fs.DurationVar(&cfg.IdentityExpiringWindow, "identity-expiring-window", cfg.IdentityExpiringWindow, "warn when the Claude login (its refresh token, not the hours-long access token) expires within this long")
	fs.DurationVar(&cfg.IdentityCheckTimeout, "identity-check-timeout", cfg.IdentityCheckTimeout, "give up on each read of the shared Claude login after this long")
	fs.IntVar(&cfg.PreviewMaxConnections, "preview-max-connections", cfg.PreviewMaxConnections, "how many requests the preview socket serves at once, an open websocket counting until it closes; past it, 503")
	fs.DurationVar(&cfg.PreviewIdleTimeout, "preview-idle-timeout", cfg.PreviewIdleTimeout, "close a preview's websocket after this long with no traffic either way")
	fs.StringVar(&cfg.VSCodeSSHHost, "vscode-ssh-host", "", "[user@]host[:port] VS Code's Remote-SSH reaches this server at (the user needs Docker access): each running workspace then has an Open in VS Code link")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	// The retired shared mode, refused before anything is opened for
	// writing (retired.go).
	if err := checkClaudeModeBoundary(ctx, cfg); err != nil {
		fmt.Fprintf(stderr, "drydock serve: %v\n", err)
		return 1
	}
	srv, err := server.New(ctx, cfg, sys.Production())
	if err != nil {
		fmt.Fprintf(stderr, "drydock serve: %v\n", err)
		return 1
	}
	fmt.Fprintf(stderr, "drydock: serving on %s and %s\n", cfg.APISocket, cfg.PreviewSocket)
	if err := srv.Serve(ctx); err != nil {
		fmt.Fprintf(stderr, "drydock serve: %v\n", err)
		return 1
	}
	return 0
}

// passwd sets the operator password. On a terminal it asks twice without
// echo; otherwise it reads one line from stdin, so it can be scripted at
// install time. The password is never printed, logged, or put in argv — a
// password flag would put it in `ps` and the shell history.
func passwd(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	dbPath := config.Default().DatabasePath
	fs := flag.NewFlagSet("passwd", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&dbPath, "db", dbPath, "SQLite database path")
	ifUnset := fs.Bool("if-unset", false, "do nothing, without prompting, if a password is already set (for installers)")
	if err := fs.Parse(args); err != nil {
		return 2
	}

	ctx := context.Background()
	// Without the instance lock: this must work while the server runs.
	db, err := store.OpenAdmin(ctx, dbPath)
	if err != nil {
		fmt.Fprintf(stderr, "drydock passwd: %v\n", err)
		return 1
	}
	defer db.Close()
	svc := auth.New(db.DB, sys.Production())

	// Checked before prompting, so a re-run of the installer never asks for a
	// password — and never ends every session as a side effect of upgrading.
	if *ifUnset {
		set, err := svc.HasPassword(ctx)
		if err != nil {
			fmt.Fprintf(stderr, "drydock passwd: %v\n", err)
			return 1
		}
		if set {
			fmt.Fprintln(stdout, "A password is already set; leaving it unchanged.")
			return 0
		}
	}

	pw, err := readPassword(stdin, stderr)
	if err != nil {
		fmt.Fprintf(stderr, "drydock passwd: %v\n", err)
		return 1
	}
	if err := svc.SetPassword(ctx, pw); err != nil {
		fmt.Fprintf(stderr, "drydock passwd: %v\n", err)
		return 1
	}
	fmt.Fprintln(stdout, "Password set. Every existing session has been signed out, and every API token revoked.")
	return 0
}

func readPassword(stdin io.Reader, prompt io.Writer) (string, error) {
	if f, ok := stdin.(*os.File); ok && term.IsTerminal(int(f.Fd())) {
		fmt.Fprint(prompt, "New password: ")
		a, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(prompt)
		if err != nil {
			return "", err
		}
		fmt.Fprint(prompt, "Again: ")
		b, err := term.ReadPassword(int(f.Fd()))
		fmt.Fprintln(prompt)
		if err != nil {
			return "", err
		}
		if string(a) != string(b) {
			return "", errors.New("the two entries did not match")
		}
		return string(a), nil
	}
	line, err := bufio.NewReader(stdin).ReadString('\n')
	if err != nil && !(errors.Is(err, io.EOF) && line != "") {
		return "", errors.New("no password on stdin")
	}
	// Strip only the line ending: a password may legitimately contain spaces.
	return strings.TrimRight(line, "\r\n"), nil
}
