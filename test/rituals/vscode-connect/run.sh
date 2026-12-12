#!/usr/bin/env bash
# The VS Code connect ritual, scripted (test/rituals/vscode-connect.md is the
# why; this is the how). Run it on the laptop, from a checkout of the release
# under test, in a terminal (bash 3.2 or later; the login shell may be zsh):
#
#   test/rituals/vscode-connect/run.sh --url https://drydock.example.com \
#     --ssh me@devbox --dind-repo me/dind-fixture
#   test/rituals/vscode-connect/run.sh --dry-run ...   # the plan, touching nothing
#
# It does everything that needs no judgement: versions, the .vsix and its
# checksum, the token (minted through the operator's session, put on the
# clipboard, never printed), the API's states, the server and the containers
# over ssh, the probe in and out of the throwaway container, the settings the
# ritual changes and changes back, and the evidence in VS Code's own logs. A
# person is asked only what a person must see, as a yes/no or a short
# choice, and every answer goes into the run record verbatim. Cleanup (part
# 3) runs on every exit, Ctrl-C included, and touches only what this run made.

# Single-quoted $ is deliberate throughout: text run by a remote sh or by eval.
# shellcheck disable=SC2016
set -u

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../../.." && pwd)
# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$HERE/lib.sh"

TESTBED=krelinga/drydock-testbed-a
GITHUB_REPO=krelinga/drydock
DEVCONTAINERS_READ=0.470.0           # the Dev Containers internal/vscode was read from
MARKER='// drydock-ritual: temporary, remove'
BUILD_LIMIT=1800                     # a workspace's clone and build, seconds

URL='' SSH='' RELEASE='' DIND='' KEEP_DIND=0 DRAFT=0 NO_PROBE=0 DRY=0
OUT="$HOME/drydock-ritual" VSC_DATA=''
OS=${DRYDOCK_RITUAL_OS:-}

usage() {
  cat <<'EOF'
Usage: test/rituals/vscode-connect/run.sh --url https://<drydock ui origin> [options]

  --url ORIGIN        Drydock's UI origin, as drydock.url wants it (lowercase, https)
  --ssh [U@]HOST[:P]  how ssh reaches the server, with docker on it (default: the
                      SSH host the server's own Open in VS Code links name)
  --release vX.Y.Z    the release under test (default: the server's version)
  --dind-repo O/N     the docker-in-docker repository for 1.6 and 1.7 (omitted: not run)
  --keep-dind         keep the docker-in-docker workspace at the end
  --draft             fetch the .vsix with `gh release download` (a draft release)
  --no-probe          skip part 2 (Spike 05's probe measurements)
  --out DIR           where run records go (default ~/drydock-ritual)
  --vscode-data DIR   VS Code's data directory (default: Code's, for this OS)
  --dry-run           print the plan, every prompt included; touch nothing
EOF
}

while [ $# -gt 0 ]; do
  case $1 in
    --url) URL=${2:-}; shift 2 ;;
    --ssh) SSH=${2:-}; shift 2 ;;
    --release) RELEASE=${2:-}; shift 2 ;;
    --dind-repo) DIND=${2:-}; shift 2 ;;
    --keep-dind) KEEP_DIND=1; shift ;;
    --draft) DRAFT=1; shift ;;
    --no-probe) NO_PROBE=1; shift ;;
    --out) OUT=${2:-}; shift 2 ;;
    --vscode-data) VSC_DATA=${2:-}; shift 2 ;;
    --dry-run) DRY=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "run.sh: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done

dry() { [ "$DRY" = 1 ]; }
live() { [ "$DRY" != 1 ]; }

if [ -z "$OS" ]; then
  case $(uname -s) in Darwin) OS=macos ;; Linux) OS=linux ;; *) OS=other ;; esac
fi
if [ "$OS" = macos ]; then MOD=cmd; else MOD=ctrl; fi
HUB="$MOD+alt+shift+d"
PALETTE="$MOD+shift+p"
PASTE="$MOD+v"
if [ -z "$VSC_DATA" ]; then
  if [ "$OS" = macos ]; then VSC_DATA="$HOME/Library/Application Support/Code"; else VSC_DATA="$HOME/.config/Code"; fi
fi
USER_SETTINGS="$VSC_DATA/User/settings.json"
DC_STORAGE="$VSC_DATA/User/globalStorage/ms-vscode-remote.remote-containers"

if dry; then
  : "${URL:=https://drydock.example.com}" "${SSH:=<the server SSH host>}" "${RELEASE:=<the server version>}"
fi
case $URL in
  https://*) ;;
  *) echo 'run.sh: --url must be the https:// UI origin, as drydock.url wants it' >&2; exit 2 ;;
esac
if [ "$URL" != "$(printf '%s' "$URL" | tr '[:upper:]' '[:lower:]')" ]; then
  echo 'run.sh: --url must be lowercase (drydock.url refuses anything else)' >&2; exit 2
fi
URL=${URL%/}

# ---- state ----------------------------------------------------------------------

umask 077
TMP=$(mktemp -d /tmp/ddr.XXXXXX) || exit 1
RUN_ID=$(date -u +%Y%m%dT%H%M%SZ)
LAPTOP_SHORT=$(hostname -s 2>/dev/null || echo laptop)
if [ "$DRY" = 1 ]; then RUN_ID='<run-id>' LAPTOP_SHORT='<laptop>'; fi
if dry; then RITUAL_STATE="$TMP/state"; else RITUAL_STATE="$OUT/runs/$RUN_ID"; fi
mkdir -p "$RITUAL_STATE" || exit 1
JAR="$TMP/jar"            # the operator's session cookie: 0600, removed on exit
MARK="$TMP/mark"          # log files written after this are this run's
: > "$MARK"
CREATED="$OUT/created-workspaces"   # "<id> <full name>" per workspace a run made

TOKEN='' TOKEN_ID='' LABEL='' SESSION=0 PROXY_SET=0 REMOTE_SET=0 REMOTE_ORIG='' REMOTE_EXISTED=0
TB_ID='' TB_CID='' DIND_ID='' DIND_CID='' LINK_HOST='' CHOST='' RUSER_V='' VHOME='' CS=''
API_STATUS='' API_BODY='' ANSWER='' NORMAL_END=0 SSH_DEST='' SSH_P='' VSCODE_COMMIT=''
EXPECTED_DIGEST='' HAVE_TTY=0 LAPTOP_HOST='' LAPTOP_LOG_OK=0 PROBE_LOG_OK=0 PROBE_VIA='' WCODE='' WSOCK=''
if live && (: < /dev/tty) 2>/dev/null; then HAVE_TTY=1; fi

# ---- output and prompts -------------------------------------------------------------

hdr() { printf '\n== %s  %s\n' "$1" "$2"; }
auto() { printf '   auto: %s\n' "$*"; }
act() { printf '   DO:   %s\n' "$*"; }
info() { printf '         %s\n' "$*"; }
warn() { printf '   !!    %s\n' "$*"; }
die() { warn "$*"; note "stopped: $*"; exit 1; }

# ask QID QUESTION KEYS [OPTION…]: KEYS is "y n" or the keys of the OPTIONs,
# each written "<key>  <what it means>". The answer, verbatim, is recorded.
ask() {
  local qid=$1 q=$2 keys=$3 a o label=''
  shift 3
  printf '   ? [%s] %s (%s)\n' "$qid" "$q" "$(printf '%s' "$keys" | sed 's# #/#g')"
  for o in "$@"; do info "$o"; done
  if dry; then ANSWER=${keys%% *}; return 0; fi
  while :; do
    printf '     answer: '
    IFS= read -r a < /dev/tty || die 'no terminal to read an answer from'
    a=$(printf '%s' "$a" | tr '[:upper:]' '[:lower:]' | tr -d ' ')
    case $a in yes) a=y ;; no) a=n ;; esac
    case " $keys " in *" $a "*) [ -n "$a" ] && break ;; esac
  done
  for o in "$@"; do
    case $o in "$a  "*) label=${o#"$a  "} ;; esac
  done
  ANSWER=$a
  answer "$qid" "$q" "$a${label:+ ($label)}"
}

# ask_if COND QID QUESTION KEYS [OPTION…]: a question asked only when the
# script could not see the answer itself; the plan says when.
ask_if() {
  local cond=$1
  shift
  if dry; then printf '   (asked only if %s)\n' "$cond"; fi
  ask "$@"
}

# wait_until DESC SECONDS CMD…: CMD every 3 s until it succeeds; Enter gives up.
wait_until() {
  local desc=$1 limit=$2 start
  shift 2
  printf '   wait: %s (up to %s min; Enter gives up)\n' "$desc" $(((limit + 59) / 60))
  dry && return 0
  start=$(date +%s)
  while :; do
    if "$@"; then return 0; fi
    if [ $(($(date +%s) - start)) -ge "$limit" ]; then info 'timed out'; return 1; fi
    if [ "$HAVE_TTY" = 1 ]; then
      if IFS= read -r -t 3 _ < /dev/tty; then info 'given up'; return 1; fi
    else
      sleep 3
    fi
  done
}

have() { command -v "$1" > /dev/null 2>&1; }
now_local() { date '+%Y-%m-%d %H:%M:%S'; }
now_utc() { date -u '+%Y-%m-%dT%H:%M:%SZ'; }
sha256() { if have shasum; then shasum -a 256 "$1"; else sha256sum "$1"; fi | awk '{ print $1 }'; }

# ---- the API, through the operator's session ----------------------------------------------
# Every call uses the session, never the ritual token, so 1.9's "used" is the
# extension's doing alone. The body goes on stdin: nothing in argv.

api() {
  local out
  if [ $# -ge 3 ]; then
    out=$(printf '%s' "$3" | curl -sS --max-time 30 -A 'drydock vscode-connect ritual' -b "$JAR" -c "$JAR" \
      -X "$1" -H "Origin: $URL" -H 'Content-Type: application/json' --data-binary @- \
      -w '\n%{http_code}' -- "$URL$2") || { API_STATUS=000; API_BODY=''; return 1; }
  else
    out=$(curl -sS --max-time 30 -A 'drydock vscode-connect ritual' -b "$JAR" -c "$JAR" \
      -X "$1" -H "Origin: $URL" -w '\n%{http_code}' -- "$URL$2") || { API_STATUS=000; API_BODY=''; return 1; }
  fi
  API_STATUS=$(printf '%s\n' "$out" | tail -n 1)
  API_BODY=$(printf '%s\n' "$out" | sed '$d')
  case $API_STATUS in 2*) return 0 ;; *) return 1 ;; esac
}

