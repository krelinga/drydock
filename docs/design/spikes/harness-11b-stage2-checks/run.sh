#!/usr/bin/env bash
# Spike 11b: the checks the per-workspace design
# (docs/design/per-workspace-claude/per-workspace-claude-design.md, "Stage
# 2's first PR: what it must check") requires before stage 2's code is
# built: the installer and the shim (check 1), a session from the updated
# binary (2), the resume rule (3), what "newest" picks (4), and the logout
# (L1, L1h). Real containers on this machine's Docker, each with its own
# Claude Code configuration on a scratch volume.
#
#   ./run.sh offline [--dry-run]     no account: Docker and the network only (an agent can run it)
#   ./run.sh owner [--dry-run]       the owner's run: L1 first, then checks 2-4 signed in
#   ./run.sh l1 [--dry-run]          L1 and L1h alone (about 15 min)
#   ./run.sh sweep [--run ID]        remove what an interrupted run left
#
# It shares Spike 11's per-workspace harness's label and name guard
# (dd-spike-11, dd-spike-11.run=<run>, ddspike11-<run>-<part>), so the two
# never start over each other and neither removes the other's run, and its
# pure half (../harness-11-per-workspace/lib.sh, through this lib.sh).
#
# What it never does: read, print or copy a credential (of .credentials.json
# it reads only whether the file is there; of `auth status --json`,
# loggedIn, authMethod and whether orgId is there). It never captures a
# sign-in pane. It runs `claude auth logout` only against a volume this run
# created (named ddspike11-<run>-<part>, labelled with this run), never
# Drydock's shared drydock-claude-config volume, which every name guard
# refuses. Offline mode signs nothing in: its configs are seeded with the
# first-run flags only, never a credential.
# Single-quoted $ is deliberate throughout: text run by a container's sh, or by eval.
# shellcheck disable=SC2016
set -u

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../../../.." && pwd)
SIBLING=$HERE/../harness-11-per-workspace
# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$HERE/lib.sh"

LABEL=dd-spike-11                 # the sibling's label: one namespace, one guard
IMAGE=dd-spike-11b
FOLDER=/workspaces/ddspike11      # the workspace folder, the same path in every container
CFG_IN=/home/vscode/.claude       # CLAUDE_CONFIG_DIR in every container: one volume each
VOL_IN=$CFG_IN/drydock-install    # the installer's share/ and state/ (decision 11)
WSTATE=/tmp/drydock-session       # the wrapper's state, version and log (DRYDOCK_SESSION_DIR)
DEBUG_IN=/workspaces/.dds11-debug # the wrapper's --debug-file directory
PATH_IN=/usr/local/drydock/bin:/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin
RELEASES=https://downloads.claude.ai/claude-code-releases

MODE=offline MODE_SET=0 DRY=0 L1H=1 UPDATE_WAIT_MIN=5
OUT="$HOME/drydock-spike11"
SWEEP_RUN='' SWEEP_ALL=0 OLDER='' KILLV='2.1.340 2.1.300 2.1.346'

usage() {
  cat <<'EOF'
Usage: run.sh offline|owner|l1|sweep [options]

  offline               the checks that need no account (Docker and the network)
  owner                 the owner's run: L1 and L1h, then checks 2-4 signed in (about 1 h 45 min)
  l1                    L1 and L1h alone (about 15 min)
  sweep --run ID        remove run ID's containers and volumes (ID: the record's "Run" line)
  sweep                 remove every run's, refused while any run's container is running
  sweep --all-running   remove every run's, running ones included
  --dry-run             print the plan, every prompt included; touch nothing
  --older X.Y.Z         a release older than the latest, for the downgrade (default: the stable channel's)
  --kill-versions "A B C"  three releases for the killed installs (default: 2.1.340 2.1.300 2.1.346)
  --update-wait-min N   how long to wait for the auto-updater (default 5)
  --no-l1h              L1 without L1h's seeded hooks and apiKeyHelper (a rerun of L1 alone)
  --out DIR             where run records go (default ~/drydock-spike11)
EOF
}

is_uint() { case $1 in ''|0?*|*[!0123456789]*) return 1 ;; esac; [ "${#1}" -le 6 ]; }
is_ver() { printf '%s\n' "$1" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+'; }
value() {
  if [ "$2" -lt 2 ] || [ -z "$3" ]; then echo "run.sh: $1 needs a value" >&2; usage >&2; exit 2; fi
}
while [ $# -gt 0 ]; do
  case $1 in
    offline|owner|l1|sweep) MODE=$1; MODE_SET=1; shift ;;
    --dry-run) DRY=1; shift ;;
    --older) value "$1" $# "${2:-}"; OLDER=$2; shift 2 ;;
    --kill-versions) value "$1" $# "${2:-}"; KILLV=$2; shift 2 ;;
    --update-wait-min) value "$1" $# "${2:-}"; UPDATE_WAIT_MIN=$2; shift 2 ;;
    --no-l1h) L1H=0; shift ;;
    --out) value "$1" $# "${2:-}"; OUT=$2; shift 2 ;;
    --run) value "$1" $# "${2:-}"; SWEEP_RUN=$2; shift 2 ;;
    --all-running) SWEEP_ALL=1; shift ;;
    -h|--help) usage; exit 0 ;;
    *) echo "run.sh: unknown argument: $1" >&2; usage >&2; exit 2 ;;
  esac
done
[ "$MODE_SET" = 1 ] || { echo 'run.sh: name a mode: offline, owner, l1 or sweep' >&2; usage >&2; exit 2; }
if [ "$MODE" != sweep ] && { [ -n "$SWEEP_RUN" ] || [ "$SWEEP_ALL" = 1 ]; }; then
  echo 'run.sh: --run and --all-running are for sweep only' >&2; exit 2
fi
case $SWEEP_RUN in
  ''|[0-9][0-9][0-9][0-9][0-9][0-9][0-9][0-9]T[0-9][0-9][0-9][0-9][0-9][0-9]Z) ;;
  *) echo "run.sh: --run takes a run id like 20261214T193835Z, not $SWEEP_RUN" >&2; exit 2 ;;
esac
is_uint "$UPDATE_WAIT_MIN" || { echo 'run.sh: --update-wait-min takes a whole number of minutes' >&2; exit 2; }
if [ -n "$OLDER" ] && ! is_ver "$OLDER"; then echo "run.sh: --older takes X.Y.Z, not $OLDER" >&2; exit 2; fi
# shellcheck disable=SC2086 # three words, checked one by one
set -- $KILLV
if [ $# -ne 3 ] || ! is_ver "$1" || ! is_ver "$2" || ! is_ver "$3"; then
  echo "run.sh: --kill-versions takes three X.Y.Z, not \"$KILLV\"" >&2; exit 2
fi
K1=$1 K2=$2 K3=$3

dry() { [ "$DRY" = 1 ]; }
live() { [ "$DRY" != 1 ]; }

# ---- state ------------------------------------------------------------------------

umask 077
TMP=$(mktemp -d /tmp/dds11b.XXXXXX) || exit 1
trap 'rm -rf "$TMP"' EXIT
RUN_ID=$(date -u +%Y%m%dT%H%M%SZ)
SHORT=$(date -u +%m%d%H%M%S)
if dry; then RUN_ID='<run-id>' SHORT='<run>'; fi
P="ddspike11-$SHORT"
if dry || [ "$MODE" = sweep ]; then S11_STATE="$TMP/state"; else S11_STATE="$OUT/runs/$RUN_ID-11b-$MODE"; fi
mkdir -p "$S11_STATE" || exit 1
if live && [ "$MODE" != sweep ]; then S11_RECORD="$S11_STATE/record.txt" S11_MODE=$MODE; fi
HAVE_TTY=0
if live && (: < /dev/tty) 2>/dev/null; then HAVE_TTY=1; fi
CANARY="DDS11CANARY$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')"
QUOTED="it's a value"
MARK1="QUOKKA$(od -An -N2 -tu2 /dev/urandom | tr -d ' ')"
MARK2="WOMBAT$(od -An -N2 -tu2 /dev/urandom | tr -d ' ')"
MARK3="NUMBAT$(od -An -N2 -tu2 /dev/urandom | tr -d ' ')"
if dry; then CANARY='DDS11CANARY<random>' MARK1='QUOKKA<n>' MARK2='WOMBAT<n>' MARK3='NUMBAT<n>'; fi
BROKER="$P-broker"
LATEST='<latest>'
CI_REPO=dd-spike-11b-claudeimage  # claudeimage's build, in this harness's own repository (never Drydock's)
CI_IMAGE="$CI_REPO:<v>-<hash>"     # ensure_ci fills in Drydock's version-and-hash suffix
[ -n "$OLDER" ] || { dry && OLDER='<older>'; }
NORMAL_END=0 ANSWER='' NAME_A='' UUID_A='' AUTH='' S11_SCRUB=''

# ---- output and prompts (as the sibling harness's) ----------------------------------

hdr() { printf '\n== %s  %s\n' "$1" "$2"; }
auto() { printf '   auto: %s\n' "$*"; }
act() { printf '   DO:   %s\n' "$*"; }
info() { printf '         %s\n' "$*"; }
warn() { printf '   !!    %s\n' "$*"; }
die() { warn "$*"; note "stopped: $*"; exit 1; }
result() { rec_set "r.$1" "$2"; live && printf '   => %s %s\n' "$1" "$2"; return 0; }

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
# ask_count QID QUESTION: a whole number, asked again until it is one ("x" gives up).
ask_count() {
  local qid=$1 q=$2 a
  printf '\a   ? [%s] %s (a whole number; x if you cannot tell)\n' "$qid" "$q"
  if dry; then ANSWER=0; return 0; fi
  while :; do
    printf '     answer: '
    IFS= read -r a < /dev/tty || die 'no terminal to read an answer from'
    a=$(typed "$a" | tr -d ' ')
    is_count "$a" && break
    [ "$a" = x ] && break
  done
  ANSWER=$a
  answer "$qid" "$q" "$a"
}
pause_for() {
  printf '\a   wait: %s (Enter when done)\n' "$1"
  dry && return 0
  IFS= read -r _ < /dev/tty || die 'no terminal'
}
# wait_until DESC SECONDS CMD…: CMD every 2 s until it succeeds; Enter gives up (with a terminal).
wait_until() {
  local desc=$1 limit=$2 start
  shift 2
  printf '   wait: %s (up to %s min)\n' "$desc" $(((limit + 59) / 60))
  dry && return 0
  start=$(date +%s)
  while :; do
    if "$@"; then info "done ($(($(date +%s) - start)) s)"; return 0; fi
    if [ $(($(date +%s) - start)) -ge "$limit" ]; then info 'timed out'; return 1; fi
    if [ "$HAVE_TTY" = 1 ] && [ "$MODE" != offline ]; then
      if IFS= read -r -t 2 _ < /dev/tty; then info 'given up'; return 1; fi
    else
      sleep 2
    fi
  done
}

# ---- docker -------------------------------------------------------------------------

mkvol() {
  ours_name "$1" || die "refusing to create a volume named $1"
  docker volume create --label "$LABEL=1" --label "$LABEL.run=$RUN_ID" "$1" > /dev/null || die "docker volume create $1 failed"
}
# mkctr NAME CFG-VOLUME WS-VOLUME [ENV…]: a workspace container in the mode's
# environment: CLAUDE_CONFIG_DIR on its own volume, the broker socket, and
# neither DISABLE_AUTOUPDATER nor CLAUDE_ENV_FILE.
mkctr() {
  local n=$1 cv=$2 wv=$3 e=()
  shift 3
  for x in "$@"; do e+=(-e "$x"); done
  ours_name "$n" || die "refusing to create a container named $n"
  docker run -d --init --name "$n" --hostname "${n#ddspike11-}" \
    --label "$LABEL=1" --label "$LABEL.run=$RUN_ID" \
    -v "$cv:$CFG_IN" -v "$wv:/workspaces" -v "$P-broker:/run/drydock" \
    -e HOME=/home/vscode -e CLAUDE_CONFIG_DIR="$CFG_IN" -e DRYDOCK_BROKER_SOCK=/run/drydock/broker.sock \
    -e PATH="$PATH_IN" -e TERM=xterm-256color -e LANG=C.UTF-8 -e DDS11_DEBUG_DIR="$DEBUG_IN" "${e[@]}" \
    "$IMAGE" sleep infinity > /dev/null || die "docker run $n failed"
}
mkbroker() {
  docker run -d --init --name "$BROKER" --label "$LABEL=1" --label "$LABEL.run=$RUN_ID" \
    -v "$P-broker:/run/drydock" -u vscode -e DDSPIKE11_CANARY="$CANARY" -e DDSPIKE11_QUOTED="$QUOTED" \
    "$IMAGE" socat UNIX-LISTEN:/run/drydock/broker.sock,fork,unlink-early,mode=0666 EXEC:/usr/local/ddspike11/broker-standin \
    > /dev/null || die 'the broker stand-in did not start'
}
dx() { local c=$1; shift; docker exec -u vscode -w "$FOLDER" "$c" "$@"; }
dxh() { local c=$1; shift; docker exec -u vscode -w /home/vscode "$c" "$@"; }
dxr() { local c=$1; shift; docker exec -u 0 -w / "$c" "$@"; }
tm() { local c=$1; shift; dx "$c" tmux "$@"; }

build_images() {
  local ctx=$TMP/ctx
  auto "build the stand-in image $IMAGE: Debian 12, tmux, the Feature's own install.sh (feature/src/drydock, as root, _REMOTE_USER=vscode), then this harness's claude-shim in place of the Feature's claude links (the pinned build out of PATH, as decision 11 has it), drydock-session (the wrapper as decisions 11, 12 and 14 have it), the sibling's standin-claude and broker-standin; users vscode (1000) and node (1001, with content in ~/.local)"
  auto "build claudeimage's image from internal/claudeimage's own Dockerfile text (go run ./claudeimage: Drydock's default base, pinned by digest, and its pinned Claude Code, npm-installed), tagged $CI_IMAGE, never Drydock's own tag: L1's logout runs in it"
  auto "read the latest release ($RELEASES/latest) and the stable one (--older's default)"
  live || return 0
  mkdir -p "$ctx/feature" "$ctx/harness" || die 'no build context'
  cp -R "$REPO/feature/src/drydock/." "$ctx/feature/" || die 'cannot copy the Feature'
  cp "$HERE/claude-shim" "$HERE/drydock-session" "$SIBLING/standin-claude" "$SIBLING/broker-standin" "$ctx/harness/" || die 'cannot copy the harness scripts'
  cp "$HERE/Dockerfile" "$ctx/Dockerfile"
  docker build -q -t "$IMAGE" "$ctx" > "$TMP/build.log" 2>&1 || { tail -n 20 "$TMP/build.log"; die 'docker build failed'; }
  ensure_ci || die 'building claudeimage failed'
  rec_set ver.claudeimage "$CI_IMAGE: $(docker run --rm --label "$LABEL.run=$RUN_ID" --entrypoint claude "$CI_IMAGE" --version 2>&1 | head -n 1)"
  rec_set ver.claude "$(docker run --rm --label "$LABEL.run=$RUN_ID" "$IMAGE" sh -c 'cat /usr/local/drydock/etc/claude-pinned; "$(cat /usr/local/drydock/etc/claude-pinned)" --version' 2>&1 | tr '\n' ' ')"
  rec_set ver.tmux "$(docker run --rm --label "$LABEL.run=$RUN_ID" "$IMAGE" tmux -V 2>&1)"
  rec_set ver.docker "$(docker version -f '{{.Server.Version}}' 2>&1)"
  LATEST=$(curl -fsS "$RELEASES/latest" 2> /dev/null)
  is_ver "$LATEST" || die "could not read the latest release ($LATEST)"
  if [ -z "$OLDER" ]; then
    OLDER=$(curl -fsS "$RELEASES/stable" 2> /dev/null)
    is_ver "$OLDER" || die 'could not read the stable release; give --older'
  fi
  [ "$OLDER" != "$LATEST" ] || die "the stable release is the latest ($LATEST): give --older X.Y.Z, an older release"
  local v
  for v in "$OLDER" "$K1" "$K2" "$K3"; do
    [ "$v" != "$LATEST" ] || die "$v is the latest release: every version this run installs must be older"
    curl -fsS -o /dev/null "$RELEASES/$v/manifest.json" || die "release $v not found ($RELEASES/$v/manifest.json)"
  done
  rec_set ver.latest "$LATEST (older, for the downgrade: $OLDER; killed installs: $K1, $K2, $K3)"
}

# ensure_ci: claudeimage's image as $CI_REPO:<v>-<hash>, the suffix Drydock
# derives from the Dockerfile's own text (go run ./claudeimage -tag), so a
# version or base bump is a new tag and an old build is never reused; built
# from internal/claudeimage's Dockerfile text if it is not here. Never
# Drydock's repository: on a Drydock host that would stand in for the image
# Drydock's own Ensure builds. Sets CI_IMAGE.
ensure_ci() {
  local t
  if [ "$CI_IMAGE" = "$CI_REPO:<v>-<hash>" ]; then
    t=$(cd "$REPO" && go run ./docs/design/spikes/harness-11b-stage2-checks/claudeimage -tag) || return 1
    case $t in drydock-claude:?*) ;; *) echo "unexpected claudeimage tag: $t" >&2; return 1 ;; esac
    CI_IMAGE="$CI_REPO:${t#drydock-claude:}"
  fi
  docker image inspect "$CI_IMAGE" > /dev/null 2>&1 && return 0
  (cd "$REPO" && go run ./docs/design/spikes/harness-11b-stage2-checks/claudeimage > "$TMP/ci.Dockerfile") || return 1
  docker build -q -t "$CI_IMAGE" - < "$TMP/ci.Dockerfile" > "$TMP/ci.log" 2>&1 || { tail -n 20 "$TMP/ci.log" >&2; return 1; }
}

