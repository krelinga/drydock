# shellcheck shell=bash
# Spike 11b, stage 2's pre-build checks: the pure half. It sources the
# record store, the guards and the parsers of Spike 11's per-workspace
# harness (../harness-11-per-workspace/lib.sh: rec_set, answer, evidence,
# ours_name, scrub, auth_summary, gate_open, controlled, tx_kept, …) and
# replaces only what is this harness's own: its rows and how the record is
# rendered. Nothing here touches Docker, a terminal or the network, so
# harness_test.go runs it against fixtures. run.sh sources it.

S11B_HERE=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
# shellcheck source=../harness-11-per-workspace/lib.sh
. "$S11B_HERE/../harness-11-per-workspace/lib.sh"

# The rows, in order: "id|mode|what is measured". mode is the run.sh mode
# that measures the row: offline (Docker only, no account), owner (the
# owner's signed-in account: run.sh owner), l1 (run.sh l1, which owner mode
# also runs), or manual (owner steps the README gives; nothing scripts
# them). The report (../11-phone-terminal.md, "Stage 2's pre-build checks")
# has a result row for each id, which harness_test.go checks.
ROWS='C1.1|offline|the installer'"'"'s directories with XDG_DATA_HOME, XDG_STATE_HOME, XDG_CACHE_HOME and XDG_BIN_HOME set (claude install, a scratch HOME)
C1.2|offline|a Claude-specific setting naming those directories (the variable names in the pinned binary; static)
C1.3|offline|the shim on a fresh volume, run by the volume'"'"'s owner: the links, and what it runs
C1.4|offline|a second run of the shim: its own links counted as its own
C1.5|offline|the auto-updater, run by the fallback (signed out, onboarding seeded): where the update lands
C1.6|offline|the shim after that update: which binary, and by which path
C1.7|offline|after a rebuild keeping the volume
C1.8|offline|a downgrade through the shim (claude install <older>): the launcher, the versions kept, the shim'"'"'s choice
C1.9|offline|a rebuild after the downgrade: the shim'"'"'s choice against the installer'"'"'s current
C1.10|offline|claude update through the shim (the version run by its versions/<v> link): recognises its install, updates itself
C1.11|offline|comparison: claude update run by the volume'"'"'s own path
C1.12|offline|a running claude started by the shim: its version locks; an install SIGKILLed midway: what it leaves
C1.13|offline|the next install of that version, at once
C1.14|offline|another install killed midway, a docker restart, then its install
C1.15|offline|another install killed midway, a rebuild keeping the volume, then its install
C1.16|offline|the shim beside a killed install'"'"'s leftovers
C1.17|offline|the shim run as root (control: C1.3, the owner)
C1.18|offline|the shim run as a uid that does not own the volume
C1.19|offline|eight first runs at once (EEXIST)
C1.20|offline|an image with its own ~/.local/share/claude (a directory; a link elsewhere)
C1.21|offline|remote user node (uid 1001) with content in ~/.local: the links, an install, the content kept
C1.22|offline|control for C1.12: the locks when the binary runs at its install path (XDG naming the volume, no link); a stale lock after a rebuild
C1.23|offline|C1.12'"'"'s cause: the same version, container, folder and 15 s, in the installer'"'"'s default layout (no link, no XDG): the locks
C1.24|offline|the same with XDG naming a directory on the volume (no link): the locks
C2.1|offline|the wrapper'"'"'s version record: from the fallback, then from the volume
C2.2|offline|claude update beside a running session the shim started from the volume: the session'"'"'s process
C2.3|offline|the next start after that update: the wrapper'"'"'s record
C2.4|owner|a signed-in session from the updated binary: the record, Remote Control, an app turn
C2.5|owner|resume across a rebuild keeping the volume
C2.6|owner|an update beside the live session: it keeps answering in the same process; the next start'"'"'s record
C3.1|offline|--session-id given an id already in use (interactive and -p; control: a fresh id)
C3.2|offline|New session whose claude dies before its transcript exists, beside an older conversation: the restart
C3.3|offline|once <uuid>.jsonl exists: the restart'"'"'s flag and the conversation it opens
C3.4|offline|/clear and a turn, then a crash: what --continue opens
C3.5|offline|/clear with no turn after it, then a crash: what --continue opens
C3.6|offline|End session, then Restart session
C3.7|offline|control: --continue in a folder with no transcript
C3.8|owner|--continue --remote-control after End, then Restart session: app session, conversation
C3.9|owner|after claude is SIGKILLed (the wrapper'"'"'s crash path)
C3.10|owner|after docker restart, then Restart session
C3.11|owner|after a rebuild keeping the volume, then Restart session
C3.12|owner|after /clear and a turn: the newest conversation, not the stored uuid'"'"'s
C3.13|owner|after a conversation the app started
C3.14|owner|New session dying before its transcript, beside an older conversation (signed in)
C3.15|owner|the fallback, --resume <the newest transcript'"'"'s id>, if --continue did not reattach
C4.1|offline|claude -p in the folder after the session: its transcript, and what --continue then opens
C4.2|offline|what tells the transcripts apart (their entrypoint field)
C4.3|offline|claude -p in a git worktree of the folder: its project directory, and what --continue in the folder opens
C4.4|offline|what "newest" is: an older transcript touched
C4.6|offline|an interactive claude in the folder (a laptop one-off), a turn, /exit: what --continue then opens
C4.7|offline|C4.1 again: a fresh claude -p, checked to be the newest file, then a restart: what --continue opens
C4.5|owner|a sub-agent in a worktree, then claude -p in the folder: the project directory, what --continue and the newest file pick
L1h.0|offline|signed out (a scratch config, seeded): the logout with claudeimage'"'"'s build runs no hook or apiKeyHelper; control: each marker left
L1.1|l1|Claude Code logins claude.ai lists before the sign-in
L1.2|l1|after the throwaway volume'"'"'s sign-in (the control: +1)
L1.3|l1|after claude auth logout on it, with claudeimage'"'"'s pinned build
L1.4|l1|auth status after the logout
L1.5|l1|verdict: does the logout remove a login server-side
L1h.1|l1|signed in: markers the logout left (SessionStart, SessionEnd, apiKeyHelper)
L1h.2|l1|control: the same config under claude, with the logout'"'"'s build and flags: each marker
L1h.3|l1|verdict, per marker
S1|manual|trust under the shared layout: /signin, the projects entries, a new subfolder of a clone; control: /tmp/s1-control must ask
S6|manual|a Console (API key) login through Sign in, on a throwaway second instance'

# manual_why ID: why a manual row is not scripted.
manual_why() {
  case $1 in
    S1) echo 'owed: owner steps on the next real Sign in through the UI (README, "S1"); not scripted: it runs on the real fleet' ;;
    S6) echo 'owed, optional: owner steps on a throwaway second Drydock instance only (README, "S6"); never scripted against the real fleet' ;;
    *) echo 'not scripted' ;;
  esac
}

