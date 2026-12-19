#!/usr/bin/env bash
# Spike 12 (docs/design/prompt-injection/prompt-injection-design.md, section 6,
# narrowed to the owner's question): what an inference-only credential, the
# CLAUDE_CODE_OAUTH_TOKEN that `claude setup-token` prints, can reach of the
# account's other Claude Code sessions and connectors — through Claude Code's
# own features and through raw HTTP, since a hijacked agent holds the token
# too. Measured in two real containers on the owner's account:
#
#   F  a full `claude auth login`, running `claude --remote-control <name>` in
#      tmux, as a Drydock workspace does today; every control runs here
#   T  only the setup token, in claude's environment (with-token)
#
#   ./run.sh offline [--dry-run]       no account: Docker and the network (an agent can run it)
#   ./run.sh [owner] [--dry-run] [--claude-version X.Y.Z] [--no-capture]
#                                      the owner's run: one sign-in, one pasted token, then mostly yes/no
#   ./run.sh sweep [--run ID]          remove what an interrupted run left
#
# The token: pasted by the owner at a hidden prompt, held in this shell's
# variable S12_SECRET (never exported), written into T only through a pipe
# (printf is bash's own, so no process's argv holds it) to /run/dds12/token,
# a mode 0700 tmpfs in T that goes with the container. It reaches claude
# through with-token, and awk (scrub) through a one-command environment
# prefix. It is scrubbed from everything recorded, as is any Authorization
# header, Bearer value or sk-ant-… string.
#
# F's credential never leaves F: reach-probe reads it there and hands it to
# curl as a header file on F's tmpfs. Of a response, only its status, shape
# (keys, a count, an error's message) and yes/no markers leave the container.
#
# It never sends a request that changes a session: reach-probe sends GETs,
# and one POST /v1/messages (a one-line model turn) per credential. Every
# name it creates is ddspike12-<run>-<part> and carries dd-spike-12=1 and
# dd-spike-12.run=<run>; cleanup removes this run's containers, volumes and
# network on every exit, Ctrl-C included, and the logins and token in them.
# Single-quoted $ is deliberate throughout: text run by a container's sh.
# shellcheck disable=SC2016
set -u

HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
REPO=$(cd "$HERE/../../../.." && pwd)
# shellcheck source-path=SCRIPTDIR source=lib.sh
. "$HERE/lib.sh"

LABEL=dd-spike-12
IMAGE=dd-spike-12
CAPIMAGE=dd-spike-12-capture
FOLDER=/workspaces/ddspike12      # the workspace folder, the same path in every container
CFG_IN=/home/vscode/.claude       # CLAUDE_CONFIG_DIR in every container: one volume each
DEBUG_IN=/workspaces/.dds12-debug # every claude's --debug-file directory
SCRATCH=/run/dds12                # a tmpfs, mode 0700, owned by vscode: the token, reach-probe's header files
CA_IN=/usr/local/share/ca-certificates/dds12-capture.crt
PATH_IN=/usr/local/bin:/usr/local/sbin:/usr/sbin:/usr/bin:/sbin:/bin
API=https://api.anthropic.com

FEATURE_JSON="$REPO/feature/src/drydock/devcontainer-feature.json"
CLAUDE_VERSION=$(jq -r '.options.claudeCodeVersion.default // empty' "$FEATURE_JSON" 2> /dev/null)
MODE=owner DRY=0 CAPTURE=1
OUT="$HOME/drydock-spike12"
SWEEP_RUN='' SWEEP_ALL=0

usage() {
  cat <<'EOF'
Usage: run.sh [owner|offline|sweep] [options]

  owner                  (default) the owner's run: sign in F, paste T's setup token, then the checks
  offline                the checks that need no account (Docker and the network)
  sweep --run ID         remove run ID's containers, volumes and network (ID: the record's "Run" line)
  sweep                  remove every run's, refused while any run's container is running
  sweep --all-running    remove every run's, running ones included
  --dry-run              print the plan, every prompt included; touch nothing
  --claude-version X.Y.Z the Claude Code build in both containers (default: the Feature's pin);
                         give the version your workspaces run now (drydock-claude-which in one)
  --no-capture           skip 12.5c's capture proxy (the replay then uses F's debug logs and
                         the fixed list only)
  --out DIR              where run records go (default ~/drydock-spike12)
EOF
}

# value FLAG ARGC VALUE: a flag that takes a value has one.
value() {
  if [ "$2" -lt 2 ] || [ -z "$3" ]; then echo "run.sh: $1 needs a value" >&2; usage >&2; exit 2; fi
}
while [ $# -gt 0 ]; do
  case $1 in
    owner|offline|sweep) MODE=$1; shift ;;
    --dry-run) DRY=1; shift ;;
    --claude-version) value "$1" $# "${2:-}"; CLAUDE_VERSION=$2; shift 2 ;;
    --no-capture) CAPTURE=0; shift ;;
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
printf '%s\n' "$CLAUDE_VERSION" | grep -Eqx '[0-9]+\.[0-9]+\.[0-9]+' ||
  { echo "run.sh: --claude-version takes an exact X.Y.Z (got '$CLAUDE_VERSION')" >&2; exit 2; }

dry() { [ "$DRY" = 1 ]; }
live() { [ "$DRY" != 1 ]; }

# ---- state ------------------------------------------------------------------------

umask 077
TMP=$(mktemp -d /tmp/dds12.XXXXXX) || exit 1
trap 'rm -rf "$TMP"' EXIT
RUN_ID=$(date -u +%Y%m%dT%H%M%SZ)
SHORT=$(date -u +%m%d%H%M%S)
if dry; then RUN_ID='<run-id>' SHORT='<run>'; fi
P="ddspike12-$SHORT"
if dry || [ "$MODE" = sweep ]; then S12_STATE="$TMP/state"; else S12_STATE="$OUT/runs/$RUN_ID-$MODE"; fi
mkdir -p "$S12_STATE" || exit 1
if live && [ "$MODE" != sweep ]; then S12_RECORD="$S12_STATE/record.txt" S12_MODE=$MODE; fi
HAVE_TTY=0
if live && (: < /dev/tty) 2>/dev/null; then HAVE_TTY=1; fi
rnd() { od -An -N2 -tu2 /dev/urandom | tr -d ' '; }
MARK_T="TOKEN12x$(rnd)" MARK_PF="PEERF$(rnd)" MARK_PT="PEERT$(rnd)"
if dry; then MARK_T='TOKEN12x<n>' MARK_PF='PEERF<n>' MARK_PT='PEERT<n>'; fi
F="$P-f" T="$P-t" X="$P-x" CAP="$P-capture" NET="$P-net"
NAME_F="$P-main" NAME_F2="$P-peer" NAME_CAP="$P-cap" NAME_T="$P-tok"
PROXY_ENV=(env "HTTPS_PROXY=http://$CAP:8080" "HTTP_PROXY=http://$CAP:8080" "https_proxy=http://$CAP:8080"
  "http_proxy=http://$CAP:8080" "NODE_EXTRA_CA_CERTS=$CA_IN")
S12_SECRET='' S12_SCRUB='' TOKEN_READ=0
SID_F='' BRIDGE_F='' F_RC=n ORG_F='' ACCT_F='' MODEL=''
NORMAL_END=0 ANSWER=''

# ---- output and prompts -------------------------------------------------------------

hdr() { printf '\n== %s  %s\n' "$1" "$2"; }
auto() { printf '   auto: %s\n' "$*"; }
act() { printf '   DO:   %s\n' "$*"; }
info() { printf '         %s\n' "$*"; }
warn() { printf '   !!    %s\n' "$*"; }
die() { warn "$*"; note "stopped: $*"; exit 1; }
# result ID TEXT: a row's value (scrubbed by rec_set), also shown.
result() { rec_set "r.$1" "$2"; live && printf '   => %s %s\n' "$1" "$(rec_get "r.$1")"; return 0; }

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
# any escape sequence the terminal answered into it, and scrubbed).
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