# ---- cleanup (the sibling's rules, plus a logout) -----------------------------------------

# cleanup_run [RUN|all]: a run's containers and volumes: this run's, run
# RUN's, or (all) every run's. In order: End every session (SIGTERM to the
# wrapper) and wait for it; stop the containers, so nothing refreshes a
# login any more; log out every config volume that still holds a credential,
# with claudeimage's build; then remove the containers and volumes. The
# exit trap and `sweep` both run it, so a run killed with SIGKILL and swept
# leaves no login listed either.
cleanup_run() {
  local run=${1:-$RUN_ID} filt c v left='' bad='' outs='' n want lo
  filt="label=$LABEL.run=$run"
  [ "$run" = all ] && filt="label=$LABEL=1"
  for c in $(docker ps -q --filter "$filt" 2> /dev/null); do
    docker exec -u vscode "$c" sh -c 'p=$(tmux display -p -t drydock "#{pane_pid}" 2>/dev/null) && kill -TERM "$p"' > /dev/null 2>&1
  done
  for c in $(docker ps -q --filter "$filt" 2> /dev/null); do
    n=0
    while [ "$n" -lt 30 ] && docker exec -u vscode "$c" tmux has-session -t drydock > /dev/null 2>&1; do sleep 1; n=$((n + 1)); done
  done
  for c in $(docker ps -q --filter "$filt" 2> /dev/null); do
    ours_name "$(docker inspect -f '{{.Name}}' "$c" | sed 's#^/##')" && docker stop -t 10 "$c" > /dev/null 2>&1
  done
  for v in $(docker volume ls -q --filter "$filt" --filter 'name=-cfg' 2> /dev/null); do
    ours_name "$v" || continue
    if ! ensure_ci; then
      outs="$outs; $v: NOT logged out (no claudeimage to log out with): revoke its login by hand"
      continue
    fi
    if [ -n "$(docker run --rm --label "$LABEL=1" -v "$v:/v:ro" --entrypoint sh "$CI_IMAGE" -c 'ls /v/.credentials.json 2>/dev/null')" ]; then
      # The label the volume must carry: the run being cleaned, or, for a
      # sweep of every run, the volume's own (the list filter already held
      # it to this namespace).
      want=$run
      [ "$run" = all ] && want=$(docker volume inspect -f '{{index .Labels "dd-spike-11.run"}}' "$v" 2> /dev/null)
      lo=$(logout_volume "$v" "$want" | scrub | tail -n 1)
      case $lo in
        'NOT done: timed out'*) outs="$outs; $v: NOT logged out ($lo): revoke its login at claude.ai by hand" ;;
        *) outs="$outs; logout of $v: $lo" ;;
      esac
    fi
  done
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
  if [ -z "${left// }" ] && [ -z "$bad" ]; then echo "removed every container and volume$outs"; else echo "LEFT:$bad ${left}$outs"; fi
}
other_runs_running() {
  docker ps --filter "label=$LABEL=1" --format '{{.Label "dd-spike-11.run"}} {{.Names}}' 2> /dev/null |
    awk -v me="$RUN_ID" '$1 != me { if ($1 == "") $1 = "(no run label)"; n[$1] = n[$1] (n[$1] ? "," : "") $2 }
      END { for (r in n) printf "%s (%s) ", r, n[r] }'
}
review_warning() {
  printf '\n!! Read the record before pasting it into the repository. Pane text in it has e-mail\n'
  printf '!! addresses and the account'"'"'s e-mail and organization name scrubbed, but a screen can\n'
  printf '!! show other things that name you (a display name, a session title from your account).\n'
}

# logout_volume VOL [RUN]: claude auth logout on VOL in claudeimage's image,
# as the design's `logout` helper would run it (decision 13): Drydock's uid,
# no capabilities, a read-only root, the volume at the workspaces' own path,
# the environment given whole. Refuses any volume not named as this
# harness's or not labelled with RUN (default: this run).
logout_volume() {
  local v=$1 run=${2:-$RUN_ID}
  ours_name "$v" || { echo "refused: $v is not this harness's"; return 1; }
  if [ -z "$run" ] || [ "$(docker volume inspect -f '{{index .Labels "dd-spike-11.run"}}' "$v" 2> /dev/null)" != "$run" ]; then
    echo "refused: $v is not run ${run:-?}'s"
    return 1
  fi
  helper "$v" auth logout
}
# helper VOL ARG…: claudeimage's claude with the logout helper's flags, bounded.
# `timeout` alone does not bound it: it signals only the docker CLI, which
# passes the signal on and waits, and node as PID 1 ignores a SIGTERM it has
# no handler for (measured: 25 s past a 5 s timeout). So the container gets
# --init, a name this harness's guard admits ($P-logout-<n>), the CLI gets
# `timeout -k`, and a helper still there after the bound is removed by that
# name. A timeout prints "NOT done: timed out after <s> s" and returns 124.
HELPER_TIMEOUT=${DDS11B_HELPER_TIMEOUT:-60} HELPER_KILL=${DDS11B_HELPER_KILL:-10}
helper() {
  local v=$1 name rc
  shift
  ours_name "$v" || { echo "refused: $v is not this harness's"; return 1; }
  name="$P-logout-${BASHPID}-${RANDOM}"
  ours_name "$name" || { echo "refused: no helper name ($name)"; return 1; }
  timeout -k "$HELPER_KILL" "$HELPER_TIMEOUT" docker run --rm --init --name "$name" --label "$LABEL=1" --label "$LABEL.run=$RUN_ID" \
    --read-only --tmpfs /tmp:rw,nosuid,nodev,size=64m --cap-drop ALL --security-opt no-new-privileges \
    --user 1000:1000 --mount "type=volume,source=$v,target=$CFG_IN" --workdir /tmp \
    --env CLAUDE_CONFIG_DIR="$CFG_IN" --env HOME=/tmp --env DISABLE_AUTOUPDATER=1 \
    --entrypoint claude "$CI_IMAGE" "$@" < /dev/null 2>&1
  rc=$?
  if [ "$rc" = 124 ] || [ "$rc" = 137 ]; then
    docker rm -f "$name" > /dev/null 2>&1
    echo "NOT done: timed out after $HELPER_TIMEOUT s (helper $name removed)"
    return 124
  fi
  return "$rc"
}

