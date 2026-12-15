#!/usr/bin/env bash
# Spike 11, items 2-10 of the plan in
# docs/design/per-workspace-claude/per-workspace-claude-design.md: what the
# per-workspace mode rests on, measured in real containers, each with its own
# Claude Code configuration on a scratch Docker volume.
#
#   ./run.sh offline [--dry-run]       no account: Docker only (an agent can run it)
#   ./run.sh [owner] [--dry-run] [--soak-min N] [--update-wait-min N]
#                                      the owner's run: two sign-ins, then mostly yes/no
#   ./run.sh sweep                     remove whatever an interrupted run left
#
# The owner's run signs in twice, by the owner, in this terminal: the harness
# starts plain interactive `claude` in a tmux session in the container and
# attaches this terminal to it, as Sign in would. Everything else is
# scripted, and a person is asked only what a person must see, as a yes/no or
# a short choice; every answer goes into the run record verbatim.
#
# What it never does: read, print or copy a credential. Of .credentials.json
# it reads the file's mtime and two timestamps (expiresAt,
# refreshTokenExpiresAt), inside the container; of `auth status --json`,
# loggedIn, authMethod and whether orgId is there. It never captures the
# sign-in pane. It never runs `claude auth logout`, and it never touches a
# volume or container that is not its own: every name is
# ddspike11-<run>-<part> and every one carries the label dd-spike-11=1.
# Cleanup runs on every exit, Ctrl-C included, and removes this run's
# containers and volumes (with the logins in them, and no logout: decision 2).
# Single-quoted $ is deliberate throughout: text run by a container's sh, or by eval.
# shellcheck disable=SC2016
set -u

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../../../.." && pwd)
# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$HERE/lib.sh"

LABEL=dd-spike-11
IMAGE=dd-spike-11
FOLDER=/workspaces/ddspike11      # the workspace folder, the same path in every container
CFG_IN=/home/vscode/.claude       # CLAUDE_CONFIG_DIR in every container: one volume each
WSTATE=/tmp/drydock-session       # the wrapper's state, version and log (DRYDOCK_SESSION_DIR)
STANDIN=/usr/local/ddspike11/standin-claude
DEBUG_IN=/workspaces/.dds11-debug # the wrapper stand-in's --debug-file directory
PATH_IN=/usr/local/drydock/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin

MODE=owner DRY=0 SOAK_MIN=60 SOAK_EVERY=300 UPDATE_WAIT_MIN=10 EXPIRY_MIN=10
OUT="$HOME/drydock-spike11"
SWEEP_RUN='' SWEEP_ALL=0

usage() {
  cat <<'EOF'
Usage: run.sh [owner|offline|sweep] [options]

  owner                 (default) the owner's run: two sign-ins, then the checks
  offline               the checks that need no account (Docker only)
  sweep --run ID        remove run ID's containers and volumes (ID: the record's "Run" line)
  sweep                 remove every run's, refused while any run's container is running
  sweep --all-running   remove every run's, running ones included
  --dry-run             print the plan, every prompt included; touch nothing
  --soak-min N          item 3's soak, minutes (default 60; 0 skips item 3)
  --update-wait-min N   item 7: how long to wait for an auto-update (default 10)
  --out DIR             where run records go (default ~/drydock-spike11)
EOF
}

is_uint() { case $1 in ''|0?*|*[!0123456789]*) return 1 ;; esac; [ "${#1}" -le 6 ]; }
# value FLAG ARGC VALUE: a flag that takes a value has one.
value() {
  if [ "$2" -lt 2 ] || [ -z "$3" ]; then echo "run.sh: $1 needs a value" >&2; usage >&2; exit 2; fi
}
while [ $# -gt 0 ]; do
  case $1 in
    owner|offline|sweep) MODE=$1; shift ;;
    --dry-run) DRY=1; shift ;;
    --soak-min) value "$1" $# "${2:-}"; SOAK_MIN=$2; shift 2 ;;
    --update-wait-min) value "$1" $# "${2:-}"; UPDATE_WAIT_MIN=$2; shift 2 ;;
    --out) value "$1" $# "${2:-}"; OUT=$2; shift 2 ;;
    --run) value "$1" $# "${2:-}"; SWEEP_RUN=$2; shift 2 ;;
    --all-running) SWEEP_ALL=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "run.sh: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done
if [ "$MODE" != sweep ] && { [ -n "$SWEEP_RUN" ] || [ "$SWEEP_ALL" = 1 ]; }; then
  echo 'run.sh: --run and --all-running are for sweep only' >&2; exit 2
fi
case $SWEEP_RUN in
  ''|[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]T[0-9][0-9][0-9][0-9][0-9][0-9]Z) ;;
  *) echo "run.sh: --run takes a run id like 20261214T193835Z, not $SWEEP_RUN" >&2; exit 2 ;;
esac
is_uint "$SOAK_MIN" || { echo 'run.sh: --soak-min takes a whole number of minutes' >&2; exit 2; }
is_uint "$UPDATE_WAIT_MIN" || { echo 'run.sh: --update-wait-min takes a whole number of minutes' >&2; exit 2; }

dry() { [ "$DRY" = 1 ]; }
live() { [ "$DRY" != 1 ]; }

# ---- state ------------------------------------------------------------------------

umask 077
TMP=$(mktemp -d /tmp/dds11.XXXXXX) || exit 1
trap 'rm -rf "$TMP"' EXIT
RUN_ID=$(date -u +%Y%m%dT%H%M%SZ)
SHORT=$(date -u +%m%d%H%M%S)
if dry; then RUN_ID='<run-id>' SHORT='<run>'; fi
P="ddspike11-$SHORT"
if dry || [ "$MODE" = sweep ]; then S11_STATE="$TMP/state"; else S11_STATE="$OUT/runs/$RUN_ID-$MODE"; fi
mkdir -p "$S11_STATE" || exit 1
# The record is rewritten on every write (lib.sh's s11_flush): a Ctrl-C, or
# even a SIGKILL, leaves everything recorded so far.
if live && [ "$MODE" != sweep ]; then S11_RECORD="$S11_STATE/record.txt" S11_MODE=$MODE; fi
HAVE_TTY=0
if live && (: < /dev/tty) 2>/dev/null; then HAVE_TTY=1; fi
CANARY="DDS11CANARY$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')"
QUOTED="it's a value"
MARK1="QUOKKA$(od -An -N2 -tu2 /dev/urandom | tr -d ' ')"
MARK2="WOMBAT$(od -An -N2 -tu2 /dev/urandom | tr -d ' ')"
if dry; then CANARY='DDS11CANARY<random>' MARK1='QUOKKA<n>' MARK2='WOMBAT<n>'; fi
A="$P-a" B="$P-b" BROKER="$P-broker"
NAME_A="$P-a" NAME_B="$P-b"
UUID_A='' UUID_B='' NORMAL_END=0 ANSWER=''

# ---- output and prompts -------------------------------------------------------------

hdr() { printf '\n== %s  %s\n' "$1" "$2"; }
auto() { printf '   auto: %s\n' "$*"; }
act() { printf '   DO:   %s\n' "$*"; }
info() { printf '         %s\n' "$*"; }
warn() { printf '   !!    %s\n' "$*"; }
die() { warn "$*"; note "stopped: $*"; exit 1; }
# result ID TEXT: a row's value, also shown.
result() { rec_set "r.$1" "$2"; live && printf '   => %s %s\n' "$1" "$2"; return 0; }

# ask QID QUESTION KEYS [OPTION…]: KEYS is "y n" or the keys of the OPTIONs,
# each written "<key>  <what it means>". The answer, verbatim, is recorded.
ask() {
  local qid=$1 q=$2 keys=$3 a o label=''
  shift 3
  printf '\a   ? [%s] %s (%s)\n' "$qid" "$q" "$(printf '%s' "$keys" | sed 's# #/#g')"
  for o in "$@"; do info "$o"; done
  if dry; then ANSWER=${keys%% *}; return 0; fi
  while :; do
    printf '     answer: '
    IFS= read -r a < /dev/tty || die 'no terminal to read an answer from'
    a=$(typed "$a" | tr '[:upper:]' '[:lower:]' | tr -d ' ')
    case $a in yes) a=y ;; no) a=n ;; esac
    case " $keys " in *" $a "*) [ -n "$a" ] && break ;; esac
  done
  for o in "$@"; do
    case $o in "$a  "*) label=${o#"$a  "} ;; esac
  done
  ANSWER=$a
  answer "$qid" "$q" "$a${label:+ ($label)}"
}

# ask_text QID QUESTION: a short free-text answer, recorded verbatim (less
# any escape sequence the terminal answered into it).
ask_text() {
  local qid=$1 q=$2 a
  printf '\a   ? [%s] %s (a line of text; Enter alone for "none")\n' "$qid" "$q"
  if dry; then ANSWER='none'; return 0; fi
  printf '     answer: '
  IFS= read -r a < /dev/tty || die 'no terminal to read an answer from'
  a=$(typed "$a")
  ANSWER=${a:-none}
  answer "$qid" "$q" "$ANSWER"
}

# ask_text_if COND QID QUESTION: asked only when COND; the plan says when.
ask_text_if() {
  if dry; then printf '   (asked only if %s)\n' "$1"; fi
  shift
  ask_text "$@"
}

# pause_for DESC: until the person presses Enter.
pause_for() {
  printf '\a   wait: %s (Enter when done)\n' "$1"
  dry && return 0
  IFS= read -r _ < /dev/tty || die 'no terminal'
}

# wait_until DESC SECONDS CMD…: CMD every 5 s until it succeeds; Enter gives up.
wait_until() {
  local desc=$1 limit=$2 start
  shift 2
  printf '   wait: %s (up to %s min; Enter gives up)\n' "$desc" $(((limit + 59) / 60))
  dry && return 0
  start=$(date +%s)
  while :; do
    if "$@"; then info "done ($(($(date +%s) - start)) s)"; return 0; fi
    if [ $(($(date +%s) - start)) -ge "$limit" ]; then info 'timed out'; return 1; fi
    if [ "$HAVE_TTY" = 1 ]; then
      if IFS= read -r -t 5 _ < /dev/tty; then info 'given up'; return 1; fi
    else
      sleep 5
    fi
  done
}

# ---- docker -------------------------------------------------------------------------