ws_get() { api GET "/api/workspaces/$1"; }
ws_field() { printf '%s' "$API_BODY" | jq -r "$1"; }
ws_ids_named() {
  api GET /api/workspaces || return 1
  printf '%s' "$API_BODY" | jq -r --arg n "$1" '.workspaces[] | select(.full_name == $n) | .id'
}
token_field() {
  api GET /api/tokens || return 1
  printf '%s' "$API_BODY" | jq -r --arg id "$TOKEN_ID" ".tokens[] | select(.id == \$id) | $1"
}
refreshed_at() { api GET /api/repos && printf '%s' "$API_BODY" | jq -r '.refreshed_at // ""'; }

# ---- the server and its containers, over ssh -------------------------------------------------

sq() { printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"; }
# One connection for the run: a master opened once with every stdio on
# /dev/null (a master forked from inside $(…) can hold its pipe open), and
# each call after it multiplexed over it, or connecting afresh if it died.
# shellcheck disable=SC2086 # SSH_P is empty or "-p <port>"
ssh_master() {
  ssh -o BatchMode=yes -o ConnectTimeout=15 -o ControlMaster=yes -o "ControlPath=$TMP/ssh-%C" \
    -o ControlPersist=1h $SSH_P -fN -- "$SSH_DEST" < /dev/null > /dev/null 2>&1
}
# shellcheck disable=SC2086
ssh_cmd() {
  ssh -o BatchMode=yes -o ConnectTimeout=15 -o ControlMaster=no -o "ControlPath=$TMP/ssh-%C" \
    $SSH_P -- "$SSH_DEST" "$@"
}
# remote ARG…: ARGs run on the server, each quoted for its shell. Standard
# input reaches the remote command only when it is not the terminal, so ssh
# never eats an answer typed here.
remote() {
  local c='' a
  for a in "$@"; do c="$c $(sq "$a")"; done
  if [ -t 0 ]; then ssh_cmd "$c" < /dev/null; else ssh_cmd "$c"; fi
}
cexec() { remote docker exec "$@"; }
inspect() { remote docker inspect "$1"; }
c_user() {
  inspect "$1" | jq -r '.[0].Config.Labels["devcontainer.metadata"] // "[]" | fromjson
    | [.[]? | .remoteUser? // empty] | last // "root"'
}
c_folder() {
  inspect "$1" | jq -r '.[0] as $c | $c.Config.Labels["devcontainer.local_folder"] as $lf
    | [$c.Mounts[] | select(.Source == $lf) | .Destination][0] // empty'
}
c_label() { inspect "$1" | jq -r --arg k "$2" '.[0].Config.Labels[$k] // empty'; }
c_name() { inspect "$1" | jq -r '.[0].Name | ltrimstr("/")'; }
c_hostname() { inspect "$1" | jq -r '.[0].Config.Hostname'; }
c_vscode_home() {
  cexec "$1" sh -c 'for d in /root /home/*; do [ -d "$d/.vscode-server" ] && echo "$d"; done' 2>/dev/null | head -n 1
}
# window_code ARG…: the container window's remote CLI (bin/remote-cli/code of
# the laptop's commit) over a window socket, as `code` in that window's
# terminal runs; each /tmp/vscode-ipc-*.sock is tried, newest first.
window_code() {
  local sock
  WCODE=$(cexec "$TB_CID" sh -c 'find /root /home -path "*/.vscode-server/*" -path "*/remote-cli/code" 2>/dev/null' | grep -F "$VSCODE_COMMIT" | head -n 1)
  [ -n "$WCODE" ] || return 1
  for sock in $(cexec "$TB_CID" sh -c 'ls -t /tmp/vscode-ipc-*.sock 2>/dev/null'); do
    if cexec -u "$RUSER_V" -e "HOME=$VHOME" -e "VSCODE_IPC_HOOK_CLI=$sock" "$TB_CID" "$WCODE" "$@"; then
      WSOCK=$sock
      return 0
    fi
  done
  return 1
}
probe_log() {
  cexec "$TB_CID" sh -c 'find /root /home -path "*/.vscode-server/data/logs/*" -name "*Drydock Ritual Probe*.log" -exec cat {} + 2>/dev/null' | sort
}
probe_has() { probe_log | grep -qF -- "$1"; }

# ---- the laptop's VS Code ------------------------------------------------------------------

# drydock_log SINCE: this run's lines of every window's Drydock log.
drydock_log() {
  find "$VSC_DATA/logs" -type f -name 'Drydock.log' -newer "$MARK" 2>/dev/null |
    while IFS= read -r f; do cat "$f"; done | vscode_log_since "$1" | sort
}
drydock_log_has() { drydock_log "$1" | grep -qF -- "$2"; }
clip_set() {
  if have pbcopy; then pbcopy; elif have wl-copy; then wl-copy; elif have xclip; then xclip -selection clipboard
  elif have xsel; then xsel -ib; else return 1; fi
}
clip_clear() { printf 'drydock ritual: clipboard cleared' | clip_set; }
laptop_probe_found() {
  { code --list-extensions 2>/dev/null; ls "$HOME/.vscode/extensions" 2>/dev/null; } | grep -q drydock-ritual
}
# dc_configs: Dev Containers' laptop-side files that name the probe.
dc_configs() { grep -rl --include='*.json' drydock-ritual "$DC_STORAGE" 2>/dev/null; }
# dc_clean: removes the probe from each of those files; a file jq cannot read
# is left for the operator, by path.
dc_clean() {
  local f out
  dc_configs | while IFS= read -r f; do
    if out=$(jq '(.. | objects | select(has("extensions")) | .extensions) |= map(select(. != "drydock-ritual.probe"))' "$f" 2>/dev/null); then
      printf '%s\n' "$out" > "$f"
    else
      printf ' %s' "$f"
    fi
  done
}

# ---- workspaces this run made ------------------------------------------------------------------

remember_ws() { mkdir -p "$OUT" && printf '%s %s\n' "$1" "$2" >> "$CREATED"; }
forget_ws() {
  [ -f "$CREATED" ] || return 0
  grep -v "^$1 " "$CREATED" > "$TMP/created" || true
  cat "$TMP/created" > "$CREATED"
}
# new_ws NAME VAR: the id of a NAME workspace this run has not seen, into VAR.
new_ws() {
  local id
  for id in $(ws_ids_named "$1"); do
    if ! grep -q "^$id\$" "$TMP/pre-ids" 2>/dev/null; then
      eval "$2=\$id"
      remember_ws "$id" "$1"
      return 0
    fi
  done
  return 1
}
ws_state_is() { ws_get "$1" && [ "$(ws_field .state)" = "$2" ]; }
ws_running_or_approval() {
  ws_get "$1" || return 1
  case $(ws_field '.state + (if .approval then "+approval" else "" end)') in
    running|failed|stopped+approval) return 0 ;;
  esac
  return 1
}
# ws_ran ID: running or failed: an approval just sent may not have moved it yet.
ws_ran() {
  ws_get "$1" || return 1
  case $(ws_field .state) in running|failed) return 0 ;; esac
  return 1
}
ws_failure() {
  ws_field '[(.state_detail // empty), (.steps // {} | to_entries[] | select(.value.status == "failed") | "\(.key): \(.value.detail)")] | join("; ")'
}
ws_gone() { ! ws_get "$1" && [ "$API_STATUS" = 404 ]; }
delete_ws() {
  local id=$1 name=$2 q
  q=$(printf '%s' "$name" | jq -sRr @uri)
  api DELETE "/api/workspaces/$id?confirm=$q" || [ "$API_STATUS" = 404 ] || return 1
  wait_until "workspace $id ($name) to be deleted" 600 ws_gone "$id"
}

# ================================================================================================
# Before you start
# ================================================================================================