on_exit() {
  local rc=$? c
  trap '' INT TERM HUP
  if live && [ "$MODE" != sweep ]; then
    [ "$NORMAL_END" = 1 ] || note "the run ended early (exit $rc); cleanup ran from the exit trap"
    hdr C 'Cleanup'
    auto "End every session of this run (SIGTERM to the wrapper) and wait for it; stop its containers; log out every config volume still holding a credential, with claudeimage's build; then remove its containers and volumes (labelled $LABEL.run=$RUN_ID)"
    c=$(cleanup_run)
    rec_set cleanup "$c"
    info "$c"
    rec_set run.finished "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    render_record "$MODE" > "$S11_STATE/record.txt"
    printf '\nThe run record (%s):\n\n' "$S11_STATE/record.txt"
    cat "$S11_STATE/record.txt"
    [ "$MODE" = offline ] || review_warning
  fi
  rm -rf "$TMP"
  exit "$rc"
}

# ================================================================================================
# Shared
# ================================================================================================

preflight() {
  local t
  hdr 0 'Before anything'
  auto 'tools here: docker (a daemon that answers), go, curl, jq, od; and this checkout'"'"'s commit'
  if live; then
    for t in docker go curl jq od; do command -v "$t" > /dev/null 2>&1 || die "$t is not on PATH"; done
    docker info > /dev/null 2>&1 || die 'docker does not answer'
    rec_set run.id "$RUN_ID"
    rec_set run.started "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    rec_set run.commit "$(git -C "$REPO" rev-parse --short HEAD 2> /dev/null || echo unknown)$(git -C "$REPO" diff --quiet HEAD -- "$HERE" "$SIBLING" 2> /dev/null || echo ' (harness modified)')"
  fi
  auto "another run's containers (labelled $LABEL=1, this harness's or the sibling's) running: refuse, naming the run"
  if live; then
    t=$(other_runs_running)
    [ -z "$t" ] || die "another run is running ($t): let it finish, or ./run.sh sweep --run <id>"
  fi
  build_images
  auto "the broker stand-in $BROKER on volume $P-broker: GET-SECRETS answers DDSPIKE11_CANARY (random for the run) and DDSPIKE11_QUOTED (\"$QUOTED\")"
  if live; then
    mkvol "$P-broker"
    mkbroker
  fi
}

# ws_up C [ENV…]: a workspace container on volumes <C>-cfg and <C>-ws, its folder a git repo.
ws_up() {
  local c=$1
  shift
  auto "workspace container $c: config volume $c-cfg at $CFG_IN, workspace volume $c-ws at /workspaces ($FOLDER a git repo with one commit), the broker at /run/drydock; DISABLE_AUTOUPDATER and CLAUDE_ENV_FILE unset${1:+; also $*}"
  live || return 0
  mkvol "$c-cfg"
  mkvol "$c-ws"
  mkctr "$c" "$c-cfg" "$c-ws" "$@"
  dxh "$c" sh -c 'set -e
    mkdir -p /workspaces/ddspike11 '"$DEBUG_IN"'
    cd /workspaces/ddspike11
    [ -d .git ] && exit 0
    git init -q -b main
    git config user.email ddspike11@example.invalid
    git config user.name ddspike11
    echo "Spike 11b scratch workspace" > README
    git add README && git commit -qm init' || die "could not make the workspace folder in $c"
}
rebuild() {
  ours_name "$1" || die "refusing to remove a container named $1"
  docker rm -f "$1" > /dev/null && mkctr "$1" "$1-cfg" "$1-ws"
}

# seed_firstrun C DIR…: offline only. What a first run's human answers leave
# in .claude.json (onboarding done, each DIR trusted), merged in place; no
# credential, ever. Interactive claude then runs signed out.
seed_firstrun() {
  local c=$1
  shift
  dxh "$c" sh -c 'f="$CLAUDE_CONFIG_DIR/.claude.json"; [ -s "$f" ] || echo "{}" > "$f"
    jq ".hasCompletedOnboarding = true | .theme = \"dark\" | reduce \$ARGS.positional[] as \$d (.; .projects[\$d].hasTrustDialogAccepted = true)" "$f" --args "$@" > "$f.s11b" && mv "$f.s11b" "$f"' sh "$@" ||
    die "could not seed the first-run flags in $c"
}

# ---- sessions ----------------------------------------------------------------------------

new_uuid() { dxh "$1" cat /proc/sys/kernel/random/uuid; }
# session_start C UUID NAME [ENV…]: New session / Restart session, by argv:
# tmux new-session … -- drydock-session <uuid> <name>.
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
wversion() { dx "$1" cat "$WSTATE/version" 2> /dev/null | joinl ' / '; }
# last_start C: the wrapper's last "start N MODE version=… which=…" line, less the date.
last_start() { wlog "$1" | grep ' start ' | tail -n 1 | sed 's/^[^ ]* //'; }
pane() { tm "$1" capture-pane -p -J -S -300 -t "${2:-drydock}" 2> /dev/null | scrub; }
registry() { dx "$1" sh -c 'cat "$CLAUDE_CONFIG_DIR/sessions/$1.json" 2>/dev/null' sh "$2"; }
reg_field() { registry "$1" "$2" | jq -r "$3 // empty" 2> /dev/null; }
# reg_since C SINCE-MS: the running claude has a registry row written by a
# process started since then (pids are reused; a SIGKILL leaves its row).
reg_since() {
  local p
  p=$(claude_pid "$1") && [ -n "$p" ] || return 1
  registry "$1" "$p" | jq -e --argjson t "${2:-0}" '(.sessionId // "") != "" and ((.startedAt // $t) >= $t)' > /dev/null 2>&1
}
rc_up() {
  local p
  p=$(claude_pid "$1") && [ -n "$p" ] || return 1
  registry "$1" "$p" | jq -e --argjson t "${2:-0}" '(.bridgeSessionId // "") != "" and ((.startedAt // $t) >= $t)' > /dev/null 2>&1
}
now_ms() { echo $(($(date +%s) * 1000)); }
current_sid() { local p; p=$(claude_pid "$1") && [ -n "$p" ] && reg_field "$1" "$p" .sessionId; }
bridge_id() { local p; p=$(claude_pid "$1") && [ -n "$p" ] && reg_field "$1" "$p" .bridgeSessionId; }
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
# projdir: the folder's project directory name, as Claude Code derives it
# (every character other than a letter or digit a dash).
projdir() { printf '%s\n' "$1" | sed 's/[^A-Za-z0-9]/-/g'; }
# tx_ls C [DIR]: the transcripts in the folder's project directory, newest
# first: "<id> <lines> <entrypoint>" each.
tx_ls() {
  dx "$1" sh -c 'd="$CLAUDE_CONFIG_DIR/projects/$1"; ls -t "$d" 2>/dev/null | grep "\.jsonl$" | while read -r f; do
      printf "%s %s %s\n" "${f%.jsonl}" "$(wc -l < "$d/$f")" "$(grep -o "\"entrypoint\":\"[^\"]*\"" "$d/$f" | head -n 1 | sed "s/.*:\"//; s/\"//")"; done' sh "${2:-$(projdir "$FOLDER")}"
}
tx_file() { dx "$1" sh -c 'ls "$CLAUDE_CONFIG_DIR"/projects/*/"$1".jsonl 2>/dev/null | head -n 1' sh "$2"; }
tx_lines() { local f; f=$(tx_file "$1" "$2"); if [ -n "$f" ]; then dx "$1" wc -l < /dev/null "$f" | awk '{ print $1 }'; else echo 0; fi; }
tx_uuids() { local f; f=$(tx_file "$1" "$2"); [ -n "$f" ] && dx "$1" jq -r '.uuid // empty' "$f" 2> /dev/null; }
# lands C TEXT: the ids of the transcripts (any project directory) holding TEXT.
lands() { dx "$1" sh -c 'grep -lF -- "$1" "$CLAUDE_CONFIG_DIR"/projects/*/*.jsonl 2>/dev/null' sh "$2" | sed 's#.*/##; s#\.jsonl$##' | sort -u | joinl ' '; }
said() {
  local f
  f=$(tx_file "$1" "$2") && [ -n "$f" ] || return 1
  dx "$1" sh -c 'tail -n +"$(($2 + 1))" "$1"' sh "$f" "$3" |
    jq -r 'select(.type == "assistant") | .message.content[]? | select(.type == "text") | .text' 2> /dev/null |
    grep -qF -- "$4"
}
asked() {
  local c=$1 sid=$2 text=$3 marker=$4 secs=$5 from
  from=$(tx_lines "$c" "$sid")
  typeline "$c" "$text"
  wait_until "the answer $marker in $c's transcript" "$secs" said "$c" "$sid" "$from" "$marker"
}
# kill_claude C: SIGKILL the session's claude (the wrapper's crash path).
kill_claude() { local p; p=$(claude_pid "$1"); [ -n "$p" ] && dx "$1" kill -KILL "$p"; }
# started C T0: the wrapper's current claude has a registry row since T0.
started() { reg_since "$1" "$2"; }
auth_json() { dx "$1" timeout 60 claude auth status --json < /dev/null 2> /dev/null; }

# ---- the install -------------------------------------------------------------------------

which_in() { docker exec -u "${2:-vscode}" -e HOME="${3:-/home/vscode}" -w / "$1" drydock-claude-which 2>&1; }
# install_state C [HOME]: the links, the launcher, the volume's versions (name:size@mtime, UTC: the install order)
# its locks and the cache's staging, one line.
install_state() {
  docker exec -u 0 -w / "$1" sh -c 'h=$1; v=$2
    printf "share-link: %s; state-link: %s; launcher: %s; versions: %s; locks: %s; staging: %s\n" \
      "$(readlink "$h/.local/share/claude" 2>/dev/null || { [ -e "$h/.local/share/claude" ] && echo "(not a link)" || echo none; })" \
      "$(readlink "$h/.local/state/claude" 2>/dev/null || { [ -e "$h/.local/state/claude" ] && echo "(not a link)" || echo none; })" \
      "$(readlink "$h/.local/bin/claude" 2>/dev/null || echo none)" \
      "$(cd "$v/share/versions" 2>/dev/null && for f in *; do [ -e "$f" ] && printf "%s:%s@%s " "$f" "$(stat -c %s "$f")" "$(date -u -d "@$(stat -c %Y "$f")" +%H:%M:%S)"; done)" \
      "$(ls -A "$v/state/locks" 2>/dev/null | tr "\n" " ")" \
      "$(ls -A "$h/.cache/claude/staging" 2>/dev/null | tr "\n" " ")"' sh "${2:-/home/vscode}" "$VOL_IN" | sed 's/ ;/;/g; s/ $//'
}
# cfg_snapshot C: every path on the config volume with its type, size, owner and mtime.
cfg_snapshot() { dxr "$1" find "$CFG_IN" -printf '%P %y %s %u %T@\n' | sort; }
installer_current() { dxh "$1" sh -c 'l="$HOME/.local/bin/claude"; [ -L "$l" ] && "$l" --version 2>/dev/null | head -n 1 || echo "no launcher"'; }

# ================================================================================================
# Offline: no account
# ================================================================================================

