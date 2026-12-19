# Drydock without docker-in-docker

*An exploration, not a plan of record. The question: what if workspaces could no longer run
docker-in-docker? What would that close, what would it leave open, and what do repositories that
rely on it use instead? Nothing here is built. Claims read from Drydock's code cite the file.
Claims about other projects are marked **unverified** where they were not checked for this
document.*

Reads with: [overall design](../overall/drydock-design.md) §6 (*What a configuration may ask of the
host*, *What approval means — honestly*, *The docker guard*), §9.3 and §13; the
[rootless-docker exploration](../rootless-docker/rootless-docker-design.md) and its reopening for a
hostile agent (`rootless-docker/reopened-hostile-agent.md`); the prompt-injection exploration
(`prompt-injection/prompt-injection-design.md`), whose trust tier and GitHub ruleset this doc builds on. Those two were written in parallel and may
still be in review when this is read.

---

## 1. Why ask

Docker-in-docker needs an approved `privileged`, and an approved `privileged` container *is* root on
the host (§6, *What approval means*). Under the threat this round of security work starts from, a
prompt-injected agent in a workspace of a public repository, that is the one route to the host
that needs **no exploit**:

- An agent in the privileged workspace reaches the host directly.
- An agent in *any other* workspace reaches it too, because every workspace signs in to one
  Anthropic account, and one workspace's login can take over another's session and prompt its
  agent (§7.1, per-workspace-claude decision 15).