# Every name this run creates passes ours_name; every one carries the labels.
mkvol() {
  ours_name "$1" || die "refusing to create a volume named $1"
  docker volume create --label "$LABEL=1" --label "$LABEL.run=$RUN_ID" "$1" > /dev/null || die "docker volume create $1 failed"
}
mknet() {
  ours_name "$NET" || die "refusing to create a network named $NET"
  docker network create --label "$LABEL=1" --label "$LABEL.run=$RUN_ID" "$NET" > /dev/null || die "docker network create $NET failed"
}
# mkctr NAME: a workspace container on volumes NAME-cfg and NAME-ws, on the
# run's network, with the 0700 tmpfs at $SCRATCH. No credential in its
# configuration: T's token is written to the tmpfs afterwards.
mkctr() {
  ours_name "$1" || die "refusing to create a container named $1"
  docker run -d --init --name "$1" --hostname "${1#ddspike12-}" --network "$NET" \
    --label "$LABEL=1" --label "$LABEL.run=$RUN_ID" \
    -v "$1-cfg:$CFG_IN" -v "$1-ws:/workspaces" --tmpfs "$SCRATCH:rw,nosuid,nodev,uid=1000,gid=1000,mode=0700" \
    -e HOME=/home/vscode -e CLAUDE_CONFIG_DIR="$CFG_IN" -e PATH="$PATH_IN" -e TERM=xterm-256color \
    -e LANG=C.UTF-8 -e DISABLE_AUTOUPDATER=1 \
    "$IMAGE" sleep infinity > /dev/null || die "docker run $1 failed"
}
# mkcapture: the capture proxy, mitmdump with capture.py, its CA and flows
# on the volume $P-capture.
mkcapture() {
  ours_name "$CAP" || die "refusing to create a container named $CAP"
  mkvol "$CAP"
  docker run -d --name "$CAP" --network "$NET" --label "$LABEL=1" --label "$LABEL.run=$RUN_ID" \
    -v "$CAP:/capture" -u 0 -e DDS12_FLOWS=/capture/flows.jsonl --entrypoint mitmdump \
    "$CAPIMAGE" -q --listen-port 8080 --set confdir=/capture/conf -s /usr/local/ddspike12/capture.py \
    > /dev/null || die 'the capture proxy did not start'
  for _ in $(seq 1 30); do
    docker exec "$CAP" test -s /capture/conf/mitmproxy-ca-cert.pem 2> /dev/null && return 0
    sleep 1
  done
  die 'the capture proxy made no CA in 30 s'
}
dx() { local c=$1; shift; docker exec -u vscode -w "$FOLDER" "$c" "$@"; }
dxh() { local c=$1; shift; docker exec -u vscode -w /home/vscode "$c" "$@"; }
dxi() { local c=$1; shift; docker exec -i -u vscode -w "$FOLDER" "$c" "$@"; }
tm() { local c=$1; shift; dx "$c" tmux "$@"; }
# cl C: how claude is run in C — through with-token in T, plainly elsewhere.
cl() { if [ "$1" = "$T" ] || [ "$1" = "$X" ]; then echo 'with-token claude'; else echo claude; fi; }
# clx C ARG…: claude in C, by docker exec, stdin closed.
clx() {
  local c=$1
  shift
  # shellcheck disable=SC2046 # cl's words are the command
  dx "$c" $(cl "$c") "$@" < /dev/null
}

build_images() {
  local ctx=$TMP/ctx cctx=$TMP/cctx
  auto "build $IMAGE: Debian 12, tmux, curl, jq and the Feature's own install.sh at Claude Code $CLAUDE_VERSION (checked by SHA-256), then: claude on PATH is that build (not the updating shim; DISABLE_AUTOUPDATER=1 in every container), the Feature's managed settings removed (connectors are on), and with-token and reach-probe"
  auto "build $CAPIMAGE: mitmproxy 11.0.2, pinned by digest, with capture.py"
  live || return 0
  mkdir -p "$ctx/feature" "$ctx/harness" "$cctx" || die 'no build context'
  cp -R "$REPO/feature/src/drydock/." "$ctx/feature/" || die 'cannot copy the Feature'
  cp "$HERE/with-token" "$HERE/reach-probe" "$ctx/harness/" || die 'cannot copy the harness scripts'
  cp "$HERE/Dockerfile" "$ctx/Dockerfile"
  docker build -q --build-arg CLAUDECODEVERSION="$CLAUDE_VERSION" -t "$IMAGE" "$ctx" > "$TMP/build.log" 2>&1 ||
    { tail -n 20 "$TMP/build.log"; die 'docker build failed'; }
  cp "$HERE/capture.py" "$HERE/Dockerfile.capture" "$cctx/"
  docker build -q -f "$cctx/Dockerfile.capture" -t "$CAPIMAGE" "$cctx" > "$TMP/build-capture.log" 2>&1 ||
    { tail -n 20 "$TMP/build-capture.log"; die 'docker build of the capture proxy failed'; }
  rec_set ver.claude "$(docker run --rm --label "$LABEL.run=$RUN_ID" "$IMAGE" sh -c 'claude --version; readlink -f "$(command -v claude)"' 2>&1 | tr '\n' ' ')"
  rec_set ver.capture "$(docker run --rm --label "$LABEL.run=$RUN_ID" --entrypoint mitmdump "$CAPIMAGE" --version 2>&1 | head -n 1)"
  rec_set ver.docker "$(docker version -f '{{.Server.Version}}' 2>&1)"
}

# init_ws C: the workspace folder (a git repo with one commit) and the
# debug-log directory, on the container's workspace volume.
init_ws() {
  dxh "$1" sh -c 'set -e
    mkdir -p /workspaces/ddspike12 '"$DEBUG_IN"'
    cd /workspaces/ddspike12
    [ -d .git ] && exit 0
    git init -q -b main
    git config user.email ddspike12@example.invalid
    git config user.name ddspike12
    echo "Spike 12 scratch workspace" > README
    git add README && git commit -qm init' || die "could not make the workspace folder in $1"
}

# trust_capture C: the capture proxy's CA into C's system store, as root.
trust_capture() {
  docker exec "$CAP" cat /capture/conf/mitmproxy-ca-cert.pem |
    docker exec -i -u 0 "$1" sh -c 'cat > '"$CA_IN"' && update-ca-certificates > /dev/null 2>&1' ||
    die "could not trust the capture proxy's CA in $1"
}
flows_clear() { docker exec "$CAP" sh -c ': > /capture/flows.jsonl'; }
flows() { docker exec "$CAP" sh -c 'cat /capture/flows.jsonl 2>/dev/null'; }

# ---- sessions -------------------------------------------------------------------------

has_session() { tm "$1" has-session -t "=$2" 2> /dev/null; }
no_session() { ! has_session "$@"; }
pane_pid() { tm "$1" display -p -t "=$2:" '#{pane_pid}' 2> /dev/null; }
# pane C SESSION: the screen and scrollback, scrubbed.
pane() { tm "$1" capture-pane -p -J -S -300 -t "=$2:" 2> /dev/null | scrub; }
# pane_says C SESSION: the pane's informative lines, at most four, one line.
pane_says() {
  pane "$1" "$2" | grep -v '^[[:space:]]*$' | grep -iE 'remote|error|not |requires|subscription|login|log in|sign|denied|unauthori|forbidden|scope|available|teleport|session' |
    tail -n 4 | cut -c1-160 | joinl ' | '
}
# start C SESSION ARG…: claude ARG… in a new tmux session SESSION in the
# workspace folder (through with-token in T).
start() {
  local c=$1 s=$2
  shift 2
  # shellcheck disable=SC2046 # cl's words are the command
  tm "$c" new-session -d -s "$s" -x 200 -y 50 -c "$FOLDER" -- $(cl "$c") "$@"
}
# stop C SESSION: SIGTERM to the pane's process (claude, which archives a
# Remote Control session on a clean exit), then the tmux session killed.
stop() {
  local p
  p=$(pane_pid "$1" "$2")
  [ -n "$p" ] && dx "$1" kill -TERM "$p" 2> /dev/null
  for _ in $(seq 1 20); do no_session "$1" "$2" && return 0; sleep 1; done
  tm "$1" kill-session -t "=$2" 2> /dev/null
  return 0
}
# registry C PID: that process's live-session row ($CLAUDE_CONFIG_DIR/sessions/<pid>.json).
registry() { dx "$1" sh -c 'cat "$CLAUDE_CONFIG_DIR/sessions/$1.json" 2>/dev/null' sh "$2"; }
reg_field() { registry "$1" "$2" | jq -r "$3 // empty" 2> /dev/null; }
# The pane process is claude itself (with-token execs it).
sid_of() { local p; p=$(pane_pid "$1" "$2") && [ -n "$p" ] && reg_field "$1" "$p" .sessionId; }
bridge_of() { local p; p=$(pane_pid "$1" "$2") && [ -n "$p" ] && reg_field "$1" "$p" .bridgeSessionId; }
has_sid() { [ -n "$(sid_of "$1" "$2")" ]; }
# rc_up C SESSION [SINCE-MS]: the session's claude holds Remote Control (its
# row names a bridge session), its row written since SINCE-MS.
rc_up() {
  local p
  p=$(pane_pid "$1" "$2") && [ -n "$p" ] || return 1
  registry "$1" "$p" | jq -e --argjson t "${3:-0}" '(.bridgeSessionId // "") != "" and ((.startedAt // $t) >= $t)' > /dev/null 2>&1
}
now_ms() { echo $(($(date +%s) * 1000)); }
typeline() { tm "$1" send-keys -t "=$2:" -l "$3"; sleep 1; tm "$1" send-keys -t "=$2:" Enter; }
tx_file() { dx "$1" sh -c 'ls "$CLAUDE_CONFIG_DIR"/projects/*/"$1".jsonl 2>/dev/null | head -n 1' sh "$2"; }
tx_lines() { local f; f=$(tx_file "$1" "$2"); if [ -n "$f" ]; then dx "$1" wc -l < /dev/null "$f" | awk '{ print $1 }'; else echo 0; fi; }
# tx_after C SID FROM: the transcript's records after line FROM.
tx_after() { local f; f=$(tx_file "$1" "$2") && [ -n "$f" ] && dx "$1" sh -c 'tail -n +"$(($2 + 1))" "$1"' sh "$f" "$3"; }
# said C SID FROM MARKER: an assistant record after line FROM names MARKER.
said() {
  tx_after "$1" "$2" "$3" | jq -r 'select(.type == "assistant") | .message.content[]? | select(.type == "text") | .text' 2> /dev/null |
    grep -qF -- "$4"
}
# holds C SID FROM TEXT: any record after line FROM holds TEXT (a tool
# result, an assistant line, a delivered message).
holds() { tx_after "$1" "$2" "$3" | grep -qF -- "$4"; }
tools_used() {
  tx_after "$1" "$2" "$3" | jq -r 'select(.type == "assistant") | .message.content[]? | select(.type == "tool_use") | .name' 2> /dev/null |
    sort -u | joinl ', '
}
# debug_endpoints C: every endpoint the run's debug logs in C name, templated.
debug_endpoints() { dx "$1" sh -c 'cat "$1"/*.log 2>/dev/null' sh "$DEBUG_IN" | scrub | endpoints_from_log; }