off_xdg() {
  local i=$1 out
  hdr C1.1 'Check 1: does the native installer honour a setting that names its directories?'
  auto "in $i, as vscode, with HOME=/tmp/xdg/home and XDG_DATA_HOME, XDG_STATE_HOME, XDG_CACHE_HOME, XDG_BIN_HOME each under /tmp/xdg: the pinned build's claude install $OLDER; where everything lands (7.1 is the default's answer: ~/.local)"
  auto 'C1.2: the environment variables the pinned binary names: any CLAUDE_* that could name the installer'"'"'s directories (static, a listing only)'
  live || return 0
  out=$(docker exec -u vscode -w /tmp -e HOME=/tmp/xdg/home -e XDG_DATA_HOME=/tmp/xdg/data -e XDG_STATE_HOME=/tmp/xdg/state \
    -e XDG_CACHE_HOME=/tmp/xdg/cache -e XDG_BIN_HOME=/tmp/xdg/bin "$i" sh -c 'mkdir -p "$HOME"; p=$(cat /usr/local/drydock/etc/claude-pinned)
      timeout 600 "$p" install "$1" < /dev/null > /tmp/xdg.out 2>&1; echo "exit $?"
      find /tmp/xdg \( -type f -o -type l -o -name locks -o -name staging -o -name bin \) -printf "%p " | sed "s/ $//"; echo
      readlink /tmp/xdg/home/.local/bin/claude || echo none' sh "$OLDER")
  evidence C1.1 "$(printf '%s' "$out" | tr '\n' '|')"
  result C1.1 "claude install $OLDER: $(printf '%s\n' "$out" | sed -n 1p); what is there: $(printf '%s\n' "$out" | sed -n 2p); the launcher, \$HOME/.local/bin/claude -> $(printf '%s\n' "$out" | sed -n 3p)"
  dxh "$i" rm -rf /tmp/xdg
  out=$(dxr "$i" sh -c 'grep -aoE "CLAUDE_[A-Z0-9_]*(INSTALL|VERSION|NATIVE|LAUNCHER|BIN|DATA|STATE|LOCAL|PREFIX|HOME)[A-Z0-9_]*" "$(cat /usr/local/drydock/etc/claude-pinned)" | sort -u | tr "\n" " "')
  result C1.2 "the CLAUDE_* names the pinned binary holds that mention install, version, native, launcher, bin, data, state, local, prefix or home: ${out:-none}"
}

off_shim_fresh() {
  local i=$1 a b u t0 found='' n=0
  hdr C1.3 'Check 1: the shim on a fresh volume, run by its owner (vscode, uid 1000)'
  auto "in $i: drydock-claude-which (DRYDOCK_SHIM_TRACE=1), then the links, the volume, and claude --version through the shim"
  auto 'C1.4: the same again: its own links counted as its own, nothing remade'
  if live; then
    a=$(docker exec -u vscode -e DRYDOCK_SHIM_TRACE=1 -w / "$i" drydock-claude-which 2>&1 | joinl ' | ')
    result C1.3 "$a; $(install_state "$i"); claude --version: $(dxh "$i" claude --version 2>&1 | head -n 1)"
    b=$(docker exec -u vscode -e DRYDOCK_SHIM_TRACE=1 -w / "$i" drydock-claude-which 2>&1 | joinl ' | ')
    result C1.4 "$b"
  fi
  hdr C1.5 'Check 1: the auto-updater, run by the fallback build, as the first session'"'"'s start'
  auto "seed the first-run flags in $i's config (onboarding done, $FOLDER trusted; no credential: signed out); New session with the wrapper (drydock-session, real claude through the shim): C2.1's first record"
  auto "then every 10 s for up to $UPDATE_WAIT_MIN min: has a version other than the pinned one landed in the volume ($VOL_IN/share/versions)? Then End session"
  auto 'C1.6: drydock-claude-which, claude --version, and the running binary'"'"'s path (a claude started by the shim: /proc/<pid>/cmdline and exe)'
  auto 'C1.7: a rebuild keeping the volume: the links remade, what the shim runs'
  live || return 0
  seed_firstrun "$i" "$FOLDER"
  u=$(new_uuid "$i")
  t0=$(date +%s)
  session_start "$i" "$u" "$P-i"
  wait_until 'the wrapper'"'"'s first start' 30 eval '[ -n "$(last_start "$i")" ]'
  sleep 3
  rec_set r.C2.1 "from the fallback: the record \"$(wversion "$i")\"; the log: $(last_start "$i")"
  printf '   wait: the auto-updater (up to %s min)\n' "$UPDATE_WAIT_MIN"
  while [ $(($(date +%s) - t0)) -lt $((UPDATE_WAIT_MIN * 60)) ]; do
    found=$(dxh "$i" sh -c 'cd "$1/share/versions" 2>/dev/null && for f in *; do [ -s "$f" ] && [ -x "$f" ] && echo "$f"; done' sh "$VOL_IN" | newest_version)
    [ -n "$found" ] && break
    n=$((n + 1))
    sleep 10
  done
  info "done ($(($(date +%s) - t0)) s): ${found:-nothing landed}"
  evidence C1.5 "the pane at the end of the wait: $(pane "$i" | grep -iE 'update|install|restart' | tail -n 3 | joinl '|')"
  if [ -n "$found" ]; then
    result C1.5 "$found landed $(($(date +%s) - t0)) s after the start, through the links: $(install_state "$i")"
  else
    result C1.5 "NOTHING landed in $UPDATE_WAIT_MIN min: $(install_state "$i")"
  fi
  end_session "$i"
  if [ -z "$found" ]; then
    auto "no auto-update: claude update through the shim instead, so the rest has a version in the volume"
    evidence C1.5 "claude update: $(dxh "$i" timeout 600 claude update < /dev/null 2>&1 | tail -n 3 | joinl '|')"
  fi
  local p cmd exe
  tm "$i" new-session -d -s probe -x 160 -y 40 -c "$FOLDER" -- claude
  sleep 6
  p=$(tm "$i" display -p -t probe '#{pane_pid}')
  cmd=$(dx "$i" sh -c 'tr "\0" " " < /proc/$1/cmdline' sh "$p")
  exe=$(dx "$i" readlink "/proc/$p/exe")
  tm "$i" kill-session -t probe 2> /dev/null
  result C1.6 "which: $(which_in "$i"); claude --version: $(dxh "$i" claude --version 2>&1 | head -n 1); a claude it started runs as: argv \"${cmd% }\", exe $exe; the installer's launcher: $(installer_current "$i")"
  rebuild "$i"
  result C1.7 "before the shim runs: $(install_state "$i"); then which: $(which_in "$i"); after: $(install_state "$i")"
}

# off_resume I: check 3, the wrapper with real claude, signed out (--remote-control is then ignored).
off_resume() {
  local i=$1 o u t0 s s2 s3 st
  hdr C3.1 'Check 3: --session-id given an id already in use'
  auto "in $i (claude: the volume's, through the shim; signed out, so --remote-control is ignored and nothing reaches an account): an older conversation O (New session, a turn, End)"
  auto 'then interactive claude --session-id O (in tmux, kept after exit): its exit status and message; claude -p --session-id O; the control: a fresh id, which runs'
  live && {
    seed_firstrun "$i" "$FOLDER" /tmp/c37
    o=$(new_uuid "$i")
    t0=$(now_ms)
    session_start "$i" "$o" "$P-i"
    wait_until "claude in the session" 60 started "$i" "$t0"
    typeline "$i" "an older conversation $MARK1"
    wait_until "the turn in O's transcript" 30 eval '[ -n "$(lands "$i" "$MARK1")" ]'
    end_session "$i"
    tm "$i" new-session -d -s inuse -x 160 -y 40 -c "$FOLDER" -- sh -c 'claude --session-id "$1"; echo "ddspike11b: exit $?"; sleep 600' sh "$o"
    tm "$i" new-session -d -s fresh -x 160 -y 40 -c "$FOLDER" -- claude --session-id "$(new_uuid "$i")"
    sleep 8
    local pin pfresh pp
    pin=$(pane "$i" inuse | grep -E 'Error|exit|in use' | joinl ' | ')
    pp=$(dx "$i" sh -c 'timeout 60 claude -p --session-id "$1" again < /dev/null 2>&1; echo "exit $?"' sh "$o" | joinl ' | ')
    # Without remain-on-exit a tmux session ends with its program.
    if has_session "$i" fresh; then pfresh='running after 8 s'; else pfresh='NOT running (it exited)'; fi
    result C3.1 "interactive: ${pin:-nothing shown}; -p: $pp; control (a fresh id, interactive): $pfresh"
    tm "$i" kill-session -t inuse 2> /dev/null; tm "$i" kill-session -t fresh 2> /dev/null
  }

  hdr C3.2 'Check 3: New session whose claude dies before its transcript exists (beside O)'
  auto 'New session U; SIGKILL its claude before any turn (no <U>.jsonl); the wrapper'"'"'s run 2: its flag, and the conversation claude opens (the registry'"'"'s local id)'
  auto 'C3.3: a turn, then SIGKILL: run 3'"'"'s flag and what it opens. C3.4: /clear and a turn, then SIGKILL. C3.5: /clear with no turn, then SIGKILL (four crashes in all: under the budget of five)'
  auto 'C3.6: End session, then Restart session with U. C3.7, the control: --continue in a folder with no transcript (/tmp/c37)'
  live || return 0
  u=$(new_uuid "$i")
  t0=$(now_ms)
  session_start "$i" "$u" "$P-i"
  wait_until 'claude in run 1' 60 started "$i" "$t0"
  st="run 1: $(last_start "$i"); <U>.jsonl before the kill: $([ -n "$(tx_file "$i" "$u")" ] && echo exists || echo absent)"
  t0=$(now_ms)
  kill_claude "$i"
  wait_until 'run 2' 60 started "$i" "$t0"
  s=$(current_sid "$i")
  result C3.2 "$st; run 2: $(last_start "$i"); opened: $(opened "$s" "U (the new conversation)=$u" "O (the older one)=$o")"
  typeline "$i" "first turn of U $MARK2"
  wait_until 'the turn in a transcript' 30 eval '[ -n "$(lands "$i" "$MARK2")" ]'
  rec_add r.C3.2 "its first turn landed in $(opened "$(lands "$i" "$MARK2")" "U=$u" "O=$o")"
  t0=$(now_ms)
  kill_claude "$i"
  wait_until 'run 3' 60 started "$i" "$t0"
  s=$(current_sid "$i")
  result C3.3 "run 3: $(last_start "$i"); opened: $(opened "$s" "U, the newest=$u" "O=$o")"
  typeline "$i" '/clear '
  sleep 4
  typeline "$i" "after the clear $MARK3"
  wait_until 'the turn after /clear in a transcript' 30 eval '[ -n "$(lands "$i" "$MARK3")" ]'
  s2=$(lands "$i" "$MARK3")
  t0=$(now_ms)
  kill_claude "$i"
  wait_until 'run 4' 60 started "$i" "$t0"
  s=$(current_sid "$i")
  result C3.4 "after /clear the local id moved to $(opened "$s2" "U (unchanged)=$u")$( [ "$s2" != "$u" ] && echo ' (a new one)'); run 4: $(last_start "$i"); opened: $(opened "$s" "the conversation after /clear, the newest=$s2" "U, before /clear=$u" "O=$o")"
  typeline "$i" '/clear '
  sleep 4
  s3=$(current_sid "$i")
  local f3
  f3=$(tx_file "$i" "$s3")
  t0=$(now_ms)
  kill_claude "$i"
  wait_until 'run 5' 60 started "$i" "$t0"
  s=$(current_sid "$i")
  result C3.5 "after /clear (no turn) the local id: $(opened "$s3" "unchanged=$s2")$( [ "$s3" != "$s2" ] && echo " (new), its transcript $([ -n "$f3" ] && echo exists || echo absent)"); run 5: $(last_start "$i"); opened: $(opened "$s" "the cleared one, no turn=$s3" "the conversation before this /clear=$s2" "U=$u" "O=$o")"
  evidence C3.5 "transcripts, newest first: $(tx_ls "$i" | joinl ' | ')"
  local before ended
  before=$(current_sid "$i")
  end_session "$i"
  ended=$(wstate "$i")
  t0=$(now_ms)
  session_start "$i" "$u" "$P-i"
  wait_until 'Restart session' 60 started "$i" "$t0"
  s=$(current_sid "$i")
  result C3.6 "End: state $ended; Restart: $(last_start "$i"); opened: $(opened "$s" "the one running at End=$before" "U=$u" "O=$o")"
  end_session "$i"
  evidence C3.6 "the wrapper's log: $(wlog "$i" | sed 's/^[^ ]* //' | joinl ' | ')"
  dx "$i" mkdir -p /tmp/c37
  tm "$i" new-session -d -s c37 -x 160 -y 40 -c /tmp/c37 -- sh -c 'claude --continue; echo "ddspike11b: exit $?"; sleep 600'
  sleep 8
  result C3.7 "interactive: $(pane "$i" c37 | grep -iE 'conversation|exit|error' | joinl ' | '); -p: $(docker exec -u vscode -w /tmp/c37 "$i" sh -c 'timeout 60 claude -p --continue x < /dev/null 2>&1; echo "exit $?"' | joinl ' | ')"
  tm "$i" kill-session -t c37 2> /dev/null
  # For check 4: the ids so far.
  rec_set k.o "$o"; rec_set k.u "$u"; rec_set k.last "$before"
}

off_newest() {
  local i=$1 u t0 s last p1 wt w1
  hdr C4.1 'Check 4: what "newest" picks beside other transcripts'
  auto "claude -p in $FOLDER (a laptop one-off), after the session's last turn; then Restart session: which conversation --continue opens"
  auto 'C4.2: the transcripts'"'"' entrypoint field (the session'"'"'s against claude -p'"'"'s)'
  auto "C4.3: a git worktree of the folder ($FOLDER/.claude/worktrees/wt, as a sub-agent's), claude -p in it: its project directory; Restart session in the folder: what --continue opens"
  auto 'C4.4: touch an older transcript (O'"'"'s), Restart session: what --continue opens'
  auto "C4.6: an interactive claude in $FOLDER (a laptop one-off in VS Code's terminal), a turn, /exit; Restart session: what --continue opens"
  auto 'C4.7: C4.1 again: a turn in the session, End, a fresh claude -p, checked to be the newest file; Restart session: what --continue opens'
  live || return 0
  u=$(rec_get k.u) last=$(rec_get k.last)
  dx "$i" sh -c 'timeout 60 claude -p "a laptop one-off $1" < /dev/null > /dev/null 2>&1' sh "$MARK1-p"
  p1=$(lands "$i" "$MARK1-p")
  local newest
  newest=$(tx_ls "$i" | head -n 1)
  t0=$(now_ms)
  session_start "$i" "$u" "$P-i"
  wait_until 'Restart session' 60 started "$i" "$t0"
  s=$(current_sid "$i")
  result C4.1 "claude -p wrote $p1 in the folder's project directory ($(projdir "$FOLDER")); the newest file before the restart: $newest; Restart: $(last_start "$i"); opened: $(opened "$s" "the claude -p one-off, the newest file=$p1" "the session's last conversation=$last")"
  end_session "$i"
  result C4.2 "newest first, \"<id> <lines> <entrypoint>\": $(tx_ls "$i" | joinl ' | ')"
  dx "$i" sh -c 'git worktree add -q -b worktree-wt .claude/worktrees/wt 2>&1' > /dev/null
  wt=$FOLDER/.claude/worktrees/wt
  seed_firstrun "$i" "$wt"
  docker exec -u vscode -w "$wt" "$i" sh -c 'timeout 60 claude -p "in a worktree $1" < /dev/null > /dev/null 2>&1' sh "$MARK2-wt"
  w1=$(dx "$i" sh -c 'grep -lF -- "$1" "$CLAUDE_CONFIG_DIR"/projects/*/*.jsonl 2>/dev/null' sh "$MARK2-wt" | sed "s#$CFG_IN/projects/##" | joinl ' ')
  t0=$(now_ms)
  session_start "$i" "$u" "$P-i"
  wait_until 'Restart session' 60 started "$i" "$t0"
  s=$(current_sid "$i")
  result C4.3 "its transcript: ${w1:-none found} (the folder's own directory: $(projdir "$FOLDER")); Restart in the folder: opened: $(opened "$s" "the worktree's one-off=$(basename "${w1%.jsonl}" 2> /dev/null)" "the folder's claude -p one-off=$p1" "the session's last conversation=$last")"
  end_session "$i"
  dx "$i" sh -c 'touch "$CLAUDE_CONFIG_DIR/projects/$1/$2.jsonl"' sh "$(projdir "$FOLDER")" "$(rec_get k.o)"
  t0=$(now_ms)
  session_start "$i" "$u" "$P-i"
  wait_until 'Restart session' 60 started "$i" "$t0"
  s=$(current_sid "$i")
  result C4.4 "O's transcript touched (its mtime now the newest, its content unchanged); Restart: opened: $(opened "$s" "O, the touched one=$(rec_get k.o)" "the newest by content=$p1" "the session's last=$last")"
  last=$s
  end_session "$i"
  tm "$i" new-session -d -s oneoff -x 160 -y 40 -c "$FOLDER" -- claude
  sleep 6
  typeline "$i" "an interactive one-off $MARK2-io" oneoff
  wait_until 'the one-off'"'"'s turn' 30 eval '[ -n "$(lands "$i" "$MARK2-io")" ]'
  w1=$(lands "$i" "$MARK2-io")
  typeline "$i" '/exit ' oneoff
  sleep 3
  tm "$i" kill-session -t oneoff 2> /dev/null
  t0=$(now_ms)
  session_start "$i" "$u" "$P-i"
  wait_until 'Restart session' 60 started "$i" "$t0"
  s=$(current_sid "$i")
  result C4.6 "the one-off wrote $w1 ($(tx_ls "$i" | grep "^$w1 " | awk '{ print $3 }')); Restart: opened: $(opened "$s" "the interactive one-off=$w1" "the session's last=$last")"
  # C4.7: C4.1 again. A turn in the session makes its conversation the
  # newest; End; then a fresh claude -p, which must be the newest file
  # before the restart, or the row says so.
  last=$s
  typeline "$i" "a turn before the second one-off $MARK3-s"
  wait_until 'the session'"'"'s turn' 30 eval '[ -n "$(lands "$i" "$MARK3-s")" ]'
  end_session "$i"
  sleep 1
  dx "$i" sh -c 'timeout 60 claude -p "a second laptop one-off $1" < /dev/null > /dev/null 2>&1' sh "$MARK3-p"
  p1=$(lands "$i" "$MARK3-p")
  newest=$(tx_ls "$i" | head -n 1)
  t0=$(now_ms)
  session_start "$i" "$u" "$P-i"
  wait_until 'Restart session' 60 started "$i" "$t0"
  s=$(current_sid "$i")
  result C4.7 "after a turn in the session ($last), End, then claude -p ($p1): the newest file before the restart $([ "${newest%% *}" = "$p1" ] && echo "was the claude -p one ($newest)" || echo "was NOT the claude -p one ($newest): this repeat tests nothing"); Restart: opened: $(opened "$s" "the claude -p one-off, the newest file=$p1" "the session's last conversation=$last")"
  end_session "$i"
  evidence C4.4 "every project directory: $(dx "$i" sh -c 'ls "$CLAUDE_CONFIG_DIR/projects"' | joinl ' ')"
}

# off_update I: C1.8-C1.11 and C2.2-C2.3: a downgrade, an update beside a
# running session, the shim's choice against the installer's, the volume path.
off_update() {
  local i=$1 u t0 p0 p1 exe0 exe1 out s
  hdr C1.8 'Check 1: a downgrade through the shim, then an update beside a running session (check 2)'
  auto "in $i: claude install $OLDER (through the shim, so the volume's newest build runs it): the launcher, the versions kept, which"
  auto "C2.2: Restart session (the wrapper): its record; then claude update in a second exec (C1.10: the shim runs $OLDER by its versions/ link), with the session running: the session's claude (pid, exe) and whether it still takes a turn"
  auto 'C2.3: SIGKILL claude: the wrapper'"'"'s next start and its record'
  auto "C1.9: claude install $OLDER again, then a rebuild: the shim's choice against the installer's current (the launcher's version before the rebuild)"
  auto "C1.11: claude install $OLDER again, then $VOL_IN/share/versions/$OLDER update, by the volume's own path"
  live || return 0
  out=$(dxh "$i" timeout 600 claude install "$OLDER" < /dev/null 2>&1 | grep -v '^$' | tail -n 2 | joinl '|')
  result C1.8 "claude install $OLDER: $out; $(install_state "$i"); the installer's current: $(installer_current "$i"); which: $(which_in "$i")"
  u=$(rec_get k.u)
  t0=$(now_ms)
  session_start "$i" "$u" "$P-i"
  wait_until 'Restart session' 60 started "$i" "$t0"
  p0=$(claude_pid "$i")
  exe0=$(dx "$i" readlink "/proc/$p0/exe")
  rec_set r.C2.2 "the session started: \"$(wversion "$i")\", pid $p0, exe $exe0"
  out=$(dxh "$i" timeout 600 claude update < /dev/null 2>&1 | grep -v '^$' | tail -n 3 | joinl '|')
  result C1.10 "claude update (the shim ran $OLDER by $(which_in "$i" | awk '{ print $3 }' | sed 's#/[^/]*$##')/…): $out; $(install_state "$i"); which: $(which_in "$i")"
  p1=$(claude_pid "$i")
  exe1=$(dx "$i" readlink "/proc/$p1/exe" 2> /dev/null)
  typeline "$i" "after the update $MARK3-u"
  wait_until 'a turn in the running session' 30 eval '[ -n "$(lands "$i" "$MARK3-u")" ]'
  s=$(lands "$i" "$MARK3-u")
  rec_add r.C2.2 "after the update: claude $([ "$p0" = "$p1" ] && echo "the same process ($p1)" || echo "a DIFFERENT process ($p0 -> ${p1:-none})"), exe $exe1; a turn typed after it $([ -n "$s" ] && echo "landed ($s)" || echo 'did NOT land')"
  t0=$(now_ms)
  kill_claude "$i"
  wait_until 'the next start' 60 started "$i" "$t0"
  result C2.3 "$(last_start "$i"); the record \"$(wversion "$i")\""
  end_session "$i"
  rec_add r.C2.1 "from the volume (C2.3): \"$(wversion "$i")\""
  dxh "$i" timeout 600 claude install "$OLDER" < /dev/null > /dev/null 2>&1
  out="before: the installer's current $(installer_current "$i"), $(install_state "$i")"
  rebuild "$i"
  result C1.9 "$out; after the rebuild, which: $(which_in "$i") ($(install_state "$i" | sed 's/; locks.*//'))"
  dxh "$i" timeout 600 claude install "$OLDER" < /dev/null > /dev/null 2>&1
  out=$(dxh "$i" timeout 600 "$VOL_IN/share/versions/$OLDER" update < /dev/null 2>&1 | grep -v '^$' | tail -n 3 | joinl '|')
  result C1.11 "launcher before: $OLDER; $VOL_IN/share/versions/$OLDER update: $out; $(install_state "$i"); which: $(which_in "$i")"
  dxh "$i" timeout 600 claude update < /dev/null > /dev/null 2>&1
}

# kill_install C VERSION: claude install VERSION through the shim, SIGKILLed
# once its download is under way (its own staging entry, or its .tmp file in
# versions/).
kill_install() {
  local c=$1 v=$2 n=0 seen=''
  dxh "$c" rm -f /tmp/kill.pid
  docker exec -d -u vscode -w /home/vscode "$c" sh -c 'echo $$ > /tmp/kill.pid; exec claude install "$1" > /tmp/kill.out 2>&1' sh "$v"
  while [ "$n" -lt 300 ]; do
    seen=$(dxh "$c" sh -c 'ls -A "$HOME/.cache/claude/staging" 2>/dev/null | grep -F "$2."; ls -A "$1/share/versions" 2>/dev/null | grep -F "$2.tmp."' sh "$VOL_IN" "$v" | head -n 1)
    [ -n "$seen" ] && break
    dxh "$c" sh -c 'kill -0 "$(cat /tmp/kill.pid)" 2>/dev/null' || { echo "finished before a kill (nothing seen under way)"; return 1; }
    n=$((n + 1))
    sleep 0.2
  done
  dxh "$c" sh -c 'kill -KILL "$(cat /tmp/kill.pid)"'
  sleep 1
  echo "killed with $seen under way"
}
# locks_held C LOCKS-DIR CMD…: CMD (a claude) run 15 s in a tmux session,
# then SIGKILLed: the version locks in LOCKS-DIR while it ran ("name{pid}"),
# and after. Its pid goes to $TMP/lock.pid.
locks_held() {
  local c=$1 d=$2 p l0 l1
  shift 2
  tm "$c" new-session -d -s lk -x 160 -y 40 -c "$FOLDER" -- "$@"
  sleep 15
  p=$(tm "$c" display -p -t lk '#{pane_pid}')
  echo "$p" > "$TMP/lock.pid"
  l0=$(dxh "$c" sh -c 'cd "$1" 2>/dev/null && for f in *; do [ -f "$f" ] && printf "%s{pid %s} " "$f" "$(jq -r .pid "$f" 2>/dev/null)"; done' sh "$d")
  dx "$c" kill -KILL "$p"
  sleep 1
  tm "$c" kill-session -t lk 2> /dev/null
  l1=$(dxh "$c" sh -c 'ls -A "$1" 2>/dev/null | tr "\n" " "' sh "$d")
  echo "a running claude (pid $p) held: ${l0:-none}; after its SIGKILL: ${l1:-none}"
}
retry_install() { dxh "$1" sh -c 'timeout 600 claude install "$1" < /dev/null > /tmp/retry.out 2>&1; s=$?; echo "exit $s: $(grep -v "^$" /tmp/retry.out | tail -n 1)"' sh "$2"; }

off_locks() {
  local i=$1 k out lk
  hdr C1.12 'Check 1: the installer'"'"'s locks and leftovers, persisted in state/ and share/ on the volume'
  auto "in $i: a claude started by the shim, 15 s, then SIGKILLed: the version locks it held in $VOL_IN/state/locks; then claude install $K1 SIGKILLed once its download is under way: what both leave"
  auto "C1.13: claude install $K1 again at once; C1.16: drydock-claude-which beside the leftovers"
  auto "C1.14: claude install $K2 killed the same way, docker restart, claude install $K2"
  auto "C1.15: claude install $K3 killed the same way, a rebuild keeping the volume, claude install $K3"
  auto "C1.23 and C1.24, C1.12's cause isolated: the same version as C1.12, in the same container, from the same folder, for 15 s, first in the installer's default layout (a scratch HOME on the container's filesystem: no link, no XDG), then with XDG_DATA_HOME/XDG_STATE_HOME naming a directory on the volume (no link): the locks each holds"
  live || return 0
  local sv
  sv=$(which_in "$i" | awk '{ print $2 }')
  lk=$(locks_held "$i" "$VOL_IN/state/locks" claude)
  k=$(kill_install "$i" "$K1")
  result C1.12 "the shim ran $sv: $lk; claude install $K1: $k; left: $(install_state "$i")"
  off_lockcause "$i" "$sv"
  result C1.16 "beside them, which: $(which_in "$i")"
  out=$(retry_install "$i" "$K1")
  result C1.13 "claude install $K1: $out; after: $(install_state "$i")"
  k=$(kill_install "$i" "$K2")
  out="claude install $K2: $k; left: $(install_state "$i")"
  docker restart -t 5 "$i" > /dev/null
  result C1.14 "$out; after docker restart, claude install $K2: $(retry_install "$i" "$K2"); after: $(install_state "$i")"
  k=$(kill_install "$i" "$K3")
  out="claude install $K3: $k; left: $(install_state "$i")"
  rebuild "$i"
  result C1.15 "$out; after the rebuild, claude install $K3: $(retry_install "$i" "$K3"); after: $(install_state "$i")"
}

# off_lockcause I VERSION: C1.23 and C1.24. C1.12's conditions but the
# layout: VERSION (the one the shim ran there, so whether an update is due is
# the same), container I, the workspace folder, 15 s. The pinned build
# installs VERSION into each layout first.
off_lockcause() {
  local i=$1 v=$2 d=/tmp/dl x="$CFG_IN/xdg2"
  docker exec -u vscode -w /home/vscode -e HOME="$d" "$i" sh -c 'mkdir -p "$HOME"; timeout 600 "$(cat /usr/local/drydock/etc/claude-pinned)" install "$1" < /dev/null > /dev/null 2>&1' sh "$v"
  result C1.23 "default layout (HOME=$d, $d/.local/share/claude a directory): $(locks_held "$i" "$d/.local/state/claude/locks" env HOME="$d" "$d/.local/share/claude/versions/$v")"
  docker exec -u vscode -w /home/vscode -e XDG_DATA_HOME="$x/data" -e XDG_STATE_HOME="$x/state" "$i" sh -c 'timeout 600 "$(cat /usr/local/drydock/etc/claude-pinned)" install "$1" < /dev/null > /dev/null 2>&1' sh "$v"
  result C1.24 "XDG naming $x on the volume: $(locks_held "$i" "$x/state/claude/locks" env XDG_DATA_HOME="$x/data" XDG_STATE_HOME="$x/state" "$x/data/claude/versions/$v")"
  dxh "$i" rm -rf "$d" "$x"
}

# off_lockctl R: C1.22, the control of C1.12's locks: the same installer
# with XDG_DATA_HOME and XDG_STATE_HOME naming directories on the volume
# directly, so the running binary's path is its install path, with no link.
off_lockctl() {
  local r=$1 x="$CFG_IN/xdg" lk pid alive out v
  hdr C1.22 'Check 1, a control: the version locks when the binary runs at its install path (XDG naming the volume, no link)'
  auto "in $r, as vscode, XDG_DATA_HOME=$x/data and XDG_STATE_HOME=$x/state: the pinned build installs $OLDER there; that version, run by its own path for 15 s, then SIGKILLed: its locks, and after"
  auto 'then a rebuild keeping the volume; a process started on the stale lock'"'"'s pid (on purpose); claude install --force of the locked version, then claude update, both with the same XDG: what the stale lock does'
  live || return 0
  docker exec -u vscode -w /home/vscode -e XDG_DATA_HOME="$x/data" -e XDG_STATE_HOME="$x/state" "$r" sh -c 'timeout 600 "$(cat /usr/local/drydock/etc/claude-pinned)" install "$1" < /dev/null > /dev/null 2>&1' sh "$OLDER"
  seed_firstrun "$r" "$FOLDER"
  lk=$(locks_held "$r" "$x/state/claude/locks" env XDG_DATA_HOME="$x/data" XDG_STATE_HOME="$x/state" "$x/data/claude/versions/$OLDER")
  pid=$(cat "$TMP/lock.pid")
  v=$(dxh "$r" sh -c 'ls "$1" 2>/dev/null' sh "$x/state/claude/locks" | sed -n 's/^\([0-9]*\.[0-9]*\.[0-9]*\).*/\1/p' | head -n 1)
  rebuild "$r"
  alive=$(dxh "$r" sh -c 'n=0; while [ "$n" -lt 40000 ]; do sleep 900 & p=$!; [ "$p" -eq "$1" ] && { echo "pid $p alive again (a sleep)"; exit 0; }; kill "$p"; [ "$p" -gt "$1" ] && { echo "pid $1 passed without a hit"; exit 0; }; n=$((n + 1)); done; echo "pid $1 not reached"' sh "${pid:-0}")
  out="$lk; after the rebuild: $alive; locks: $(dxh "$r" sh -c 'ls -A "$1" 2>/dev/null | tr "\n" " "' sh "$x/state/claude/locks")"
  if [ -n "$v" ]; then
    out="$out; claude install $v --force: $(docker exec -u vscode -w /home/vscode -e XDG_DATA_HOME="$x/data" -e XDG_STATE_HOME="$x/state" "$r" sh -c 'timeout 600 "$2/data/claude/versions/$1" install "$1" --force < /dev/null > /tmp/f.out 2>&1; echo "exit $?: $(grep -v "^$" /tmp/f.out | tail -n 1)"' sh "$v" "$x")"
  else
    out="$out; no lock to test"
  fi
  out="$out; claude update: $(docker exec -u vscode -w /home/vscode -e XDG_DATA_HOME="$x/data" -e XDG_STATE_HOME="$x/state" "$r" sh -c 'timeout 600 "$2/data/claude/versions/$1" update < /dev/null > /tmp/u.out 2>&1; echo "exit $?: $(grep -v "^$" /tmp/u.out | tail -n 1)"' sh "$OLDER" "$x"); locks after: $(dxh "$r" sh -c 'ls -A "$1" 2>/dev/null | tr "\n" " "' sh "$x/state/claude/locks")"
  result C1.22 "$out"
}


off_guards() {
  local i=$1 s0 s1 out
  hdr C1.17 'Check 1: the shim'"'"'s uid guard'
  auto "in $i: drydock-claude-which and claude --version as root (HOME=/root), the config volume's full listing before and after, and whether /root/.local/share/claude was made; the control is C1.3 (the owner made both links)"
  auto 'C1.18: the same as node (uid 1001, HOME=/home/node), who does not own the volume'
  live || return 0
  s0=$(cfg_snapshot "$i")
  out=$(docker exec -u 0 -e HOME=/root -w / "$i" sh -c 'drydock-claude-which; ls -d /root/.local/share/claude /root/.local/state/claude 2>&1' | joinl ' | ')
  s1=$(cfg_snapshot "$i")
  result C1.17 "$out; the volume $([ "$s0" = "$s1" ] && echo 'unchanged (every path, size, owner, mtime)' || echo "CHANGED: $(diff <(printf '%s\n' "$s0") <(printf '%s\n' "$s1") | grep '^[<>]' | head -n 5 | joinl ' | ')"); claude --version as root: $(docker exec -u 0 -e HOME=/root -w / "$i" claude --version 2>&1 | head -n 1)"
  s0=$(cfg_snapshot "$i")
  out=$(docker exec -u node -e HOME=/home/node -w / "$i" sh -c 'drydock-claude-which; ls -d /home/node/.local/share/claude 2>&1' | joinl ' | ')
  s1=$(cfg_snapshot "$i")
  result C1.18 "$out; the volume $([ "$s0" = "$s1" ] && echo 'unchanged' || echo "CHANGED: $(diff <(printf '%s\n' "$s0") <(printf '%s\n' "$s1") | grep '^[<>]' | head -n 5 | joinl ' | ')")"
}

off_race() {
  local r=$1 out tc
  hdr C1.19 'Check 1: eight first runs at once'
  auto "in a fresh container $r: eight drydock-claude-which at once as vscode, DRYDOCK_SHIM_TRACE=1 and DRYDOCK_SHIM_RACE_SLEEP=1 (every run passes the check before any ln, so seven must meet EEXIST); then the links and the volume (no link made inside the volume: share/share, state/state)"
  auto 'C1.20: as vscode with a scratch HOME whose ~/.local/share/claude is a directory, then one whose link points elsewhere: what runs, what is left as it was'
  live || return 0
  out=$(dxh "$r" sh -c 'i=0; while [ $i -lt 8 ]; do (DRYDOCK_SHIM_TRACE=1 DRYDOCK_SHIM_RACE_SLEEP=1 drydock-claude-which > /tmp/race.$i 2> /tmp/race.$i.err; echo $? > /tmp/race.$i.rc) & i=$((i + 1)); done; wait
    cat /tmp/race.*.rc | sort | uniq -c | tr "\n" " "; echo; cat /tmp/race.[0-7] | sort | uniq -c | tr "\n" " "; echo; cat /tmp/race.*.err')
  tc=$(printf '%s\n' "$out" | tail -n +3 | trace_counts)
  result C1.19 "exit statuses: $(printf '%s\n' "$out" | sed -n 1p); outputs: $(printf '%s\n' "$out" | sed -n 2p); the links: $tc; $(install_state "$r" | sed 's/; launcher.*//'); inside the volume: $(dxh "$r" sh -c 'ls -A "$1/share" "$1/state" 2>&1' sh "$VOL_IN" | joinl ' ')"
  out=$(dxh "$r" sh -c 'mkdir -p /tmp/hd/.local/share/claude /tmp/hl/.local/share /tmp/elsewhere; ln -s /tmp/elsewhere /tmp/hl/.local/share/claude
    echo "a directory: $(HOME=/tmp/hd drydock-claude-which), left: $(ls -ld /tmp/hd/.local/share/claude | cut -c1)";
    echo "a link elsewhere: $(HOME=/tmp/hl drydock-claude-which), left: $(readlink /tmp/hl/.local/share/claude)"' | joinl ' | ')
  result C1.20 "$out"
}

off_node() {
  local n=$1 b a out
  hdr C1.21 'Check 1: a remote user other than vscode (node, uid 1001), whose image has content in ~/.local'
  auto "a fresh container $n, its config volume made node's (chown by root, as Drydock makes it its uid's); as node, HOME=/home/node: drydock-claude-which, claude install $OLDER through the shim, which again; ~/.local before and after"
  live || return 0
  dxr "$n" chown 1001:1001 "$CFG_IN"
  b=$(docker exec -u node -w / "$n" sh -c 'cd /home/node/.local && find . -printf "%p:%y " | sort')
  out=$(docker exec -u node -e HOME=/home/node -w /home/node "$n" sh -c 'drydock-claude-which; timeout 600 claude install "$1" < /dev/null 2>&1 | grep -v "^$" | tail -n 1; drydock-claude-which; claude --version' sh "$OLDER" | joinl ' | ')
  a=$(docker exec -u node -w / "$n" sh -c 'cd /home/node/.local && find . -printf "%p:%y " | sort')
  result C1.21 "$out; $(install_state "$n" /home/node); ~/.local's image content $(for x in ./bin/image-tool:f ./share/pipx/image-data:f; do case " $a " in *" $x "*) ;; *) printf 'LOST %s ' "$x" ;; esac; done | grep . || echo 'all kept') (before: $b; after: $a); vscode in this container: $(which_in "$n")"
}

off_l1h() {
  local h=$1 m out ctl
  hdr L1h.0 'L1h, signed out: does claudeimage'"'"'s logout run a hook or an apiKeyHelper from the config?'
  auto "a scratch config volume $h-cfg (no login), seeded with a SessionStart hook, a SessionEnd hook and an apiKeyHelper, each leaving a marker in \$CLAUDE_CONFIG_DIR/l1h/"
  auto "claude auth logout in claudeimage's image with the helper's flags (Drydock's uid, --cap-drop ALL, read-only root, the volume at $CFG_IN, the environment given whole): the markers it leaves"
  auto 'the control: claude -p in the same image with the same flags and config: it must leave each marker, or a missing one reads inconclusive'
  live || return 0
  mkvol "$h-cfg"
  docker run --rm --label "$LABEL.run=$RUN_ID" -v "$h-cfg:$CFG_IN" "$IMAGE" chown 1000:1000 "$CFG_IN"
  l1h_seed_vol "$h-cfg"
  out=$(logout_volume "$h-cfg" | tail -n 1)
  m=$(l1h_markers "$h-cfg")
  l1h_clear "$h-cfg"
  helper "$h-cfg" -p 'x' > /dev/null
  ctl=$(l1h_markers "$h-cfg")
  result L1h.0 "logout: \"$out\"; markers after it: ${m:-none}; after the control: ${ctl:-none}; $(l1h_verdicts "$ctl" "$m")"
}

offline_main() {
  local i="$P-i" r="$P-r" n="$P-n"
  preflight
  ws_up "$i"
  off_xdg "$i"
  off_shim_fresh "$i"
  off_resume "$i"
  off_newest "$i"
  off_update "$i"
  off_locks "$i"
  off_guards "$i"
  ws_up "$r"
  off_race "$r"
  off_lockctl "$r"
  ws_up "$n"
  off_node "$n"
  off_l1h "$P-h"
}

# ---- L1h's markers -----------------------------------------------------------------------

L1H_MARKERS='SessionStart SessionEnd apiKeyHelper'
# l1h_seed_vol VOL: hooks and an apiKeyHelper that each leave a marker.
l1h_seed_vol() {
  docker run --rm --label "$LABEL.run=$RUN_ID" -u 1000:1000 -v "$1:$CFG_IN" -e CLAUDE_CONFIG_DIR="$CFG_IN" "$IMAGE" sh -c 'set -e
    c=$CLAUDE_CONFIG_DIR; mkdir -p "$c/l1h"; rm -f "$c/l1h/"*
    printf "#!/bin/sh\n: > \"\$CLAUDE_CONFIG_DIR/l1h/apiKeyHelper\"\n" > "$c/l1h-apikeyhelper"; chmod 755 "$c/l1h-apikeyhelper"
    s="$c/settings.json"; [ -s "$s" ] || echo "{}" > "$s"
    jq --arg m "$c/l1h" --arg k "$c/l1h-apikeyhelper" ".apiKeyHelper = \$k | .hooks.SessionStart = [{hooks: [{type: \"command\", command: (\"touch \" + \$m + \"/SessionStart\")}]}] | .hooks.SessionEnd = [{hooks: [{type: \"command\", command: (\"touch \" + \$m + \"/SessionEnd\")}]}]" "$s" > "$s.s11b" && mv "$s.s11b" "$s"'
}
l1h_markers() { docker run --rm --label "$LABEL.run=$RUN_ID" -v "$1:/v:ro" "$IMAGE" sh -c 'ls /v/l1h 2>/dev/null | tr "\n" " "' | sed 's/ $//'; }
l1h_clear() { docker run --rm --label "$LABEL.run=$RUN_ID" -u 1000:1000 -v "$1:/v" "$IMAGE" sh -c 'rm -f /v/l1h/*'; }
# l1h_verdicts CONTROL-MARKERS LOGOUT-MARKERS: one verdict per marker.
l1h_verdicts() {
  local k c l out=''
  for k in $L1H_MARKERS; do
    case " $1 " in *" $k "*) c=y ;; *) c=n ;; esac
    case " $2 " in *" $k "*) l=y ;; *) l=n ;; esac
    out="$out${out:+; }$k: $(marker_verdict "$k" "$c" "$l")"
  done
  printf '%s\n' "$out"
}