# render_record MODE: the run record, every row with an explicit value.
# Owner mode measures the l1 rows too.
render_record() {
  local mode=$1 id m name v
  printf 'Spike 11b, stage 2'"'"'s pre-build checks (docs/design/spikes/harness-11b-stage2-checks/run.sh %s)\n' "$mode"
  printf '%-20s %s\n' 'Run' "$(rec_or run.id unknown)"
  printf '%-20s %s\n' 'Script commit' "$(rec_or run.commit unknown)"
  printf '%-20s %s\n' 'Started' "$(rec_or run.started unknown)"
  printf '%-20s %s\n' 'Finished' "$(rec_or run.finished 'unknown (the record was rendered before the end)')"
  printf '%-20s %s\n' 'Claude Code (pinned)' "$(rec_or ver.claude 'unknown (not read)')"
  printf '%-20s %s\n' 'Latest release' "$(rec_or ver.latest 'unknown (not read)')"
  printf '%-20s %s\n' 'claudeimage' "$(rec_or ver.claudeimage 'unknown (not built)')"
  printf '%-20s %s\n' 'tmux (image)' "$(rec_or ver.tmux 'unknown (not read)')"
  printf '%-20s %s\n' 'Docker' "$(rec_or ver.docker 'unknown (not read)')"
  printf '%-20s %s\n' 'Cleanup' "$(rec_or cleanup "$STOPPED")"
  printf 'Rows:\n'
  printf '%s\n' "$ROWS" | while IFS='|' read -r id m name; do
    if [ "$m" = manual ]; then
      v=$(manual_why "$id")
    elif [ "$m" = "$mode" ] || { [ "$m" = l1 ] && [ "$mode" = owner ]; }; then
      v=$(rec_or "r.$id" "$STOPPED")
    else
      v="not run (the $m mode measures it: run.sh $m)"
    fi
    row "$id" "$name" "$v"
  done
  printf 'Answers (verbatim):\n'
  if [ -s "$S11_STATE/answers" ]; then
    awk -F '\t' '{ printf "  %-7s %s\n          -> %s\n", $1, $2, $3 }' "$S11_STATE/answers"
  else
    printf '  none\n'
  fi
  printf 'Evidence:\n'
  if [ -s "$S11_STATE/evidence" ]; then sed 's/^/  /' "$S11_STATE/evidence"; else printf '  none\n'; fi
  printf 'Notes:\n'
  if [ -s "$S11_STATE/notes" ]; then sed 's/^/  - /' "$S11_STATE/notes"; else printf '  none\n'; fi
}

