# Letting Claude Code auto-update

**Status: an exploration for the owner. Nothing here is built.** It reopens option F of
[claude-updates-design.md](claude-updates-design.md) ("let it auto-update", dropped there), starting
from the owner's question: is most of Drydock's parsing in the login, and would a terminal in the
browser remove it?

## The premise, checked

Mostly no. The login is the **largest single scrape**: `classify/login.go` is 343 of the roughly 900
lines of Claude-facing classifier code. But it is one of about twenty dependencies, **every way it can
break is loud**, and it runs only at a sign-in. None of the silent failures is in the login.

The table lists every place Drydock depends on Claude Code behaviour that Anthropic does not
document. "Today" is what Drydock does if a new version changes it. **Loud** means the operator sees
a fault. **Silent** means nothing says anything is wrong. The last column says how likely a change
is: *text* is UI wording, which changes often (`409` was dropped from a refusal between
`2.1.246` and `2.1.289`); *key* is a file key or name, which changes rarely; *behaviour* is a
protocol or semantics.

| # | Surface | Where Drydock depends on it | Today, if it changes | Kind |
|---|---|---|---|---|
| **Login (§7.2)** | | | | |
| 1 | Authorize URL: `https://claude.com/cai/oauth/authorize?…`, its 8 parameters, `redirect_uri` | `ClassifyLogin` | `ErrAuthorizeURL`, or no URL before the deadline: **loud** | text |
| 2 | `Paste code here if prompted >`, `Login successful`, `Invalid code` | `ClassifyLogin` | stuck in *starting* until timed out: **loud** | text |
| 3 | Code shape `<code>#<state>` | `ValidateCodeShape` | a good code refused before the PTY: **loud** | behaviour |
| 4 | `auth login --claudeai` goes straight to the paste flow; the prompt does not echo | `login/docker.go` | a menu: timeout (**loud**); an echo: the code in a buffer Drydock already zeroes | behaviour |
| **Identity (§7.3)** | | | | |
| 5 | `auth status --json`: `loggedIn`, `email` | `ClassifyIdentity` | check fails, `auth.identity_check_failed`: **loud** | key |
| 6 | `$CLAUDE_CONFIG_DIR/.credentials.json`: `claudeAiOauth.{accessToken,refreshToken,expiresAt}` | `ClassifyIdentity`, the login | reshaped: check fails (**loud**). Moved: reads *absent*, parks every start: **loud, wrong sentence** | key |
| 7 | `refreshTokenExpiresAt` | the countdown | optional by design, so a rename **silently** removes the countdown | key |
| 8 | The blanked tombstone (empty tokens, `expiresAt: 0`) | rule 3 | another shape: an error or *absent*. Loud, and the outage is visible anyway | behaviour |
| **Session server (§8)** | | | | |
| 9 | `remote-control --spawn worktree --capacity N --verbose` | `RemoteControlLaunch` | an unknown flag: an exit Drydock cannot classify, crash loop, `budget_spent`: **loud** | key |
| 10 | Four refusal phrases (`already served by a terminal`, …) | `ClassifyRefusal` | unknown text is `RefusalNone`, a crash: **loud, misdiagnosed**. A reworded registration wait spends the restart budget | text |
| 11 | Gate prompts `Enable Remote Control?`, `Trust <dir>? [y/N]` | `hangReason` | still stopped after 90 s as `no_environment`: **loud, unnamed** | text |
| 12 | Gate keys `remoteDialogSeen`, `projects[dir].hasTrustDialogAccepted`; `oauthAccount` | the Feature's `drydock-claude-config`; the login | renamed: the server hangs, and is stopped at 90 s: **loud**, fleet-wide at next start | key |
| 13 | `Environment ID: env_…` header and `Capacity: N/M` | `ClassifyDiscovery` → *serving* | *serving* needs both, so the supervisor **stops a server that is working** at 90 s and crash-loops it: **loud and destructive** | text |
| 14 | Session ids in OSC 8 targets `https://claude.ai/code/session_…` | `ClassifyDiscovery` | the card's sessions **silently** go empty | text |
| 15 | SIGTERM deregisters the folder; a SIGKILL holds it 1–3 min | stop policy | longer waits, shown as *waiting* | behaviour |
| **Shared volume and container** | | | | |
| 16 | `.oauth_refresh.lock`: a `mkdir` lock, `stale 60000`, `update 5000` | nothing (Drydock never touches it) | two refreshers at once, the credential **blanked fleet-wide**. The outage is loud; its cause is **silent** | behaviour |
| 17 | `.claude.json.lock` | `drydock-claude-config` takes it | the Feature's write races Claude Code's, and a key is lost **silently** (it surfaces later as #12 or a `no_organization`) | key |
| 18 | `CLAUDE_ENV_FILE` runs before **every** Bash command, as `argv` | the secrets prelude | commands run **without their secrets, silently** | behaviour |
| 19 | `CLAUDE_CONFIG_DIR`, `DISABLE_AUTOUPDATER` | Feature `containerEnv`, `claudeimage` | a renamed config variable makes every login look absent (**loud**); a renamed updater variable lets it update itself (**silent**) | key |
| 20 | The five variables that disable Remote Control | `drydock-preflight` | a *new* one a repository sets goes unchecked, and the server likely refuses: **loud** | key |
| 21 | `claude --version` prints `X.Y.Z (Claude Code)`; downloads' manifest layout; npm package name | Feature, step 7, `claudeimage` | a failed build or step 7: **loud** | key |

Spikes 06 and 10 measured commands the *operator* runs (`claude --rc`, `--resume --fork-session
--rc`). Drydock runs none of them, so a change there breaks advice in the docs and nothing in Drydock.

**A correction to the first doc.** Its table says that if discovery moves, "sessions and the app link
silently vanish". That is only true of the session ids (#14). The environment id and `Capacity` decide
whether the server counts as *serving* (`supervisor/run.go`, `discover`). So if either one moves, the
change is loud, and worse than silent: every workspace's server is stopped after 90 s and
restarted until its budget runs out.

So the silent set is #7, #14, #16, #17, #18 and #19's updater variable. Of those, only #16 can cost
more than a wrong card: it blanks the credential for the whole fleet.

## The owner's idea: the login in the browser

**Proposal.** Relay `claude auth login --claudeai`'s PTY to the UI. The operator reads the URL, signs
in, and pastes the code into the terminal itself. Drydock parses none of the login output. It finds
out the login worked through the identity check it already runs: `auth status --json` plus the
credential file (#5, #6). It takes a check whose verdict is live and whose `refreshTokenExpiresAt`
has moved since the login began. (That a fresh login moves it is inferred, not measured.)

**Recommended form: render on the server, send text, accept lines.** A VT emulator in Go reads
the PTY at 1,000 columns (Spike 01 measured the URL arriving whole, on one rendered row, at that
width). The UI gets the rendered rows as plain text, and OSC 8 targets as links, over a dedicated
SSE stream. Input goes up as a `POST` of one line, or of one named key from a fixed set (Enter, the
arrows, Esc), in case a later version adds a menu. xterm.js in the browser is the alternative, and it
loses on every count:

- the UI mux has **no websocket** today (only the preview mux upgrades), and a new upgrade route
  would need its own `Origin` check, since the gate's check covers mutating routes and an upgrade is
  a `GET`;
- xterm.js likely needs a CSP relaxation, since it injects `<style>` (not checked) and the CSP is
  `style-src 'self'`;
- it handles input poorly on a 360 px phone;
- it hands escape sequences from a process to the browser.

**What it removes:** #1–#3 completely: `ClassifyLogin`, `ValidateCodeShape`, the `login` corpus, and
Spike 01's part of every bump. Most of #4 goes too: a new menu or echo becomes something the operator
reads. **What it keeps:** the `auth login --claudeai` argv, `claudeimage`, the ephemeral helper on
the shared volume (its label, the sweep, removal on every exit path), one login at a time, the
5-minute deadline on the injected clock, cancel, and the identity classifier as the judge of success.

**Against the invariants:**

- *Redact by default.* The code still passes through Drydock, as a line `POST` instead of a field
  `POST`. The rules are unchanged: never logged, zeroed after use, constant error messages. The
  screen is new state. It stays in memory, bounded, and is zeroed at the end, and it is never
  written to the event log. An `auth.login` event carries the phase and nothing from the screen, so
  the canary sweep needs no new sink. If a future version echoes the code, the code reaches the
  operator's own browser, and nothing else.
- *Only the SSE stream subscribes / one writer of entity state.* The screen is not an event and not
  entity state. It is a second, transient stream that the login manager writes to directly. That
  makes it a new kind of route, and the overall design has to say so.
- *Auth, scope and `Origin`.* Both routes are `session`-scoped, so no API token reaches them. The
  `POST` is mutating, so the exact-match `Origin` check covers it. The stream is a `GET` with no CORS.
- *No framing:* the rendering is in-page, so the framing rule is unaffected.
- *The volume:* nothing changes. The helper writes the shared credential at its own version, which is
  the mixed-version exposure described below.

**Documented alternatives change nothing.** The docs say a `setup-token` (`CLAUDE_CODE_OAUTH_TOKEN`)
"can't establish Remote Control sessions", and an API key is not a claude.ai login. A docs check found
no documented non-TTY or device-code login, and no documented `--claudeai` or `--json`. `auth status`
is documented; its JSON is not.

**Verdict: build it, but for availability, not for the silent risk.** Under auto-update the login is
how the fleet recovers from a blanked credential (#16). A login that a reworded prompt can break leaves
every workspace down until Drydock ships a release. With the relay, a changed login screen is
something the operator reads.

## Making the rest loud, or documented

| # | Make it loud | Documented replacement | Left over |
|---|---|---|---|
| 7 | Live tokens without `refreshTokenExpiresAt` say *expiry unknown* on the banner, not nothing | none | none |
| 10, 11 | An exit matching no phrase becomes its own reason, *unrecognised exit*, with the redacted tail, instead of a generic crash | none | a reworded registration wait still spends the budget |
| 12, 17, 19, 16 (names) | **Binary tripwires**: the Feature's install and `claudeimage` grep the downloaded binary for every name Drydock writes or relies on. The binary is a bun executable whose JS is greppable (Spike 00). A missing name refuses the version | none for the gates: the docs offer no pre-accept setting | a key kept but given a new meaning |
| 13 | Before stopping a server at 90 s as hung, look for another sign that it serves: the hook's session ping (row 14), or `Capacity` when only the header moved. With one, the fault is *output unreadable* and the server is left running; with none, the stop stands | none | the environment id, and so the card's app link |
| 14 | **Cross-check**: `Capacity` used ≥ 1 for a bound with no session id seen is a fault on the card | a `SessionStart` hook (documented, carries `session_id`) reports ids over the broker socket. Two sources must agree | the environment id has no documented source |
| 18 | **Prelude canary**: a `PostToolUse` hook on Bash pings the broker. Pings with no `GET-SECRETS` beside them mean the prelude stopped running, which is a fault | a `SessionStart` hook writing the one constant line to the `CLAUDE_ENV_FILE` Claude Code hands it. The docs describe that file; Drydock setting the variable itself is not documented. That it runs per command when written this way is **unmeasured** | none, if both hold |
| 16 (protocol) | Spike 09's `bump` mode, run against the candidate binary on a fake credential, shows the lock's name and location are honoured | none | **a protocol change under the same name, and two versions on one lock**: unmeasured, and not checkable without a live refresh (Spike 09 H2) |
| 5, 6, 8 | Run Spike 01's four-state `auth status` matrix (fake credentials, no account) in the candidate's `claudeimage` and require the classifier's verdicts | `auth status` is documented, its JSON is not | none |

Hooks would be installed by the Feature, as managed settings inside the container image (documented),
not in the shared volume. That also keeps them out of the shared-volume reach Spike 08 found.

**What cannot be made safe.** (1) The refresh lock's *protocol*, and two versions sharing it: the
failure is a fleet-wide blank, it happens before anything can check, and recovering from it needs a
human sign-in. (2) Behaviour that changes under unchanged names, which no grep sees. For the
prelude, the gates and discovery, the runtime checks above catch the effect. For the lock nothing
does. (3) Integrity. A version Drydock has not pinned is checked only against Anthropic's own
manifest, from the same origin (option C's cost), and `claudeimage`'s npm install has no hash.

## What "auto-update" should mean

**Not Claude Code's own updater.** `DISABLE_AUTOUPDATER=1` stays. The docs offer `autoUpdatesChannel`
and `minimumVersion`, but the updater acts inside each container on its own schedule. Then the
fleet's versions are unknown. A new binary takes effect under a server at whatever restart comes next.
And Drydock's checks never run. Where it would install, given a root-owned binary and a non-root
user, is **unmeasured**. Instead, **Drydock follows versions itself**: option C (the version as data
on the workspace row), fed by a candidate Drydock picks. Updates land only at a start or rebuild the
operator asks for, because nothing stops a workspace automatically.

## A staged path

0. **Loud first, with no version change.** The `refreshTokenExpiresAt` banner, *unrecognised exit*,
   the discovery cross-check, the 90 s stop made safe (#13), and the hook-based session and prelude
   canaries. These pay off at the pinned version too. About a week.
1. **The login relay**, replacing the classifier. About a week, mostly the emulator and the UI.
2. **Tripwires in the build.** The binary greps in the Feature and `claudeimage`, and the `auth
   status` matrix and Spike 09's `bump` as a `drydock check-claude <version>` command. 2–3 days.
3. **Option C** with a candidate. Daily, Drydock reads Anthropic's stable channel and takes a version
   at least *N* days old. It runs stage 2's checks, then offers it on one **canary** workspace the
   operator starts. The canary is promoted after it has served for a bound with every stage-0 check
   quiet. Each later start or rebuild then gets it. A failed check holds the last good version and
   says which check failed.
4. **The manual ritual becomes periodic.** The signed-in spikes run when a tripwire trips, on a
   security advisory, and otherwise monthly, because nothing above covers #16's protocol or #15's
   timing.

**The residual risk the owner would accept:** a fleet-wide blank from a lock-protocol change or a
mixed-version refresh, which costs one sign-in and is not prevented. Wrong or unnamed card states
for a version whose behaviour moved under unchanged text. And manifest-only integrity for every
version but the one compiled in. The login already mixes versions on the volume after every
Drydock upgrade, so stage 3 widens that exposure; it does not create it.

## Open questions

1. Is a fleet-wide blank, at most one per bad version and recovered by one sign-in, an acceptable
   price for following upstream?
2. Is the soak (*N* days) wanted, and how long? It trades lag for letting Anthropic pull a bad
   release first.
3. Should a candidate also need option B's CI tier to have passed on it, which ties the host to a
   list this repo publishes? Or are the host's own checks enough?
4. Is manifest-only integrity acceptable for a version not compiled in?
5. Should the login relay ship on its own, before any of the rest? It also removes Spike 01 from
   every manual bump.
6. Is a `PostToolUse` hook on every Bash command, one broker round-trip each, an acceptable cost for
   the prelude canary?