# ================================================================================================
# The owner's run
# ================================================================================================

sign_in() {
  local c=$1 k=$2 a
  auto "in $c: tmux new-session -d -s signin -c $FOLDER -- claude (plain interactive claude, the Feature's: the shim, which runs the pinned build on a fresh volume)"
  act "This terminal now attaches to it. Go through whatever claude shows: the theme, the login (open the URL, sign in to your Anthropic account, paste the code back), the folder trust. Choose your Claude subscription, never a Console (API key) login. Then type /exit."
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
  info "sign-in session in $c ended ($k)"
}
# check_signin C: auth status in C. Adds the account's e-mail and
# organization name to S11_SCRUB and sets AUTH (loggedIn, authMethod,
# whether orgId is there), both in THIS shell: never call it inside $(…),
# where they would die with the subshell and nothing would be scrubbed (as
# the sibling sets S11_SCRUB). True when the New session gate opens.
check_signin() {
  local j
  j=$(auth_json "$1")
  S11_SCRUB=$(printf '%s\n%s\n' "${S11_SCRUB:-}" "$(printf '%s' "$j" | jq -r '.email // empty, .orgName // empty' 2> /dev/null)" | grep . | sort -u)
  AUTH=$(printf '%s' "$j" | auth_summary)
  gate_open <<< "$j"
}

