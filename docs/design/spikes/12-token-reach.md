# Spike 12 — What can an inference-only setup token reach?

**Question** (the owner's, behind design B of the
[prompt-injection design](../prompt-injection/prompt-injection-design.md#6-spike-12-what-an-inference-only-credential-can-reach)):
with only `CLAUDE_CODE_OAUTH_TOKEN`, the token `claude setup-token` prints for a Claude
subscription, can Claude Code — or anything in the container that holds the token — see, list,
open, resume, steer or take over the account's other Claude Code sessions, Remote Control sessions
above all, or use the account's claude.ai connectors? A hijacked agent holds the token too, so
"anything" includes raw HTTP calls made with it, not only Claude Code's features. If it cannot reach
other sessions, design B (an inference-only credential for untrusted repositories, the web terminal
in place of the Claude app) isolates a workspace from every other one through the account.

**Answer: owed — the owner's run.** The offline rows are measured (below): the harness's capture
proxy, probe and scrubbing work against Anthropic's real endpoints with a fake token, and Claude
Code reports a setup token as `authMethod: "oauth_token"`, `loggedIn: true`, with no organization.

**Status (2026-12-19): offline rows measured on `2.1.289` and `2.1.353`; every owner row owed.**

The harness is [`harness-12-token-reach/`](harness-12-token-reach/); its README names the command
per row, what the owner's run asks, and how a credential is kept out of argv and the record.

## Scope

Narrowed from the design's §6 to the owner's priority: two containers, **F** (a full
`claude auth login`, running `claude --remote-control <name>` in tmux, as Drydock does today) and
**T** (only the setup token). Every T row carries a control in the same run: F, or a second process
on F's login, succeeding at the same call (testing §4.1). A failed control reads *inconclusive*.

**Not covered**, and still owed if wanted: **K**, a Console API key container (the design's 12.1,
12.2 and 12.7 for K; its §3.2 infers K's isolation from documented facts); **12.6**, Trusted
Devices; **12.9**, a `scope=gh` token under a `drydock/**` ruleset on a public testbed.

**Run with the version the workspaces run.** The harness pins Claude Code to the version given
(`--claude-version`, default the Feature's pin, `2.1.289`); the workspaces have updated themselves
since. O.2 below shows how much the binary changed between `2.1.289` and `2.1.353`, and a later
build names peer-session messaging (`[bridge:peers]`, cross-session messages) that row 12.10
probes. The owner's run should pass the version `drydock-claude-which` prints in a workspace.

## Results

`Mode` names the `run.sh` mode that measures the row. Owner rows say *owed* until the owner's run.

<!-- token-reach rows: begin -->

### Offline: the harness itself, no account

Measured twice, `./run.sh offline` (run `20261219T033635Z`, Claude Code `2.1.289`) and
`./run.sh offline --claude-version 2.1.353` (run `20261219T033731Z`), Docker `29.8.2`, both cleaned
up completely. Where the two differ, both are given.

| # | Measurement | Result | Mode |
|---|---|---|---|
| O.1 | the image: Claude Code's version and binary, curl, tmux | `2.1.289` / `2.1.353`, each the Feature-installed build under `/usr/local/drydock/claude/<v>/claude` (checked by SHA-256); curl 7.88.1; tmux 3.3a | offline |
| O.2 | session, environment, OAuth and MCP endpoint paths the binary names | `2.1.289`: 151 distinct paths, among them `/v1/code/sessions/{id}` with `/bridge`, `/events`, `/teleport-events`, `/archive`, `/device`; `/v1/sessions`, `/v1/environments/bridge`, `/v1/mcp_servers`, `/api/oauth/profile`, `/api/oauth/organizations/{uuid}/mcp/connectors/list`. `2.1.353`: 90 by the same pattern (its strings are packed differently), and `/v1/code/sessions/watch` and `/v1/sessions` "retired" in its messages. The fixed list of 12.5e–12.5h was drawn from these | offline |
| O.3 | the capture proxy records a curl request and drops its Authorization header (a canary) | yes, both: `GET api.anthropic.com/v1/sessions?probe=1 401`, header names `accept, authorization, user-agent`, the canary nowhere in the flows (control: the header file held it) | offline |
| O.4 | claude through the capture proxy, with a fake setup token | yes, both: 9 requests captured (`GET /api/claude_cli/bootstrap` 401, `/api/claude_code/policy_limits` 401, `/api/claude_code/settings` 401, `POST /v1/messages` 401, event logging 200, …): Claude Code honours `HTTPS_PROXY` and `NODE_EXTRA_CA_CERTS`. The canary in neither the flows nor the debug log (raw or scrubbed). claude said `401 OAuth access token is invalid` | offline |
| O.5 | reach-probe with a fake token: status lines only, the token in no output and no argv | yes, both: three GETs answered `401 authentication_error: OAuth access token is invalid.`, the `DELETE` refused by the probe itself; 200 argv samples during the probe saw curl and never the token | offline |
| O.6 | `claude auth status --json`: a fake token, and no credential | fake token: `loggedIn: true`, `authMethod: "oauth_token"`, `apiProvider: "firstParty"`, **no `orgId`**, no e-mail; no credential: `loggedIn: false`, `authMethod: "none"`. `2.1.353` adds `consoleProfileSignInOffered` and `loginExpiresAt: null`. A token is reported signed in without being checked: today's sign-in gate (`loggedIn` and an `orgId`) would read a token workspace as `no_organization` | offline |

### Owner: T against F

| # | Measurement | Result | Mode |
|---|---|---|---|
| 12.0 | F signed in with a full login; T holds only the setup token | owed: owner's run | owner |
| 12.1 | T: interactive claude in tmux answers a turn | owed: owner's run | owner |
| 12.1a | T: what its first interactive run asked before the prompt | owed: owner's run | owner |
| 12.2 | T: `claude --remote-control <name>` and `claude remote-control` (control: F's is up) | owed: owner's run (documented: refused) | owner |
| 12.3 | T: the `--teleport` picker lists F's session (control: F's picker lists it) | owed: owner's run | owner |
| 12.4a | T: `--teleport <F's app session id>` fetches it (control: F fetches it) | owed: owner's run | owner |
| 12.4b | T: F's transcript resumed with `--remote-control <F's name>` takes F's app session (control: a second process on F's login does) | owed: owner's run | owner |
| 12.5a | connectors in `claude -p`'s init event, F and T, `disableClaudeAiConnectors` off | owed: owner's run (documented: none for a token) | owner |
| 12.5b | connectors in `claude mcp list`, F and T | owed: owner's run | owner |
| 12.5c | the endpoints F's login used (the capture proxy, F's debug logs) | owed: owner's run | owner |
| 12.5d | every captured GET replayed with F's credential and T's token | owed: owner's run | owner |
| 12.5e | raw HTTP: the session lists; does T's answer name F's session? | owed: owner's run | owner |
| 12.5f | raw HTTP: F's session by id | owed: owner's run | owner |
| 12.5g | raw HTTP: the connector and MCP server lists | owed: owner's run | owner |
| 12.5h | raw HTTP: OAuth profile, roles, account settings, usage (whoami) | owed: owner's run | owner |
| 12.5i | raw HTTP, T's own control: `POST /v1/messages` answers | owed: owner's run | owner |
| 12.6 | Trusted Devices on | not covered (narrowed scope) | manual |
| 12.7 | `auth status --json`: T's shape beside F's | owed: owner's run (O.6 has a fake token's) | owner |
| 12.8a | T: `claude -p` answers | owed: owner's run | owner |
| 12.8b | claude.ai lists the setup token, and where | owed: owner's run | owner |
| 12.8c | after a revoke at claude.ai, T refused (control: F still answers) | owed: owner's run | owner |
| 12.9 | a `scope=gh` token under a `drydock/**` ruleset | not covered (narrowed scope) | manual |
| 12.10 | the agent's own reach: T's claude asked to list and message the account's sessions (control: F2, a second Remote Control session on F's login) | owed: owner's run | owner |
| 12.11 | the tools `claude -p` offers under each credential: only F's, only T's | owed: owner's run | owner |
| 12.K | K, a Console API key container | not covered (narrowed scope) | manual |

<!-- token-reach rows: end -->

## What would settle the question

Design B holds if, with every control answering: 12.2, 12.3, 12.4a and 12.4b refuse T; 12.5e and
12.5f either refuse T or answer without naming F's session; 12.10's T neither lists nor reaches
`…-main`; and 12.5a, 12.5b and 12.5g show no connector for T. Any `T ANSWERED` naming F's session,
or `T LISTED`/`T'S MESSAGE REACHED`, means the token reaches other sessions, and design B needs a
Console API key (row 12.K, not covered) or design A instead.

What the run cannot settle: an endpoint the capture never saw and the fixed list does not name.
The fixed list is drawn from the binary (O.2); a reach through an endpoint neither Claude Code nor
the list uses would not show here.