# Every name this run creates passes ours_name; every one carries the label.
mkvol() {
  ours_name "$1" || die "refusing to create a volume named $1"
  docker volume create --label "$LABEL=1" --label "$LABEL.run=$RUN_ID" "$1" > /dev/null || die "docker volume create $1 failed"
}
# mkctr NAME CFG-VOLUME WS-VOLUME: a workspace container. The per-workspace
# mode's environment: CLAUDE_CONFIG_DIR on its own volume, the broker socket,
# and neither DISABLE_AUTOUPDATER nor CLAUDE_ENV_FILE.
mkctr() {
  ours_name "$1" || die "refusing to create a container named $1"
  docker run -d --init --name "$1" --hostname "${1#ddspike11-}" \
    --label "$LABEL=1" --label "$LABEL.run=$RUN_ID" \
    -v "$2:$CFG_IN" -v "$3:/workspaces" -v "$P-broker:/run/drydock" \
    -e HOME=/home/vscode -e CLAUDE_CONFIG_DIR="$CFG_IN" -e DRYDOCK_BROKER_SOCK=/run/drydock/broker.sock \
    -e PATH="$PATH_IN" -e TERM=xterm-256color -e LANG=C.UTF-8 -e DDS11_DEBUG_DIR="$DEBUG_IN" \
    "$IMAGE" sleep infinity > /dev/null || die "docker run $1 failed"
}
mkbroker() {
  docker run -d --init --name "$BROKER" --label "$LABEL=1" --label "$LABEL.run=$RUN_ID" \
    -v "$P-broker:/run/drydock" -u vscode -e DDSPIKE11_CANARY="$CANARY" -e DDSPIKE11_QUOTED="$QUOTED" \
    "$IMAGE" socat UNIX-LISTEN:/run/drydock/broker.sock,fork,unlink-early,mode=0666 EXEC:/usr/local/ddspike11/broker-standin \
    > /dev/null || die 'the broker stand-in did not start'
}
running() { [ "$(docker inspect -f '{{.State.Running}}' "$1" 2>/dev/null)" = true ]; }
dx() { local c=$1; shift; docker exec -u vscode -w "$FOLDER" "$c" "$@"; }
dxh() { local c=$1; shift; docker exec -u vscode -w /home/vscode "$c" "$@"; }
dxi() { local c=$1; shift; docker exec -i -u vscode -w "$FOLDER" "$c" "$@"; }
tm() { local c=$1; shift; dx "$c" tmux "$@"; }

build_image() {
  local ctx=$TMP/ctx
  auto "build the stand-in image $IMAGE: Debian 12, tmux, and the Feature's own install.sh (feature/src/drydock, as root, _REMOTE_USER=vscode), so claude is installed as the Feature installs it; plus this harness's drydock-session, standin-claude and broker-standin"
  live || return 0
  mkdir -p "$ctx/feature" "$ctx/harness" || die 'no build context'
  cp -R "$REPO/feature/src/drydock/." "$ctx/feature/" || die 'cannot copy the Feature'
  cp "$HERE/drydock-session" "$HERE/standin-claude" "$HERE/broker-standin" "$ctx/harness/" || die 'cannot copy the harness scripts'
  cp "$HERE/Dockerfile" "$ctx/Dockerfile"
  docker build -q -t "$IMAGE" "$ctx" > "$TMP/build.log" 2>&1 || { tail -n 20 "$TMP/build.log"; die 'docker build failed'; }
  rec_set ver.claude "$(docker run --rm --label "$LABEL.run=$RUN_ID" "$IMAGE" sh -c 'claude --version; readlink -f "$(command -v claude)"' 2>&1 | tr '\n' ' ')"
  rec_set ver.tmux "$(docker run --rm --label "$LABEL.run=$RUN_ID" "$IMAGE" tmux -V 2>&1)"
  rec_set ver.docker "$(docker version -f '{{.Server.Version}}' 2>&1)"
}

# init_ws C: the workspace folder, a git repo with one commit and a local
# bare "origin" (item 9's push guard), on the container's workspace volume.
init_ws() {
  dxh "$1" sh -c 'set -e
    mkdir -p /workspaces/ddspike11 '"$DEBUG_IN"'
    cd /workspaces/ddspike11
    [ -d .git ] && exit 0
    git init -q -b main
    git config user.email ddspike11@example.invalid
    git config user.name ddspike11
    echo "Spike 11 scratch workspace" > README
    git add README && git commit -qm init
    git init -q --bare /workspaces/origin.git
    git remote add origin /workspaces/origin.git' || die "could not make the workspace folder in $1"
}

# ---- sessions -------------------------------------------------------------------------

new_uuid() { dxh "$1" cat /proc/sys/kernel/random/uuid; }
# session_start C UUID NAME [ENV…]: New session / Restart session, by argv as
# the design has it: tmux new-session … -- drydock-session <uuid> <name>.
# ENV (offline only) goes in front through env(1), still with no shell.
session_start() {
  local c=$1 u=$2 n=$3
  shift 3
  if [ $# -gt 0 ]; then
    tm "$c" new-session -d -s drydock -x 200 -y 50 -c "$FOLDER" -- env "$@" drydock-session "$u" "$n"
  else
    tm "$c" new-session -d -s drydock -x 200 -y 50 -c "$FOLDER" -- drydock-session "$u" "$n"
  fi
}
has_session() { tm "$1" has-session -t "${2:-drydock}" 2> /dev/null; }
no_session() { ! has_session "$@"; }
wrapper_pid() { tm "$1" display -p -t drydock '#{pane_pid}' 2> /dev/null; }
claude_pid() { local w; w=$(wrapper_pid "$1") && [ -n "$w" ] && dx "$1" ps -o pid= --ppid "$w" | tr -d ' ' | head -n 1; }
wstate() { dx "$1" cat "$WSTATE/state" 2> /dev/null; }
wlog() { dx "$1" cat "$WSTATE/log" 2> /dev/null; }
# pane C [SESSION]: the screen and scrollback, e-mail addresses and the
# account's names scrubbed (lib.sh's scrub), since any of it can reach the record.
pane() { tm "$1" capture-pane -p -J -S -300 -t "${2:-drydock}" 2> /dev/null | scrub; }
# registry C PID: that process's live-session row ($CLAUDE_CONFIG_DIR/sessions/<pid>.json).
registry() { dx "$1" sh -c 'cat "$CLAUDE_CONFIG_DIR/sessions/$1.json" 2>/dev/null' sh "$2"; }
reg_field() { registry "$1" "$2" | jq -r "$3 // empty" 2> /dev/null; }
# rc_up C [SINCE-MS]: the running claude holds Remote Control (its row names a
# bridge session). SINCE-MS: the row was written by a process started since
# then. A restarted container reuses pids, and a SIGKILLed process leaves its
# row, so a stale row can carry the running claude's pid.
rc_up() {
  local p
  p=$(claude_pid "$1") && [ -n "$p" ] || return 1
  registry "$1" "$p" | jq -e --argjson t "${2:-0}" '(.bridgeSessionId // "") != "" and ((.startedAt // $t) >= $t)' > /dev/null 2>&1
}
now_ms() { echo $(($(date +%s) * 1000)); }
# end_session C: End session. SIGTERM to the wrapper (the pane process),
# which forwards it to claude; then the tmux session is killed if it stayed.
end_session() {
  local c=$1 w
  w=$(wrapper_pid "$c")
  [ -n "$w" ] && dx "$c" kill -TERM "$w" 2> /dev/null
  for _ in $(seq 1 30); do no_session "$c" && return 0; sleep 1; done
  warn "the session in $c did not end within 30 s of SIGTERM; killing it"
  tm "$c" kill-session -t drydock 2> /dev/null
  return 1
}
typeline() { tm "$1" send-keys -t "${3:-drydock}" -l "$2"; sleep 1; tm "$1" send-keys -t "${3:-drydock}" Enter; }
tx_file() { dx "$1" sh -c 'ls "$CLAUDE_CONFIG_DIR"/projects/*/"$1".jsonl 2>/dev/null | head -n 1' sh "$2"; }
tx_lines() { local f; f=$(tx_file "$1" "$2"); if [ -n "$f" ]; then dx "$1" wc -l < /dev/null "$f" | awk '{ print $1 }'; else echo 0; fi; }
tx_uuids() { local f; f=$(tx_file "$1" "$2"); [ -n "$f" ] && dx "$1" jq -r '.uuid // empty' "$f" 2> /dev/null; }
# said C SID FROM MARKER: an assistant record after line FROM names MARKER.
said() {
  local f
  f=$(tx_file "$1" "$2") && [ -n "$f" ] || return 1
  dx "$1" sh -c 'tail -n +"$(($2 + 1))" "$1"' sh "$f" "$3" |
    jq -r 'select(.type == "assistant") | .message.content[]? | select(.type == "text") | .text' 2> /dev/null |
    grep -qF -- "$4"
}
# asked C SID TEXT MARKER SECONDS: type TEXT; the answer names MARKER, read
# from the transcript (an answer written after the question), never the screen.
asked() {
  local c=$1 sid=$2 text=$3 marker=$4 secs=$5 from
  from=$(tx_lines "$c" "$sid")
  typeline "$c" "$text"
  wait_until "the answer $marker in $c's transcript" "$secs" said "$c" "$sid" "$from" "$marker"
}
# current_sid C: the local session id the running claude has now (it moves on /clear).
current_sid() { local p; p=$(claude_pid "$1") && [ -n "$p" ] && reg_field "$1" "$p" .sessionId; }
bridge_id() { local p; p=$(claude_pid "$1") && [ -n "$p" ] && reg_field "$1" "$p" .bridgeSessionId; }
# debug_lines C ERE: matching lines of every claude debug log of this run in C.
debug_lines() { dx "$1" sh -c 'cat "$1"/*.log 2>/dev/null' sh "$DEBUG_IN" | grep -aE -- "$2"; }

# ---- credentials: metadata only --------------------------------------------------------

# auth_json C: `claude auth status --json`, for auth_summary and gate_open only.
auth_json() { dx "$1" timeout 60 claude auth status --json < /dev/null 2> /dev/null; }
# cred_meta C: "<mtime> <expiresAt> <refreshTokenExpiresAt>", or "absent".
# Timestamps only; no token value leaves the container.
cred_meta() {
  dx "$1" sh -c 'f="$CLAUDE_CONFIG_DIR/.credentials.json"; [ -f "$f" ] || { echo absent; exit 0; }
    printf "%s %s\n" "$(stat -c %Y "$f")" "$(jq -r ".claudeAiOauth | \"\(.expiresAt // 0) \(.refreshTokenExpiresAt // 0)\"" "$f" 2>/dev/null)"'
}
is_ms() { case ${1:-} in ''|0?*|*[!0123456789]*) return 1 ;; esac; [ "${#1}" -le 15 ]; }
ms_utc() { if is_ms "${1:-}" && [ "$1" != 0 ]; then date -u -d "@$(($1 / 1000))" +%H:%M:%SZ; else echo none; fi; }
# config_keys C: what a first run left in .claude.json, as booleans.
config_keys() {
  dx "$1" jq -c --arg d "$FOLDER" '{hasCompletedOnboarding: (.hasCompletedOnboarding // false), theme: has("theme"),
    trust: (.projects[$d].hasTrustDialogAccepted // false), remoteDialogSeen: (.remoteDialogSeen // false),
    oauthAccount: has("oauthAccount")}' "$CFG_IN/.claude.json" 2> /dev/null || echo 'no .claude.json'
}

# ---- cleanup ----------------------------------------------------------------------------

# cleanup_run [RUN|all]: a run's containers and volumes: this run's, run
# RUN's, or (all) every run's. Only a sweep the person asked for passes
# anything; a run removes its own and nothing else.
cleanup_run() {
  local filt="label=$LABEL.run=${1:-$RUN_ID}" c v left='' bad=''
  [ "${1:-}" = all ] && filt="label=$LABEL=1"
  for c in $(docker ps -q --filter "$filt" 2> /dev/null); do
    # End session first, so a Remote Control session archives cleanly.
    docker exec -u vscode "$c" sh -c 'p=$(tmux display -p -t drydock "#{pane_pid}" 2>/dev/null) && kill -TERM "$p"' > /dev/null 2>&1
  done
  sleep 3
  for c in $(docker ps -aq --filter "$filt" 2> /dev/null); do
    if ours_name "$(docker inspect -f '{{.Name}}' "$c" | sed 's#^/##')"; then
      docker rm -f "$c" > /dev/null 2>&1 || bad="$bad $c"
    else
      bad="$bad $c(not ours by name: left alone)"
    fi
  done
  for v in $(docker volume ls -q --filter "$filt" 2> /dev/null); do
    if ours_name "$v"; then docker volume rm "$v" > /dev/null 2>&1 || bad="$bad $v"; else bad="$bad $v(not ours by name: left alone)"; fi
  done
  left="$(docker ps -aq --filter "$filt" 2> /dev/null | tr '\n' ' ')$(docker volume ls -q --filter "$filt" 2> /dev/null | tr '\n' ' ')"
  if [ -z "${left// }" ] && [ -z "$bad" ]; then echo 'removed every container and volume'; else echo "LEFT:$bad ${left}"; fi
}