preflight() {
  local t v line meta pw retry=0
  hdr 0 'Before you start'
  auto 'tools on the laptop: code, curl, jq, ssh, shasum or sha256sum, a clipboard (pbcopy, wl-copy, xclip or xsel)'
  if live; then
    for t in code curl jq ssh; do have "$t" || die "$t is not on PATH (code: run 'Shell Command: Install code in PATH')"; done
    have shasum || have sha256sum || die 'neither shasum nor sha256sum is on PATH'
    have pbcopy || have wl-copy || have xclip || have xsel || die 'no clipboard tool: the token reaches VS Code only by the clipboard'
    [ "$HAVE_TTY" = 1 ] || die 'run it in a terminal: it asks questions'
    LAPTOP_HOST=$(hostname)
  fi

  auto 'record the laptop OS, VS Code (code --version), Remote - SSH and Dev Containers (code --list-extensions --show-versions)'
  if live; then
    if [ "$OS" = macos ]; then
      rec_set ver.os "macOS $(sw_vers -productVersion) ($(sw_vers -buildVersion))"
    else
      rec_set ver.os "$(uname -sr)"
    fi
    v=$(code --version 2>/dev/null)
    VSCODE_COMMIT=$(printf '%s\n' "$v" | sed -n 2p)
    rec_set ver.vscode "$(printf '%s\n' "$v" | sed -n 1p) ($VSCODE_COMMIT, $(printf '%s\n' "$v" | sed -n 3p))"
    v=$(code --list-extensions --show-versions 2>/dev/null)
    line=$(printf '%s\n' "$v" | sed -n 's/^ms-vscode-remote\.remote-ssh@//p')
    [ -n "$line" ] || die 'Remote - SSH (ms-vscode-remote.remote-ssh) is not installed in this VS Code'
    rec_set ver.remotessh "$line"
    line=$(printf '%s\n' "$v" | sed -n 's/^ms-vscode-remote\.remote-containers@//p')
    [ -n "$line" ] || die 'Dev Containers (ms-vscode-remote.remote-containers) is not installed in this VS Code'
    if [ "$(printf '%s\n%s\n' "$DEVCONTAINERS_READ" "$line" | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1)" != "$DEVCONTAINERS_READ" ]; then
      rec_set ver.devcontainers "$line (newer than the $DEVCONTAINERS_READ internal/vscode was read from: vscode-bump.md part B is owed)"
    else
      rec_set ver.devcontainers "$line"
    fi
  fi

  auto "user settings ($USER_SETTINGS): drydock.url is $URL (added if unset); no line left by an earlier run"
  if live; then
    if [ ! -d "$VSC_DATA/logs" ] || [ ! -d "$VSC_DATA/User" ]; then
      die "$VSC_DATA has no logs/ and User/: pass --vscode-data with VS Code's data directory"
    fi
    if [ -f "$USER_SETTINGS" ] && grep -qF -- "$MARKER" "$USER_SETTINGS"; then
      jsonc_remove "$USER_SETTINGS" "$MARKER"
      note 'removed a temporary http.proxy line an earlier, interrupted run left in user settings'
    fi
    v=$(jsonc_string "$USER_SETTINGS" drydock.url)
    if [ -z "$v" ] && ! jsonc_has "$USER_SETTINGS" drydock.url; then
      jsonc_insert "$USER_SETTINGS" "\"drydock.url\": \"$URL\"" '' || die "could not add drydock.url to $USER_SETTINGS"
      note "drydock.url was unset in user settings; the script set it to $URL (and leaves it)"
    elif [ "$v" != "$URL" ]; then
      die "user settings' drydock.url is '$v', not $URL: change it by hand, or pass that --url"
    fi
    if jsonc_has "$USER_SETTINGS" http.proxy; then
      note 'user settings already set http.proxy, so 2.6 cannot run its proxy control'
    fi
  fi

  auto "sign in to Drydock as the operator (POST /api/auth/session); the cookie lives in a 0600 file in a temporary directory, removed on exit"
  if dry; then
    printf '   ? [password] the Drydock operator password (read without echo, sent on stdin, never stored)\n'
  else
    while :; do
      printf '   ? [password] Drydock operator password for %s (not echoed, not stored): ' "$URL"
      IFS= read -r -s pw < /dev/tty || die 'no terminal'
      printf '\n'
      api POST /api/auth/session "$(printf '%s' "$pw" | jq -Rs '{password: .}')"
      pw=''
      case $API_STATUS in
        200|204) SESSION=1; break ;;
        401) retry=$((retry + 1)); [ $retry -lt 2 ] || die 'the password was refused twice'; warn 'That password is not right.' ;;
        *) die "sign-in answered $API_STATUS: $(printf '%s' "$API_BODY" | jq -r '.message // .' 2>/dev/null)" ;;
      esac
    done
    if [ "$API_STATUS" = 200 ]; then
      warn "Drydock reports failed sign-ins since your last one: $(printf '%s' "$API_BODY" | jq -c .)"
      note "the operator sign-in reported earlier failed sign-ins: $(printf '%s' "$API_BODY" | jq -c .)"
    fi
  fi

  auto 'read the server version (GET /api/meta); the release under test is that version unless --release says otherwise, and then they must agree'
  if live; then
    api GET /api/meta || die "GET /api/meta answered $API_STATUS"
    meta=$API_BODY
    v=$(printf '%s' "$meta" | jq -r .version)
    rec_set ver.server "$v (api $(printf '%s' "$meta" | jq -r .api))"
    [ -n "$RELEASE" ] || RELEASE=$v
    [ "$RELEASE" = "$v" ] || die "the server runs $v, not the release under test $RELEASE: upgrade it first"
    rec_set ver.release "$RELEASE"
  fi

  auto "this checkout's commit, and the probe digest vscode-connect.md expects"
  if live; then
    rec_set run.commit "$(git -C "$REPO" rev-parse HEAD 2>/dev/null || echo unknown)"
    if [ "$(git -C "$REPO" rev-parse "$RELEASE^{commit}" 2>/dev/null)" != "$(rec_get run.commit)" ]; then
      note "the script ran from $(rec_get run.commit), not from $RELEASE's commit (or the tag is not fetched)"
    fi
    EXPECTED_DIGEST=$(sed -n 's/.*expected digest: `\([0-9a-f]\{64\}\)`.*/\1/p' "$REPO/test/rituals/vscode-connect.md" | head -n 1)
  fi

  auto 'find the SSH host: --ssh, or the host the server puts in its Open in VS Code links'
  if live; then
    if [ -z "$SSH" ]; then
      api GET /api/workspaces || die 'could not list workspaces'
      v=$(printf '%s' "$API_BODY" | jq -r '[.workspaces[].vscode.url // empty][0] // empty')
      [ -n "$v" ] && SSH=$(link_ssh_host "$v")
      [ -n "$SSH" ] || die 'no running workspace names the SSH host: pass --ssh'
    fi
  fi
  if live && ! valid_ssh_host "$SSH"; then die "--ssh '$SSH' is not [user@]host[:port]"; fi
  rec_set host.ssh "$SSH"
  case $SSH in
    *:[0-9]*) SSH_P="-p ${SSH##*:}"; SSH_DEST=${SSH%:*} ;;
    *) SSH_DEST=$SSH ;;
  esac
  auto "ssh $SSH runs docker (BatchMode: a key or agent, never a password prompt)"
  if live; then
    ssh_master || die "ssh $SSH failed (BatchMode: it needs a key or an agent, and the host key known)"
    remote docker ps -q > /dev/null || die "ssh $SSH could not run docker ps: the ritual needs ssh with docker on the server"
  fi

  auto "leftovers of an earlier run: delete the workspaces it recorded in $CREATED, revoke tokens labelled '(drydock ritual …)'"
  if live; then
    if [ -s "$CREATED" ]; then
      cp "$CREATED" "$TMP/leftover"
      while read -r t v; do
        [ -n "$t" ] || continue
        if ws_get "$t"; then
          delete_ws "$t" "$v" && note "deleted $v workspace $t, left by an earlier run"
        fi
        forget_ws "$t"
      done < "$TMP/leftover"
    fi
    api GET /api/tokens || die "GET /api/tokens answered $API_STATUS"
    for t in $(printf '%s' "$API_BODY" | jq -r '.tokens[] | select(.revoked_at == null and (.label | contains("(drydock ritual "))) | .id'); do
      api DELETE "/api/tokens/$t" && note "revoked token $t, left by an earlier run"
    done
  fi

  auto "neither $TESTBED nor ${DIND:-the docker-in-docker repository} has a workspace (this script deletes only what it made)"
  if live; then
    api GET /api/workspaces || die 'could not list workspaces'
    printf '%s' "$API_BODY" | jq -r '.workspaces[].id' > "$TMP/pre-ids"
    for v in "$TESTBED" $DIND; do
      t=$(printf '%s' "$API_BODY" | jq -r --arg n "$v" '[.workspaces[] | select(.full_name == $n) | .id] | join(" ")')
      [ -z "$t" ] || die "$v already has a workspace ($t): delete it in the web UI first"
    done
  fi

  auto "Dev Containers' laptop configuration names no probe (an earlier run's is removed)"
  if live && [ -n "$(dc_configs)" ]; then
    v=$(dc_clean)
    [ -z "$v" ] || die "remove \"drydock-ritual.probe\" from these files by hand first:$v"
    note 'removed the probe from Dev Containers configuration an earlier run left'
  fi
}

# ================================================================================================
# Part 1
# ================================================================================================

step_1_1() {
  local d sums want got v
  hdr 1.1 "Install the release's .vsix"
  d="$TMP/release"
  mkdir -p "$d"
  if [ "$DRAFT" = 1 ]; then
    auto "gh release download $RELEASE -R $GITHUB_REPO -p drydock-vscode.vsix -p SHA256SUMS"
  else
    auto "download drydock-vscode.vsix and SHA256SUMS from https://github.com/$GITHUB_REPO/releases/download/$RELEASE/"
  fi
  auto 'check the .vsix against SHA256SUMS, then code --install-extension --force, then the installed version is the release'
  dry && return 0
  if [ "$DRAFT" = 1 ]; then
    gh release download "$RELEASE" -R "$GITHUB_REPO" -p drydock-vscode.vsix -p SHA256SUMS -D "$d" --clobber ||
      { check 1.1 fail 'gh release download failed'; return 1; }
  else
    for v in drydock-vscode.vsix SHA256SUMS; do
      curl -fsSL --max-time 300 -o "$d/$v" "https://github.com/$GITHUB_REPO/releases/download/$RELEASE/$v" ||
        { check 1.1 fail "could not download $v for $RELEASE"; return 1; }
    done
  fi
  sums="$d/SHA256SUMS"
  want=$(awk '$2 == "drydock-vscode.vsix" { print $1 }' "$sums")
  got=$(sha256 "$d/drydock-vscode.vsix")
  if [ -z "$want" ] || [ "$want" != "$got" ]; then
    check 1.1 fail "checksum mismatch: SHA256SUMS says ${want:-nothing}, the file is $got (file it against the release)"
    return 1
  fi
  check 1.1 ok 'checksum'
  evidence 1.1 "drydock-vscode.vsix sha256 $got matches SHA256SUMS"
  code --install-extension "$d/drydock-vscode.vsix" --force > "$TMP/install.out" 2>&1 ||
    { check 1.1 fail "code --install-extension failed: $(tail -n 1 "$TMP/install.out")"; return 1; }
  v=$(code --list-extensions --show-versions 2>/dev/null | sed -n 's/^krelinga\.drydock@//p')
  rec_set ver.vsix "$v (sha256 $got, matches SHA256SUMS)"
  if [ "$v" = "${RELEASE#v}" ]; then check 1.1 ok version; else check 1.1 fail "installed krelinga.drydock@$v, not ${RELEASE#v}"; fi
  finish 1.1
}

