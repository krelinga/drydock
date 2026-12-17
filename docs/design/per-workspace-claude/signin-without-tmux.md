# *Sign in* without tmux

**Status: proposed, for the owner. Nothing here is built.** It would revise
[decision 20](per-workspace-claude-design.md#decided-by-the-owner)'s `drydock signin` and the
choices under it, and bring back for the per-workspace mode what
[S2](per-workspace-claude-design.md#stage-1-as-decided) decided for stage 1: Drydock's own PTY,
not tmux, keeps a sign-in alive. *View session*, the session, `drydock attach` and decision 19
are unchanged.

## The proposal

*Sign in* runs `claude` directly on the relay's PTY, by `devcontainer exec`, with no tmux session
`signin`. The in-container `drydock signin` runs `claude` in the foreground of the terminal it was
typed in. Both go through one Feature command, so they share one guard: **at most one sign-in runs
in a container, and either place can end the running one and start its own.**

Today the web page and `drydock signin` join one tmux session. Without tmux they cannot, so the
guard replaces the join. Two logins writing one config directory is not dangerous (the last write
wins), but it is untidy, and it is what the guard prevents.

### The sign-in lock

`drydock signin` takes an `flock` on `~/.local/state/drydock/signin.lock` (the remote user's, in
the container, not on the config volume) and writes into it a line: its **id**, its origin, its
process group and its start time. The id is `web-<relay id>` for the web page and `tty-<random>`
for a terminal. `claude` inherits the lock's descriptor, so the lock is held exactly while a
sign-in's `claude` or its wrapper lives. A SIGKILL, a lost `docker exec` client or a crash leaves
no stale lock, and nothing ever reaps one. When the lock is free, `drydock signin` runs `claude` in
the workspace folder, as today, and asks nothing.

### Taking over: the owner's requirement

The owner asked: *"just like on the web right now, it should be possible to abort a running
sign-in from the terminal inside the container and start again there."* So a held lock is never a
dead end. `drydock signin` reads the holder's line and asks:

> A sign-in started from Drydock's page is running in this workspace (since 14:02). End it and
> sign in here? [y/N]

or *from a terminal in the container*. `drydock signin --takeover` answers yes without asking, for
a script. On yes it ends **only the sign-in it showed**:

1. It re-reads the line. If the id has changed, another sign-in started meanwhile, so it ends
   nothing and says so. This makes two takeovers at once safe: one wins, and the other never ends
   the winner (no ping-pong).
2. It sends SIGTERM to the holder's process group. The holder's wrapper forwards it to `claude`
   and exits `75` (*taken over*). After 5 s it sends SIGKILL.
3. It waits up to 10 s for the lock (`flock -w`), then runs `claude` as above. If someone else got
   the lock first, it says another sign-in started and exits.

The web page uses the same prompt. Its launcher runs `drydock signin --web <relay id>`. A held
lock shows the question in the web terminal, answered by typing `y`, so no new UI and no new
route. `n` ends the relay with exit `73` (*declined*).

Nothing here touches the broker. The lock lives in the container, and only the container's own
user signals the container's own processes, as `drydock signin` already requires
(the owner of `CLAUDE_CONFIG_DIR`). The broker keeps its two verbs, which carry nothing secret and
take their workspace from the socket.

### Ends, and what each side shows

| How a sign-in ends | Who asks for the check after a sign-in | What the operator sees |
|---|---|---|
| `/exit`, or `claude` exits | Web: the relay's end, as today. Terminal: `drydock signin` sends `SIGNIN-ENDED` as `claude` returns. No more waiting for a tmux session to vanish | as today |
| Web *End*, idle, sign-out of Drydock, shutdown | The relay's end, as today (decision 19) | The relay's `Remove` runs `drydock signin --end web-<relay id>`, which ends that id and nothing else. Without it, a killed `docker exec` client would leave `claude` running in the container |
| The workspace stops, rebuilds or is deleted | Nobody, as today | The container's stop ends it |
| **Taken over** (exit `75`) | **Nobody**: the sign-in that took over asks when it ends | Web: *"This sign-in was ended from a terminal in the workspace's container."* Terminal: *"drydock: this sign-in was ended from Drydock's page."* (or *"from another terminal"*) |
| Declined (exit `73`) | Nobody: nothing was started | The relay ends with the prompt's answer |
| The terminal closes (SIGHUP) | `drydock signin` ends `claude` and sends `SIGNIN-ENDED`, best effort. A sign-in may have finished, and the verdict decides | — |

A taken-over sign-in asks nothing, because its check could otherwise find a login the first
sign-in finished and start the session beside the new `claude` still at its prompt. Today's rule
*a sign-in detached is not ended* existed for the same reason. The new `claude`'s end asks, and
decision 19's gates hold.

**Killed mid-login.** If the login was killed before Claude Code wrote the credential, nothing is
written. The code in the browser is then useless: it is single-use and bound to the dead process's
verifier. The next sign-in starts afresh. If it was killed while writing, the check's classifier
refuses what it cannot read: `unknown`, never `signed_in`, so nothing starts, and the next login
writes over it. If the login finished at the server but was never written, claude.ai may list one
more login, as decision 13 already accepts. Whether Claude Code writes the credential atomically is
unmeasured (Q3).

### What is lost, and what is gained

**Lost:** the web page and a terminal joining one login (replaced by the takeover); a web sign-in
surviving a Drydock restart (rare: press *Sign in* again); detaching `drydock signin` (closing the
terminal ends the sign-in).

**Gained:**
- `claude`'s OSC 8 links reach `Screen` intact, so #275's one-link heuristic is no longer needed
  for *Sign in*. It stays for *View session*, which is still tmux.
- *Sign in* no longer depends on the container's tmux version: 3.3a's dropped links,
  `-T 256,RGB,hyperlinks` and the `-2 -u` fallback stop mattering for it.
- `drydock signin` shrinks to a lock, a prompt and a foreground `claude`. There is no wait loop, no
  *detached is not ended* rule, no `switch-client` case, and no *how to get back* line.
- On the web side, the end of a sign-in is the end of the `docker exec`.

**Unchanged:** the Feature still installs tmux (*View session*, the session, `drydock attach`).

### Cost

- **Feature 2.1.0:** `drydock signin` rewritten, with `--takeover`, `--web <id>` and `--end <id>`,
  and its tests in `go test ./feature`.
- **`internal/wsclaude`:** `SignInArgv`, `Remove` (`--end`), the `75`/`73` mapping to no check, and
  their tests.
- **`internal/terminal`:** the ended sentences for `75` and `73`, and the package comment's
  paragraph on the per-workspace `KindSignIn`.
- **The design:** decision 20's text and its choices, and *What the operator does*.
- **Mixed containers:** a workspace on Feature 2.0.x keeps the tmux `drydock signin` until it is
  rebuilt. The launcher runs `drydock signin --web`, and on `64` (usage: an older Feature) runs
  today's `SignInArgv` (Q1).

## Test plan

Each prohibition has its positive control in the same function. Stand-in `claude`s only: no test
runs a real `claude auth login`.

| Property | Tier | What proves it |
|---|---|---|
| The guard refuses, and is not a dead end | `go test ./feature` | Start sign-in A (stand-in `claude`). B answers `n`: B exits non-zero, A's stand-in is alive, one stand-in runs. **Control, same function:** C answers `y`: A's stand-in gets SIGTERM, A's wrapper exits `75`, C's stand-in runs, still exactly one |
| A web sign-in is taken over from a terminal, and back | `go test ./feature` | A runs `--web web-r1`. `drydock signin --takeover` from a terminal ends it (`75`). Then `--web web-r2` takes over the terminal's sign-in (`75` on the terminal's side, and its line names Drydock's page) |
| Two takeovers at once end only the one shown | `go test ./feature` | A runs; B and C take over concurrently, 20 rounds. Every round: A ended, exactly one of B or C runs, and the other exits saying another sign-in started, **without having signalled the winner** (the stand-in records signals). Control: a single takeover's signal is recorded |
| `--end <id>` ends only its own | `go test ./feature` | A (`web-r1`) taken over by T. `--end web-r1` leaves T running. **Control:** `--end web-r1` while A holds the lock ends A |
| The lock is never stale | `go test ./feature` | SIGKILL A's wrapper and its stand-in: the next `drydock signin` runs at once, with no prompt. Control: with A alive, it prompts |
| A taken-over sign-in asks nothing | `go test ./feature`; `internal/wsclaude` | Feature: the stand-in broker receives no `SIGNIN-ENDED` from a sign-in ended `75`. **Control:** the same sign-in ending by `/exit` sends exactly one. wsclaude: a relay ending with exit `75` or `73` asks no `CheckAfterSignIn`; one ending with `0` asks one |
| Web *End* leaves nothing in the container | `test/container` (real DinD) | A web sign-in with a stand-in `claude`: kill the relay (*End*); the stand-in process is gone from the container's process table. **Control:** before *End* it is present, and a launcher whose `Remove` skips `--end` leaves it running (the reason `--end` exists) |
| Links arrive whole | `internal/terminal` | A stand-in prints Claude Code's OSC 8 sign-in link through the non-tmux path. `Screen`'s link target is the whole URL **with the bare-URL heuristic switched off**. Control: the same bytes through tmux 3.3a give no OSC 8 target |
| An older Feature still signs in | `internal/wsclaude` | A fake `drydock` exiting `64` to `--web`: the launcher runs today's `SignInArgv`. Control: one accepting `--web` gets no tmux argv |
| Decision 19 is unchanged | existing `AfterSignIn` tests | They pass unedited, with the check asked from the new end paths |

## Open questions for the owner

1. **Older Features:** keep the tmux fallback for workspaces on 2.0.x until the next major, or have
   *Sign in* on such a workspace say *"Rebuild the workspace to update its Drydock Feature"* and
   drop the tmux path now?
2. **The web's takeover:** is typing `y` in the web terminal enough, or should the card say *a
   sign-in is running in a terminal* and offer a button? A button needs a probe and a route.
3. **Mid-login kills:** should the owner measure once, by hand, what SIGTERM does to `claude`
   between showing the URL and writing `.credentials.json`? Only a real login can show it. The
   design above holds either way, since the classifier refuses a torn file.
4. **An orphan after a Drydock crash:** a web sign-in whose `Remove` never ran keeps its `claude`
   in the container until a takeover, a stop or a rebuild ends it. Is that acceptable, or should
   boot run `--end web-*` in each running workspace?
5. **`flock`:** it is in util-linux and BusyBox, but not in every image. Should the Feature install
   it, or should `drydock signin` fall back to a `mkdir` lock with a liveness check, which can go
   stale after a SIGKILL?