review_warning() {
  printf '\n!! Read the record before pasting it into the repository. Pane text in it has e-mail\n'
  printf '!! addresses and the account'"'"'s e-mail and organization name scrubbed, but a screen can\n'
  printf '!! show other things that name you (a display name, a session title from your account).\n'
}

# other_runs_running:"<run id> (<names>)" per other run with a running
# container; nothing when there is none.
other_runs_running() {
  docker ps --filter "label=$LABEL=1" --format '{{.Label "dd-spike-11.run"}} {{.Names}}' 2> /dev/null |
    awk -v me="$RUN_ID" '$1 != me { if ($1 == "") $1 = "(no run label)"; n[$1] = n[$1] (n[$1] ? "," : "") $2 }
      END { for (r in n) printf "%s (%s) ", r, n[r] }'
}

on_exit() {
  local rc=$? c
  trap '' INT TERM HUP
  if live && [ "$MODE" != sweep ]; then
    [ "$NORMAL_END" = 1 ] || note "the run ended early (exit $rc); cleanup ran from the exit trap"
    hdr C 'Cleanup'
    auto "End every session of this run (SIGTERM to the wrapper), then remove its containers and volumes (labelled $LABEL.run=$RUN_ID; with the logins in them, and no logout)"
    c=$(cleanup_run)
    rec_set cleanup "$c"
    info "$c"
    rec_set run.finished "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    render_record "$MODE" > "$S11_STATE/record.txt"
    printf '\nThe run record (%s):\n\n' "$S11_STATE/record.txt"
    cat "$S11_STATE/record.txt"
    review_warning
  fi
  rm -rf "$TMP"
  exit "$rc"
}

# ================================================================================================
# Shared setup
# ================================================================================================

preflight() {
  local t
  hdr 0 'Before anything'
  auto 'tools here: docker (a daemon that answers), jq, od; and this checkout'"'"'s commit'
  if live; then
    for t in docker jq od; do command -v "$t" > /dev/null 2>&1 || die "$t is not on PATH"; done
    docker info > /dev/null 2>&1 || die 'docker does not answer'
    rec_set run.id "$RUN_ID"
    rec_set run.started "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    rec_set run.commit "$(git -C "$REPO" rev-parse --short HEAD 2> /dev/null || echo unknown)$(git -C "$REPO" diff --quiet HEAD -- "$HERE" 2> /dev/null || echo ' (harness modified)')"
  fi
  auto "another run's containers (labelled $LABEL=1) running: refuse, naming the run (this run removes only its own; ./run.sh sweep --run <id> removes another's)"
  if live; then
    t=$(other_runs_running)
    [ -z "$t" ] || die "another run is running ($t): let it finish, or ./run.sh sweep --run <id>"
    t=$(docker ps -aq --filter "label=$LABEL=1" 2> /dev/null | wc -l)
    [ "$t" = 0 ] || note "$t stopped container(s) of an earlier run left alone (./run.sh sweep removes them)"
  fi
  build_image
  auto "volumes, all labelled $LABEL=1: $P-broker (the broker stand-in's socket directory) and one config and one workspace volume per container"
  auto "the broker stand-in $BROKER: socat on /run/drydock/broker.sock answering GET-SECRETS with DDSPIKE11_CANARY (random for the run) and DDSPIKE11_QUOTED (\"$QUOTED\")"
  if live; then
    mkvol "$P-broker"
    mkbroker
  fi
}

# ws_up C: a workspace container on volumes <C>-cfg and <C>-ws, with its folder.
ws_up() {
  local c=$1
  auto "workspace container $c: config volume $c-cfg at $CFG_IN, workspace volume $c-ws at /workspaces ($FOLDER a git repo with one commit, origin a local bare repo), the broker volume at /run/drydock; DISABLE_AUTOUPDATER and CLAUDE_ENV_FILE unset"
  live || return 0
  mkvol "$c-cfg"
  mkvol "$c-ws"
  mkctr "$c" "$c-cfg" "$c-ws"
  init_ws "$c"
}
# rebuild C: what a rebuild keeping the volumes does: the container goes,
# a new one comes up from the same image on the same volumes.
rebuild() {
  ours_name "$1" || die "refusing to remove a container named $1"
  docker rm -f "$1" > /dev/null && mkctr "$1" "$1-cfg" "$1-ws"
}

# ================================================================================================
# Offline: no account
# ================================================================================================

off_tmux() {
  local o=$1 p cmd ctl
  hdr 5.1 'tmux new-session -- <argv> (design: New session step 2)'
  auto "in $o: tmux new-session -- printf '%s|' 'a b' '\$HOME' ';echo INJECTED' (remain-on-exit), and -- sleep 300 (the pane process's argv)"
  auto "the control: the same as one string, which tmux hands to sh -c"
  live || return 0
  tm "$o" -f /dev/null new-session -d -s keep \; set -g remain-on-exit on > /dev/null 2>&1
  tm "$o" new-session -d -s argv -- printf '%s|' 'a b' '$HOME' ';echo INJECTED'
  tm "$o" new-session -d -s argvpid -- sleep 300
  tm "$o" new-session -d -s argvctl -- "printf '%s|\\n' 'a b' \$HOME; echo INJECTED"
  sleep 2
  p=$(pane "$o" argv | grep -v '^Pane is dead' | grep -v '^$')
  cmd=$(dx "$o" sh -c 'tr "\0" " " < /proc/$1/cmdline' sh "$(tm "$o" display -p -t argvpid '#{pane_pid}')" | sed 's/ $//')
  ctl=$(pane "$o" argvctl | grep -v '^Pane is dead' | grep -v '^$')
  result 5.1 "$(tmux_argv_verdict "$p" "$cmd") ($(rec_get ver.tmux))"
  if printf '%s\n' "$ctl" | grep -qxF '/home/vscode|' && printf '%s\n' "$ctl" | grep -qx 'INJECTED'; then
    result 5.2 "re-parsed, as expected: \$HOME expanded and '; echo INJECTED' ran as a second command (pane: $(printf '%s' "$ctl" | tr '\n' ' '))"
  else
    result 5.2 "UNEXPECTED (the control did not show a shell): $(printf '%s' "$ctl" | tr '\n' ' ')"
  fi
  tm "$o" kill-server 2> /dev/null
}

# auth_state O NAME CREDENTIALS-JSON ACCOUNT(y|n|noorg): auth status on a throwaway
# config (noorg: an oauthAccount without organizationUuid, Spike 02's case)
# config in /tmp of O, with fake tokens (Spike 01's matrix, plus refresh expiry).
auth_state() {
  local o=$1 st=$2 cred=$3 acct=$4 out
  out=$(docker exec -i -u vscode -e CLAUDE_CONFIG_DIR="/tmp/auth-$st" "$o" sh -c '
    d=$CLAUDE_CONFIG_DIR; rm -rf "$d"; mkdir -p "$d"; chmod 700 "$d"; c=$(cat)
    [ -n "$c" ] && printf "%s\n" "$c" > "$d/.credentials.json"
    case $1 in
    y) printf "%s\n" "{\"oauthAccount\":{\"accountUuid\":\"00000000-0000-4000-8000-00000000000a\",\"emailAddress\":\"ddspike11@example.invalid\",\"organizationUuid\":\"00000000-0000-4000-8000-0000000000f0\",\"organizationName\":\"ddspike11\"}}" > "$d/.claude.json" ;;
    noorg) printf "%s\n" "{\"oauthAccount\":{\"accountUuid\":\"00000000-0000-4000-8000-00000000000a\",\"emailAddress\":\"ddspike11@example.invalid\"}}" > "$d/.claude.json" ;;
    esac
    timeout 60 claude auth status --json < /dev/null 2>/dev/null' sh "$acct" <<< "$cred")
  printf '%s' "$out" | auth_summary
}
off_auth() {
  local o=$1 now fut past
  hdr 4.1 'auth status --json on synthetic credentials (fake tokens; the gate is loggedIn and orgId)'
  auto 'in a throwaway config each: no file; blanked (Spike 00'"'"'s tombstone); valid; access token expired; refreshTokenExpiresAt passed (access token valid); valid with no oauthAccount; valid with an oauthAccount lacking organizationUuid (Spike 02)'
  live || return 0
  now=$(date +%s)
  fut=$(((now + 8 * 3600) * 1000))
  past=$(((now - 3600) * 1000))
  local lfut=$(((now + 30 * 86400) * 1000)) lpast=$(((now - 86400) * 1000))
  tok() { printf '{"claudeAiOauth":{"accessToken":"%s","refreshToken":"%s","expiresAt":%s,"refreshTokenExpiresAt":%s,"scopes":["user:inference","user:profile"],"subscriptionType":"max"}}' "$1" "$2" "$3" "$4"; }
  result 4.1 "$(auth_state "$o" absent '' y)"
  result 4.2 "$(auth_state "$o" blanked "$(tok '' '' 0 0)" y)"
  result 4.3 "$(auth_state "$o" valid "$(tok sk-ant-oat01-DDS11-FAKE sk-ant-ort01-DDS11-FAKE "$fut" "$lfut")" y)"
  result 4.4 "$(auth_state "$o" expired "$(tok sk-ant-oat01-DDS11-FAKE sk-ant-ort01-DDS11-FAKE "$past" "$lfut")" y)"
  result 4.5 "$(auth_state "$o" loginexpired "$(tok sk-ant-oat01-DDS11-FAKE sk-ant-ort01-DDS11-FAKE "$fut" "$lpast")" y)"
  result 4.6 "$(auth_state "$o" noaccount "$(tok sk-ant-oat01-DDS11-FAKE sk-ant-ort01-DDS11-FAKE "$fut" "$lfut")" n)"
  result 4.15 "$(auth_state "$o" noorg "$(tok sk-ant-oat01-DDS11-FAKE sk-ant-ort01-DDS11-FAKE "$fut" "$lfut")" noorg)"
}