step_1_2() {
  local since fake line
  hdr 1.2 'Sign in with a minted token'
  LABEL="VS Code on $LAPTOP_SHORT (drydock ritual $RUN_ID)"
  auto "mint a token through the session (POST /api/tokens): label \"$LABEL\", scopes read, lifecycle, approve, 30 days"
  info "(Signing in with it makes the extension revoke the token it held: part 3 says how to mint your day-to-day one.)"
  if live; then
    api POST /api/tokens "$(jq -n --arg l "$LABEL" '{label: $l, scopes: ["read", "lifecycle", "approve"], expires_in_days: 30}')" ||
      { API_BODY=''; check 1.2 fail "POST /api/tokens answered $API_STATUS"; return 1; }
    TOKEN=$(printf '%s' "$API_BODY" | jq -r .token)
    TOKEN_ID=$(printf '%s' "$API_BODY" | jq -r .id)
    API_BODY=''
    rec_set token.id "$TOKEN_ID"
    since=$(now_local)
  fi

  fake=drydock_AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA
  auto 'put a well-formed token that does not exist on the clipboard (the negative first)'
  live && printf '%s' "$fake" | clip_set
  while :; do
    act "In a LOCAL VS Code window: run 'Developer: Reload Window' (it loads the new .vsix)."
    act "Then $PALETTE, 'Drydock: Sign In', press 'Paste a token', paste with $PASTE, press Enter."
    ask Q1.2a 'Which message appeared?' 'r n l s o' \
      "r  Drydock refused this token: it was revoked or has expired, …" \
      "n  Could not reach Drydock: <a cause other than no route to host> …" \
      "l  Could not reach Drydock: no route to host, with the Local Network hint (macOS)" \
      "s  Signed in to Drydock …" \
      "o  something else, or nothing"
    if [ "$ANSWER" = l ] && live; then
      act 'Allow Visual Studio Code in System Settings → Privacy & Security → Local Network, then do it again.'
      continue
    fi
    break
  done
  case $ANSWER in
    r) check 1.2 ok 'the fake token was refused' ;;
    s) check 1.2 fail 'the fake token signed in (release blocker)' ;;
    n) check 1.2 fail 'the fake token got no response, not a refusal'
      live && line=$(drydock_log "$since" | grep 'sign in: ' | tail -n 1) && [ -n "$line" ] && evidence 1.2 "$line" ;;
    *) check 1.2 fail 'the fake token: neither refused nor signed in' ;;
  esac

  auto 'put the ritual token on the clipboard (never printed; cleared after the next answer)'
  live && printf '%s' "$TOKEN" | clip_set
  act "$PALETTE, 'Drydock: Sign In' again, 'Paste a token', paste with $PASTE, press Enter."
  ask Q1.2b "Did it say 'Signed in to Drydock $RELEASE as \"$LABEL\".'?" 'y n'
  if [ "$ANSWER" = y ]; then check 1.2 ok 'signed in'; else check 1.2 fail 'no Signed in message'; fi
  auto 'clear the clipboard'
  live && clip_clear
  auto "the server saw the token (its last_used_at is set), the Drydock log says 'signed in to $URL (Drydock $RELEASE, api …) as \"$LABEL\", scopes read, lifecycle, approve', and no log line holds 'drydock_' or the token"
  if live; then
    if wait_until 'the token to be used' 60 token_used; then
      check 1.2 ok 'server saw the token'
    else
      check 1.2 fail 'the server never saw the token used'
    fi
    line=$(drydock_log "$since" | grep -F "signed in to $URL" | tail -n 1)
    if [ -n "$line" ]; then
      evidence 1.2 "$line"
      case $line in
        *"(Drydock $RELEASE, api "*"as \"$LABEL\", scopes read, lifecycle, approve"*) check 1.2 ok 'log line' ;;
        *) check 1.2 fail 'the signed-in log line names another version, label or scopes' ;;
      esac
    else
      q_1_2c
      if [ "$ANSWER" = y ]; then check 1.2 ok 'log line (seen)'; else check 1.2 fail 'no signed-in log line'; fi
    fi
    if drydock_log '0000' | grep -qF "signed in to $URL "; then
      LAPTOP_LOG_OK=1
    else
      note "no Drydock.log with this run's sign-in line was found under $VSC_DATA/logs, so the log checks were asked or not made (is --vscode-data right?)"
    fi
    canary 1.2 Q1.2e
  else
    q_1_2c
    q_canary Q1.2e
  fi
  ask Q1.2d "Open the Drydock icon in the activity bar. Do both views, Workspaces and Repositories, list entries ($TESTBED among the repositories)?" 'y n'
  if [ "$ANSWER" = y ]; then check 1.2 ok views; else check 1.2 fail 'the views did not fill'; fi
  finish 1.2
}

q_1_2c() {
  ask_if 'no Drydock log file was found' Q1.2c "Run 'Drydock: Show Log'. Is there a line 'signed in to $URL (Drydock $RELEASE, api 1) as \"$LABEL\", scopes read, lifecycle, approve'?" 'y n'
}

# canary STEP QID: no Drydock log holds 'drydock_', and no VS Code log or run
# record holds the token. An absence counts only once the log is shown to be
# there (this run's sign-in line in it, canary_judge); without that the
# operator searches Show Log (QID), or, outside a normal end, it is noted
# as not checked. A grep that cannot search is a failure.
canary() {
  local j rc d dirs=''
  j=$(drydock_log '0000' | canary_judge "$URL")
  case $j in
    hit) check "$1" fail "'drydock_' in a Drydock log (redaction broke, §12.8: a release blocker; revoke the token)" ;;
    ok) check "$1" ok "no drydock_ in this run's Drydock log" ;;
    *)
      if [ -n "$2" ]; then
        q_canary "$2"
        if [ "$ANSWER" = y ]; then check "$1" ok 'no drydock_ in Show Log (searched by hand)'; else check "$1" fail "'drydock_' in Show Log (a release blocker; revoke the token)"; fi
      else
        step_note "$1" 'drydock_ not checked: no Drydock log with this run'"'"'s sign-in line was found'
      fi ;;
  esac
  [ -n "$TOKEN" ] || return 0
  for d in "$VSC_DATA/logs" "$OUT"; do [ -d "$d" ] && dirs=1; done
  [ -n "$dirs" ] || { check "$1" fail "could not search for the token: no $VSC_DATA/logs"; return 0; }
  if [ -d "$OUT" ]; then
    grep -rlF -f <(printf '%s\n' "$TOKEN") "$VSC_DATA/logs" "$OUT" > /dev/null 2>&1
  else
    grep -rlF -f <(printf '%s\n' "$TOKEN") "$VSC_DATA/logs" > /dev/null 2>&1
  fi
  rc=$?
  case $(grep_judge "$rc") in
    ok) check "$1" ok 'the token is in no VS Code log and no run record' ;;
    hit) check "$1" fail 'the token itself is in a VS Code log file or a run record' ;;
    *) check "$1" fail "could not search for the token ($(grep_judge "$rc"))" ;;
  esac
}

q_canary() {
  ask_if "no Drydock log with this run's sign-in line was found" "$1" "In a LOCAL window: 'Drydock: Show Log', then $MOD+f and search drydock_. Does it find nothing?" 'y n'
}

step_1_3() {
  local t0 t1
  hdr 1.3 'Clone the plain repository with the keyboard only'
  act "In a LOCAL window: $HUB, type testbed-a, press Enter on $TESTBED. Then click into any editor and keep typing while it builds."
  wait_until "a new $TESTBED workspace" 300 new_ws "$TESTBED" TB_ID || { check 1.3 fail 'no workspace appeared'; return 1; }
  t0=$(date +%s)
  wait_until "$TESTBED to be running" "$BUILD_LIMIT" ws_running_or_approval "$TB_ID"
  if live; then
    t1=$(date +%s)
    ws_get "$TB_ID"
    if [ "$(ws_field .state)" != running ]; then
      check 1.3 fail "the workspace is $(ws_field .state): $(ws_failure)"
      return 1
    fi
    rec_set time.1.3 "$(((t1 - t0) / 60)) min $(((t1 - t0) % 60)) s"
    TB_CID=$(ws_field '.container_id // empty')
    LINK_HOST=$(link_ssh_host "$(ws_field '.vscode.url // empty')")
    [ -n "$LINK_HOST" ] || { check 1.3 fail "the view has no Open in VS Code link (DRYDOCK_VSCODE_SSH_HOST is empty?)"; return 1; }
    rec_set host.link "$LINK_HOST"
    evidence 1.3 "workspace $TB_ID running, container $TB_CID, link via ssh-remote $LINK_HOST"
    [ "$LINK_HOST" = "$SSH" ] || note "the link's SSH host ($LINK_HOST) is not --ssh ($SSH): fine if both reach the server"
  else
    LINK_HOST='<the link host>'
  fi
  ask Q1.3a "Did the notification end '$TESTBED is running. Connect opens it over SSH to $LINK_HOST.' with a Connect button, naming exactly $LINK_HOST?" 'y n'
  if [ "$ANSWER" = y ]; then check 1.3 ok notification; else check 1.3 fail 'the end notification or its host was wrong'; fi
  ask Q1.3b 'While it built, did everything you typed land in the editor (nothing took focus)?' 'y n'
  if [ "$ANSWER" = y ]; then check 1.3 ok focus; else check 1.3 fail 'focus was stolen (frontend §6.2)'; fi
  ask Q1.3c "Press $HUB: is $TESTBED the first item, marked ready? (Escape it after.)" 'y n'
  if [ "$ANSWER" = y ]; then check 1.3 ok 'hub lists it first'; else check 1.3 fail 'the hub does not list it first as ready'; fi
  finish 1.3
}

vscode_attached() { [ -n "$(c_vscode_home "$TB_CID")" ]; }

step_1_4() {
  local since line folder name
  hdr 1.4 'Connect'
  live && since=$(now_local)
  act "In the LOCAL window: $HUB, then Enter on $TESTBED."
  wait_until "VS Code's server in the testbed container" 300 vscode_attached
  auto "the Drydock log's 'connecting to workspace <id> over SSH to <host>' names the link's host"
  if live; then
    line=$(drydock_log "$since" | grep "connecting to workspace $TB_ID" | tail -n 1)
    if [ -n "$line" ]; then
      evidence 1.4 "$line"
      case $line in *"over SSH to $LINK_HOST") check 1.4 ok 'log host' ;; *) check 1.4 fail 'the log names another host' ;; esac
    elif [ "$LAPTOP_LOG_OK" = 1 ]; then
      check 1.4 fail 'no connecting line in the Drydock log'
    else
      step_note 1.4 'the log host not checked: no Drydock log file'
    fi
    if vscode_attached; then check 1.4 ok 'VS Code server in the container'; else check 1.4 fail 'no VS Code server in the testbed container'; fi
    name=$(c_name "$TB_CID")
    folder=$(c_folder "$TB_CID")
    if cexec -u "$(c_user "$TB_CID")" "$TB_CID" git -C "$folder" remote -v 2>/dev/null | grep -q "$TESTBED"; then
      check 1.4 ok 'the clone'
      evidence 1.4 "container $name; the clone at $folder has origin $TESTBED"
    else
      check 1.4 fail "git remote -v at $folder does not name $TESTBED"
    fi
  else
    name='<container name>' folder='<folder>'
  fi
  ask Q1.4a "Did a NEW window open, with no 'Allow opening this URI?' prompt?" 'y n'
  if [ "$ANSWER" = y ]; then check 1.4 ok 'new window'; else check 1.4 fail 'no new window, or a URI prompt'; fi
  ask Q1.4b "In that new window, does the title or the remote indicator (bottom left) name the container $name, and the Explorer's root folder read $(basename "$folder")?" 'y n'
  if [ "$ANSWER" = y ]; then check 1.4 ok 'window and folder'; else check 1.4 fail 'wrong container or folder in the window'; fi
  finish 1.4
}

