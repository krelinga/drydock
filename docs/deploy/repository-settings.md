# Repository settings

Drydock depends on some GitHub repository settings that it cannot set itself. The App deliberately
has no `administration: write` permission. This page lists each setting: its value, why it matters, what
goes wrong if it changes, and a command that shows its current value.

Most of these fail **silently**. A missing rule looks fine until the day an agent does the thing it
was meant to stop. So "If wrong" says whether you would notice.

- [1. Every repository Drydock works on](#1-every-repository-drydock-works-on)
- [2. This repository](#2-this-repository)
- [3. Proposed, not decided](#3-proposed-not-decided)

**Reading the checks.** A command marked *(owner)* needs your own `gh` login. The App's token, and
so a workspace's `gh`, gets `403 Resource not accessible by integration` for it (measured). The
others work from a workspace too. Replace `<owner>/<repo>` with the repository.

---

## 1. Every repository Drydock works on

### 1.1 Squash merge only

- **Value:** *Settings → General → Pull Requests*: only *Allow squash merging* is on.
- **Why:** to resolve a conflict, an agent merges the base branch into its own branch and never
  rebases ([#300](https://github.com/krelinga/drydock/issues/300)). A squash merge keeps those merge
  commits out of the base branch's history, so merging costs nothing over rebasing.
- **If wrong:** a merge commit brings the agent's "merge main into drydock/…" commits into the base
  branch's history. Nothing breaks, but the history gets noisy. You would notice in `git log`.
- **Check:** `gh api repos/<owner>/<repo> -q '{allow_squash_merge,allow_merge_commit,allow_rebase_merge}'`

### 1.2 Auto-merge off

- **Value:** *Settings → General → Pull Requests*: *Allow auto-merge* is off.
- **Why:** only a person merges. With auto-merge allowed, the bot's `pull_requests: write` token can
  turn it on for its own PR (`gh pr merge --auto`), and the PR merges once checks pass, with nobody
  looking (inferred). [§3.1](#31-a-required-approval-on-the-default-branch) closes the same gap more
  thoroughly.
- **If wrong:** silent until an agent uses it.
- **Check:** `gh api repos/<owner>/<repo> -q .allow_auto_merge` prints `false`.

### 1.3 The default branch: a ruleset requiring a pull request

- **Value:** a ruleset on the default branch with *Restrict deletions*, *Block force pushes* and
  *Require a pull request before merging*. The App is not in its bypass list.
- **Why:** the workspace's token holds `contents: write`. Without *Require a pull request*, an agent
  can push straight to the default branch. The Feature's pre-push hook, which keeps pushes under
  `drydock/`, is a convention, not a control: `git -c core.hooksPath=/dev/null` and the REST API
  both skip it.
- **If wrong:** silent. The agent's push to the default branch succeeds.
- **Check:** `gh api repos/<owner>/<repo>/rules/branches/main -q '[.[].type]'` includes
  `deletion`, `non_fast_forward` and `pull_request`. Use the default branch's name in place of
  `main`.

### 1.4 `drydock/**`: no force-push

- **Value:** the ruleset in [`rulesets/drydock-branches.json`](rulesets/drydock-branches.json):
  *Block force pushes* on `refs/heads/drydock/**`, with no bypass.
- **Why:** agents never force-push; they merge the base branch in to resolve a conflict
  ([#300](https://github.com/krelinga/drydock/issues/300)). This rule turns that instruction into a
  control. Every workspace of a repository shares the App's bot identity, so each one's token can
  push to every `drydock/` branch, not only its own. A force-push can erase commits that exist only
  on GitHub, such as a review suggestion you accepted, or another workspace's work.
- **Deletion is deliberately not blocked.** *Automatically delete head branches* deletes a PR's
  branch at merge, and a deleted PR branch can be restored from the PR page. Erased commits have no
  such button.
- **If wrong:** silent until an agent overwrites something.
- **Apply** *(owner)*:
  `gh api -X POST repos/<owner>/<repo>/rulesets --input docs/deploy/rulesets/drydock-branches.json`
- **Check:** `gh api repos/<owner>/<repo>/rulesets -q '.[].name'` lists `drydock-branches`.
  `gh api repos/<owner>/<repo>/rules/branches/drydock/x -q '[.[].type]'` includes
  `non_fast_forward`.

### 1.5 Public repositories: interaction limits on

- **Value:** *Settings → Moderation options → Interaction limits*, limited to prior contributors or
  collaborators.
- **Why:** agents run the PR automation on every repository, public ones included, and read CI
  output and PR comments as they work ([#300](https://github.com/krelinga/drydock/issues/300)).
  Until the prompt-injection trust tier exists, this setting is what keeps strangers' text away from
  them. Two cheaper guards stay in place anyway:
  - the PR monitor passes no comment bodies;
  - the agent acts only on comments whose `author_association` is OWNER, MEMBER or COLLABORATOR.
- **Interaction limits expire**, after six months at most. Re-set them before they lapse.
- **If wrong:** silent. Once a limit lapses, anyone can comment again and nothing tells you. The
  bot can comment whatever the limit (prompt-injection exploration, §1.2).
- **Check** *(owner)*: `gh api repos/<owner>/<repo>/interaction-limits -q '{limit,expires_at}'`

---

## 2. This repository

### 2.1 The `main` ruleset's required checks

- **Value:** the `main` ruleset requires `go`, `web`, `installer`, `conventional`, `contract`,
  `browser` and `feature` from GitHub Actions. *Require branches to be up to date* is off.
- **Why:** these are the jobs a release is held to. The Go suite is a composite action
  (`.github/actions/go-suite`), not a reusable workflow, because a reusable workflow would change
  the check's name from `go`. "Up to date" is off because it would send every open PR back to its
  agent at each merge to `main` ([#300](https://github.com/krelinga/drydock/issues/300)).
- **If wrong:** a renamed job never reports, so every PR waits forever (loud). A check dropped from
  the list lets a PR merge with that job red (silent).
- **Check:** `gh api repos/krelinga/drydock/rulesets -q '.[].id'`, then
  `gh api repos/krelinga/drydock/rulesets/<id> -q '.rules[] | select(.type=="required_status_checks") | [.parameters.required_status_checks[].context]'`

### 2.2 Squash commits take the PR's title

- **Value:** *Settings → General → Pull Requests → Allow squash merging → Default commit message*:
  *Pull request title and description* (`squash_merge_commit_title: PR_TITLE`).
- **Why:** release-please reads commit subjects on `main`, and `pr-title.yml` checks only the PR
  title. Under GitHub's *Default message*, a one-commit PR is squashed with its commit's subject,
  which nothing checks.
- **If wrong:** silent. A one-commit PR whose commit subject is not a conventional commit cuts no
  release, or the wrong one.
- **Check:** `gh api repos/krelinga/drydock -q .squash_merge_commit_title` prints `PR_TITLE`.

### 2.3 Actions may create and approve pull requests

- **Value:** *Settings → Actions → General → Workflow permissions*: *Allow GitHub Actions to
  create and approve pull requests* is on.
- **Why:** release-please opens its release PR with `GITHUB_TOKEN`.
- **If wrong:** the release-please job fails (loud).
- **Check** *(owner)*:
  `gh api repos/krelinga/drydock/actions/permissions/workflow -q .can_approve_pull_request_reviews`

### 2.4 The GitHub contract tests' App and testbeds

- **Value:**
  - the secret `DRYDOCK_DEV_APP_KEY` and the variable `DRYDOCK_DEV_APP_ID` are set;
  - the dev App `krelinga-drydock-dev` is installed on `krelinga/drydock-testbed-a` and `-b` only,
    both private;
  - the dev App holds `administration: read` and lacks `administration: write`.
- **Why:** `github-live.yml` runs the `TestContract*` functions against the real App. The scoping
  tests prove that a token reaches only its own repository, which only means something while the
  others are private. The missing permission pins a refusal live.
- **If wrong:** a missing secret or variable fails the job (loud). A testbed made public, or an
  extra installation, leaves the scoping tests passing without testing anything (silent). The
  App's permissions are asserted against `GET /app` (`githubtest.DevAppPermissions()`), so a
  change there fails the job.
- **Check** *(owner)*: `gh secret list -R krelinga/drydock`, `gh variable list -R krelinga/drydock`.
  Anyone: `gh repo view krelinga/drydock-testbed-a --json visibility`, and the same for `-b`.

---

## 3. Proposed, not decided

These come from the design explorations. They are listed here so the decision has a place to land.
Once one is decided, it moves into [§1](#1-every-repository-drydock-works-on) or is deleted.

### 3.1 A required approval on the default branch

The `main` ruleset here requires a pull request but **no approving review**
(`required_approving_review_count: 0`). A pull request with green checks can therefore be merged by
anyone with `contents: write`, the App's token included (inferred: a merge needs `contents` and
`pull_requests` write, and the token has both). "Never merge" is then only an instruction to the
agent. Requiring one approval, with the App out of the bypass list, makes it a control: the App
cannot approve its own PR (overall design §9.4).

The cost is your own hand-written PRs, which you cannot approve yourself. A bypass for the
repository admin role, set to pull requests only, covers them.

### 3.2 The App may update only `drydock/**`

The prompt-injection exploration's first mitigation: a ruleset restricting updates on every branch
but `drydock/**`. release-please's branch and any other automation need bypass entries.

### 3.3 Publishing and deploy secrets in environments limited to the default branch

The rule that keeps CI safe for agents' branches
([without-dind §5](../design/without-dind/without-dind-design.md#5-integration-tests-in-ci), rule 2). A workflow on a
`drydock/` branch then cannot read the secrets, even after rewriting itself.

### 3.4 What the PR automation adds

The review-request workflow and the `needs-human` label from
[#300](https://github.com/krelinga/drydock/issues/300), once built.