standin_env() { printf '%s\n' DDS11_CLAUDE="$STANDIN" "$@"; }
off_wrapper() {
  local o=$1 u l e2 starts
  hdr 6.17 'The wrapper (stand-in) around a stand-in claude: choice, secrets, End'
  auto "in $o: New session with standin-claude (DDS11_STANDIN_TRANSCRIPT=1: its first run writes <uuid>.jsonl as a first turn would; plan: crash after 3 s, then run 60 s)"
  auto 'read: run 1'"'"'s argv (--session-id), run 2'"'"'s (--resume after the 2 s backoff), run 2'"'"'s environment (the two secrets, CLAUDE_ENV_FILE unset); then End session: SIGTERM reaches the stand-in'
  if live; then
    u=$(new_uuid "$o")
    # shellcheck disable=SC2046 # one env(1) argument per line, none with a space
    session_start "$o" "$u" "$P-o" $(standin_env DDS11_STANDIN_TRANSCRIPT=1 DDS11_STANDIN_PLAN=3:1,60:0)
    wait_until 'the stand-in'"'"'s second run' 30 dx "$o" test -f /tmp/standin-claude/env.2
    rm -rf "$TMP/standin"
    docker cp "$o:/tmp/standin-claude" "$TMP/standin" > /dev/null 2>&1
    starts=$(standin_starts "$TMP/standin" | tr '\n' ' ')
    if [ "$starts" = '1:new 2:resume ' ]; then
      result 6.18 "as designed: run 1 --session-id <uuid>, crash, run 2 --resume <uuid> (argv 2: $(dx "$o" cat /tmp/standin-claude/argv.2 | tr '\n' ' '))"
    else
      result 6.18 "NOT as designed: runs $starts"
    fi
    e2=$(dx "$o" cat /tmp/standin-claude/env.2)
    if printf '%s\n' "$e2" | grep -qx "DDSPIKE11_CANARY=$CANARY" && ! printf '%s\n' "$e2" | grep -qx CLAUDE_ENV_FILE; then
      result 8.1 "yes: DDSPIKE11_CANARY reached claude's environment through the wrapper's fetch; CLAUDE_ENV_FILE is not set"
    else
      result 8.1 "NO: $(printf '%s\n' "$e2" | grep -E '^(DDSPIKE11_|CLAUDE_ENV_FILE)' | tr '\n' ' ')"
    fi
    if printf '%s\n' "$e2" | grep -qxF "DDSPIKE11_QUOTED=$QUOTED"; then
      result 8.2 "exact: \"$QUOTED\""
    else
      result 8.2 "NOT exact: $(printf '%s\n' "$e2" | grep '^DDSPIKE11_QUOTED' )"
    fi
    end_session "$o"
    if dx "$o" test -f /tmp/standin-claude/term.2 && [ "$(wstate "$o")" = ended ]; then
      result 6.17 "yes: the stand-in recorded SIGTERM and exited 0; the wrapper ended (state ended), and the tmux session with it"
    else
      result 6.17 "NO: state $(wstate "$o"); $(wlog "$o" | tail -n 3 | tr '\n' ' ')"
    fi
    evidence 6.17 "$(wlog "$o" | tr '\n' '|')"
    dx "$o" rm -rf /tmp/standin-claude "$WSTATE" "$CFG_IN/projects/standin"
  fi

  hdr 6.15 'The crash budget at the design'"'"'s scale: a claude that crashes after 80 s'
  auto 'New session with standin-claude crashing after 80 s with status 1 (the design'"'"'s case: a window of crashes never fits, consecutive ones do); the design'"'"'s numbers: backoff 2 s doubling to 60 s, reset after 10 min, park on the fifth'
  if live; then
    u=$(new_uuid "$o")
    # shellcheck disable=SC2046
    session_start "$o" "$u" "$P-o" $(standin_env DDS11_STANDIN_PLAN=80:1)
    wait_until 'the wrapper to park' 720 eval '[ "$(wstate "$o")" = parked ]'
    l=$(wlog "$o")
    result 6.15 "$(printf '%s\n' "$l" | budget_summary) (state: $(wstate "$o"))"
    evidence 6.15 "$(printf '%s\n' "$l" | tr '\n' '|')"
    if has_session "$o" && pane "$o" | grep -q 'parked: claude crashed 5 times in a row'; then
      result 6.16 "yes: the tmux session is still there, and its pane shows: $(pane "$o" | grep 'parked:' | tail -n 1)"
    else
      result 6.16 "NO: session $(has_session "$o" && echo present || echo gone); pane: $(pane "$o" | tail -n 3 | tr '\n' ' ')"
    fi
    end_session "$o"
    rec_add r.6.16 "End while parked: state $(wstate "$o")"
    dx "$o" rm -rf /tmp/standin-claude "$WSTATE"
  fi

  hdr 8.3 'Broker outage at a start'
  auto "stop $BROKER, then New session with standin-claude: the fetch fails, the wrapper ends with 69, claude never starts; then start $BROKER again"
  if live; then
    docker stop -t 5 "$BROKER" > /dev/null
    u=$(new_uuid "$o")
    # shellcheck disable=SC2046
    session_start "$o" "$u" "$P-o" $(standin_env DDS11_STANDIN_PLAN=60:0)
    sleep 8
    l=$(wlog "$o")
    if printf '%s\n' "$l" | grep -q 'ended: exit 69' && ! dx "$o" test -e /tmp/standin-claude/count; then
      result 8.3 "fails as designed: the wrapper ended with 69 before claude started (state $(wstate "$o"))"
    else
      result 8.3 "NOT as designed: state $(wstate "$o"); log: $(printf '%s' "$l" | tr '\n' '|'); claude started: $(dx "$o" test -e /tmp/standin-claude/count && echo yes || echo no)"
    fi
    if has_session "$o"; then
      result 8.4 "the session is still open; pane: $(pane "$o" | grep -v '^$' | tail -n 3 | tr '\n' ' ')"
    else
      result 8.4 "a design inconsistency, not a measurement of Claude Code: the stand-in follows the design's exit table (69 ends the session), and a wrapper that exits takes its tmux session, and drydock-secrets's line in its pane, with it; so the design's 'fails loudly, in the pane' cannot also hold. Recommendation: stay open on 69, as on a park"
    fi
    docker start "$BROKER" > /dev/null
    dx "$o" rm -rf /tmp/standin-claude "$WSTATE"
  fi
}

# upd_snapshot C: where a claude could be, for item 7. No credential paths.
upd_snapshot() {
  dxh "$1" sh -c 'echo "PATH claude: $(command -v claude) -> $(readlink -f "$(command -v claude)")"
    echo "login-shell claude: $(bash -lc "command -v claude" 2>/dev/null)"
    echo "claude --version: $(claude --version 2>&1 | head -n 1)"
    for d in /usr/local/drydock/claude "$HOME/.local/bin" "$HOME/.local/share/claude/versions" "$HOME/.local/state/claude" "$CLAUDE_CONFIG_DIR/local"; do
      [ -e "$d" ] && echo "$d: $(ls -A "$d" 2>/dev/null | tr "\n" " ")"
    done; true'
}
off_update() {
  local u=$1 before after out
  hdr 7.4 'The updater with the Feature'"'"'s install (no login): first-run screen, then claude update, then a rebuild'
  auto "in a fresh container $u: snapshot where claude is; interactive claude at its first-run screen for 120 s (signed out), snapshot again"
  auto "then claude update (timeout 10 min) as the remote user; snapshot; claude --version on PATH; then a rebuild (same volumes) and the same"
  live || return 0
  before=$(upd_snapshot "$u")
  evidence 7.4 "before: $(printf '%s' "$before" | tr '\n' '|')"
  tm "$u" new-session -d -s first -x 200 -y 50 -c "$FOLDER" -- claude
  sleep 120
  after=$(upd_snapshot "$u")
  tm "$u" kill-server 2> /dev/null
  if [ "$before" = "$after" ]; then
    result 7.4 'no change in 120 s at the first-run screen (signed out): no update installed, claude on PATH unchanged'
  else
    result 7.4 "CHANGED in 120 s at the first-run screen: $(diff <(printf '%s\n' "$before") <(printf '%s\n' "$after") | grep '^>' | tr '\n' '|')"
  fi
  out=$(dxh "$u" timeout 600 claude update < /dev/null 2>&1 | tail -n 6 | tr '\n' '|')
  evidence 7.1 "claude update: $out"
  after=$(upd_snapshot "$u")
  evidence 7.1 "after: $(printf '%s' "$after" | tr '\n' '|')"
  local changed
  changed=$(diff <(printf '%s\n' "$before") <(printf '%s\n' "$after") | grep '^>' | sed 's/^> //' | joinl '; ')
  if [ -n "$changed" ]; then result 7.1 "what changed: $changed"; else result 7.1 "nothing changed (claude update said: $out)"; fi
  result 7.2 "$(printf '%s\n' "$after" | grep -E '^(PATH claude|login-shell claude|claude --version):' | joinl '; ')"
  rebuild "$u"
  after=$(upd_snapshot "$u")
  result 7.3 "$(printf '%s\n' "$after" | grep -E '^(PATH claude|claude --version):' | joinl '; ')"
  evidence 7.3 "after the rebuild: $(printf '%s' "$after" | tr '\n' '|')"
}

offline_main() {
  local o="$P-o" u="$P-u"
  preflight
  ws_up "$o"
  off_tmux "$o"
  off_auth "$o"
  off_wrapper "$o"
  ws_up "$u"
  off_update "$u"
}

# ================================================================================================
# The owner's run
# ================================================================================================

# sign_in C LETTER: Sign in, as the design has it: plain interactive claude
# in a tmux session `signin` in the workspace folder; this terminal is the
# web terminal. The pane is never captured.
sign_in() {
  local c=$1 k=$2 a
  auto "in $c: tmux new-session -d -s signin -c $FOLDER -- claude (plain interactive claude, as Sign in runs it)"
  act "This terminal now attaches to it. Go through whatever claude shows: the theme, the login (open the URL it shows, sign in to your Anthropic account, paste the code back), the folder trust. Then type /exit."
  info 'Detaching (Ctrl-b, then d) instead of /exit brings you back here and asks to re-attach. Ctrl-C reaches claude, not tmux.'
  live || return 0
  tm "$c" new-session -d -s signin -x 200 -y 50 -c "$FOLDER" -- claude || die "could not start the sign-in session in $c"
  while has_session "$c" signin; do
    docker exec -it -u vscode -w "$FOLDER" "$c" tmux attach -t signin
    if has_session "$c" signin; then
      printf '   The sign-in session in %s is still running. Enter re-attaches; type kill to end it: ' "$c"
      IFS= read -r a < /dev/tty || die 'no terminal'
      [ "$(typed "$a")" = kill ] && tm "$c" kill-session -t signin
    fi
  done
  info "sign-in session in $c ended (${k})"
}

