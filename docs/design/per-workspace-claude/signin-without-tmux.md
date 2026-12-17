# *Sign in* without tmux

**Status: proposed, for the owner. Nothing here is built.** It would revise
[decision 20](per-workspace-claude-design.md#decided-by-the-owner)'s `drydock signin` and the
choices under it, and bring back for the per-workspace mode what
[S2](per-workspace-claude-design.md#stage-1-as-decided) decided for stage 1: Drydock's own PTY,
not tmux, keeps a sign-in alive. *View session*, the session and `drydock attach` are unchanged.
Decision 19 gains one gate: it presses New only while no sign-in is running.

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
`flock` (util-linux), which Feature 2.1.0 installs the way it installs tmux: `util-linux` on apt
and apk, `util-linux-core` on dnf, and only when `command -v flock` fails. There is no `mkdir`
fallback, because a `mkdir` lock outlives a SIGKILL, and a stale lock is what this design exists to
avoid.

`drydock signin` works in this order:

1. **Open without truncating.** It opens the lock with `exec 9<>"$lock"`, never `9>`. Nothing is
   ever written into the lock file, so a contender cannot damage anything there.
2. **Decide "held" by the lock.** A failed `flock -n 9` means a sign-in is running; that is the
   only test. The holder's details are in a separate file, `.drydock-signin.holder`, which is only
   ever read for the prompt and checked before any signal.
3. **Write the holder only after the lock is taken.** The holder file is written to a temporary
   file and renamed into place, so a reader never sees half a line. It holds:
   - the **id**: `web-<relay id>` for the web page, `tty-<random>` for a terminal;
   - its origin;
   - the pid and start time (`/proc/<pid>/stat` field 22) of the wrapper;
   - the pid and start time of the wrapper's `claude`.
4. **Only the wrapper holds the lock.** The wrapper starts `claude` as a child with
   `claude 9>&- 0<&0 & wait`, which closes fd 9 for `claude` and everything it starts. A background
   updater (decision 11), or any other child that outlives `claude`, therefore holds no lock. The
   wrapper keeps the lock until `claude` has returned and the wrapper has exited. A SIGKILL, a lost
   `docker exec` client or a crash of the wrapper releases the lock, and nothing ever reaps one.
5. **Clean up a previous holder's leftovers.** Right after taking the lock, if the holder file
   names a `claude` that is still alive (same pid *and* start time), it ends that `claude` first.
   That `claude` is one whose wrapper was killed. It also removes any takeover marker left from
   before (see below).

When the lock is free, `drydock signin` runs `claude` in the workspace folder, as today, and asks
nothing.

### Taking over: the owner's requirement

The owner asked: *"just like on the web right now, it should be possible to abort a running
sign-in from the terminal inside the container and start again there."* So a held lock is never a
dead end. `drydock signin` reads the holder file and asks:

> A sign-in started from Drydock's page is running in this workspace (since 14:02). End it and
> sign in here? [y/N]

The message says *from a terminal in the container* when a terminal started it.
`drydock signin --takeover` answers yes without asking, for a script. On yes it ends **only the
sign-in it showed**:

1. It re-reads the holder file. If the id has changed, or the recorded `claude` pid's start time no
   longer matches, it ends nothing and says another sign-in started. This makes two takeovers at
   once safe: one wins, and the other never ends the winner. A reused pid is never signalled.
2. It writes the **takeover marker**, `.drydock-signin.takeover`, naming the victim's id and its
   own origin, by temporary file and rename.
3. It sends SIGTERM to the recorded `claude` pid. It signals **only that pid, never a process
   group**: the wrapper shares its caller's group when the caller does no job control (a script,
   `bash -c`, a VS Code task, a `devcontainer exec` with no TTY). Signalling that group would kill
   the caller, and for the web page that is the exec chain. It also cannot use `setsid`, because
   `claude` needs the terminal as its controlling terminal. After 5 s it sends SIGKILL to the same
   pid, after checking its start time again.
4. It waits up to 10 s for the lock (`flock -w`) and then goes on as above. If someone else got the
   lock first, it says another sign-in started and exits.

When `claude` returns, the victim's wrapper reads the marker. If the marker names **its own id**,
it exits `75` (*taken over*) and says who took over. Otherwise it exits as an ordinary end: with
`claude`'s status, or 128 + the signal. A container stop's SIGTERM, a web *End* (`--end`) or a
stray `kill` therefore never shows as a takeover.

The web page uses the same prompt. Its launcher runs `drydock signin --web <relay id>`. A held
lock shows the question in the web terminal, answered by typing `y`, so there is no new UI and no
new route. `n` ends the relay with exit `73` (*declined*). `drydock signin --end <id>` (step 3,
with no marker) and `drydock signin --probe` complete the command:

| `--probe` exit | Meaning |
|---|---|
| `0` | No sign-in is running |
| `1` | A sign-in is running |
| `64` | Feature 2.0.x, which does not know the flag |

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
| Exit `64` | Never seen here: the launcher runs `--probe` before it starts the relay and, on `64`, launches today's tmux `SignInArgv`. A `64` that arrives anyway is a failed launch: a plain `Check`, with *"Rebuild the workspace to update its Drydock Feature."* | — |
| Web *End*, idle, sign-out of Drydock | `CheckAfterSignIn`, as today (a login finished before an End is a login) | as today |
| Shutdown, or the workspace stops, rebuilds or is deleted | Nothing, as today | — |

**`Remove` runs `drydock signin --end web-<relay id>` on every end**, not only a killed one. It is
bounded on the injected clock, and a failure is logged, not retried. It does nothing when that id no
longer holds the lock, so after a takeover it never ends the taker. It covers a `docker exec`
client that died while its wrapper did not, which would otherwise leave `claude` running in the
container.

In the terminal, `drydock signin` sends `SIGNIN-ENDED` when `claude` returns, unless it exits
`75` or `73`. There is no longer any waiting for a tmux session to vanish. If the terminal closes,
SIGHUP reaches `claude` (same foreground group), and the wrapper sends `SIGNIN-ENDED`, best effort.

**Decision 19's New waits for no sign-in to be running.** Relying on every ender to produce the
right exit code is not enough. Two cases still reach the check after a sign-in:
- A victim that ignores SIGTERM is SIGKILLed: `137`, a natural end, so `CheckAfterSignIn`.
- A `SIGNIN-ENDED` that decision 20's pacing held can fire after a new sign-in has started.

In either case, if the old login is still good, New would start the session beside the taker's
`claude` at its login prompt. So `newAfterSignIn` presses New only if both of these hold:
- no live sign-in relay for that workspace is in `terminal`'s registry;
- an exec'd `drydock signin --probe`, bounded like the pause probe, exits `0`.

Anything else withholds New, including `1`, a timeout or an exec error, since a probe refuses
rather than guesses. The verdict is still recorded, and the running sign-in's own end asks again.
On Feature 2.0.x (`64`) the gate is the relay check alone, as today's tmux sign-in has no lock to
probe.

**Boot ends orphaned web sign-ins.** No relay survives a Drydock restart, so every `web-` holder
found at boot is an orphan. After reconciliation, and before each running workspace's first check,
boot runs `drydock signin --end-web` there (`64` ignored), which ends a holder whose id starts
`web-` and nothing else. A terminal's sign-in is left alone.

**Killed mid-login.** If the login was killed before Claude Code wrote the credential, nothing is
written. The code in the browser is then useless: it is single-use and bound to the dead process's
verifier. The next sign-in starts afresh. If it was killed while writing, the check's classifier
refuses what it cannot read: `unknown`, never `signed_in`, so nothing starts, and the next login
writes over it. If the login finished at the server but was never written, claude.ai may list one
more login, as decision 13 already accepts. Whether Claude Code writes the credential atomically is
unmeasured (Q3).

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
  `--end-web` and `--probe`; `flock` installed; and their tests in `go test ./feature`.
- **`internal/wsclaude`:** the launcher's probe and its `--web` argv, `Remove` on every end, the
  per-code mapping above, the New gate in `newAfterSignIn`, boot's `--end-web`, and their tests.
- **`internal/terminal`:** the ended sentences for `75`, `73` and `64`, and the package comment's
  paragraph on the per-workspace `KindSignIn`.
- **The design:** decision 20's text and its choices, and *What the operator does*.
- **Mixed containers:** a workspace on Feature 2.0.x keeps the tmux `drydock signin` until it is
  rebuilt (Q1).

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
| Only a takeover is `75` | `go test ./feature` | SIGTERM to A's stand-in with no marker (a container stop), and `--end <A's id>`: A exits `143`, not `75`, and sends one `SIGNIN-ENDED`. **Control:** a real takeover: `75`, the taker named, no `SIGNIN-ENDED` |
| Two takeovers at once end only the one shown | `go test ./feature` | A runs; B and C take over concurrently, 20 rounds. Every round: A ended, exactly one of B or C runs, and the other exits saying another sign-in started, **without having signalled the winner** (the stand-in records signals). Control: a single takeover's signal is recorded |
| A web sign-in is taken over from a terminal, and back | `go test ./feature` | A runs `--web r1`. `drydock signin --takeover` ends it (`75`). Then `--web r2` takes over the terminal's sign-in (`75` on the terminal's side, and its line names Drydock's page) |
| `--end <id>` ends only its own | `go test ./feature` | A (`web-r1`) taken over by T. `--end web-r1` leaves T running. **Control:** `--end web-r1` while A holds the lock ends A. Likewise `--end-web` ends a `web-` holder and leaves a `tty-` one |
| Exit codes cross the transport | `test/container` (real DinD, real devcontainer CLI) | A stand-in `drydock` exiting `75`, `73`, `64` and `0` in turn, run by the launcher's exact argv through `devcontainer exec`: the relay's `ExitCode` is each code. **Control:** `1` arrives as `1`, so the row cannot pass on a transport that maps everything to one value |
| `OnEnd` per code | `internal/wsclaude`, `internal/server` | A relay ending `75` or `73` asks a plain `Check` and never `CheckAfterSignIn`; `64` asks a plain `Check` with the rebuild sentence. **Control:** `0` and `137` ask `CheckAfterSignIn` |
| No New while a sign-in runs | `internal/wsclaude` | A takeover whose victim ignores SIGTERM (exit `137`, `CheckAfterSignIn`, old login `signed_in`), and separately a held `SIGNIN-ENDED` released after a new sign-in started: with the probe answering `1`, or a live relay, New is not pressed and the verdict is recorded. A probe that times out or errors withholds it too. **Control, same function:** the taker's sign-in ends, the probe answers `0`, and New is pressed once |
| Web *End* leaves nothing in the container | `test/container` (real DinD) | A web sign-in with a stand-in `claude`: kill the relay (*End*); the stand-in process is gone from the container's process table. **Control:** before *End* it is present, and a launcher whose `Remove` skips `--end` leaves it running (the reason `--end` exists) |
| Boot ends a web orphan only | `internal/wsclaude` | Boot runs `--end-web` per running workspace before its first check. **Control:** the stand-in's holder starting `tty-` survives |
| Links arrive whole | `internal/terminal` | A stand-in prints Claude Code's OSC 8 sign-in link through the non-tmux path. `Screen`'s link target is the whole URL **with the bare-URL heuristic switched off**. Control: the same bytes through tmux 3.3a give no OSC 8 target |
| An older Feature still signs in | `internal/wsclaude` | A fake `drydock` exiting `64` to `--probe`: the launcher runs today's `SignInArgv`. Control: one answering `0` gets the `--web` argv and no tmux |
| Decision 19 is otherwise unchanged | existing `AfterSignIn` tests | They pass unedited, with the probe answering `0` |

## Open questions for the owner

1. **Older Features:** keep the tmux fallback for workspaces on 2.0.x until the next major, or have
   *Sign in* on such a workspace say *"Rebuild the workspace to update its Drydock Feature"* and
   drop the tmux path now?
2. **The web's takeover:** is typing `y` in the web terminal enough, or should the card say *a
   sign-in is running in a terminal* and offer a button? `--probe` would make the button cheap,
   but it still needs a route.
3. **Mid-login kills:** should the owner measure once, by hand, what SIGTERM does to `claude`
   between showing the URL and writing `.credentials.json`? Only a real login can show it. The
   design above holds either way, since the classifier refuses a torn file and New waits on the
   probe.

Decided here rather than asked: boot ends orphaned web sign-ins; `Remove` runs `--end` on every
end; the Feature installs `flock`, with no `mkdir` fallback.
