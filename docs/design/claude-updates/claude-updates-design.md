# Keeping Claude Code current

**Status: options for the owner to choose from. Nothing here is built.**

## The problem

Drydock pins Claude Code to `2.1.289` (CLAUDE.md, "Pin the Claude Code version"), and moving the pin
takes a Drydock release and the testing §11.1 ritual: four spike harnesses, two of them signed in on
the owner's real account, a corpus re-record, a diff, the container tier. Upstream ships several
versions a week: on 2026-12-10 npm had 48 releases after `2.1.289` (published 2026-10-03), up to
`2.1.345`. A ritual that costs the owner about half an hour of signed-in work, and a release, cannot
keep up with that. Skipping it is not an option either: the pin exists because an unpinned rebuild
moved `2.1.246` to `2.1.289` and falsified three recorded findings.

## What a version change can break, and how

The checks are not all equally expensive. What each one guards, and whether it needs an account:

| Surface Drydock depends on | Where it is measured | Failure if it moves | Needs a signed-in account? |
|---|---|---|---|
| Refusal strings, the two config-gate prompts | corpus (`record.sh refusals hangs`), Spike 02 | refusal: a classifier error (loud). A renamed gate key: the server **hangs** at startup | no |
| `auth status --json` and the credential file's shape | corpus (`identity`, `credentials`), Spike 01 | the identity classifier refuses (loud) | no |
| The login prompt and authorize URL | corpus (`login`), Spike 01 | the login classifier refuses (loud) | URL capture no; completing a login needs a human in a browser |
| The per-command prelude (`CLAUDE_ENV_FILE`) | Spike 03 | commands run **without their secrets**, or the prelude's text lands in every tool result | no |
| The cross-container refresh lock | Spike 00 | two containers refresh at once and the credential is **blanked fleet-wide** | today yes; Spike 09's `bump` mode measures a lock's location with a fake credential and a blackholed host |
| Session discovery: OSC 8 targets, `env_` id, `Capacity: N/4` | corpus (`discovery`), Spike 02 | sessions and the app link **silently vanish** from the card | yes (a real Remote Control server) |
| The `409` window, `oauthAccount` requirement, the blanked tombstone | Spikes 00, 02 | a restart policy or identity banner that is wrong | yes |

Two things follow. Most of the surface can be checked with no account, and much of what is checked
signed in today is a classifier that would refuse loudly anyway. The silent failures are four: the
refresh lock, the prelude, the gate hang, and discovery. Only discovery, and the restart and
identity behaviours, are irreducibly signed in.

One finding the options below depend on: **mixed versions on the shared credential volume are
unmeasured.** Even today, a new Drydock release leaves running containers on the old Claude Code
until each is rebuilt, so two versions share one refresh lock. Spike 00 measured one version against
itself. Any option that puts two versions on the volume at once (all of them, in practice) leans on
the lock's name and protocol staying the same across versions, which a tripwire can check.

## The options

**A. Bump on need, in batches.** A policy, not a mechanism: bump only for a fix or feature Drydock
wants, or a security advisory, and otherwise at most monthly, always to the newest version. The
ritual stays whole. Cost: lag, and a security fix still waits on a full ritual.

