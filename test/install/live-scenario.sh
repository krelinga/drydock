#!/usr/bin/env bash
# Runs inside the test container (see live.sh).
set -uo pipefail

fails=0
pass() { printf 'ok   %s\n' "$*"; }
fail() { printf 'FAIL %s\n' "$*"; fails=$((fails + 1)); }
check() { local d="$1"; shift; if "$@"; then pass "$d"; else fail "$d"; fi; }
lacks() { ! grep -q "$@"; } # lacks GREP-ARGS...: no line matches

UI=drydock.test
PW="correct horse battery staple"
# The test CA (certs.sh), which this host does not trust: an operator's
# private CA.
CA=/etc/ssl/drydock/ca.pem
CURL=(curl -s --cacert "$CA" --resolve "$UI:443:127.0.0.1" --max-time 5)
if [ -n "${ASSETS:-}" ]; then
	# A release's assets on local disk (a draft's, before it is published),
	# served the way GitHub serves a published release's downloads.
	(cd "$ASSETS" && exec python3 -m http.server 8000 --bind 127.0.0.1 >/dev/null 2>&1) &
	sleep 0.5
	export DRYDOCK_DOWNLOAD_BASE="http://127.0.0.1:8000/$RELEASE"
	url="$DRYDOCK_DOWNLOAD_BASE/install.sh"
elif [ "$RELEASE" = latest ]; then
	url="https://github.com/$REPO/releases/latest/download/install.sh"
else
	url="https://github.com/$REPO/releases/download/$RELEASE/install.sh"
fi
oneliner() { out=$(curl -fsSL "$url" | bash -s -- "$@" 2>&1); rc=$?; printf '%s\n' "$out" | sed 's/^/    /'; }

# installer URL NAME: that installer's bytes, in $tmp/NAME, or a failure.
# Read a file, never `curl | grep -q`: grep -q exits at its match, curl then
# fails writing the rest (exit 23), and pipefail turns a flag that is there
# into one that is not — which is how v0.4.3's verify installed v0.4.2
# without --ca-cert.
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
installer() { curl -fsSL "$1" -o "$tmp/$2" && [ -s "$tmp/$2" ]; }
# takes_ca_cert FILE: that installer has --ca-cert.
takes_ca_cert() { grep -q -- '--ca-cert)' "$1"; }

# Releases before --ca-cert existed read the CA from a variable instead.
installer "$url" this.sh || { echo "FAIL could not download $url"; exit 1; }
ca_args=(--ca-cert "$CA")
if ! takes_ca_cert "$tmp/this.sh"; then
	ca_args=()
	export DRYDOCK_VERIFY_CACERT="$CA"
fi

oneliner --ui-host "$UI" --cert /etc/ssl/drydock/ui.pem --key /etc/ssl/drydock/ui.key "${ca_args[@]}"
check "the one-liner installs (its end-to-end 401 check included)" [ "$rc" = 0 ]
v=$(drydock version 2>/dev/null)
if [ "$RELEASE" = latest ]; then
	# grep, not [[ ]]: check runs its arguments as a command, and [[ is syntax.
	check "it installed a release build, not dev ($v)" grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+' <<<"$v"
else
	check "it installed $RELEASE" [ "$v" = "$RELEASE" ]
fi
check "drydock is running" systemctl is-active --quiet drydock
check "caddy is running" systemctl is-active --quiet caddy

oneliner
check "a re-run with no flags succeeds" [ "$rc" = 0 ]
check "and finds nothing to do" grep -q "is installed and current" <<<"$out"

printf '%s\n' "$PW" | runuser -u drydock -- drydock passwd --db /var/lib/drydock/drydock.db >/dev/null
code=$("${CURL[@]}" -o /dev/null -w '%{http_code}' -H "Origin: https://$UI" \
	-H 'Content-Type: application/json' -d "{\"password\":\"$PW\"}" "https://$UI/api/auth/session")