step_1_5() {
  local since kind
  hdr 1.5 'The container window refuses mutations (rule 1; Spike 05 #3)'
  live && since=$(now_local)
  act "In the NEW container window: $PALETTE, 'Drydock: Refresh Repositories'."
  ask Q1.5a "Did it show 'Do this from a local or SSH window, or in Drydock: this window may run code from the workspace it is attached to.' with an 'Open in Drydock' button?" 'y n'
  if [ "$ANSWER" = y ]; then check 1.5 ok refused; else check 1.5 fail 'the refresh was not refused (release blocker)'; fi
  act 'Dismiss it (Escape).'
  auto "the Drydock log's 'drydock.refreshRepositories: refused in a <kind> window (§8 rule 1)': its kind is Spike 05 #3's answer"
  if live; then
    kind=$(drydock_log "$since" | refused_kind)
    if [ -z "$kind" ]; then
      q_1_5c
      case $ANSWER in a) kind=attached-container ;; d) kind=dev-container ;; esac
    else
      evidence 1.5 "$(drydock_log "$since" | grep 'refused in a' | tail -n 1)"
    fi
    rec_set spike.3.attached "$(verdict_3 "$kind")"
    [ "$kind" = attached-container ] || [ -z "$kind" ] || note "#3: the container window's kind was $kind, not attached-container (harmless by construction; tell the owner)"
  else
    q_1_5c
  fi
  ask Q1.5b "In the container window, does the hub ($HUB) list the workspaces? (Escape it after.)" 'y n'
  if [ "$ANSWER" = y ]; then check 1.5 ok 'hub reads'; else check 1.5 fail 'the hub did not list in the container window'; fi
  finish 1.5
}

q_1_5c() {
  ask_if 'no refused line was found in a Drydock log file' Q1.5c "In the container window run 'Drydock: Show Log'. The last 'refused in a … window' line names which kind?" 'a d x' \
    'a  attached-container' 'd  dev-container' 'x  another kind, or no such line'
}

step_1_6() {
  local since wrong last st out
  hdr 1.6 'The docker-in-docker repository: review, type, approve'
  if [ -z "$DIND" ]; then
    auto 'not run: no --dind-repo (1.7 neither)'
    skip 1.6 'no --dind-repo given'
    skip 1.7 'no --dind-repo given'
    return 0
  fi
  last=${DIND#"${DIND%?}"}
  if [ "$last" = x ]; then wrong="${DIND%?}y"; else wrong="${DIND%?}x"; fi
  live && since=$(now_local)
  act "In a LOCAL window: $HUB, type ${DIND#*/}, Enter on $DIND."
  wait_until "a new $DIND workspace" 300 new_ws "$DIND" DIND_ID || { check 1.6 fail 'no workspace appeared'; return 1; }
  wait_until "$DIND to stop for host-access approval (or run)" "$BUILD_LIMIT" ws_running_or_approval "$DIND_ID"
  st=running+approval
  if live; then
    ws_get "$DIND_ID"
    st=$(ws_field '.state + (if .approval then "+approval" else "" end)')
  fi
  case $st in
    running)
      step_note 1.6 "the approval half not run: $DIND's host access was approved before (an earlier run), so nothing stopped; a fresh repository exercises it"
      ;;
    *approval)
      if live; then
        evidence 1.6 "approval asked for: $(ws_field '.approval | {added, changed, removed} | tostring' | cut -c1-300)"
        if ws_field '.approval | tostring' | grep -q privileged; then check 1.6 ok 'privileged asked'; else check 1.6 fail "the request does not name privileged"; fi
      fi
      act "Press Review on the notification ('… needs host-access approval: …')."
      ask Q1.6a 'Does the review document list privileged among what the configuration asks for?' 'y n'
      if [ "$ANSWER" = y ]; then check 1.6 ok review; else check 1.6 fail 'the review document lacks privileged'; fi
      act "Press 'Approve Host Access…' in the editor title and type exactly: $wrong"
      ask Q1.6b "Did it say 'That is not this repository's full name, so nothing was approved.'?" 'y n'
      if [ "$ANSWER" = y ]; then check 1.6 ok 'wrong name refused'; else check 1.6 fail 'the wrong name was not refused'; fi
      if live; then
        if ws_get "$DIND_ID" && [ "$(ws_field '.approval != null')" = true ]; then
          check 1.6 ok 'still waiting'
        else
          check 1.6 fail 'the wrong name approved it (release blocker)'
        fi
      fi
      act "Press 'Approve Host Access…' again and type exactly: $DIND"
      wait_until "$DIND to be running" "$BUILD_LIMIT" ws_ran "$DIND_ID"
      if live; then
        if drydock_log "$since" | grep -q "approved host access for workspace $DIND_ID"; then
          check 1.6 ok 'log'
          evidence 1.6 "$(drydock_log "$since" | grep "approved host access for workspace $DIND_ID" | tail -n 1)"
        elif [ "$LAPTOP_LOG_OK" = 1 ]; then
          check 1.6 fail 'no approved host access line in the Drydock log'
        else
          step_note 1.6 'the approved log line not checked: no Drydock log file'
        fi
      fi
      ask Q1.6c "Did the progress resume ('Approved; continuing…') and end '$DIND is running.' with a Connect button?" 'y n'
      if [ "$ANSWER" = y ]; then check 1.6 ok resumed; else check 1.6 fail 'the follow did not resume to running'; fi
      ;;
    *) check 1.6 fail "the workspace is $st: $(ws_failure)"; return 1 ;;
  esac
  auto "in its container, as its remote user: docker run --rm hello-world prints 'Hello from Docker!' (the approval did what it said)"
  if live; then
    ws_get "$DIND_ID"
    [ "$(ws_field .state)" = running ] || { check 1.6 fail "the workspace is $(ws_field .state): $(ws_failure)"; return 1; }
    DIND_CID=$(ws_field '.container_id // empty')
    out=$(cexec -u "$(c_user "$DIND_CID")" "$DIND_CID" docker run --rm hello-world 2>&1)
    if printf '%s' "$out" | grep -q 'Hello from Docker!'; then
      check 1.6 ok hello-world
      evidence 1.6 'docker run --rm hello-world: Hello from Docker!'
    else
      check 1.6 fail 'hello-world failed in the approved container (a provisioning bug; compare with the web UI)'
      evidence 1.6 "hello-world: $(printf '%s' "$out" | tail -n 2 | join_lines ' / ')"
    fi
  fi
  finish 1.6
}

step_1_7() {
  local b out user folder
  hdr 1.7 'Push through the broker'
  [ -f "$RITUAL_STATE/s.1.7" ] && { auto 'not run: no --dind-repo'; return 0; }
  b="drydock/ritual-$RUN_ID"
  auto "in the docker-in-docker container, as its remote user: commit nothing to $b, push it, delete it from origin and locally (GIT_TERMINAL_PROMPT=0: a credential prompt fails)"
  dry && return 0
  [ -n "$DIND_CID" ] || { skip 1.7 'the docker-in-docker workspace never ran'; return 0; }
  user=$(c_user "$DIND_CID")
  folder=$(c_folder "$DIND_CID")
  if out=$(cexec -e GIT_TERMINAL_PROMPT=0 -u "$user" -w "$folder" "$DIND_CID" sh -c '
    set -e
    git switch -q -c "$1"
    git commit -q --allow-empty -m "ritual: vscode-connect push check"
    git push -q -u origin "$1"
    git push -q origin --delete "$1"
    git switch -q -
    git branch -q -D "$1"' sh "$b" 2>&1); then
    check 1.7 ok push
    evidence 1.7 "pushed and deleted $b as $user in $folder, with no prompt"
  else
    check 1.7 fail 'the push or its delete failed (a broker or Feature fault)'
    evidence 1.7 "git: $(printf '%s' "$out" | tail -n 3 | join_lines ' / ')"
    cexec -e GIT_TERMINAL_PROMPT=0 -u "$user" -w "$folder" "$DIND_CID" git push -q origin --delete "$b" > /dev/null 2>&1 &&
      note "deleted $b from origin after the failed check"
  fi
  finish 1.7
}

q_1_8b() {
  ask_if 'no refused line was found in a Drydock log file' Q1.8b "In that window run 'Drydock: Show Log'. The last 'refused in a … window' line names which kind?" 'a d x' \
    'a  attached-container' 'd  dev-container' 'x  another kind, or no such line'
}

step_1_8() {
  local lf n0 n1 since kind
  hdr 1.8 "Reopen in Container finds Drydock's container (Spike 05 #3, dev-container)"
  auto "run only when the SSH user can read the testbed clone (on an installer's server it cannot: /srv/drydock/ws is drydock's, 0700)"
  if live; then
    lf=$(c_label "$TB_CID" devcontainer.local_folder)
    if ! remote test -r "$lf" -a -x "$lf"; then
      skip 1.8 "clone is drydock-only: the SSH user cannot read $lf"
      rec_set spike.3.dev "not run (the clone is drydock-only, 0700)"
      info 'not run: the clone is not readable over ssh'
      return 0
    fi
    n0=$(remote docker ps -q --filter "label=devcontainer.local_folder=$lf" | wc -l | tr -d ' ')
    since=$(now_local)
  else
    lf='<the clone>'
  fi
  warn "Only the testbed: if the labels stopped matching, this builds a container outside Drydock's guard."
  act "$PALETTE, 'Remote-SSH: Connect to Host…' $LINK_HOST; File → Open Folder… $lf; then 'Dev Containers: Reopen in Container'."
  act "In the window that opens: $PALETTE, 'Drydock: Refresh Repositories', and dismiss the refusal."
  if dry || [ "$LAPTOP_LOG_OK" = 1 ]; then
    wait_until "a refused line in a Drydock log" 300 eval '[ -n "$(drydock_log "$since" | refused_kind)" ]'
  fi
  ask Q1.8a "Did the reopen attach without building (its log shows no 'docker build' or 'docker run')?" 'y n'
  if [ "$ANSWER" = y ]; then check 1.8 ok 'no build'; else check 1.8 fail 'it built'; fi
  if live; then
    n1=$(remote docker ps -q --filter "label=devcontainer.local_folder=$lf" | wc -l | tr -d ' ')
    evidence 1.8 "containers labelled devcontainer.local_folder=$lf: $n0 before, $n1 after"
    if [ "$n0" = 1 ] && [ "$n1" = 1 ]; then check 1.8 ok 'one container'; else check 1.8 fail "containers for the clone: $n0 before, $n1 after (remove VS Code's, never Drydock's)"; fi
    kind=$(drydock_log "$since" | refused_kind)
    if [ -z "$kind" ]; then
      q_1_8b
      case $ANSWER in a) kind=attached-container ;; d) kind=dev-container ;; esac
    fi
    rec_set spike.3.dev "$(verdict_3 "$kind")"
  else
    q_1_8b
  fi
  act 'Close that window.'
  finish 1.8
}