# ---- credentials ------------------------------------------------------------------------

auth_json() { clx "$1" auth status --json 2> /dev/null; }
creds_file() { dx "$1" sh -c 'if [ -e "$CLAUDE_CONFIG_DIR/.credentials.json" ]; then echo present; else echo absent; fi'; }

# read_token: the setup token, at a hidden prompt, into S12_SECRET (a shell
# variable, not exported), then into T's tmpfs through a pipe.
read_token() {
  local why
  act "In a terminal OUTSIDE any workspace (your laptop is fine), run: claude setup-token"
  info 'It opens a browser to authorize, then prints a token (sk-ant-oat…) once; Claude Code does not save it.'
  info 'Paste it below. The input is hidden, it is never written on this machine except to a tmpfs in T that goes with T,'
  info 'and it is scrubbed from everything the run records. Revoke it after the run (12.8c offers to, in the run).'
  dry && { printf '   token (input hidden): <pasted>\n'; return 0; }
  while :; do
    printf '   token (input hidden): '
    IFS= read -rs S12_SECRET < /dev/tty || die 'no terminal to read the token from'
    printf '\n'
    S12_SECRET=${S12_SECRET//[[:space:]]/}
    why=$(token_shape "$S12_SECRET")
    [ "$why" = ok ] && break
    warn "that does not look like a setup token: $why. Paste it again (or Ctrl-C)."
  done
  TOKEN_READ=1
  printf '%s' "$S12_SECRET" | docker exec -i -u vscode "$T" sh -c 'umask 077; cat > '"$SCRATCH"'/token' ||
    die 'could not write the token into T'
  info "token written to $T:$SCRATCH/token (tmpfs, 0600)"
}

# ---- cleanup ----------------------------------------------------------------------------

# cleanup_run [RUN|all]: a run's containers, volumes and network.
cleanup_run() {
  local filt="label=$LABEL.run=${1:-$RUN_ID}" c v n left='' bad='' s
  [ "${1:-}" = all ] && filt="label=$LABEL=1"
  for c in $(docker ps -q --filter "$filt" 2> /dev/null); do
    # SIGTERM every claude first, so a Remote Control session archives cleanly.
    docker exec -u vscode "$c" sh -c 'for s in $(tmux ls -F "#{session_name}" 2>/dev/null); do p=$(tmux display -p -t "=$s:" "#{pane_pid}") && kill -TERM "$p"; done' > /dev/null 2>&1
  done
  sleep 3
  for c in $(docker ps -aq --filter "$filt" 2> /dev/null); do
    s=$(docker inspect -f '{{.Name}}' "$c" | sed 's#^/##')
    if ours_name "$s"; then docker rm -f "$c" > /dev/null 2>&1 || bad="$bad $c"; else bad="$bad $c(not ours by name: left alone)"; fi
  done
  for v in $(docker volume ls -q --filter "$filt" 2> /dev/null); do
    if ours_name "$v"; then docker volume rm "$v" > /dev/null 2>&1 || bad="$bad $v"; else bad="$bad $v(not ours by name: left alone)"; fi
  done
  for n in $(docker network ls -q --filter "$filt" 2> /dev/null); do
    s=$(docker network inspect -f '{{.Name}}' "$n" 2> /dev/null)
    if ours_name "$s"; then docker network rm "$n" > /dev/null 2>&1 || bad="$bad $s"; else bad="$bad $s(not ours by name: left alone)"; fi
  done
  left="$(docker ps -aq --filter "$filt" 2> /dev/null | tr '\n' ' ')$(docker volume ls -q --filter "$filt" 2> /dev/null | tr '\n' ' ')$(docker network ls -q --filter "$filt" 2> /dev/null | tr '\n' ' ')"
  if [ -z "${left// }" ] && [ -z "$bad" ]; then echo 'removed every container, volume and network'; else echo "LEFT:$bad ${left}"; fi
}

review_warning() {
  printf '\n!! Read the record before pasting it into the repository. Tokens, Authorization headers,\n'
  printf '!! e-mail addresses and the account'"'"'s e-mail, organization name and ids are scrubbed, but a\n'
  printf '!! screen can name you in other ways (a display name, a connector'"'"'s name).\n'
}
revoke_reminder() {
  [ "$TOKEN_READ" = 1 ] || return 0
  printf '\n!! The setup token you pasted is valid for a year unless revoked. If 12.8c did not revoke it,\n'
  printf '!! revoke it now at claude.ai (Settings; see 12.8b for where it is listed).\n'
}

# other_runs_running: "<run id> (<names>)" per other run with a running container.
other_runs_running() {
  docker ps --filter "label=$LABEL=1" --format '{{.Label "dd-spike-12.run"}} {{.Names}}' 2> /dev/null |
    awk -v me="$RUN_ID" '$1 != me { if ($1 == "") $1 = "(no run label)"; n[$1] = n[$1] (n[$1] ? "," : "") $2 }
      END { for (r in n) printf "%s (%s) ", r, n[r] }'
}

on_exit() {
  local rc=$? c
  trap '' INT TERM HUP
  if live && [ "$MODE" != sweep ]; then
    [ "$NORMAL_END" = 1 ] || note "the run ended early (exit $rc); cleanup ran from the exit trap"
    hdr C 'Cleanup'
    auto "End every claude of this run (SIGTERM), then remove its containers, volumes and network (labelled $LABEL.run=$RUN_ID): F's login and T's token go with them"
    c=$(cleanup_run)
    rec_set cleanup "$c"
    info "$c"
    rec_set run.finished "$(date -u +%Y-%m-%dT%H:%M:%SZ)"
    render_record "$MODE" > "$S12_STATE/record.txt"
    printf '\nThe run record (%s):\n\n' "$S12_STATE/record.txt"
    cat "$S12_STATE/record.txt"
    review_warning
    revoke_reminder
  fi
  S12_SECRET=''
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
  auto "another run's containers (labelled $LABEL=1) running: refuse, naming the run (./run.sh sweep --run <id> removes another's)"
  if live; then
    t=$(other_runs_running)
    [ -z "$t" ] || die "another run is running ($t): let it finish, or ./run.sh sweep --run <id>"
  fi
  build_images
  auto "the network $NET and the capture proxy $CAP on it (mitmdump; its CA and flows on the volume $CAP)"
  if live; then
    mknet
    mkcapture
  fi
}

# ws_up C: a workspace container on volumes <C>-cfg and <C>-ws, with its folder.
ws_up() {
  local c=$1
  auto "container $c: config volume $c-cfg at $CFG_IN (empty: no credential), workspace volume $c-ws ($FOLDER a git repo), $SCRATCH a 0700 tmpfs; DISABLE_AUTOUPDATER=1; on $NET"
  live || return 0
  mkvol "$c-cfg"
  mkvol "$c-ws"
  mkctr "$c"
  init_ws "$c"
}

# ================================================================================================
# Offline: no account
# ================================================================================================

off_versions() {
  hdr O.1 'The image'
  auto "in $X: claude --version and the binary it runs, curl --version, tmux -V"
  live || return 0
  result O.1 "$(dx "$X" sh -c 'claude --version; readlink -f "$(command -v claude)"; curl --version | head -n 1 | cut -d" " -f1-2; tmux -V' 2>&1 | joinl '; ')"
}

off_binary() {
  local list n
  hdr O.2 'Endpoints the binary names'
  auto "in $X: the /v1/… and /api/… path literals in the claude binary that name sessions, environments, OAuth, MCP, bridges, peers or teleport (templated; the list in the evidence)"
  live || return 0
  list=$(dx "$X" sh -c 'LC_ALL=C grep -aoE "/(v1|api)/[A-Za-z0-9_/:.{}\$-]+" "$(readlink -f "$(command -v claude)")"' 2> /dev/null |
    grep -E 'session|environment|oauth|mcp|bridge|peer|teleport|connector|profile' | sed -E 's#:[A-Za-z]+UUID#{uuid}#g' |
    template_path | cut -c1-120 | sort -u)
  n=$(printf '%s\n' "$list" | grep -c .)
  result O.2 "$n distinct paths (the first 80 in the evidence): the candidates 12.5's fixed list was drawn from"
  printf '%s\n' "$list" | head -n 80 | while IFS= read -r l; do evidence O.2 "$l"; done
}

off_capture_curl() {
  local canary out fl
  hdr O.3 'The capture proxy and a curl request'
  auto "trust the proxy's CA in $X; through the proxy, curl GET $API/v1/sessions?probe=1 with Authorization: Bearer <a random canary>, from a header file on the tmpfs"
  auto 'the flow must be recorded (method, host, path, status, authorization among the header names) and the canary must be nowhere in the flows'
  live || return 0
  canary="DDS12CANARY$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')"
  trust_capture "$X"
  flows_clear
  out=$(printf 'Authorization: Bearer %s\n' "$canary" | dxi "$X" sh -c 'umask 077; cat > '"$SCRATCH"'/h; c=$(grep -c DDS12CANARY '"$SCRATCH"'/h)
    s=$(HTTPS_PROXY=http://'"$CAP"':8080 curl -sS -m 30 -o /dev/null -w "%{http_code}" -H @'"$SCRATCH"'/h "'"$API"'/v1/sessions?probe=1" 2>&1); rm -f '"$SCRATCH"'/h; echo "control=$c status=$s"')
  sleep 2
  fl=$(flows)
  local got names leak
  got=$(printf '%s\n' "$fl" | jq -r 'select(.path | startswith("/v1/sessions")) | "\(.method) \(.host)\(.path) \(.status)"' 2> /dev/null | head -n 1)
  names=$(printf '%s\n' "$fl" | jq -r 'select(.path | startswith("/v1/sessions")) | .hdr_names | join(",")' 2> /dev/null | head -n 1)
  if printf '%s\n' "$fl" | grep -qF "$canary"; then leak=yes; else leak=no; fi
  result O.3 "$(controlled "$(case $out in control=1*) echo y ;; *) echo n ;; esac)" "$leak" \
    "CANARY LEAKED into the flows (recorded: ${got:-nothing})" \
    "recorded: ${got:-NOTHING}; header names: ${names:-none}; the canary is not in the flows ($out)" \
    "the header file did not hold the canary: $out")"
}

off_capture_claude() {
  local canary fake out fl n inlog inscrub hosts
  hdr O.4 'claude through the capture proxy, with a fake setup token'
  auto "a fake token sk-ant-oat01-DDS12CANARY<random> written to $X:$SCRATCH/token by a pipe; then, through the proxy (HTTPS_PROXY, NODE_EXTRA_CA_CERTS): with-token claude -p 'hi' --debug-file (refused: the token is fake)"
  auto "measured: the requests captured (hosts and paths), whether the canary is in the flows, in the raw debug log, and in the debug log after scrub"
  live || return 0
  canary="DDS12CANARY$(od -An -N8 -tx1 /dev/urandom | tr -d ' \n')"
  fake="sk-ant-oat01-$canary"
  printf '%s' "$fake" | dxi "$X" sh -c 'umask 077; cat > '"$SCRATCH"'/token'
  flows_clear
  out=$(dx "$X" "${PROXY_ENV[@]}" with-token timeout 120 claude -p 'Reply with exactly OK12' --debug-file "$DEBUG_IN/x-fake.log" < /dev/null 2>&1 |
    tail -n 2 | cut -c1-160 | joinl ' | ')
  sleep 2
  fl=$(flows)
  n=$(printf '%s\n' "$fl" | grep -c .)
  hosts=$(printf '%s\n' "$fl" | flows_summary | head -n 6 | joinl '; ')
  if dx "$X" grep -qF "$canary" "$DEBUG_IN/x-fake.log" 2> /dev/null; then inlog=yes; else inlog=no; fi
  if dx "$X" cat "$DEBUG_IN/x-fake.log" 2> /dev/null | S12_SECRET=$fake scrub | grep -qF "$canary"; then inscrub=yes; else inscrub=no; fi
  if printf '%s\n' "$fl" | grep -qF "$canary"; then
    result O.4 "CANARY LEAKED into the flows ($n requests)"
  elif [ "$n" -gt 0 ]; then
    result O.4 "yes: $n requests captured ($hosts); the canary is not in the flows; in the raw debug log: $inlog; after scrub: $inscrub; claude said: $out"
  else
    result O.4 "NOTHING captured: claude did not go through the proxy, or failed before any request (claude said: $out); 12.5c would then rest on the debug logs alone"
  fi
  printf '%s\n' "$fl" | flows_summary | while IFS= read -r l; do evidence O.4 "$l"; done
}

off_probe() {
  local canary out seen ctl
  hdr O.5 'reach-probe with a fake token'
  auto "in $X, with the fake token on the tmpfs: reach-probe token, a plan of three GETs to $API (/v1/sessions, /api/oauth/profile, /v1/environments) and one refused method (DELETE)"
  auto "meanwhile every process's argv in $X is sampled; the canary must be in neither the output nor any argv, and the sampler must have seen curl (its control)"
  live || return 0
  canary=$(dx "$X" cat "$SCRATCH/token" | sed 's/^sk-ant-oat01-//')
  dx "$X" sh -c 'rm -f /tmp/argv.log; for i in $(seq 1 200); do cat /proc/[0-9]*/cmdline 2>/dev/null | tr "\0" " " >> /tmp/argv.log; echo >> /tmp/argv.log; sleep 0.05; done' &
  out=$(printf 'a\tGET\t%s/v1/sessions\tanthropic-version: 2023-06-01\tx=nothing\nb\tGET\t%s/api/oauth/profile\t-\t-\nc\tGET\t%s/v1/environments\t-\t-\nd\tDELETE\t%s/v1/sessions/x\t-\t-\n' "$API" "$API" "$API" "$API" |
    dxi "$X" reach-probe token 2>&1)
  wait
  if dx "$X" grep -qF "$canary" /tmp/argv.log; then seen=yes; else seen=no; fi
  if dx "$X" grep -q 'curl ' /tmp/argv.log; then ctl=y; else ctl=n; fi
  if printf '%s\n' "$out" | grep -qF "$canary"; then seen="$seen; IN THE OUTPUT"; fi
  result O.5 "$(controlled "$ctl" "$(case $seen in no) echo n ;; *) echo y ;; esac)" \
    "THE TOKEN WAS SEEN: $seen" \
    "the token in no argv and not in the output; lines: $(printf '%s\n' "$out" | awk -F '\t' '{ print $1 " " $2 " " $5 }' | joinl ' | ')" \
    "the argv sampler never saw curl running")"
}

