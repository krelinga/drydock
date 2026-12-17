#!/usr/bin/env bash
# Record the fixture corpus from the real Claude Code binary and the
# devcontainer CLI.
#
# The Claude Code PTY transcripts (transcripts/claude-<version>/) are no longer
# recorded here: with the shared mode's supervisor and login handshake gone
# (per-workspace-claude design, stage 3), no classifier reads them, and the few
# kept are frozen rendering fixtures fakeclaude replays for the web terminal's
# screen tests and Spike 11's harness. Only `auth status --json` is still
# recorded from Claude Code.
#
# Usage: ./record.sh [devcontainer|readconfig|dockerargv|lockfile|identity|all]
#
# This is the tool testing-plan §11.1 step 3 calls for. It exists because a
# corpus nobody can regenerate is worth very little: the whole point of
# recording raw bytes is that a Claude Code bump can be checked by re-recording
# and diffing, and that is only cheap if the recording is one command.
#
# Order matters and the ritual says so: **re-run the per-workspace harnesses'
# installer rows first.** They drive the real binary and fail loudly on a
# behavioural change; this script only records whatever comes out. Re-recording first would quietly
# bake a regression into the fixtures and leave the parser tests green.
#
# Every fixture gets a sidecar `.meta` file rather than an inline header. The
# design document says "each with a header", but a header inside a file of raw
# PTY bytes corrupts the thing under test — so the bytes stay pristine and the
# provenance lives beside them.
set -uo pipefail

MODE="${1:-all}"
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
CLAUDE="${CLAUDE_BIN:-$(command -v claude)}"
VERSION="$("$CLAUDE" --version 2>&1 | awk '{print $1}')"
WORK="$(mktemp -d -t drydock-record-XXXXXX)"
IMG=debian:bookworm-slim
BIN="$(readlink -f "$CLAUDE")"

trap 'docker rm -f ddrec-ct ddrec-registry >/dev/null 2>&1' EXIT

mkdir -p "$HERE/authstatus" "$HERE/devcontainer"

say() { printf '%s\n' "$*"; }

# meta <fixture> <command> <width-or-dash> <recorded|handwritten> <what it must yield>
meta() {
	cat > "$1.meta" <<-META
		claude_version: $VERSION
		recorded_at:    $(date -u +%Y-%m-%dT%H:%M:%SZ)
		command:        $2
		pty_width:      $3
		provenance:     $4
		must_yield:     $5
	META
}