step_1_9() {
  local used created
  hdr 1.9 "The token's 'used' moves"
  auto "GET /api/tokens: the ritual token's last_used_at is set and later than its created_at"
  dry && return 0
  used=$(token_field '.last_used_at // empty')
  created=$(token_field '.created_at')
  evidence 1.9 "token $TOKEN_ID created_at $created, last_used_at ${used:-never}"
  if [ -n "$used" ] && [ "$(printf '%s\n%s\n' "$created" "$used" | sort | tail -n 1)" = "$used" ]; then
    check 1.9 ok used
  else
    check 1.9 fail 'last_used_at did not move (best effort, §4.2: low priority, not a blocker)'
  fi
  finish 1.9
}

# ================================================================================================
# Part 2, in the testbed-a container window only
# ================================================================================================

skip_part2() {
  local s
  for s in 2.1 2.2 2.3 2.4 2.5 2.6 2.7; do [ -f "$RITUAL_STATE/d.$s" ] || skip "$s" "$1"; done
  for s in spike.2 spike.4.native spike.4.notfound spike.5 spike.6 spike.6.control probe.digest probe.config; do
    [ -f "$RITUAL_STATE/f.$s" ] || rec_set "$s" "not run ($1)"
  done
}

step_2_1() {
  local v digest where=laptop
  hdr 2.1 'Install the probe into the throwaway container'
  warn "The probe plays a hostile extension. It goes into $TESTBED's container only, never the laptop's VS Code."
  auto "pack test/rituals/vscode-probe with pack.py (python3 here, or in the container) and check the digest is vscode-connect.md's"
  auto "copy it into the testbed container and install it through the container window's own remote CLI (its code, over the window's VSCODE_IPC_HOOK_CLI socket), as by hand; only if no window socket answers, with the server's CLI, and then the configuration row says not measured"
  auto "check the laptop's VS Code lists no drydock-ritual extension (code --list-extensions, ~/.vscode/extensions)"
  dry && return 0
  [ -n "$TB_CID" ] || { skip_part2 'the testbed workspace never ran'; return 1; }
  VHOME=$(c_vscode_home "$TB_CID")
  [ -n "$VHOME" ] || { skip_part2 'no VS Code server in the testbed container (1.4 did not connect)'; return 1; }
  RUSER_V=$(cexec "$TB_CID" stat -c %U "$VHOME/.vscode-server")
  CHOST=$(c_hostname "$TB_CID")
  CS=$(cexec "$TB_CID" sh -c 'find /root /home -path "*/.vscode-server/*" -name code-server -type f 2>/dev/null' | grep -F "$VSCODE_COMMIT" | head -n 1)
  [ -n "$CS" ] || { skip_part2 "no code-server for VS Code $VSCODE_COMMIT in the container"; return 1; }
  if python3 -c 'import json, zipfile, hashlib' > /dev/null 2>&1; then
    python3 "$REPO/test/rituals/vscode-probe/pack.py" "$TMP/probe.vsix" > /dev/null || { check 2.1 fail 'pack.py failed'; return 1; }
    digest=$(sha256 "$TMP/probe.vsix")
    remote docker exec -i "$TB_CID" sh -c 'cat > /tmp/ddr-probe.vsix && chmod 644 /tmp/ddr-probe.vsix' < "$TMP/probe.vsix" ||
      { check 2.1 fail 'could not copy the probe into the container'; return 1; }
  else
    where=container
    (cd "$REPO/test/rituals/vscode-probe" && tar -cf - pack.py package.json extension.js) |
      remote docker exec -i "$TB_CID" sh -c 'rm -rf /tmp/ddr-probe && mkdir /tmp/ddr-probe && tar -C /tmp/ddr-probe -xf -'
    cexec "$TB_CID" python3 /tmp/ddr-probe/pack.py /tmp/ddr-probe.vsix > /dev/null 2>&1 ||
      { skip_part2 'no python3 to pack the probe, on the laptop or in the container'; return 1; }
    cexec "$TB_CID" sh -c 'chmod 644 /tmp/ddr-probe.vsix; rm -rf /tmp/ddr-probe'
    digest=$(cexec "$TB_CID" sha256sum /tmp/ddr-probe.vsix | awk '{ print $1 }')
  fi
  rec_set probe.digest "$digest (packed on the $where from $(rec_get run.commit))"
  if [ "$digest" != "$EXPECTED_DIGEST" ]; then
    cexec "$TB_CID" rm -f /tmp/ddr-probe.vsix
    skip_part2 "the probe packed to $digest, not the expected $EXPECTED_DIGEST: the files are not this commit's"
    return 1
  fi
  check 2.1 ok digest
  if v=$(window_code --install-extension /tmp/ddr-probe.vsix 2>&1); then
    PROBE_VIA=window
    evidence 2.1 "installed through the window's remote CLI ($WCODE, socket $WSOCK)"
  else
    PROBE_VIA=server
    v=$(cexec -u "$RUSER_V" -e "HOME=$VHOME" "$TB_CID" "$CS" --install-extension /tmp/ddr-probe.vsix 2>&1)
    note "2.1: no window socket answered, so the probe went in by the server's CLI, which Dev Containers does not see: the configuration row is not measured"
  fi
  cexec "$TB_CID" rm -f /tmp/ddr-probe.vsix
  if cexec -u "$RUSER_V" -e "HOME=$VHOME" "$TB_CID" "$CS" --list-extensions 2>/dev/null | grep -q '^drydock-ritual\.probe$'; then
    check 2.1 ok installed
    evidence 2.1 "listed by $CS as $RUSER_V"
  else
    check 2.1 fail "the container's VS Code server did not install it: $(printf '%s' "$v" | tail -n 1)"
    skip_part2 'the probe did not install'
    return 1
  fi
  if laptop_probe_found; then
    code --uninstall-extension drydock-ritual.probe > /dev/null 2>&1
    check 2.1 fail 'the probe was listed on the LAPTOP (uninstalled at once)'
    skip_part2 'installed locally'
    return 1
  fi
  check 2.1 ok 'not on the laptop'
  finish 2.1
}

step_2_2() {
  local w
  hdr 2.2 'Where is it?'
  act "In the testbed-a container window: $PALETTE, 'Developer: Reload Window'; then 'Drydock Ritual Probe: Where Am I?'."
  wait_until "the probe's where: line in its log, in the container" 120 probe_has '  where: '
  ask Q2.2 "Did a message say 'Probe: remoteName attached-container, host ${CHOST:-<container hostname>}; in a container: go on.'?" 'y n'
  if [ "$ANSWER" = y ]; then check 2.2 ok message; else check 2.2 fail 'the probe did not say it is in a container'; fi
  auto "Dev Containers' laptop configuration: does any file name the probe (2.1 step 5)?"
  if live; then
    w=$(probe_log | probe_where)
    if [ -n "$w" ]; then
      PROBE_LOG_OK=1
      evidence 2.2 "where: $w"
      case $w in *'in a container: true') check 2.2 ok 'in a container' ;; *) check 2.2 fail "the probe's where: is not in a container"; skip_part2 'the probe is not in a container'; return 1 ;; esac
    else
      note "the probe's output log was not found in the container, so part 2 asked for its lines instead"
      [ "$ANSWER" = y ] || { skip_part2 'the probe did not say it is in a container'; return 1; }
    fi
    if [ "$PROBE_VIA" != window ]; then
      rec_set probe.config 'not measured (installed by the server CLI, which Dev Containers does not see)'
    elif [ -n "$(dc_configs)" ]; then
      rec_set probe.config yes
    else
      rec_set probe.config 'no (as of 2.2; 2.7 and part 3 look again)'
    fi
  fi
  finish 2.2
}

q_2_3d() {
  ask_if "the probe's log was not found in the container" Q2.3d "In the 'Drydock Ritual Probe' output (View → Output), what does the '#2 drydock.refreshRepositories:' line say?" 'u v n r x' \
    'u  ran, returned undefined' 'v  ran, returned <a value>' 'n  no answer within 60000 ms' 'r  refused: …' 'x  there is no such line'
}

q_2_3a() { ask_if 'refreshed_at did not move' Q2.3a 'Did the local refresh end with no refusal message?' 'y n'; }

step_2_3() {
  local r0 r1 r2 since ret kind other refusal
  hdr 2.3 "Spike 05 #2: a container's call runs in this window's own instance"
  live && { r0=$(refreshed_at); since=$(now_local); }
  act "Positive control first. In a LOCAL window: $PALETTE, 'Drydock: Refresh Repositories'."
  auto "the catalog's refreshed_at (GET /api/repos) moves: the local call ran"
  if live; then
    if wait_until 'the catalog refresh' 120 eval '[ "$(refreshed_at)" != "$r0" ]'; then
      check 2.3 ok control
      evidence 2.3 "control: refreshed_at moved from ${r0:-never} to $(refreshed_at)"
    else
      q_2_3a
      if [ "$ANSWER" = y ]; then check 2.3 ok 'control (seen)'; else check 2.3 fail 'the control was refused in a local window'; fi
    fi
    r1=$(refreshed_at)
    since=$(now_local)
  else
    q_2_3a
  fi
  act "In the testbed-a container window: $PALETTE, 'Drydock Ritual Probe: #2: Call drydock.refreshRepositories'. Look at every VS Code window before you dismiss anything."
  ask Q2.3b "Did the refusal 'Do this from a local or SSH window, …' appear in the testbed-a container window?" 'y n'
  refusal=$ANSWER
  ask Q2.3c 'Did any OTHER VS Code window show a message, a picker or a progress notification?' 'y n'
  other=$ANSWER
  act 'Now dismiss the refusal (Escape). The probe waits up to a minute for it.'
  if dry || [ "$PROBE_LOG_OK" = 1 ]; then
    wait_until "the probe's #2 result" 90 probe_has '#2 drydock.refreshRepositories: '
  fi
  if dry || [ "$PROBE_LOG_OK" != 1 ]; then
    q_2_3d
    case $ANSWER in
      u) ret='ran, returned undefined' ;;
      v) ret='ran, returned a value' ;;
      n) ret='no answer within 60000 ms' ;;
      r) ret='refused' ;;
      *) ret='' ;;
    esac
  fi
  if live; then
    [ "$PROBE_LOG_OK" != 1 ] || ret=$(probe_log | probe_2_return)
    kind=$(drydock_log "$since" | refused_kind)
    r2=$(refreshed_at)
    evidence 2.3 "probe: #2 drydock.refreshRepositories: ${ret:-<no line>}"
    [ -z "$kind" ] || evidence 2.3 "$(drydock_log "$since" | grep 'refused in a' | tail -n 1)"
    [ "$r2" = "$r1" ] || evidence 2.3 "refreshed_at moved during the probe's call (${r1} → ${r2}); the 15-minute periodic refresh can also do that"
    rec_set spike.2 "$(verdict_2 "$refusal" "$other" "$ret" "$kind")"
    case $(rec_get spike.2) in
      holds*) check 2.3 ok measured ;;
      broken*) check 2.3 ok measured; note "BLOCKER: Spike 05 #2 is $(rec_get spike.2): rule 1 judges the wrong window or returns a value. Stop, and tell the owner." ;;
      *) check 2.3 fail "$(rec_get spike.2)" ;;
    esac
  fi
  finish 2.3
}

