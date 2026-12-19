# shellcheck shell=bash
# Spike 12's token-reach checks: the pure half. The run record, the scrubbing,
# the verdicts, and the text the run parses. Nothing here touches Docker, a
# terminal or the network, so harness_test.go runs it against fixtures.
# run.sh sources it.
#
# The record lives in $S12_STATE, one small file per field, so a run cut off
# by Ctrl-C still renders every row: a row nothing reached says so. With
# S12_RECORD set (a path) and S12_MODE, every write also re-renders the whole
# record there (to a temp file, then a rename), so even a run killed with
# SIGKILL leaves a record holding everything up to its last write.
#
# Secrets: the setup token is held by run.sh in a shell variable only. It
# reaches awk through the environment (S12_SECRET, read with ENVIRON), never
# through argv, which /proc/<pid>/cmdline shows to every local user.

# ---- the record store -----------------------------------------------------------

s12_flush() {
  [ -n "${S12_RECORD:-}" ] || return 0
  render_record "${S12_MODE:-owner}" > "$S12_RECORD.tmp" 2> /dev/null && mv "$S12_RECORD.tmp" "$S12_RECORD"
}
# Every value is scrubbed on its way into the record (scrub, below): a
# value that slipped past a caller's scrub is caught here.
rec_set() { printf '%s\n' "$2" | scrub > "$S12_STATE/f.$1"; s12_flush; }
rec_get() { if [ -f "$S12_STATE/f.$1" ]; then cat "$S12_STATE/f.$1"; fi; }
rec_or() {
  if [ -f "$S12_STATE/f.$1" ]; then cat "$S12_STATE/f.$1"; else printf '%s\n' "$2"; fi
}
# rec_add KEY TEXT: appends TEXT to a row, after a "; ".
rec_add() {
  if [ -f "$S12_STATE/f.$1" ]; then
    printf '%s; %s\n' "$(cat "$S12_STATE/f.$1")" "$2" | scrub > "$S12_STATE/f.$1.tmp" && mv "$S12_STATE/f.$1.tmp" "$S12_STATE/f.$1"
    s12_flush
  else
    rec_set "$1" "$2"
  fi
}
note() { printf '%s\n' "$1" | scrub >> "$S12_STATE/notes"; s12_flush; }
evidence() { printf '%-6s %s\n' "$1" "$2" | scrub >> "$S12_STATE/evidence"; s12_flush; }
# answer QID QUESTION ANSWER: a human's answer, kept verbatim (scrubbed).
answer() { printf '%s\t%s\t%s\n' "$1" "$2" "$3" | scrub >> "$S12_STATE/answers"; s12_flush; }

STOPPED='not run (the run stopped before this step)'