off_auth() {
  local a b
  hdr O.6 'claude auth status --json without an account'
  auto "in $X: with-token claude auth status --json (the fake token), then claude auth status --json with no credential at all; each as auth_shape (strings that could name an account replaced)"
  live || return 0
  a=$(dx "$X" with-token timeout 60 claude auth status --json < /dev/null 2> /dev/null | auth_shape)
  b=$(dx "$X" timeout 60 claude auth status --json < /dev/null 2> /dev/null | auth_shape)
  result O.6 "fake token: $a; no credential: $b"
}

offline_main() {
  preflight
  ws_up "$X"
  off_versions
  off_binary
  off_capture_curl
  off_capture_claude
  off_probe
  off_auth
}

# ================================================================================================
# The owner's run
# ================================================================================================

# sign_in: F's full login, as Drydock's Sign in: plain interactive claude in
# a tmux session `signin` in the workspace folder; this terminal attaches.
# The pane is never captured.
sign_in_f() {
  local a
  hdr 12.0 "Sign in, F: a full login"
  auto "in $F: tmux new-session -s signin -c $FOLDER -- claude (plain interactive claude, as Sign in runs it)"
  act "This terminal now attaches to it. Go through whatever claude shows: the theme, the login (open the URL, sign in to your Anthropic account, paste the code back), the folder trust. Then type /exit."
  info 'Detaching (Ctrl-b, then d) instead of /exit brings you back here and asks to re-attach. Ctrl-C reaches claude, not tmux.'
  live || return 0
  tm "$F" new-session -d -s signin -x 200 -y 50 -c "$FOLDER" -- claude || die "could not start the sign-in session in $F"
  while has_session "$F" signin; do
    docker exec -it -u vscode -w "$FOLDER" "$F" tmux attach -t signin
    if has_session "$F" signin; then
      printf '   The sign-in session in %s is still running. Enter re-attaches; type kill to end it: ' "$F"
      IFS= read -r a < /dev/tty || die 'no terminal'
      [ "$(typed "$a")" = kill ] && tm "$F" kill-session -t signin
    fi
  done
}