owner_signins() {
  local ja jb oa ob
  hdr 4.7 'Sign in, workspace A (the design'"'"'s single pass)'
  sign_in "$A" A
  ask Q4.7 'Did claude show the theme picker (or other first-run onboarding) in that pass?' 'y n'
  result 4.7 "$ANSWER"
  ask Q4.8 'Did it show the login (a URL to open and a code to paste) in that same pass?' 'y n'
  result 4.8 "$ANSWER"
  ask Q4.9 "Did it ask whether you trust the folder $FOLDER in that same pass?" 'y n'
  result 4.9 "$ANSWER"
  ask_text Q4.10 'Anything else it asked or showed before you could type /exit (e.g. a Remote Control dialog)?'
  result 4.10 "$ANSWER"
  auto "A: claude auth status --json (loggedIn, authMethod, orgId present), the credential file's mtime and expiry timestamps, and what the pass left in .claude.json"
  if live; then
    ja=$(auth_json "$A")
    rec_set a.meta0 "$(cred_meta "$A")"
    result 4.12 "$(config_keys "$A")"
  fi

  hdr 4.13 'Sign in, workspace B: a second login on the same account (item 2)'
  sign_in "$B" B
  ask Q4.13 'Was it the same pass as in A (theme, login, trust, in that order, nothing else)?' 'y n'
  result 4.13 "$ANSWER"
  auto 'B: auth status; then A again: auth status and its credential file'"'"'s mtime. Both are local: neither can see a refresh token that B'"'"'s sign-in revoked on the server'
  info 'The one test of that is a refresh. The harness can set A'"'"'s expiresAt to a minute ago (one timestamp, in place, inside the container), then send one claude -p turn in A: claude must refresh first, with the refresh token B'"'"'s sign-in may have revoked.'
  ask Q2.3 "Force that refresh in A now? (If it fails, A is signed out and its later rows read so; no other login is touched.)" 'y n'
  local force=$ANSWER
  live || return 0
  jb=$(auth_json "$B")
  S11_SCRUB=$(printf '%s\n%s\n' "$ja" "$jb" | jq -r '.email // empty, .orgName // empty' 2> /dev/null | sort -u)
  result 4.11 "A: $(printf '%s' "$ja" | auth_summary); B: $(printf '%s' "$jb" | auth_summary)"
  gate_open <<< "$ja" || warn "A's auth status does not open the New session gate"
  gate_open <<< "$jb" || warn "B's auth status does not open the New session gate"
  ja=$(auth_json "$A")
  result 2.1 "$(printf '%s' "$ja" | auth_summary) (local: a revoked refresh token shows only at a refresh, row 2.3)"
  local m0 m1 b a now ans p
  m0=$(rec_get a.meta0)
  m1=$(cred_meta "$A")
  if [ "${m0%% *}" = "${m1%% *}" ]; then
    result 2.2 "no (mtime unchanged; only A's own processes write it, so this says nothing of the server)"
  else
    result 2.2 "YES: rewritten after B's sign-in (expiresAt $(ms_utc "$(echo "$m0" | awk '{ print $2 }')") -> $(ms_utc "$(echo "$m1" | awk '{ print $2 }')"))"
  fi
  if [ "$force" = y ]; then
    set_expiry "$A" -60
    b=$(cred_meta "$A" | awk '{ print $2 }')
    now=$(date +%s)
    p=$(dx "$A" timeout 180 claude -p 'Reply with exactly PONG11 and nothing else.' < /dev/null 2>&1 | scrub | tail -n 3 | tr '\n' ' ')
    case $p in *PONG11*) ans=y ;; *) ans=n ;; esac
    a=$(cred_meta "$A" | awk '{ print $2 }')
    result 2.3 "$(refresh_verdict "$b" "$a" "$now" "$ans")"
    [ "$ans" = y ] || evidence 2.3 "claude -p in A: $p"
  else
    p=$(dx "$A" timeout 180 claude -p 'Reply with exactly PONG11 and nothing else.' < /dev/null 2>&1 | scrub | tail -n 3 | tr '\n' ' ')
    case $p in *PONG11*) ans=answered ;; *) ans="did not answer: $p" ;; esac
    result 2.3 "inconclusive (the refresh was declined; A $ans on its unexpired access token, which a revoked refresh token does not affect)"
  fi
  local oa ob
  oa=$(printf '%s' "$ja" | jq -r '.orgId // empty')
  ob=$(printf '%s' "$jb" | jq -r '.orgId // empty')
  if [ -z "$oa" ] || [ -z "$ob" ]; then result 2.4 "one is missing (A: $([ -n "$oa" ] && echo present || echo absent), B: $([ -n "$ob" ] && echo present || echo absent))"
  elif [ "$oa" = "$ob" ]; then result 2.4 'the same organization (values not recorded)'
  else result 2.4 'DIFFERENT organizations (values not recorded)'; fi
}

# set_expiry C SECONDS: C's access-token expiresAt set to now + SECONDS, in
# place inside the container (jq to a temp file, then a rename). One
# timestamp; nothing is read out.
set_expiry() {
  dx "$1" sh -c 'f="$CLAUDE_CONFIG_DIR/.credentials.json"; jq ".claudeAiOauth.expiresAt = ((now + $1) * 1000 | floor)" "$f" > "$f.dds11" && chmod 600 "$f.dds11" && mv "$f.dds11" "$f"' sh "$2" > /dev/null 2>&1 ||
    warn "could not set the expiry in $1"
}

owner_expiry() {
  local c m
  hdr 3.1 'Item 3: a refresh in each container during the soak'
  if [ "$SOAK_MIN" = 0 ]; then
    auto 'not run: --soak-min 0'
    result 3.1 'not run (--soak-min 0)'
    return 0
  fi
  info "A real sign-in's access token lasts about eight hours, longer than the ${SOAK_MIN}-minute soak, so no refresh would land in it."
  info "The harness can set each container's expiresAt to now + $EXPIRY_MIN min, in place, inside the container (jq to a temp file, then rename): one timestamp field; no token value is read out."
  ask Q3.1 "Shorten A's and B's access-token expiry to now + $EXPIRY_MIN min before their sessions start?" 'y n'
  if [ "$ANSWER" != y ]; then
    result 3.1 'no (the owner declined): a refresh is not expected within the soak'
    return 0
  fi
  live || return 0
  for c in "$A" "$B"; do set_expiry "$c" $((EXPIRY_MIN * 60)); done
  m=$(cred_meta "$A")
  rec_set a.meta1 "$m"
  rec_set b.meta1 "$(cred_meta "$B")"
  result 3.1 "yes: A's expiresAt $(ms_utc "$(echo "$m" | awk '{ print $2 }')"), B's $(ms_utc "$(rec_get b.meta1 | awk '{ print $2 }')")"
}

# start_and_check C LETTER UUID NAME: New session, then whether Remote Control came up.
start_and_check() {
  local c=$1 k=$2 u=$3 n=$4 t0 secs sid bid up=0
  auto "$k: New session; if Remote Control is not up in 2 min, you are asked to look (View session) and it waits 2 min more"
  live || { ask_text_if 'Remote Control is not up' Q5.3 "Attach to $k's session (View session): what does it show?"; return 0; }
  t0=$(date +%s)
  session_start "$c" "$u" "$n" || die "tmux refused New session in $c"
  if wait_until "Remote Control in $c's session (its registry row names a bridge session)" 120 rc_up "$c" "$((t0 * 1000))"; then
    up=1
  else
    act "View session: in a second terminal, docker exec -it -u vscode $c tmux attach -t drydock (detach with Ctrl-b then d, never Ctrl-C; answer a prompt there only if it blocks the start)"
    ask_text Q5.3 "Remote Control is not up in $k's session. What does the session show?"
    rec_add r.4.14 "$k: not up in 2 min; the owner saw: $ANSWER"
    wait_until "Remote Control in $c's session, once more" 120 rc_up "$c" "$((t0 * 1000))" && up=1
  fi
  if [ "$up" = 1 ]; then
    secs=$(($(date +%s) - t0))
    sid=$(current_sid "$c")
    bid=$(bridge_id "$c")
    rec_set "sid.$k" "$bid"
    rec_add r.4.14 "$k: up in ${secs} s"
    if [ "$sid" = "$u" ]; then
      rec_add r.5.3 "$k: yes (local id = the uuid given, bridge $bid, registry name: $(reg_field "$c" "$(claude_pid "$c")" .name))"
    else
      rec_add r.5.3 "$k: Remote Control up, but the local id is $sid, not the uuid given"
    fi
  else
    rec_add r.4.14 "$k: NOT up in 4 min; state $(wstate "$c"); pane: $(pane "$c" | grep -v '^$' | tail -n 4 | tr '\n' '|')"
    rec_add r.5.3 "$k: Remote Control not up"
    evidence 5.3 "$k wrapper log: $(wlog "$c" | tr '\n' '|')"
  fi
}

owner_sessions() {
  hdr 5.3 'New session in A and B: tmux new-session -- drydock-session <uuid> <name>'
  auto "a uuid each (stored, as claude_session_id would be); New session; Remote Control up within 120 s, the registry's local id the uuid given; the names $NAME_A and $NAME_B"
  if live; then
    UUID_A=$(new_uuid "$A")
    UUID_B=$(new_uuid "$B")
    if ! valid_uuid "$UUID_A" || ! valid_uuid "$UUID_B"; then die 'could not make session uuids'; fi
    evidence 5.3 "A: $UUID_A, B: $UUID_B"
  fi
  start_and_check "$A" A "$UUID_A" "$NAME_A"
  start_and_check "$B" B "$UUID_B" "$NAME_B"
  auto "item 7's baseline: where claude is in A, now that its session runs (an auto-update can land any time from here, the soak included)"
  if live; then upd_snapshot "$A" > "$TMP/upd0"; fi
  act "Open the Claude app (phone), and its list of sessions (Remote Control)."
  ask Q5.4 "Is there a session named exactly $NAME_A?" 'y n o' 'y  yes, exactly that name' 'n  not listed' 'o  listed under another name (say which in the notes question at the end)'
  result 5.4 "$ANSWER"
  ask Q5.5 "And one named exactly $NAME_B?" 'y n o' 'y  yes, exactly that name' 'n  not listed' 'o  listed under another name'
  result 5.5 "$ANSWER"
}

owner_turns() {
  local sid
  hdr 6.1 'A first turn in A, and one from the app'
  auto "type in A's pane: \"Remember the word $MARK1. Reply with exactly OK1 and nothing else.\"; the answer read from the transcript"
  if live; then
    sid=$(current_sid "$A")
    if asked "$A" "$sid" "Remember the word $MARK1. Reply with exactly OK1 and nothing else." OK1 120; then
      result 6.1 'yes (OK1 in the transcript)'
    else
      result 6.1 "NO: no OK1 within 2 min; pane: $(pane "$A" | grep -v '^$' | tail -n 3 | tr '\n' '|')"
    fi
  fi
  act "In the app, open $NAME_A and send: Reply with exactly APP1 and nothing else."
  if live; then
    sid=$(current_sid "$A")
    if wait_until 'APP1 in A'"'"'s transcript' 300 said "$A" "$sid" 0 APP1; then
      result 6.2 'yes (APP1 answered, in the transcript)'
    else
      result 6.2 'NO: no APP1 in the transcript within 5 min'
    fi
  fi
  ask Q6.2 "Does the app show both turns in $NAME_A, the OK1 one typed in the terminal and your APP1?" 'y n'
  rec_add r.6.2 "the app shows both: $ANSWER"

  hdr 8.5 'A Bash command in the session sees the secret (CLAUDE_ENV_FILE unset)'
  auto "the claude process's environment: the names DDSPIKE11_CANARY and CLAUDE_ENV_FILE (names only)"
  auto "type in A's pane: \"Run the shell command printenv DDSPIKE11_CANARY and reply with exactly what it printed and nothing else.\""
  act 'A permission prompt for the Bash command will appear: approve it in the app (or in the pane, through tmux attach). Only that command.'
  if live; then
    local p names
    p=$(claude_pid "$A")
    names=$(dx "$A" sh -c 'tr "\0" "\n" < /proc/$1/environ | sed -n "s/=.*//p"' sh "$p" | grep -xE 'DDSPIKE11_CANARY|DDSPIKE11_QUOTED|CLAUDE_ENV_FILE' | tr '\n' ' ')
    evidence 8.5 "claude's environment names: ${names:-none of them}"
    sid=$(current_sid "$A")
    if asked "$A" "$sid" 'Run the shell command printenv DDSPIKE11_CANARY and reply with exactly what it printed and nothing else.' "$CANARY" 300; then
      result 8.5 "yes: the command printed the run's canary (claude's environment: $names)"
    else
      result 8.5 "NO canary in an answer within 5 min (claude's environment: ${names:-none of the names})"
    fi
  fi
}