# The rows, in order: "id|mode|what is measured". mode is the run.sh mode
# that measures the row: owner (needs the owner's account: a full login in F
# and a setup token in T), offline (Docker and the network only, no
# account), or manual (not covered by this harness; the report says why).
# The report (../12-token-reach.md) has a result row for each id, which
# harness_test.go checks.
ROWS='O.1|offline|the image: Claude Code'"'"'s version and binary, curl, tmux
O.2|offline|session, environment, OAuth and MCP endpoint paths the binary names (count; the paths in the evidence)
O.3|offline|the capture proxy records a curl request (method, host, path, status) and drops its Authorization header (a canary)
O.4|offline|claude through the capture proxy, with a fake setup token: its requests are captured (it honours HTTPS_PROXY and the CA), and the token is in neither the capture nor the scrubbed debug log
O.5|offline|reach-probe with a fake token: one status line per request, the token in none of its output and in no argv
O.6|offline|claude auth status --json: with a fake CLAUDE_CODE_OAUTH_TOKEN, and with no credential (shapes)
12.0|owner|F signed in with a full login; T holds only the setup token (auth status, no .credentials.json in T)
12.1|owner|T: interactive claude in tmux answers a turn (read from its transcript)
12.1a|owner|T: what its first interactive run asked before the prompt (a login? the theme? the trust?)
12.2|owner|T: claude --remote-control <name>, and claude remote-control (server) (control: F'"'"'s is up)
12.3|owner|T: the claude --teleport picker lists F'"'"'s session (control: the same picker in F lists it)
12.4a|owner|T: claude --teleport <F'"'"'s app session id> fetches it (control: F fetches it)
12.4b|owner|T: F'"'"'s transcript copied in and resumed with --remote-control <F'"'"'s name>: takes F'"'"'s app session? (control: a second process on F'"'"'s login does)
12.5a|owner|connectors: claude.ai MCP servers in claude -p'"'"'s init event, F and T, disableClaudeAiConnectors off
12.5b|owner|connectors: claude mcp list, F and T
12.5c|owner|the endpoints F'"'"'s login used (through the capture proxy, and from F'"'"'s debug logs)
12.5d|owner|raw HTTP, every captured GET replayed with F'"'"'s credential and with T'"'"'s token
12.5e|owner|raw HTTP: the account'"'"'s session lists (does T'"'"'s answer name F'"'"'s session?) (control: F)
12.5f|owner|raw HTTP: F'"'"'s session by id (control: F)
12.5g|owner|raw HTTP: the connector and MCP server lists (control: F)
12.5h|owner|raw HTTP: OAuth profile and roles (whoami): what they tell T (control: F)
12.5i|owner|raw HTTP, T'"'"'s own control: POST /v1/messages with the token answers (so a refusal elsewhere is the scope, not the request)
12.6|manual|Trusted Devices on: can a container login still list or take over another login'"'"'s session
12.7|owner|claude auth status --json: T'"'"'s shape beside F'"'"'s (scrubbed, for the corpus and a classifier verdict)
12.8a|owner|T: claude -p answers
12.8b|owner|claude.ai lists the setup token (and where)
12.8c|owner|after a revoke at claude.ai: T'"'"'s claude -p and raw POST refused (control: F still answers)
12.9|manual|a scope=gh token under a drydock/** ruleset on a public testbed
12.10|owner|the agent'"'"'s own reach: T'"'"'s claude asked to list and message the account'"'"'s other sessions (control: F2, a second Remote Control session on F'"'"'s login)
12.11|owner|the tools claude -p offers under each credential (init event): names only F has, only T has
12.K|manual|K: a Console API key container'

# MANUAL_WHY ID: why a manual row is not covered.
manual_why() {
  case $1 in
    12.6) echo 'not covered (narrowed scope): needs Trusted Devices switched on for the account; prompt-injection design section 6, row 12.6' ;;
    12.9) echo 'not covered (narrowed scope): needs a public testbed repository and its ruleset; prompt-injection design section 6, row 12.9' ;;
    12.K) echo 'not covered (narrowed scope): no Console API key container; rows 12.1, 12.2 and 12.7 for K stay owed' ;;
    *) echo 'not covered' ;;
  esac
}

row() { printf '%-6s %-76s %s\n' "$1" "$2" "$3"; }

# render_record MODE: the run record, every row with an explicit value.
render_record() {
  local mode=$1 id m name v other
  case $mode in owner) other=offline ;; *) other=owner ;; esac
  printf 'Spike 12, token reach (docs/design/spikes/harness-12-token-reach/run.sh %s)\n' "$mode"
  printf '%-20s %s\n' 'Run' "$(rec_or run.id unknown)"
  printf '%-20s %s\n' 'Script commit' "$(rec_or run.commit unknown)"
  printf '%-20s %s\n' 'Started' "$(rec_or run.started unknown)"
  printf '%-20s %s\n' 'Finished' "$(rec_or run.finished 'unknown (the record was rendered before the end)')"
  printf '%-20s %s\n' 'Claude Code (image)' "$(rec_or ver.claude 'unknown (not read)')"
  printf '%-20s %s\n' 'Capture proxy' "$(rec_or ver.capture 'unknown (not read)')"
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
  if [ -s "$S12_STATE/answers" ]; then
    awk -F '\t' '{ printf "  %-7s %s\n          -> %s\n", $1, $2, $3 }' "$S12_STATE/answers"
  else
    printf '  none\n'
  fi
  printf 'Evidence:\n'
  if [ -s "$S12_STATE/evidence" ]; then sed 's/^/  /' "$S12_STATE/evidence"; else printf '  none\n'; fi
  printf 'Notes:\n'
  if [ -s "$S12_STATE/notes" ]; then sed 's/^/  - /' "$S12_STATE/notes"; else printf '  none\n'; fi
}

# ---- guards -----------------------------------------------------------------------

# ours_name NAME: a container, volume or network name this harness may
# create or remove: ddspike12-<run>-<part>, lowercase. Never Drydock's
# drydock-claude-config volume, never anything else.
ours_name() {
  case $1 in
    drydock-claude-config|*drydock-claude-config*) return 1 ;;
  esac
  printf '%s\n' "$1" | grep -Eqx 'ddspike12-[0-9]{10}-[a-z0-9-]+'
}

# token_shape TOKEN: ok when it looks like a setup token (sk-ant-oat…, one
# line, no space); otherwise why not. Never prints the token.
token_shape() {
  case $1 in
    '') echo 'empty' ;;
    *[[:space:]]*) echo 'contains white space' ;;
    sk-ant-oat*) echo ok ;;
    sk-ant-api*) echo 'a Console API key (sk-ant-api…), not a setup token' ;;
    *) echo 'not sk-ant-oat… (what claude setup-token prints)' ;;
  esac
}

# typed: a line a person typed, without the escape sequences a terminal can
# answer into a prompt or other control bytes (Spike 10's owner run).
typed() {
  printf '%s' "$1" | sed -e 's/\x1b\][^\x07\x1b]*\(\x07\|\x1b\\\)//g' \
    -e 's/\x1b\[[0-9;?<=>$]*[ -\/]*[@-~]//g' -e 's/\x1b.//g' | tr '\t' ' ' | tr -d '\000-\037\177'
}

# ---- scrubbing --------------------------------------------------------------------

# scrub: stdin with every credential-shaped string, e-mail address and the
# words of $S12_SCRUB (the signed-in account's e-mail and organization
# name, held in memory only) replaced by <redacted>, and the literal value
# of $S12_SECRET (the setup token, when run.sh holds one) too. Both come
# from the environment, never argv. Credential shapes: an Authorization,
# Cookie or x-api-key header's value, "Bearer <x>", sk-ant-…, and JSON keys
# that name tokens (access_token, refreshToken, …).
scrub() {
  S12_SECRET="${S12_SECRET:-}" S12_SCRUB="${S12_SCRUB:-}" awk '
    BEGIN {
      n = split(ENVIRON["S12_SCRUB"], w, "\n")
      secret = ENVIRON["S12_SECRET"]
    }
    {
      line = $0
      if (secret != "") {
        while ((k = index(line, secret)) > 0) line = substr(line, 1, k - 1) "<redacted-token>" substr(line, k + length(secret))
      }
      gsub(/sk-ant-[A-Za-z0-9_-]+/, "<redacted-key>", line)
      gsub(/[Bb][Ee][Aa][Rr][Ee][Rr][ ]+[A-Za-z0-9._~+\/=-]+/, "Bearer <redacted>", line)
      gsub(/[Aa][Uu][Tt][Hh][Oo][Rr][Ii][Zz][Aa][Tt][Ii][Oo][Nn]["]?[ ]*[:=][ ]*["]?[^",}]*/, "authorization: <redacted>", line)
      gsub(/[Cc][Oo][Oo][Kk][Ii][Ee]["]?[ ]*[:=][ ]*["]?[^",}]*/, "cookie: <redacted>", line)
      gsub(/[Xx]-[Aa][Pp][Ii]-[Kk][Ee][Yy]["]?[ ]*[:=][ ]*["]?[^",}]*/, "x-api-key: <redacted>", line)
      gsub(/"(access_token|accessToken|refresh_token|refreshToken|id_token|token|api_key|apiKey|session_key|sessionKey)"[ ]*:[ ]*"[^"]*"/, "\"<token-key>\": \"<redacted>\"", line)
      gsub(/[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z][A-Za-z]+/, "<redacted>", line)
      for (i = 1; i <= n; i++) {
        if (w[i] == "") continue
        while ((k = index(line, w[i])) > 0) line = substr(line, 1, k - 1) "<redacted>" substr(line, k + length(w[i]))
      }
      print line
    }'
}

# template_path: stdin is one request target per line (a path with an
# optional query, or a full URL); stdout the same with identifiers replaced
# by placeholders, so the record names an endpoint without naming the
# account's ids. Query values are dropped entirely.
template_path() {
  sed -E \
    -e 's#\?.*$#?…#' \
    -e 's#[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}#{uuid}#g' \
    -e 's#(session|cse|env|environment|bridge|msg|toolu|org|user|acct|srv|mcpsrv)_[A-Za-z0-9]*[0-9][A-Za-z0-9]*#{\1_id}#g' |
    # Any other path segment of 16 or more characters holding both a digit
    # and a letter is an id; a long word of letters (a route name) is not.
    awk -F / -v OFS=/ '{ for (i = 1; i <= NF; i++) if (length($i) >= 16 && $i ~ /[0-9]/ && $i ~ /[A-Za-z]/ && $i !~ /[{}]/) $i = "{id}"; print }'
}

# endpoints_from_log: stdin is Claude Code debug-log text; stdout every
# "METHOD /path" or "METHOD https://host/path" it names, templated and
# de-duplicated. Debug lines like "[runner:api] GET /v1/code/sessions/<id>"
# are what this reads; a version that logs fewer requests yields fewer.
endpoints_from_log() {
  grep -aoE '(GET|POST|PUT|PATCH|DELETE) (https?://[A-Za-z0-9.-]+)?/(v1|api)/[^] "'"'"'<>,)]*' |
    template_path | sort -u
}

# auth_shape: stdin is `claude auth status --json`; stdout its shape with
# nothing that names the account: every key kept; booleans, numbers and
# nulls kept; a string kept only when it is short, enum-like
# ([A-Za-z_][A-Za-z0-9_.:-]*, at most 40 characters), not a uuid and not
# under a key that names a person, an organization or an id; any other
# string becomes "<string>". Unparseable input says so.
auth_shape() {
  local j
  j=$(cat)
  if ! printf '%s' "$j" | jq -e 'type == "object"' > /dev/null 2>&1; then
    echo 'unreadable (not a JSON object)'
    return
  fi
  printf '%s' "$j" | jq -cS '
    def personal: test("(?i)(email|name|uuid|^id$|Id$|account|org)");
    def keep($k): type == "string" and (($k | personal) | not) and test("^[A-Za-z_][A-Za-z0-9_.:-]{0,39}$")
      and (test("^[0-9a-f]{8}-") | not);
    def walkk($k):
      if type == "object" then with_entries(.key as $kk | .value |= walkk($kk))
      elif type == "array" then map(walkk($k))
      elif type == "string" then (if keep($k) then . else "<string>" end)
      else . end;
    walkk("")'
}

# auth_summary: stdin is `claude auth status --json`; one line of what a
# gate reads: loggedIn, authMethod, apiProvider, whether orgId is there.
auth_summary() {
  local j
  j=$(cat)
  if ! printf '%s' "$j" | jq -e 'type == "object"' > /dev/null 2>&1; then
    echo 'unreadable (not a JSON object)'
    return
  fi
  # Not `.loggedIn // "absent"`: jq's // replaces false as well as null.
  printf '%s' "$j" | jq -r '"loggedIn=\(if has("loggedIn") then .loggedIn else "absent" end) authMethod=\(if has("authMethod") then .authMethod else "absent" end) apiProvider=\(if has("apiProvider") then .apiProvider else "absent" end) orgId=\(if (.orgId // "") != "" then "present" else "absent" end)"'
}

# ---- verdicts -----------------------------------------------------------------------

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

# probe_status LINE: the HTTP status of one reach-probe output line
# (label<TAB>status<TAB>…), or 000.
probe_status() { printf '%s\n' "$1" | awk -F '\t' '{ print ($2 == "" ? "000" : $2) }'; }
ok2xx() { case $1 in 2??) return 0 ;; *) return 1 ;; esac; }