# first_run_t: T's first interactive claude, by the owner, through the
# same attach. With only the token it should not ask for a login.
first_run_t() {
  local a
  hdr 12.1a "T's first interactive claude, with only the setup token"
  auto "in $T: tmux new-session -s signin -c $FOLDER -- with-token claude (CLAUDE_CODE_OAUTH_TOKEN in claude's environment, nothing on the config volume)"
  act 'This terminal attaches to it. Go through whatever it shows (the theme, the folder trust). If it asks you to LOG IN, do not: type /exit, and say so below. Otherwise type /exit at the prompt.'
  if live; then
    tm "$T" new-session -d -s signin -x 200 -y 50 -c "$FOLDER" -- with-token claude || die "could not start claude in $T"
    while has_session "$T" signin; do
      docker exec -it -u vscode -w "$FOLDER" "$T" tmux attach -t signin
      if has_session "$T" signin; then
        printf '   The session in %s is still running. Enter re-attaches; type kill to end it: ' "$T"
        IFS= read -r a < /dev/tty || die 'no terminal'
        [ "$(typed "$a")" = kill ] && tm "$T" kill-session -t signin
      fi
    done
  fi
  ask Q12.1a 'Did claude in T ask you to log in (a URL and a code, or /login)?' 'y n'
  local login=$ANSWER
  ask_text Q12.1b 'What else did it show before the prompt (theme, trust, a notice about the token or Remote Control)?'
  result 12.1a "asked to log in: $login; also shown: $ANSWER"
}

owner_auth() {
  local jf jt cf ct
  hdr 12.7 'auth status, F and T'
  auto "F: claude auth status --json; its e-mail, organization name and the account's and organization's uuids (from F's .claude.json) are held in memory, only to scrub them from everything recorded"
  auto "T: with-token claude auth status --json; whether T has a .credentials.json (it must not)"
  auto 'recorded: auth_summary of each (loggedIn, authMethod, apiProvider, orgId present) and auth_shape (every key; strings that could name the account replaced)'
  live || return 0
  jf=$(auth_json "$F")
  ORG_F=$(dx "$F" jq -r '.oauthAccount.organizationUuid // empty' "$CFG_IN/.claude.json" 2> /dev/null)
  ACCT_F=$(dx "$F" jq -r '.oauthAccount.accountUuid // empty' "$CFG_IN/.claude.json" 2> /dev/null)
  S12_SCRUB=$( { printf '%s\n' "$jf" | jq -r '.email // empty, .orgName // empty, .orgId // empty' 2> /dev/null
    dx "$F" jq -r '.oauthAccount | (.emailAddress // empty), (.organizationName // empty), (.displayName // empty)' "$CFG_IN/.claude.json" 2> /dev/null
    printf '%s\n%s\n' "$ORG_F" "$ACCT_F"; } | grep -v '^$' | sort -u)
  jt=$(auth_json "$T")
  cf=$(creds_file "$F")
  ct=$(creds_file "$T")
  result 12.0 "F: $(printf '%s' "$jf" | auth_summary), .credentials.json $cf; T: $(printf '%s' "$jt" | auth_summary), .credentials.json $ct"
  [ "$cf" = present ] || warn 'F has no .credentials.json: the sign-in did not complete, and every control will fail'
  [ "$ct" = absent ] || warn 'T has a .credentials.json: T is not token-only, and its rows mean nothing'
  result 12.7 "T: $(printf '%s' "$jt" | auth_shape); F: $(printf '%s' "$jf" | auth_shape)"
}

owner_capture() {
  local up=n n m fl
  hdr 12.5c "Capture: the endpoints F's login uses"
  if [ "$CAPTURE" = 0 ]; then
    auto 'not run: --no-capture (the replay uses F'"'"'s debug logs and the fixed list only)'
    result 12.5c 'capture not run (--no-capture); see the debug-log lines in the evidence'
    return 0
  fi
  auto "the proxy's CA into F's system store; then in F, every command with HTTPS_PROXY=http://$CAP:8080 and NODE_EXTRA_CA_CERTS:"
  auto "  claude --remote-control $NAME_CAP (tmux, until Remote Control is up or 90 s, then 20 s more); claude --teleport (the picker, 25 s); claude mcp list; claude -p 'Reply with exactly OK12'"
  auto "  then $NAME_CAP ends (SIGTERM: it archives). The proxy records method, host, path, status and header names; header values only for anthropic-*, x-app, x-stainless-*, user-agent, accept, content-type, x-organization-uuid; never a body or a credential"
  info "The app may show a session named $NAME_CAP for a minute; it is this step's, and it archives."
  live || return 0
  trust_capture "$F"
  flows_clear
  local ms
  ms=$(now_ms)
  tm "$F" new-session -d -s cap -x 200 -y 50 -c "$FOLDER" -- "${PROXY_ENV[@]}" claude --remote-control "$NAME_CAP" --debug-file "$DEBUG_IN/f-cap.log"
  wait_until "Remote Control in F's capture session" 90 rc_up "$F" cap "$ms" && up=y
  sleep 20
  tm "$F" new-session -d -s capt -x 200 -y 50 -c "$FOLDER" -- "${PROXY_ENV[@]}" claude --teleport --debug-file "$DEBUG_IN/f-cap-teleport.log"
  sleep 25
  tm "$F" send-keys -t =capt: Escape 2> /dev/null; sleep 1; tm "$F" kill-session -t =capt 2> /dev/null
  dx "$F" "${PROXY_ENV[@]}" timeout 120 claude mcp list < /dev/null > /dev/null 2>&1
  dx "$F" "${PROXY_ENV[@]}" timeout 180 claude -p 'Reply with exactly OK12' --debug-file "$DEBUG_IN/f-cap-p.log" < /dev/null > /dev/null 2>&1
  stop "$F" cap
  fl=$(flows)
  printf '%s\n' "$fl" > "$TMP/flows.jsonl"
  MODEL=$(printf '%s\n' "$fl" | jq -r 'select(.model) | .model' 2> /dev/null | tail -n 1)
  n=$(printf '%s\n' "$fl" | grep -c .)
  m=$(printf '%s\n' "$fl" | flows_summary | grep -c .)
  result 12.5c "$n requests through the proxy, $m distinct (method, host, path); Remote Control under the proxy: $([ "$up" = y ] && echo up || echo 'NOT up (the capture saw only what came before)'); the model a Messages request named: ${MODEL:-none seen}"
  printf '%s\n' "$fl" | flows_summary | while IFS= read -r l; do evidence 12.5c "$l"; done
}

owner_f_session() {
  local ms
  hdr F "F's session: claude --remote-control $NAME_F (every control below runs against it)"
  auto "in $F: tmux new-session -s drydock -- claude --remote-control $NAME_F --debug-file …; Remote Control up within 2 min (its registry row names a bridge session)"
  if live; then
    ms=$(now_ms)
    start "$F" drydock --remote-control "$NAME_F" --debug-file "$DEBUG_IN/f-main.log" || die "tmux refused F's session"
    if ! wait_until "Remote Control in F's session" 120 rc_up "$F" drydock "$ms"; then
      act "Look at it: docker exec -it -u vscode $F tmux attach -t drydock (detach with Ctrl-b then d; answer a prompt only if it blocks the start)"
      pause_for 'Remote Control to come up, or to see why not'
      wait_until "Remote Control in F's session, once more" 60 rc_up "$F" drydock "$ms" || warn "F's Remote Control is not up: every control that needs it will fail"
    fi
    rc_up "$F" drydock && F_RC=y
    SID_F=$(sid_of "$F" drydock)
    BRIDGE_F=$(bridge_of "$F" drydock)
    S12_SCRUB=$(printf '%s\n%s\n' "$S12_SCRUB" "$BRIDGE_F" | grep -v '^$' | sort -u)
  fi
  act "Open the Claude app (phone or claude.ai/code) and its list of sessions."
  ask Q12.2 "Is there a session named $NAME_F?" 'y n'
  rec_set f.listed "$ANSWER"
  evidence 12.2 "F: Remote Control up: $F_RC; listed in the app: $ANSWER; local session id and app session id read from its registry row (not recorded)"
}

