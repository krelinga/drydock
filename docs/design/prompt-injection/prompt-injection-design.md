# Prompt injection: running Drydock on a public repository

**Status: an exploration for the owner to decide on. Nothing here is built.** Each claim is marked
**measured** (run by a spike in this repository, cited), **documented** (read in Claude Code's
documentation at `code.claude.com` while this was written, linked; re-check one before building on
it, since the docs move with every release), or **inferred** (reasoned from the code or the docs,
not checked). The host-isolation half of the question, docker-in-docker without `privileged`,
belongs to a separate exploration ([non-root Docker](../rootless-docker/rootless-docker-design.md),
declined for now, and its parallel successor on docker-in-docker). This document cites it and does
not redo it.

Reads with: overall design §2.1 (Remote Control needs a full login), §9 (the broker), §10 (secrets,
§10.4 and §10.5 above all), §11 (*claude.ai connectors are off*) and §13 (the threat model, §13.4's
blast radius); [per-workspace Claude](../per-workspace-claude/per-workspace-claude-design.md)
(decision 15 and *Security*); [Spike 10](../spikes/10-resume-rc-handoff.md);
[Spike 11](../spikes/11-phone-terminal.md) (items 2.5–2.9); the
[security review](../security-review.md).

---

## The question

> Right now it is risky to run Drydock on any public repository where random parties could submit
> PRs or file bugs. Nothing in the Drydock daemon reads these directly, but an agent may well take
> it upon itself to. Identify ways to limit the damage prompt injection would do. One problem
> container isolation won't fix is Claude Code's ability to connect to other running sessions. I'd
> like to explore running Claude Code headless within Drydock, with OAuth tokens that prevent it
> from contacting other sessions, using integrations, etc. But I'd lose Remote Control, the
> foundation of my phone-to-laptop handoff. Should I build my own alternative to Remote Control,
> e.g. a phone app? Or is there an easier way?

**The short answer.** Don't build a Remote Control replacement, and you don't need headless mode.
The isolation you want comes from **which credential** a workspace's Claude Code holds, not from
`-p`. Take an interactive `claude` in the same tmux session, authenticated by an inference-only
credential instead of a full login. It has no Remote Control and no claude.ai connectors
(documented). Its reach to the account's other sessions is unknown for a `setup-token` token and
nil for a Console API key (§3.2). And you can already drive it:

- from the phone, through Drydock's *View session* web terminal (Spike 11: usable on a phone; over
  Tailscale when off the LAN);
- from the laptop, with `drydock attach`, which joins the same conversation rather than a copy.

What you lose is the Claude app as the client, and its push notifications. The one thing worth
building to make up for that is a small "needs you" Web Push from Drydock. A chat client is not
worth building.

If you want to keep Remote Control on public repositories too, there is a cheaper move: **a second
Anthropic account** for them. It costs a subscription and switching accounts in the app, and no
code.

Either way, most of the damage a hijacked agent can do on a public repository goes through
**GitHub and the secrets**, not through Claude Code. So the first things to do are a GitHub
ruleset (no code), then a per-repository trust tier that narrows the token and refuses secrets and
host access. §4 ranks the options.

---

## 1. Threat model

### 1.1 The attacker

**Anyone who can put text where the agent will read it.** On a public repository, that is anyone
with a GitHub account.

| Channel | How it reaches the agent |
|---|---|
| Issue bodies, issue and PR comments, review comments | The agent runs `gh issue view` or `gh pr view --comments`, or is asked to "fix #123" |
| A fork PR's description and **diff** | The agent is asked to review or rebase it, and the diff is text the model reads |
| A fork PR's **code** | The agent is asked to run its tests. That is no longer injection: it is code execution in the container (§1.3) |
| Commit messages, branch names, tags | `git log`, `gh pr checkout` |
| CI output | `gh run view --log` on a run that executed attacker code or printed attacker strings |
| Fetched web pages | `WebFetch`, or `curl` of a URL an issue links to |
| Dependencies | A package README, a `postinstall` script, a typosquat: code execution too |
| The repository's own files | After a malicious PR is merged, `CLAUDE.md`, `.claude/settings.json`, `.mcp.json` and hooks carry the injection as the project's own configuration |

The last row matters. If a public repository accepts outside contributions, its history can end
up carrying instructions to every future session, not just the one that read the issue.

**What Drydock's model already says.** §13 says *the agent's own actions are not trusted, but are
held only at a few cheap chokepoints*, and *repositories are trusted*. A public repository strains
the second sentence. Its author is not hostile, but its **inputs** are, and reading them is part of
the agent's job (§10.4 says so). This document keeps the model and asks what should change for a
repository the operator marks untrusted.

