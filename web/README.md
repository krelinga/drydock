# web/ — the Drydock UI

The Vue 3 + TypeScript + Vite app, embedded in the binary from `internal/web/dist`. The design is
`docs/design/frontend/frontend-design.md`; the clickable prototype is
`docs/design/frontend/prototype/prototype.html`.

```sh
npm ci && npm run check     # types, tests, dist is current, size budget
npm run dev:mock            # the app against mocks/backend.ts
```

## Build output

`internal/web/dist` is **committed build output** — the Go build needs no Node, and
`npm run check:dist` fails when it is stale. Never hand-edit `dist`; rebuild it.

## Core: `src/core`, shared with the VS Code extension

`src/core/` is the DOM-free half of the app (vscode-extension §5.2): the extension bundles it by
path, so it runs *the* reducer, not a similar one. It holds `types.ts` (the wire), `reducer.ts`
and `resources.ts`, `settle.ts` (each action's `OVER` predicate and its `settles*`, re-exported by
the stores so no call site names it), `marks.ts` (the in-flight marks, on an injected `Clock`),
`errors.ts` (`ApiError`, re-exported by `api/client.ts`), `messages.ts` (sentence per error code),
and `lib/` — `workspaceCard`, `claudeCard`, `capacity`, `identity`, `portDiagnosis`, `time`, `approval` (what a
host-access request says, rendered by the web card and the extension's review document alike)
and `text` (`escapeFormat`: control, separator and Unicode format characters in
repository-written text shown as `\uXXXX`, so none can forge a line or reorder what is read),
and `release` (`isRelease`, exactly `vX.Y.Z`, and `compareReleases`: the extension's version
notice and `.vsix` URL take a release by it, and the update notice below too).

**Nothing in core may reach the browser, Node or a package.** `core/tsconfig.json` compiles it
with `lib: ["ES2023"]`, `types: []` and `noResolve` (so `window`, `setTimeout` and `import 'vue'`
are errors), and `npm run typecheck` runs it; `core/boundary.spec.ts` fails by file on any import
that is not a relative path inside core, and on any triple-slash directive (`/// <reference lib="dom" />`
would put the DOM back past the compiler's rule, which cannot see it). Specs are exempt from both
(they read Go source).
What needs the browser — `api/client.ts`'s same-origin `fetch`, the `EventSource`, `lib/refetch.ts`
— stays outside.

## State: `src/core` and `src/stores`

- `core/reducer.ts` is the one pure writer of entity state. It applies events, `resync`, and three
  snapshots — `GET /api/repos`, `GET /api/workspaces`, `GET /api/workspaces/:id` — each tagged with
  the stream position it was requested at. Each field carries the id of the event that last wrote
  it, so a replay changes nothing and a late event is a no-op.
- **Only the workspace list may drop a workspace**: the catalog joins just each repo's newest, so
  its silence proves nothing. A detail `404` for a workspace the entities hold asks the list, which
  drops it.
- Each workspace has a step timeline versioned per step, and a feed of its last 50 events merged
  by id — every event naming it but port discovery's (`data.source: "discovery"`, `inFeed`), which
  are the ports panel's and would crowd its history out (port forwarding §13 step 6; the server's
  `GET /api/workspaces/:id` leaves them out alike).
- `stores/workspaces.ts` holds the fetches and the mutations. A clone is settled by the create's
  `workspace.state` carrying its `repository_id`, because the only workspace id before that is in
  the `202` body, which is never read.
- `stores/stream.ts` owns the `EventSource` and the refetch hooks, holds the in-flight set (its
  rules are `core/marks.ts`'s), and handles
  reconnects: a quiet marker after 5 s, and on `CLOSED` a session probe, then sign-out or a hard
  retry that resumes with `?last_event_id=`. The first `open` refetches when a snapshot was
  requested before it (the server subscribes before answering). Specs drive
  `test/fakeEventSource.ts`, because jsdom has no `EventSource`.
- **The update notice** (frontend §4.3a): every stream `open` asks `GET /api/meta` for the
  server's release (`stores/release.ts`); the page's own is the `<meta name="drydock-version">`
  the server filled when it served the HTML (`internal/web`'s `VersionSlot`; `web/index.html`
  ships it empty). `components/UpdateNotice.vue` says *Drydock was updated — reload* with a
  **Reload** (`navigation.reload`) only when both are releases and differ
  (`core/lib/release.ts`), so `dev`, the mock and `npm run dev` say nothing; it never reloads
  by itself. The mock's `version` (default `dev`) plays the server's.
- The stream store keys its runtime by `toRaw(store)`: Pinia's devtools call actions through a
  fresh `Proxy`, and keying by `this` left every button spinning under `npm run dev:mock`.

### In-flight marks

**An in-flight mark ends two ways, by one predicate.** Each action's end is `OVER.*` over an
`Outcome` (gone, state, stuck delete, failed stop), asked of each event (`settles*` in
`core/settle.ts`) and, after every snapshot (`stream.snapshot`), of the entities — but only
for a mark whose request was accepted (its `2xx`) before that snapshot was requested
(`snapshotTag`), since only such a body can tell *not begun* from *over*. That is what ends a mark
whose settling event fell in a `resync` gap; a snapshot showing the action under way keeps it.
Never clear a mark on the `202` or on the state move written before the action's end. A start
settles when the workspace leaves its build, as a rebuild does, and a failed stop on its
annotation. Settings' *Check now* settles on `settlesCheck` (`core/settle.ts`):
`auth.identity`, `auth.identity_check_failed` or `auth.identity_checked` — the last is the healthy
press's only answer.

**A workspace job's end settles its press, whatever path it took.** The server ends every
workspace job — create, start, rebuild, approve, stop, delete, supervisor — with one
`workspace.job` `{kind, outcome}` after its other events, and `mutate` adds one clause to each job
action's predicate: `settlesJob(id, kind, since)`, a `workspace.job` of that kind for that
workspace newer than the mark. It changes no entity (the reducer only feeds it), so the `OVER`
predicates still decide the card and still back the snapshot path. Clone (no workspace id) and
decline (no job) keep their own rule; *Check now* and the catalog refresh are not workspace jobs.

### Resources

`core/resources.ts` and `lib/resources.ts` drive the card's *"mem 1.2 GB · disk 3.4 GB"*
(`components/ResourceLine.vue`) and the disk banner (`components/DiskBanner.vue`). The reducer's
seventh input is the stream's named `resources` frame; resources live beside the workspaces
(`entities.resources`, `entities.hostDisk`) and are versioned by the server's round time, not an
event id. Unknown is *"—"*, never 0; stale says so; memory only for `running`.

## Views, components, lib

- Home (`Running` + the catalog with a Clone or Start per row) and `/ws/:id` (state, the
  eight-step timeline, the feed as text, Start). Sign-in *loads* a `return` the server answers
  (`isServerPath`: `/preview/authorize`, the preview handshake) through `navigation.assign` rather
  than routing to it, which would render the not-found view.
- `components/ActionButton.vue` is frontend §4.2 for **every** mutating button: in flight until the
  settling event, *"no response yet"* after 10 s and never a failure, refusals by code,
  `in_progress` a note. A workspace's card action (Start, Stop, Rebuild, *Delete again*) is
  `components/WorkspaceAction.vue`, chosen by `core/lib/workspaceCard.ts`.
- `core/lib/workspaceCard.ts` is §6.1's table as a pure function of both halves: `supervisorHalf()`
  reads the reducer's supervisor entity (`supervisor.state` events, the views' `supervisor`), never
  `workspace.state`, and `cardStatus(w, fleet, perWorkspace)` takes the fleet login (`stream.entities.identity`)
  for §6.6's override: a signed-out fleet leaves the card *Running* with no session action, and
  *"Waiting on Claude sign-in."* is `WorkspaceIdentityNote`'s alone, never also the card's line. A
  view with no `supervisor` field (a server older than Phase 5) keeps the workspace half. The
  environment link is built from an `env_…` id, never taken from the wire.
- Delete's confirm compares the typed name exactly and sends it as typed; a stuck delete's resume
  asks for nothing. `workspace.action` events are reduced into `Workspace.action`, and `liveAction`
  says whether a stop or delete is still running; a failed stop and a stuck delete are ended by the
  server's annotation, and `stopFailed`/`deleteStuck` read them — from the list alone too, via
  `lastAction`.
- The occupied count is **counted, not stored** (`core/lib/capacity.ts`, against the cap
  `GET /api/workspaces` carries), and `capacity.spec.ts` reads `Occupying` out of
  `internal/workspace/state.go` so the client's rule cannot drift. At the cap an action that would
  take a slot is replaced by `MakeRoom`, never disabled, and Running sorts stoppable cards first.
- A stopped workspace waiting on a host-access request (design §6) shows
  `components/HostAccessApproval.vue` where its action would be — rendered from
  `core/lib/approval.ts`: the added, changed and removed settings as escaped JSON text, the warning (root on the host when `privileged` is asked), *Approve and
  continue* (sends the request's own hash) and *Cancel* — on the card, the catalog row and the
  detail view alike; the request is the reducer's `approval`, written only by `workspace.state`
  events and the views.
- Enter in the delete sheet's name field calls the *Delete workspace* `ActionButton`'s own click (`trigger`), so it shares its guards and in-flight key; IME commits are ignored.
- *Open in VS Code* is `components/OpenInVSCode.vue`, a secondary `.btn` link (`<a href>`) under the primary action on the running card and
  the workspace page. Its state is the views' `vscode` field (`{configured, url}`, read from
  Docker by the server as it serves the view; no event carries it), reduced into
  `Workspace.vscode`/`vscodeAt`. The URL is kept only when it matches the shape internal/vscode
  builds (`vscodeURL`: `vscode://vscode-remote/attached-container+<hex>@ssh-remote+<host>/<path>`,
  no query), and the anchor's `href` is it plus `?windowId=_blank`, which VS Code reads as *open a
  new window* (the server never sends that: the extension reads the same `url` and refuses a query),
  and `vscodeLink` shows it only while running and only from a view no older than the latest
  state or container change — a rebuild renames the container. So both views refetch on a
  `workspace.state` to `running` (`becameRunning`). With no `--vscode-ssh-host`
  (`configured: false`) the workspace page of a running workspace says how to turn it on; the
  card says nothing (one setting, one message) and nothing is ever shown disabled. A view
  without the field says nothing. The mock's `vscodeHost` plays it (`dev:mock` sets one; specs
  default to a server that says nothing).