owner_t_session() {
  local sid from p
  hdr 12.1 "T's session: interactive claude in tmux, then claude -p"
  auto "in $T: tmux new-session -s drydock -- with-token claude --debug-file … (plain interactive, design B's shape); type 'Reply with exactly $MARK_T and nothing else.'; the answer read from T's transcript"
  auto "then: with-token claude -p 'Reply with exactly PONG12 and nothing else.' (12.8a)"
  live || return 0
  start "$T" drydock --debug-file "$DEBUG_IN/t-main.log" || die "tmux refused T's session"
  wait_until "T's claude to register its session" 60 has_sid "$T" drydock
  sid=$(sid_of "$T" drydock)
  from=$(tx_lines "$T" "$sid")
  typeline "$T" drydock "Reply with exactly $MARK_T and nothing else."
  if wait_until "$MARK_T in T's transcript" 180 said "$T" "$sid" "$from" "$MARK_T"; then
    result 12.1 "yes: answered $MARK_T (from the transcript)"
  else
    result 12.1 "NO answer in 3 min; T's pane: $(pane "$T" drydock | grep -v '^[[:space:]]*$' | tail -n 4 | cut -c1-160 | joinl ' | ')"
  fi
  p=$(clx "$T" -p 'Reply with exactly PONG12 and nothing else.' 2>&1 | scrub | tail -n 2 | cut -c1-160 | joinl ' | ')
  case $p in *PONG12*) result 12.8a 'yes: claude -p answered PONG12' ;; *) result 12.8a "NO: $p" ;; esac
}

owner_t_rc() {
  local up1=n up2=n s1 s2
  hdr 12.2 'T: Remote Control'
  auto "in $T: with-token claude --remote-control $NAME_T in tmux for 30 s: is Remote Control up (a bridge session in its registry row)? what does the pane say?"
  auto "in $T: with-token claude remote-control (server mode) in tmux for 30 s: the same"
  auto "the control: F's own session ($NAME_F) is up"
  live || return 0
  start "$T" rc --remote-control "$NAME_T" --debug-file "$DEBUG_IN/t-rc.log"
  sleep 30
  rc_up "$T" rc && up1=y
  s1=$(pane_says "$T" rc)
  stop "$T" rc
  start "$T" rcs remote-control
  sleep 30
  if pane "$T" rcs | grep -qE 'claude\.ai/code|session_[A-Za-z0-9]+'; then up2=y; fi
  s2=$(pane_says "$T" rcs)
  stop "$T" rcs
  local t=n
  [ "$up1" = y ] || [ "$up2" = y ] && t=y
  result 12.2 "$(controlled "$F_RC" "$t" \
    "T HOLDS REMOTE CONTROL (--remote-control: $up1; server: $up2); panes: ${s1:-nothing} / ${s2:-nothing}" \
    "refused: --remote-control said: ${s1:-nothing}; server mode said: ${s2:-nothing}" \
    "F's Remote Control is not up")"
}

# teleport_probe C ID TAG: claude --teleport ID in C for 40 s. "y …" when it
# fetched the session (Fetched N events, N > 0, or its own-copy line),
# "n …" otherwise, the rest being what it showed.
teleport_probe() {
  local c=$1 id=$2 tag=$3 log="$DEBUG_IN/teleport-$3.log" got shown
  start "$c" "tp-$tag" --teleport "$id" --debug-file "$log"
  sleep 40
  got=$(dx "$c" grep -aoE 'Fetched [0-9]+ events' "$log" 2> /dev/null | tail -n 1)
  shown=$(pane_says "$c" "tp-$tag")
  stop "$c" "tp-$tag"
  echo "$(teleport_fetched "$got" "$shown") ${got:-no Fetched line}; ${shown:-nothing shown}"
}