owner_l1() {
  local l="$P-l" b s o st m ctl out x
  hdr L1.1 'L1, first: does claude auth logout remove a login server-side?'
  act 'In a browser, open claude.ai, then Settings, and find where it lists Claude Code logins (devices or sessions): the page Spike 11 counted 17 on.'
  ask_count QL1.1 'How many Claude Code logins does it list now, before the sign-in?'
  b=$ANSWER
  result L1.1 "$b"
  ws_up "$l"
  sign_in "$l" L1
  auto "$l: auth status (loggedIn, authMethod, orgId present): the sign-in must open the gate"
  if live; then
    check_signin "$l" || warn "the gate is not open in $l: $AUTH"
    evidence L1.2 "auth status after the sign-in: $AUTH"
  fi
  act 'Reload that claude.ai page.'
  ask_count QL1.2 'How many does it list now, after the sign-in? (the control: one more than before)'
  s=$ANSWER
  result L1.2 "$s"
  if [ "$L1H" = 1 ]; then
    auto "L1h: seed $l's config with a SessionStart hook, a SessionEnd hook and an apiKeyHelper, each leaving a marker (seeded after the sign-in and its count: an apiKeyHelper changes what auth status reports)"
    live && l1h_seed_vol "$l-cfg"
  else
    auto 'L1h: not seeded (--no-l1h): the logout runs over the config as the sign-in left it'
  fi
  auto "End nothing (no session runs in $l); claude auth logout on $l-cfg in claudeimage's image ($CI_IMAGE) with the logout helper's flags; then auth status there, and the markers"
  if live; then
    docker stop -t 5 "$l" > /dev/null
    out=$(logout_volume "$l-cfg" | scrub | tail -n 2 | joinl ' | ')
    evidence L1.3 "the logout said: $out"
    # The markers first, straight after the logout: nothing else has run on the config yet.
    [ "$L1H" = 1 ] && m=$(l1h_markers "$l-cfg")
    result L1.4 "$(helper "$l-cfg" auth status --json | auth_summary); the credential file $(docker run --rm --label "$LABEL.run=$RUN_ID" -v "$l-cfg:/v:ro" "$IMAGE" sh -c '[ -e /v/.credentials.json ] && echo "still there" || echo gone')"
    if [ "$L1H" = 1 ]; then
      l1h_clear "$l-cfg"
      helper "$l-cfg" -p 'x' > /dev/null
      ctl=$(l1h_markers "$l-cfg")
      result L1h.1 "${m:-none}"
      result L1h.2 "${ctl:-none} (claudeimage's claude -p, the logout's flags, the same config, now signed out)"
      result L1h.3 "$(l1h_verdicts "$ctl" "$m")"
    else
      for x in L1h.1 L1h.2 L1h.3; do result "$x" 'not run (--no-l1h)'; done
    fi
  fi
  act 'Reload that claude.ai page.'
  ask_count QL1.3 'How many does it list now, after the logout?'
  o=$ANSWER
  result L1.3 "$o"
  result L1.5 "$(l1_verdict "$b" "$s" "$o")$([ "$L1H" = 1 ] && case $(l1_verdict "$b" "$s" "$o") in NO*) echo ". With L1h's apiKeyHelper seeded: run.sh l1 --no-l1h repeats L1 unseeded, to rule out the seeding";; esac)"
}

