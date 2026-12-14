#!/usr/bin/env bash
# The Feature install's downloads retry (issue #233): a curl that fails the
# first attempt of every download must not fail the install, and one that never
# succeeds must still fail it, loudly.
#
# install.sh runs in a real image (it installs packages and writes system
# paths) with a fake `curl` ahead of the real one. The fake models curl's own
# retry rule: a first attempt that fails with a transient error, retried only
# if the caller passed `--retry N --retry-all-errors`; it hands the retry to
# the real curl, so the Feature's downloads still happen. Without the flags the
# flaky case fails. Each failed attempt first delivers part of the body, as a
# dropped stream does: a download captured from stdout would keep it. The dead case never succeeds, retried or not: it is the
# positive control that the install does fail when a download does.
#
# Usage: feature/retry-test/run.sh   Needs docker and network (like the rest
# of the Feature's tests). Leaves nothing behind.
set -euo pipefail

here=$(cd "$(dirname "$0")" && pwd)
src=$here/../src/drydock
image=mcr.microsoft.com/devcontainers/base:debian
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT

# Every curl in install.sh goes through fetch, which carries the flags. Per
# line, comments dropped and shell punctuation split off, each `curl` word must
# be exactly `command -v curl`, the probe `curl --help`, or fetch's own
# `curl -fsSL $CURL_RETRY`; anything else (tabs, `$(curl`, `| curl`) is bare.
bare=$(sed -e 's/^[[:space:]]*#.*//' "$src/install.sh" | awk '
	{ line = $0; gsub(/[();|&{}`"\047\\]/, " ", line); n = split(line, w, /[ \t]+/)
	  for (j = 1; j <= n; j++) sub(/.*\//, "", w[j])
	  for (i = 1; i <= n; i++) if (w[i] == "wget") print NR ": " $0
	  else if (w[i] == "curl") {
	    if (w[i-1] == "-v" && w[i-2] == "command") continue
	    if (w[i-3] == "dnf" && w[i-2] == "install" && w[i-1] == "-y") continue
	    if (w[i-1] == "$need") continue
	    if (w[i+1] == "--help") continue
	    if (w[i+1] == "-fsSL" && w[i+2] == "$CURL_RETRY") continue
	    print NR ": " $0 } }')
if [ -n "$bare" ]; then
	echo "FAIL  install.sh calls curl outside fetch:"
	echo "$bare"
	exit 1
fi

cat >"$work/curl" <<'FAKE'
#!/bin/sh
# Fake curl: see feature/retry-test/run.sh.
case " $* " in *" --help "*) exec /usr/bin/curl "$@" ;; esac
echo "fake-curl: attempt: $*" >>/work/calls
retries=0 all=0 outfile=
prev=
for a in "$@"; do
	[ "$prev" = --retry ] && retries=$a
	[ "$prev" = -o ] && outfile=$a
	[ "$a" = --retry-all-errors ] && all=1
	prev=$a
done
# A failed attempt that already delivered part of the body, to stdout or -o.
if [ -n "$outfile" ]; then printf '{"platforms":{"partial' >"$outfile"; else printf '{"platforms":{"partial'; fi
echo "curl: (92) HTTP/2 stream 1 was not closed cleanly: INTERNAL_ERROR (err 2)" >&2
if [ "$(cat /work/mode)" = flaky ] && [ "$retries" -gt 0 ] && [ "$all" = 1 ]; then
	echo "fake-curl: retrying" >>/work/calls
	exec /usr/bin/curl "$@"
fi
exit 92
FAKE
chmod 0755 "$work/curl"

run() { # mode: sets code and out
	echo "$1" >"$work/mode"
	: >"$work/calls"
	set +e
	out=$(docker run --rm -v "$src:/feature:ro" -v "$work:/work" -e _REMOTE_USER=vscode "$image" \
		sh -c 'cp /work/curl /usr/local/bin/curl && sh /feature/install.sh' 2>&1)
	code=$?
	set -e
}

pass=0 fail=0
report() { # name ok|bad message
	if [ "$2" = ok ]; then
		echo "PASS  $1"
		pass=$((pass + 1))
	else
		echo "FAIL  $1: $3"
		printf '%s\n' "$out" | tail -15 | sed 's/^/      /'
		fail=$((fail + 1))
	fi
}

run flaky
retried=$(grep -c 'fake-curl: retrying' "$work/calls" || true)
if [ "$code" = 0 ] && [ "$retried" -ge 2 ] && grep -q 'drydock feature: installed' <<<"$out"; then
	report "flaky curl: the install proceeds" ok
else
	report "flaky curl: the install proceeds" bad "exit $code, $retried retried downloads (want at least 2: the gh keyring and Claude Code)"
fi

run dead
if [ "$code" != 0 ] && grep -q 'curl: (92)' <<<"$out" && grep -q "drydock feature: could not download GitHub's apt keyring" <<<"$out" && ! grep -q 'drydock feature: installed' <<<"$out"; then
	report "dead curl: the install fails loudly" ok
else
	report "dead curl: the install fails loudly" bad "exit $code"
fi

echo "$pass passed, $fail failed"
[ "$fail" = 0 ]