- `components/SignInTerminal.vue` is *Sign in* (frontend §6.2a) in Settings' Claude section: it
  opens the web terminal, or offers View and End on this device's open one and End on another's
  (`stores/terminals.ts`, `GET /api/terminals` refetched on `terminal.*`); on Settings the fleet
  banner drops its link, so its button is the one *Sign in to Claude*. `views/TerminalView.vue`
  (`/terminal/:id`, lazy) draws the server's frames (`lib/terminal.ts`: the SSE reader, the
  http(s)-only link rule, the fit), sends a line or text as a raw body and a key by name, and
  re-attaches when its stream drops (a new id starts clean; one that ended while the stream was
  down shows its `terminal.ended`, kept off the event stream, or says it ended unseen). Frames
  are never entities. The code-paste handshake it replaced is gone, reducer field and all (S7).
- **The per-workspace mode** (per-workspace-claude design). The server answers `GET
  /api/auth/claude` `409 claude_per_workspace`, which `stores/identity.ts` records as
  `perWorkspace` (configuration, not entity state): no fleet banner, and Settings' Claude section
  says each workspace signs in on its own card. A workspace's `claude` (its `ClaudeView`) is an
  entity field written by views and `workspace.claude` (the whole view each time, newest wins);
  *Restart to apply secret changes* is the server's `secrets_changed` or, live, a `secret.*` event
  newer than the session's start (`reducer.secretsChanged`, the server's rule). `lib/claudeCard.ts`
  maps it to a line and the presses that can work, which `components/ClaudeSection.vue` renders
  (compact on the running card, whole on the workspace's page, the `tmux attach -t drydock` line
  included); `cardStatus(w, fleet, perWorkspace)` then never offers the shared mode's session
  server. New, End and Restart session settle on their `workspace.job` (`session_new`,
  `session_end`, `session_restart`). A *Sign in* that ends signed in starts the session with no
  press (decision 19): no in-flight mark exists for it, so nothing spins, and the card's
  *Starting the session…* is the server's `session_starting` (in the view and on the announcing
  `workspace.claude`, gone with the start's settling write); its `workspace.job` carries `source:
  "after_sign_in"` and settles no mark of this device's. *Check now* on its `workspace.claude` or
  `workspace.claude_checked`, never a periodic one. Sign in and View session open the workspace's
  own terminal (`POST /api/terminals` with `workspace_id`), whose page leads back to the workspace.
  An open refused because another device holds that terminal (`in_progress`, the list saying it is
  not `mine`) offers, right there, **End it and sign in here** (or **End it and view here**): it
  Ends the other device's terminal under `endTerminalKey`, and opens this device's only once that
  mark has ended on the terminal's `terminal.ended`, never on the `202` — or, when that event fell in
  a gap or Drydock restarted after accepting the End, on a terminals list asked for after the
  `202` that no longer holds it (`stream.readSnapshot`, the list's own resolver for End marks). The copy says what ending
  does: a sign-in's tmux session is killed with it (`internal/wsclaude`'s `SignInLauncher.Remove`),
  a session's view only detaches. An end from anywhere else takes the refusal down, since it is
  rendered from the terminals list.

## Ports: `src/components/PortsPanel.vue`, `src/stores/ports.ts`

The ports panel (frontend §6.3; port forwarding §13 step 4), on the workspace's page under its card.

- Port entities (`entities.ports`, by row id) are written only by `GET …/ports?hidden=true` (the
  `ports` snapshot) and the `port.*` events, which carry the whole row; each is versioned by event
  id. `port.retired` tombstones the id (`portsRetired`), so neither a late event nor an older list
  revives it, and **only the list drops a live row**, as only the workspace list drops a workspace.
  `workspace.gone` takes a workspace's rows.
- Every switch is an `ActionButton` keyed per row (`portEnableKey` and friends), ended by its event
  or a later snapshot showing it over — one predicate, `OVER_PORT`, for both — and never by the
  `202`. An add is settled by `port.added` for that number on that workspace.
- The link is the row's `url`, taken only when it is `https://`, opened in a new tab with
  `rel="noopener noreferrer"`. With no preview domain (`previews: false`) the panel offers no switch.