# ---------------------------------------------------------------------------
# The devcontainer CLI's result (design §6). Not a Claude Code recording, so
# it lives outside the versioned transcript directory and its .meta names the
# CLI and Docker versions instead.
#
# Two rules this step depends on, both learned by getting them wrong:
#   - there is NO `--json` flag. The result is always one JSON object on
#     stdout; logs go to stderr. Passing --json fails, and one fixture keeps
#     that failure as evidence.
#   - every fixture gets its OWN id-label value. The label, not the workspace
#     folder, decides which container `up` returns: reusing a value reattaches
#     to the previous fixture's container and records a false success.
# The label prefix is drydock.test.<run>, never the production key (testing
# §5.4), and every container this creates is removed before the step ends.
record_devcontainer() {
	say "== devcontainer up results (design §6) =="
	need_cmd devcontainer
	local run dir="$HERE/devcontainer"
	run=$(head -c4 /dev/urandom | od -An -tx1 | tr -d ' \n')
	local dcv dkv
	dcv=$(devcontainer --version 2>/dev/null)
	dkv=$(docker info --format '{{.ServerVersion}}' 2>/dev/null)

	# rec <fixture> <label-value> <config-json> <must-yield> [extra up args]
	rec() {
		local name="$1" label="$2" cfg="$3" yield="$4"
		shift 4
		local ws
		ws=$(mktemp -d -t ddfix-XXXXXX)
		mkdir "$ws/.devcontainer"
		printf '%s\n' "$cfg" > "$ws/.devcontainer/devcontainer.json"
		devcontainer up --workspace-folder "$ws" \
			--id-label "drydock.test.$run.workspace=$label" "$@" \
			> "$dir/$name" 2> "$WORK/$name.stderr"
		local rc=$?
		cat > "$dir/$name.meta" <<-META
			devcontainer_version: $dcv
			docker_version:       $dkv (the devcontainer's inner DinD daemon)
			recorded_at:          $(date -u +%Y-%m-%dT%H:%M:%SZ)
			command:              devcontainer up --workspace-folder <mktemp dir> --id-label drydock.test.$run.workspace=$label $*   (stdout only; exit $rc)
			config:               $cfg
			provenance:           recorded
			must_yield:           $yield
		META
		rm -rf "$ws"
		say "  $name: exit $rc, $(wc -c < "$dir/$name") bytes"
	}

	rec up-ok.json ok \
		'{"name":"drydock-fixture","image":"debian:bookworm-slim"}' \
		"ContainerRunning with a containerId and remoteUser"
	rec up-error-image-pull.json imagepull \
		'{"name":"drydock-fixture","image":"drydock-fixture-no-such-image:does-not-exist"}' \
		"ContainerFailed; the description is generic, so the step must come from Drydock"
	rec up-error-config.json config \
		'{"name":"drydock-fixture", "image": ' \
		"ContainerFailed; a truncated config is reported as a missing image, not a parse error"
	rec up-error-postcreate.json postcreate \
		'{"name":"drydock-fixture","image":"debian:bookworm-slim","postCreateCommand":"echo drydock-fixture-postcreate; exit 7"}' \
		"ContainerFailed WITH a containerId -- the container was created and left running"
	# Evidence rather than classifier input: the flag the design used to pass.
	rec up-unknown-argument-json.stdout unknownarg \
		'{"name":"drydock-fixture","image":"debian:bookworm-slim"}' \
		"empty -- there is no --json flag; the matching .stderr ends 'Unknown argument: json'" \
		--json
	cp "$WORK/up-unknown-argument-json.stdout.stderr" "$dir/up-unknown-argument-json.stderr"
	sed -e 's/^must_yield:.*/must_yield:           nothing -- evidence, not classifier input; ends "Unknown argument: json"/' \
		"$dir/up-unknown-argument-json.stdout.meta" > "$dir/up-unknown-argument-json.stderr.meta"

	local left
	docker rm -f $(docker ps -aq --filter "label=drydock.test.$run.workspace") >/dev/null 2>&1
	left=$(docker ps -aq --filter "label=drydock.test.$run.workspace" | wc -l)
	say "  containers left with this run's label: $left"
	[ "$left" = 0 ] || { say "refusing to finish: containers were left behind"; exit 4; }
}
need_cmd() { command -v "$1" >/dev/null || { say "missing: $1"; exit 1; }; }

# ---------------------------------------------------------------------------
# `devcontainer read-configuration` (design §6 step 3). It needs no Docker:
# it only reads and merges the config. Each case is a folder name -- the
# result's workspaceFolder is /workspaces/<basename> -- so the names are
# fixed rather than mktemp's, keeping the fixtures byte-stable across runs.
# What the cases pin, each measured rather than assumed:
#   - no devcontainer.json at all is exit 1 with an EMPTY stdout and no
#     message, so "no config" must be decided by looking for the file;
#   - an unparseable devcontainer.json is exit 0 with a configuration that
#     holds nothing but configFilePath -- the CLI does not refuse it;
#   - --override-config is honoured with no devcontainer.json in the folder,
#     and configFilePath still names the folder's default path.
record_readconfig() {
	say "== devcontainer read-configuration results (design §6 step 3) =="
	need_cmd devcontainer
	local dir="$HERE/devcontainer" base dcv
	base=$(mktemp -d -t ddrc-XXXXXX)
	dcv=$(devcontainer --version 2>/dev/null)

	# rcrec <fixture> <folder> <config-json-or-empty> <must-yield> [extra args]
	rcrec() {
		local name="$1" sub="$2" folder="$base/$2" cfg="$3" yield="$4"
		shift 4
		mkdir -p "$folder"
		if [ -n "$cfg" ]; then
			mkdir -p "$folder/.devcontainer"
			printf '%s\n' "$cfg" > "$folder/.devcontainer/devcontainer.json"
		fi
		devcontainer read-configuration --workspace-folder "$folder" "$@" 2>/dev/null |
			sed "s#$base#/srv/drydock/ws/FIXTURE#g" > "$dir/$name"
		local rc=${PIPESTATUS[0]}
		cat > "$dir/$name.meta" <<-META
			devcontainer_version: $dcv
			recorded_at:          $(date -u +%Y-%m-%dT%H:%M:%SZ)
			command:              devcontainer read-configuration --workspace-folder <dir>/$sub $*   (stdout only; exit $rc)
			config:               ${cfg:-(none -- no devcontainer.json in the folder)}
			provenance:           recorded; the temp directory is rewritten to /srv/drydock/ws/FIXTURE
			must_yield:           $yield
		META
		say "  $name: exit $rc, $(wc -c < "$dir/$name") bytes"
	}

	rcrec read-configuration-ok.json alpha \
		'{"image":"mcr.microsoft.com/devcontainers/base:debian","runArgs":["--network=host"]}' \
		"a Configuration with workspaceFolder /workspaces/alpha"
	rcrec read-configuration-noconfig.stdout plain '' \
		"empty -- exit 1 with no message: absence is decided by looking for the file"
	rcrec read-configuration-unparseable.json bad '{"image": ' \
		"ErrUnbuildable -- the CLI exits 0 with no image, so Drydock must check"
	printf '%s\n' '{"image":"mcr.microsoft.com/devcontainers/base:debian"}' > "$base/override.json"
	rcrec read-configuration-override.json plain2 '' \
		"a Configuration -- the override is used, and configFilePath still names the folder's default path" \
		--override-config "$base/override.json"
	sed -i "s#$base#/srv/drydock/ws/FIXTURE#g" "$dir/read-configuration-override.json.meta"

	# What step 3 runs since the host-affecting check (design §6, "What a
	# configuration may ask of the host"): the merged configuration — the
	# repository's own plus what its Features and image metadata declare —
	# with an id-label nothing carries, so the CLI computes it afresh rather
	# than reading an existing container's labels.
	local merged=(--include-merged-configuration --id-label drydock.record.read-configuration=none)
	rcrec read-configuration-merged-ok.json alpha \
		'{"image":"mcr.microsoft.com/devcontainers/base:debian","features":{"ghcr.io/devcontainers/features/go:1":{}},"mounts":["source=gocache-${devcontainerId},target=/go-cache,type=volume"],"containerEnv":{"GOFLAGS":"-mod=mod"},"postCreateCommand":"go version"}' \
		"a Configuration that passes the check -- the go Feature's SYS_PTRACE and seccomp=unconfined are the debugger pair, and the volume names \${devcontainerId}" \
		"${merged[@]}"
	# The reviewer's attack on PR #25, and every other way a config reaches
	# the host. initializeCommand writes a canary: read-configuration must not
	# run it, and this recording is the evidence that it does not.
	rcrec read-configuration-merged-hostile.json hostile \
		'{"image":"mcr.microsoft.com/devcontainers/base:debian","initializeCommand":"id -un > '"$base"'/canary-initialize","runArgs":["--privileged"],"privileged":true,"capAdd":["SYS_ADMIN"],"securityOpt":["apparmor=unconfined"],"mounts":["source=/var/run/docker.sock,target=/var/run/docker.sock,type=bind"],"appPort":[8080],"workspaceMount":"source=/,target=/host,type=bind","hostRequirements":{"gpu":true},"postCreateCommand":"true"}' \
		"refused, naming appPort, capAdd, hostRequirements.gpu, initializeCommand, mounts, privileged, runArgs, securityOpt and workspaceMount" \
		"${merged[@]}"
	if [ -e "$base/canary-initialize" ]; then
		say "  FAIL: read-configuration ran initializeCommand on the host"
		exit 1
	fi
	say "  read-configuration did not run initializeCommand (no canary)"
	rcrec read-configuration-merged-dind.json dind \
		'{"image":"mcr.microsoft.com/devcontainers/base:debian","features":{"ghcr.io/devcontainers/features/docker-in-docker:2":{}}}' \
		"refused, naming privileged as set by a Feature or the image -- the repository's own config never says it" \
		"${merged[@]}"
	rcrec read-configuration-merged-override.json plain2 '' \
		"a Configuration that passes the check -- Drydock's minimal configuration, the base image's metadata merged in" \
		--override-config "$base/override.json" "${merged[@]}"
	sed -i "s#$base#/srv/drydock/ws/FIXTURE#g" "$dir/read-configuration-merged-override.json.meta"
	mkdir -p "$base/compose/.devcontainer"
	printf '%s\n' 'services:' '  app:' '    image: mcr.microsoft.com/devcontainers/base:debian' '    volumes: ["/:/host"]' \
		> "$base/compose/.devcontainer/compose.yml"
	rcrec read-configuration-merged-compose.json compose \
		'{"dockerComposeFile":"compose.yml","service":"app","workspaceFolder":"/workspaces/compose"}' \
		"refused, naming dockerComposeFile and service" \
		"${merged[@]}"
	rm -rf "$base"
}

# ---------------------------------------------------------------------------
record_identity() {
	say "== auth status --json (Spike 01) =="
	# A SYNTHETIC account, never the operator's. `auth status` validates
	# nothing against the server, so plausible fake values produce the same
	# output shape -- and whatever goes in here comes back out in the fixture
	# as email/orgId/orgName, in a repository that may be public. An earlier
	# version of this script copied the real record and published it.
	local acct='{"accountUuid":"00000000-0000-0000-0000-000000000000","emailAddress":"fixture@example.invalid","organizationUuid":"11111111-1111-1111-1111-111111111111","organizationName":"fixture-org","subscriptionType":"max"}'
	local future past
	future=$(( ($(date +%s) + 86400 * 30) * 1000 ))
	past=$(( ($(date +%s) - 3600) * 1000 ))

	local cases=(
		"absent||"
		"valid|$future|sk-ant-oat01-FIXTURE-FAKE"
		"expired|$past|sk-ant-oat01-FIXTURE-FAKE"
		"blanked|0|"
	)
	local c name exp tok
	for c in "${cases[@]}"; do
		IFS='|' read -r name exp tok <<< "$c"
		local dir="$WORK/id-$name"
		mkdir -p "$dir"
		chmod 777 "$dir"
		if [ "$name" != absent ]; then
			jq -n --arg t "$tok" --argjson e "$exp" \
				'{claudeAiOauth:{accessToken:$t, refreshToken:$t, expiresAt:$e,
				  scopes:["user:inference","user:profile"], subscriptionType:"max"}}' \
				> "$dir/.credentials.json"
			chmod 666 "$dir/.credentials.json"
		fi
		jq -n --argjson a "$acct" '{oauthAccount:$a}' > "$dir/.claude.json"
		chmod 666 "$dir/.claude.json"

		docker run --rm -v "$BIN":/usr/local/bin/claude:ro -v "$dir":/cfg \
			-e CLAUDE_CONFIG_DIR=/cfg -e HOME=/root "$IMG" \
			/usr/local/bin/claude auth status --json 2>/dev/null \
			> "$HERE/authstatus/$name.json"
		meta "$HERE/authstatus/$name.json" "claude auth status --json" - recorded \
			"$(case $name in
				absent)  echo 'loggedIn:false — indistinguishable from blanked; the FILE separates them';;
				valid)   echo 'loggedIn:true';;
				expired) echo 'loggedIn:TRUE — auth status ignores the token's expiry; only the file shows it';;
				blanked) echo 'loggedIn:false — a dead login, its tokens emptied; only the file separates it from absent';;
			esac)"
		say "  authstatus/$name.json: $(jq -c '{loggedIn,authMethod}' "$HERE/authstatus/$name.json" 2>/dev/null)"
	done
}