# ---- this harness's parsers and verdicts ---------------------------------------------

# is_count N: a whole number an owner typed (a count of listed logins).
is_count() { case $1 in ''|*[!0123456789]*) return 1 ;; esac; [ "${#1}" -le 5 ]; }

# l1_verdict BEFORE AFTER-SIGN-IN AFTER-LOGOUT: L1's reading of the three
# counts. The +1 at the sign-in is the positive control: without it a count
# that does not drop proves nothing.
l1_verdict() {
  local b=$1 s=$2 l=$3
  if ! is_count "$b" || ! is_count "$s" || ! is_count "$l"; then
    echo "unreadable: the counts are not all numbers ($b, $s, $l)"
  elif [ "$s" -ne $((b + 1)) ]; then
    echo "inconclusive: the sign-in did not add one listed login ($b -> $s), so the control failed: claude.ai may not list one entry per login, and a count that does not drop at the logout proves nothing ($b -> $s -> $l)"
  elif [ "$l" -eq "$b" ]; then
    echo "yes: the logout removed the login server-side ($b -> $s -> $l)"
  elif [ "$l" -eq "$s" ]; then
    echo "NO: the logout left the login listed ($b -> $s -> $l): it deleted only local files, so decision 13 does nothing at claude.ai and goes back to the owner"
  else
    echo "unclear: $b -> $s -> $l (something else changed the list during the run)"
  fi
}

# marker_verdict WHAT CONTROL(y|n) LOGOUT(y|n): one L1h marker. The logout
# running nothing means something only if the control left the marker.
marker_verdict() {
  controlled "$2" "$3" "RAN: the logout ran the $1" "no: the logout ran no $1" "the control left no $1 marker"
}

# which_mode: stdin is drydock-claude-which's line; "volume <v>",
# "fallback <v>", or "unreadable".
which_mode() {
  awk 'NR == 1 { if (($1 == "volume" || $1 == "fallback") && $2 ~ /^[0-9]+\.[0-9]+\.[0-9]+$/) print $1 " " $2; else print "unreadable"; n = 1 }
    END { if (!n) print "unreadable" }'
}

# trace_counts: stdin is the shim's DRYDOCK_SHIM_TRACE lines from several
# runs; one line counting how each link was come by.
trace_counts() {
  awk '/made link/ { m++ } /EEXIST: link/ { e++ } /found own link/ { f++ } /leaving .* alone/ { l++ }
    END { printf "made %d, EEXIST then own %d, found own %d, left alone %d\n", m, e, f, l }'
}

# newest_version: stdin is a directory listing (one name per line); the
# highest exact X.Y.Z among them, as the shim reads share/versions/.
newest_version() {
  grep -E '^[0-9]+\.[0-9]+\.[0-9]+$' | sort -t. -k1,1n -k2,2n -k3,3n | tail -n 1
}

# opened SID EXPECTED OTHER…: which conversation a restart opened, by the
# registry's local id: "the stored uuid's", "the newest (<what>)", or which.
# Args: the id read, then pairs "label=id".
opened() {
  local got=$1 p
  shift
  [ -n "$got" ] || { echo 'unknown (no registry row)'; return; }
  for p in "$@"; do
    if [ "${p#*=}" = "$got" ]; then echo "${p%%=*}"; return; fi
  done
  echo "another conversation ($got)"
}
