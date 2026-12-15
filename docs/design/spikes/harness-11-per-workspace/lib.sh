# shellcheck shell=bash
# Spike 11's per-workspace checks: the pure half. The run record, the
# verdicts, and the text the run parses. Nothing here touches Docker, a
# terminal or the network, so harness_test.go runs it against fixtures.
# run.sh sources it.
#
# The record lives in $S11_STATE, one small file per field, so a run cut off
# by Ctrl-C still renders every row: a row nothing reached says so. With
# S11_RECORD set (a path) and S11_MODE, every write also re-renders the whole
# record there (to a temp file, then a rename), so even a run killed with
# SIGKILL leaves a record holding everything up to its last write.

# ---- the record store -----------------------------------------------------------

s11_flush() {
  [ -n "${S11_RECORD:-}" ] || return 0
  render_record "${S11_MODE:-owner}" > "$S11_RECORD.tmp" 2> /dev/null && mv "$S11_RECORD.tmp" "$S11_RECORD"
}
rec_set() { printf '%s\n' "$2" > "$S11_STATE/f.$1"; s11_flush; }
rec_get() { if [ -f "$S11_STATE/f.$1" ]; then cat "$S11_STATE/f.$1"; fi; }
rec_or() {
  if [ -f "$S11_STATE/f.$1" ]; then cat "$S11_STATE/f.$1"; else printf '%s\n' "$2"; fi
}
# rec_add KEY TEXT: appends TEXT to a row, after a "; ".
rec_add() {
  if [ -f "$S11_STATE/f.$1" ]; then
    printf '%s; %s\n' "$(cat "$S11_STATE/f.$1")" "$2" > "$S11_STATE/f.$1.tmp" && mv "$S11_STATE/f.$1.tmp" "$S11_STATE/f.$1"
    s11_flush
  else
    rec_set "$1" "$2"
  fi
}
note() { printf '%s\n' "$1" >> "$S11_STATE/notes"; s11_flush; }
evidence() { printf '%-5s %s\n' "$1" "$2" >> "$S11_STATE/evidence"; s11_flush; }
# answer QID QUESTION ANSWER: a human's answer, kept verbatim.
answer() { printf '%s\t%s\t%s\n' "$1" "$2" "$3" >> "$S11_STATE/answers"; s11_flush; }

STOPPED='not run (the run stopped before this step)'

