# Spike 11 (items 2-10) — a stand-in workspace image for the per-workspace
# mode. Not a devcontainer build: run.sh copies the Feature's source
# (feature/src/drydock) and this harness's scripts into a temporary build
# context, and this file runs the Feature's own install.sh as `devcontainer
# up` would (as root, _REMOTE_USER=vscode). So Claude Code is installed
# exactly as the Feature installs it today: root-owned under
# /usr/local/drydock/claude/<version>/, linked from /usr/local/bin and
# /usr/local/drydock/bin. What the per-workspace mode changes is in run.sh's
# `docker run`, not here: DISABLE_AUTOUPDATER and CLAUDE_ENV_FILE are not set,
# and nothing seeds .claude.json (no postCreateCommand runs).
FROM debian:12
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl git jq procps socat tmux \
 && rm -rf /var/lib/apt/lists/* \
 && useradd -m -u 1000 -s /bin/bash vscode
COPY feature/ /tmp/drydock-feature/
RUN cd /tmp/drydock-feature && _REMOTE_USER=vscode REQUIREBROKER=true BRANCHPREFIX=drydock/ sh ./install.sh \
 && rm -rf /tmp/drydock-feature
COPY harness/ /usr/local/ddspike11/
# The mount points, owned by vscode, so an empty named volume mounted over
# each takes that owner (/home/vscode/.claude the Feature made, 0700).
RUN chmod 0755 /usr/local/ddspike11/drydock-session /usr/local/ddspike11/standin-claude /usr/local/ddspike11/broker-standin \
 && ln -s /usr/local/ddspike11/drydock-session /usr/local/bin/drydock-session \
 && install -d -o vscode -g vscode -m 0755 /workspaces /run/drydock
LABEL dd-spike-11=1