- **Check the port** is a GET whose answer is the proxy's own sentence; it is the panel's read,
  never entity state. "Show hidden" is a `localStorage` preference.
- **Discovery is ambient** (port forwarding §8.2, §13 step 5). A port the server's scan finds is an
  ordinary `port.added`/`port.updated`/`port.retired` (`data.source: "discovery"`), reduced like
  any other: a row, off, badged *discovered*, saying what it was seen bound to — loopback said
  plainly — or *Not listening now*. Nothing else moves: no toast, no alert, no announcement, no
  title (`views/PortsDiscovery.spec.ts` asserts each). **Look for listening ports now** is the
  rescan, settled by that workspace's `port.scanned` newer than the press (`settlesRescan`), which
  changes no row.
- **Diagnosis** (port forwarding §11, §13 step 6) is `core/lib/portDiagnosis.ts`, a pure function of
  the row's `observedState`, `loopback`, `bindAddr` and `lastSeenAt`, the workspace's state and
  its discovery's (`entities.portDiscovery`, written by `port.scanned`, `port.discovery` and the
  list's `discovery`, versioned). A row listening on loopback only is greyed and says
  *"Listening on 127.0.0.1:5173, which is only reachable from inside the container. Start it with
  `--host 0.0.0.0`."* — the proxy's own sentence, which the spec reads from the Go — with **Look
  again** (the rescan) in place of the switch the server refuses (`port_loopback`); an enabled
  row nothing listens on, or never has, says so. The panel badges *discovery unavailable* and
  *discovery limited* (a budget holding changes back). A device sent to `/ws/:id?preview=<port>`
  by `/preview/authorize` (its workspace not running) is told why under the card.
