# Spike 12 — a stand-in workspace image for containers F and T. Not a
# devcontainer build: run.sh copies the Feature's source (feature/src/drydock)
# and this harness's scripts into a temporary build context, and this file
# runs the Feature's own install.sh as `devcontainer up` would (as root,
# _REMOTE_USER=vscode), at the Claude Code version run.sh passes
# (CLAUDECODEVERSION; the Feature checks it by SHA-256 against Anthropic's
# manifest, and against its own pin when it is the pinned version).
#
# Two departures from a Drydock workspace, both for the measurement:
#   * `claude` is the downloaded build itself, not the Feature's shim, and
#     run.sh sets DISABLE_AUTOUPDATER=1: the version must not move during a
#     run (the shim would run an updating install on the volume).
#   * The Feature's managed settings (disableClaudeAiConnectors and its deny
#     rule) are removed: row 12.5 asks what each credential reaches with the
#     switch OFF. Nothing else writes managed settings.
FROM debian:12
ARG CLAUDECODEVERSION
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl git jq procps tmux \
 && rm -rf /var/lib/apt/lists/* \
 && useradd -m -u 1000 -s /bin/bash vscode
COPY feature/ /tmp/drydock-feature/
RUN test -n "$CLAUDECODEVERSION" \
 && cd /tmp/drydock-feature && _REMOTE_USER=vscode REQUIREBROKER=false BRANCHPREFIX=drydock/ CLAUDECODEVERSION="$CLAUDECODEVERSION" sh ./install.sh \
 && rm -rf /tmp/drydock-feature \
 && rm -f /etc/claude-code/managed-settings.json \
 && ln -sf "$(head -n 1 /usr/local/drydock/etc/claude-pinned)" /usr/local/bin/claude
COPY harness/ /usr/local/ddspike12/
RUN chmod 0755 /usr/local/ddspike12/with-token /usr/local/ddspike12/reach-probe \
 && ln -s /usr/local/ddspike12/with-token /usr/local/bin/with-token \
 && ln -s /usr/local/ddspike12/reach-probe /usr/local/bin/reach-probe \
 && install -d -o vscode -g vscode -m 0755 /workspaces
LABEL dd-spike-12=1