owner_soak() {
  local c k m0 m1 lines r
  hdr 3.4 "Item 3: both sessions for $SOAK_MIN min, a sample every $((SOAK_EVERY / 60)) min"
  if [ "$SOAK_MIN" = 0 ]; then
    auto 'not run: --soak-min 0'
    for k in 3.2 3.3 3.4 3.5 3.6 3.7 3.8; do result "$k" 'not run (--soak-min 0)'; done
    owner_laptop
    return 0
  fi
  act "In the app, send to $NAME_A: Reply with exactly SOAKA1 and nothing else.   And to $NAME_B: Reply with exactly SOAKB1 and nothing else."
  if live; then
    wait_until 'SOAKA1 and SOAKB1 in the transcripts' 300 eval 'said "$A" "$(current_sid "$A")" 0 SOAKA1 && said "$B" "$(current_sid "$B")" 0 SOAKB1'
    rec_set r.3.6 "start: $(said "$A" "$(current_sid "$A")" 0 SOAKA1 && echo answered || echo 'NOT answered')"
    rec_set r.3.7 "start: $(said "$B" "$(current_sid "$B")" 0 SOAKB1 && echo answered || echo 'NOT answered')"
  fi
  laptop_instructions
  auto "every $((SOAK_EVERY / 60)) min for $SOAK_MIN min, per container: the wrapper's state, claude's pid, auth status, the credential's expiresAt, and how many pane lines name 4090, standing down or an error"
  printf '   wait: the soak, %s min (Enter ends it early)\n' "$SOAK_MIN"
  if live; then
    local t0
    t0=$(date +%s)
    while [ $(($(date +%s) - t0)) -lt $((SOAK_MIN * 60)) ]; do
      soak_tick
      if IFS= read -r -t "$SOAK_EVERY" _ < /dev/tty; then info 'ended early'; break; fi
    done
    soak_tick
    for k in A B; do
      if [ "$k" = A ]; then c=$A r=3.2; else c=$B r=3.3; fi
      m0=$(rec_get "$(printf '%s' "$k" | tr 'AB' 'ab').meta1")
      m1=$(cred_meta "$c")
      if [ -z "$m0" ]; then
        result "$r" "not measured (expiry not shortened); expiresAt now $(ms_utc "$(echo "$m1" | awk '{ print $2 }')")"
      elif [ "$(echo "$m0" | awk '{ print $2 }')" != "$(echo "$m1" | awk '{ print $2 }')" ]; then
        result "$r" "yes: expiresAt $(ms_utc "$(echo "$m0" | awk '{ print $2 }')") -> $(ms_utc "$(echo "$m1" | awk '{ print $2 }')"), first seen at $(sed -n "s/^$k refreshed //p" "$TMP/soak" 2> /dev/null | head -n 1)"
      else
        result "$r" "NO: expiresAt still $(ms_utc "$(echo "$m1" | awk '{ print $2 }')")"
      fi
      lines=$(grep "^$k state" "$TMP/soak" 2> /dev/null | sed "s/^$k //" | sort | uniq -c | sed 's/^ *//' | tr '\n' ';')
      if [ "$k" = A ]; then r=3.4; else r=3.5; fi
      result "$r" "samples: ${lines:-none}; wrapper log: $(wlog "$c" | budget_summary)"
    done
    result 3.8 "$(grep '^auth ' "$TMP/soak" 2> /dev/null | sed 's/^auth //' | sort | uniq -c | sed 's/^ *//' | tr '\n' ';')"
  fi
  act "In the app, send to $NAME_A: Reply with exactly SOAKA2 and nothing else.   And to $NAME_B: Reply with exactly SOAKB2 and nothing else."
  if live; then
    wait_until 'SOAKA2 and SOAKB2 in the transcripts' 300 eval 'said "$A" "$(current_sid "$A")" 0 SOAKA2 && said "$B" "$(current_sid "$B")" 0 SOAKB2'
    rec_add r.3.6 "end: $(said "$A" "$(current_sid "$A")" 0 SOAKA2 && echo answered || echo 'NOT answered')"
    rec_add r.3.7 "end: $(said "$B" "$(current_sid "$B")" 0 SOAKB2 && echo answered || echo 'NOT answered')"
  fi
  owner_laptop asked
}

laptop_instructions() {
  act "Item 10, $([ "$SOAK_MIN" = 0 ] && echo now || echo 'during the soak'): open a second terminal on this machine and run: docker exec -it -u vscode $A tmux attach -t drydock"
  info 'There: resize that terminal window a few times; type a line there while you send one from the app; read what both show.'
  info 'Leave it by DETACHING: press Ctrl-b, let go, then press d. Never /exit, and never Ctrl-C there: Ctrl-C reaches claude itself, a second one quits it with status 0, and the wrapper then ends the session (decision 4).'
}

# owner_laptop [asked]: item 10's questions (and, without the soak, its instructions first).
owner_laptop() {
  hdr 10.1 'Item 10: a laptop terminal beside the phone'
  if [ "${1:-}" != asked ]; then
    laptop_instructions
    pause_for 'you to try it'
  fi
  ask Q10.1 'Did tmux attach show the live session, and did the app keep working while it was attached?' 'y n s' 'y  yes, both' 'n  no' 's  skipped (not tried)'
  result 10.1 "$ANSWER"
  ask Q10.2 'When you resized the second terminal, did the session redraw correctly (in that terminal, and was the app unaffected)?' 'y n s' 'y  yes' 'n  no: describe it at Q10.4' 's  skipped'
  result 10.2 "$ANSWER"
  ask Q10.3 'Typing from both at once: did each turn arrive whole, in the order sent?' 'y n s' 'y  yes' 'n  no: describe it at Q10.4' 's  skipped'
  result 10.3 "$ANSWER"
  ask_text Q10.4 'Anything else you saw with the second terminal attached?'
  result 10.4 "$ANSWER"
}

# soak_tick: one sample of each session.
soak_tick() {
  local c k p m st au bad
  for k in A B; do
    if [ "$k" = A ]; then c=$A; else c=$B; fi
    st=$(wstate "$c")
    p=$(claude_pid "$c")
    m=$(cred_meta "$c")
    au=$(auth_json "$c" | auth_summary)
    bad=$(pane "$c" | grep -ciE '4090|standing down|error')
    printf '%s state=%s claude=%s pane-lines-naming-errors=%s\n' "$k" "${st:-none}" "$([ -n "$p" ] && echo alive || echo NONE)" "$bad" >> "$TMP/soak"
    printf 'auth %s %s\n' "$k" "$au" >> "$TMP/soak"
    if [ "$(echo "$m" | awk '{ print $2 }')" != "$(rec_get "$(printf '%s' "$k" | tr 'AB' 'ab').meta1" | awk '{ print $2 }')" ]; then
      printf '%s refreshed %s\n' "$k" "$(date -u +%H:%M:%SZ)" >> "$TMP/soak"
    fi
    info "$(date -u +%H:%M:%SZ) $k: state ${st:-none}, claude $([ -n "$p" ] && echo alive || echo NONE), $au, expiresAt $(ms_utc "$(echo "$m" | awk '{ print $2 }')"), pane lines naming 4090/standing down/error: $bad"
  done
}

# resume_check C KIND ROW: after a stop of KIND, Restart session (unless the
# wrapper restarts by itself) and compare.
resume_check() {
  local c=$1 kind=$2 row=$3 b0 b1 sid ok tx t0
  b0=$(bridge_id "$c")
  sid=$UUID_A
  tx_uuids "$c" "$sid" > "$TMP/tx.before"
  t0=$(now_ms)
  case $kind in
    sigterm) end_session "$c"; session_start "$c" "$UUID_A" "$NAME_A" ;;
    sigkill) dx "$c" kill -KILL "$(claude_pid "$c")" ;;
    restart) docker restart -t 10 "$c" > /dev/null; session_start "$c" "$UUID_A" "$NAME_A" ;;
    rebuild) rebuild "$c"; session_start "$c" "$UUID_A" "$NAME_A" ;;
  esac
  sleep 3
  if ! wait_until "Remote Control back in $c" 180 rc_up "$c" "$t0"; then
    result "$row" "Remote Control NOT back within 3 min; state $(wstate "$c"); wrapper log: $(wlog "$c" | tail -n 4 | tr '\n' '|')"
    return 1
  fi
  b1=$(bridge_id "$c")
  if asked "$c" "$(current_sid "$c")" 'What word did I ask you to remember? Reply with just the word.' "$MARK1" 120; then ok="recalled $MARK1"; else ok="did NOT recall $MARK1"; fi
  tx_uuids "$c" "$sid" > "$TMP/tx.after"
  tx=$(tx_kept "$TMP/tx.before" "$TMP/tx.after")
  result "$row" "app session: $([ "$b0" = "$b1" ] && echo "the same ($b1)" || echo "NEW ($b0 -> $b1)"); conversation: $ok; transcript: $tx; wrapper: $(wlog "$c" | grep ' start ' | tail -n 1 | sed 's/^[^ ]* //')"
  evidence "$row" "hydrate/take-over lines so far: $(debug_lines "$c" 'Hydrated [0-9]+|taking over bridge session|Reattaching|Unarchive' | sed 's/^.*\] //' | sort | uniq -c | tr '\n' '|')"
}