# owner_start C UUID NAME [ENV…]: New/Restart session, then Remote Control up.
owner_start() {
  local c=$1 t0
  t0=$(now_ms)
  session_start "$@" || die "tmux refused the session in $c"
  wait_until "Remote Control in $c" 180 rc_up "$c" "$t0"
}
# resume_check C KIND ROW [ENV…]: after a stop of KIND, Restart session (unless
# the wrapper restarts by itself), then the app session, the conversation,
# and which flag the wrapper used.
resume_check() {
  local c=$1 kind=$2 row=$3 b0 b1 s0 s1 ok t0
  shift 3
  b0=$(bridge_id "$c")
  s0=$(current_sid "$c")
  t0=$(now_ms)
  case $kind in
    sigterm) end_session "$c"; session_start "$c" "$UUID_A" "$NAME_A" "$@" ;;
    sigkill) kill_claude "$c" ;;
    restart) docker restart -t 10 "$c" > /dev/null; session_start "$c" "$UUID_A" "$NAME_A" "$@" ;;
    rebuild) rebuild "$c"; session_start "$c" "$UUID_A" "$NAME_A" "$@" ;;
  esac
  sleep 3
  if ! wait_until "Remote Control back in $c" 180 rc_up "$c" "$t0"; then
    result "$row" "Remote Control NOT back within 3 min; state $(wstate "$c"); wrapper: $(wlog "$c" | tail -n 4 | sed 's/^[^ ]* //' | joinl '|')"
    return 1
  fi
  b1=$(bridge_id "$c")
  s1=$(current_sid "$c")
  if asked "$c" "$s1" 'What word did I ask you to remember? Reply with just the word.' "$MARK1" 120; then ok="recalled $MARK1"; else ok="did NOT recall $MARK1"; fi
  result "$row" "app session: $([ "$b0" = "$b1" ] && echo "the same ($b1)" || echo "NEW ($b0 -> $b1)"); local id $([ "$s0" = "$s1" ] && echo "the same ($s1)" || echo "$s0 -> $s1"); conversation: $ok; wrapper: $(last_start "$c"), recorded \"$(wversion "$c")\""
  evidence "$row" "reattach lines: $(dx "$c" sh -c 'cat "$1"/*.log 2>/dev/null' sh "$DEBUG_IN" | grep -aoE 'Reattaching to persisted bridge session|restored_owner_match|taking over bridge session|Created session' | sort | uniq -c | joinl '|')"
  [ "$b0" = "$b1" ]
}

