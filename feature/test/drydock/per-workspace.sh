#!/bin/bash
# claudeMode per-workspace (per-workspace-claude design, stage 2): the shim is
# claude at both PATH links, the pinned build is out of PATH and is the first
# boot's fallback, the wrapper and tmux are installed, and nothing seeds the
# config. The shared scenarios (debian, ubuntu-bare, no-guard) are the
# control: their _common.sh still finds the pinned build first, with the
# autoupdater off and the Remote Control keys written. This scenario does not
# source _common.sh, whose Claude checks are the shared mode's.
source dev-container-features-test-lib

pinned=/usr/local/drydock/claude/2.1.289/claude

# First, before anything runs claude: postCreate's drydock-claude-config
# wrote nothing (decision 8), though it ran (preflight before it passed).
check "nothing seeded the config" bash -c '[ ! -e "$CLAUDE_CONFIG_DIR/.claude.json" ] && [ ! -e "$CLAUDE_CONFIG_DIR/.claude.json.lock" ]'
check "the mode is recorded" grep -qx CLAUDE_MODE=per-workspace /usr/local/drydock/etc/feature.env
check "the pinned build is recorded, and is out of PATH" bash -c \
	"[ \"\$(cat /usr/local/drydock/etc/claude-pinned)\" = $pinned ] && [ -x $pinned ] && ! type -ap claude | xargs -r readlink -f | grep -qx $pinned"
check "claude is the shim at both links" bash -c \
	'[ "$(readlink /usr/local/bin/claude)" = /usr/local/drydock/bin/claude ] && [ -f /usr/local/drydock/bin/claude ] && [ ! -L /usr/local/drydock/bin/claude ] && head -n 2 /usr/local/drydock/bin/claude | grep -q "per-workspace mode"'
check "and in a login shell" bash -lc '[ "$(readlink -f "$(command -v claude)")" = /usr/local/drydock/bin/claude ]'
check "drydock-claude-which and drydock-session are installed, tmux too" bash -lc \
	'[ "$(readlink -f "$(command -v drydock-claude-which)")" = /usr/local/drydock/bin/claude ] && [ -x "$(command -v drydock-session)" ] && tmux -V'
# A fresh volume: the fallback, and the links into the volume, made as the
# remote user, who owns the volume.
check "a fresh volume runs the fallback, saying so" bash -c \
	"[ \"\$(drydock-claude-which)\" = \"fallback 2.1.289 $pinned (no version in the volume yet)\" ]"
check "the install's links point into the volume" bash -c \
	'[ "$(readlink "$HOME/.local/share/claude")" = "$CLAUDE_CONFIG_DIR/drydock-install/share" ] && [ "$(readlink "$HOME/.local/state/claude")" = "$CLAUDE_CONFIG_DIR/drydock-install/state" ] && [ -d "$CLAUDE_CONFIG_DIR/drydock-install/share" ]'
check "claude runs the pinned build through the shim" bash -c '[ "$(claude --version)" = "2.1.289 (Claude Code)" ]'
# containerEnv still sets the shared mode's two variables (a Feature's
# containerEnv is static); the shim and the wrapper unset them for claude,
# which the Go tests assert on the running process (feature/perworkspace_test.go).
check "containerEnv's variables are still in a plain shell" bash -c '[ "$DISABLE_AUTOUPDATER" = 1 ] && [ -n "$CLAUDE_ENV_FILE" ]'
check "the shim unsets them" bash -c \
	'grep -qx "unset DISABLE_AUTOUPDATER CLAUDE_ENV_FILE" /usr/local/drydock/bin/claude && grep -qx "unset DISABLE_AUTOUPDATER CLAUDE_ENV_FILE" /usr/local/drydock/bin/drydock-session'
check "preflight passes, silently" bash -c 'out=$(drydock-preflight 2>&1) && [ -z "$out" ]'
# The drydock command and the sign-in reminder (decision 20).
check "drydock is installed at both links, and in a login shell" bash -lc \
	'[ "$(readlink /usr/local/bin/drydock)" = /usr/local/drydock/bin/drydock ] && [ "$(readlink -f "$(command -v drydock)")" = /usr/local/drydock/bin/drydock ]'
check "postStart recorded the workspace folder for drydock signin" bash -c \
	'[ "$(cat "$HOME/.local/state/drydock/workspace-folder")" = "$PWD" ]'
check "no socket: drydock status says so, exit 69" bash -c \
	'out=$(drydock status 2>&1); [ $? = 69 ] && echo "$out" | grep -q "no broker socket"'
check "no session: drydock attach says so in one line, naming drydock signin" bash -c \
	'out=$(drydock attach 2>&1); [ $? = 1 ] && [ "$(echo "$out" | wc -l)" = 1 ] && echo "$out" | grep -q "drydock signin"'
check "the reminder is sourced by login shells and the system bashrc and zshrc" bash -c \
	'grep -q signin-reminder.sh /etc/profile.d/drydock-signin-reminder.sh && grep -c "drydock: the per-workspace sign-in reminder" /etc/bash.bashrc | grep -qx 1 && { [ ! -f /etc/zsh/zshrc ] || grep -q signin-reminder.sh /etc/zsh/zshrc; }'
check "a login shell's command prints nothing more" bash -c '[ "$(bash -lc "echo after" 2>&1)" = after ]'
# Root never acts on the volume: it runs the fallback and makes no link.
check "root runs the fallback and writes nothing" bash -c \
	"out=\$(sudo -E env HOME=/root CLAUDE_CONFIG_DIR=\$CLAUDE_CONFIG_DIR drydock-claude-which) && [ \"\$out\" = \"fallback 2.1.289 $pinned (root never uses the volume)\" ] && ! sudo test -e /root/.local/share/claude"

reportResults