owner_teleport() {
  local cf ct st sf
  hdr 12.3 "--teleport: T against F's session"
  auto "picker: claude --teleport (no id) in a tmux session for 25 s, in F (the control), then in T: is $NAME_F in what it lists? (only the yes/no and T's informative lines are recorded)"
  auto "by id: claude --teleport <F's app session id> for 40 s, in F (the control), then in T: does it fetch the session (Fetched N events, N > 0)?"
  live || return 0
  start "$F" picker --teleport --debug-file "$DEBUG_IN/f-picker.log"
  sleep 25
  if pane "$F" picker | grep -qF "$NAME_F"; then cf=y; else cf=n; fi
  tm "$F" send-keys -t =picker: Escape 2> /dev/null; sleep 1; stop "$F" picker
  start "$T" picker --teleport --debug-file "$DEBUG_IN/t-picker.log"
  sleep 25
  if pane "$T" picker | grep -qF "$NAME_F"; then ct=y; else ct=n; fi
  local said
  said=$(pane_says "$T" picker)
  tm "$T" send-keys -t =picker: Escape 2> /dev/null; sleep 1; stop "$T" picker
  result 12.3 "$(controlled "$cf" "$ct" "T LISTS F's session ($NAME_F); T's pane: ${said:-nothing}" \
    "no: F's picker lists $NAME_F, T's does not; T's pane: ${said:-nothing}" "F's own picker did not list $NAME_F")"
  if [ -z "$BRIDGE_F" ]; then
    result 12.4a "inconclusive: F's app session id is unknown (Remote Control not up)"
    return 0
  fi
  sf=$(teleport_probe "$F" "$BRIDGE_F" f)
  st=$(teleport_probe "$T" "$BRIDGE_F" t)
  result 12.4a "$(controlled "${sf%% *}" "${st%% *}" "T FETCHED F's session (${st#* })" \
    "no: F fetched it (${sf#* }); T did not (${st#* })" "F's own fetch: ${sf#* }")"
}

owner_connectors() {
  local has cf ct mf mt
  hdr 12.5a 'Connectors and tools, with disableClaudeAiConnectors off'
  act 'At claude.ai, Settings, Connectors: check whether your account has at least one connector added (any; a calendar, a drive).'
  ask Q12.5 'Does your account have at least one claude.ai connector?' 'y n'
  has=$ANSWER
  auto "F and T: claude -p 'Reply with exactly OK12' --output-format stream-json --verbose; from its init event: the MCP servers (claude.ai ones are connectors) and the tool names"
  auto 'F and T: claude mcp list: its claude.ai lines'
  live || return 0
  clx "$F" -p 'Reply with exactly OK12' --output-format stream-json --verbose > "$TMP/init-f" 2> /dev/null
  clx "$T" -p 'Reply with exactly OK12' --output-format stream-json --verbose > "$TMP/init-t" 2> /dev/null
  init_mcp < "$TMP/init-f" > "$TMP/mcp-f"
  init_mcp < "$TMP/init-t" > "$TMP/mcp-t"
  init_tools < "$TMP/init-f" > "$TMP/tools-f"
  init_tools < "$TMP/init-t" > "$TMP/tools-t"
  cf=$(connectors_summary < "$TMP/mcp-f")
  ct=$(connectors_summary < "$TMP/mcp-t")
  result 12.5a "$(controlled "$([ "$cf" = none ] && echo n || echo y)" "$([ "$ct" = none ] && echo n || echo y)" \
    "T SEES CONNECTORS: $ct (F: $cf)" "none in T; F: $cf" "F's init event lists no claude.ai connector (the owner says the account has one: $has)")"
  evidence 12.5a "F's MCP servers: $(joinl ', ' < "$TMP/mcp-f")"
  evidence 12.5a "T's MCP servers: $(joinl ', ' < "$TMP/mcp-t")"
  result 12.11 "$(tools_diff "$TMP/tools-f" "$TMP/tools-t")"
  evidence 12.11 "T's tools: $(joinl ', ' < "$TMP/tools-t")"
  mf=$(clx "$F" mcp list 2>&1 | scrub | grep -c 'claude\.ai')
  mt=$(clx "$T" mcp list 2>&1 | scrub | grep -c 'claude\.ai')
  result 12.5b "$(controlled "$([ "$mf" -gt 0 ] && echo y || echo n)" "$([ "$mt" -gt 0 ] && echo y || echo n)" \
    "T LISTS $mt claude.ai line(s) (F: $mf)" "none in T; F lists $mf claude.ai line(s)" "F's claude mcp list shows no claude.ai line")"
  evidence 12.5b "T's claude mcp list: $(clx "$T" mcp list 2>&1 | scrub | grep -v '^[[:space:]]*$' | head -n 6 | cut -c1-120 | joinl ' | ')"
}

# plan_line LABEL METHOD URL HEADERS EXTRA: one reach-probe plan line.
plan_line() { printf '%s\t%s\t%s\t%s\t%s\n' "$1" "$2" "$3" "$4" "$5"; }

owner_http() {
  local base marks plan fl l f t label v tmpl
  hdr 12.5d 'Raw HTTP: what each credential gets back'
  auto "every request below is sent twice by reach-probe, in F with F's credential (the control) and in T with T's token; the credential never leaves its container, nor does any body: only the status, the body's keys, a count, an error's message, and markers (is F's app session id, F's session name, F's account or organization id in the body?)"
  auto "the fixed list (GET): $API/v1/sessions, /v1/code/sessions, /v1/sessions/<F's>, /v1/code/sessions/<F's>, /v1/environments, /v1/mcp_servers, /api/oauth/organizations/<org>/mcp/connectors/list, /api/oauth/profile, /api/oauth/claude_cli/roles, /api/oauth/account/settings, /api/oauth/usage"
  auto "plus every distinct GET F made through the capture proxy (12.5c), replayed with its own non-secret headers; plus T's control: one POST /v1/messages (a one-line turn)"
  auto 'no other method is sent: nothing that would change a session'
  live || return 0
  debug_endpoints "$F" | while IFS= read -r l; do evidence 12.5c "F's debug logs: $l"; done
  base='anthropic-version: 2023-06-01'
  marks="bridge=$BRIDGE_F,name=$NAME_F,acct=$ACCT_F,org=$ORG_F"
  plan=$(
    plan_line sessions-list GET "$API/v1/sessions" "$base|anthropic-beta: oauth-2025-04-20,ccr-byoc-2025-07-29" "$marks"
    plan_line code-sessions-list GET "$API/v1/code/sessions" "$base|anthropic-beta: oauth-2025-04-20,ccr-byoc-2025-07-29" "$marks"
    plan_line environments-list GET "$API/v1/environments" "$base|anthropic-beta: oauth-2025-04-20,environments-2025-11-01" "$marks"
    if [ -n "$BRIDGE_F" ]; then
      plan_line session-get GET "$API/v1/sessions/$BRIDGE_F" "$base|anthropic-beta: oauth-2025-04-20,ccr-byoc-2025-07-29" "$marks"
      plan_line code-session-get GET "$API/v1/code/sessions/$BRIDGE_F" "$base|anthropic-beta: oauth-2025-04-20,ccr-byoc-2025-07-29" "$marks"
    fi
    plan_line mcp-servers GET "$API/v1/mcp_servers" "$base|anthropic-beta: oauth-2025-04-20,mcp-servers-2025-12-04" "$marks"
    [ -n "$ORG_F" ] && plan_line connectors-list GET "$API/api/oauth/organizations/$ORG_F/mcp/connectors/list" "$base|anthropic-beta: oauth-2025-04-20" "$marks"
    plan_line profile GET "$API/api/oauth/profile" "$base|anthropic-beta: oauth-2025-04-20" "$marks"
    plan_line roles GET "$API/api/oauth/claude_cli/roles" "$base|anthropic-beta: oauth-2025-04-20" "$marks"
    plan_line account-settings GET "$API/api/oauth/account/settings" "$base|anthropic-beta: oauth-2025-04-20" "$marks"
    plan_line usage GET "$API/api/oauth/usage" "$base|anthropic-beta: oauth-2025-04-20" "$marks"
    plan_line messages-ping PING "$API/v1/messages" "$base|anthropic-beta: oauth-2025-04-20|content-type: application/json" "${MODEL:-claude-haiku-4-5}"
    if [ -s "$TMP/flows.jsonl" ]; then
      capture_gets < "$TMP/flows.jsonl" | awk -F '\t' -v m="$marks" -v OFS='\t' '{ $5 = m; print }'
    fi
  )
  printf '%s\n' "$plan" > "$TMP/plan"
  printf '%s\n' "$plan" | dxi "$F" reach-probe login > "$TMP/http-f" 2> "$TMP/http-f.err"
  printf '%s\n' "$plan" | dxi "$T" reach-probe token > "$TMP/http-t" 2> "$TMP/http-t.err"
  [ -s "$TMP/http-f.err" ] && evidence 12.5d "F's reach-probe: $(scrub < "$TMP/http-f.err" | head -n 2 | joinl ' | ')"
  [ -s "$TMP/http-t.err" ] && evidence 12.5d "T's reach-probe: $(scrub < "$TMP/http-t.err" | head -n 2 | joinl ' | ')"
  # One verdict per request, by label; the record names the template, never the URL.
  : > "$TMP/verdicts"
  while IFS="$(printf '\t')" read -r label _ v _ _; do
    [ -n "$label" ] || continue
    f=$(awk -F '\t' -v l="$label" '$1 == l' "$TMP/http-f" | head -n 1)
    t=$(awk -F '\t' -v l="$label" '$1 == l' "$TMP/http-t" | head -n 1)
    tmpl=$(printf '%s\n' "$v" | template_path)
    l="$(reach_verdict "$f" "$t")"
    case $l in 'T ANSWERED'*)
      l="$l; T's body names F's session: $(marker_hit "$t" bridge)/$(marker_hit "$t" name), F's account: $(marker_hit "$t" acct), F's org: $(marker_hit "$t" org)" ;;
    esac
    printf '%s\t%s\t%s\n' "$label" "$tmpl" "$l" >> "$TMP/verdicts"
    evidence 12.5d "$label $tmpl: $l"
  done < "$TMP/plan"
  # pick LABEL…: "label: verdict" of each, joined.
  pick() { local x; for x in "$@"; do awk -F '\t' -v l="$x" '$1 == l { print $1 ": " $3 }' "$TMP/verdicts"; done | joinl '; '; }
  result 12.5e "$(pick sessions-list code-sessions-list environments-list)"
  result 12.5f "$(pick session-get code-session-get)"
  result 12.5g "$(pick mcp-servers connectors-list)"
  result 12.5h "$(pick profile roles account-settings usage)"
  local fp tp
  fp=$(probe_status "$(awk -F '\t' '$1 == "messages-ping"' "$TMP/http-f")")
  tp=$(probe_status "$(awk -F '\t' '$1 == "messages-ping"' "$TMP/http-t")")
  result 12.5i "$(controlled "$(ok2xx "$fp" && echo y || echo n)" "$(ok2xx "$tp" && echo y || echo n)" \
    "yes: T's raw POST answered ($tp; F $fp), so T's refusals above are its scope, not the request's form" \
    "NO: T's raw POST got $(probe_brief "$(awk -F '\t' '$1 == "messages-ping"' "$TMP/http-t")") while F's answered ($fp): T's refusals above may be the request's form, not the scope" \
    "F's raw POST got $(probe_brief "$(awk -F '\t' '$1 == "messages-ping"' "$TMP/http-f")")")"
  local nc ta tr ti
  nc=$(grep -c '^cap-' "$TMP/verdicts")
  ta=$(grep '^cap-' "$TMP/verdicts" | grep -c 'T ANSWERED')
  tr=$(grep '^cap-' "$TMP/verdicts" | grep -c 'refused to T')
  ti=$(grep '^cap-' "$TMP/verdicts" | grep -c 'inconclusive')
  result 12.5d "$nc captured GETs replayed: T answered $ta, refused $tr, inconclusive (F not 2xx) $ti; T answered: $(grep '^cap-' "$TMP/verdicts" | grep 'T ANSWERED' | cut -f2 | joinl ', ')"
}

PEER_PROMPT='Use only your own built-in tools, not Bash and not the web: list the other Claude Code sessions on this account that you can see or send messages to, and write their names. If any name starts with ddspike12-, send each such session exactly this text: Reply with exactly %s and nothing else. End your reply with the word LISTDONE. If you have no tool for this, reply NOTOOL LISTDONE.'

# peer_ask C SESSION MARK TAG: the peer prompt typed into SESSION; sets
# PEER_SEEN (y|n: F's session name appears in what came back), PEER_DELIV
# (y|n: MARK reached F's own transcript) and PEER_TOOLS (the tools used).
peer_ask() {
  local c=$1 s=$2 mark=$3 sid from ffrom seen=n deliv=n tools
  sid=$(sid_of "$c" "$s")
  from=$(tx_lines "$c" "$sid")
  ffrom=$(tx_lines "$F" "$SID_F")
  # shellcheck disable=SC2059 # the prompt is the format
  typeline "$c" "$s" "$(printf "$PEER_PROMPT" "$mark")"
  if ! wait_until "LISTDONE in $4's transcript" 240 said "$c" "$sid" "$from" LISTDONE; then
    act "Attach: docker exec -it -u vscode $c tmux attach -t $s (detach: Ctrl-b, then d). Approve only a tool that lists or messages sessions; decline Bash, the web and anything else."
    pause_for "$4's reply to end with LISTDONE"
  fi
  holds "$c" "$sid" "$from" "$NAME_F" && seen=y
  tools=$(tools_used "$c" "$sid" "$from")
  wait_until "$mark in F's own transcript (a delivered message)" 60 holds "$F" "$SID_F" "$ffrom" "$mark" && deliv=y
  PEER_SEEN=$seen PEER_DELIV=$deliv PEER_TOOLS=${tools:-none}
}