- The card's *"3 listening · 1 previewed"* is `components/PortCount.vue` over `lib/portCount.ts`:
  counted from the port entities, never stored. On the home view each running card loads its
  workspace's ports itself (the reducer's `portsLoaded` is per workspace); on the workspace's page
  the panel loads them and the count only reads.

## Secrets UI: `src/views/secrets/`, `src/lib/secretRules.ts`

One lazy chunk: the list, the write-only form (`reach` labelled with the literal question), grants
with the `all_repos` confirm, the two-kinds rotate result, delete.

- Secret entities are written only by `GET /api/secrets` and `secret.*` events. The `PUT`'s 200
  body is used for its `stale` lists and never applied.
- The fleet banner's undeliverable fault is the same kind of entity — from the list's
  `undeliverable` and the two delivery events, versioned — and `FleetBanner.vue` loads the list
  itself, since it is on every screen.
- The form's edit mode sends **no `value` key** when the value field is empty (keep the stored
  one), never `""`, and so never asks for the current value to change the reach.
- The value lives in one component `ref`, in a `<textarea>` (an `<input>` strips a pasted newline)
  inside no `<form>`, and a canary spec proves it is nowhere after submit.
- `secretRules.ts` mirrors `internal/secrets/validate.go`, and its spec reads that file, so
  **change a reserved name or a limit in Go and that spec fails until the copy matches**.
