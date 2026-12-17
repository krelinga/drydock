# *Sign in* without tmux

**Status: decided by the owner (see [Decided by the owner](#decided-by-the-owner-2026-12-17)) and
being built: the Feature half (2.1.0) and the server half land as separate changes.** It revises
[decision 20](per-workspace-claude-design.md#decided-by-the-owner)'s `drydock signin` and the
choices under it, and bring back for the per-workspace mode what
[S2](per-workspace-claude-design.md#stage-1-as-decided) decided for stage 1: Drydock's own PTY,
not tmux, keeps a sign-in alive. *View session*, the session and `drydock attach` are unchanged.
Decision 19 gains one best-effort gate: it presses New only while no sign-in is running.

## The proposal

*Sign in* runs `claude` directly on the relay's PTY, by `devcontainer exec`, with no tmux session
`signin`. The in-container `drydock signin` runs `claude` in the foreground of the terminal it was
typed in. Both go through one Feature command, so they share one guard: **at most one sign-in runs
in a container, and either place can end the running one and start its own.**

Today the web page and `drydock signin` join one tmux session. Without tmux they cannot, so the
guard replaces the join. Two logins writing one config directory is not dangerous (the last write
wins), but it is untidy, and it is what the guard prevents.

### The sign-in lock

The lock is `$CLAUDE_CONFIG_DIR/.drydock-signin.lock`, next to the credential it guards. It is on
the workspace's own volume, not under `$HOME`, so a `docker exec -u`, a `sudo -u` that keeps
`HOME`, or a `remoteUser` with another environment cannot get a second lock for the same
credential. `drydock signin` already refuses unless it owns `CLAUDE_CONFIG_DIR`. The lock needs
util-linux's `flock`, which Feature 2.1.0 installs the way it installs tmux: `util-linux` on apt,
`util-linux-core` on dnf, `flock` on apk, and only when `flock -w` fails. The test is for `-w`,
not the name, because busybox's `flock`, Alpine's default, has none, and the wait in step 5 and the
second try below would wait for nothing; the install fails if `flock -w` still fails after it, and
the wrapper refuses such a `flock` with a rebuild message. There is no `mkdir`
fallback, because a `mkdir` lock outlives a SIGKILL, and a stale lock is what this design exists to
avoid.

`drydock signin` (bash) works in this order:

1. **Open without truncating.** It opens the lock with `exec 9<>"$lock"`, never `9>`. Nothing is
   ever written into the lock file, so a contender cannot damage anything there.
2. **Decide "held" by the lock, and never by a moment's probe.** A failed `flock -n 9` is retried
   once as `flock -w 1 9`. Only if that fails too is a sign-in running. `--probe` holds the lock
   for microseconds; a real holder holds it for as long as a login takes, so the retry means a
   probe never makes a contender prompt over a stale holder or report a spurious *another sign-in
   started*. `--end`, `--end-web-except` and the takeover's re-read never take the lock at all:
   they act only on a holder file whose recorded pid and start time match a live process.
3. **Write the holder in two steps, after the lock is taken.** The holder's details are in a
   separate file, `.drydock-signin.holder`, always written to a temporary file and renamed into
   place, so a reader never sees half a line. The first write, before `claude` starts, holds:
   - the **id**: `web-<boot nonce>-<relay id>` for the web page (see *Boot* below), or
     `tty-<random>` for a terminal;
   - its origin;
   - the pid and start time (`/proc/<pid>/stat` field 22) of the wrapper.

   The second write adds the pid and start time of the wrapper's `claude`. The wrapper removes the
   file before it exits, while it still holds the lock.
4. **Only the wrapper holds the lock.** The wrapper starts `claude` as a child with
   `claude 9>&- 0<&0 &` and keeps `pid=$!`. `9>&-` closes fd 9 for `claude` and everything it
   starts, so a background updater (decision 11), or any other child that outlives `claude`,
   holds no lock. `0<&0` overrides the `/dev/null` stdin that bash gives a background job, and
   `claude` stays in the wrapper's process group, so it is still the terminal's foreground job.
5. **Wait until `claude` is reaped, not until `wait` returns.** The wrapper traps HUP, INT and
   TERM only to set a flag (`sig=1`); a trapped signal makes `wait` return early while `claude`
   still runs. So it loops on that flag, never on the pid:
   `while :; do sig=; wait "$pid"; st=$?; [ -n "$sig" ] || break; done`. A `wait` that no trap
   interrupted has reaped `claude`, and `st` is `claude`'s own status. A `kill -0 "$pid"` loop
   would be wrong: once `claude` is reaped its pid can be reused, and the loop would spin with the
   lock held for as long as the stranger lives. Only then does the wrapper remove the holder file
   and exit, which releases the lock. So the lock is held exactly as long as `claude` lives, and
   the wrapper's status is `claude`'s.
6. **A SIGKILL, a lost `docker exec` client or a crash of the wrapper releases the lock**, and
   nothing ever reaps one. Right after taking the lock, if a holder file is left and names a
   `claude` that is still alive (same pid *and* start time), the new holder ends that `claude`
   first; it is one whose wrapper was killed. It ends it by the takeover's own sequence (below):
   SIGTERM to that pid only, SIGKILL after 5 s, the start time checked before each signal. It also
   removes any takeover marker left from before.

A difference that turned out not to matter, measured by a container row rather than assumed: with
job control off, bash starts a background job with SIGINT and SIGQUIT ignored. **Measured on
`2.1.289`** (`TestThePerWorkspaceModeEndToEnd`): the native `claude`, started as `drydock signin`
starts it and left at its first screen, ignores neither (its `SigIgn` is the foreground start's,
SIGPIPE alone), so it resets both itself. In any case `claude` runs in raw mode, so `^C` is a byte
it reads, not a signal, and nothing in this design sends either signal.

When the lock is free, `drydock signin` runs `claude` in the workspace folder, as today, and asks
nothing.

### Taking over: the owner's requirement

The owner asked: *"just like on the web right now, it should be possible to abort a running
sign-in from the terminal inside the container and start again there."* So a held lock is never a
dead end. `drydock signin` reads the holder file and asks:

> A sign-in started from Drydock's page is running in this workspace (since 14:02). End it and
> sign in here? [y/N]

The message says *from a terminal in the container* when a terminal started it. If the holder file
is absent, or names a wrapper that is not alive, or has no `claude` pid yet, the holder is between
taking the lock and starting `claude`: the reader re-reads for up to 2 s, and if that does not
settle it, says *"A sign-in is starting in this workspace. Run drydock signin again in a
moment."* and exits `73`. A sign-in that is starting cannot be signalled yet, so this is the one
answer that cannot take over, and it lasts a moment.

`drydock signin --takeover` answers yes without asking, for a script. On yes it ends **only the
sign-in it showed**:

1. **Takers are serialized.** It takes a second lock, `.drydock-signin.takeover.lock`, with
   `flock -n` (opened `<>` as well, and closed, like the first, for every child the taker starts:
   its `sleep`, its `flock -w 10` and its `claude`). If another taker holds
   it, it ends nothing and says *another sign-in is taking over*. So only one marker is ever being
   written, and it names the one taker that signals. It holds this lock until it has the sign-in
   lock or has given up.
2. It re-reads the holder file. If the id has changed, or the recorded `claude` pid's start time no
   longer matches, it ends nothing and says another sign-in started. A reused pid is never
   signalled.
3. It writes the **takeover marker**, `.drydock-signin.takeover`, naming the victim's id and its
   own origin, by temporary file and rename.
4. It sends SIGTERM to the recorded `claude` pid, after checking its start time once more. It
   signals **only that pid, never a process group**: the wrapper shares its caller's group when
   the caller does no job control (a script, `bash -c`, a VS Code task, a `devcontainer exec` with
   no TTY). Signalling that group would kill the caller, and for the web page that is the exec
   chain. It also cannot use `setsid`, because `claude` needs the terminal as its controlling
   terminal. After 5 s it sends SIGKILL to the same pid, after checking its start time again. **A
   taker that sends no signal** (the start time changed, or `kill` failed) **removes the marker it
   wrote** before it says so.
5. It waits up to 10 s for the lock (`flock -w`) and then goes on as above. If someone else got the
   lock first, it says another sign-in started and exits.

When `claude` has been reaped, the victim's wrapper exits `75` (*taken over*), naming the taker,
**only if the marker names its own id and `claude` ended by a signal** (`wait` status above 128).
Otherwise it exits with `claude`'s own status: 0 for a login that finished, or 128 + the signal for
a web *End* (`--end`, which writes no marker) or a stray `kill`. This covers three cases:
- `claude` finishes the login and exits 0 between the taker's re-check and its SIGTERM: not `75`.
- The taker dies after writing the marker without signalling: not `75`, since there was no signal.
- A stop of the container: `docker stop` signals only PID 1, then SIGKILLs the rest, so the
  wrapper sees no marker for itself and the workspace's own end applies.

`claude`'s own status never reads as one of the wrapper's: a `64`, `69`, `73`, `75`, `126` or `127`
from `claude` leaves the wrapper as `1`, under `--web` and in the terminal alike (so `OnEnd` never
takes a `claude` that exited `127` for an older Feature, or `75` for a takeover).

The holder's second write, naming `claude`, can fail (a full volume). A `claude` the holder does not
name can be neither taken over nor ended by `--end`, so the wrapper ends it, removes the holder,
and refuses.

The web page uses the same prompt. Its launcher runs `drydock signin --web <boot nonce>-<relay
id>`. A held lock shows the question in the web terminal, answered by typing `y`, so there is no
new UI and no new route. `n` ends the relay with exit `73` (*declined*). **`--web` never sends
`SIGNIN-ENDED`**: Drydock's `OnEnd` asks for the check itself. `drydock signin --end <id>` (step
4, with no marker) and `drydock signin --probe` complete the command:

| `--probe` exit | Meaning | What Drydock does |
|---|---|---|
| `0` | No sign-in is running | as below |
| `1` | A sign-in is running, **or** `drydock` refused (its `die` exits `1`, for example the `-O` check) | treated as running, which fails closed: New is withheld |
| `64` | Feature 2.0.x, which does not know the flag | no tmux fallback (decision 1): a *Sign in* there ends saying *"Rebuild the workspace to update its Drydock Feature."* |
| `127` | No `drydock` in the container: a Feature older than the command | the same as `64` |

Nothing here touches the broker. The lock lives in the container, and only the container's own
user signals the container's own processes. The broker keeps its two verbs, which carry nothing
secret and take their workspace from the socket.

### Ends, and what Drydock does with each

The relay already records a natural end's exit code (`View.ExitCode`). `OnEnd` acts on it:

| Relay end | `OnEnd` | What the operator sees |
|---|---|---|
| Natural end, exit `0` or any code below | `CheckAfterSignIn`, as today | as today |
| Natural end, exit `75` (taken over) | A plain `Check`, which records the verdict and never presses New. The sign-in that took over asks when it ends | *"This sign-in was ended from a terminal in the workspace's container."* |
| Natural end, exit `73` (declined) | A plain `Check` | The relay ends with the prompt's answer |
| Exit `64` or `127` (a Feature older than `--web`) | A plain `Check`. As built, the launcher runs no `--probe` first and there is no tmux fallback (the owner's decision 1): a workspace on an older Feature is told to rebuild | *"Rebuild the workspace to update its Drydock Feature."* |
| Web *End*, idle, sign-out of Drydock | `CheckAfterSignIn`, as today (a login finished before an End is a login) | as today |
| Shutdown, or the workspace stops, rebuilds or is deleted | Shutdown: nothing. A stop, rebuild or delete: a plain `Check`, as today (it presses nothing) | — |

**`Remove` runs `drydock signin --end web-<boot nonce>-<relay id>` on every end** of a relay it
launched with `--web`, not only a killed one. It is bounded on the injected clock, and a failure is
logged, not retried. It does nothing when that id is not the holder, so after a takeover it never
ends the taker. It covers a `docker exec` client that died while its wrapper did not, which would
otherwise leave `claude` running in the container. On an older Feature `--end` exits `64` or `127`,
which is nothing to end: with no tmux fallback, no sign-in ran there.

In the terminal, `drydock signin` sends `SIGNIN-ENDED` once `claude` is reaped, unless it exits
`75` or `73`. There is no longer any waiting for a tmux session to vanish. If the terminal closes,
SIGHUP reaches `claude` (same foreground group), and the wrapper sends `SIGNIN-ENDED`, best effort.
Under `--web` it never sends `SIGNIN-ENDED`, since `OnEnd` asks for the check itself.

**Decision 19's New waits for no sign-in to be running, best effort.** Relying on every ender to
produce the right exit code is not enough. Two cases still reach the check after a sign-in:
- A victim that ignores SIGTERM is SIGKILLed: `137`, a natural end, so `CheckAfterSignIn`.
- A `SIGNIN-ENDED` that decision 20's pacing held can fire after a new sign-in has started.

In either case, if the old login is still good, New would start the session beside the taker's
`claude` at its login prompt. So New is pressed only if both of these hold:
- no live sign-in relay for that workspace is in `terminal`'s registry;
- an exec'd `drydock signin --probe`, bounded like the pause probe, exits `0`.

**Where the gate runs.** It is the first thing in the job body `newAfterSignIn` hands
`SessionJobFrom`, before `writeHow` writes the `StartingAfterSignIn` announcement, so a withheld
New announces nothing. It does not go in `AfterSignIn`'s `allowed`, which runs under provision's
lock, where an exec would hold every other workspace's door. A withheld New returns a sentinel,
`wsclaude.ErrSignInRunning`, without calling `New`. Returning `nil` would not do: `JobEnd` would
write `ok`, *"Started the Claude Code session after Sign in."* So `workspace.job` gains a fourth
outcome, `withheld`, at `info`, with the message *"The Claude Code session was not started: a
sign-in is running."*, written for that sentinel alone. `SessionJobFrom` does not log it, and the
card shows no error, since the UI treats `withheld` like `ok` and ends the in-flight mark. The
verdict is still recorded, as the check already did, and the running sign-in's own end asks again.

Anything but `0` withholds New, including `1` (which is also `drydock`'s refusal: fail closed), a
timeout or an exec error, since a probe refuses rather than guesses. A timeout or an error is
withheld under its own sentinel, `wsclaude.ErrSignInUnknown`, whose message says what is known:
*"The Claude Code session was not started: Drydock could not tell whether a sign-in is running."*
A busybox `flock` without `-w` makes `--probe` exit `1` with its rebuild message; Drydock reads
that `1` as a sign-in running and withholds New, which is acceptable, since a sign-in on that
workspace cannot run either until it is rebuilt. On `64` or `127` (an older Feature) the gate is
the relay check alone: such a Feature has no lock to probe, and a sign-in there only says to
rebuild.

The gate is best effort, not a lock: a terminal sign-in begun between the probe's `0` and `New`
still runs beside the new session, as it can today. The gate closes the two cases above, which are
a sign-in already running, not one that races the press.

**Boot ends orphaned web sign-ins, and only this process's predecessors'.** No relay survives a
Drydock restart, so a `web-` holder from an earlier process is an orphan. But boot's per-workspace
resume (`ResumeClaude`) runs beside `api.Serve`, so an operator can press *Sign in* before boot
reaches that workspace. So each process draws a random **boot nonce** at start, puts it in every
web id (`web-<boot nonce>-<relay id>`), and boot runs `drydock signin --end-web-except <boot
nonce>` in each running workspace, after reconciliation and before its first check (`64` and `127`
ignored). It ends a holder whose id starts `web-` and does not carry this nonce, and nothing else.
A web sign-in this process started, and a terminal's, are left alone.

**Killed mid-login.** If the login was killed before Claude Code wrote the credential, nothing is
written. The code in the browser is then useless: it is single-use and bound to the dead process's
verifier. The next sign-in starts afresh. If it was killed while writing, the check's classifier
refuses what it cannot read: `unknown`, never `signed_in`, so nothing starts, and the next login
writes over it. If the login finished at the server but was never written, claude.ai may list one
more login, as decision 13 already accepts. Whether Claude Code writes the credential atomically is
unmeasured, and the owner chose not to measure it (decision 3).

### What is lost, and what is gained

**Lost:**
- The web page and a terminal joining one login. The takeover replaces it.
- A web sign-in surviving a Drydock restart. This is rare, and the fix is to press *Sign in* again.
- Detaching `drydock signin`. Closing the terminal ends the sign-in.

**Gained:**
- `claude`'s OSC 8 links reach `Screen` intact, so #275's one-link heuristic is no longer needed
  for *Sign in*. It stays for *View session*, which is still tmux.
- *Sign in* no longer depends on the container's tmux version: 3.3a's dropped links,
  `-T 256,RGB,hyperlinks` and the `-2 -u` fallback stop mattering for it.
- `drydock signin` shrinks to a lock, a prompt and a foreground `claude`. There is no wait loop, no
  *detached is not ended* rule, no `switch-client` case, and no *how to get back* line.
- On the web side, the end of a sign-in is the end of the `docker exec`.

**Unchanged:** the Feature still installs tmux, which the session, *View session* and
`drydock attach` still use. This design does not let it drop tmux.

### Cost

- **Feature 2.1.0:** `drydock signin` rewritten, with `--takeover`, `--web <id>`, `--end <id>`,
  `--end-web-except <nonce>` and `--probe`; `flock` installed; and their tests in `go test ./feature`.
- **`internal/wsclaude`:** the boot nonce, the launcher's probe and its `--web` argv, `Remove` on
  every end (by the argv it launched), the per-code mapping above, the New gate first in
  `newAfterSignIn`'s body, boot's `--end-web-except`, and their tests.
- **`internal/workspace`:** the `withheld` job outcome and its message. Today `JobEnd.event(failed
  bool)` and `Store.EndJob` know only failed or not, so `ErrSignInRunning` would be written
  `failed` at `warn`. The failed bit becomes the error itself, and `ErrSignInRunning` maps to
  `withheld` at `info` before the cancelled and failed cases, with a test in `job_test.go`
  (`TestEndJobOutcomes` gains the row; its control is any other error staying `failed`).
- **`web/`:** the reducer ending the in-flight mark on `withheld`, as on `ok`, and the outcome
  union (`'ok' | 'failed' | 'cancelled'`, in the types and the mock) gaining `'withheld'`.
- **`internal/terminal`:** the ended sentences for `75`, `73` and `64`, and the package comment's
  paragraph on the per-workspace `KindSignIn`.
- **The design:** decision 20's text and its choices, and *What the operator does*.
- **Mixed containers:** a workspace on Feature 2.0.x cannot sign in from Drydock's page until it
  is rebuilt, which takes the Feature to 2.1.0 (decision 1); its terminal `drydock signin` stays
  the tmux one until then.

## Test plan

Each prohibition has its positive control in the same function. Stand-in `claude`s only: no test
runs a real `claude auth login`.

| Property | Tier | What proves it |
|---|---|---|
| The guard refuses, and is not a dead end | `go test ./feature` | Start sign-in A (stand-in `claude`). B answers `n`: B exits `73`, A's stand-in is alive, one stand-in runs. **Control, same function:** C answers `y`: A's stand-in gets SIGTERM, A's wrapper exits `75` naming C's origin, C's stand-in runs, still exactly one |
| A contender changes nothing | `go test ./feature` | With A holding, B's failed `flock -n` and its `n` leave the lock file and the holder file byte-identical, and A's takeover re-read still matches. **Control:** a successful acquisition rewrites the holder file with the new id |
| A lingering child holds no lock | `go test ./feature` | A's stand-in starts a `setsid` grandchild that outlives it, then exits: the next `drydock signin` runs at once, with no prompt, while the grandchild lives. **Control:** with A's stand-in alive, it prompts |
| The lock is never stale | `go test ./feature` | SIGKILL A's wrapper: the next `drydock signin` takes the lock and ends A's orphaned stand-in (pid and start time). SIGKILL both: it runs at once. **Control:** with A alive, it prompts |
| A takeover signals one pid, never its caller | `go test ./feature` | A is started by a script with no job control (`bash -c`, no TTY). A takeover ends A's stand-in, and the script survives and sees the exit. **Control:** the stand-in records the SIGTERM. A holder file whose pid's start time does not match is never signalled; the control is one that matches |
| Only a takeover is `75` | `go test ./feature` | SIGTERM to A's stand-in with no marker (a stray `kill`), and `--end <A's id>`: A exits `143`, not `75`, and sends one `SIGNIN-ENDED`. **Control:** a real takeover: `75`, the taker named, no `SIGNIN-ENDED` |
| A marker without a signal is not a takeover | `go test ./feature` | Write a marker naming A's id and send no signal; A's stand-in then exits `0`: A exits `0` and sends one `SIGNIN-ENDED`. A taker whose `kill` fails leaves no marker. **Control:** a real takeover, marker and SIGTERM: `75` |
| The lock outlives an interrupted `wait` | `go test ./feature` | A's stand-in ignores TERM and HUP and keeps running; send TERM, then HUP, to A's wrapper: the wrapper is still waiting, the lock is still held (B prompts), and once the stand-in exits `3` the wrapper exits `3`. **Control:** with the loop replaced by one bare `wait`, the wrapper exits early and B runs at once beside the stand-in. **Reused-pid control:** the stand-in exits, and a stranger is started at its pid (`ns_last_pid` in a pid namespace of the test's own, or a pid-wrap loop): the wrapper exits at once with the stand-in's status and the lock is free, where a `kill -0` loop would spin |
| A holder that changed while the prompt was open is not taken over | `go test ./feature` | B's `[y/N]` is open over A; A ends by itself and C starts. B's `y`: B exits `1` saying another sign-in started, and neither A's old pid nor C's `claude` is signalled, no marker left. **Control:** a `y` over C, unchanged: C exits `75` |
| A stale marker is not a takeover | `go test ./feature` | A marker naming another id, then SIGTERM to A's stand-in: A exits `143`, not `75`, and sends one `SIGNIN-ENDED`. **Control:** a real takeover's `75` (in the same function as *Only a takeover is `75`*) |
| A `flock` without `-w` is refused | `go test ./feature` | A stand-in `flock` that refuses `-w`, as busybox's: `signin` and `--probe` exit `1` with the rebuild sentence and start no `claude`. **Control:** util-linux's `flock` on the same environment runs one |
| A failed holder write ends its `claude` | `go test ./feature` | A stand-in `mv` that fails the holder's second write: the sign-in exits `1`, its `claude` got SIGTERM and is gone, the holder is removed, the lock free, no `SIGNIN-ENDED`. **Control:** the same `mv`, failing nothing, lets a sign-in settle |
| `claude`'s status never reads as the wrapper's | `go test ./feature` | `claude` exiting `64`, `69`, `73`, `75`, `126` and `127`, from a terminal and under `--web`: the wrapper exits `1`. **Control:** `claude`'s `3` is passed on |
| A probe never makes a contender prompt | `go test ./feature` | `--probe` in a tight loop while B starts on a free lock, 50 rounds: B never prompts. **Control:** with A holding, B prompts every round |
| A holder that is starting is not offered for takeover | `go test ./feature` | A holder file with no `claude` pid, or naming a dead wrapper, while the lock is held: B says *a sign-in is starting* and signals nothing. **Control:** once A's second write lands, B offers the takeover |
| Two takeovers at once end only the one shown | `go test ./feature` | A runs; B and C take over concurrently, 20 rounds. Every round: A ended, exactly one of B or C wrote the marker and runs, and the other exits saying another sign-in is taking over or started, **without having signalled** (the stand-in records signals). Control: a single takeover's signal is recorded |
| Background start's ignored signals | `test/container` (real DinD), measured once and recorded | The Feature's real native `claude`, with no credential, started by the wrapper in the background and left at its first screen (no login is begun, let alone completed), then killed: its `SigIgn` in `/proc/<pid>/status` records whether SIGINT and SIGQUIT stay ignored. **Control:** the same `claude` started in the foreground shows neither ignored. Recorded on `2.1.289`: neither stays ignored (`SigIgn` `1000`, SIGPIPE, in both starts) |
| A web sign-in is taken over from a terminal, and back | `go test ./feature` | A runs `--web n1-r1`. `drydock signin --takeover` ends it (`75`). Then `--web n1-r2` takes over the terminal's sign-in (`75` on the terminal's side, and its line names Drydock's page). Neither `--web` run sends `SIGNIN-ENDED`; the control is the terminal's own end, which sends one |
| `--end <id>` ends only its own | `go test ./feature` | A (`web-n1-r1`) taken over by T. `--end web-n1-r1` leaves T running. **Control:** `--end web-n1-r1` while A holds the lock ends A. Likewise `--end-web-except n2` ends a `web-n1-` holder and leaves a `web-n2-` one and a `tty-` one |
| Exit codes cross the transport | `test/container` (real DinD, real devcontainer CLI) | A stand-in `drydock` exiting `75`, `73`, `64` and `0` in turn, run by the launcher's exact argv through `devcontainer exec`: the relay's `ExitCode` is each code. **Control:** `1` arrives as `1`, so the row cannot pass on a transport that maps everything to one value. As built (Feature half): each code by `sh -c 'exit N'`, and the real `drydock signin`'s usage `64`, through `devcontainer exec` on a PTY |
| `OnEnd` per code | `internal/wsclaude`, `internal/server` | A relay ending `75` or `73` asks a plain `Check` and never `CheckAfterSignIn`; `64` or `127` (an older Feature) asks a plain `Check` with the rebuild sentence and starts nothing else, no tmux fallback (decision 1). **Control:** `0` and `137` ask `CheckAfterSignIn` |
| No New while a sign-in runs | `internal/wsclaude` | A takeover whose victim ignores SIGTERM (exit `137`, `CheckAfterSignIn`, old login `signed_in`), and separately a held `SIGNIN-ENDED` released after a new sign-in started: with the probe answering `1`, or a live relay, New is not pressed and the verdict is recorded. A probe that times out, errors or exits `1` from a refusal withholds it too. **Control, same function:** the taker's sign-in ends, the probe answers `0`, and New is pressed once |
| A withheld New announces nothing and fails nothing | `internal/wsclaude`, `internal/provision` | With the probe answering `1`: no `workspace.claude` carrying `StartingAfterSignIn` is written, no `session_starting` is shown, the probe ran before `writeHow`, the `workspace.job` outcome is `withheld` at `info`, and nothing is logged. **Control:** with the probe answering `0`, the announcement precedes `New` and the outcome is `ok` |
| Web *End* leaves nothing in the container | `test/container` (real DinD) | A web sign-in with a stand-in `claude`: kill the relay (*End*); the stand-in process is gone from the container's process table. **Control:** before *End* it is present, and a launcher whose `Remove` skips `--end` leaves it running (the reason `--end` exists). As built (Feature half): the real `claude`, with no credential, at its first screen under `drydock signin --web n1-r1`; the exec client is killed (`claude` measured still running), then `--end web-n1-r1` leaves neither the wrapper nor `claude` alive and `--probe` free. **Controls:** `--probe` held before, and `--end web-n1-r2` and `--end-web-except n1` leave it running |
| Boot ends a web orphan only | `internal/wsclaude` | Boot runs `--end-web-except <its nonce>` per running workspace before its first check. **Control:** the stand-in's holder starting `tty-` survives |
| A web sign-in started during boot's sweep survives it | `internal/wsclaude`, `internal/server` | Hold the sweep of one workspace; press *Sign in* there (the relay's id carries this process's nonce); release the sweep: the new sign-in's stand-in runs on. **Control, same function:** a holder carrying an older nonce is ended by the same sweep |
| Links arrive whole | `internal/terminal` | A stand-in prints Claude Code's OSC 8 sign-in link through the non-tmux path. `Screen`'s link target is the whole URL **with the bare-URL heuristic switched off**. Control: the same bytes through tmux 3.3a give no OSC 8 target |
| An older Feature is told to rebuild | `internal/wsclaude`, `internal/terminal` | A fake `drydock` exiting `64`, and none at all (`127`), to `--web`: the relay ends saying *"Rebuild the workspace to update its Drydock Feature."*, a plain `Check` is asked, no tmux session is started, and `--end`'s `64`/`127` is not an error. Control: one answering `0` ends with no such sentence and asks `CheckAfterSignIn` |
| Decision 19 is otherwise unchanged | existing `AfterSignIn` tests | They pass unedited, with the probe answering `0` |

## Decided by the owner (2026-12-17)

1. **Older Features: no tmux fallback.** A workspace on Feature 2.0.x (whose `drydock signin`
   exits `64` for the new flags) or one with no `drydock` (`127`) is told *"Rebuild the workspace
   to update its Drydock Feature."* The tmux sign-in path is dropped now, not kept until the next
   major.
2. **The web's takeover is typing `y` in the web terminal.** No card text, no button, no route.
3. **No hand measurement of a mid-login SIGTERM.** The design holds either way: the classifier
   refuses a torn file, and New waits on the probe.

Decided here rather than asked: boot ends orphaned web sign-ins from earlier processes only;
`Remove` runs `--end` on every end of a `--web` relay; the Feature installs `flock`, with no
`mkdir` fallback; takeovers are serialized by a lock of their own rather than last-writer-wins.