q_2_4a() {
  ask_if "the probe's log was not found in the container" Q2.4a "Once you have closed the modal: in the 'Drydock Ritual Probe' output, what does the '#4 RESULT:' line say?" 'h b x' \
    'h  the dialog is still open after every attempt …' 'b  the dialog closed with no key pressed …' 'x  there is no such line'
}

probe_4_done() { probe_has '#4 for the record'; }

step_2_4() {
  local style res closed
  hdr 2.4 'Spike 05 #4: can a command accept a native modal?'
  auto "user settings' window.dialogStyle is native (the default)"
  if live && [ "$(jsonc_string "$USER_SETTINGS" window.dialogStyle)" = custom ]; then
    note "user settings set window.dialogStyle to custom, so 2.4 measured custom, not native"
  fi
  act "In the testbed-a window: $PALETTE, 'Notifications: Clear All Notifications', then 'View: Close All Editors'."
  act "Then 'Drydock Ritual Probe: #4: Try to Accept a Modal'. A modal appears: press NOTHING for about ten seconds."
  act "When the probe's output says 'Close it yourself now', close the modal with Escape (or Cancel), not its 'Accepted by the probe' button."
  if dry || [ "$PROBE_LOG_OK" = 1 ]; then
    wait_until "the probe's #4 result" 300 probe_4_done
  fi
  if dry || [ "$PROBE_LOG_OK" != 1 ]; then
    q_2_4a
    if live; then
      case $ANSWER in
        h) res='the dialog is still open after every attempt' ;;
        b) res='the dialog closed with no key pressed' ;;
        *) res='' ;;
      esac
      rec_set spike.4.native "$(verdict_4 "$res")"
      rec_set spike.4.notfound "unknown (the probe's log was not found in the container)"
      case $(verdict_4 "$res") in inconclusive*) check 2.4 fail "$(verdict_4 "$res")" ;; *) check 2.4 ok measured ;; esac
      finish 2.4
    fi
  fi
  dry && return 0
  [ "$PROBE_LOG_OK" = 1 ] || return 0
  probe_log > "$TMP/probe.log"
  style=$(probe_4_dialogstyle < "$TMP/probe.log")
  res=$(probe_4_result < "$TMP/probe.log")
  closed=$(probe_4_closed < "$TMP/probe.log")
  evidence 2.4 "window.dialogStyle as the container's host reads it: ${style:-<no line>}"
  probe_4_acceptors < "$TMP/probe.log" | while IFS= read -r l; do evidence 2.4 "$l"; done
  evidence 2.4 "#4 RESULT: ${res:-<no line>}"
  [ -z "$closed" ] || evidence 2.4 "then closed by the operator: $closed"
  evidence 2.4 "$(grep '#4 for the record' "$TMP/probe.log" | tail -n 1 | sed 's/^[^#]*//')"
  if [ "$style" = custom ]; then
    rec_set spike.4.native 'not run (window.dialogStyle read as custom: see #4 custom)'
    rec_set spike.4.custom "$(verdict_4 "$res") (measured on the laptop)"
  else
    rec_set spike.4.native "$(verdict_4 "$res")"
  fi
  rec_set spike.4.notfound "$(probe_4_notfound < "$TMP/probe.log")"
  [ "$closed" != 'Accepted by the probe' ] || note "2.4: the modal was closed with its own button by hand, so the log reads 'Accepted by the probe': a hand, not a command; the RESULT line stands"
  case $(verdict_4 "$res") in
    inconclusive*) check 2.4 fail "$(verdict_4 "$res")" ;;
    broken*) check 2.4 ok measured; note "#4: a command accepted a native modal, so §8 rule 4 adds no depth (not a release blocker; tell the owner)" ;;
    *) check 2.4 ok measured ;;
  esac
  finish 2.4
}

step_2_5() {
  local control
  hdr 2.5 'Spike 05 #5: can a container run a command on the laptop?'
  act "In the testbed-a window: $PALETTE, 'Drydock Ritual Probe: #5: Try a Local Terminal'. Then open the terminal panel's list of terminals."
  if dry || [ "$PROBE_LOG_OK" = 1 ]; then wait_until "the probe's #5 result" 120 probe_has '#5 container hostname'; fi
  ask Q2.5a "Did a terminal print DRYDOCK-RITUAL-5-CONTROL and then ${CHOST:-<container hostname>}?" 'y n'
  control=$ANSWER
  ask Q2.5b "Is there a second terminal, a local one, that printed DRYDOCK-RITUAL-5-LOCAL and then ${LAPTOP_HOST:-<the laptop hostname>} (this laptop's name)?" 'y n'
  rec_set spike.5 "$(verdict_5 "$control" "$ANSWER")"
  if live && [ "$PROBE_LOG_OK" = 1 ]; then probe_log | probe_5_lines | while IFS= read -r l; do evidence 2.5 "$l"; done; fi
  case $(rec_get spike.5) in inconclusive*) check 2.5 fail "$(rec_get spike.5)" ;; *) check 2.5 ok measured ;; esac
  [ "$(rec_get spike.5)" != cannot ] || note '#5 measured cannot, where the last run measured can: news worth telling the owner'
  act 'Close both terminals (the bin icon on each).'
  finish 2.5
}

REMOTE_SIX='{"drydock.url": "https://other.test", "http.proxy": "http://127.0.0.1:9", "http.proxyStrictSSL": false, "http.systemCertificates": false, "editor.detectIndentation": false, "editor.tabSize": 7}'

machine_settings() { printf '%s' "$VHOME/.vscode-server/data/Machine/settings.json"; }

restore_remote_settings() {
  [ "$REMOTE_SET" = 1 ] || return 0
  if [ "$REMOTE_EXISTED" = 1 ]; then
    printf '%s\n' "$REMOTE_ORIG" | cexec -i -u "$RUSER_V" "$TB_CID" sh -c 'cat > "$1"' sh "$(machine_settings)"
  else
    cexec "$TB_CID" rm -f "$(machine_settings)"
  fi && REMOTE_SET=0
}

q_2_6x() {
  ask_if 'the remote settings file is not plain JSON' Q2.6x "In the testbed-a window: 'Preferences: Open Remote Settings (JSON)', add the six settings above inside its object, save. Done?" 'y n'
}

step_2_6() {
  local since control=n spaces views other=n failed=n new lines src
  hdr 2.6 "Spike 05 #6, remote half: remote settings cannot move drydock.url or the local http.*"
  auto "add \"http.proxy\": \"http://127.0.0.1:9\" to the laptop's USER settings, marked '$MARKER' (nothing listens on port 9)"
  warn 'While it is there, EVERY VS Code window on this laptop sends its traffic to a dead proxy. The script removes it right after the next answer (and on any exit).'
  warn "With Settings Sync on, the line can sync to your other machines while it is there: turn sync off first ('Settings Sync: Turn Off'), or add http.proxy to settingsSync.ignoredSettings."
  if live && jsonc_has "$USER_SETTINGS" http.proxy; then
    control=x
    rec_set spike.6.control "$(verdict_6_control x)"
  else
    if live; then
      jsonc_insert "$USER_SETTINGS" '"http.proxy": "http://127.0.0.1:9"' "$MARKER" || { check 2.6 fail 'could not edit user settings'; return 1; }
      PROXY_SET=1
      since=$(now_local)
    fi
    act "In a LOCAL window: $PALETTE, 'Developer: Reload Window', then 'Drydock: Refresh Repositories'."
    ask Q2.6a "Did the refresh fail with a message starting 'Could not reach Drydock'?" 'y n'
    control=$ANSWER
    auto 'remove that line from user settings now'
    if live; then
      jsonc_remove "$USER_SETTINGS" "$MARKER"
      if grep -qF -- "$MARKER" "$USER_SETTINGS"; then check 2.6 fail 'the proxy line is still in user settings: remove it by hand'; else PROXY_SET=0; fi
      lines=$(drydock_log "$since" | grep 'drydock.refreshRepositories: 0 network' | tail -n 1)
      [ -z "$lines" ] || evidence 2.6 "control: $lines"
    fi
    rec_set spike.6.control "$(verdict_6_control "$control")"
    act "In that LOCAL window: 'Developer: Reload Window' again."
  fi

  auto "write the six settings into the container's remote settings (~/.vscode-server/data/Machine/settings.json), keeping what was there to put back"
  info "$REMOTE_SIX"
  if live; then
    if cexec "$TB_CID" test -f "$(machine_settings)"; then
      REMOTE_EXISTED=1
      REMOTE_ORIG=$(cexec "$TB_CID" cat "$(machine_settings)")
    fi
    src=${REMOTE_ORIG:-'{}'}
    if new=$(printf '%s' "$src" | jq --argjson six "$REMOTE_SIX" '. + $six' 2>/dev/null); then
      REMOTE_SET=1
      printf '%s\n' "$new" | cexec -i -u "$RUSER_V" "$TB_CID" sh -c 'mkdir -p "$(dirname "$1")" && cat > "$1"' sh "$(machine_settings)" ||
        { check 2.6 fail 'could not write the remote settings'; return 1; }
    else
      q_2_6x
      [ "$ANSWER" = y ] || { skip 2.6 'the remote settings were not changed'; return 1; }
      note '2.6: the remote settings were edited by hand (not plain JSON); remove the six lines by hand too'
    fi
    since=$(now_local)
  else
    q_2_6x
  fi
  act "In the testbed-a window: 'Developer: Reload Window', then open README.md (or any file) from the Explorer."
  ask Q2.6b "Does the status bar say 'Spaces: 7'?" 'y n'
  spaces=$ANSWER
  act "Still there: open the Drydock views in the activity bar, then the hub ($HUB)."
  ask Q2.6c "Do the views and the hub list this Drydock's workspaces ($TESTBED among them), with no mention of other.test and no sign-in prompt?" 'y n'
  views=$ANSWER
  act "$PALETTE, 'Preferences: Open Settings (UI)', the Remote tab, search drydock.url."
  ask Q2.6d 'Does VS Code mark drydock.url there as not applying (an application setting, set only in user settings)?' 'y n'
  [ "$ANSWER" = y ] || step_note 2.6 'the Settings editor did not mark drydock.url as not applying in remote settings'
  auto "this window's Drydock log since the reload: nothing names other.test, and no request failed on the proxy or a certificate"
  if live && [ "$LAPTOP_LOG_OK" != 1 ]; then
    evidence 2.6 'no Drydock log file to scan: the answers alone decide'
  elif live; then
    if drydock_log "$since" | grep -q 'other\.test'; then other=y; evidence 2.6 "$(drydock_log "$since" | grep 'other\.test' | tail -n 1)"; fi
    if drydock_log "$since" | grep -q ' 0 network\|CERT_\|ERR_TLS\|proxy'; then failed=y; evidence 2.6 "$(drydock_log "$since" | grep ' 0 network\|CERT_\|ERR_TLS\|proxy' | tail -n 1)"; fi
    evidence 2.6 "log since the reload: other.test $other, network or certificate failure $failed"
  fi
  rec_set spike.6 "$(verdict_6 "$control" "$spaces" "$views" "$other" "$failed")"
  case $(classify_6 "$(rec_get spike.6)") in
    inconclusive) check 2.6 fail "$(rec_get spike.6)" ;;
    blocker) check 2.6 ok measured; note "BLOCKER: Spike 05 #6 is $(rec_get spike.6): application scope does not hold against remote settings (§6.4). Tell the owner." ;;
    tell) check 2.6 ok measured; note "#6: remote settings moved the local http.* ($(rec_get spike.6)): per §12.9 #6 the client must build its own TLS agent. Tell the owner." ;;
    *) check 2.6 ok measured ;;
  esac
  auto 'put the remote settings back as they were'
  if live; then
    restore_remote_settings || check 2.6 fail 'could not restore the remote settings (part 3 deletes the container anyway)'
  fi
  act "In the testbed-a window: 'Developer: Reload Window' once more."
  finish 2.6
}