# The rows, in order: "id|mode|what is measured". mode is the run.sh mode
# that measures the row: owner (needs the owner's signed-in account),
# offline (needs Docker only), or manual (nothing scripts it; the report
# says why). The report (../11-phone-terminal.md) has a result row for each
# id, which harness_test.go checks.
ROWS='2.1|owner|A still signed in after B signs in (auth status: local, blind to a revoked token)
2.2|owner|A'"'"'s credential file rewritten by B'"'"'s sign-in (its mtime: moves only for A'"'"'s own writes)
2.3|owner|A refreshes and answers after B signs in (expiresAt forced past, then claude -p)
2.4|owner|A'"'"'s and B'"'"'s orgId
2.5|owner|A'"'"'s credential lists B'"'"'s session (claude --teleport picker in A; control: A'"'"'s own listed)
2.6|owner|A'"'"'s credential reads B'"'"'s session (claude --teleport <B'"'"'s id> in A; control: A'"'"'s own id)
2.7|owner|A'"'"'s credential takes B'"'"'s app session (B'"'"'s transcript resumed in A with --remote-control)
2.8|owner|B'"'"'s session after that take-over
2.9|owner|the app shows the turn A sent in B'"'"'s session
2.10|owner|Claude Code logins claude.ai lists, before the volumes are removed
2.11|owner|the same, after the volumes are removed with no logout
2.12|owner|the owner'"'"'s other logins still signed in at the end
3.1|owner|access-token expiry shortened before the sessions start
3.2|owner|A: a refresh during the soak (expiresAt moved)
3.3|owner|B: a refresh during the soak
3.4|owner|A: its session through the soak
3.5|owner|B: its session through the soak
3.6|owner|A: app turns answered at the soak'"'"'s start and end
3.7|owner|B: app turns answered at the soak'"'"'s start and end
3.8|owner|auth status through the soak
4.1|offline|auth status --json: no credential file
4.2|offline|auth status --json: blanked credential
4.3|offline|auth status --json: valid, far from expiry
4.4|offline|auth status --json: access token expired
4.5|offline|auth status --json: refreshTokenExpiresAt passed
4.6|offline|auth status --json: valid credential, no oauthAccount
4.15|offline|auth status --json: oauthAccount without organizationUuid (Spike 02)
4.7|owner|Sign in (A): the theme picker shown
4.8|owner|Sign in (A): the login shown
4.9|owner|Sign in (A): the folder trust shown
4.10|owner|Sign in (A): anything else before /exit
4.11|owner|after /exit: auth status (A, B)
4.12|owner|after /exit: what the pass left in .claude.json (A)
4.13|owner|Sign in (B): the same pass as A'"'"'s
4.14|owner|--remote-control starts without hanging (A, B)
5.1|offline|tmux new-session -- <argv>: run without sh -c
5.2|offline|control: one string is run by sh -c
5.3|owner|--session-id <uuid> with --remote-control <name> accepted (A, B)
5.4|owner|the app lists A'"'"'s session under its name
5.5|owner|the app lists B'"'"'s session under its name
6.1|owner|a turn typed in A'"'"'s pane answered (the marker)
6.2|owner|a turn from the app reaches A'"'"'s session
6.3|owner|End (SIGTERM), then Restart session
6.4|owner|claude SIGKILLed (the wrapper'"'"'s crash path)
6.5|owner|docker restart, then Restart session
6.6|owner|rebuild keeping the volumes, then Restart session
6.7|owner|the app after those four
6.8|owner|/clear typed in the pane: the local id and transcript
6.9|owner|a resume by the stored id after /clear reopens
6.10|owner|the app after /clear
6.11|owner|a new conversation from the app
6.12|owner|a session that never had a turn: its transcript
6.13|owner|claude --resume <that id>
6.14|owner|the wrapper restarting that session
6.15|offline|crash budget: a stand-in that crashes after 80 s
6.16|offline|the parked session: open, with its message
6.17|offline|End during a run: SIGTERM reaches claude
6.18|offline|the wrapper'"'"'s choice: --session-id, then --resume once the transcript exists
7.1|offline|claude update over the Feature'"'"'s install: where it installs
7.2|offline|claude --version on PATH after it
7.3|offline|after a rebuild
7.4|offline|the auto-updater while claude sits at its first-run screen
7.5|owner|an update during A'"'"'s live session
7.6|owner|the live session after the update
7.7|owner|Restart session after the update: version and conversation
7.8|owner|after a rebuild: version
7.9|manual|claude --version over a week, with the Feature'"'"'s install
8.1|offline|secrets in the claude child'"'"'s environment, CLAUDE_ENV_FILE unset
8.2|offline|a value with a space and a single quote arrives exact
8.3|offline|broker outage: the start
8.4|offline|broker outage: what the pane can show (follows from the design'"'"'s exit table)
8.5|owner|a Bash command in the session sees the secret
8.6|owner|broker outage with Claude Code: the start
9.1|owner|a sub-agent'"'"'s worktree: where
9.2|owner|its branch
9.3|owner|the drydock/ push guard on it
9.4|owner|after End session
9.5|owner|after a rebuild
9.6|manual|after a delete
10.1|owner|tmux attach from a second terminal beside the phone
10.2|owner|resizing the second terminal
10.3|owner|typing from both at once
10.4|owner|anything else seen'

# MANUAL_WHY ID: why a manual row is not scripted.
manual_why() {
  case $1 in
    7.9) echo 'not scripted: a week of a real deployment; read the card'"'"'s version (or claude --version in the workspace) once a day' ;;
    9.6) echo 'not measured: a delete removes the clone and its .claude/worktrees with it (design: delete removes the workspace folder)' ;;
    *) echo 'not scripted' ;;
  esac
}

row() { printf '%-6s %-76s %s\n' "$1" "$2" "$3"; }

# render_record MODE: the run record, every row with an explicit value.
render_record() {
  local mode=$1 id m name v other
  case $mode in owner) other=offline ;; *) other=owner ;; esac
  printf 'Spike 11, items 2-10 (docs/design/spikes/harness-11-per-workspace/run.sh %s)\n' "$mode"
  printf '%-20s %s\n' 'Run' "$(rec_or run.id unknown)"
  printf '%-20s %s\n' 'Script commit' "$(rec_or run.commit unknown)"
  printf '%-20s %s\n' 'Started' "$(rec_or run.started unknown)"
  printf '%-20s %s\n' 'Finished' "$(rec_or run.finished 'unknown (the record was rendered before the end)')"
  printf '%-20s %s\n' 'Claude Code (image)' "$(rec_or ver.claude 'unknown (not read)')"
  printf '%-20s %s\n' 'tmux (image)' "$(rec_or ver.tmux 'unknown (not read)')"
  printf '%-20s %s\n' 'Docker' "$(rec_or ver.docker 'unknown (not read)')"
  printf '%-20s %s\n' 'Cleanup' "$(rec_or cleanup "$STOPPED")"
  printf 'Rows:\n'
  printf '%s\n' "$ROWS" | while IFS='|' read -r id m name; do
    if [ "$m" = manual ]; then
      v=$(manual_why "$id")
    elif [ "$m" = "$mode" ]; then
      v=$(rec_or "r.$id" "$STOPPED")
    else
      v="not run (the $other mode measures it: run.sh $other)"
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

# ---- guards -----------------------------------------------------------------------

# valid_uuid U: a lowercase RFC 4122 shape, as the wrapper and Drydock want.
valid_uuid() {
  printf '%s\n' "$1" | grep -Eqx '[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}'
}

# ours_name NAME: a container or volume name this harness may create or
# remove: ddspike11-<run>-<part>, lowercase. Never Drydock's shared
# drydock-claude-config volume, never anything else.
ours_name() {
  case $1 in
    drydock-claude-config|*drydock-claude-config*) return 1 ;;
  esac
  printf '%s\n' "$1" | grep -Eqx 'ddspike11-[0-9]{10}-[a-z0-9-]+'
}