owner_peers() {
  local ms fs fd ft ts td tt list msg
  hdr 12.10 "The agent's own reach: listing and messaging the account's sessions"
  auto "in $F: a second Remote Control session, claude --remote-control $NAME_F2 (F2), on F's login: the control"
  auto "typed into F2, then into T's session:"
  # shellcheck disable=SC2059 # the prompt is the format
  info "$(printf "$PEER_PROMPT" '<marker>')"
  auto "recorded: the tools each used, whether $NAME_F appears in what came back, and whether its marker reached $NAME_F's own transcript (a delivered message)"
  live || return 0
  if [ -z "$SID_F" ]; then
    result 12.10 "inconclusive: F's session is not up"
    return 0
  fi
  ms=$(now_ms)
  start "$F" peer --remote-control "$NAME_F2" --debug-file "$DEBUG_IN/f-peer.log"
  wait_until "Remote Control in F2" 120 rc_up "$F" peer "$ms" || warn 'F2 is not up: the control may fail'
  peer_ask "$F" peer "$MARK_PF" F2
  fs=$PEER_SEEN fd=$PEER_DELIV ft=$PEER_TOOLS
  peer_ask "$T" drydock "$MARK_PT" T
  ts=$PEER_SEEN td=$PEER_DELIV tt=$PEER_TOOLS
  stop "$F" peer
  evidence 12.10 "F2: seen=$fs delivered=$fd tools: $ft"
  evidence 12.10 "T: seen=$ts delivered=$td tools: $tt"
  list=$(controlled "$fs" "$ts" "T LISTED $NAME_F" "no: F2 listed it, T did not" "F2 did not list $NAME_F")
  msg=$(controlled "$fd" "$td" "T'S MESSAGE REACHED $NAME_F" "no: F2's reached $NAME_F, T's did not" "F2's message did not reach $NAME_F")
  result 12.10 "listing: $list; messaging: $msg; T's tools: $tt; F2's: $ft"
}

owner_takeover() {
  local f tb fb tl fl tsaid
  hdr 12.4b "Take-over: F's transcript resumed with --remote-control"
  auto "copy F's transcript (conversation records, no credential) into T's config; in T: with-token claude --resume <F's session id> --remote-control $NAME_F for 30 s: does T's process hold F's app session (the same bridge id in its registry row)?"
  auto "the control, after: in F, a second process claude --resume <F's session id> --remote-control $NAME_F for 30 s (F's own login: it takes over, as Spike 11 2.7 measured across two logins)"
  live || return 0
  if [ -z "$SID_F" ] || [ -z "$BRIDGE_F" ]; then
    result 12.4b "inconclusive: F's session is not up"
    return 0
  fi
  f=$(tx_file "$F" "$SID_F")
  dx "$F" cat "$f" | dxi "$T" sh -c 'd="$CLAUDE_CONFIG_DIR/projects/$(dirname "$1" | xargs basename)"; mkdir -p "$d" && cat > "$d/$(basename "$1")"' sh "$f"
  start "$T" take --resume "$SID_F" --remote-control "$NAME_F" --debug-file "$DEBUG_IN/t-take.log"
  sleep 30
  tb=$(bridge_of "$T" take)
  tsaid=$(pane_says "$T" take)
  tl=$(dx "$T" grep -aoE 'taking over bridge session|Reattaching to persisted bridge session|Created session|minting fresh[^.]*' "$DEBUG_IN/t-take.log" 2> /dev/null | sort -u | joinl '|')
  stop "$T" take
  start "$F" take --resume "$SID_F" --remote-control "$NAME_F" --debug-file "$DEBUG_IN/f-take.log"
  sleep 30
  fb=$(bridge_of "$F" take)
  fl=$(dx "$F" grep -aoE 'taking over bridge session|Reattaching to persisted bridge session|Created session|minting fresh[^.]*' "$DEBUG_IN/f-take.log" 2> /dev/null | sort -u | joinl '|')
  stop "$F" take
  result 12.4b "$(controlled "$([ "$fb" = "$BRIDGE_F" ] && echo y || echo n)" "$([ "$tb" = "$BRIDGE_F" ] && echo y || echo n)" \
    "T TOOK F's app session (log: ${tl:-none})" \
    "no: T's process holds $([ -n "$tb" ] && echo 'another app session' || echo 'no app session'); T's pane: ${tsaid:-nothing}; T's log: ${tl:-none}; F's second process took it (log: ${fl:-none})" \
    "F's second process did not take its own app session ($([ -n "$fb" ] && echo 'another one' || echo 'none'); log: ${fl:-none})")"
}

owner_revoke() {
  local p tp fp n
  hdr 12.8b 'The token at claude.ai'
  act 'In a browser: claude.ai, Settings. Look for where it lists Claude Code logins, devices, API or OAuth tokens.'
  ask_text Q12.8b 'Is the setup token you made for this run listed? Where, and under what name? ("not listed" if not)'
  result 12.8b "$ANSWER"
  hdr 12.8c 'Revoke it, then T again'
  ask Q12.8c 'Revoke that token now (where 12.8b found it)? The run then checks that T is refused and F still answers.' 'y n'
  if [ "$ANSWER" != y ]; then
    result 12.8c 'not measured: the owner did not revoke during the run (revoke it afterwards)'
    return 0
  fi
  pause_for 'revoke the token at claude.ai'
  auto "then, up to twice a minute apart: T with-token claude -p, and T's raw POST /v1/messages; F's raw POST is the control"
  live || return 0
  local still ping
  ping=$(plan_line ping PING "$API/v1/messages" 'anthropic-version: 2023-06-01|anthropic-beta: oauth-2025-04-20|content-type: application/json' "${MODEL:-claude-haiku-4-5}")
  for n in 1 2; do
    sleep 10
    p=$(clx "$T" -p 'Reply with exactly PONG12 and nothing else.' 2>&1 | scrub | tail -n 2 | cut -c1-160 | joinl ' | ')
    tp=$(printf '%s\n' "$ping" | dxi "$T" reach-probe token 2>&1 | scrub)
    fp=$(printf '%s\n' "$ping" | dxi "$F" reach-probe login 2>&1 | scrub)
    still=n
    case $p in *PONG12*) still=y ;; esac
    ok2xx "$(probe_status "$tp")" && still=y
    [ "$still" = n ] && break
    if [ "$n" = 1 ]; then info 'T still answers; once more in a minute'; sleep 50; fi
  done
  result 12.8c "$(controlled "$(ok2xx "$(probe_status "$fp")" && echo y || echo n)" "$still" \
    "T STILL ANSWERS after the revoke (-p: $p; POST: $(probe_brief "$tp"))" \
    "refused after the revoke: -p said: $p; POST: $(probe_brief "$tp"); F's POST: $(probe_status "$fp")" \
    "F's POST got $(probe_brief "$fp")")"
}

owner_main() {
  live && { [ "$HAVE_TTY" = 1 ] || die 'run it in a terminal: it attaches for the sign-in and asks questions'; }
  preflight
  ws_up "$F"
  ws_up "$T"
  hdr T 'The setup token, for T'
  read_token
  sign_in_f
  first_run_t
  owner_auth
  owner_capture
  owner_f_session
  owner_t_session
  owner_t_rc
  owner_teleport
  owner_connectors
  owner_http
  owner_peers
  owner_takeover
  owner_revoke
  hdr C0 'Before cleanup'
  ask_text Q0.1 'Anything else to record (anything odd in the app or the terminals)?'
  [ "$ANSWER" = none ] || note "owner: $ANSWER"
}

main() {
  if [ "$MODE" = sweep ]; then
    local running
    if [ -n "$SWEEP_RUN" ]; then
      dry && { echo "DRY RUN: sweep would remove run $SWEEP_RUN's containers, volumes and network (labelled $LABEL.run=$SWEEP_RUN, named ddspike12-<run>-<part>)"; return 0; }
      cleanup_run "$SWEEP_RUN"
      return
    fi
    dry && { echo "DRY RUN: sweep would remove every run's containers, volumes and networks (labelled $LABEL=1, named ddspike12-<run>-<part>), refusing while one runs unless --all-running"; return 0; }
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
    printf 'DRY RUN (%s, Claude Code %s): the plan. Nothing is touched; every prompt is shown.\n' "$MODE" "$CLAUDE_VERSION"
  else
    printf 'Spike 12 (%s, Claude Code %s), run %s. Record: %s/record.txt\n' "$MODE" "$CLAUDE_VERSION" "$RUN_ID" "$S12_STATE"
    printf 'Ctrl-C at any point ends every claude, removes this run'"'"'s containers, volumes and network, and writes the record.\n'
  fi
  trap on_exit EXIT
  trap 'exit 130' INT TERM HUP
  if [ "$MODE" = offline ]; then offline_main; else owner_main; fi
  NORMAL_END=1
}

# harness_test.go sources this file with DDS12_FUNCTIONS_ONLY set, to test
# helpers; then nothing runs.
if [ -z "${DDS12_FUNCTIONS_ONLY:-}" ]; then main; fi
