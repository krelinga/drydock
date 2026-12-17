# shellcheck shell=sh
# The per-workspace mode's sign-in reminder (per-workspace-claude design,
# decision 20), sourced by interactive shells' startup files (the Feature's
# /etc/profile.d entry and its line in the system bashrc and zshrc). When
# Drydock, asked over this workspace's broker socket, says Claude Code is not
# signed in here, it prints one line naming `drydock signin`.
#
# It must never print anywhere but an interactive shell on a terminal: never
# in a non-interactive shell, never in the agent's Bash commands, and never
# beside the CLAUDE_ENV_FILE prelude, whose one constant line it neither is
# nor touches — anything printed there is prepended to every tool result. So
# it returns at once unless the shell is interactive and stdin, stdout and
# stderr are all terminals. And it is silent on any failure — no socket,
# no socat or timeout, an old Drydock (bad_request), the shared mode
# (shared_mode) — within a hard bound of half a second, socat's own -t and
# -T besides: socat is timeout's own child, so even a busybox timeout, which
# signals only its child, ends it. Once per shell, however many startup
# files source it.
_drydock_signin_reminder() {
	[ -z "${_DRYDOCK_SIGNIN_REMINDED:-}" ] || return 0
	_DRYDOCK_SIGNIN_REMINDED=1
	case $- in
	*i*) ;;
	*) return 0 ;;
	esac
	[ -t 0 ] && [ -t 1 ] && [ -t 2 ] || return 0
	_drydock_sock=${DRYDOCK_BROKER_SOCK:-/run/drydock/broker.sock}
	[ -S "$_drydock_sock" ] || return 0
	command -v timeout >/dev/null 2>&1 && command -v socat >/dev/null 2>&1 || return 0
	_drydock_answer=$(printf 'GET-CLAUDE\n' | timeout 0.5 socat -t 0.4 -T 0.4 - "UNIX-CONNECT:$_drydock_sock" 2>/dev/null) || return 0
	case "$_drydock_answer " in
	"OK signin=signed_out "*)
		echo "Claude Code isn't signed in for this workspace. Run: drydock signin" >&2
		;;
	"OK signin=no_organization "*)
		echo "Claude Code's sign-in for this workspace has no organization, so Remote Control can't run. Run: drydock signin" >&2
		;;
	esac
	return 0
}
_drydock_signin_reminder
unset -f _drydock_signin_reminder
unset _drydock_sock _drydock_answer