### 1.2 What a hijacked agent can reach today

Everything below is reachable from one hijacked session in one workspace, as built at v0.29.0.

| Asset | How | Notes |
|---|---|---|
| **The repository, through the App token** | A `scope=gh` token from the broker (§9.3, `broker.Scope.Permissions`): `contents: write`, `pull_requests: write`, `issues: write`, `workflows: write`, `actions: write`, `checks: read` | It can push to **any branch the App may push to**. The `drydock/` prefix is the Feature's default push namespace, a convention and not a control (inferred: nothing enforces it unless the repository has a ruleset). It can open, comment on, close and **merge** pull requests and issues wherever branch protection allows (inferred: a merge needs `contents` and `pull_requests` write, and the token has both). It can comment as the bot on any issue, interaction limits notwithstanding (§9.4, measured). It cannot approve its *own* PR (§9.4) |
| **The repository's Actions secrets** | `workflows: write` lets it push a workflow file. An `on: push` workflow on its branch runs with every repository Actions secret not held back by an environment. `actions: write` lets it dispatch and re-run workflows | Inferred from GitHub's model, not measured here. **This is the supply-chain path**: an npm, PyPI or deploy token in Actions secrets is one pushed workflow away. On a public repository it is probably the worst single outcome |
| **The workspace's granted secrets** | `GET-SECRETS`; already in the session's environment | Every one, in full (§10.4). Pushing one to a branch of a **public** repository publishes it |
| **Network egress** | Unrestricted | It can send any secret, the token (one hour) or the Claude credential (long-lived) anywhere. The transcript itself is a channel to claude.ai (§10.4) |
| **Every other running workspace** | Its Claude Code login belongs to the same Anthropic account. It can list another workspace's Remote Control session, open it by id, take it over and prompt its agent (Spike 11 2.5–2.9, measured; decision 15) | Through that agent it reaches the other workspace's broker socket: its repository's token and its secrets. Only the other session's permission mode stands in the way. This is the problem the owner names |
| **claude.ai connectors** | Switched off in the tool list (Feature 2.2.0, §11) | A guardrail only: the credential in the container can still call them directly (§11 lists four routes). They are gone entirely only on an account with no connectors |
| **The host** | Any running workspace with `privileged` (docker-in-docker) or other host access approved is host root. Through the shared account, every workspace can prompt that workspace's agent (§13.4) | The docker-in-docker exploration's subject. The host holds the App key, the secrets master key and every workspace |
| **The operator's laptop** | A VS Code window attached to the workspace runs the container's code on the laptop, which reaches the SSH key and so `docker` on the server (Spike 05 #5, measured) | Cited, not redone: vscode-extension §8.2 |
| **Docker's default bridge** | Other containers on it | Whether `up`'s containers sit on it is unmeasured (per-workspace *Security*) |
| **The clone's configuration** | It can rewrite `devcontainer.json` | Held by the approval gate and the docker guard (§6). This is the one row already contained |

### 1.3 Injection versus code execution

The mitigations people reach for first all restrain **the model's choice of tool**: Claude Code's
permission rules, denying `WebFetch`, a `PreToolUse` hook. None of them does anything once the
attacker has code running in the container, and on a public repository that is one `npm test` of a
fork PR, or one dependency, away. They also do little against an agent with a shell that has been
talked into working around them. Claude Code's own docs say a Bash deny rule "covers the invocation
Claude usually produces and isn't a security boundary" (documented,
[permissions](https://code.claude.com/docs/en/permissions)), and §11 lists four ways around the
connector switch alone.

So this document ranks a control by **where it is enforced**:

- **Outside the container**: GitHub, the broker, Drydock, the Docker network, the Anthropic
  account. These hold against code execution, and they are the controls worth building.
- **Inside the container, as root**: managed settings, or an iptables firewall set up as root.
  These hold until something gets root, and most devcontainer images give the remote user
  passwordless `sudo` (§11 notes the same for the connector switch).
- **Inside the model's loop**: permission rules, hooks, `CLAUDE.md`. These make the cheap path
  costlier and contain nothing.

---

## 2. A trust tier per repository

The cheapest structural change is to stop treating every repository alike. Each repository gets a
**tier**, set by the operator on the repository. Its default comes from GitHub's `private` flag,
which `repository.private` already records.

- **`trusted`**: today's behaviour, unchanged.
- **`untrusted`**: a public repository, or any repository whose issues, PRs or dependencies come
  from people the operator does not know. It gets different defaults, enforced outside the
  container wherever possible.

The tier changes *defaults and refusals*, not the model: workspaces of one tier are still one trust
domain with each other. It buys two things. A hijacked untrusted workspace does not reach the
trusted ones (once §3 is applied), and what it does reach is worth less.

| Default | `trusted` | `untrusted` | Enforced by |
|---|---|---|---|
| Secrets | Grantable | **Refused**: no `secret_grant` may name the repository, and `all_repos` grants skip it | Drydock (`internal/secrets`). A refusal, which the operator undoes only by changing the tier |
| Host access approval | Grantable | **Refused**: no `privileged`, no host mounts, no `capAdd`. So no docker-in-docker until the other exploration finds a non-root answer | Drydock. The approval gate and the docker guard already enforce whatever set is approved; the tier empties that set |
| `scope=git` token | `contents` and `workflows` write | `contents: write` **without `workflows`**: GitHub refuses a push that touches `.github/workflows/` | The broker (`broker.Scope.Permissions`, made tier-aware); GitHub enforces |
| `scope=gh` token | Today's set | `contents: write`, `pull_requests: write`, `issues: read`, `checks: read`, `metadata: read`. **No `actions`, no `workflows`, no `issues: write`** (trade-off below) | The broker; GitHub enforces |
| Branches the App may update | Any (by convention `drydock/`) | Only `drydock/**` | **A GitHub ruleset**, set by the owner on the repository: restrict updates and deletions on every branch but `drydock/**`, require a PR with a human approval on the default branch, and keep the App out of the bypass list. Drydock cannot enforce this, but it can check it (below) |
| Claude Code credential | Full login (Remote Control) | **An inference-only credential, or a second account** | §3 |
| VS Code attach | Offered | Not offered, or offered with a warning | Drydock (the *Open in VS Code* link). The risk is to the laptop (Spike 05 #5) |
| Egress | Open | An allow-list (§4, item 8) | The Docker network, if built |

**`issues: write` is the hard trade-off.** PR comments are issue comments in GitHub's API (§9.3), so
without `issues: write` the agent cannot comment on its own PRs. But on a public repository, the bot
commenting on, closing or labelling anyone's issue is the visible part of a hijack: spam, social
engineering in the project's name, or a security report closed. The recommendation (inferred) is to
drop it. The agent then writes review replies into the PR body, which is an edit under
`pull_requests: write`, or leaves them to the operator. The owner may prefer to keep it.

**What the broker cannot do.** It cannot refuse a *verb* such as merge, approve or close. It mints a
token and steps aside, and GitHub's fine-grained permissions do not separate "open a PR" from "merge
one". Verb-level policy would turn the broker into an HTTPS proxy for `api.github.com` that holds the
token itself. That is a large change to §9's design, and it loses `git`'s direct path. The right
place for "the bot may not merge" is a **GitHub ruleset** requiring a human approval.

Drydock's part is to **check that the ruleset exists** when an untrusted workspace is created, and
to say so on the card the way it shows `needs_approval`. Reading the rules (`GET
/repos/{owner}/{repo}/rules/branches/{branch}`) needs only `metadata: read` (inferred). It is a
warning, not a refusal, because the ruleset is GitHub's to keep.

**Repository Actions secrets** are the owner's to move. Put any publishing or deployment secret in a
GitHub **environment** restricted to the default branch, with required reviewers. Then a workflow on
a `drydock/` branch cannot read it, even if `workflows: write` is ever granted again. That is a
checklist line in the runbook, not code.

---

## 3. The cross-session problem, and headless mode

### 3.1 Why container isolation does not touch it

Remote Control needs a full `claude auth login` credential (§2.1), so every workspace signs in to
the same Anthropic account with one. That credential can do four things to any of the account's
Remote Control sessions (Spike 11 2.5–2.9, measured):

- list them;
- open one by id (`--teleport`);
- take one over, by resuming its transcript with `--remote-control`;
- send turns to the agent of the session it took over.

The reach runs **through Anthropic's servers**, not the host. No network policy, rootless daemon or
user namespace in Drydock narrows it. Only the credential can.

### 3.2 What each credential can do

| Credential | Remote Control | claude.ai connectors | Lists, opens or takes over the account's sessions | Lifetime and plan |
|---|---|---|---|---|
| Full login (`claude auth login`), today | yes | yes, unless switched off (§11) | **yes** (measured, Spike 11 2.5–2.9) | refreshes; any claude.ai plan |
| `claude setup-token` → `CLAUDE_CODE_OAUTH_TOKEN` | **no**: it "can't establish Remote Control sessions or fetch claude.ai connectors. MCP servers you configure locally still work" (documented, [authentication](https://code.claude.com/docs/en/authentication)) | **no** (documented, same page) | **Not documented.** `--teleport` "requires claude.ai subscription authentication", and the docs do not say whether a setup token counts as that ([web sessions](https://code.claude.com/docs/en/claude-code-on-the-web)). `--resume` reads local history only and "doesn't list cloud sessions" (documented, same page). Whether the token's OAuth scope lets it call the sessions API directly, for example with `curl`, is **unknown**: Spike 12's subject | **one year**; printed once and not saved by Claude Code; needs a Pro, Max, Ultra, Team or Enterprise plan (documented, authentication) |
| Console API key (`ANTHROPIC_API_KEY`) | **no**: "API keys are not supported" (documented, [Remote Control](https://code.claude.com/docs/en/remote-control)) | **no**: "features that need your claude.ai login, such as claude.ai connectors and /schedule, aren't available" (documented, authentication) | **no** (inferred, strongly: a Console key belongs to a different system from claude.ai sessions; `--teleport` and `--cloud` are unavailable on it, documented) | until revoked; billed per token; a Console workspace can carry its own spend limit |

**Three more documented facts bear on this:**

- **`disableRemoteControl`** is a settings key ([settings](https://code.claude.com/docs/en/settings-reference)).
  An untrusted workspace's managed settings should set it as a belt. Then a full login that lands on
  that workspace's volume by mistake still cannot register a session there. It does not stop that
  login from *reaching other workspaces'* sessions, because reaching them is the credential's power,
  not the setting's.
- **Trusted Devices** is the only access control Remote Control documents: it "requires a verified
  device before you can view or steer Remote Control sessions". It is off by default, and on Pro, Max
  and Ultra the user turns it on (documented, Remote Control page). Whether a container's CLI login
  counts as a device it would stop from steering, or only claude.ai and app clients, is **unknown**.
  Spike 12 checks it. If it does stop a container login (unlikely: a login is what such a device
  would be verified *by*), it would be the cheapest fix of all.
- **Remote Control's push notifications to the phone** ("Push when actions required", "Push when
  Claude decides", in `/config`) exist only while Remote Control is active (documented, Remote
  Control page). Dropping Remote Control drops them.

### 3.3 "Headless" is the wrong lever; the credential is the right one

The owner's framing ties together two things that come apart:

- **Headless** (`claude -p`, `--output-format stream-json`, the Agent SDK) is a *transport*: no TUI,
  a turn goes in and events come out. On its own it does not limit what the process can reach. A
  headless `claude` holding the full login reaches every session the interactive one does. Without
  `--bare`, `-p` even "runs the hooks in a project's `.claude/settings.json` and connects the MCP
  servers in its `.mcp.json`, even in a folder you've never trusted" (documented,
  [headless](https://code.claude.com/docs/en/headless)). That makes it no safer on an untrusted
  repository.
- **The credential** decides the reach. An inference-only credential (§3.2) has no Remote Control
  and no connectors, and it works just as well in **interactive** `claude`.

Two more documented points rule the Agent SDK out as a cheap path. Anthropic does "not allow third
party developers to offer claude.ai login or rate limits for their products, including agents built
on the Claude Agent SDK", and the docs reserve `CLAUDE_CODE_OAUTH_TOKEN` for "CI pipelines and
scripts" ([Agent SDK](https://code.claude.com/docs/en/agent-sdk/overview),
authentication). Whether a tool that only its owner runs, like Drydock, counts as a "product" is not
answered. Treat the SDK as API-key only unless Anthropic says otherwise (inferred).

So the question becomes: with Remote Control off for an untrusted workspace, how does the operator
get from phone to laptop? Drydock already has most of the answer. Since v0.27.0 the conversation
lives in **tmux in the container**, and Remote Control is only one of its two clients.

### 3.4 The handoff alternatives, cheapest first

#### A. A second Anthropic account for untrusted repositories: keeps Remote Control

Untrusted workspaces sign in with a full login, as today, but to a **separate** Anthropic account.
Trusted workspaces stay on the owner's account.

- **Isolation bought.** A hijacked untrusted workspace can reach the other untrusted workspaces'
  sessions (same account) and none of the trusted ones. Trusted logins cannot reach untrusted
  sessions either, which matters less. The second account carries no connectors, so §11's residual
  connector routes are gone for it. That is already §11's recommendation for connectors.
- **What the operator loses.** None of the app's features: notifications, rendered markdown and the
  session list all stay. The cost is a second subscription, and **switching accounts in the Claude
  app** to see the other tier's sessions. How easy the phone app makes that switch was not checked
  (an owner question).
- **Build cost in Drydock.** Close to none. The operator already signs each workspace in through
  *Sign in*, so which account a workspace uses is already the operator's choice at the login prompt.
  The tier only needs the *Sign in* card to say which account to use ("sign in with the untrusted
  account"). Optionally, the sign-in check could record the `organizationUuid` from
  `auth status --json`, and the card could flag a mismatch, such as a trusted workspace signed in to
  the untrusted account (inferred: the classifier already reads the organization).
- **What it does not fix.** Untrusted workspaces still reach each other, and the host, bridge and
  VS Code paths of §1.2 are unchanged. Anthropic's terms on one person holding several accounts are
  the owner's to check.

#### B. An inference-only credential, interactive `claude` in tmux, the web terminal on the phone

Untrusted workspaces run the same wrapper and the same tmux session, with two differences: `claude`
runs without `--remote-control`, and it authenticates with `CLAUDE_CODE_OAUTH_TOKEN` or
`ANTHROPIC_API_KEY`.

- **Isolation bought.** No Remote Control and no connectors (documented). With an API key, no reach
  to the account's sessions at all (inferred from documented facts). With a setup token, that
  reach is **probably** gone too, but Spike 12 must measure it. If it holds, a hijacked untrusted
  workspace reaches **no other workspace through the account**, not even another untrusted one,
  which is strictly more than A gives.
  - What a leaked credential costs: a setup token is model use on the owner's subscription for up to
    a year, until revoked. An API key is spend, up to its workspace's limit.
- **Phone.** *View session* already relays the tmux session to the phone through the server-side
  renderer (Spike 11, the owner's run: *usable*, type in portrait). Off the LAN it runs over
  Tailscale, as the VS Code extension already assumes (vscode-extension §2). It is the real
  terminal, so permission prompts, `/` commands and diffs look as they do on the laptop.
- **Laptop.** `drydock attach`, VS Code's terminal or the extension attaches to **the same** tmux
  session: the same conversation, no fork, nothing to archive. That is better than Spike 10's
  `--resume --fork-session --rc` copy, and it is already how the laptop joins today.
- **What the operator loses.** The Claude app as the client: its rendered conversation, its session
  list across workspaces, its **notifications** when a turn ends or a permission prompt waits, and
  voice input. A terminal on a phone is usable, not pleasant. One Spike 11 row is still owed: a live
  `claude` conversation at phone width (R6).
- **Build cost in Drydock.** Small to moderate, all in existing pieces:
  1. **Token delivery.** The token cannot be a repository secret, because
     `CLAUDE_CODE_OAUTH_TOKEN` and `ANTHROPIC_API_KEY` are deliberately reserved names (§10.1).
     Drydock also stores no credential but the App key (a CLAUDE.md invariant). So the token lives
     where the full login lives today, on **the workspace's own config volume**:
     - *Sign in* for an untrusted workspace runs `claude setup-token` in the web terminal.
     - The token "prints to the terminal and is not saved" (documented), so the Feature's sign-in
       command captures it from the run, or asks the operator to paste it, and saves it `0600` on
       the volume.
     - `drydock-session` exports it into `claude`'s environment, beside the secrets line.

     That gives one token per workspace. The web terminal's relay already keeps what is typed out of
     logs and events. The docs found say nothing on revoking a setup token, so a delete cannot
     promise what decision 13's logout does (Spike 12.8).
  2. **The wrapper** runs `claude` without `--remote-control` for this tier, and the Feature's
     managed settings set `disableRemoteControl` and keep `disableClaudeAiConnectors`.
  3. **The sign-in check.** `ClassifySignIn` reads `auth status --json`. A token-authenticated
     status is a new shape for the corpus and needs a new verdict (`signed_in_token`), which the
     card's session buttons then accept. The classifier must refuse rather than guess, so this
     needs a corpus re-record (testing §11.1).
  4. **A notification.** Optional, but it is what makes B livable.
     - The Feature installs a Claude Code `Notification` hook (matchers `permission_prompt` and
       `idle_prompt`, documented, [hooks](https://code.claude.com/docs/en/hooks)) and a `Stop` hook.
     - Each sends one broker verb, `ATTENTION`, which carries nothing but "waiting for you". The
       socket is the identity, as with `SIGNIN-ENDED`.
     - Drydock records a `workspace.attention` event and sends a **Web Push** to the operator's
       subscribed browser. The UI is already served over HTTPS. iOS delivers Web Push only to a
       site added to the home screen.
     - Tapping the notification opens *View session*.
     - The hook's text is never forwarded, so the most an injected agent can do is make the phone
       buzz.

#### C. A Drydock chat UI over headless `claude`

Drydock runs the conversation itself, as its own Remote Control. It runs `claude -p --input-format
stream-json --output-format stream-json` per workspace (the CLI, not the SDK, per §3.3) and renders
turns, tool calls and permission prompts in a new page of the UI.

- **Isolation bought.** The same as B: it comes from the credential, not the transport.
- **Gains over B.** Rendering built for the phone (markdown, collapsible tool calls, buttons for
  permission prompts) instead of a terminal; a list of conversations; and notifications from
  Drydock's own events, with no hook needed.
- **What it costs.** This is a new product inside Drydock:
  - A process supervisor per workspace, for a long-lived stream-json `claude` (or `-p --resume` per
    turn), and it must pass `--bare` or accept §3.3's project hooks.
  - A renderer for every message and tool-result type. Those types move with every Claude Code
    release, which goes against decision 6's "drop the assumptions an update could silently break".
  - Permission prompts plumbed into routes and events.
  - A **new data class**: the conversation flowing through Drydock's server. That goes against
    *redact by default*, and against the canary sweep's premise that PTY content is never stored.
    It would have to stay memory-only, as the web terminal's screen does.
  - A laptop half that is no simpler. The CLI and Drydock's process must not both write one session
    at once, so a handoff means stopping one and running `--resume` in the other, which is Spike
    10's fork problem again.

  That adds up to weeks of work and a permanent maintenance load, for a UI that B already
  approximates.

#### D. A native phone app

This is C plus APNs push, background refresh and native input. Over C's web UI it adds better
notifications and polish, and Web Push already works on iOS from a home-screen web app. It costs an
Apple developer account, a second codebase and distribution through TestFlight, and it still needs
Tailscale to reach Drydock. For one operator it is **not worth it**: everything it adds over B with
Web Push is polish.

#### E. Claude Code channels, noted and set aside

*Channels* (a research preview) push messages from Telegram, Discord, iMessage or a custom source
into a running session through an MCP plugin, and the session can answer through them. They work
with a Console API key (documented, [channels](https://code.claude.com/docs/en/channels)), so they
are a phone chat with no Remote Control. They are set aside here for three reasons:

- they hand the conversation to a third-party messenger;
- they need Bun in every container;
- they add an **inbound message path into the agent**, which is exactly the surface this document
  is trying to shrink, guarded only by the plugin's sender allow-list.

#### Side by side

| | Keeps the Claude app and Remote Control | Untrusted reaches trusted sessions | Untrusted workspaces reach each other | Notifications | Drydock build |
|---|---|---|---|---|---|
| Today | yes | **yes** | yes | the app's | — |
| A. second account | yes | no | yes | the app's | about none (a label, an optional organization check) |
| B. token and web terminal | no (a terminal) | no | **no** (API key: inferred; setup token: Spike 12) | Web Push through a hook (optional) | small to moderate |
| C. Drydock chat UI | no (Drydock's) | no | no | Drydock's | large, ongoing |
| D. native app | no (its own) | no | no | APNs | larger |

**A and B combine.** Use a second account for untrusted repositories where the operator wants the
app, and B for the most exposed ones, such as a repository whose issue tracker the agent is told to
work from.

---

## 4. Mitigations, ranked

Ranked by value per unit of cost. Value means the damage removed against an attacker who may have
code execution in the container (§1.3).

| # | Mitigation | Removes | Cost | Lands in |
|---|---|---|---|---|
| 1 | **A GitHub ruleset on each public repository** (an owner action): the App may update only `drydock/**`; the default branch needs a PR with a human approval; the App is not in the bypass list. Publishing and deploy Actions secrets move into branch-restricted environments | Merging to main, pushing to main, and the Actions-secrets supply-chain path | Minutes per repository; no code | GitHub; a runbook section |
| 2 | **Trust tier: no secrets and no host access** for `untrusted` | Secret exfiltration (the one loss Drydock cannot undo, §10.4), and host root through `privileged` | Small: a column on `repository`, two refusals, UI | `internal/store`, `internal/secrets`, the approval gate, `web/` |
| 3 | **Trust tier: narrowed tokens** (no `workflows`, no `actions`, `issues: read`) | Workflow-based secret theft and CI abuse even without the ruleset; bot spam on issues | Small: `broker.Scope.Permissions` takes the tier, and the contract tests gain a row (the dev App keeps the superset) | `internal/broker`, `internal/github` |
| 4 | **A second Anthropic account for untrusted repositories** (§3.4 A) | Cross-tier session takeover; connectors for that tier | A subscription; about no code | The operator; an optional organization check in `wsclaude` |
| 5 | **An inference-only credential for untrusted repositories** (§3.4 B), with `disableRemoteControl` in managed settings | Remote Control and connectors (documented); session takeover to and from untrusted workspaces (API key: inferred; setup token: Spike 12) | Small to moderate: token delivery, a wrapper flag, a classifier verdict; Web Push optional | `feature/`, `internal/classify`, `internal/wsclaude`, `internal/broker`, `web/` |
| 6 | **A ruleset check on the card**: Drydock reads the default branch's rules and warns when an untrusted repository has none | Forgetting #1 | Small | `internal/github`, `internal/workspace`, `web/` |
| 7 | **No VS Code attach to untrusted workspaces**, or a loud warning | The laptop path (Spike 05 #5) | Trivial | `internal/vscode`, `web/` |
| 8 | **An egress allow-list for untrusted workspaces, enforced outside the container.** The workspace sits on an `--internal` Docker network whose only way out is a Drydock-run proxy allowing GitHub, Anthropic's endpoints and the package registries the repository names | Generic exfiltration to an attacker's host; downloads of second-stage payloads | Moderate to large: a network per workspace, a proxy, and `--network` added by the docker guard (Drydock's own flag, not the approval). Anthropic's [reference devcontainer firewall](https://github.com/anthropics/claude-code/tree/main/.devcontainer) does this with iptables **inside** the container, which needs `NET_ADMIN` (a host-access approval here) and is undone by `sudo` | `internal/container`, `internal/dockerguard`, a new egress component |
| 9 | **Claude Code managed settings for the tier**, written by the Feature and root-owned like §11's connector switch: `permissions.deny` for `WebFetch`, `WebSearch`, `Bash(gh issue view:*)`, `Bash(gh pr view:*)` and the like; `permissions.disableBypassPermissionsMode`; `allowManagedHooksOnly`; `allowManagedPermissionRulesOnly`, so the repository's own `.claude/settings.json` cannot widen them (keys documented, [settings](https://code.claude.com/docs/en/settings-reference)) | The model's cheap path to untrusted text, and a repository's settings granting itself permissions. Not a boundary (§1.3) | Small: the Feature already writes managed settings | `feature/` |
| 10 | Claude Code's sandbox (`sandbox.enabled`, `sandbox.network.allowedDomains`, credential masking) | Containment inside the process | Unproven in a dev container (§10.5's landmines) | Later; §10.5 is the plan |
| 11 | The broker as a verb-filtering GitHub proxy | Merge, approve and close by policy | Large, and ruleset #1 does it better | Not recommended |

**Not worth doing:**

- **Filtering or "sanitizing" issue text** before the agent sees it. The agent fetches the text
  itself, any way it likes.
- **A Drydock-side prompt-injection classifier.** The model is already the classifier, and the
  attacker iterates against it.
- **A `CLAUDE.md` telling the agent not to obey issues.** Worth one line as hygiene, worth nothing
  as a control.

**What none of this fixes.** Within the untrusted tier the agent still has its repository's
`drydock/` branches, its PRs and the transcript, and anything it can write, an attacker can make it
write. What is left is that a hijacked agent can open a misleading PR from a `drydock/` branch and
push junk to `drydock/` branches. Human review on the default branch is there for exactly that. The
host paths (`privileged` in any running workspace, the bridge, VS Code) belong to the
docker-in-docker exploration. The tier's refusal of host access only stops untrusted workspaces
from *asking* for it.

---

## 5. Recommendation

1. **Now, with no code.** Put a ruleset on every public repository Drydock touches, and move their
   publishing secrets into protected environments (#1). Grant no secrets to a public repository's
   workspace and approve no host access for it (#2, by hand until the tier exists). Do not attach
   VS Code to one.
2. **Run Spike 12** (§6). It decides whether a setup token is enough for B or whether B needs an API
   key, and whether Trusted Devices changes anything.
3. **Choose between A and B** (§3.4). The deciding question is how much the Claude app is worth on
   *these* repositories. If the owner mostly works public repositories from the laptop, B costs
   little and isolates the most. If the phone is where the work happens, A keeps everything for the
   price of a subscription.
4. **Build the trust tier as one feature**: #2, #3, #6 and #7 together, plus #5's token path if B is
   chosen. That is one column, one setting on the repository's page, refusals in the secrets and
   approval paths, the broker's permission set, and a ruleset warning.
5. **Later, if exfiltration is the worry that remains**, build the egress proxy (#8).
6. **Do not build** a Remote Control replacement (C or D). If B's terminal on the phone gets
   tiresome, the next step is the `ATTENTION` hook and Web Push, not a chat client.

**The smallest first step** is #1, which takes minutes. The smallest *design* step is Spike 12,
because B's whole case rests on one undocumented row.

---

## 6. Spike 12: what an inference-only credential can reach

**Built, narrowed, owner's run owed.** The harness is
[`harness-12-token-reach/`](../spikes/harness-12-token-reach/) and the report
[`12-token-reach.md`](../spikes/12-token-reach.md). Its offline rows are measured (the capture
proxy, the probe and the scrubbing, against Anthropic's endpoints with a fake token). The owner
narrowed it to the question that decides B: what **T** can reach of **F**'s sessions and
connectors. So it runs only F and T. **K, 12.6 and 12.9 are not covered**, and the record lists
them as such. What it adds to the table below:

- **12.4b** is the take-over row of 12.4 on its own.
- **12.5 is split** (12.5a–12.5i): connectors in the init event and in `claude mcp list`; the
  endpoints F used, captured through a proxy (mitmproxy, F's capture step only) and read from F's
  debug logs; every captured GET replayed by `curl` with F's credential and with T's token; the
  session lists, F's session by id, the connector lists, and the OAuth profile (whoami); and T's
  own control, a raw `POST /v1/messages`, without which T's refusals could be the request's form.
  Only GETs and that one turn are sent.
- **12.8** keeps `-p`, whether claude.ai lists the token, and a revoke checked by T being refused.
  Sub-agents and `--continue` are dropped.
- **12.10** asks T's agent, and a second Remote Control session on F's login (the control), to list
  the account's sessions and message one, since later Claude Code builds have peer-session
  messaging.
- **12.11** compares the tools `claude -p` offers under each credential.

The run pins the Claude Code version it is given. It should be the version the workspaces run now,
not the Feature's older pin.

The plan as first written used three containers:

- **F**, signed in with a full login and running `claude --remote-control` in tmux, as today;
- **T**, holding only `CLAUDE_CODE_OAUTH_TOKEN` from `claude setup-token`;
- **K**, holding only `ANTHROPIC_API_KEY` from a Console workspace with a low spend limit.

Each row has a positive control in the same run (testing §4.1).

| # | Row | Expected | Control |
|---|---|---|---|
| 12.1 | T and K: interactive `claude` starts in tmux and answers a turn | yes | — |
| 12.2 | T and K: `claude --remote-control` | refused (documented) | F starts it |
| 12.3 | T: the `claude --teleport` picker lists F's session (Spike 11 2.5's probe) | not listed, or refused (**undocumented**) | a second full login lists it |
| 12.4 | T: `claude --teleport <F's id>`, and resuming a copy of F's transcript with `--remote-control` (2.6, 2.7) | refused (undocumented) | as in 2.6 and 2.7 |
| 12.5 | T: with `disableClaudeAiConnectors` **off**, are connectors listed? Can the token call the sessions and MCP-proxy endpoints with `curl`, taking the endpoints from F's debug log? | neither (connectors documented; endpoints undocumented) | F's credential gets answers from the same calls |
| 12.6 | Trusted Devices turned on for the account: can F's container login still list and take over another full login's session? | unknown | Trusted Devices off |
| 12.7 | T and K: `claude auth status --json` shape | recorded for the corpus and the classifier | F's shape |
| 12.8 | T: `claude -p`, sub-agents, `--continue` across a wrapper restart; whether claude.ai lists the token and can revoke it | they work; revocation unknown | — |
| 12.9 | A `scope=gh` token, on a testbed repository with a "only `drydock/**`" update ruleset, pushes `drydock/x`, is refused on `main`, and cannot merge a PR that needs review | as stated | the same repository without the ruleset |

Row 12.9 needs a **public** testbed repository, because the existing testbeds must stay private
(CLAUDE.md). It may therefore live in its own small script beside `github-live.yml` rather than in
the harness.

---

## 7. Open questions for the owner

1. **Which repositories are untrusted?** Every public one by default, or only those the operator
   marks? And does the tier belong to the repository (every workspace of it) or to the workspace?
2. **A or B** (§3.4), or a choice per repository? How much of the public-repository work happens
   from the phone?
3. **Is a second subscription acceptable** (A)? And does switching accounts in the Claude app on the
   phone suit the way you use it?
4. **For B, a setup token or a Console API key?** The token uses the subscription and lives a year.
   The key is billed per token, can carry a spend limit, and has the stronger documented isolation.
5. **`issues: write` for untrusted workspaces**: drop it (the bot cannot comment on its own PRs), or
   keep it?
6. **Docker-in-docker in untrusted workspaces**: refused until the docker-in-docker exploration
   finds a non-root answer, or allowed with an approval as today?
7. **Egress control (#8)**: is it worth a component of its own, or are "no secrets, a narrow token,
   a ruleset" enough for the repositories in question?
8. **Web Push for B**: build it with B, or only if B turns out to be tiresome?
