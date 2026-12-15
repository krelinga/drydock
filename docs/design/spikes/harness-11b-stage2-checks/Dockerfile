# Spike 11b (stage 2's pre-build checks) — a stand-in workspace image for the
# per-workspace mode as decisions 11-14 have it. Not a devcontainer build:
# run.sh copies the Feature's source (feature/src/drydock) and the harness
# scripts into a temporary build context, and this file runs the Feature's
# own install.sh as `devcontainer up` would (as root, _REMOTE_USER=vscode),
# so the pinned build is the Feature's, root-owned under
# /usr/local/drydock/claude/<version>/. Then it does what decision 11 says the
# Feature will do in this mode: the pinned build stays out of PATH, and the
# shim (claude-shim, a prototype) takes the places of the Feature's `claude`
# links, plus drydock-claude-which. DISABLE_AUTOUPDATER and CLAUDE_ENV_FILE
# are not set (run.sh's `docker run` sets the environment).
FROM debian:12
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl git jq procps socat tmux \
 && rm -rf /var/lib/apt/lists/* \
 && useradd -m -u 1000 -s /bin/bash vscode \
 && useradd -m -u 1001 -s /bin/bash node
COPY feature/ /tmp/drydock-feature/
RUN cd /tmp/drydock-feature && _REMOTE_USER=vscode REQUIREBROKER=true BRANCHPREFIX=drydock/ sh ./install.sh \
 && rm -rf /tmp/drydock-feature
COPY harness/ /usr/local/ddspike11/
RUN chmod 0755 /usr/local/ddspike11/* \
 && readlink -f /usr/local/drydock/bin/claude > /usr/local/drydock/etc/claude-pinned \
 && ln -sf /usr/local/ddspike11/claude-shim /usr/local/drydock/bin/claude \
 && ln -sf /usr/local/ddspike11/claude-shim /usr/local/bin/claude \
 && ln -sf /usr/local/ddspike11/claude-shim /usr/local/drydock/bin/drydock-claude-which \
 && ln -s /usr/local/ddspike11/drydock-session /usr/local/bin/drydock-session \
 && install -d -o vscode -g vscode -m 0755 /workspaces /run/drydock
# The `node` remote user's image content in ~/.local, which the shim must
# leave as it is (check 1): a tool in ~/.local/bin, and data beside it. And
# /home/vscode traversable, as the Feature's `mkdir -p /home/vscode/.claude`
# leaves it in an image whose remote user is not vscode.
RUN chmod 0755 /home/vscode \
 && install -d -o node -g node /home/node/.local/bin /home/node/.local/share/pipx /home/node/.local/state \
 && printf '#!/bin/sh\necho image-tool\n' > /home/node/.local/bin/image-tool \
 && echo image-data > /home/node/.local/share/pipx/image-data \
 && chown -R node:node /home/node/.local \
 && chmod 0755 /home/node/.local/bin/image-tool
LABEL dd-spike-11=1
