# Shared checks for every scenario: the clients are installed where every
# shell finds them first, git is wired to the helper, and with no broker
# socket each client says "GitHub access unavailable" rather than failing
# some other way.

check "the gh found first is the shim" bash -c '[ "$(readlink -f "$(command -v gh)")" = /usr/local/drydock/bin/gh ]'
# Debian's /etc/profile replaces PATH in login shells, dropping containerEnv's
# prefix; the link in /usr/local/bin is what still finds the shim there.
check "and in a login shell" bash -lc '[ "$(readlink -f "$(command -v gh)")" = /usr/local/drydock/bin/gh ]'
check "the gh at /usr/local/bin is the shim" bash -c '[ "$(readlink /usr/local/bin/gh)" = /usr/local/drydock/bin/gh ]'
check "git uses the broker for github.com" bash -c '[ "$(git config --system credential.https://github.com.helper)" = /usr/local/drydock/bin/drydock-credential ]'
check "a broker client is installed" bash -c 'command -v socat || command -v nc'
check "the broker socket path is in the environment" bash -c '[ "$DRYDOCK_BROKER_SOCK" = /run/drydock/broker.sock ]'

check "no socket: the helper says so" bash -c \
	'out=$(printf "host=github.com\n\n" | drydock-credential get 2>&1); [ $? -ne 0 ] && echo "$out" | grep -q "GitHub access unavailable"'
check "no socket: the gh shim says so" bash -c \
	'out=$(gh api user 2>&1); [ $? -ne 0 ] && echo "$out" | grep -q "GitHub access unavailable"'
check "no socket, not required: the probe warns and passes" bash -c \
	'out=$(drydock-probe 2>&1) && echo "$out" | grep -q "broker not required"'

# --- Claude Code: the shim, the pinned fallback, the workspace's volume ---
# Every scenario mounts a named volume of its own at /home/vscode/.claude, as
# Drydock mounts each workspace's, because the Feature's postCreateCommand
# refuses a container without one; the expected-failure builds in
# feature/expect-fail/ cover what happens when that and the other preflight
# checks do not hold.

pinned=/usr/local/drydock/claude/2.1.289/claude
# First, before anything runs claude: nothing seeded the config (decision 8),
# though postCreate ran (it is preflight alone now, and it passed).
check "nothing seeded the config" bash -c '[ ! -e "$CLAUDE_CONFIG_DIR/.claude.json" ] && [ ! -e "$CLAUDE_CONFIG_DIR/.claude.json.lock" ]'
check "the install recorded the version and the mode" bash -c \
	'grep -qx CLAUDE_CODE_VERSION=2.1.289 /usr/local/drydock/etc/feature.env && grep -qx CLAUDE_MODE=per-workspace /usr/local/drydock/etc/feature.env'
check "the pinned build is recorded, and is out of PATH" bash -c \
	"[ \"\$(cat /usr/local/drydock/etc/claude-pinned)\" = $pinned ] && [ -x $pinned ] && ! type -ap claude | xargs -r readlink -f | grep -qx $pinned"
check "claude is the shim at both links, found first" bash -c \
	'[ "$(readlink /usr/local/bin/claude)" = /usr/local/drydock/bin/claude ] && [ -f /usr/local/drydock/bin/claude ] && [ ! -L /usr/local/drydock/bin/claude ] && [ "$(readlink -f "$(command -v claude)")" = /usr/local/drydock/bin/claude ]'
check "and in a login shell" bash -lc '[ "$(readlink -f "$(command -v claude)")" = /usr/local/drydock/bin/claude ]'
check "drydock-claude-which and drydock-session are installed, tmux too" bash -lc \
	'[ "$(readlink -f "$(command -v drydock-claude-which)")" = /usr/local/drydock/bin/claude ] && [ -x "$(command -v drydock-session)" ] && tmux -V'
check "claude runs the pinned build through the shim on a fresh volume" bash -c '[ "$(claude --version)" = "2.1.289 (Claude Code)" ]'
# Feature 1's containerEnv set these two for the shared mode; Feature 2 sets
# neither. The shim and the wrapper still unset them, as a guard against an
# image (or a container built from Feature 1) that does.
check "the autoupdater and CLAUDE_ENV_FILE are unset, in a login shell too" bash -c \
	'[ -z "${DISABLE_AUTOUPDATER+x}" ] && [ -z "${CLAUDE_ENV_FILE+x}" ] && bash -lc "[ -z \"\${DISABLE_AUTOUPDATER+x}\" ] && [ -z \"\${CLAUDE_ENV_FILE+x}\" ]"'