owner_main() {
  live && { [ "$HAVE_TTY" = 1 ] || die 'run it in a terminal: it attaches for the sign-ins and asks questions'; }
  preflight
  owner_l1
  local a="$P-a" out w sid s0 s1 t0 b0 newone=0
  NAME_A="$P-a"
  hdr C2.4 'Check 2: a signed-in session from the updated binary (workspace A)'
  ws_up "$a"
  sign_in "$a" A
  auto "A: auth status must open the gate; then, if the shim still runs the fallback (no update landed during the sign-in), claude update through it; which"
  if live; then
    check_signin "$a" || die "A is not signed in ($AUTH)"
    w=$(which_in "$a")
    case $w in fallback*) evidence C2.4 "after the sign-in the shim ran the fallback; claude update: $(dxh "$a" timeout 600 claude update < /dev/null 2>&1 | grep -v '^$' | tail -n 1)" ;; esac
    evidence C2.4 "which: $(which_in "$a"); $(install_state "$a")"
    UUID_A=$(new_uuid "$a")
    valid_uuid "$UUID_A" || die 'no session uuid'
  fi
  auto "New session in A (drydock-session $NAME_A); Remote Control up; a turn typed in the pane (remember $MARK1); a turn from the app"
  act "When asked: in the Claude app, open the session named $NAME_A and send: Reply with exactly APP2 and nothing else."
  if live; then
    owner_start "$a" "$UUID_A" "$NAME_A" || warn 'Remote Control is not up in A'
    sid=$(current_sid "$a")
    asked "$a" "$sid" "Remember the word $MARK1. Reply with exactly OK1 and nothing else." OK1 120
    printf '   DO:   in the app, open %s and send: Reply with exactly APP2 and nothing else.\n' "$NAME_A"
    wait_until 'APP2 in the transcript' 300 said "$a" "$sid" 0 APP2
    result C2.4 "the record \"$(wversion "$a")\"; Remote Control $(rc_up "$a" 0 && echo up || echo 'NOT up'); the pane's turn $(said "$a" "$sid" 0 OK1 && echo answered || echo 'NOT answered'); the app's turn $(said "$a" "$sid" 0 APP2 && echo answered || echo 'NOT answered')"
  fi

  hdr C3.8 'Check 3: --continue with --remote-control reattaches the same app session?'
  auto 'each time: the app session (the registry'"'"'s bridge id) before and after, the local id, the conversation ("What word did I ask you to remember?" answered '"$MARK1"'), the wrapper'"'"'s flag and record'
  auto 'C3.8 End then Restart session; C3.9 SIGKILL of claude (the wrapper resumes by itself); C3.10 docker restart then Restart; C3.11 a rebuild keeping the volumes then Restart (C2.5: the record after it)'
  if live; then
    resume_check "$a" sigterm C3.8 || newone=1
    resume_check "$a" sigkill C3.9 || newone=1
    resume_check "$a" restart C3.10 || newone=1
    resume_check "$a" rebuild C3.11 || newone=1
    result C2.5 "$(rec_get r.C3.11)"
  fi
  hdr C3.12 'Check 3: after /clear and a turn, the restart opens the newest conversation'
  auto "type /clear, then \"Remember the word $MARK2. Reply with exactly OK2\"; End, Restart: which conversation (asked for the word most recently: $MARK2 is after the /clear, $MARK1 before) and which app session"
  if live; then
    b0=$(bridge_id "$a")
    typeline "$a" '/clear '
    sleep 6
    s0=$(current_sid "$a")
    asked "$a" "$s0" "Remember the word $MARK2. Reply with exactly OK2 and nothing else." OK2 120
    end_session "$a"
    owner_start "$a" "$UUID_A" "$NAME_A"
    s1=$(current_sid "$a")
    asked "$a" "$s1" 'What word did I ask you to remember most recently? Reply with just the word.' "$MARK2" 120
    result C3.12 "local id after /clear $s0, after the restart $s1 ($(opened "$s1" "the newest, after /clear=$s0" "the stored uuid, before /clear=$UUID_A")); the answer $(said "$a" "$s1" 0 "$MARK2" && echo "$MARK2 (after /clear)" || echo "not $MARK2"); app session $([ "$b0" = "$(bridge_id "$a")" ] && echo the same || echo "NEW ($b0 -> $(bridge_id "$a"))"); $(last_start "$a")"
  fi
  hdr C3.13 'Check 3: after a conversation the app started'
  act "In the app, in $NAME_A: start a new conversation (a new-chat control, or send /clear), then send: Remember the word $MARK3. Reply with exactly APPNEW and nothing else."
  if live; then
    printf '   DO:   in the app, in %s: start a new conversation, then send: Remember the word %s. Reply with exactly APPNEW and nothing else.\n' "$NAME_A" "$MARK3"
    wait_until 'APPNEW in a transcript' 300 eval '[ -n "$(lands "$a" APPNEW)" ]'
    s0=$(current_sid "$a")
    b0=$(bridge_id "$a")
    end_session "$a"
    owner_start "$a" "$UUID_A" "$NAME_A"
    s1=$(current_sid "$a")
    asked "$a" "$s1" 'What word did I ask you to remember most recently? Reply with just the word.' "$MARK3" 120
    result C3.13 "the app's conversation: local id $s0 (APPNEW in $(lands "$a" APPNEW)); after the restart: $s1 ($(opened "$s1" "the app's, the newest=$s0" "the stored uuid=$UUID_A")); answered $(said "$a" "$s1" 0 "$MARK3" && echo "$MARK3" || echo "not $MARK3"); app session $([ "$b0" = "$(bridge_id "$a")" ] && echo the same || echo NEW)"
  fi
  ask Q3.13 "In the app, is $NAME_A still one session, now showing the conversation you started there?" 'y n o' 'y  yes' 'n  no' 'o  something else: say what at the last question'
  rec_add r.C3.13 "the app: $ANSWER"

  hdr C4.5 'Check 4: a sub-agent in a worktree, then claude -p in the folder'
  auto "type in A's pane: a sub-agent with worktree isolation that replies SUBDONE; then claude -p in $FOLDER (a laptop one-off); the project directories; End, Restart: what --continue opens, and the newest file"
  act 'Approve its tool prompts (in the app, or the pane) until it answers SUBDONE.'
  if live; then
    sid=$(current_sid "$a")
    asked "$a" "$sid" 'Launch one sub-agent with the Task tool, with worktree isolation (isolation: worktree), that creates a file named SUBAGENT11B.txt containing the word hello and commits it in its worktree. Do not push. When it has finished, reply with exactly SUBDONE and nothing else.' SUBDONE 900
    dx "$a" sh -c 'timeout 180 claude -p "Reply with exactly PONLY and nothing else." < /dev/null > /dev/null 2>&1'
    local p1 tree
    p1=$(lands "$a" PONLY)
    tree=$(dx "$a" sh -c 'cd "$CLAUDE_CONFIG_DIR/projects" && find . -name "*.jsonl" -printf "%T@ %p\n" | sort -rn | head -n 12 | sed "s/^[0-9.]* //"' | joinl ' | ')
    end_session "$a"
    owner_start "$a" "$UUID_A" "$NAME_A"
    s1=$(current_sid "$a")
    result C4.5 "transcripts, newest first: $tree; after the restart: $(opened "$s1" "the operator's conversation=$sid" "the claude -p one-off=$p1"); $(last_start "$a")"
  fi

  hdr C2.6 'Check 2: an update beside the live session'
  auto "claude install $OLDER through the shim (a downgrade, so an update is due), End and Restart session (the record: $OLDER); then claude update in a second exec while the session runs; a turn typed after it, from the same process?; End, Restart: the record"
  if live; then
    dxh "$a" timeout 600 claude install "$OLDER" < /dev/null > /dev/null 2>&1
    end_session "$a"
    owner_start "$a" "$UUID_A" "$NAME_A"
    local p0 p1x r0
    r0=$(wversion "$a")
    p0=$(claude_pid "$a")
    out=$(dxh "$a" timeout 600 claude update < /dev/null 2>&1 | grep -v '^$' | tail -n 1)
    p1x=$(claude_pid "$a")
    asked "$a" "$(current_sid "$a")" 'Reply with exactly UPD2 and nothing else.' UPD2 120
    local ans
    ans=$(said "$a" "$(current_sid "$a")" 0 UPD2 && echo answered || echo 'NOT answered')
    end_session "$a"
    owner_start "$a" "$UUID_A" "$NAME_A"
    result C2.6 "started from \"$r0\"; claude update: $out; the session $ans UPD2, claude $([ "$p0" = "$p1x" ] && echo 'the same process' || echo "a DIFFERENT process ($p0 -> $p1x)"); the next start recorded \"$(wversion "$a")\""
  fi

  hdr C3.14 'Check 3: New session dying before its transcript, beside the older conversations (signed in)'
  auto 'End; New session with a fresh uuid; SIGKILL its claude as soon as it runs; the wrapper'"'"'s run 2: the flag, what it opens, Remote Control'
  if live; then
    local u2
    end_session "$a"
    u2=$(new_uuid "$a")
    t0=$(now_ms)
    session_start "$a" "$u2" "$NAME_A-new"
    wait_until 'claude in run 1' 60 eval '[ -n "$(claude_pid "$a")" ]'
    out="<uuid>.jsonl at the kill: $([ -n "$(tx_file "$a" "$u2")" ] && echo exists || echo absent)"
    kill_claude "$a"
    t0=$(now_ms)
    wait_until 'Remote Control in run 2' 180 rc_up "$a" "$t0"
    result C3.14 "$out; run 2: $(last_start "$a"); opened: $(opened "$(current_sid "$a")" "the new conversation=$u2" "the stored one=$UUID_A"); Remote Control $(rc_up "$a" "$t0" && echo up || echo 'NOT up')"
    end_session "$a"
  fi

  hdr C3.15 'Check 3: the fallback, --resume <the newest transcript'"'"'s id>'
  auto 'only if --continue gave a NEW app session in C3.8-C3.11: the same End and Restart, with the wrapper'"'"'s DRYDOCK_SESSION_RESUME=newest'
  if live; then
    if [ "$newone" = 1 ]; then
      owner_start "$a" "$UUID_A" "$NAME_A" DRYDOCK_SESSION_RESUME=newest
      resume_check "$a" sigterm C3.15 DRYDOCK_SESSION_RESUME=newest
    else
      result C3.15 'not needed: --continue reattached the same app session in C3.8-C3.11'
    fi
  fi
  hdr C0 'Before cleanup'
  ask_text Q0.1 'Anything else to record (anything odd in the app or the terminals)?'
  [ "$ANSWER" = none ] || note "owner: $ANSWER"
}

l1_main() {
  live && { [ "$HAVE_TTY" = 1 ] || die 'run it in a terminal: it attaches for the sign-in and asks for counts'; }
  preflight
  owner_l1
}

main() {
  if [ "$MODE" = sweep ]; then
    local running c
    if [ -n "$SWEEP_RUN" ]; then
      dry && { echo "DRY RUN: sweep would end run $SWEEP_RUN's sessions, stop its containers, log out every config volume of it still holding a credential (claudeimage's build, the logout helper's flags), then remove its containers and volumes (labelled $LABEL.run=$SWEEP_RUN, named ddspike11-<run>-<part>)"; return 0; }
      cleanup_run "$SWEEP_RUN"
      return
    fi
    dry && { echo "DRY RUN: sweep would do the same for every run labelled $LABEL=1 (named ddspike11-<run>-<part>), this harness's and the sibling harness-11-per-workspace's alike: end the sessions, stop the containers, log out every config volume still holding a credential (the sibling's throwaway logins included, and with --all-running a sibling run's still in progress), remove the containers and volumes, then every $CI_REPO image; refused while one runs unless --all-running"; return 0; }
    running=$(other_runs_running)
    if [ -n "$running" ] && [ "$SWEEP_ALL" != 1 ]; then
      echo "run.sh: refusing: a run is still running: $running" >&2
      exit 1
    fi
    cleanup_run all
    for c in $(docker image ls "$CI_REPO" --format '{{.Repository}}:{{.Tag}}' 2> /dev/null); do
      case $c in "$CI_REPO":*) if docker image rm "$c" > /dev/null 2>&1; then echo "removed the $c image"; fi ;; esac
    done
    return 0
  fi
  if dry; then
    printf 'DRY RUN (%s): the plan. Nothing is touched; every prompt is shown.\n' "$MODE"
  else
    printf 'Spike 11b (%s), run %s. Record: %s/record.txt\n' "$MODE" "$RUN_ID" "$S11_STATE"
    printf 'Ctrl-C at any point ends every session, removes this run'"'"'s containers and volumes, and writes the record.\n'
  fi
  trap on_exit EXIT
  trap 'exit 130' INT TERM HUP
  case $MODE in
    offline) offline_main ;;
    owner) owner_main ;;
    l1) l1_main ;;
  esac
  NORMAL_END=1
  if [ "$MODE" != offline ]; then
    act 'After cleanup: reload the claude.ai page. The run logs out every volume it signed in before removing it; revoke anything of this run still listed.'
  fi
}

# harness_test.go sources this file with DDS11_FUNCTIONS_ONLY set; then nothing runs.
if [ -z "${DDS11_FUNCTIONS_ONLY:-}" ]; then main; fi
