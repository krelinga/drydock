# Letting Claude Code auto-update

**Status: an exploration for the owner. Nothing here is built.** It reopens option F of
[claude-updates-design.md](claude-updates-design.md) ("let it auto-update", dropped there), starting
from the owner's question: is most of Drydock's parsing in the login, and would a terminal in the
browser remove it?

## The premise, checked

Mostly no. The login is the **largest single scrape**: `classify/login.go` is 343 of the 903 lines of
Claude-facing classifier code. But it is four of the twenty-two rows below, **every way it can break
is loud**, and it runs only at a sign-in. None of the silent failures is in the login.

The table lists every place Drydock depends on Claude Code behaviour, or a claude.ai URL scheme, that
Anthropic does not document. "Today" says what happens if a new version changes it:

- **loud** means a fault the operator sees;
- **silent** means nothing says anything is wrong.

The last column says how likely a change is:

- *text* is UI wording, which changes often (`409` left a refusal between `2.1.246` and `2.1.289`);
- *key* is a name, which changes rarely;
- *behaviour* is a protocol or semantics.

| # | Surface | Where | Today, if it changes | Kind |
|---|---|---|---|---|
| **Login (§7.2)** | | | | |
| 1 | Authorize URL `https://claude.com/cai/oauth/authorize?…`, its 8 parameters | `ClassifyLogin` | `ErrAuthorizeURL`, or no URL before the deadline: **loud** | text |
| 2 | `Paste code here if prompted >`, `Login successful`, `Invalid code` | `ClassifyLogin` | stuck in *starting* until timed out: **loud** | text |
| 3 | Code shape `<code>#<state>` | `ValidateCodeShape` | a good code refused: **loud** | behaviour |
| 4 | `auth login --claudeai` goes straight to the paste prompt, which does not echo | `login/docker.go` | a menu: a timeout (**loud**). An echo: the code lands in a buffer Drydock already zeroes | behaviour |
| **Identity (§7.3)** | | | | |
| 5 | `auth status --json`: `loggedIn`, `email` | `ClassifyIdentity` | `auth.identity_check_failed`: **loud** | key |
| 6 | `.credentials.json`'s place and `claudeAiOauth` token fields | `ClassifyIdentity` | reshaped: the check fails. Moved: reads *absent* and parks every start. **Loud** | key |
| 7 | `refreshTokenExpiresAt` | the countdown | optional by design, so a rename **silently** drops the countdown | key |
| 8 | The blanked tombstone | rule 3 | another shape is an error or *absent*: **loud** | behaviour |
| **Session server (§8)** | | | | |
| 9 | `remote-control --spawn worktree --capacity N --verbose` | `RemoteControlLaunch` | an unknown flag exits at once, crash after crash, until `budget_spent`: **loud** | key |
| 10 | Four refusal phrases | `ClassifyRefusal` | unknown text is a crash: **loud, misdiagnosed**. A reworded registration wait spends the budget | text |
| 11 | Gate prompts `Enable Remote Control?`, `Trust <dir>? [y/N]` | `hangReason` | unrecognised, a hang is `no_environment`, which is the **endless restart** below | text |
| 12 | Gate keys `remoteDialogSeen`, `hasTrustDialogAccepted`; `oauthAccount` | the Feature, the login | renamed with the prompt unchanged: one stop, *degraded* with a named reason whose fix (rebuild) does not help. **Loud**, at every workspace's next start | key |
| 13 | `Environment ID: env_…` and `Capacity: N/M` | *serving* | **endless restart**: see below | text |
| 14 | Session ids in OSC 8 targets `https://claude.ai/code/session_…` | `ClassifyDiscovery` | the card's sessions **silently** go empty | text |
| 15 | The app link `https://claude.ai/code?environment=<id>` | `supervisor.EnvironmentURL` | built by Drydock, so if claude.ai moves it the link **silently** goes wrong | key |
| 16 | SIGTERM deregisters; a SIGKILL holds the folder 1–3 min | stop policy | longer waits, shown as *waiting* | behaviour |
| **Volume and container** | | | | |
| 17 | `.oauth_refresh.lock`: a `mkdir` lock, `stale 60000`, `update 5000` | nothing touches it | two refreshers at once: the credential **blanked fleet-wide**. The outage is loud; its cause is **silent** | behaviour |
| 18 | `.claude.json.lock` | `drydock-claude-config` | the Feature's write races Claude Code's, and a key is lost **silently** (it surfaces later as #12) | key |
| 19 | `CLAUDE_ENV_FILE` runs before every Bash command, as `argv` | the secrets prelude | commands run **without their secrets, silently** | behaviour |
| 20 | `CLAUDE_CONFIG_DIR`, `DISABLE_AUTOUPDATER` | Feature, `claudeimage` | renamed config variable: every login reads absent (**loud**). Renamed updater variable: it updates itself (**silent**) | key |
| 21 | The five variables that disable Remote Control, in env and four settings paths | `drydock-preflight` | a new variable or a new settings path goes unchecked. The server then likely refuses: **loud** | key |
| 22 | `claude --version` format, the downloads manifest, the npm package | Feature, step 7, `claudeimage` | a failed build or step 7: **loud** | key |

**The endless restart (rows 11 and 13), a correction to the first doc.** That doc says that if
discovery moves, sessions and the app link "silently vanish". That holds for #14 and #15. The
environment id and `Capacity` decide whether a server counts as *serving*. One that has not served by
the 90 s gate is SIGTERMed and counted as a crash. The restart budget cannot stop this:

- the budget is 6 crashes in 10 minutes, and each crash here takes at least the 90 s gate;
- so 7 crashes need at least 630 s, longer than the 600 s window, and `budget_spent` is never reached;
- the result is every workspace's **working** server stopped and relaunched about every 2.5 minutes,
  indefinitely, with live sessions interrupted each time.

That budget bug exists at the pinned version too and is fixed separately. Stage 0 below covers what
remains for auto-update.

So the silent set is #7, #14, #15, #17, #18, #19, and #20's updater variable. Of those, only #17
can cost more than a wrong card: a fleet-wide blank.

## The owner's idea: the login in the browser

**Proposal.** Relay `claude auth login --claudeai`'s PTY to the UI. The operator reads the URL, signs
in, and pastes the code into the terminal. Drydock parses none of the login output.

**Success.** It is judged by the identity check Drydock already runs. The classifier takes a digest
of `claudeAiOauth`'s token fields at the start and again after each line. A live verdict with a
different digest is success. This depends only on #5 and #6, not on #7, and the credential's bytes
still reach nothing but the classifier.

**Form: render on the server, send text, accept lines.**

- Drydock emulates a terminal on the PTY at 1,000 columns. Spike 01 measured the URL arriving whole,
  on one rendered row, at that width.
- The UI gets the rendered rows as text over a dedicated `session`-scoped SSE stream, with one narrow
  linkify of `https://` runs and of OSC 8 targets.
- Input is a `POST` of one line, or of one named key from a fixed set (Enter, the arrows, Esc), in
  case a version adds a menu.
- The emulator is either a new Go dependency or a hand-written subset (cursor movement, erase,
  wrap), which is all the login's output needs. That choice is made at build time.

Whether 2.1.289 wraps the URL in an OSC 8 target is **unmeasured**. The linkify makes it clickable
either way, so the operator never selects a 465-character string on a phone.

xterm.js in the browser loses on three counts:

- it needs a websocket the UI mux does not have, and an upgrade is a `GET`, which the gate's `Origin`
  check does not cover;
- it likely needs `style-src` relaxed (not checked);
- it handles input poorly at 360 px.

**What it removes:** rows 1–3 (`ClassifyLogin`, `ValidateCodeShape`, the `login` corpus, and Spike
01's part of every bump), and most of #4. **What it keeps:**

- the argv and `claudeimage`;
- the ephemeral helper on the shared volume;
- one login at a time, the 5-minute deadline, and cancel;
- the identity classifier.

**Against the invariants.** Drydock no longer knows which line is the code, so every posted line is
treated as one:

- it goes in the request body, never the path or query, so it never reaches Caddy's log;
- it is never logged and is zeroed after it is written. `ValidateCodeShape`'s zero-copy property goes
  away with the classifier.

The screen stays in memory, bounded, and is zeroed at the end. A future version that echoes would
put the code in the emulator's cells, and those are zeroed at the end too. The screen is never an
event, so the canary sweep gains no sink.

The stream is a second, transient SSE route that the login manager writes directly, not an event
subscription. The overall design has to say so. Both routes are `session`-scoped, and the `POST`
gets the exact `Origin` check.

**Documented alternatives change nothing.** The docs say a `setup-token` "can't establish Remote
Control sessions", and an API key is not a claude.ai login. A docs check found no documented non-TTY
or device-code login, and `--claudeai` and `--json` are not documented.

**Verdict: build it, for availability, not for the silent risk.** Under auto-update the login is how
the fleet recovers from a blank (#17). A login that a reworded prompt can break leaves every
workspace down until a Drydock release.

## Making the rest loud, or documented

| # | Make it loud | Documented replacement | Left over |
|---|---|---|---|
| 7 | Live tokens without `refreshTokenExpiresAt` say *expiry unknown* | none | none |
| 10 | An exit matching no phrase is its own reason, *unrecognised exit*, with the redacted tail | none | a reworded registration wait still spends the budget |
| 11, 13 | At the gate, look for another sign that the server serves. On a fresh server that is `Capacity` in practice: the hook ping (#14's row) fires only once a session starts. With one, the server is left running as `serving` with a new reason, `output_unreadable`: no app link, a warning on the card, no schema change. Its run keeps reading, so a late announcement still counts. With none, the stop stands, and an unrecognised hang stays a counted crash, retried with backoff until the budget (fixed separately) is spent, so a transient hang still gets its retries | none | the app link, for want of the id |
| 12, 18, 20, 17 (names) | **Binary tripwires**: the Feature's install and `claudeimage` grep the binary for every name Drydock writes or relies on (the bun binary's JS is greppable, Spike 00). A missing name refuses the version | none: no setting pre-accepts the gates | a name kept with a new meaning |
| 14 | `Capacity` used ≥ 1 for a bound with no session id is a fault | a `SessionStart` hook (documented, carries `session_id`) reports ids over the broker socket. The two must agree | none |
| 15 | none possible: nothing in Claude Code emits the link | none | **silent** |
| 19 | A `PostToolUse` hook on Bash pings the broker. Pings with no `GET-SECRETS` beside them mean the prelude stopped: a fault | a `SessionStart` hook writes the constant line into the `CLAUDE_ENV_FILE` Claude Code hands it (documented). That this runs per command is **unmeasured** | none, if both hold |
| 17 (protocol) | Spike 09's `bump` on a fake credential: the lock's name and place | none | a protocol change under the same name, and two versions on one lock (below) |
| 5, 6, 8 | Spike 01's four-state `auth status` matrix, on fake credentials, in the candidate's image | `auth status` is documented; its JSON is not | none |

The Feature installs the hooks as managed settings in the image, not on the shared volume.

**What cannot be made safe:**

1. The refresh lock's protocol between two versions. Its failure is a fleet-wide blank, which happens
   before any check, and recovering needs a sign-in. The checks in stages 2 and 3 narrow this; they
   cannot close it.
2. Behaviour that changes under unchanged names.
3. Integrity. An unpinned version is checked only against Anthropic's manifest, from the same origin,
   and `claudeimage`'s npm install has no hash.

## What "auto-update" should mean

**Not Claude Code's own updater.** `DISABLE_AUTOUPDATER=1` stays. The docs offer `autoUpdatesChannel`
and `minimumVersion`, but the updater runs per container, on its own schedule, and none of Drydock's
checks run first. Where it would even install, given a root-owned binary, is **unmeasured**. Drydock
follows versions itself instead: option C, the version as data on the row. A version lands only at a
start or rebuild the operator asks for.

## A staged path

0. **Loud first, at the pinned version.** About a week. These pay off without any version change:
   - *expiry unknown*;
   - *unrecognised exit*;
   - the gate's second look (#11, #13), which leaves a server that shows `Capacity` running as `serving`/`output_unreadable`;
   - the session and prelude hooks.
1. **The login relay**, replacing the classifier. About a week.
2. **Checks on a candidate**, as `drydock check-claude <version>`. 3–4 days.
   - The binary tripwires.
   - The `auth status` matrix.
   - Spike 09's `bump`.
   - **#209's two-binary lock run**: the current and candidate versions on one fake-credential volume,
     each finding the other's lock. It stays a precondition of any canary.
3. **A canary.**
   - Daily, Drydock reads Anthropic's stable channel and takes a version at least *N* days old that
     stage 2 passes.
   - It offers that version on one workspace the operator starts.
   - **The soak ends on a real refresh, not a duration.** Promotion needs the canary to have
     refreshed the shared credential at least once while an old-version container was running, with
     the identity check live afterwards. Access tokens last about eight hours and Drydock never forces
     a refresh, so the soak runs about a day.
   - It also needs every stage-0 check to stay quiet.
   - A failed check holds the last good version and names the check.
4. **The manual ritual becomes periodic.** The signed-in spikes run when a tripwire trips, on an
   advisory, and otherwise monthly.

**The residual risk:**

- a fleet-wide blank from the lock, at most once per bad version, recovered by one sign-in;
- wrong or unnamed card states for behaviour that moved under unchanged text;
- the app link moving unnoticed;
- manifest-only integrity.

The login already mixes versions on the volume after every Drydock upgrade, so this widens that
exposure; it does not create it.

## Open questions

1. Is a fleet-wide blank, at most once per bad version, an acceptable price for following upstream?
2. Should there be a soak beyond the refresh, of *N* days for Anthropic to pull a bad release, and how
   long?
3. Should a candidate also need option B's CI tier to have passed on it, or are the host's checks
   enough?
4. Is manifest-only integrity acceptable for a version not compiled in?
5. Should the login relay ship first, on its own? It also removes Spike 01 from every manual bump.
6. Is a `PostToolUse` hook, with one broker round-trip per Bash command, acceptable for the prelude
   canary?