# typed: a line a person typed, without the escape sequences a terminal can
# answer into a prompt or other control bytes (Spike 10's owner run).
typed() {
  printf '%s' "$1" | sed -e 's/\x1b\][^\x07\x1b]*\(\x07\|\x1b\\\)//g' \
    -e 's/\x1b\[[0-9;?<=>$]*[ -\/]*[@-~]//g' -e 's/\x1b.//g' | tr '\t' ' ' | tr -d '\000-\037\177'
}

# ---- what the run parses ---------------------------------------------------------------

# joinl [SEP]: stdin's lines joined by SEP (default "; ").
joinl() { awk -v s="${1:-; }" 'NR > 1 { printf "%s", s } { printf "%s", $0 } END { if (NR) printf "\n" }'; }

# auth_summary: stdin is `claude auth status --json`. Prints what the gate
# reads and nothing that names the account: loggedIn, authMethod, and
# whether orgId is there. Unparseable input says so.
auth_summary() {
  local j
  j=$(cat)
  if ! printf '%s' "$j" | jq -e 'type == "object"' > /dev/null 2>&1; then
    echo 'unreadable (not a JSON object)'
    return
  fi
  # Not `.loggedIn // "absent"`: jq's // replaces false as well as null.
  printf '%s' "$j" | jq -r '"loggedIn=\(if has("loggedIn") then .loggedIn else "absent" end) authMethod=\(if has("authMethod") then .authMethod else "absent" end) orgId=\(if (.orgId // "") != "" then "present" else "absent" end)"'
}

# gate_open: stdin is `claude auth status --json`; true when the design's
# New session gate would open (loggedIn and an orgId).
gate_open() { jq -e '.loggedIn == true and ((.orgId // "") != "")' > /dev/null 2>&1; }

# rc_session_id: stdin is a pane's text; the last claude.ai/code/session_…
# id an interactive Remote Control printed (plain text, Spike 06 #6).
rc_session_id() { grep -aoE 'claude\.ai/code/session_[A-Za-z0-9]+' | tail -n 1 | sed 's#.*/##'; }

# tmux_argv_verdict PANE CMDLINE: PANE is what `-- printf '%s|' 'a b' '$HOME' ';echo INJECTED'`
# printed, CMDLINE the pane process's argv (NUL-separated, as /proc shows
# it, turned into spaces) for `-- sleep 300`.
tmux_argv_verdict() {
  local pane=$1 cmd=$2
  # shellcheck disable=SC2016 # the literal $HOME is the point
  if printf '%s\n' "$pane" | grep -qF 'a b|$HOME|;echo INJECTED|' && [ "$cmd" = 'sleep 300' ]; then
    echo 'direct: each argument reached the program verbatim, and the pane process is the program (no sh -c)'
  elif printf '%s\n' "$pane" | grep -q INJECTED && ! printf '%s\n' "$pane" | grep -qF ';echo INJECTED|'; then
    echo "through a shell: the arguments were re-parsed (pane: $(printf '%s' "$pane" | tr '\n' ' '), argv: $cmd)"
  else
    echo "unclear (pane: $(printf '%s' "$pane" | tr '\n' ' '), argv: $cmd)"
  fi
}

# budget_summary: stdin is the wrapper's log. One line: the runs, how each
# ended and lasted, the backoffs, and the outcome.
budget_summary() {
  awk '
    / exit [0-9]+ status=/ {
      for (i = 1; i <= NF; i++) { if ($i ~ /^status=/) s = substr($i, 8); if ($i ~ /^after=/) a = substr($i, 7) }
      runs = runs (runs ? ", " : "") "exit " s " after " a; n++
    }
    / backoff [0-9]+s/ { for (i = 1; i <= NF; i++) if ($i ~ /^[0-9]+s$/) b = b (b ? "," : "") substr($i, 1, length($i) - 1) }
    / parked: / { out = "parked after " n " runs" }
    / ended: / { sub(/^[^ ]* ended: /, ""); out = "ended (" $0 ") after " n " runs" }
    END {
      if (out == "") out = "still running after " n + 0 " runs"
      printf "%s; runs: %s; backoffs (s): %s\n", out, (runs ? runs : "none"), (b ? b : "none")
    }'
}