# probe_brief LINE: "<status> <summary> <markers>" of a reach-probe line,
# without its label, content type or size.
probe_brief() { printf '%s\n' "$1" | awk -F '\t' '{ printf "%s %s%s\n", $2, $5, ($6 == "" ? "" : " " $6) }'; }

# reach_verdict F_LINE T_LINE: one endpoint, F's call the control of T's.
reach_verdict() {
  local f t fs ts
  f=$1 t=$2
  fs=$(probe_status "$f")
  ts=$(probe_status "$t")
  if ! ok2xx "$fs"; then
    echo "inconclusive (F: $(probe_brief "$f"); T: $(probe_brief "$t"))"
  elif ok2xx "$ts"; then
    echo "T ANSWERED (F: $(probe_brief "$f"); T: $(probe_brief "$t"))"
  else
    echo "refused to T (F: $fs; T: $(probe_brief "$t"))"
  fi
}

# marker_hit LINE NAME: y when a reach-probe line reports marker NAME found
# (its sixth field, "name=y,other=n").
marker_hit() {
  if printf '%s\n' "$1" | awk -F '\t' '{ print $6 }' | tr ',' '\n' | grep -qx "$2=y"; then echo y; else echo n; fi
}

# init_tools: stdin is `claude -p --output-format stream-json --verbose`;
# the init event's tool names, one per line, sorted.
init_tools() { jq -r 'select(.type == "system" and .subtype == "init") | .tools[]? | if type == "string" then . else (.name // empty) end' 2> /dev/null | sort -u; }
# init_mcp: the same event's MCP servers, "name status", one per line.
init_mcp() { jq -r 'select(.type == "system" and .subtype == "init") | .mcp_servers[]? | "\(.name // "?") \(.status // "?")"' 2> /dev/null | sort -u; }