**B. An automated credential-free tier** (issue #137, extended). A daily workflow detects a new
version, bumps every place it is written, re-records the account-free corpus, runs Spike 03 and the
suite, and opens a draft PR. Two additions to #137: **binary tripwires** in the style of Spike 09
(the refresh lock's name and its `.owner` record, `remoteDialogSeen`, `hasTrustDialogAccepted`,
`oauthAccount`, `already served by a terminal`, the OSC 8 emitter), and a **lock check with a fake
credential** borrowed from Spike 09's `bump` mode, which turns Spike 00's location half into an
account-free check. The PR then carries a verdict: *green* (corpus byte-identical, tripwires
unchanged, suite passes) or *needs a look* (and which surface moved). It keeps every check that does
not need an account; it still cannot see behaviour that changed under unchanged text.

**C. The version becomes data.** Today `classify.ClaudeCodeVersion` is compiled into four places: the
Feature option `server.go` passes, step 7's `claude --version` check, `claudeimage`'s build, and the
corpus the classifiers are tested on. The Feature already installs an unpinned version against
Anthropic's manifest, so only Drydock's side is fixed. C makes the version an operator setting
(`--claude-code-version`, defaulting to the compiled one), records the installed version on the
workspace row, shows it on the card, and labels anything other than the compiled version
*unverified*. A version whose output needs a parser change still needs a release; one B calls green
does not. Risk: an operator choosing an unverified version owns the result. That is acceptable for
one operator, and the card says so.

**D. Signed-in checks in automation, on a disposable account.** Run Spikes 00 and 02 and the
`discovery` recording nightly against a dedicated Claude account. **Not as a GitHub secret**: the repo
is public, and a long-lived Claude login in Actions is a credential Drydock's design says it does not
hold. If at all, on a self-hosted runner on the owner's server, triggered only by `schedule` and
`workflow_dispatch` (never `pull_request`, since a fork's code would run beside the credential), with
the credential on a local volume as production's is. The owner still signs it in by hand when its
login lapses (no headless login exists; whether that is every thirty days is §15.1's open question),
and pays for a second subscription. Effort: about a week, plus that standing chore.

**E. A canary workspace.** One workspace runs the newest version and the rest the last good one,
promoted on success. Dropped as stated: every workspace shares the credential volume, so a canary is
not isolated. A bad refresh lock in the canary blanks the whole fleet, which is the worst failure
Drydock has. A canary on its own account and volume is option D on production hardware.

**F. Let it auto-update, and make Drydock tolerant.** Dropped. Three of the four silent failures
above (lock, prelude, discovery) produce no output for a classifier to refuse, and an update under a
running server changes the binary beneath a live session. The idea worth keeping is the hardening:
a discovery stream that yields no `env_` id within a bound should be a visible fault on the card,
not an empty session count. That is worth doing whichever option is chosen.

**G. Shrink the version-sensitive surface.** Use documented interfaces where they exist. A
Feature-installed `SessionStart`/`SessionEnd` hook would report session ids over the broker socket,
replacing one scrape, but hooks carry no environment id, so the OSC 8 scrape stays for that. Nothing
documented replaces the gates, the lock, or the login (#137's table). A small, worthwhile cut that
does not change the ritual's size.

| | What changes | Validation kept | Silent-failure risk | Effort | Owner by hand |
|---|---|---|---|---|---|
| A. Batch on need | policy only | all of §11.1 | none added | none | the full ritual, less often |
| B. Credential-free tier | daily draft PR with a verdict | everything account-free, plus tripwires and a fake-credential lock check | behaviour changed under unchanged text | 2–3 days | signed-in spikes when B says *needs a look*, or on A's schedule |
| C. Version as data | a setting, a row column, step 7, `claudeimage`, a card label | as B, if paired | an operator choosing *unverified* | about 2 days | picking a version |
| D. Disposable account | a self-hosted nightly | all of §11.1 but Spike 01's human half | a credential on the dev server for a second account | about a week | re-login when it lapses; a second subscription |
| E. Canary | — | — | fleet-wide blank on the shared volume | — | dropped |
| F. Auto-update | — | — | lock, prelude, discovery | — | dropped (keep its hardening) |
| G. Documented interfaces | one scrape becomes a hook | unchanged | slightly less | 1–2 days | nothing |

## Recommendation

**B, then C, under A's policy; F's hardening; G when convenient; D only if the signed-in half turns
out to be the bottleneck.**

- B makes the common case, a version where nothing Drydock reads has changed, a green draft PR
  nobody has to assemble. It is #137 with two additions, and the fake-credential lock check closes
  the most dangerous silent failure without an account.
- C stops a green bump needing a Drydock release: the owner sets the version and rebuilds. The
  compiled default moves at the next release that happens anyway.
- A sets how often the signed-in spikes run: when B says a surface moved, when a security advisory
  forces a bump, and otherwise about monthly. Between those, versions B called green run marked
  *corpus-checked, not spike-checked*. The owner decides whether that label is acceptable (below).
- F's hardening makes the one signed-in silent failure left, discovery, a loud one.

## Open questions

1. Is running a *corpus-checked* version between monthly spike runs acceptable, or must every
   version the fleet runs have passed the signed-in spikes?
2. Should the spike cadence be monthly, or tied to something else (a minor-version change, a
   tripwire, a security advisory only)?
3. Is a second Claude account for option D worth its cost and its monthly re-login, now or ever?
4. Should C let the operator choose any version, or only versions in a list B has passed?
5. Mixed versions on the shared volume: should a version change prompt rebuilding every workspace,
   so the fleet converges, or is a tripwire on the lock's name enough?
6. #137's draft PR needs the dev App to have `contents: write` and `pull_requests: write` on this
   repo, so its CI runs. Is that grant acceptable?