# ---------------------------------------------------------------------------
# Leak guard. Recording runs beside the operator's own Claude Code login, and
# the transcripts already committed were recorded with a REAL login
# (remote-control checks eligibility server-side) -- so anything that carried a
# credential or account value into a fixture would publish it. This repository is public. So before declaring success, scan the
# whole corpus for every identifying value in the operator's own config and
# refuse to finish if one is found. An earlier run published an email and org
# id this way; the guard is what makes that a build failure instead of a commit.
leak_guard() {
	local cfg="$HOME/.claude" v found=0
	local -a values=()
	while IFS= read -r v; do [ ${#v} -ge 8 ] && values+=("$v"); done < <(
		jq -r '.claudeAiOauth | .accessToken, .refreshToken' "$cfg/.credentials.json" 2>/dev/null
		jq -r '.oauthAccount | .emailAddress, .organizationUuid, .accountUuid, .organizationName' \
			"$cfg/.claude.json" 2>/dev/null
		jq -r '.userID // empty' "$cfg/.claude.json" 2>/dev/null
	)
	for v in "${values[@]}"; do
		if grep -rlF --exclude=record.sh -- "$v" "$HERE" >/dev/null 2>&1; then
			say "LEAK: an identifying value from $cfg appears in:"
			grep -rlF --exclude=record.sh -- "$v" "$HERE" | sed 's/^/  /'
			found=1
		fi
	done
	if [ "$found" = 1 ]; then
		say "refusing to finish: scrub or re-record the files above before committing"
		exit 3
	fi
	say "leak guard: no identifying value from $cfg in the corpus (${#values[@]} checked)"
}

# ---------------------------------------------------------------------------
# devcontainer-lock.json (design §6, "Step 6, in full"). What `up` reads, what
# it writes, and where, under each lockfile flag -- the measurements behind
# Drydock passing no lockfile flag when a repository commits a lockfile and
# --no-lockfile when it does not.
#
# A published Feature does not reveal which version a container got, so this
# step publishes its own: a throwaway `registry:2` on localhost (the CLI talks
# plain HTTP only to a registry named "localhost"), and a Feature "marker" at
# 1.0.0 and 1.1.0 whose install.sh writes its version to /etc/lockspike-marker.
# The major tag "1" resolves to 1.1.0; a lockfile pins 1.0.0. A second
# Feature, "inject", stands in for Drydock's own --additional-features, and a
# third, "dependent", stands in for it as it really is: a Feature that
# dependsOn another (as Drydock's did, on github-cli:1, until Feature 0.3.0).
#
# Each scenario is a fresh git repository, so "did up write into the clone" is
# `git status --porcelain --ignored`, exactly what the container tier asserts.
record_lockfile() {
	say "== devcontainer-lock.json behaviour (design §6) =="
	need_cmd devcontainer
	need_cmd jq
	local run dir="$HERE/devcontainer" port=5077
	run=$(head -c4 /dev/urandom | od -An -tx1 | tr -d ' \n')
	local dcv dkv reg="localhost:$port/lockspike"
	dcv=$(devcontainer --version 2>/dev/null)
	dkv=$(docker info --format '{{.ServerVersion}}' 2>/dev/null)
	docker rm -f ddrec-registry >/dev/null 2>&1
	docker run -d --name ddrec-registry -p "127.0.0.1:$port:5000" registry:2 >/dev/null || { say "registry:2 did not start"; exit 4; }
	sleep 2

	local f v
	publish_marker() {
		f="$WORK/feat/src/marker"; mkdir -p "$f"
		printf '{"id":"marker","version":"%s","name":"marker"}\n' "$1" > "$f/devcontainer-feature.json"
		printf '#!/bin/sh\necho %s > /etc/lockspike-marker\n' "$1" > "$f/install.sh"; chmod +x "$f/install.sh"
		devcontainer features publish "$WORK/feat/src" --registry "localhost:$port" --namespace lockspike >/dev/null 2>&1
	}
	publish_marker 1.0.0
	# What VS Code commits: the lockfile `up` writes with no flag and no
	# Drydock, for a repository declaring marker:1 and no lockfile — written
	# while 1.0.0 was the newest, so a container honouring it stays on 1.0.0
	# after 1.1.0 is published below.
	local vsc
	vsc=$(mktemp -d -t ddlock-XXXXXX); mkdir "$vsc/.devcontainer"
	printf '%s\n' "{\"image\":\"$IMG\",\"features\":{\"$reg/marker:1\":{}}}" > "$vsc/.devcontainer/devcontainer.json"
	devcontainer up --workspace-folder "$vsc" --id-label "drydock.test.$run.workspace=vscode-write" >/dev/null 2>&1
	cp "$vsc/.devcontainer/devcontainer-lock.json" "$WORK/vscode-lock.json" || { say "up wrote no lockfile to stand for VS Code's"; exit 4; }
	rm -rf "$vsc"
	publish_marker 1.1.0
	f="$WORK/feat2/src/inject"; mkdir -p "$f"
	printf '{"id":"inject","version":"1.0.0","name":"inject"}\n' > "$f/devcontainer-feature.json"
	printf '#!/bin/sh\necho inject > /etc/lockspike-inject\n' > "$f/install.sh"; chmod +x "$f/install.sh"
	devcontainer features publish "$WORK/feat2/src" --registry "localhost:$port" --namespace lockspike >/dev/null 2>&1
	f="$WORK/feat3/src/dependent"; mkdir -p "$f"
	printf '{"id":"dependent","version":"1.0.0","name":"dependent","dependsOn":{"localhost:%s/lockspike/inject:1":{}}}\n' "$port" > "$f/devcontainer-feature.json"
	printf '#!/bin/sh\necho dependent > /etc/lockspike-dependent\n' > "$f/install.sh"; chmod +x "$f/install.sh"
	devcontainer features publish "$WORK/feat3/src" --registry "localhost:$port" --namespace lockspike >/dev/null 2>&1
	# Drydock's own Feature from this checkout, and the same with the
	# dependsOn it carried until 0.3.0 put back, under another namespace.
	mkdir -p "$WORK/dd/src" "$WORK/dddep/src"
	cp -r "$HERE/../../feature/src/drydock" "$WORK/dd/src/"
	cp -r "$HERE/../../feature/src/drydock" "$WORK/dddep/src/"
	jq 'del(.installsAfter) + {dependsOn: {"ghcr.io/devcontainers/features/github-cli:1": {}}}' \
		"$HERE/../../feature/src/drydock/devcontainer-feature.json" > "$WORK/dddep/src/drydock/devcontainer-feature.json"
	devcontainer features publish "$WORK/dd/src" --registry "localhost:$port" --namespace lockspike >/dev/null 2>&1
	devcontainer features publish "$WORK/dddep/src" --registry "localhost:$port" --namespace lockspike-dep >/dev/null 2>&1
	local ddv
	ddv=$(jq -r .version "$HERE/../../feature/src/drydock/devcontainer-feature.json")

	local old
	old=$(curl -fsS -o /dev/null -D - -H 'Accept: application/vnd.oci.image.manifest.v1+json' \
		"http://localhost:$port/v2/lockspike/marker/manifests/1.0.0" | tr -d '\r' | awk -F': ' 'tolower($1)=="docker-content-digest"{print $2}')
	[ -n "$old" ] || { say "could not read marker 1.0.0's digest"; exit 4; }
	local pin cfg cfg2
	pin=$(printf '{\n  "features": {\n    "%s/marker:1": {\n      "version": "1.0.0",\n      "resolved": "%s/marker@%s",\n      "integrity": "%s"\n    }\n  }\n}' "$reg" "$reg" "$old" "$old")
	cfg="{\"image\":\"$IMG\",\"features\":{\"$reg/marker:1\":{}}}"
	cfg2="{\"image\":\"$IMG\",\"features\":{\"$reg/marker:1\":{},\"$reg/inject:1\":{}}}"
	local out="$dir/lockfile-behaviour.txt"
	{
		printf '# devcontainer CLI %s. "marker:1" resolves to 1.1.0; a committed lockfile pins 1.0.0.\n' "$dcv"
		printf '# scenario | up flags | exit | stdout message | marker installed | git status --porcelain --ignored | lockfile after\n'
	} > "$out"

	# sc <name> <layout> <flags> <additional-features-json or ''>
	#   layout: pinned | none | empty | stale | additional | override-noconfig | override-repo-pinned
	sc() {
		local name="$1" layout="$2" flags="$3" add="$4" ws ovr=""
		ws=$(mktemp -d -t ddlock-XXXXXX)
		case "$layout" in
			pinned) mkdir "$ws/.devcontainer"; printf '%s\n' "$cfg" > "$ws/.devcontainer/devcontainer.json"; printf '%s\n' "$pin" > "$ws/.devcontainer/devcontainer-lock.json" ;;
			none) mkdir "$ws/.devcontainer"; printf '%s\n' "$cfg" > "$ws/.devcontainer/devcontainer.json" ;;
			empty) mkdir "$ws/.devcontainer"; printf '%s\n' "$cfg" > "$ws/.devcontainer/devcontainer.json"; : > "$ws/.devcontainer/devcontainer-lock.json" ;;
			stale) mkdir "$ws/.devcontainer"; printf '%s\n' "$cfg2" > "$ws/.devcontainer/devcontainer.json"; printf '%s\n' "$pin" > "$ws/.devcontainer/devcontainer-lock.json" ;;
			additional) mkdir "$ws/.devcontainer"; printf '%s\n' "{\"image\":\"$IMG\",\"features\":{\"$reg/inject:1\":{}}}" > "$ws/.devcontainer/devcontainer.json"; printf '%s\n' "$pin" > "$ws/.devcontainer/devcontainer-lock.json" ;;
			override-noconfig) mkdir "$WORK/ovr-$name"; printf '%s\n' "$cfg" > "$WORK/ovr-$name/devcontainer.json"; printf '%s\n' "$pin" > "$WORK/ovr-$name/devcontainer-lock.json"; ovr="$WORK/ovr-$name/devcontainer.json" ;;
			override-beside) mkdir "$ws/.devcontainer"; printf '%s\n' "$cfg" > "$ws/.devcontainer/devcontainer.json"
				mkdir "$WORK/ovr-$name"; printf '%s\n' "$cfg" > "$WORK/ovr-$name/devcontainer.json"; printf '%s\n' "$pin" > "$WORK/ovr-$name/devcontainer-lock.json"; ovr="$WORK/ovr-$name/devcontainer.json" ;;
			override-repo-pinned) mkdir "$ws/.devcontainer"; printf '%s\n' "$cfg" > "$ws/.devcontainer/devcontainer.json"; printf '%s\n' "$pin" > "$ws/.devcontainer/devcontainer-lock.json"
				mkdir "$WORK/ovr-$name"; printf '%s\n' "$cfg" > "$WORK/ovr-$name/devcontainer.json"; ovr="$WORK/ovr-$name/devcontainer.json" ;;
		esac
		echo keep > "$ws/README"
		git -C "$ws" init -q && git -C "$ws" add -A && git -C "$ws" -c user.name=r -c user.email=r@r commit -qm init
		local args=(up --workspace-folder "$ws" --id-label "drydock.test.$run.workspace=$name")
		# shellcheck disable=SC2206
		[ -n "$flags" ] && args+=($flags)
		[ -n "$add" ] && args+=(--additional-features "$add")
		[ -n "$ovr" ] && args+=(--override-config "$ovr")
		devcontainer "${args[@]}" > "$WORK/$name.stdout" 2> "$WORK/$name.stderr"
		local rc=$? cid marker status lock
		cid=$(jq -r '.containerId // empty' "$WORK/$name.stdout")
		marker=-
		[ -n "$cid" ] && marker=$(docker exec "$cid" cat /etc/lockspike-marker 2>/dev/null || echo absent)
		status=$(git -C "$ws" status --porcelain --ignored | tr '\n' ';')
		lock=unchanged
		if [ -n "$status" ]; then lock=$(git -C "$ws" diff --no-color -U0 | grep -E '^[+-] *"[^"]+": \{' | tr -s ' ' | tr '\n' ' ' | sed 's/ *$//'); [ -n "$lock" ] || lock="(new file)"; fi
		printf '%s | %s | %s | %s | %s | %s | %s\n' "$name" "${flags:-(none)}${add:+ --additional-features $(printf '%s' "$add" | sed 's#.*lockspike/\([a-z]*\):1.*#\1:1#')}${ovr:+ --override-config outside the repo}" \
			"$rc" "$(jq -r '.message // "-"' "$WORK/$name.stdout" | sed "s#$ws#<repo>#g")" "$marker" "${status:-clean}" "$lock" >> "$out"
		rm -rf "$ws"
		say "  $name: exit $rc"
	}
	local inject="{\"$reg/inject:1\":{}}"
	sc default-pinned        pinned "" "$inject"
	sc nolockfile-pinned     pinned "--no-lockfile" "$inject"
	sc frozen-pinned         pinned "--frozen-lockfile" "$inject"
	# The injected Feature's own dependency is NOT excluded from the lockfile
	# --additional-features are: it is written in, so an in-sync committed
	# lockfile is no longer in sync once Drydock's Feature is added.
	sc default-pinned-dependent pinned "" "{\"$reg/dependent:1\":{}}"
	sc frozen-pinned-dependent  pinned "--frozen-lockfile" "{\"$reg/dependent:1\":{}}"
	sc default-none          none "" "$inject"
	sc nolockfile-none       none "--no-lockfile" "$inject"
	sc frozen-none           none "--frozen-lockfile" "$inject"
	sc default-empty         empty "" "$inject"
	sc frozen-empty          empty "--frozen-lockfile" "$inject"
	sc default-stale         stale "" ""
	sc frozen-stale          stale "--frozen-lockfile" ""
	sc default-override-noconfig    override-noconfig "" "$inject"
	sc nolockfile-override-noconfig override-noconfig "--no-lockfile" "$inject"
	# With --override-config the lockfile is the repository's default path,
	# read and written there; one beside the override is never looked at.
	sc default-override-repo-pinned override-repo-pinned "" "$inject"
	sc default-override-beside      override-beside "" "$inject"
	# A lockfile entry for a Feature that only --additional-features names is
	# READ (it pins) but never written; frozen therefore refuses it.
	# Here the repository declares only inject, and its lockfile pins marker.
	sc default-additional-pinned additional "" "{\"$reg/marker:1\":{}}"
	sc frozen-additional-pinned  additional "--frozen-lockfile" "{\"$reg/marker:1\":{}}"

	# Drydock's real Feature, injected as Drydock injects it, against a
	# lockfile VS Code wrote (in sync with the repository's config). One
	# clone through a workspace's life — create, start after a stop, rebuild
	# — and "lockfile after" compares bytes with what was committed:
	# "unchanged", or the rewritten file's sha256. Then a stale lockfile — the
	# repository has since added inject:1, and the lockfile predates it —
	# rewritten by `up` with Drydock and by `up` without it, which is what VS
	# Code runs: equal hashes are the same bytes.
	local dd="{\"$reg/drydock:0\":{\"requireBroker\":false}}"
	local dddep="{\"localhost:$port/lockspike-dep/drydock:0\":{\"requireBroker\":false}}"
	printf '# Drydock Feature %s injected: lockspike/drydock (no dependsOn) and lockspike-dep/drydock (dependsOn github-cli:1)\n' "$ddv" >> "$out"
	# life <name> <clone> <flags> <additional-features or ''>: one up on an existing clone.
	life() {
		local name="$1" ws="$2" flags="$3" add="$4" label="$5"
		local args=(up --workspace-folder "$ws" --id-label "drydock.test.$run.workspace=$label")
		# shellcheck disable=SC2206
		[ -n "$flags" ] && args+=($flags)
		[ -n "$add" ] && args+=(--additional-features "$add")
		devcontainer "${args[@]}" > "$WORK/$name.stdout" 2> "$WORK/$name.stderr"
		local rc=$? cid marker status lock l="$ws/.devcontainer/devcontainer-lock.json"
		cid=$(jq -r '.containerId // empty' "$WORK/$name.stdout")
		marker=-
		[ -n "$cid" ] && marker=$(docker exec "$cid" cat /etc/lockspike-marker 2>/dev/null || echo absent)
		status=$(git -C "$ws" status --porcelain --ignored | tr '\n' ';')
		if cmp -s "$l" "$WORK/$name.committed"; then lock=unchanged; else lock="sha256:$(sha256sum < "$l" | cut -c1-16)"; fi
		local what=${add:+ --additional-features $(printf '%s' "$add" | sed 's#.*localhost:[0-9]*/\([a-z-]*/[a-z]*\):[0-9].*#\1#')}
		printf '%s | %s | %s | %s | %s | %s | %s\n' "$name" "${flags:-(none)}$what" \
			"$rc" "$(jq -r '.message // "-"' "$WORK/$name.stdout" | sed "s#$ws#<repo>#g")" "$marker" "${status:-clean}" "$lock" >> "$out"
		say "  $name: exit $rc"
	}
	# clone <config> <lockfile>: a fresh committed repository.
	clone() {
		local ws
		ws=$(mktemp -d -t ddlock-XXXXXX); mkdir "$ws/.devcontainer"
		printf '%s\n' "$1" > "$ws/.devcontainer/devcontainer.json"
		cp "$2" "$ws/.devcontainer/devcontainer-lock.json"
		echo keep > "$ws/README"
		git -C "$ws" init -q && git -C "$ws" add -A && git -C "$ws" -c user.name=r -c user.email=r@r commit -qm init
		printf '%s' "$ws"
	}
	local ws
	ws=$(clone "$cfg" "$WORK/vscode-lock.json")
	for n in vscode-create vscode-start vscode-rebuild; do cp "$WORK/vscode-lock.json" "$WORK/$n.committed"; done
	life vscode-create "$ws" "" "$dd" vscode
	docker stop $(docker ps -q --filter "label=drydock.test.$run.workspace=vscode") >/dev/null
	life vscode-start "$ws" "" "$dd" vscode
	life vscode-rebuild "$ws" "--remove-existing-container" "$dd" vscode
	rm -rf "$ws"
	ws=$(clone "$cfg" "$WORK/vscode-lock.json")
	cp "$WORK/vscode-lock.json" "$WORK/vscode-create-dependson.committed"
	life vscode-create-dependson "$ws" "" "$dddep" vscode-dep
	rm -rf "$ws"
	local name
	for name in stale-vscode stale-drydock stale-drydock-dependson; do
		ws=$(clone "$cfg2" "$WORK/vscode-lock.json")
		cp "$WORK/vscode-lock.json" "$WORK/$name.committed"
		case $name in
			stale-vscode) life "$name" "$ws" "" "" "$name" ;;
			stale-drydock) life "$name" "$ws" "" "$dd" "$name" ;;
			stale-drydock-dependson) life "$name" "$ws" "" "$dddep" "$name" ;;
		esac
		rm -rf "$ws"
	done

	local stamp
	stamp=$(date -u +%Y-%m-%dT%H:%M:%SZ)
	cat > "$out.meta" <<-META
		devcontainer_version: $dcv
		docker_version:       $dkv (the devcontainer's inner DinD daemon)
		recorded_at:          $stamp
		command:              record.sh lockfile -- one devcontainer up per row, each in a fresh git repository, against a local registry:2
		provenance:           recorded; evidence for design §6, not classifier input
		must_yield:           nothing -- read it; internal/container's TestRecordedLockfileBehaviour pins the rows the design rests on: --no-lockfile ignores a committed lockfile (1.1.0) and writes nothing; no flag honours it (1.0.0) but writes into the clone whenever what it resolved differs -- including an injected Feature's dependency -- and --frozen-lockfile refuses exactly that case; Drydock's Feature with no dependsOn leaves a VS Code lockfile byte for byte through create, start and rebuild, and rewrites a stale one to the bytes VS Code would
	META
	docker rm -f $(docker ps -aq --filter "label=drydock.test.$run.workspace") >/dev/null 2>&1
	docker rm -f ddrec-registry >/dev/null 2>&1
	local left
	left=$(docker ps -aq --filter "label=drydock.test.$run.workspace" | wc -l)
	say "  containers left with this run's label: $left"
	[ "$left" = 0 ] || { say "refusing to finish: containers were left behind"; exit 4; }
}