The host holds the App private key and the secrets master key, the assets the owner ranked first
when the rootless-docker exploration was declined. The other routes to them (an approved
`initializeCommand`, bind mount or Compose setup; the operator's VS Code attached to a workspace)
are each the operator's choice or an exploit away. `privileged` is the one that many of the owner's
repositories ask for routinely, mostly for integration testing.

## 2. What removing it buys, and what it leaves

**Closed.** The route to host root that needs no exploit. Without `privileged`, leaving a container
takes a kernel or container-runtime bug. That is a real bar for a prompt-injected agent, which has
whatever exploit the attacker's text can talk it into writing, and no more.

**Still open:**

| Route | Why removal does not touch it | What does |
|---|---|---|
| Session takeover between workspaces | It goes through the Anthropic account, not Docker | A second account for untrusted repositories, or an inference-only credential (prompt-injection §3.4; Spike 12 measures the latter) |
| An approved `initializeCommand` or bind mount | Separate host-access fields, approved separately | Never approving them for untrusted repositories |
| **An approved Compose setup** | §3 below: under a hostile agent it is as wide as `privileged` | The fix in §3 |
| The operator's VS Code attached to a workspace | Its code can run on the laptop (Spike 05 #5) | No VS Code attach for untrusted workspaces (prompt-injection mitigation 6) |
| Integration tests moved to CI | The agent's code now runs there | §5's rules |
| A container-escape bug | Not a configuration question | Sysbox, gVisor or a VM (the rootless-docker reopening's Spike 07) |

## 3. The Compose gap

Compose is the obvious replacement for the most common use of docker-in-docker (§4), so it has to
hold. As built, it does not hold against a hostile agent:

- The host-access subset records `dockerComposeFile`, `service` and `runServices` **as values**:
  the list of file names, not their contents (`internal/container/policy.go`, the `default` case of
  the subset; design §6's table: "Drydock reads none of it, so the approval is of the Compose setup
  as a whole").
- Once a repository's Compose setup is approved, the docker guard passes **every** `docker compose`
  command unchecked (`internal/dockerguard/check.go`, `compose`).
- The Compose files live in the clone, which the container mounts read-write.

So an agent in an approved Compose workspace can add `privileged: true`, a bind mount of `/`, or
`network_mode: host` to a service, and the next start or rebuild runs it with no new approval. The
design accepts this today because the approval is "of the setup as a whole" and repositories are
trusted. Under a hostile agent, **an approved Compose setup is an approved `privileged`**, and
moving repositories from docker-in-docker to Compose sidecars would move the hole, not close it.

**The fix, if Compose becomes the standard path:** treat the resolved Compose configuration as
step 3 already treats the merged `devcontainer.json`.

1. At step 3, with the containers stopped, run `docker compose config` (through the guard, which
   already allows it without approval) to get the resolved, merged model of every Compose file.
2. Compute a host-access subset of it by allowlist, per service: `privileged`, `cap_add`,
   `security_opt`, `devices`, bind-mount `volumes`, `network_mode`/`pid`/`ipc` other than the
   project's own, `userns_mode`, `build` contexts outside the clone, `extra_hosts`, and any key not
   known. An unprivileged `postgres:16` with a named volume and a port produces an empty subset.
3. Approve that subset exactly as `devcontainer.json`'s is approved: the same value, or fewer
   elements. A change outside it stops the run at `needs_approval`.
4. Hold `docker compose up` to it. The guard cannot read a Compose file from argv, so either the
   guard runs `config` itself and compares it with the approved model before passing `up`, or
   Drydock writes the resolved model to the guard's directory, which no container sees, and passes
   it with `-f` in place of the repository's files. The second is closer to how the guard already
   works and leaves no window between check and run. It needs measuring against the devcontainer
   CLI's own Compose argv (`test/fixtures/devcontainer/docker-argv-*.jsonl` records one).

The work is real but bounded, and it would also close the gap for repositories that use Compose
today, whatever happens to docker-in-docker. Until it lands, an untrusted repository should get no
Compose approval either.

## 4. What docker-in-docker is used for, and what replaces it

| Use | Common replacement | Where the daemon runs, and what that isolates |
|---|---|---|
| **Services for tests** (Postgres, Redis, a message queue) | **Compose sidecars**: `dockerComposeFile` in `devcontainer.json`, the dev container one service among them, tests reaching `db:5432` | Unprivileged containers on Drydock's own daemon. Safe once §3 lands. |
| **Testcontainers** (tests that start their own containers) | Testcontainers needs *a* Docker API, not a local one: (a) a remote Docker host, such as a disposable VM per workspace or per tier, reached by `DOCKER_HOST`; (b) Testcontainers Cloud, Docker's hosted service (**unverified**: current terms and pricing); (c) run those tests in CI (§5) | A remote daemon is root on *its* machine, not the dev server. One remote daemon shared by several workspaces is a meeting point between them, the way the host's daemon is today. |
| **Building images** | Rootless BuildKit or buildah. Kaniko is reported archived by Google, with forks maintained elsewhere (**unverified**). | All of these want user namespaces. The rootless-docker reopening measured that on this host's kernel, creating one in a container needs `CAP_SYS_ADMIN` and unconfined seccomp and AppArmor, which is most of `privileged`. So building in the workspace may not be available at all; build in CI. |
| **A whole stack** under `docker compose up` | Compose sidecars, or CI | As above |
| **Kubernetes in a container** (kind, k3d), and Drydock's own container tier | No unprivileged substitute | A trusted tier that keeps `privileged`, a VM, or CI |

The common thread: the services a test needs can be declared and run beside the workspace, and
what needs a Docker daemon *inside* the test belongs on a machine where root costs nothing.

## 5. Integration tests in CI

GitHub-hosted runners are disposable VMs, so Docker as root there is the best isolation available
for nothing. The loop: the agent pushes a `drydock/…` branch, a workflow runs the integration
tests, and the agent reads the result with `gh run watch` or `gh run view --log-failed`. That needs
`actions: read` only.

**Costs.** Minutes per round trip instead of seconds, which suits integration tests and not a tight
edit-test loop; the usual split keeps unit tests in the workspace. Actions minutes are free for
public repositories and metered for private ones.

**The catch: the tests are the agent's code, and they run in CI.** The bot pushes branches inside
the repository, not from a fork, so workflows on those branches get the repository's secrets. A
hijacked agent can edit a test to print a secret into the log. The rules that make CI safe:

1. **The workflow that runs on `drydock/**` holds no secret** and has `permissions: contents: read`.
2. **Publishing and deploy secrets live in GitHub environments restricted to `main`**, as the
   prompt-injection exploration's ruleset recommends.
3. **Untrusted workspaces' tokens leave out `workflows`.** The App holds `workflows: write` today
   (design §9.3), which it needs to push any change under `.github/workflows/`. A push event runs
   the workflow files at the pushed commit, so with that permission the agent can rewrite the
   workflow on its own branch and give it whatever the repository's secrets and the job's
   `permissions:` allow. Rules 1 and 2 still hold the line if every secret lives in an environment
   restricted to `main`. The narrower fix is in the broker: GitHub lets an installation-token request
   ask for fewer permissions than the App holds, so the broker can mint tokens without `workflows`
   for untrusted repositories. A push that touches a workflow file is then rejected. The prompt-injection
   exploration also proposes dropping `actions: write` for them.
4. **No self-hosted runner on the dev server.** It would put the agent's code back on the host as a
   Docker user and undo the point.

## 6. Recommendation

Make it a **trust-tier decision, not a global one**:

- **Untrusted tier** (public repositories, per the prompt-injection exploration's tier): no
  `privileged`, ever. Services as Compose sidecars once §3 lands, and no Compose approval before it.
  Anything that needs a real daemon goes to CI under §5's rules.
- **Trusted tier** (the owner's private repositories): docker-in-docker stays as it is, or moves to
  the VM tier the rootless-docker reopening proposes if the host's keys should be out of reach there
  too.

**This changes the rootless-docker reopening's conclusion.** It recommends a second Drydock in a VM
for public repositories because of two routes to the host: an escape from an approved `privileged`
container, and session takeover into one. If untrusted repositories never get `privileged`, the
first route is gone for them, and the second is what the separate Anthropic account or Spike 12's
inference-only credential addresses on its own. The VM tier may then be unnecessary; what it would
still buy is protection from a container-escape bug.

**Smallest first steps:**

1. Inventory what each repository uses docker-in-docker for, against §4's table. That decides how
   much is a configuration change and how much moves to CI.
2. Design and build §3's Compose approval. It closes a gap that exists today, independent of the
   rest.
3. For one repository that uses Testcontainers or image builds, move its integration job to CI with
   §5's rules, and measure the round trip the agent sees.

## 7. Open questions for the owner

1. What do your repositories use docker-in-docker for: services, Testcontainers, image builds,
   Kubernetes, or Drydock-like container tests?
2. Is the CI round trip acceptable for the agent's integration loop, or does some of it have to
   stay in the workspace?
3. Should §3's Compose approval be built now, for repositories that use Compose today, ahead of any
   tier work?
4. For Testcontainers that must stay local, is a disposable remote Docker host (a VM per tier, or
   per workspace) worth running, or is CI enough?
5. Does the trusted tier keep docker-in-docker on the host, or should it also move?
