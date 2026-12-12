# shellcheck shell=bash
# The connect ritual's pure half (test/rituals/vscode-connect.md): the run
# record, the verdicts, and the text it parses. Nothing here touches the
# network, VS Code or a prompt, so test/docs's ritual_connect_test.go runs it
# against fixtures. run.sh sources it. Written for macOS's bash 3.2: no
# associative arrays, no mapfile, no ${x,,}, and nothing that differs
# between BSD and GNU tools.
#
# The record lives in $RITUAL_STATE, one small file per field, so a run cut
# off by Ctrl-C still renders every row: a row nothing reached says so.

# ---- the record store ---------------------------------------------------------

rec_set() { printf '%s\n' "$2" > "$RITUAL_STATE/f.$1"; }
rec_get() { if [ -f "$RITUAL_STATE/f.$1" ]; then cat "$RITUAL_STATE/f.$1"; fi; }
# rec_or KEY DEFAULT: the field, or DEFAULT when nothing set it.
rec_or() {
  if [ -f "$RITUAL_STATE/f.$1" ]; then cat "$RITUAL_STATE/f.$1"; else printf '%s\n' "$2"; fi
}

# check STEP ok|fail TEXT: one finding of a step. A step with any fail is
# `fail (<each failed TEXT>)`; one with oks only, and finished, is `pass`.
check() { printf '%s|%s\n' "$2" "$3" >> "$RITUAL_STATE/c.$1"; }
# skip STEP REASON: the step did not run, and why (`not run (<reason>)`).
skip() { printf '%s\n' "$2" > "$RITUAL_STATE/s.$1"; }
# finish STEP: the step ran to its end.
finish() { : > "$RITUAL_STATE/d.$1"; }
# step_note STEP TEXT: said after the step's verdict, after a dash.
step_note() { printf '%s\n' "$2" >> "$RITUAL_STATE/n.$1"; }
evidence() { printf '%-5s %s\n' "$1" "$2" >> "$RITUAL_STATE/evidence"; }
note() { printf '%s\n' "$1" >> "$RITUAL_STATE/notes"; }
# answer QID QUESTION ANSWER: a human's answer, kept verbatim.
answer() { printf '%s\t%s\t%s\n' "$1" "$2" "$3" >> "$RITUAL_STATE/answers"; }

STOPPED='not run (the run stopped before this step)'

# join_lines SEP: stdin's lines joined by SEP.
join_lines() {
  awk -v sep="$1" 'NR > 1 { printf "%s", sep } { printf "%s", $0 } END { if (NR) printf "\n" }'
}

# step_verdict STEP: exactly one of pass, fail (<why>), not run (<why>).
step_verdict() {
  local s=$1 v fails
  if [ -f "$RITUAL_STATE/s.$s" ]; then
    v="not run ($(cat "$RITUAL_STATE/s.$s"))"
  elif [ -f "$RITUAL_STATE/c.$s" ]; then
    fails=$(sed -n 's/^fail|//p' "$RITUAL_STATE/c.$s" | join_lines '; ')
    if [ -n "$fails" ]; then
      v="fail ($fails)"
    elif [ -f "$RITUAL_STATE/d.$s" ]; then
      v=pass
    else
      v='not run (interrupted during this step)'
    fi
  else
    v=$STOPPED
  fi
  if [ -f "$RITUAL_STATE/n.$s" ]; then
    v="$v — $(join_lines '; ' < "$RITUAL_STATE/n.$s")"
  fi
  printf '%s\n' "$v"
}

# The steps the record has a row for, in order, as "id|name".
STEPS='1.1|install
1.2|sign in
1.3|clone
1.4|connect
1.5|rule 1
1.6|approve + dind
1.7|push
1.8|reopen
1.9|used
2.1|probe installed
2.2|where
2.3|#2
2.4|#4
2.5|#5
2.6|#6
2.7|probe removed
3|cleanup'

row() { printf '%-36s %s\n' "$1" "$2"; }

