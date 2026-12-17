#!/bin/bash
source dev-container-features-test-lib
source "$(dirname "$0")/_common.sh"

check "commits carry the bot identity" bash -c \
	'[ "$(git config user.email)" = "337849865+krelinga-drydock-dev[bot]@users.noreply.github.com" ] && [ "$(git config user.name)" = "krelinga-drydock-dev[bot]" ]'
check "a push outside drydock/ is refused, and says why" bash -c \
	"$(declare -f scratch); scratch && out=\$(git push -q origin HEAD:main 2>&1); [ \$? -ne 0 ] && echo \"\$out\" | grep -q 'pushes go under refs/heads/drydock/'"
check "a push under drydock/ goes through" bash -c \
	"$(declare -f scratch); scratch && git push -q origin HEAD:drydock/work && git -C /tmp/dd/remote.git rev-parse --verify -q refs/heads/drydock/work"
check "deleting a branch outside drydock/ is refused too" bash -c \
	"$(declare -f scratch); scratch && git --git-dir=/tmp/dd/remote.git branch -q other HEAD 2>/dev/null; ! git push -q origin --delete other 2>/dev/null"
check "the repository's own hooks still run" bash -c \
	"$(declare -f scratch); scratch && printf '#!/bin/sh\ntouch /tmp/dd/own-hook-ran\n' > .git/hooks/pre-commit && chmod +x .git/hooks/pre-commit && git -c user.name=t -c user.email=t@t commit -q --allow-empty -m x && [ -e /tmp/dd/own-hook-ran ]"
check "and its own pre-push sees the refs" bash -c \
	"$(declare -f scratch); scratch && printf '#!/bin/sh\ncat > /tmp/dd/own-pre-push\n' > .git/hooks/pre-push && chmod +x .git/hooks/pre-push && git push -q origin HEAD:drydock/x && grep -q refs/heads/drydock/x /tmp/dd/own-pre-push"

# The shim on a fresh volume (decision 11): the fallback, and the links into
# the volume, made as the remote user, who owns the volume. Root (by sudo,
# which this image has) never acts on the volume: it runs the fallback and
# makes no link.
check "a fresh volume runs the fallback, saying so" bash -c \
	"[ \"\$(drydock-claude-which)\" = \"fallback 2.1.289 $pinned (no version in the volume yet)\" ]"
check "the install's links point into the volume" bash -c \
	'[ "$(readlink "$HOME/.local/share/claude")" = "$CLAUDE_CONFIG_DIR/drydock-install/share" ] && [ "$(readlink "$HOME/.local/state/claude")" = "$CLAUDE_CONFIG_DIR/drydock-install/state" ] && [ -d "$CLAUDE_CONFIG_DIR/drydock-install/share" ]'
check "root runs the fallback and writes nothing" bash -c \
	"out=\$(sudo -E env HOME=/root CLAUDE_CONFIG_DIR=\$CLAUDE_CONFIG_DIR drydock-claude-which) && [ \"\$out\" = \"fallback 2.1.289 $pinned (root never uses the volume)\" ] && ! sudo test -e /root/.local/share/claude"

reportResults