check "the shim and the wrapper unset them all the same" bash -c \
	'grep -qx "unset DISABLE_AUTOUPDATER CLAUDE_ENV_FILE" /usr/local/drydock/bin/claude && grep -qx "unset DISABLE_AUTOUPDATER CLAUDE_ENV_FILE" /usr/local/drydock/bin/drydock-session'
check "nothing of Feature 1's shared mode is installed" bash -c \
	'[ ! -e /usr/local/drydock/etc/claude-env.sh ] && ! command -v drydock-claude-config'
check "CLAUDE_CONFIG_DIR is the volume's mount point, the remote user's, 0700" bash -c \
	'[ "$CLAUDE_CONFIG_DIR" = /home/vscode/.claude ] && [ "$(awk "\$5 == \"/home/vscode/.claude\"" /proc/self/mountinfo | wc -l)" = 1 ] && [ "$(stat -c %u:%a "$CLAUDE_CONFIG_DIR")" = "$(id -u):700" ]'

# The drydock command and the sign-in reminder (decision 20).
check "drydock is installed at both links, and in a login shell" bash -lc \
	'[ "$(readlink /usr/local/bin/drydock)" = /usr/local/drydock/bin/drydock ] && [ "$(readlink -f "$(command -v drydock)")" = /usr/local/drydock/bin/drydock ]'
# postStartCommand ran in the workspace folder, which is where this runs.
check "postStart recorded the workspace folder for drydock signin" bash -c \
	'[ "$(cat "$HOME/.local/state/drydock/workspace-folder")" = "$PWD" ]'
check "no socket: drydock status says so, exit 69" bash -c \
	'out=$(drydock status 2>&1); [ $? = 69 ] && echo "$out" | grep -q "no broker socket"'
check "no session: drydock attach says so in one line, naming drydock signin" bash -c \
	'out=$(drydock attach 2>&1); [ $? = 1 ] && [ "$(echo "$out" | wc -l)" = 1 ] && echo "$out" | grep -q "drydock signin"'
check "the reminder is sourced by login shells and the system bashrc and zshrc" bash -c \
	'grep -q signin-reminder.sh /etc/profile.d/drydock-signin-reminder.sh && grep -c "drydock: the per-workspace sign-in reminder" /etc/bash.bashrc | grep -qx 1 && { [ ! -f /etc/zsh/zshrc ] || grep -q signin-reminder.sh /etc/zsh/zshrc; }'
check "a login shell's command prints nothing more" bash -c '[ "$(bash -lc "echo after" 2>&1)" = after ]'

# Secrets (design §10.3): the wrapper runs one line before each start of
# claude, in a fresh subshell, and with no broker that line ends the subshell
# with 69 — claude never starts — and says why on one line. requireBroker
# does not soften this: a session without its secrets must not run. The line
# is checked against the installed wrapper, then run here as the wrapper
# runs it.
export PRE='eval "$(drydock-secrets export || echo exit 69)"'
check "the wrapper fetches the secrets with the one constant line" bash -c \
	'[ "$(sed "s/^[[:space:]]*//" /usr/local/drydock/bin/drydock-session | grep -cxF "$PRE")" = 1 ]'
check "drydock-secrets is found first, in a login shell too" bash -lc \
	'[ "$(readlink -f "$(command -v drydock-secrets)")" = /usr/local/drydock/bin/drydock-secrets ]'
check "no socket: the line aborts the shell, on one line" bash -c \
	'out=$(bash -c "$PRE && echo ran" 2>&1); rc=$?; [ $rc = 69 ] && ! echo "$out" | grep -q ran && [ "$(echo "$out" | wc -l)" = 1 ] && echo "$out" | grep -q "secrets unavailable"'

# drydock-preflight, run directly. The control first: in this container, as
# built, it passes and says nothing. Then each variable of §2.1, one at a
# time, must fail it by name — empty counts as set — while the other four
# are named nowhere in its output.
check "preflight passes, silently, in the container as built" bash -c \
	'out=$(drydock-preflight 2>&1) && [ -z "$out" ]'