# render_record: the run record, every row with an explicit value.
render_record() {
  local id name v
  printf 'Ritual: vscode-connect (scripted: test/rituals/vscode-connect/run.sh)\n'
  row 'Run' "$(rec_or run.id unknown)"
  row 'Script commit' "$(rec_or run.commit unknown)"
  row 'Started' "$(rec_or run.started unknown)"
  row 'Finished' "$(rec_or run.finished 'unknown (the record was rendered before the end)')"
  row 'Release under test' "$(rec_or ver.release 'unknown (not read)')"
  row 'Server (GET /api/meta)' "$(rec_or ver.server 'unknown (not read)')"
  row '.vsix' "$(rec_or ver.vsix 'unknown (not read)')"
  row 'Laptop OS' "$(rec_or ver.os 'unknown (not read)')"
  row 'VS Code' "$(rec_or ver.vscode 'unknown (not read)')"
  row 'Remote - SSH' "$(rec_or ver.remotessh 'unknown (not read)')"
  row 'Dev Containers' "$(rec_or ver.devcontainers 'unknown (not read)')"
  row 'SSH host (--ssh)' "$(rec_or host.ssh 'unknown (not read)')"
  row "Link's SSH host (the server's)" "$(rec_or host.link 'unknown (no link was read)')"
  printf 'Steps:\n'
  printf '%s\n' "$STEPS" | while IFS='|' read -r id name; do
    v=$(step_verdict "$id")
    if [ "$id" = 1.3 ] && [ -f "$RITUAL_STATE/f.time.1.3" ]; then
      v="$v (appeared → running: $(rec_get time.1.3))"
    fi
    row "  $id $name" "$v"
  done
  printf 'Spike 05:\n'
  row '  #2 (2.3)' "$(rec_or spike.2 "$STOPPED")"
  row '  #3 attached-container (1.5)' "$(rec_or spike.3.attached "$STOPPED")"
  row '  #3 dev-container (1.8)' "$(rec_or spike.3.dev "$STOPPED")"
  row '  #4 native (2.4)' "$(rec_or spike.4.native "$STOPPED")"
  row '  #4 acceptors not found' "$(rec_or spike.4.notfound "$STOPPED")"
  row '  #4 custom' "$(rec_or spike.4.custom 'not run (optional; the nightly keyboard suite owns custom)')"
  row '  #5 (2.5)' "$(rec_or spike.5 "$STOPPED")"
  row '  #6 remote half (2.6)' "$(rec_or spike.6 "$STOPPED")"
  row '  #6 proxy control (2.6)' "$(rec_or spike.6.control "$STOPPED")"
  row '  probe .vsix SHA-256 (2.1)' "$(rec_or probe.digest "$STOPPED")"
  row '  probe in a container config (2.1)' "$(rec_or probe.config "$STOPPED")"
  printf 'Answers (verbatim):\n'
  if [ -s "$RITUAL_STATE/answers" ]; then
    awk -F '\t' '{ printf "  %-6s %s\n         -> %s\n", $1, $2, $3 }' "$RITUAL_STATE/answers"
  else
    printf '  none\n'
  fi
  printf 'Evidence:\n'
  if [ -s "$RITUAL_STATE/evidence" ]; then sed 's/^/  /' "$RITUAL_STATE/evidence"; else printf '  none\n'; fi
  printf 'Notes:\n'
  if [ -s "$RITUAL_STATE/notes" ]; then sed 's/^/  - /' "$RITUAL_STATE/notes"; else printf '  none\n'; fi
}

# ---- verdicts -----------------------------------------------------------------
# Each takes what was observed and prints the record's value. The words are
# the ones vscode-connect.md's run record section defines.