check "sign-in through Caddy works (204)" [ "$code" = 204 ]
check "the embedded UI is served" [ "$("${CURL[@]}" -o /dev/null -w '%{http_code}' "https://$UI/")" = 200 ]

# The README's upgrade, for a draft's assets: every existing server runs the
# release that is Latest today, and gets this one by running the same line
# again. So install that release from GitHub, with a password and a stored
# secret, and upgrade it with this one's one-liner and no flags. (While this
# release is a draft, releases/latest is still the previous one.)
if [ -n "${ASSETS:-}" ]; then
	prev_url="https://github.com/$REPO/releases/latest/download/install.sh"
	prev_sh="$tmp/prev.sh"
	# A failed download is a failure here, and the upgrade is not run: with
	# no installer to run, every check below would be about nothing.
	prev=
	if installer "$prev_url" prev.sh; then
		prev=$(sed -n 's/^RELEASE_VERSION="\(.*\)"$/\1/p' "$prev_sh")
		check "the release to upgrade from is published ($prev)" grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+$' <<<"$prev"
	else
		fail "could not download the release to upgrade from ($prev_url): the upgrade is not tested"
	fi
	if [ -z "$prev" ]; then
		:
	elif [ "$prev" = "$RELEASE" ]; then
		echo "    $RELEASE is already Latest: no previous release to upgrade from"
	else
		# Back to a host that never had Drydock (Caddy and its Caddyfile stay:
		# the installer's own, which the previous release takes as an upgrade).
		systemctl disable --now --quiet drydock
		rm -rf /etc/drydock /var/lib/drydock /usr/local/bin/drydock /usr/local/bin/drydock.previous \
			/etc/systemd/system/drydock.service /etc/systemd/system/drydock.service.previous
		systemctl daemon-reload
		# As an operator with a private CA installs it: with --ca-cert, which
		# the installer keeps in drydock.env for the no-flags upgrade below to
		# reuse. The bytes the README pipes to bash, piped from a file.
		prev_ca=(--ca-cert "$CA")
		takes_ca_cert "$prev_sh" || prev_ca=()
		out=$(env -u DRYDOCK_DOWNLOAD_BASE DRYDOCK_VERIFY_CACERT="$CA" bash -s -- \
			--ui-host "$UI" --cert /etc/ssl/drydock/ui.pem --key /etc/ssl/drydock/ui.key "${prev_ca[@]}" \
			<"$prev_sh" 2>&1)
		rc=$?
		printf '%s\n' "$out" | sed 's/^/    /'
		check "the previous release, $prev, installs from GitHub" [ "$rc" = 0 ]
		check "control: it is $prev that runs" [ "$(drydock version)" = "$prev" ]
		if takes_ca_cert "$prev_sh"; then
			check "control: $prev was given --ca-cert, and kept it" \
				grep -qxF "DRYDOCK_CA_CERT=$CA" /etc/drydock/drydock.env
		fi
		printf '%s\n' "$PW" | runuser -u drydock -- drydock passwd --db /var/lib/drydock/drydock.db >/dev/null
		jar="$tmp/jar"
		code=$("${CURL[@]}" -o /dev/null -w '%{http_code}' -c "$jar" -H "Origin: https://$UI" \
			-H 'Content-Type: application/json' -d "{\"password\":\"$PW\"}" "https://$UI/api/auth/session")
		check "sign-in on $prev works (204)" [ "$code" = 204 ]
		put() {
			"${CURL[@]}" -b "$jar" -X PUT -H "Origin: https://$UI" -H 'Content-Type: application/json' \
				-d '{"value":"live-upgrade-value","reach":"reads a scratch bucket"}' "https://$UI/api/secrets/LIVE_KEY"
		}
		check "a secret is stored on $prev" grep -q '"created":true' <<<"$(put)"

		# The upgrade list (first-deployment.md, *Upgrading to v0.27.0*):
		# an install that recorded the shared Claude Code mode is refused by
		# v0.27.0 and on, and switches on its own release first. Whether it
		# did is asked of the installed binary, as the runbook's step 1 does
		# — never read off an installer — so this runs while Latest is
		# v0.26.1 and is skipped once Latest records per-workspace itself.
		db=/var/lib/drydock/drydock.db
		mode=$(runuser -u drydock -- drydock claude-mode --db "$db" 2>/dev/null)
		check "control: $prev's binary reads the recorded mode ($mode)" grep -Eqx 'shared|per-workspace' <<<"$mode"
		if [ "$mode" = shared ]; then
			pid=$(systemctl show -p MainPID --value drydock)
			oneliner
			check "the one-liner refuses to upgrade a database recording shared" [ "$rc" != 0 ]
			check "naming the switch and the runbook" grep -qF "On v0.26.1: push your work" <<<"$out"
			check "and saying nothing was changed" grep -qF "upgrading-to-v0270. Nothing was changed." <<<"$out"
			check "$prev still runs" [ "$(drydock version)" = "$prev" ]
			check "and was not restarted" [ "$(systemctl show -p MainPID --value drydock)" = "$pid" ]
			check "the database still records shared" \
				[ "$(runuser -u drydock -- drydock claude-mode --db "$db" 2>/dev/null)" = shared ]

			# Step 1's switch, on $prev: stop, the setter, and $prev's own
			# installer again with the mode.
			systemctl stop drydock
			out=$(runuser -u drydock -- drydock claude-mode --db "$db" per-workspace 2>&1)
			rc=$?
			printf '%s\n' "$out" | sed 's/^/    /'
			check "$prev's claude-mode switches the stopped database" [ "$rc" = 0 ]
			out=$(env -u DRYDOCK_DOWNLOAD_BASE DRYDOCK_VERIFY_CACERT="$CA" bash -s -- --claude-mode per-workspace \
				<"$prev_sh" 2>&1)
			rc=$?
			printf '%s\n' "$out" | sed 's/^/    /'
			check "$prev's installer runs again with --claude-mode per-workspace" [ "$rc" = 0 ]
			check "$prev runs again" systemctl is-active --quiet drydock
			check "its drydock.env says per-workspace" \
				grep -qx DRYDOCK_CLAUDE_MODE=per-workspace /etc/drydock/drydock.env
			check "its binary reads per-workspace back" \
				[ "$(runuser -u drydock -- drydock claude-mode --db "$db" 2>/dev/null)" = per-workspace ]
		fi

		oneliner
		check "the one-liner with no flags upgrades $prev to $RELEASE" [ "$rc" = 0 ]
		check "and says so" grep -q "upgraded Drydock $prev -> $RELEASE" <<<"$out"
		check "and still keeps --ca-cert" grep -qxF "DRYDOCK_CA_CERT=$CA" /etc/drydock/drydock.env
		check "it is $RELEASE that runs" [ "$(drydock version)" = "$RELEASE" ]
		pid=$(systemctl show -p MainPID --value drydock)
		check "from the installed file" [ "/proc/$pid/exe" -ef /usr/local/bin/drydock ]
		check "the session from $prev survived the upgrade" \
			[ "$("${CURL[@]}" -o /dev/null -w '%{http_code}' -b "$jar" "https://$UI/api/auth/session")" = 200 ]
		# The same value again is not a rotation only if the stored one still
		# opens under the kept key, through the migrated database.
		check "the secret stored on $prev still decrypts" grep -q '"rotated":false' <<<"$(put)"
		check "the database records per-workspace" \
			[ "$(runuser -u drydock -- drydock claude-mode --db "$db" 2>/dev/null)" = per-workspace ]
		check "drydock.env no longer carries the mode" lacks '^DRYDOCK_CLAUDE_MODE=' /etc/drydock/drydock.env
		check "nor the unit --claude-mode" lacks -F -- '--claude-mode' /etc/systemd/system/drydock.service
	fi
fi

printf '\n%s\n' "$([ $fails = 0 ] && echo PASS || echo "$fails FAILED")"
[ $fails = 0 ]