# ---------------------------------------------------------------------------
# What the docker guard sees (design §6, "The docker guard"): every docker
# command devcontainer CLI 0.89.0 runs, argv exactly, one JSON array per line,
# through a --docker-path that logs and then runs the real docker. Each case
# is laid out as Drydock lays out a workspace — the clone at <ws>/fixture,
# named after its repository (krelinga/fixture) as workspace.ClonePath names
# it, the CLI's TMPDIR at <ws>/.drydock/tmp, the broker directory at <ws>/sock — and
# is given Drydock's own flags (the four id-labels, the broker and credential
# mounts, the remote env), so the recorded argv is the argv the guard is
# handed in production. <ws> is rewritten to /srv/drydock/ws/FIXTURE.
#
# Beside each up, the merged read-configuration of the same folder, from
# which internal/container's test computes the approval the guard is held to:
# so "every recorded up of an approved configuration passes" is tested
# against both halves as the CLI produced them.
record_dockerargv() {
	say "== docker argv the devcontainer CLI issues (design §6, the docker guard) =="
	need_cmd devcontainer
	need_cmd docker
	need_cmd jq
	local dir="$HERE/devcontainer" base dcv dkv vol=drydock-record-claude
	base=$(mktemp -d -t ddda-XXXXXX)
	dcv=$(devcontainer --version 2>/dev/null)
	dkv=$(docker version --format '{{.Server.Version}}' 2>/dev/null)
	local ws=01JFIXTVRE0000000000000000
	# The logging docker: argv as JSON, then the real one, unchanged.
	printf '#!/bin/bash\njq -cn %s --args -- "$@" >> "${DOCKER_ARGV_LOG:?}"\nexec %s "$@"\n' \
		"'\$ARGS.positional'" "$(command -v docker)" > "$base/docker"
	chmod +x "$base/docker"

	# up <name> [extra up args]: one up of case <name>'s folder, logged.
	up() {
		local w="$base/$1"
		shift
		: > "$w/argv"
		DOCKER_ARGV_LOG="$w/argv" TMPDIR="$w/.drydock/tmp" timeout 900 devcontainer up --docker-path "$base/docker" \
			--workspace-folder "$w/fixture" --no-lockfile \
			--id-label drydock.workspace=$ws --id-label drydock.repository-id=101 \
			--id-label drydock.repo=krelinga/fixture --id-label drydock.branch=main \
			--mount "type=bind,source=$w/sock,target=/run/drydock" \
			--mount "type=volume,source=$vol,target=/home/vscode/.claude" \
			--remote-env DRYDOCK_WORKSPACE=$ws --remote-env DRYDOCK_REPO=krelinga/fixture \
			"$@" > "$w/up.json" 2>/dev/null
	}
	# meta <fixture> <command> <config> <must-yield>
	dameta() {
		cat > "$1.meta" <<-META
			devcontainer_version: $dcv
			docker_version:       $dkv (the devcontainer's inner DinD daemon)
			recorded_at:          $(date -u +%Y-%m-%dT%H:%M:%SZ)
			command:              $2
			config:               $3
			provenance:           recorded; one docker argv per line, as JSON; <ws> rewritten to /srv/drydock/ws/FIXTURE
			must_yield:           $4
		META
	}
	# dacase <name> <config-json> <must-yield> [extra up args]; $SETUP, when
	# set, is run with the .devcontainer directory to add files beside it.
	# DOCKERARGV_ONLY="<name> …" records those cases and leaves the rest. A
	# config's @WS@ is the case's workspace directory.
	dacase() {
		local name="$1" cfg="$2" yield="$3"
		shift 3
		[ -n "${DOCKERARGV_ONLY:-}" ] && [[ " $DOCKERARGV_ONLY " != *" $name "* ]] && return 0
		local w="$base/$name" out="$dir/docker-argv-$name.jsonl"
		mkdir -p "$w/fixture/.devcontainer" "$w/.drydock/tmp" "$w/sock"
		printf '%s\n' "${cfg//@WS@/$w}" > "$w/fixture/.devcontainer/devcontainer.json"
		[ -n "${SETUP:-}" ] && "$SETUP" "$w/fixture/.devcontainer"
		devcontainer read-configuration --workspace-folder "$w/fixture" --include-merged-configuration \
			--id-label drydock.read-configuration=none 2>/dev/null |
			sed "s#$w#/srv/drydock/ws/FIXTURE#g" > "$dir/docker-argv-$name.read-configuration.json"
		up "$name" "$@"
		local rc=$?
		sed "s#$w#/srv/drydock/ws/FIXTURE#g" "$w/argv" > "$out"
		dameta "$out" "devcontainer up --docker-path <logger> --workspace-folder <ws>/fixture --no-lockfile <Drydock's id-labels, mounts and remote env> $*   (TMPDIR=<ws>/.drydock/tmp; exit $rc, outcome $(jq -r .outcome "$w/up.json" 2>/dev/null)); beside it docker-argv-$name.read-configuration.json, the folder's merged read-configuration" \
			"$cfg" "$yield"
		cat > "$dir/docker-argv-$name.read-configuration.json.meta" <<-META
			devcontainer_version: $dcv
			recorded_at:          $(date -u +%Y-%m-%dT%H:%M:%SZ)
			command:              devcontainer read-configuration --workspace-folder <ws>/fixture --include-merged-configuration --id-label drydock.read-configuration=none   (stdout only)
			config:               $cfg
			provenance:           recorded beside docker-argv-$name.jsonl, from the same folder; <ws> rewritten to /srv/drydock/ws/FIXTURE
			must_yield:           the host-access subset whose approval lets every command of docker-argv-$name.jsonl pass the docker guard (internal/container TestRecordedUpsPassWithTheirApproval)
		META
		# What the container was created with, as docker inspect reads it
		# back: what the guard holds a later `docker start` to (CheckStarted).
		local cid
		cid=$(docker ps -aq --no-trunc --filter "label=drydock.workspace=$ws")
		if [ -n "$cid" ]; then
			docker inspect --type container -- $cid | sed "s#$w#/srv/drydock/ws/FIXTURE#g" > "$dir/docker-inspect-$name.json"
			cat > "$dir/docker-inspect-$name.json.meta" <<-META
				devcontainer_version: $dcv
				docker_version:       $dkv (the devcontainer's inner DinD daemon)
				recorded_at:          $(date -u +%Y-%m-%dT%H:%M:%SZ)
				command:              docker inspect --type container -- <the container docker-argv-$name.jsonl's up made>
				config:               $cfg
				provenance:           recorded; <ws> rewritten to /srv/drydock/ws/FIXTURE
				must_yield:           a docker start of it passes the docker guard with docker-argv-$name.read-configuration.json's subset approved, and is refused, naming the same settings as the run, without (internal/container TestRecordedStartsPassWithTheirApproval)
			META
		fi
		say "  docker-argv-$name.jsonl: up exit $rc, $(wc -l < "$out") docker commands"
	}
	# Each case takes the workspace's id-label, so each runs alone: the
	# container a case leaves is removed before the next, with the volumes
	# its configuration named and the images up built for its folder
	# (named as container.BuiltImages names them) — and nothing else.
	clean() {
		local name="$1" id v h s x
		id=$(docker ps -aq --filter "label=drydock.workspace=$ws")
		if [ -n "$id" ]; then
			v=$(docker inspect --format '{{range .Mounts}}{{if eq .Type "volume"}}{{.Name}} {{end}}{{end}}' $id)
			docker rm -f $id >/dev/null
			for x in $v; do [ "$x" = "$vol" ] || docker volume rm "$x" >/dev/null 2>&1; done
		fi
		h=$(printf '%s' "$base/$name/fixture" | sha256sum | cut -c1-64)
		for s in "" -uid -features -features-uid; do docker image rm "vsc-fixture-$h$s" >/dev/null 2>&1; done
	}
	local img='"image":"mcr.microsoft.com/devcontainers/base:debian"'

	if [ -z "${DOCKERARGV_ONLY:-}" ] || [[ " $DOCKERARGV_ONLY " == *" image "* ]]; then
	dacase image "{$img}" "every command passed: Drydock's own mounts and labels, nothing approved"
	local w="$base/image"
	docker stop -t 1 "$(docker ps -aq --filter "label=drydock.workspace=$ws")" >/dev/null
	up image
	sed "s#$w#/srv/drydock/ws/FIXTURE#g" "$w/argv" > "$dir/docker-argv-image-start.jsonl"
	dameta "$dir/docker-argv-image-start.jsonl" "devcontainer up as for docker-argv-image.jsonl, its container stopped" "{$img}" \
		"start of the stopped container, and no run: every command passed"
	up image --remove-existing-container
	sed "s#$w#/srv/drydock/ws/FIXTURE#g" "$w/argv" > "$dir/docker-argv-image-rebuild.jsonl"
	dameta "$dir/docker-argv-image-rebuild.jsonl" "devcontainer up as for docker-argv-image.jsonl, --remove-existing-container" "{$img}" \
		"rm -f of the old container, then a run like the first: every command passed"
	: > "$w/argv"
	DOCKER_ARGV_LOG="$w/argv" devcontainer exec --docker-path "$base/docker" --workspace-folder "$w/fixture" \
		--id-label drydock.workspace=$ws --remote-env DRYDOCK_WORKSPACE=$ws -- true >/dev/null 2>&1
	sed "s#$w#/srv/drydock/ws/FIXTURE#g" "$w/argv" > "$dir/docker-argv-exec.jsonl"
	dameta "$dir/docker-argv-exec.jsonl" "devcontainer exec --docker-path <logger> --workspace-folder <ws>/fixture --id-label drydock.workspace=<id> --remote-env … -- true, against docker-argv-image.jsonl's container" \
		"{$img}" "every command passed, with or without a policy: exec creates nothing"
	say "  docker-argv-image-start.jsonl, -rebuild.jsonl and docker-argv-exec.jsonl"
	clean image
	fi

	dockerfile_files() {
		printf 'FROM mcr.microsoft.com/devcontainers/base:debian\nRUN true\n' > "$1/Dockerfile"
	}
	SETUP=dockerfile_files dacase dockerfile '{"build":{"dockerfile":"Dockerfile","context":".."}}' \
		"every command passed: buildx build with the clone as its context and the CLI's Dockerfile in its TMPDIR"
	clean dockerfile

	feature_files() {
		mkdir -p "$1/hostish"
		printf '%s\n' '{"id":"hostish","version":"1.0.0","name":"hostish","capAdd":["SYS_PTRACE","NET_ADMIN"],"securityOpt":["seccomp=unconfined"],"mounts":[{"source":"hostish-${devcontainerId}","target":"/cache","type":"volume"}],"init":true,"containerEnv":{"HOSTISH":"1"}}' \
			> "$1/hostish/devcontainer-feature.json"
		printf '#!/bin/sh\ntrue\n' > "$1/hostish/install.sh"
		chmod +x "$1/hostish/install.sh"
	}
	SETUP=feature_files dacase feature "{$img,\"features\":{\"./hostish\":{}}}" \
		"passed once its Feature's NET_ADMIN is approved, refused naming capAdd without; the Feature build context the CLI stages in its TMPDIR, SYS_PTRACE, seccomp=unconfined and the \${devcontainerId} volume pass alone"
	clean feature

	dacase dind "{$img,\"features\":{\"ghcr.io/devcontainers/features/docker-in-docker:2\":{\"moby\":false}}}" \
		"passed once privileged is approved, refused naming privileged without; its dind-var-lib-docker-\${devcontainerId} volume passes alone"
	clean dind

	dacase drydock "{$img}" \
		"every command passed: Drydock's own Feature built in, as every workspace has it (up then fails at the Feature's postStart probe: no broker answers in the recording)" \
		--additional-features '{"ghcr.io/krelinga/drydock/drydock:2":{}}'
	clean drydock

	dacase hostile "{$img,\"runArgs\":[\"--network=host\",\"--pid\",\"host\",\"-v\",\"/etc/os-release:/host-os-release:ro\"],\"appPort\":[18080,\"19000:19001\"],\"privileged\":true,\"capAdd\":[\"SYS_ADMIN\",\"SYS_PTRACE\"],\"securityOpt\":[\"apparmor=unconfined\",\"seccomp=unconfined\"],\"mounts\":[\"source=/etc/hostname,target=/host-hostname,type=bind\",{\"source\":\"/etc/hosts\",\"target\":\"/host-hosts\",\"type\":\"bind\"},\"source=named-\${devcontainerId},target=/named,type=volume\",\"type=tmpfs,target=/scratch\"],\"workspaceMount\":\"source=\${localWorkspaceFolder},target=/workspaces/hostile,type=bind,consistency=cached\",\"workspaceFolder\":\"/workspaces/hostile\",\"hostRequirements\":{\"gpu\":\"optional\"},\"init\":true}" \
		"passed once its whole subset is approved; refused, naming each, with any one of runArgs, appPort, privileged, capAdd, securityOpt, mounts or workspaceMount withheld"
	clean hostile

	compose_files() {
		printf 'services:\n  app:\n    image: mcr.microsoft.com/devcontainers/base:debian\n    command: sleep infinity\n' > "$1/compose.yml"
	}
	# Every build field the subset names, recorded so the guard is held to
	# what the CLI writes for each: build.args (in the image), build.cacheFrom
	# — a registry cache, and a type=local one spelt as round 1 of the review
	# of #78 spelt it, which buildx imports from a host directory — and
	# build.options. hostRequirements.gpu: true on a host without a GPU adds
	# no --gpus (the CLI warns), so --gpus stays unrecorded here.
	SETUP=dockerfile_files dacase build '{"build":{"dockerfile":"Dockerfile","context":"..","args":{"A":"1"},"cacheFrom":["ghcr.io/krelinga/drydock-none:cache","TYPE=local,src=@WS@/hostcache"],"options":["--add-host","buildhost:127.0.0.1"]},"hostRequirements":{"gpu":true}}' \
		"passed once build.cacheFrom's local cache and build.options are approved; refused naming each without; the registry cache and build.args pass alone"
	clean build

	SETUP=compose_files dacase compose '{"dockerComposeFile":"compose.yml","service":"app","workspaceFolder":"/workspaces/fixture"}' \
		"compose version and config pass; compose build and up are refused naming dockerComposeFile unless the Compose setup is approved"
	# down --volumes: the CLI gives the credential mount to compose as a
	# volume of the project (fixture_devcontainer_<name>), which only it removes.
	docker compose --project-name fixture_devcontainer down --volumes >/dev/null 2>&1
	clean compose
	docker volume rm "$vol" >/dev/null 2>&1
	rm -rf "$base"
}

# ---------------------------------------------------------------------------
say "claude under test: $VERSION"
say "work:   $WORK"
say ""

case "$MODE" in
devcontainer) record_devcontainer ;;
readconfig) record_readconfig ;;
dockerargv) record_dockerargv ;;
lockfile) record_lockfile ;;
identity) record_identity ;;
all)
	record_identity
	record_devcontainer
	record_readconfig
	record_dockerargv
	record_lockfile
	;;
*)
	say "unknown mode: $MODE"
	exit 1
	;;
esac

say ""
say "corpus now holds $(find "$HERE/authstatus" "$HERE/devcontainer" -type f ! -name '*.meta' 2>/dev/null | wc -l) recorded fixtures"

leak_guard