for v in ANTHROPIC_BASE_URL DISABLE_TELEMETRY DO_NOT_TRACK CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC DISABLE_GROWTHBOOK; do
	check "preflight fails naming $v, and only $v" bash -c '
		for val in 1 ""; do
			[ $0 = ANTHROPIC_BASE_URL ] && [ -n "$val" ] && val=https://gateway.example.com
			out=$(env "$0=$val" drydock-preflight 2>&1) && { echo "passed with $0=$val"; exit 1; }
			echo "$out" | grep -q "^drydock feature: $0 is set" || { echo "$out"; exit 1; }
			[ "$(echo "$out" | grep -cE "(ANTHROPIC_BASE_URL|DISABLE_TELEMETRY|DO_NOT_TRACK|CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC|DISABLE_GROWTHBOOK) is set")" = 1 ] || { echo "$out"; exit 1; }
		done' "$v"
done
check "ANTHROPIC_BASE_URL pointing at api.anthropic.com is allowed" bash -c \
	'env ANTHROPIC_BASE_URL=https://api.anthropic.com drydock-preflight && env ANTHROPIC_BASE_URL=https://api.anthropic.com/ drydock-preflight'
# A project's settings.local.json env block reaches every session the same
# way containerEnv does. The control is the same project with a harmless env.
check "a settings env block that disables Remote Control fails preflight; a harmless one does not" bash -c '
	rm -rf /tmp/proj && mkdir -p /tmp/proj/.claude && cd /tmp/proj &&
	echo "{\"env\":{\"FOO\":\"1\"}}" >.claude/settings.local.json && drydock-preflight &&
	echo "{\"env\":{\"FOO\":\"1\",\"DISABLE_GROWTHBOOK\":\"1\"}}" >.claude/settings.local.json &&
	out=$(drydock-preflight 2>&1); [ $? -ne 0 ] && echo "$out" | grep -q "DISABLE_GROWTHBOOK is set in the env block of /tmp/proj/.claude/settings.local.json"'
check "CLAUDE_CONFIG_DIR moved elsewhere fails preflight, naming it" bash -c \
	'mkdir -p /tmp/elsewhere && out=$(CLAUDE_CONFIG_DIR=/tmp/elsewhere drydock-preflight 2>&1); [ $? -ne 0 ] && echo "$out" | grep -q "CLAUDE_CONFIG_DIR is ./tmp/elsewhere."'
# claude.ai connectors are off (design §11): the managed settings Claude Code
# reads on Linux say so and deny their tools, and are root's, not the remote
# user's to change. Preflight's own checks of this ran above, silently.
check "the managed settings switch claude.ai connectors off and deny their tools" \
	jq -e '.disableClaudeAiConnectors == true and (.permissions.deny | index("mcp__claude_ai_*") != null)' /etc/claude-code/managed-settings.json
check "the managed settings are root's 0644, in root's 0755 directory" bash -c \
	'[ "$(stat -c "%u %a" /etc/claude-code/managed-settings.json)" = "0 644" ] && [ "$(stat -c "%u %a" /etc/claude-code)" = "0 755" ]'
check "the remote user cannot write the managed settings or their directory" bash -c \
	'[ "$(id -u)" != 0 ] && [ ! -w /etc/claude-code/managed-settings.json ] && [ ! -w /etc/claude-code ]'
# A stand-in broker, so the clients get past the token fetch to what they do
# with it. Without one, a gh shim that execs itself forever still "fails
# fast" at the fetch, and the loop check below would be vacuous. It answers
# GET-SECRETS with two secrets, one of them hostile: a value that would run
# a command if export did not quote it.
cat >/tmp/fake-broker.sh <<'BROKER'
#!/bin/sh
read -r l
case $l in
GET-SECRETS)
	printf '%s\n' 'OK count=2' 'TEST_DATABASE_URL postgres://u:p@db:5432/test' \
		"TRICKY it's \$(touch /tmp/pwned); \`touch /tmp/pwned\`; '; touch /tmp/pwned; '" 'END'
	;;
*) echo "OK token=ghs_FakeTokenForFeatureTests expires_at=2030-01-01T00:00:00Z" ;;
esac
BROKER
chmod +x /tmp/fake-broker.sh
socat UNIX-LISTEN:/tmp/fake-broker.sock,fork,mode=666 EXEC:/tmp/fake-broker.sh &
for _ in $(seq 50); do [ -S /tmp/fake-broker.sock ] && break; sleep 0.1; done
export DRYDOCK_BROKER_SOCK=/tmp/fake-broker.sock


