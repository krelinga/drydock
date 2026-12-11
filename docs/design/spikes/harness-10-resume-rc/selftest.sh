#!/usr/bin/env bash
# Spike 10 — the harness's own checks, offline: no login, no claude, no tmux
# server, nothing started. Run it after editing lib.sh or run.sh.
#
#   ./selftest.sh     prints "selftest: ok", or each failure and exits 1
#
# What it holds:
#   - srv_title reads the title the app shows (the server's derived title)
#     and the name the session starts with, from debug lines shaped as
#     2.1.289 writes them; and nothing for another session's id.
#   - since tells a turn into the original (the server session's
#     `event_type=user`) from one into the hand-off's copy (its bridge's
#     `Injecting inbound user message`), only after the moment given, and
#     skips continuation lines (which sort after any timestamp).
#   - banner carries every line it is given, framed.
#   - typed drops the escape sequences a terminal can answer into a prompt
#     (the owner's 2026-12-11 answers began with one) and other control
#     bytes, and leaves plain text, brackets included, alone.
#   - run.sh's refusals for h35 (no WAIT_APP; no terminal on stdin), each
#     with a positive control: an accepted invocation gets past them to the
#     token guard, which refuses on the empty scratch before anything starts.
# Each negative here was watched failing with its guard removed.
set -uo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
T=$(mktemp -d /tmp/s10-selftest.XXXXXX)
trap 'rm -rf "$T"' EXIT
fail=0
no() { printf 'FAIL: %s\n' "$*"; fail=1; }
is() { [ "$2" = "$3" ] || no "$1: got '$2', want '$3'"; }   # is <what> <got> <want>
yes() { local w="$1"; shift; "$@" || no "$w"; }              # yes <what> <cmd...>
not() { local w="$1"; shift; ! "$@" || no "$w"; }            # not <what> <cmd...>
has() { grep -qxF -- "$3" <<<"$2" || no "$1: no line '$3'"; } # has <what> <text> <line>
# refused <what> <rc> <want rc> <out> <phrase>
refused() {
  if [ "$2" -eq "$3" ] && grep -qF -- "$5" <<<"$4"; then return 0; fi
  no "$1: rc $2 (want $3), output: $4"
}

# lib.sh, sourced on an empty scratch (it creates $T/run and $T/home only).
S="$T"; . "$HERE/lib.sh"

D="$T/srv.debug"
printf '%s\n' \
  '2026-12-10T21:16:34.667Z [DEBUG] [bridge:title] server title for session_01AAA: ddspike10-soft-quiche' \
  '2026-12-10T21:17:47.375Z [DEBUG] [bridge:title] derived title for session_01AAA: Remember the word QUOKKA1. Reply with exactly APP1 and nothing else.' \
  '2026-12-10T21:17:47.375Z [DEBUG] [bridge:title] derived title for session_01BBB: something else' \
  > "$D"
is "derived title" "$(srv_title "$D" session_01AAA derived)" "Remember the word QUOKKA1. Reply with exactly APP1 and nothing else."
is "server title" "$(srv_title "$D" session_01AAA server)" "ddspike10-soft-quiche"
is "no title for an unknown session" "$(srv_title "$D" session_01CCC derived)" ""
is "no title from a missing file" "$(srv_title "$T/nope" session_01AAA derived)" ""

O="$T/orig.debug"; A="$T/va.debug"
printf '%s\n' \
  '2026-12-10T21:17:47.373Z [DEBUG] SSETransport: Event seq=20 event_id=x event_type=user payload_type=user' \
  '{"continuation": "event_type=user"}' > "$O"
printf '%s\n' \
  '2026-12-10T21:21:32.067Z [DEBUG] [bridge:repl] Injecting inbound user message: Reply with exactly APP3 and nothing else. uuid=y' > "$A"
IN='Injecting inbound user message: Reply with exactly APP3'
yes "the original's turn, after the moment" since "$O" 2026-12-10T21:17:00 event_type=user
not "the original's turn, before the moment (a continuation line does not count)" since "$O" 2026-12-10T21:18:00 event_type=user
yes "the copy's turn, after the moment" since "$A" 2026-12-10T21:21:00 "$IN"
not "the copy's turn, before the moment" since "$A" 2026-12-10T21:22:00 "$IN"
not "the copy's turn is not the original's" since "$A" 2026-12-10T21:21:00 event_type=user
not "a missing file is no turn" since "$T/nope" 2026-12-10T21:00:00 event_type=user

B=$(banner "HUMAN STEP H3: x" "line one" "    Reply with exactly APP3")
has "banner heading" "$B" "##  HUMAN STEP H3: x"
has "banner line" "$B" "##      Reply with exactly APP3"
is "banner frame" "$(grep -cxE '#{78}' <<<"$B")" 2

# typed: the owner's 2026-12-11 answers began with a DECRQM report the
# terminal sent into the prompt. Controls first: plain text, and text that
# only looks like a sequence (no ESC), come through unchanged.
is "typed: plain answer (control)" "$(typed 'original yes, ddspike10a no')" 'original yes, ddspike10a no'
is "typed: bracket text without ESC (control)" "$(typed 'in [?1016;2$y] the env')" 'in [?1016;2$y] the env'
is "typed: a DECRQM report" "$(typed $'\e[?1016;2$yarchived, gone')" 'archived, gone'
is "typed: CSI colours and a cursor move" "$(typed $'\e[1;31min the\e[0m environment\e[2K')" 'in the environment'
is "typed: an OSC title, BEL and ST" "$(typed $'\e]0;t\ayes\e]2;u\e\\ no')" 'yes no'
is "typed: a two-byte ESC form" "$(typed $'\e=yes')" 'yes'
is "typed: a tab is a space, CR and a bare ESC go" "$(typed $'a\tb\rc\e')" 'a bc'

# run.sh's refusals. Each runs on an empty scratch, which has no credentials,
# so an invocation that gets past them is refused by the token guard (exit 3)
# before its trap is set: nothing is started either way.
R="$T/r"; mkdir -p "$R"
out=$(S="$R" WAIT_APP=0 "$HERE/run.sh" h35 </dev/null 2>&1); rc=$?
refused "h35 without WAIT_APP" "$rc" 2 "$out" "set WAIT_APP"
out=$(S="$R" WAIT_APP=5 "$HERE/run.sh" h35 </dev/null 2>&1); rc=$?
refused "h35 without a terminal" "$rc" 2 "$out" "stdin is not one"
out=$(S="$R" WAIT_APP=5 "$HERE/run.sh" picker </dev/null 2>&1); rc=$?
refused "WAIT_APP on picker" "$rc" 2 "$out" "for handoff and h35 only"
# Positive controls: past those refusals, to the token guard.
out=$(S="$R" WAIT_APP=5 "$HERE/run.sh" handoff </dev/null 2>&1); rc=$?
refused "handoff with WAIT_APP (control)" "$rc" 3 "$out" "cannot read expiresAt"
if command -v script >/dev/null 2>&1; then
  # script(1) gives run.sh a terminal; its own status is not run.sh's.
  out=$(S="$R" WAIT_APP=5 script -qec "$HERE/run.sh h35" /dev/null 2>&1)
  refused "h35 on a terminal (control)" 0 0 "$out" "cannot read expiresAt"
else
  echo "note: no script(1) on PATH; the h35-on-a-terminal control is skipped"
fi

[ "$fail" -eq 0 ] && { echo "selftest: ok"; exit 0; }
exit 1