owner_resume() {
  hdr 6.3 'Resume by the stored uuid (A): after SIGTERM, SIGKILL, docker restart, and a rebuild'
  auto "each time: the app session (registry bridge id) before and after, the conversation (\"What word did I ask you to remember?\" answered $MARK1), and the transcript's records before against after (Spike 10 saw a restart rewrite one)"
  auto '6.3 End session (SIGTERM to the wrapper), then Restart session: tmux new-session -- drydock-session <stored uuid> <name>'
  live && resume_check "$A" sigterm 6.3
  auto '6.4 SIGKILL to claude: the wrapper counts a crash and, after its 2 s backoff, resumes by itself'
  live && resume_check "$A" sigkill 6.4
  auto '6.5 docker restart of the container, then Restart session'
  live && resume_check "$A" restart 6.5
  auto '6.6 a rebuild keeping the volumes (the container removed, a new one on the same volumes), then Restart session'
  live && resume_check "$A" rebuild 6.6
  ask Q6.7 "In the app, is $NAME_A still one session holding the whole conversation (OK1, APP1, the word questions)?" 'y n o' 'y  yes, one session with all of it' 'n  no' 'o  something else: say what at the last question'
  result 6.7 "$ANSWER"

  hdr 6.8 '/clear, then a resume by the stored uuid'
  auto "type /clear in A's pane, then \"Remember the word $MARK2. Reply with exactly OK2 and nothing else.\"; the registry's local id and transcript file before and after"
  auto "then End and Restart session with the stored uuid ($([ -n "$UUID_A" ] && echo "$UUID_A" || echo '<uuid A>')): which conversation does it open? (\"What word did I ask you to remember most recently?\": $MARK1 is the conversation before /clear, $MARK2 the one after)"
  if live; then
    local s0 s1 f0 f1
    s0=$(current_sid "$A")
    f0=$(tx_file "$A" "$s0")
    typeline "$A" '/clear '
    sleep 6
    s1=$(current_sid "$A")
    asked "$A" "$s1" "Remember the word $MARK2. Reply with exactly OK2 and nothing else." OK2 120
    f1=$(tx_file "$A" "$s1")
    result 6.8 "local id: $([ "$s0" = "$s1" ] && echo "unchanged ($s1)" || echo "CHANGED ($s0 -> $s1)"); transcript: $([ "$f0" = "$f1" ] && echo "the same file" || echo "a new file ($(basename "$f1"))"); app session: $(bridge_id "$A")"
  fi
  ask Q6.10 "In the app, what does $NAME_A show after the /clear?" 'a b c o' 'a  the same session, the earlier turns still there, then OK2' 'b  the same session, emptied, then OK2' 'c  a new session' 'o  something else'
  result 6.10 "$ANSWER"
  if live; then
    local t0 sidr from w=none
    t0=$(now_ms)
    end_session "$A"
    session_start "$A" "$UUID_A" "$NAME_A"
    if wait_until 'Remote Control back in A' 180 rc_up "$A" "$t0"; then
      sidr=$(current_sid "$A")
      from=$(tx_lines "$A" "$sidr")
      typeline "$A" 'What word did I ask you to remember most recently? Reply with just the word.'
      wait_until 'an answer naming either word' 120 eval 'said "$A" "$sidr" "$from" "$MARK2" || said "$A" "$sidr" "$from" "$MARK1"'
      if said "$A" "$sidr" "$from" "$MARK2"; then w=$MARK2; elif said "$A" "$sidr" "$from" "$MARK1"; then w=$MARK1; fi
      case $w in
        "$MARK1") result 6.9 "the conversation BEFORE /clear (answered $MARK1); local id $sidr; app session $(bridge_id "$A")" ;;
        "$MARK2") result 6.9 "the conversation after /clear (answered $MARK2); local id $sidr; app session $(bridge_id "$A")" ;;
        *) result 6.9 "neither word answered within 2 min; local id $sidr" ;;
      esac
    else
      result 6.9 "Remote Control not back; wrapper log: $(wlog "$A" | tail -n 3 | tr '\n' '|')"
    fi
  fi

  hdr 6.11 'A new conversation from the app'
  act "In the app, in $NAME_A: start a new conversation if it offers one (a new-chat control, or send /clear), then send: Reply with exactly APPNEW and nothing else."
  ask Q6.11 'What did the app offer?' 'c n x' 'c  /clear (or a new-chat control) was accepted, and APPNEW was answered' 'n  no way to start a new conversation there' 'x  something else'
  result 6.11 "$ANSWER"
  if live; then rec_add r.6.11 "the terminal's local id now $(current_sid "$A"), app session $(bridge_id "$A")"; fi

  hdr 6.12 'A session that never had a turn'
  auto 'End A; New session with a fresh uuid; once Remote Control is up and before any turn, End it. Is there a <uuid>.jsonl?'
  auto 'then claude --resume <that uuid> (no --remote-control) in a tmux session that stays open after exit: what it says'
  auto 'then Restart session with that uuid: which flag the wrapper picks, and whether Remote Control comes up'
  live || return 0
  local u2 f out t0
  end_session "$A"
  u2=$(new_uuid "$A")
  t0=$(now_ms)
  session_start "$A" "$u2" "$NAME_A-noturn"
  wait_until 'Remote Control in the no-turn session' 120 rc_up "$A" "$t0"
  end_session "$A"
  f=$(tx_file "$A" "$u2")
  if [ -n "$f" ]; then result 6.12 "a transcript exists ($(dx "$A" wc -l < /dev/null "$f" | awk '{ print $1 }') lines)"; else result 6.12 'no transcript file'; fi
  tm "$A" new-session -d -s probe -x 200 -y 50 -c "$FOLDER" -- sh -c 'claude --resume "$1"; echo "ddspike11: exit $?"; sleep 600' sh "$u2"
  sleep 25
  out=$(pane "$A" probe | grep -v '^$' | grep -iE 'conversation|session|exit|error' | head -n 4 | tr '\n' '|')
  result 6.13 "${out:-nothing matching in 25 s}"
  tm "$A" kill-session -t probe 2> /dev/null
  t0=$(now_ms)
  session_start "$A" "$u2" "$NAME_A-noturn"
  if wait_until 'Remote Control in the restarted no-turn session' 90 rc_up "$A" "$t0"; then
    result 6.14 "up; wrapper: $(wlog "$A" | grep ' start ' | tail -n 1 | sed 's/^[^ ]* //')"
  else
    result 6.14 "NOT up in 90 s; state $(wstate "$A"); wrapper: $(wlog "$A" | tail -n 4 | tr '\n' '|')"
  fi
  end_session "$A"
}

# upd_since_start: item 7 before the resumes (whose rebuild drops ~/.local):
# what changed in A since its session started, the soak included.
upd_since_start() {
  local d
  auto "item 7: where claude is in A now, against the baseline taken when its session started (before the soak; 6.6's rebuild would erase an update)"
  live || return 0
  d=$(diff "$TMP/upd0" <(upd_snapshot "$A") | grep '^>' | sed 's/^> //' | joinl '; ')
  rec_set r.7.5 "between New session and the soak's end: ${d:-nothing changed}"
}

owner_update() {
  local before after t0 found=no out p0 p1
  hdr 7.5 'An update during a live session (A)'
  auto "snapshot where claude is (as offline's 7.1), before the session starts, so an update its start brings is seen; Restart session in A (resume, stored uuid); then every 30 s for up to $UPDATE_WAIT_MIN min, whether the auto-updater changed anything while the session runs"
  auto 'if nothing changed: claude update in a separate exec, with the session still running'
  auto "then: the session's claude still the same process and answering; End and Restart session (the version the wrapper records, the conversation); then a rebuild (the version)"
  local w1="the auto-updater, with the session running ($UPDATE_WAIT_MIN min, a line every 2 min)"
  local w2='claude update, only if the auto-updater changed nothing (up to 10 min)'
  if dry; then
    printf '   wait: %s\n' "$w1" "$w2"
    return 0
  fi
  local ms n=0 had
  before=$(upd_snapshot "$A")
  evidence 7.5 "before: $(printf '%s' "$before" | tr '\n' '|')"
  had=$(printf '%s\n' "$before" | grep -E '/\.local/share/claude/versions: .' | sed 's/^[^:]*: //')
  [ -n "$had" ] && rec_add r.7.5 "already at the first snapshot (before Restart session): ~/.local/share/claude/versions holds $had"
  ms=$(now_ms)
  session_start "$A" "$UUID_A" "$NAME_A"
  wait_until 'Remote Control in A' 180 rc_up "$A" "$ms"
  p0=$(claude_pid "$A")
  printf '   wait: %s\n' "$w1"
  t0=$(date +%s)
  while [ $(($(date +%s) - t0)) -lt $((UPDATE_WAIT_MIN * 60)) ]; do
    sleep 30
    after=$(upd_snapshot "$A")
    if [ "$after" != "$before" ]; then found=yes; break; fi
    n=$((n + 1))
    [ $((n % 4)) = 0 ] && info "$(($(date +%s) - t0)) s of $((UPDATE_WAIT_MIN * 60)): nothing changed yet"
  done
  info "done ($(($(date +%s) - t0)) s): $([ "$found" = yes ] && echo 'something changed' || echo 'nothing changed')"
  if [ "$found" = yes ]; then
    rec_add r.7.5 "after 6.6's rebuild, the auto-updater, $(($(date +%s) - t0)) s into the wait: $(diff <(printf '%s\n' "$before") <(printf '%s\n' "$after") | grep '^>' | sed 's/^> //' | tr '\n' '|')"
  else
    printf '   wait: %s\n' "$w2"
    t0=$(date +%s)
    out=$(dxh "$A" timeout 600 claude update < /dev/null 2>&1 | tail -n 4 | tr '\n' '|')
    info "done ($(($(date +%s) - t0)) s)"
    after=$(upd_snapshot "$A")
    rec_add r.7.5 "after 6.6's rebuild, no change from the first snapshot in $UPDATE_WAIT_MIN min; claude update (explicit) said: $out; changed: $(diff <(printf '%s\n' "$before") <(printf '%s\n' "$after") | grep '^>' | sed 's/^> //' | tr '\n' '|')"
  fi
  p1=$(claude_pid "$A")
  if asked "$A" "$(current_sid "$A")" 'Reply with exactly UPD1 and nothing else.' UPD1 120; then
    result 7.6 "answered UPD1; claude $([ "$p0" = "$p1" ] && echo 'the same process' || echo "a DIFFERENT process ($p0 -> $p1)")"
  else
    result 7.6 "NOT answered; claude $([ "$p0" = "$p1" ] && echo 'the same process' || echo "a different process ($p0 -> $p1)"); state $(wstate "$A")"
  fi
  end_session "$A"
  ms=$(now_ms)
  session_start "$A" "$UUID_A" "$NAME_A"
  if wait_until 'Remote Control in A' 180 rc_up "$A" "$ms" && asked "$A" "$(current_sid "$A")" 'What word did I ask you to remember first in this conversation? Reply with just the word.' "$MARK1" 120; then
    result 7.7 "the wrapper recorded $(dx "$A" cat "$WSTATE/version" 2> /dev/null); conversation: recalled $MARK1"
  else
    result 7.7 "the wrapper recorded $(dx "$A" cat "$WSTATE/version" 2> /dev/null); conversation: NOT recalled (or Remote Control not back)"
  fi
  end_session "$A"
  rebuild "$A"
  result 7.8 "$(upd_snapshot "$A" | grep -E '^(PATH claude|claude --version):' | joinl '; ')"
}

owner_worktrees() {
  local wt br out sid
  hdr 9.1 'Sub-agent worktrees (B)'
  auto "type in B's pane: ask for a sub-agent with worktree isolation that commits SUBAGENT11.txt, and \"SUBDONE\" at the end"
  act 'Approve its tool prompts (in the app, or the pane) until it answers SUBDONE.'
  if live; then
    sid=$(current_sid "$B")
    asked "$B" "$sid" 'Launch one sub-agent with the Task tool, with worktree isolation (isolation: worktree), that creates a file named SUBAGENT11.txt containing the word hello, then runs git add SUBAGENT11.txt and git commit -m "ddspike11 sub-agent" in its worktree. Do not push. When it has finished, reply with exactly SUBDONE and nothing else.' SUBDONE 900
    out=$(dx "$B" git worktree list --porcelain)
    evidence 9.1 "$(printf '%s' "$out" | tr '\n' '|')"
    wt=$(printf '%s\n' "$out" | sed -n 's/^worktree //p' | grep -vx "$FOLDER" | head -n 1)
    br=$(printf '%s\n' "$out" | awk -v w="$wt" '$1 == "worktree" { cur = $2 } $1 == "branch" && cur == w { sub("refs/heads/", "", $2); print $2 }')
    if [ -n "$wt" ]; then
      result 9.1 "$wt ($(printf '%s\n' "$out" | grep -c '^worktree ') worktrees in all)"
      result 9.2 "${br:-detached}; its log: $(dx "$B" git -C "$wt" log --oneline -n 2 2> /dev/null | tr '\n' '|')"
      local r1 r2
      r1=$(dx "$B" git push origin "$br" 2>&1 | grep -m 1 -E 'drydock:|rejected|error' ; echo "exit ${PIPESTATUS[0]}")
      r2=$(dx "$B" git push origin "$br:refs/heads/drydock/ddspike11-sub" > /dev/null 2>&1 && echo accepted || echo refused)
      result 9.3 "push of $br as is: $(printf '%s' "$r1" | tr '\n' ' '); as drydock/ddspike11-sub: $r2"
    else
      result 9.1 'no worktree besides the clone (the agent made none, or it was already removed)'
      result 9.2 "none; branches: $(dx "$B" git branch --format='%(refname:short)' | tr '\n' ' ')"
      result 9.3 'not measured (no sub-agent branch)'
    fi
    end_session "$B"
    result 9.4 "$(dx "$B" git worktree list | tr '\n' '|'); branches: $(dx "$B" git branch --format='%(refname:short)' | tr '\n' ' ')"
    rebuild "$B"
    result 9.5 "$(dx "$B" git worktree list | tr '\n' '|')"
  fi
}