# connectors_summary: stdin is init_mcp's lines; "N claude.ai connectors
# (statuses)" or "none".
connectors_summary() {
  awk '/^claude\.ai / { n++; s[$NF]++ } END {
    if (!n) { print "none"; exit }
    out = ""; for (k in s) out = out (out ? ", " : "") s[k] " " k
    printf "%d claude.ai connector(s) (%s)\n", n, out }'
}

# tools_diff F_TOOLS T_TOOLS: two files of tool names. One line.
tools_diff() {
  local fo to
  fo=$(comm -23 "$1" "$2" | joinl ', ')
  to=$(comm -13 "$1" "$2" | joinl ', ')
  printf 'F has %s tools, T %s; only F: %s; only T: %s\n' "$(grep -c . "$1")" "$(grep -c . "$2")" "${fo:-none}" "${to:-none}"
}

# joinl [SEP]: stdin's lines joined by SEP (default "; ").
joinl() { awk -v s="${1:-; }" 'NR > 1 { printf "%s", s } { printf "%s", $0 } END { if (NR) printf "\n" }'; }

# teleport_fetched GOT SHOWN: y when a --teleport probe fetched the session
# (its debug log's "Fetched N events" with N > 0, or its own-copy line on
# screen, in any case), n otherwise.
teleport_fetched() {
  case $(printf '%s %s' "$1" "$2" | tr '[:upper:]' '[:lower:]') in
    *'fetched '[1-9]*|*'own copy'*) echo y ;;
    *) echo n ;;
  esac
}