check "with a broker, the line is silent and what follows sees the secrets" bash -c \
	'out=$(bash -c "$PRE && printf %s \"\$TEST_DATABASE_URL\"" 2>&1) && [ "$out" = postgres://u:p@db:5432/test ]'
# A helper that cannot run at all prints nothing, and `eval` of an empty
# substitution succeeds; the line's `|| echo exit 69` is what stops the shell
# then. Asserted on a marker the command would write, not a status. The
# control comes first, in the same check: with the helper on PATH and the
# broker answering, the same text runs the command, which sees its secret.
# "missing" is a PATH without the Feature's directories; "noexec" puts a
# non-executable copy first on it. Both shells, since sh is dash here and the
# wrapper is an sh script.
mkdir -p /tmp/noexec && cp /usr/local/drydock/bin/drydock-secrets /tmp/noexec/ && chmod 0644 /tmp/noexec/drydock-secrets
check "a helper that cannot run stops what follows; a working one does not" bash -c '
	for sh in sh bash; do
		rm -f /tmp/ran; $sh -c "$PRE && printf %s \"\$TEST_DATABASE_URL\" >/tmp/ran"
		[ "$(cat /tmp/ran 2>/dev/null)" = postgres://u:p@db:5432/test ] || { echo "control failed in $sh"; exit 1; }
		for p in /usr/bin:/bin /tmp/noexec:/usr/bin:/bin; do
			rm -f /tmp/ran; env PATH=$p $sh -c "$PRE && touch /tmp/ran" 2>/dev/null
			[ ! -e /tmp/ran ] || { echo "ran without the helper: $sh, PATH=$p"; exit 1; }
		done
	done'
check "a hostile value is held verbatim and runs nothing" bash -c \
	'v=$(bash -c "$PRE && printf %s \"\$TRICKY\"") && [ "$v" = "it'"'"'s \$(touch /tmp/pwned); \`touch /tmp/pwned\`; '"'"'; touch /tmp/pwned; '"'"'" ] && [ ! -e /tmp/pwned ]'

check "with a broker, the helper gives git the token" bash -c \
	'printf "protocol=https\nhost=github.com\n\n" | git credential fill | grep -qx "password=ghs_FakeTokenForFeatureTests"'
check "with a broker, the shim reaches the real gh with the token, by either path" bash -c \
	'for p in /usr/local/bin/gh /usr/local/drydock/bin/gh; do [ "$(timeout 10 $p auth token)" = ghs_FakeTokenForFeatureTests ] || exit 1; done'
check "with a broker, the probe passes" drydock-probe

# A broker that refuses: the reason the operator can fix gets its sentence,
# and one this copy does not know (a newer server's) is named as it came,
# still exit 69. The control is the working broker above, same clients.
cat >/tmp/refusing-broker.sh <<'BROKER'
#!/bin/sh
read -r l
case $l in
"GET-TOKEN scope=gh") echo "ERR reason=app_permission_missing" ;;
*) echo "ERR reason=some_future_reason" ;;
esac
BROKER
chmod +x /tmp/refusing-broker.sh
socat UNIX-LISTEN:/tmp/refusing-broker.sock,fork,mode=666 EXEC:/tmp/refusing-broker.sh &
for _ in $(seq 50); do [ -S /tmp/refusing-broker.sock ] && break; sleep 0.1; done
check "a missing App permission: the shim says what to check" bash -c \
	'out=$(DRYDOCK_BROKER_SOCK=/tmp/refusing-broker.sock gh api user 2>&1); [ $? -ne 0 ] && [ "$out" = "drydock: GitHub access unavailable (the GitHub App lacks a permission; see the workspace'"'"'s events in Drydock)" ]'
check "an unknown reason: named as it came, exit 69" bash -c \
	'DRYDOCK_BROKER_SOCK=/tmp/refusing-broker.sock drydock-broker GET-TOKEN scope=git 2>/tmp/err; [ $? = 69 ] && [ "$(cat /tmp/err)" = "drydock: GitHub access unavailable (some_future_reason)" ]'

# A scratch repository with a bare "remote", for the hook checks.
scratch() {
	rm -rf /tmp/dd && mkdir -p /tmp/dd && cd /tmp/dd &&
		git init -q --bare remote.git && git clone -q remote.git work 2>/dev/null && cd work &&
		git -c user.name=t -c user.email=t@t commit -q --allow-empty -m init
}