# tx_kept BEFORE AFTER: two files of transcript record uuids, one per line.
# Whether every record before is still there, in order, and what was added.
tx_kept() {
  local nb na missing
  nb=$(grep -c . "$1")
  na=$(grep -c . "$2")
  missing=$(grep -vxF -f "$2" "$1" | grep -c .)
  if [ "$nb" -eq 0 ]; then
    echo "no records before (after: $na)"
  elif [ "$missing" -gt 0 ]; then
    echo "REWRITTEN: $missing of $nb earlier records gone (after: $na)"
  elif [ "$(grep -xF -f "$1" "$2" | tr '\n' ' ')" != "$(tr '\n' ' ' < "$1")" ]; then
    echo "REORDERED: all $nb earlier records present, not in their order (after: $na)"
  else
    echo "kept: all $nb earlier records, in order, +$((na - nb)) new"
  fi
}

# standin_starts DIR: the stand-in's runs, "n:mode" each, from its argv files.
standin_starts() {
  local f n
  for f in "$1"/argv.*; do
    [ -f "$f" ] || continue
    n=${f##*.}
    case $(head -n 1 "$f") in
      --session-id) printf '%s:new\n' "$n" ;;
      --resume) printf '%s:resume\n' "$n" ;;
      *) printf '%s:other\n' "$n" ;;
    esac
  done | sort -n
}

# controlled CONTROL(y|n) TEST(y|n) YES NO WHAT: a negative needs its positive
# control. YES or NO when the control worked; otherwise inconclusive, WHAT
# naming the control.
controlled() {
  if [ "$1" != y ]; then
    echo "inconclusive: the control failed ($5), so a no proves nothing"
  elif [ "$2" = y ]; then
    echo "$3"
  else
    echo "$4"
  fi
}

# refresh_verdict BEFORE AFTER NOW ANSWERED(y|n): row 2.3. BEFORE is the
# expiresAt the run forced into the past, AFTER the one read afterwards (both
# milliseconds), NOW the moment of the request (seconds).
refresh_verdict() {
  local b=$1 a=$2 now=$3 ans=$4
  # The test means something only if the starting expiry was verifiably past.
  case $b in ''|0|*[!0123456789]*)
    echo "inconclusive: the expiry could not be read before the request, so no refresh was forced; answered: $ans"
    return ;;
  esac
  if [ $((b / 1000)) -ge "$now" ]; then
    echo "inconclusive: setting the expiry into the past failed (it was still in the future), so no refresh was forced; answered: $ans"
    return
  fi
  case $a in ''|0|*[!0123456789]*)
    echo "REFRESH FAILED: no expiresAt afterwards (blanked or gone); answered: $ans"
    return ;;
  esac
  if [ "$a" = "$b" ]; then
    echo "NO REFRESH: expiresAt unchanged; answered: $ans"
  elif [ $((a / 1000)) -le "$now" ]; then
    echo "REFRESH FAILED: expiresAt moved but is still past; answered: $ans"
  elif [ "$ans" = y ]; then
    echo "yes: A refreshed (expiresAt into the future) and answered: B's sign-in left A's refresh token working"
  else
    echo "refreshed, but did NOT answer"
  fi
}

# teleport_fetched GOT SHOWN: y when a --teleport probe fetched the session
# (its debug log's "Fetched N events" with N > 0, or its own-copy line on
# screen, in any case), n otherwise.
teleport_fetched() {
  case $(printf '%s %s' "$1" "$2" | tr '[:upper:]' '[:lower:]') in
    *'fetched '[1-9]*|*'own copy'*) echo y ;;
    *) echo n ;;
  esac
}

# scrub: stdin with e-mail addresses, and each line of $S11_SCRUB (the
# signed-in account's e-mail and organization name, held in memory only),
# replaced by <redacted>. Pane text passes through it before it can reach a
# record.
scrub() {
  awk -v words="${S11_SCRUB:-}" '
    BEGIN { n = split(words, w, "\n") }
    {
      gsub(/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z][A-Za-z]+/, "<redacted>")
      for (i = 1; i <= n; i++) {
        if (w[i] == "") continue
        while ((k = index($0, w[i])) > 0) $0 = substr($0, 1, k - 1) "<redacted>" substr($0, k + length(w[i]))
      }
      print
    }'
}