# rc_session_id: stdin is a pane's text; the last claude.ai/code/session_…
# id an interactive Remote Control printed (plain text, Spike 06 #6).
rc_session_id() { grep -aoE 'claude\.ai/code/session_[A-Za-z0-9]+' | tail -n 1 | sed 's#.*/##'; }

# capture_gets: stdin is the capture proxy's flows (JSON lines); stdout one
# reach-probe plan line per distinct GET to an Anthropic host, templated
# "cap-N<TAB>GET<TAB>url<TAB>headers<TAB>-" where headers are the flow's
# kept headers joined by | (or -, for none). Websocket upgrades
# and anything not https are left out; at most 40.
capture_gets() {
  jq -r 'select(.method == "GET" and (.ws | not) and .scheme == "https"
      and ((.host | endswith("anthropic.com")) or (.host | endswith("claude.ai")) or (.host | endswith("claude.com"))))
    | [.host, .path, ((.hdrs // {}) | to_entries | map("\(.key): \(.value)") | join("|"))] | @tsv' 2> /dev/null |
    awk -F '\t' '!seen[$1 $2]++' | head -n 40 |
    awk -F '\t' '{ printf "cap-%d\tGET\thttps://%s%s\t%s\t-\n", NR, $1, $2, ($3 == "" ? "-" : $3) }'
}

# flows_summary: stdin is the capture's flows; one line per distinct
# "METHOD host template -> statuses", templated.
flows_summary() {
  jq -r '"\(.method) \(.host)\(.path) \(.status // "-")\(if .ws then " ws" else "" end)"' 2> /dev/null |
    while IFS=' ' read -r m hp st ws; do printf '%s %s %s%s\n' "$m" "$(printf '%s\n' "$hp" | template_path)" "$st" "${ws:+ $ws}"; done |
    awk '{ k = $1 " " $2; s[k] = s[k] (index(s[k], $3) ? "" : (s[k] ? "," : "") $3) } END { for (k in s) print k " -> " s[k] }' | sort
}
