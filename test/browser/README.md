# test/browser — the browser tier

Testing §10, §10.4. Playwright's Chromium against the real `drydock serve` and real Caddy on the
shipped Caddyfile. Run by `run.sh`, which resolves `@playwright/test` from `web/node_modules` via
`NODE_PATH` and type-checks first (it needs `web/`'s `npm ci`). Mutation-checked.

## The stack

Caddy, the CA, the tap and the process helpers are `test/harness/`'s, shared with the VS Code
extension's client tier; `harness.ts` is this tier's stack around them.

- `drydock serve` runs `--claude-mode per-workspace`, the only mode the UI knows, with a
  **stand-in `docker`** on its PATH, so it can never reach the host's Docker. That stand-in answers
  boot's questions (the shared volume and the image, which the identity watch still reads until
  the server drops it, its credential always absent) and a preview's container. A **stand-in
  `devcontainer`** beside it answers only a workspace's *Sign in* (a terminal that stays open until
  Drydock kills it or `/exit` is typed, with echo off as Claude Code's login prompt has it, logging
  each typed line's SHA-256 and never the line: `Stack.typedHashes()`), the `tmux kill-session` an
  End runs, the sign-in check (`claude auth status`, signed in once a spec says so:
  `Stack.wsLoggedIn`) and the session's start (held while a spec says so, `Stack.holdSessionStart`,
  then refused), logging each (`Stack.devcontainerLog()`); every other exec is refused, as the real
  CLI would be with no container.
- A throwaway CA is trusted through NSS in a per-run `HOME` — **never `ignoreHTTPSErrors`**. It
  does not break cookie semantics (Spike 04), but it, and `--ignore-certificate-errors-spki-list`,
  stop the tier noticing a *misissued* certificate; only real NSS trust refuses a cert served for
  the wrong host.
- A tap between Caddy and each socket records what arrived, so "no cookie" is asserted at the
  server. The tap relays upgrades.

## What it covers

The `__Host-` cookie and its illegal variants, the `SameSite=Lax` split, the `Origin` belt,
cross-origin reads, framing both ways, the CSP as served, SSE through Caddy's `encode`, the
browser's own `Last-Event-ID` replay, sign-in with `return`, the mid-session `401`, a wrong-host
certificate refused, Settings' API tokens (`tokens.spec.ts`: a token minted on the page reads
`GET /api/meta` as a bearer with no cookie at the server, and is `401` once revoked there; then the token is in no file under the root — Caddy's log and
`drydock.log`, Drydock's stderr, included — with a canary planted in each log found by the same
search), and the preview handshake (`preview.spec.ts`: a signed-in click to a preview
host lands, after three redirects observed at both taps, on the hardcoded upstream with only the
host-only preview cookie in the jar there and the token in no file under the root; not signed in,
sign-in and back; *Sign out everywhere* bounces the next preview request; forged cookies and
tokens change nothing; an unknown slug is denied).

A workspace's Claude Code card (`claudemode.spec.ts`): a running workspace is seeded with each Claude state in turn and read at 360
px: Sign in while signed out, no fleet banner and Settings' per-workspace note; a running session's
presses, version and attach line, with a secret written after its start marking *Restart to apply
secret changes* from the stream alone; *New session* settling on its job with the card saying why
the stand-in's start failed; a parked session's sentence; a *Sign in* that ends signed in (the
`/exit` button, the stand-in's check saying signed in) starting the session with no press — the
card *Starting the session…* with no *New session*, through a reload too, then New session's own
failure sentence and the activity's *did not start after Sign in* (decision 19); *Sign in*'s web
terminal through a reload (§10.2 item 12) under the UI's CSP with every violation counted (an
inline style the control), the typed line in a request body at the `type=line` path with the UI's
Origin, reaching the PTY (its hash in the stand-in's log, the control) and in no file under the
root, request path, URL, page, field or storage; and the owner's two-device case, in two
signed-in contexts: a *Sign in* left open on one, refused on the other with **End it and sign in
here** in place of any pointer at Settings, which ends the first device's terminal (its tmux
session killed, as the copy says) and opens one on the second. The seeded rows are deleted after
the file with Drydock stopped (`withDrydockStopped`, which starts it again whatever happened).

The update notice (`update.spec.ts`, frontend §4.3a): a page loaded from a binary stamped
`v0.0.1` (`Stack.buildRelease`, `-X main.version=` as `deploy/package.sh` stamps one) asks
`GET /api/meta` again when Drydock restarts onto the same release and says nothing; restarted
onto `v0.0.2`, it shows *Drydock was updated — reload* at 360 px without reloading itself, and
**Reload** loads a new document from the new binary, which says nothing. The tier's own binary is
put back after.

A spec that only needs a document on a preview origin loads `PREVIEW_PAGE` (`/.drydock/denied`),
since a preview root starts the handshake.

`preview.spec.ts` runs a **real Vite** (web/'s own) on this host as the previewed app: the
stand-in `docker` reports it as the seeded workspace's container, on a bridge, at this host's
non-loopback address (`previewContainer()`). A release refuses any address the host holds, so the
tier builds `drydock` with **`-tags browsertier`** (`internal/server/localaddrs_browsertier.go`: no
local addresses listed, nothing else changed, a startup line saying so; `deploy/package.sh` passes
no tags). HMR is thus tested through Caddy, the tap and the proxy. So is port forwarding §13 step
4's done-when: the ports panel enables a seeded port, its link opens the app in a new tab, and
*Turn off preview* closes its HMR socket at once; the next load ends on the host's own denied page
with `Clear-Site-Data`, and what the app put in `localStorage` is gone.

## Not Chromium-only

`engines.spec.ts` also runs in Playwright's Firefox and WebKit (the `firefox` and `webkit`
projects), driving the real sign-in form and Settings' sign-out and asserting the `Origin` the
server received — a client once sent `Origin: null` from Safari and Firefox, which Chromium never
shows. Those two engines cannot trust the tier's CA, so they run against a **loopback front**
(`Stack.front()`: the real `drydock serve` over plain HTTP on 127.0.0.1) that maps only its own
exact origin to the UI origin and passes `null` through, which the spec's controls prove from Node.
Firefox and WebKit do not run the preview handshake: it needs two real hostnames under trusted
TLS.

## Fixtures

The `signIn` fixture is a bare `fetch` (mode `cors`, so it sends the right Origin whatever the
client does) and is for tests where how the sign-in was made is not the subject. It asks once more
only when the tap shows the first request never reached the server: Chromium aborts in-flight
requests with `ERR_NETWORK_CHANGED` when Docker adds or removes a veth beside the tier (testing
§10.4).

## CI

CI's `browser` job runs this inside Playwright's own image as a non-root user — see `CLAUDE.md`'s
CI section.
