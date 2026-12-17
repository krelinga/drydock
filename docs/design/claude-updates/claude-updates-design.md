# Keeping Claude Code current

**Status: options for the owner to choose from. Nothing here is built.**

## The problem

Drydock pins Claude Code to `2.1.289` (CLAUDE.md, "Pin the Claude Code version"). Moving the pin
takes a Drydock release plus the testing §11.1 ritual: four spike harnesses, a corpus re-record, a
diff and the container tier, most of it signed in on the owner's real account. Upstream ships several
versions a week. On 2026-12-10 npm had 48 releases after `2.1.289` (published 2026-10-03), up to
`2.1.345`. The ritual cannot keep up with that. Skipping it is not an option either: the pin exists
because an unpinned rebuild moved `2.1.246` to `2.1.289` and falsified three recorded findings.

## What a version change can break, and what checking it needs

| Surface Drydock depends on | Measured by | Failure if it moves | What checking it needs |
|---|---|---|---|
| `auth status --json` and the credential file's shape | corpus (`identity`, `credentials`) | the identity classifier refuses (loud) | nothing: a synthetic account |
| `refreshTokenExpiresAt` | corpus (`credentials`) | the field may be absent, so a rename makes the expiry countdown **silently vanish** | nothing; a tripwire |
| The login prompt and authorize URL | corpus (`login`), Spike 01 | the login classifier refuses (loud) | the capture needs nothing; finishing a login needs a human |
| Refusal strings and the two config-gate prompts | corpus (`refusals`, `hangs`), Spike 02 | refusal: a classifier error (loud); a renamed gate key: the server **hangs** at startup | a real login today (`record.sh` copies the operator's credential, because `remote-control` checks eligibility server-side) |
| The per-command prelude (`CLAUDE_ENV_FILE`) | Spike 03 | commands run **without their secrets** | model traffic (`claude -p`): a login or an API key |
| The refresh lock's name and location | Spike 00; Spike 09 `bump` | two containers refresh at once and the credential is **blanked fleet-wide** | nothing for name and location (`bump`, fake credential); a real login for the protocol |
| The `.claude.json` write lock | Spike 09 (a tripwire) | the Feature's `.claude.json` writes **race** silently | nothing; a tripwire |
| Session discovery: OSC 8 targets, `env_` id, `Capacity: N/4` | corpus (`discovery`), Spike 02 | sessions and the app link **silently vanish** from the card | a real Remote Control server |
| The `409` window, the `oauthAccount` requirement, the blanked tombstone | Spikes 00, 02 | a wrong restart policy or identity banner | a real login |

What is truly account-free today is small: the `identity` and `credentials` shapes, the login URL
capture, Spike 09's `bump`, and any binary tripwire. The silent failures are the six in bold. Of
those, only the countdown and the two lock *names* can be checked without a credential.

Two things are **unmeasured** and would change the picture:

- **Do the refusals and the trust prompt come before any server call?** If they do, a fake
  credential reaches them and the gate hang becomes account-free. One short experiment settles it.
- **Mixed versions on the shared credential volume.** Spike 00 measured one version against itself.
  Spike 09's `bump` checks the lock's name and location on one binary. Its waiting was inferred, a
  successful refresh was never shown, and its live step H2 is still owed. Yet mixed versions already
  happen. After a release, running containers keep the old binary until rebuilt. The login handshake
  runs the new version in `claudeimage` and writes the shared credential at once. So two versions
  share one lock from the first sign-in after any upgrade. Nothing runs two binaries against one lock.

## The options

**A. Bump on need, in batches.** A policy: bump for a fix or feature Drydock wants, or a security
advisory, and otherwise about monthly, to the newest version. The ritual stays whole. Cost: lag.

**B. An automated tier without an account** (issue #137, narrowed). A daily workflow detects a new
version, bumps every place it is written, re-records the account-free corpus, runs Spike 09's
`bump`, and opens a draft PR. To #137 it adds **binary tripwires** in Spike 09's style. These cover
the refresh lock's name and its `.owner` record, `.claude.json.lock`, `refreshTokenExpiresAt`,
`remoteDialogSeen`, `hasTrustDialogAccepted`, `oauthAccount`, `CLAUDE_ENV_FILE`,
`already served by a terminal`, and the OSC 8 emitter. A renamed lock, key or variable becomes a
loud failure. A protocol change under the same name, behaviour changed under unchanged text, and
everything the table marks as needing a login all stay unchecked. So B's *green* means "nothing
Drydock names was renamed", not "it works".

**B+. B with a capped API key.** Spike 03 needs model traffic, not a Remote Control login. An
`ANTHROPIC_API_KEY` with a low spend cap is a smaller credential than a login. It cannot reach Remote
Control. It does not rotate, so it can live as a GitHub secret, and it can be revoked in one click.
It turns the prelude, the worst silent failure for secrets, into a daily check. It also may reach
the refusals and the gate prompts, if the experiment above says they need no server call. It is
still a credential the repo holds. CLAUDE.md's "store no credential but the App key" is about
Drydock, but the owner should decide it.

**C. The version becomes data.** When this was written, `classify.ClaudeCodeVersion` was compiled
into the Feature option `server.go` passed, step 7's `claude --version` check, `claudeimage`'s build,
and the corpus. (Since v0.27.0 it is `claudeimage.ClaudeCodeVersion`, step 7 requires no version,
and the pin is only the first boot's fallback.)
The Feature already accepts any exact `X.Y.Z`. For a version other than its `CLAUDE_PIN` it checks
only Anthropic's manifest, without its own pinned SHA-256. C makes the version an operator setting
(`--claude-code-version`, defaulting to the compiled one). It records the installed version on the
workspace row, shows it on the card, and labels any other version *unverified*. A version whose
output needs a parser change still needs a release. Costs:

- A chosen version loses the hash pin. Its bytes are whatever the manifest says at build time, and
  `claudeimage`'s npm install has no hash at all.
- Every change of the setting makes each stopped workspace fail step 7 at its next start until it
  is rebuilt, as a release does today. Step 7 would have to compare against the row's version, or
  the start path would have to offer the rebuild.
- Changing the setting puts a new version on the shared volume. In effect, that is option E.

**D. Signed-in checks in automation, on a disposable account.** Run Spikes 00 and 02 and the
`discovery`, `refusals` and `hangs` recordings nightly against a dedicated Claude account.

- **Not as a GitHub secret.** The refresh token rotates when it is used, and a workflow cannot write
  the new one back, so a stored login dies after its first refresh. Only a local volume works.
- **Not on the production host**, which holds the App key and the secrets master key. Use a separate
  VM.
- **A self-hosted runner on a public repo is the weak point.** A fork's PR can add its own workflow
  targeting the runner. A personal repo cannot restrict a runner to particular workflows. The only
  guard is requiring approval for every outside contributor's workflow run, and GitHub advises
  against self-hosted runners on public repos. A VM that pulls `main` on its own timer, with no
  runner, avoids this.
- The owner signs it in again by hand whenever its login lapses (§15.1) and pays for a second
  subscription. Effort: about a week, plus that chore.

**E. A canary.** One workspace runs the newest version, the rest stay on the last good one, and the
canary is promoted on success. Isolation is not what separates it from C: every workspace shares the
credential volume, so both put two versions on one lock. The difference is what the canary runs. An
unverified version on the shared volume risks a fleet-wide blank. Run the canary only on versions
B's tripwires passed and the two-binary lock check (below) passed, and E becomes "C, one workspace
first", which is cheap. As an independent safety net it is not one.

**F. Let it auto-update, and make Drydock tolerant.** Dropped. Most silent failures above give
nothing for a classifier to refuse, and an update under a running server changes the binary beneath
a live session. Keep the hardening: a discovery stream that yields no `env_` id within a bound should
be a visible fault on the card, and a credential with no `refreshTokenExpiresAt` should say
"expiry unknown", not show nothing.

**G. Shrink the version-sensitive surface.** A Feature-installed `SessionStart`/`SessionEnd` hook
could report session ids over the broker socket. It would carry no environment id, so the OSC 8
scrape stays. Nothing documented replaces the gates, the lock or the login (#137's table). Small.

| | What changes | Checked automatically | Silent-failure risk left | Effort | Owner by hand |
|---|---|---|---|---|---|
| A. Batch on need | policy | nothing new | lag only | none | the full ritual, less often |
| B. No-account tier | daily draft PR | account-free corpus, lock name and location, renames | gate hang, prelude, discovery, lock protocol, mixed versions | 2–3 days | everything signed in |
| B+. Capped API key | one secret | B plus the prelude (and maybe the gates) | discovery, lock protocol, mixed versions | +1 day | rotate the key; set the cap |
| C. Version as data | setting, row column, step 7, card label | as B/B+ | an *unverified* choice; no hash pin | about 2 days | picking a version, rebuilds |
| D. Disposable account | a separate VM | nearly all of §11.1 | runner exposure | about a week | re-login; second subscription |
| E. Canary | C, one workspace first | as C | as C (the volume is shared) | small, after C | promoting |
| F. Auto-update | — | — | most silent failures | — | dropped (keep its hardening) |
| G. Documented hooks | one scrape becomes a hook | unchanged | slightly less | 1–2 days | nothing |

## Recommendation

**Settle the two unmeasured questions first. Then B (with B+ if the owner accepts the key), C, and
F's hardening, under A's policy. D only if the signed-in half becomes the bottleneck.**

- **First, two experiments.** (1) Do refusals and the trust prompt reach a fake credential? (2) A
  two-binary lock run: the old and new versions on one volume, as Spike 09's `bump` with a second
  binary. The second covers the risk every option shares, and it can run without an account for the
  lock's name and location. Its protocol half needs H2's live login.
- **B, plus B+ if accepted,** catches renames daily, and with the key it also catches the prelude.
- **C** stops a rename-clean bump needing a release. Its label must be honest: *rename-checked, not
  spike-checked*. That says nothing about discovery or the lock protocol.
- **A** decides how often the signed-in spikes run: when B trips, on a security advisory, and
  otherwise monthly.
- **F's hardening** makes discovery and the countdown loud. That is the cheapest cover for what B
  cannot see.

## Open questions

1. Is running a rename-checked, not spike-checked version between monthly spike runs acceptable?
2. Is a spend-capped `ANTHROPIC_API_KEY` in GitHub secrets (B+) acceptable?
3. Should C let the operator choose any version, or only versions B has passed? Is losing the
   Feature's hash pin for a chosen version acceptable?
4. Should a version change rebuild every workspace so the fleet converges, given that the login
   handshake already mixes versions?
5. Is a second Claude account on a separate VM (D) worth it, now or ever?
6. #137's draft PR needs the dev App to have `contents: write` and `pull_requests: write` on this
   repo, so that its CI runs. Is that acceptable?