# verdict_2 REFUSAL_IN_CONTAINER(y|n) OTHER_WINDOW(y|n) PROBE_RETURN LOG_KIND
verdict_2() {
  local refusal=$1 other=$2 ret=$3 kind=$4
  if [ -z "$ret" ]; then echo 'inconclusive (the probe logged no #2 result)'; return; fi
  case $ret in
    'no answer within'*) echo 'inconclusive (the refusal was not dismissed within the probe'"'"'s minute)'; return ;;
  esac
  if [ "$other" = y ]; then echo 'broken (something showed in another window)'; return; fi
  if [ "$refusal" != y ]; then echo 'broken (no refusal in the container window)'; return; fi
  if [ "$ret" != 'ran, returned undefined' ]; then echo "broken (the call $ret)"; return; fi
  if [ -z "$kind" ]; then echo 'holds — but no refused line was found in a Drydock log'; return; fi
  echo 'holds'
}

# verdict_3 LOG_KIND: the kind, copied from the log line, never assumed.
verdict_3() {
  if [ -n "$1" ]; then echo "$1"; else echo 'not recorded (no refused line was found in a Drydock log)'; fi
}

# verdict_4 RESULT_LINE: from the probe's `#4 RESULT:` line.
verdict_4() {
  case $1 in
    *'still open after every attempt'*) echo holds ;;
    *'closed with no key pressed'*) echo 'broken (the dialog closed with no key pressed)' ;;
    *) echo 'inconclusive (the probe logged no #4 result)' ;;
  esac
}

# verdict_5 CONTROL(y|n) LOCAL(y|n)
verdict_5() {
  if [ "$1" != y ]; then echo 'inconclusive (the control failed)'; return; fi
  if [ "$2" = y ]; then echo 'can'; else echo 'cannot'; fi
}

# verdict_6 PROXY_CONTROL(y|n) SPACES7(y|n) VIEWS_OK(y|n) OTHER_TEST_IN_LOG(y|n) FAILURE_IN_LOG(y|n)
verdict_6() {
  local control=$1 spaces=$2 views=$3 other=$4 failed=$5 broken=''
  if [ "$spaces" != y ]; then echo 'inconclusive (the remote settings did not apply: no Spaces: 7)'; return; fi
  if [ "$views" != y ] || [ "$other" = y ]; then broken=url; fi
  if [ "$failed" = y ]; then broken="${broken:+$broken, }http.*"; fi
  if [ -n "$broken" ]; then echo "broken ($broken)"; return; fi
  if [ "$control" != y ]; then echo 'holds (url); inconclusive (proxy: the control did not fail)'; return; fi
  echo holds
}

verdict_6_control() { if [ "$1" = y ]; then echo 'failed as expected'; else echo 'did not fail'; fi; }

# ---- what the run parses --------------------------------------------------------

# hex_decode HEX: the bytes, as text.
hex_decode() {
  # shellcheck disable=SC2059 # the format is the escapes themselves
  printf "$(printf '%s' "$1" | sed 's/\(..\)/\\x\1/g')"
}

# link_ssh_host URL: the [user@]host[:port] an Open in VS Code link connects
# through (internal/vscode.Authority's two forms), or nothing.
link_ssh_host() {
  local part j
  part=$(printf '%s\n' "$1" | sed -n 's#^vscode://vscode-remote/attached-container+[0-9a-f]*@ssh-remote+\([A-Za-z0-9._-]*\)/.*#\1#p')
  [ -n "$part" ] || return 0
  case $part in
    *[!0-9a-f]*) printf '%s\n' "$part"; return ;;
  esac
  j=$(hex_decode "$part" | jq -r 'if type == "object" and has("hostName") then
      (if .user then .user + "@" else "" end) + .hostName + (if .port then ":" + (.port|tostring) else "" end)
    else empty end' 2>/dev/null)
  if [ -n "$j" ]; then printf '%s\n' "$j"; else printf '%s\n' "$part"; fi
}

# vscode_log_since SINCE: stdin's VS Code log lines (`YYYY-MM-DD HH:MM:SS.mmm [level] …`)
# stamped at or after SINCE (`YYYY-MM-DD HH:MM:SS`, local time, as VS Code writes).
vscode_log_since() { awk -v since="$1" 'substr($0, 1, 19) >= since'; }