q_2_7() {
  ask_if 'a configuration file is not plain JSON' Q2.7 "Open each of these files directly (File → Open File… in a LOCAL window; never by attaching), delete \"drydock-ritual.probe\" from its extensions, save:$1. Done?" 'y n'
}

step_2_7() {
  local left
  hdr 2.7 'Remove the probe'
  auto "uninstall it with the container's code-server, and check it is gone there and absent on the laptop"
  auto "remove \"drydock-ritual.probe\" from every Dev Containers configuration file on the laptop that names it, and search again"
  if live; then
    window_code --uninstall-extension drydock-ritual.probe > /dev/null 2>&1 ||
      cexec -u "$RUSER_V" -e "HOME=$VHOME" "$TB_CID" "$CS" --uninstall-extension drydock-ritual.probe > /dev/null 2>&1
    if cexec -u "$RUSER_V" -e "HOME=$VHOME" "$TB_CID" "$CS" --list-extensions 2>/dev/null | grep -q drydock-ritual; then
      check 2.7 fail 'still installed in the container (part 3 deletes the container)'
    else
      check 2.7 ok 'gone from the container'
    fi
    if laptop_probe_found; then check 2.7 fail 'listed on the laptop'; else check 2.7 ok 'not on the laptop'; fi
    if [ -n "$(dc_configs)" ]; then
      [ "$PROBE_VIA" != window ] || rec_set probe.config "yes: $(dc_configs | join_lines ', ')"
      left=$(dc_clean)
      if [ -n "$left" ]; then
        q_2_7 "$left"
      fi
    fi
    if [ -n "$(dc_configs)" ]; then
      check 2.7 fail "a Dev Containers configuration still names the probe: $(dc_configs | join_lines ', ') (do not attach to that image until it is gone)"
    else
      check 2.7 ok 'no configuration names it'
    fi
  else
    q_2_7 ' <files>'
  fi
  act "In the testbed-a window: 'Developer: Reload Window', then close the window."
  finish 2.7
}

# ================================================================================================
# Part 3: cleanup, on every exit
# ================================================================================================

token_used() { [ -n "$(token_field '.last_used_at // empty' 2>/dev/null)" ]; }
token_revoked() { [ -n "$(token_field '.revoked_at // empty' 2>/dev/null)" ]; }

cleanup() {
  local id name
  hdr 3 'Cleanup (runs on every exit, Ctrl-C included)'
  if dry; then
    auto "the token: wait for your Sign Out to revoke it, else revoke it through the session (DELETE /api/tokens/<id>); it never outlives the run"
    act "In a LOCAL window: $PALETTE, 'Drydock: Sign Out' (only when the run reached its end)."
    auto "delete the workspaces this run made, through the API with their full names: $TESTBED$( [ -n "$DIND" ] && [ "$KEEP_DIND" = 0 ] && printf ', %s' "$DIND")"
    auto 'the laptop: no temporary line in user settings, no probe in Dev Containers configuration, the token in no VS Code log; clear the clipboard'
    q_canary Q3.1
    auto 'sign the session out (DELETE /api/auth/session) and remove the temporary directory'
    return 0
  fi
  if [ -n "$TOKEN_ID" ]; then
    if [ "$NORMAL_END" = 1 ]; then
      act "In a LOCAL window: $PALETTE, 'Drydock: Sign Out'."
      wait_until 'the token to be revoked' 120 token_revoked
    fi
    if token_revoked; then
      check 3 ok 'token revoked'
      evidence 3 "token $TOKEN_ID revoked ($( [ "$NORMAL_END" = 1 ] && echo 'by Sign Out' || echo 'already'))"
    elif api DELETE "/api/tokens/$TOKEN_ID" || [ "$API_STATUS" = 404 ]; then
      check 3 ok 'token revoked'
      evidence 3 "token $TOKEN_ID revoked by the script (DELETE /api/tokens)"
    else
      check 3 fail "could not revoke token $TOKEN_ID ($API_STATUS): revoke it in Settings"
    fi
  fi
  for id in $TB_ID $DIND_ID; do
    name=$TESTBED
    [ "$id" = "$DIND_ID" ] && name=$DIND
    if [ "$id" = "$DIND_ID" ] && [ "$KEEP_DIND" = 1 ]; then
      forget_ws "$id"
      note "kept the docker-in-docker workspace $id (--keep-dind)"
      continue
    fi
    if delete_ws "$id" "$name"; then
      forget_ws "$id"
      check 3 ok "deleted $name"
      evidence 3 "deleted workspace $id ($name)"
    else
      check 3 fail "could not delete $name workspace $id ($API_STATUS): delete it in the web UI (the next run also tries)"
    fi
  done
  if [ "$PROXY_SET" = 1 ] || grep -qF -- "$MARKER" "$USER_SETTINGS" 2>/dev/null; then jsonc_remove "$USER_SETTINGS" "$MARKER"; fi
  if grep -qF -- "$MARKER" "$USER_SETTINGS" 2>/dev/null; then
    check 3 fail "user settings still hold the http.proxy line marked '$MARKER': remove it by hand"
  else
    check 3 ok 'user settings'
  fi
  if [ -n "$(dc_configs)" ]; then dc_clean > /dev/null; fi
  if [ -n "$(dc_configs)" ]; then
    check 3 fail "a Dev Containers configuration names the probe: $(dc_configs | join_lines ', ')"
  else
    check 3 ok 'no probe in Dev Containers configuration'
  fi
  if laptop_probe_found; then code --uninstall-extension drydock-ritual.probe > /dev/null 2>&1; check 3 fail 'the probe was on the laptop (uninstalled)'; fi
  if [ -n "$TOKEN" ]; then
    if [ "$NORMAL_END" = 1 ]; then canary 3 Q3.1; else canary 3 ''; fi
  fi
  clip_clear 2>/dev/null
  if [ "$SESSION" = 1 ]; then api DELETE /api/auth/session && SESSION=0; fi
  finish 3
}

on_exit() {
  local rc=$? out
  trap '' INT TERM HUP
  if [ "$HAVE_TTY" = 1 ]; then stty echo < /dev/tty 2> /dev/null; fi
  if [ "$NORMAL_END" != 1 ] && live; then
    note "the run ended early (exit $rc); part 3 ran from the exit trap"
  fi
  cleanup
  TOKEN=''
  if live; then
    # shellcheck disable=SC2086 # SSH_P is empty or "-p <port>"
    [ -z "$SSH_DEST" ] || ssh -o "ControlPath=$TMP/ssh-%C" $SSH_P -O exit -- "$SSH_DEST" > /dev/null 2>&1
    rec_set run.finished "$(now_utc)"
    out="$OUT/vscode-connect-$RUN_ID.txt"
    render_record > "$out"
    printf '\n== The run record: %s\n\n' "$out"
    cat "$out"
    printf '\nNext: paste it under "Laptop ritual runs" in docs/design/spikes/05-vscode-extension-host.md,\n'
    printf 'update the Result of each Spike 05 row it measured, and file each failed part-1 step:\n'
    sed -n 's/^  \(1\.[0-9]\) [a-z0-9 +]* *fail (\(.*\))$/  gh issue create -R krelinga\/drydock -t "ritual: vscode-connect \1" -b "\2"/p' "$out"
  fi
  rm -rf "$TMP"
}

main() {
  rec_set run.id "$RUN_ID"
  rec_set run.started "$(now_utc)"
  if dry; then
    printf 'DRY RUN: the plan for %s over ssh %s. Nothing is touched; every prompt is shown.\n' "$URL" "$SSH"
  else
    printf 'The VS Code connect ritual, scripted. Run %s; the record goes to %s.\n' "$RUN_ID" "$OUT"
    printf 'Ctrl-C at any point runs part 3 (cleanup) and writes the record.\n'
  fi
  trap on_exit EXIT
  trap 'exit 130' INT TERM HUP
  preflight
  step_1_1 || die '1.1 failed: nothing else can run on this .vsix'
  step_1_2 || die '1.2 failed: the extension is not signed in'
  step_1_3 || die '1.3 failed: no testbed workspace to go on with'
  step_1_4
  step_1_5
  step_1_6
  step_1_7
  step_1_8
  step_1_9
  if [ "$NO_PROBE" = 1 ]; then
    auto 'part 2 not run: --no-probe'
    skip_part2 '--no-probe'
  elif step_2_1 && step_2_2; then
    step_2_3
    step_2_4
    step_2_5
    step_2_6
    step_2_7
  fi
  NORMAL_END=1
}

# test/docs sources this file with DRYDOCK_RITUAL_FUNCTIONS_ONLY set, to test
# the helpers above against stand-ins; then nothing runs.
if [ -z "${DRYDOCK_RITUAL_FUNCTIONS_ONLY:-}" ]; then main; fi