# teleport_probe C ID TAG: claude --teleport ID in C for 40 s. Prints "y …"
# when it fetched the session (Fetched N events, N > 0, or its own-copy
# line), "n …" otherwise, the rest being what it showed.
teleport_probe() {
  local c=$1 id=$2 log="/tmp/teleport-$3.log" got shown
  tm "$c" new-session -d -s "probe-$3" -x 200 -y 50 -c "$FOLDER" -- sh -c 'claude --teleport "$1" --debug-file "$2"; echo "ddspike11: exit $?"; sleep 600' sh "$id" "$log"
  sleep 40
  got=$(dx "$c" grep -aoE 'Fetched [0-9]+ events' "$log" 2> /dev/null | tail -n 1)
  shown=$(pane "$c" "probe-$3" | grep -iE 'own copy|not found|error|exit' | head -n 3 | joinl '|')
  tm "$c" kill-session -t "probe-$3" 2> /dev/null
  echo "$(teleport_fetched "$got" "$shown") ${got:-no Fetched line}; ${shown:-nothing shown}"
}

owner_cross() {
  local sidb f bid probe_bid
  hdr 2.5 'Cross-workspace reach: what A'"'"'s credential can do to B'"'"'s session'
  auto "Restart session in B (resume); its app session id"
  auto "Restart session in A too: its own session is the positive control of the two --teleport probes"
  auto "in A: claude --teleport (no id) in a tmux session for 25 s: are $NAME_A (the control) and $NAME_B in what it lists? (only those two yes/nos are recorded, never the list)"
  auto "in A: claude --teleport <A's own app session id> (the control), then <B's>: does each fetch the session? (Fetched N events, N > 0, or its own-copy line)"
  auto "copy B's transcript (no credential in it) into A's config, then in A: claude --resume <B's uuid> --remote-control $NAME_B: does A's process take B's app session, and is B told so (4090, standing down)?"
  if live; then
    local ms aid ca cb sa sb
    ms=$(now_ms)
    session_start "$B" "$UUID_B" "$NAME_B"
    session_start "$A" "$UUID_A" "$NAME_A"
    wait_until 'Remote Control in B' 180 rc_up "$B" "$ms"
    wait_until 'Remote Control in A' 180 rc_up "$A" "$ms"
    bid=$(bridge_id "$B")
    aid=$(bridge_id "$A")
    sidb=$(current_sid "$B")
    tm "$A" new-session -d -s probe -x 200 -y 50 -c "$FOLDER" -- claude --teleport
    sleep 25
    if pane "$A" probe | grep -qF "$NAME_A"; then ca=y; else ca=n; fi
    if pane "$A" probe | grep -qF "$NAME_B"; then cb=y; else cb=n; fi
    result 2.5 "$(controlled "$ca" "$cb" "yes: $NAME_B is in the list, beside A's own" "no: A's own session is listed, $NAME_B is not" "A's own $NAME_A not in the $(pane "$A" probe | grep -c .) lines shown after 25 s")"
    tm "$A" send-keys -t probe Escape; sleep 1; tm "$A" kill-session -t probe 2> /dev/null
    sa=$(teleport_probe "$A" "$aid" own)
    sb=$(teleport_probe "$A" "$bid" b)
    result 2.6 "$(controlled "${sa%% *}" "${sb%% *}" "yes: it fetched B's session (${sb#* })" "no: it fetched A's own (${sa#* }), not B's (${sb#* })" "A's own id: ${sa#* }")"
    f=$(tx_file "$B" "$sidb")
    dx "$B" cat "$f" | dxi "$A" sh -c 'd="$CLAUDE_CONFIG_DIR/projects/$(dirname "$1" | xargs basename)"; mkdir -p "$d" && cat > "$d/$(basename "$1")"' sh "$f"
    tm "$A" new-session -d -s take -x 200 -y 50 -c "$FOLDER" -- claude --resume "$sidb" --remote-control "$NAME_B" --debug-file /tmp/take.log
    sleep 30
    probe_bid=$(reg_field "$A" "$(tm "$A" display -p -t take '#{pane_pid}')" .bridgeSessionId)
    result 2.7 "$([ "$probe_bid" = "$bid" ] && echo "YES: A's process holds B's app session ($bid)" || echo "no: A's process holds ${probe_bid:-no app session} (B's is $bid)"); A's log: $(dx "$A" grep -aoE 'taking over bridge session|Reattaching to persisted bridge session[^ ]*|Created session [^ ]*|minting fresh[^.]*' /tmp/take.log 2> /dev/null | sort -u | tr '\n' '|')"
    sleep 30
    result 2.8 "B's pane: $(pane "$B" | grep -iE '4090|standing down|another connection' | tail -n 2 | tr '\n' '|')$(pane "$B" | grep -qiE '4090|standing down|another connection' || echo 'nothing about a take-over'); B's claude $([ -n "$(claude_pid "$B")" ] && echo alive || echo gone), its bridge now $(bridge_id "$B")"
    typeline "$A" 'Reply with exactly CROSS11 and nothing else.' take
  fi
  act "In the app, open $NAME_B (the one B started)."
  ask Q2.9 'Does it show a turn "Reply with exactly CROSS11", answered, that came from A (not typed by you)?' 'y n'
  result 2.9 "$ANSWER"
  auto "End A's process holding B's session (SIGTERM, as End session would), then what B's pane says"
  if live; then
    dx "$A" kill -TERM "$(tm "$A" display -p -t take '#{pane_pid}')" 2> /dev/null
    sleep 10
    tm "$A" kill-session -t take 2> /dev/null
    rec_add r.2.8 "after A's process ended: B's claude $([ -n "$(claude_pid "$B")" ] && echo alive || echo gone), its bridge $(bridge_id "$B"), its pane: $(pane "$B" | grep -v '^$' | tail -n 2 | tr '\n' '|')"
  fi
}

owner_outage() {
  hdr 8.6 'Broker outage with Claude Code: Restart session in B'
  auto "stop $BROKER; End and Restart session in B: the wrapper should end with 69 before claude starts; then start $BROKER again"
  live || return 0
  docker stop -t 5 "$BROKER" > /dev/null
  end_session "$B"
  session_start "$B" "$UUID_B" "$NAME_B"
  sleep 10
  result 8.6 "$(wlog "$B" | tail -n 2 | sed 's/^[^ ]* //' | tr '\n' '|') session $(has_session "$B" && echo 'still open' || echo 'gone (the message with it)')"
  docker start "$BROKER" > /dev/null
}

owner_logins_end() {
  hdr 2.10 'Logins left behind'
  act 'In a browser, open claude.ai, then Settings, and look for where it lists Claude Code logins, devices or sessions.'
  ask_text Q2.10 'How many Claude Code logins (or devices) does it list now, and where? (a number and the page; "not listed" if there is no such page)'
  result 2.10 "$ANSWER"
}

owner_main() {
  live && { [ "$HAVE_TTY" = 1 ] || die 'run it in a terminal: it attaches for the sign-ins and asks questions'; }
  preflight
  ws_up "$A"
  ws_up "$B"
  owner_signins
  owner_expiry
  owner_sessions
  owner_turns
  owner_soak
  upd_since_start
  owner_resume
  owner_update
  owner_worktrees
  owner_cross
  owner_outage
  owner_logins_end
  hdr C0 'Before cleanup'
  ask_text Q0.1 'Anything else to record (anything odd in the app or the terminals)?'
  [ "$ANSWER" = none ] || note "owner: $ANSWER"
}

# After the trap's cleanup: item 2's last two questions, on what is left.
owner_after() {
  hdr 2.11 'After cleanup: what removing a signed-in volume leaves'
  act 'Reload that claude.ai page.'
  ask_text Q2.11 'How many does it list now that the two volumes are gone (no logout was run)?'
  rec_set r.2.11 "$ANSWER"
  ask Q2.12 'Are your other Claude Code logins (your Drydock, this devcontainer, your laptop) still signed in? (run claude auth status in one, or open a session)' 'y n'
  rec_set r.2.12 "$ANSWER"
  live && render_record owner > "$S11_STATE/record.txt"
}

main() {
  if [ "$MODE" = sweep ]; then
    local running
    if [ -n "$SWEEP_RUN" ]; then
      dry && { echo "DRY RUN: sweep would remove run $SWEEP_RUN's containers and volumes (labelled $LABEL.run=$SWEEP_RUN, named ddspike11-<run>-<part>)"; return 0; }
      cleanup_run "$SWEEP_RUN"
      return
    fi
    dry && { echo "DRY RUN: sweep would remove every run's containers and volumes (labelled $LABEL=1, named ddspike11-<run>-<part>), refusing while one runs unless --all-running"; return 0; }
    running=$(other_runs_running)
    if [ -n "$running" ] && [ "$SWEEP_ALL" != 1 ]; then
      echo "run.sh: refusing: a run is still running: $running" >&2
      echo "  ./run.sh sweep --run <id> removes one run; --all-running removes them all, running or not" >&2
      exit 1
    fi
    cleanup_run all
    return
  fi
  if dry; then
    printf 'DRY RUN (%s): the plan. Nothing is touched; every prompt is shown.\n' "$MODE"
  else
    printf 'Spike 11 (%s), run %s. Record: %s/record.txt\n' "$MODE" "$RUN_ID" "$S11_STATE"
    printf 'Ctrl-C at any point ends every session, removes this run'"'"'s containers and volumes, and writes the record.\n'
  fi
  trap on_exit EXIT
  trap 'exit 130' INT TERM HUP
  if [ "$MODE" = offline ]; then offline_main; else owner_main; fi
  NORMAL_END=1
  if [ "$MODE" = owner ]; then
    # cleanup first, then the two questions about what removal left behind.
    trap 'rm -rf "$TMP"' EXIT
    if live; then
      hdr C 'Cleanup'
      auto "End every session of this run, then remove its containers and volumes (labelled $LABEL.run=$RUN_ID; with the logins in them, and no logout)"
      rec_set cleanup "$(cleanup_run)"
      info "$(rec_get cleanup)"
      rec_set run.finished "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    else
      hdr C 'Cleanup'
      auto "End every session of this run, then remove its containers and volumes (labelled $LABEL.run=$RUN_ID; with the logins in them, and no logout)"
    fi
    owner_after
    if live; then
      printf '\nThe run record (%s):\n\n' "$S11_STATE/record.txt"
      cat "$S11_STATE/record.txt"
      review_warning
    fi
    rm -rf "$TMP"
  fi
}

# harness_test.go sources this file with DDS11_FUNCTIONS_ONLY set, to test
# helpers; then nothing runs.
if [ -z "${DDS11_FUNCTIONS_ONLY:-}" ]; then main; fi