# refused_kind: the window kind from the newest dispatcher refusal of a
# refresh on stdin (`drydock.refreshRepositories: refused in a <kind> window`).
refused_kind() {
  sed -n 's/.*drydock\.refreshRepositories: refused in a \([A-Za-z0-9_-]*\) window.*/\1/p' | tail -n 1
}

# The probe's output channel (vscode-probe/extension.js), one line per call.
probe_2_return() { sed -n 's/.*#2 drydock\.refreshRepositories: //p' | tail -n 1; }
probe_4_result() { sed -n 's/.*#4 RESULT: //p' | tail -n 1; }
probe_4_closed() { sed -n 's/.*#4 then closed by the operator: //p' | tail -n 1; }
probe_4_dialogstyle() { sed -n 's/.*#4 window\.dialogStyle (as this host reads it): //p' | tail -n 1; }
# The acceptors the probe found missing, comma separated, or `none`.
probe_4_notfound() {
  local l
  l=$(sed -n "s/.*#4 \([A-Za-z0-9_.]*\): refused: .*not found.*/\1/p" | join_lines ', ')
  if [ -n "$l" ]; then printf '%s\n' "$l"; else echo none; fi
}
probe_4_acceptors() { grep '#4 [A-Za-z0-9_.]*: ' | grep -v '#4 RESULT\|#4 window\.\|#4 then\|#4 for the record' | sed 's/^[^#]*#4 /#4 /'; }
probe_where() { sed -n 's/.*  where: //p' | tail -n 1; }
probe_5_lines() { grep '#5 ' | sed 's/^[^#]*#5 /#5 /'; }
probe_5_hostname() { sed -n 's/.*#5 container hostname, for comparison: //p' | tail -n 1; }

# ---- the laptop's settings.json (JSON with comments) -----------------------------

# jsonc_string FILE KEY: KEY's string value in FILE, ignoring whole-line
# comments, or nothing. A plain read, not a parser: enough for the keys the
# ritual checks, which VS Code writes one per line.
jsonc_string() {
  [ -f "$1" ] || return 0
  grep -v '^[[:space:]]*//' "$1" | sed -n "s/.*\"$(printf '%s' "$2" | sed 's/\./\\./g')\"[[:space:]]*:[[:space:]]*\"\([^\"]*\)\".*/\1/p" | head -n 1
}

# jsonc_has FILE KEY: whether KEY is set (to anything) outside a comment.
jsonc_has() {
  [ -f "$1" ] || return 1
  grep -v '^[[:space:]]*//' "$1" | grep -q "\"$(printf '%s' "$2" | sed 's/\./\\./g')\"[[:space:]]*:"
}

# jsonc_insert FILE KV COMMENT: KV (`"key": value`) as a line of its own right
# after the file's first `{`, with a comma unless the object was empty, then
# COMMENT (`// …`), which is how jsonc_remove finds the line again. Writes in
# place (cat >), so a symlinked settings.json stays a symlink.
jsonc_insert() {
  local f=$1 kv=$2 c=$3 out
  if [ ! -s "$f" ]; then
    printf '{\n  %s%s\n}\n' "$kv" "${c:+ $c}" > "$f"
    return
  fi
  out=$(awk -v kv="$kv" -v c="$c" '
    { s = s $0 "\n" }
    END {
      i = index(s, "{")
      if (i == 0) exit 3
      rest = substr(s, i + 1)
      t = rest; gsub(/[ \t\r\n]/, "", t)
      sep = (substr(t, 1, 1) == "}") ? "" : ","
      if (substr(rest, 1, 1) == "\n") rest = substr(rest, 2)
      if (c != "") c = " " c
      printf "%s\n  %s%s%s\n%s", substr(s, 1, i), kv, sep, c, rest
    }' "$f") || return 1
  printf '%s\n' "$out" > "$f"
}

# jsonc_remove FILE MARKER: removes every line carrying MARKER.
jsonc_remove() {
  local f=$1 out
  [ -f "$f" ] || return 0
  grep -qF -- "$2" "$f" || return 0
  out=$(grep -vF -- "$2" "$f")
  printf '%s\n' "$out" > "$f"
}