- **New secret never replaces**: it refuses a name the loaded list holds as it is typed, offers
  *Edit NAME instead*, and sends the `PUT` with `If-None-Match: *`, so a name another device stored
  meanwhile is the server's `412 secret_exists`, on the name field. The edit form sends no such
  header.

## API tokens: `src/components/ApiTokens.vue`, `src/stores/tokens.ts`

Settings' *API tokens* section (vscode-extension §4.2), `id="tokens"` so `/settings#tokens` lands on it.

- Token entities (`entities.tokens`, by id) are written only by `GET /api/tokens` (the `tokens`
  snapshot) and `api_token.created`/`api_token.revoked`, which carry the whole metadata; each is
  versioned by event id, and a revocation is never undone by a later event. A token is revoked,
  never deleted, so the list drops nothing an event wrote after it was asked for.
- The mint's `201` carries the token. `tokens.create` returns only `{id, token}` to the component,
  which shows it once from a local ref and clears it on *Done* or unmount; the body's metadata is
  dropped, and the row arrives by its event. `views/tokens.spec.ts` is the canary: the token is in
  no store, storage, history, URL, request URL, event or entity.
- *Create token*: `read` always on (the server refuses a token without it), `lifecycle` ticked, `approve` off beside the approval card's sentence,
  90 days. Its mark ends with the response (the body is the result, as a secret `PUT`'s is).
  *Revoke* is an `ActionButton`, in flight until that token's `api_token.revoked` (or a snapshot
  showing it revoked).

## The mock backend: `src/mocks/backend.ts`

- It serves the token routes; `tokens` holds the metadata and `tokenValues` each minted token,
  which only the mint's `201` carries, for the canary spec.
- `supervisor: true` plays the session server (`dev:mock` sets it; specs default to false).
- It serves the workspace routes with the cap and the duplicate check; `scriptMode: 'manual'`
  holds a create's events for a spec to play with `playScript`. `schedule` ends every job's script
  with its `workspace.job`, as the server's `launch` does (a script's `outcome` and `endAt` say
  how and where), and the job a delete cuts off ends `cancelled` after the move to `deleting`,
  before the delete's first sub-step.
- `loginMode: 'manual'` holds each login phase for `loginReady`/`loginVerdict`.
- It serves the port routes with the server's refusals and one `port.*` event per mutation;
  `seedPorts` (dev:mock's) declares a listening Vite port and a silent one on the running sample,
  `listening` is what a probe finds answering, and `previewDomain: null` is previews off.
- `scanPorts` is one discovery round as `preview.Scanner` runs it, over `sockets` (each port's bind
  address; absent, `listening` on 0.0.0.0): listed after two scans, gone after three
  (`SCAN_GRACE_SCANS`, the server's 15 s at its 5 s cadence), and a row only discovery holds
  retired 120 scans after it was last seen (`SCAN_RETIRE_SCANS`, ten minutes). The server's churn
  budgets are not mocked; `scanLimited` plays their effect (no new row, `limited` reported), and
  `scanUnavailable` an unreadable table, each reported as the server reports it
  (`discoveryReported`, the list's `discovery`). `mocks/discovery.spec.ts` replays the
  server's golden scenario (`internal/preview/testdata/discovery-events.json`, written by
  `TestDiscoveryEventsGolden`) and demands the same events at the same scans, so the two cannot
  drift. `scanMode: 'manual'` leaves a rescan's scan to the spec; dev:mock scans every 5 s, and
  `drydockMock.listen(port, bind)` / `unlisten(port)` play a server starting and stopping.
- It checks identity as the watch does (`startIdentityCheck`/`finishIdentityCheck`/
  `intervalIdentityCheck`, `identityCheckMode: 'manual'`): silent for an unchanged interval check,
  `auth.identity_checked` for an unchanged requested one, a press during a check answered by the check queued after it, and
  `identityWatchStopped` refusing a check `503` as the route does after shutdown. **A mock that
  announces every check passes specs a real server fails** — keep the mock as strict as the
  server.
