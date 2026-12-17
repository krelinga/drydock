#!/usr/bin/env bash
# The installer test: deploy/install.sh against a real systemd, a real Caddy
# from its official package, and real TLS, in a throwaway privileged container
# (needs a Docker that allows --privileged: the devcontainer's DinD, or a
# GitHub-hosted runner). Every scenario is in
# scenario.sh; this only builds the releases it installs.
#
#   test/install/run.sh            # ~1 minute after the first image build
#   KEEP=1 test/install/run.sh     # leave the container up to poke at
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
root=$(cd "$here/../.." && pwd)
work=$(mktemp -d)
name="drydock-install-test-$$"
# shellcheck source=test/install/lib.sh
. "$here/lib.sh"
cleanup() {
	stop_server "$name"
	rm -rf "$work"
}
trap cleanup EXIT

arch=$(go env GOARCH)
# Real releases for upgrades (v0.0.1, v0.0.2, and v0.0.4 and v0.0.5 for the
# upgrades a refused key or an interrupted run leaves unfinished), and v0.0.3,
# whose binary cannot start, for the rollback.
for v in v0.0.1 v0.0.2 v0.0.3 v0.0.4 v0.0.5; do
	"$root/deploy/package.sh" "$v" "$work/releases/$v" "$arch" >/dev/null
done
broken="$work/broken/drydock"
mkdir -p "$broken"
tar -xzf "$work/releases/v0.0.3/drydock_linux_$arch.tar.gz" -C "$work/broken"
# It cannot serve, but answers the installer's read-only question of the
# recorded Claude Code mode (`drydock claude-mode --db`, which takes no
# argument) as a release does, by a real release on the host
# that is not itself (the stub may be the installed file, after an
# interrupted run), so the run reaches the start that fails.
cat >"$broken/drydock" <<'EOF'
#!/bin/sh
[ "$1" = version ] && { echo v0.0.3; exit 0; }
if [ "$1" = claude-mode ]; then
	for b in /usr/local/bin/drydock /usr/local/bin/drydock.previous; do
		[ -x "$b" ] && ! [ "$b" -ef "$0" ] && ! cmp -s "$b" "$0" && exec "$b" "$@"
	done
	echo "no release to answer for the broken one" >&2
	exit 1
fi
echo "broken on purpose" >&2
exit 1
EOF
chmod +x "$broken/drydock"
tar -C "$work/broken" -czf "$work/releases/v0.0.3/drydock_linux_$arch.tar.gz" drydock
(cd "$work/releases/v0.0.3" && sha256sum drydock_linux_*.tar.gz >SHA256SUMS)
cp "$here/scenario.sh" "$work/"

start_server "$name"
docker cp "$work/releases" "$name:/releases"
docker cp "$work/scenario.sh" "$name:/scenario.sh"
docker exec "$name" bash /scenario.sh
