# Reopened: docker-in-docker when the agent is hostile

*An exploration, not a plan of record. It is a companion to
[Drydock on non-root Docker](rootless-docker-design.md), which was **declined for now** and named its
own trigger for reopening: "if a repository needs docker-in-docker and its approved `privileged`
becomes a real concern". This document re-weighs that analysis. It does not repeat it: sections cited
as "R§n" are that document's. Nothing here is built.*

*Claims marked **measured** were run for this document (§6 lists how). Claims marked **unmeasured**
come from reading code or vendor documentation. Project status was checked against vendor pages in
December 2026, and each claim cites its source.*

Reads with: R§1 (the H1/H2/H3 holes), R§2.5 (the comparison table), overall design §6 (*What approval
means*, *The docker guard*), §13 (*The threat model*), §13.4 and §10.4, and per-workspace-claude
decision 15.

---

## Why it is reopened

The owner declined R because **GitHub access and the secrets** mattered most, and none of R's
options protects them from a compromised *Drydock*. That reasoning still holds for Drydock itself.
What has changed is the starting point of the attack. The owner now wants to run Drydock on
**public repositories**, where strangers can file issues, open pull requests and leave comments, and
an agent may well read them (§10.4 already says it will). So a **prompt-injected agent** is now a
realistic starting state, not a hypothetical one.

That agent starts *inside a container*, not inside Drydock. From a container, R's options are exactly
what stands between it and the host, and **the host holds the App private key and the secrets master
key**. In other words, the assets the owner chose to protect are now behind the boundary R was about.
R's own summary says it: the biggest hole is an approved `privileged`, which is host root with no
exploit needed (R§1, H1).

---

## 1. The threat, restated

**Starting state:** an agent in a workspace container follows instructions planted in an issue, a
pull request or a comment. It has whatever its workspace has: the clone, its broker socket (so its
own repository's token), its granted secrets, its Claude login. It also has root in the container if
it wants it: the remote user has `sudo`.

**What it is after, in order of value:**

| Asset | Where it lives | Why it matters |
|---|---|---|
| The App private key and the secrets master key | `/etc/drydock`, `0400 drydock` on the host | Every repository in the installation, every secret |
| Other workspaces | The same daemon. Their broker sockets, clones and running agents. | Their repositories' tokens and their secrets |
| The host | Everything else on the dev server: the owner's home directory, SSH keys, other services | Not Drydock's, but the owner's |
| Its own workspace | Already held | Its own repository's token and secrets. §10.4 accepts this: **no option here changes it.** |

**How it gets further, today:**

1. **Through an approved `privileged`** (H1). If its own workspace is docker-in-docker, it is host
   root with no bug needed: mount the host disk, read `/etc/drydock`. The approval card says so
   (`PRIVILEGED_SENTENCE`, `web/src/core/lib/approval.ts`).
2. **Through the shared Anthropic account.** Every workspace signs in to the same account, so one
   workspace's login can take over another's app session and prompt its agent (per-workspace-claude
   decision 15; Spike 11 2.5–2.9; overall §13, *The threat model*). **So a hostile agent in a
   workspace that has no host access reaches a privileged workspace by asking its agent.** This is the
   meeting point with the parallel prompt-injection exploration, and it decides much of what follows.
3. **Through a container escape** (H2). A runc or kernel bug lands as host root.
4. **Through the operator's attached VS Code** (overall §6, *Opening a workspace in VS Code*;
   Spike 05 #5), and through Docker's default bridge to other workspaces' open ports.

Step 2 means **the trust boundary that matters is "everything signed in to one Anthropic account on
one host", not "one container"**. Any option that only changes how the *untrusted* repository's
container runs leaves step 2 open: the injected agent asks a trusted docker-in-docker workspace to do
it. Two things close step 2: a different account for the untrusted workspaces, or no workspace on
that host whose escape is free.

---

## 2. What each option stops

"Zero-exploit" means no bug is needed. "One kernel bug" means the attacker needs a Linux local
privilege escalation reachable from where it stands.

| Option | Host root from a DinD workspace | Keys | Other workspaces and their broker sockets | Step 2 (the account bridge) | Drydock code |
|---|---|---|---|---|---|
| Today (`privileged` on runc) | **Zero-exploit** | Reached | Reached | Open | — |
| Rootless Docker, Drydock's uid (R§2.1a) | One kernel bug | **Reached on escape**: the escapee *is* the key's owner | Reached | Open | Largest (R§4) |
| Rootless Docker, dedicated uid (R§2.1b) | One kernel bug | Not reached without a second bug | **Reached**: the escapee owns the daemon, so every running workspace's socket. Daemon output becomes hostile input to Drydock. | Open | Larger still |
| Sysbox for approved `privileged` (R§2.4) | One kernel bug, or a Sysbox bug | Not reached without one | Escape from one Sysbox container reaches the other Sysbox ones (CE's common mapping) | Open, but it leads to an unprivileged uid, not root | ~1.8–2.4k lines, and the guard grows a rewrite (R§3.6) |
| Sysbox as default (R§6 phase C) | As above, for every workspace | As above | As above, for all of them | As above | +0.4–0.6k |
| Rootless dockerd inside an unprivileged container (§3.4) | — | — | — | — | Not workable on this kernel (measured) |
| gVisor (`runsc`) for DinD workspaces (§3.5) | A gVisor bug, then a kernel bug | Not reached without them | Not reached without them | Open, leads to the sandbox | Guard rewrite plus discovery breaks |
| Kata or a microVM per workspace (§3.6) | A hypervisor escape | Not reached without one | Not reached without one | Open, leads to the VM | Unknown, likely large |
| **A separate VM, with its own Drydock, for untrusted repositories** (§3.7) | Root **on the VM**: zero-exploit there, a hypervisor escape for the host | **The host's keys: not reached.** The VM's own App key: reached. | The host's: not reached. The other untrusted ones: reached. | **Closed**, with a separate Anthropic account | **None** (deployment and docs) |
| Refuse `privileged` for untrusted repos (§3.8) | Unchanged for trusted DinD workspaces | Reached through step 2 | Reached through step 2 | **Open**: this is why it fails alone | Small |

---

## 3. The options, re-weighed

### 3.1 Rootless Docker for the whole daemon (the owner's suggestion)

"Run Docker as a non-root user on the host" is R§2.1. Under the new weighting it does worse than
R thought:

- **The same-uid form (a) is no better than today for the keys.** An escape lands as `drydock`, which
  owns `/etc/drydock/*.pem` and `secrets.key`. Under the old model that was "parity". Under the new
  one it is the whole question. The keys are what a hostile agent wants, and rootless (a) hands them
  over on the first escape.
- **The dedicated-uid form (b)** keeps the keys out of reach, and is R's strongest result. But an
  escapee owns the daemon, and so every running workspace and every running workspace's broker
  socket. Every parser of daemon output (`devcontainer up`'s JSON, `inspect`, `State.Pid`,
  `container.Address`) becomes part of the boundary that keeps the keys in, and none was written to
  that standard (R§2.1b).
- **Neither form takes away step 2.** The account bridge is untouched.
- **What breaks, concretely**, all from R§3:
  - **The clone's ownership.** Host `drydock` is not container `drydock`. The CLI's
    `updateRemoteUserUID` assumes it is (R§3.1). Rootless Docker has no `keep-id`. Fixing it means
    helper containers for every host-side read and write of the clone, plus a CLI lockfile write that
    may fail `up` (unmeasured).
  - **The broker socket.** `/run` is copied up by RootlessKit, so `/run/drydock/sock` must move
    (R§3.2), losing the tmpfs-at-reboot property.
  - **The preview dial.** Container IPs live inside RootlessKit's network namespace. Docker's
    troubleshooting page still says so in December 2026. So the proxy needs a `setns` dialer or a relay
    (R§3.4). This is the largest single change.
  - **Port discovery's `/proc/<pid>/net` read.** It probably still works: host PIDs, since RootlessKit
    has no PID namespace (unmeasured, R§3.4).
  - **VS Code attach.** The SSH user becomes the daemon's uid. Under (a) that means the keys (R§3.9).
  - **The installer.** An AppArmor profile for `rootlesskit` (still required on Ubuntu 24.04), subuid
    ranges, linger or `Delegate=`, and the `docker` group removed (R§3.10).
- **What aged.** Docker 29.5 (May 2026) made gvisor-tap-vsock the default rootless network driver
  and stopped packaging slirp4netns. 29.8 (September 2026) added RootlessKit 3.1's `pesto` port
  driver. Engine 29.10.2 (2026-12-10) ships RootlessKit 3.4. None of this changes R's findings: the
  container IP is still not reachable from the host
  ([release notes](https://docs.docker.com/engine/release-notes/29/),
  [troubleshooting](https://docs.docker.com/engine/security/rootless/troubleshoot/)). Docker 29's CLI
  still offers no ID-mapped bind mount. Measured here: `--mount …,idmap=…` is refused by the 29.8.2
  CLI, though the daemon's runc reports `mountExtensions.idmap.enabled: true`.

**Verdict: not the answer to this question.** It is the most expensive option. In form (a) it fails
the very asset that motivates reopening. In both forms it does nothing about step 2. R's reason to
keep it, H3 (a compromised *Drydock* should not be host root), is unchanged and still deferred.

### 3.2 Sysbox for approved `privileged`

R's recommendation (R§2.4, R§3.6, R§3.7). Under the new weighting:

- **It closes the zero-exploit hole for every DinD workspace on the host**, whichever agent ends up
  driving it. That matters because of step 2: it is the one same-host option that makes "ask the
  privileged workspace's agent" lead to an unprivileged uid instead of root.
- **"One kernel bug" is weaker against a hostile agent than it sounds.** Sysbox's inner dockerd runs
  with every capability *inside a user namespace*. That is exactly the kernel attack surface Ubuntu
  restricts unprivileged user namespaces to hide (`kernel.apparmor_restrict_unprivileged_userns=1`,
  measured on this devcontainer's host), the surface behind the run of nf_tables-style local
  privilege escalations. An agent with Internet access and time is a plausible user of a public
  exploit on an unpatched kernel. So **Sysbox makes host root cost a kernel exploit, and the
  operator's patch cadence decides how much that costs**.
- **Sysbox itself is attack surface.** v0.7.2 (November 2026) fixed several container-to-host
  advisories: read-only bind mounts made writable through `mount_setattr(2)`, and host files reached
  through symlinks during special-volume sync
  ([v0.7.2 release](https://github.com/nestybox/sysbox/releases/tag/v0.7.2)). That is evidence of
  active maintenance, with four releases in 2026, and also of real bugs. The CE uid mapping is still
  common to all containers ([security.md](https://github.com/nestybox/sysbox/blob/master/docs/user-guide/security.md)).
- **Kernel requirement, corrected.** Sysbox's `distro-compat.md` says shiftfs is unneeded from 5.19.
  Ubuntu 24.04 needs 6.8+. R's "6.3" is Docker Desktop's Enhanced Container Isolation minimum, not
  Sysbox's ([ECI docs](https://docs.docker.com/enterprise/security/hardened-desktop/enhanced-container-isolation/)).
  Take 5.19 and 6.8+ for Ubuntu 24.04.
- **The docker-in-docker Feature is still the crux.** Feature 4.1.4 still declares
  `"privileged": true` and has no Sysbox or rootless option
  ([devcontainer-feature.json](https://github.com/devcontainers/features/blob/main/src/docker-in-docker/devcontainer-feature.json)).
  One community report has its daemon failing to start under Sysbox (unconfirmed; it may not have
  removed `privileged`). Coder documents Sysbox as its supported route to Docker in a workspace
  without `privileged`. That is evidence that the shape works, not that this Feature does. Still
  **unmeasured** (R P8).
- **A conflict with the design that R predates.** Overall §13's control table says the docker guard
  is to be **"kept as built, do not extend"**. R's swap of `--privileged` for `--runtime=sysbox-runc`
  is exactly an extension, and of a new kind: substitutive, not additive (R§3.6). There is a way
  round it that keeps the guard a filter. Make Sysbox the daemon's `default-runtime`, never approve
  `privileged`, and have DinD repositories use a **privileged-free DinD Feature** (a Drydock-maintained
  fork, or an option in Drydock's own Feature). The guard then only refuses `--privileged`, which it
  already knows how to do. The cost moves to the repositories: each DinD repository changes one line
  of `devcontainer.json`, which a public repository Drydock does not own may not accept. This is an
  owner decision (§5, Q4).
- **It does nothing about the account bridge** beyond defusing where it leads. A hostile agent can
  still prompt every other workspace's agent and use their broker sockets and secrets.

### 3.3 Sysbox as the default runtime

R§6 phase C. With a hostile agent, H2 (a runc escape bug from *any* workspace) matters more, and
default-on closes it for the host. The common CE mapping means workspaces are not protected from each
other, but step 2 already makes them one trust domain, so that costs nothing new. If Sysbox is adopted
at all, the filter-only variant in §3.2 *is* default-on. The two collapse into one design.

### 3.4 Rootless dockerd *inside* an unprivileged container

The idea: the outer container gets no `privileged`, and the inner Docker runs rootless in a user
namespace the container creates for itself.

**Measured: not workable on this kernel without a dangerous capability.** In this devcontainer's
nested daemon (kernel 6.8.0, `apparmor_restrict_unprivileged_userns=1`), `unshare -Ur` inside a
container fails:

- with Docker's defaults, as root and as uid 1000;
- with `seccomp=unconfined` and `apparmor=unconfined`;
- with `systempaths=unconfined` added;
- as uid 1000 under `--privileged`.

It succeeds **only** with `--cap-add SYS_ADMIN` plus unconfined seccomp and AppArmor, which is most
of `privileged`, and `CAP_SYS_ADMIN` in the host's user namespace is a well-known escape on its own.
Docker's own `docker:dind-rootless` image still requires `--privileged` on the outer container "for
disabling seccomp, AppArmor, and mount masks"
([rootless tips](https://docs.docker.com/engine/security/rootless/tips/)).

Rootless Podman-in-Docker is the same story: Red Hat's recipe needs `seccomp=unconfined` under Docker
and `/dev/fuse` ([Red Hat](https://www.redhat.com/en/blog/podman-inside-container)). It also hits the
same user-namespace restriction here (unmeasured for Podman specifically).

**Verdict: drop it.** It needs the host's AppArmor restriction relaxed, which is a host-wide weakening
aimed at this same class of kernel bug.

### 3.5 gVisor (`runsc`) for docker-in-docker workspaces

New since R. gVisor documents **Docker-in-gVisor** as supported for Docker 27, 28 and 29
([tutorial](https://gvisor.dev/docs/tutorials/docker-in-gvisor/)). The systrap platform, the default
since 2023, needs no KVM.

- **Strength.** The workspace's syscalls go to gVisor's user-space kernel (the Sentry), not the host
  kernel. Reaching the host needs a Sentry bug and then an escape from its seccomp jail. Against a
  hostile agent that is a much better boundary than a user namespace.
- **Costs, all unmeasured on Drydock:**
  - The outer container runs with `--cap-add all --security-opt seccomp=unconfined`. gVisor holds
    those capabilities inside its own kernel, never the host's, but the **guard must approve that
    argv**. That is a guard extension, the same conflict as §3.2.
  - runsc needs `--net-raw`, and for Docker 28+ `--allow-packet-socket-write`, which "allows sandboxed
    code to craft arbitrary network packets" onto the bridge. Other workspaces are on that bridge.
  - Inner containers must use `--network=host`. The inner dockerd runs `--iptables=false`. Docker 29
    inside needs a tmpfs `/var/lib/docker` or the classic snapshotter. **The devcontainers DinD
    Feature does none of this**, so a gVisor workspace needs its own DinD setup.
  - **Port discovery very likely breaks.** gVisor's netstack lives inside the Sentry, so the host's
    `/proc/<pid>/net/tcp` for the sandbox PID should show none of the workspace's listeners. That is
    inferred from gVisor's networking docs, not measured. `container.Listeners` would see an empty
    list, and PF §11's "never look like an empty list" rule would need a `limited` state for such
    containers. The preview *dial* to the container IP should still work.
  - Performance. Syscall-heavy builds run slower under gVisor (unmeasured here).
- **Verdict:** a serious candidate for the DinD workspaces themselves, stronger than Sysbox, at a
  higher compatibility cost. Worth a mode in the spike (§4.2).

### 3.6 Kata Containers or a microVM per workspace

- **Kata** runs each container in a lightweight VM. Docker has supported it since 22.06 through
  `--runtime io.containerd.kata.v2`, though the Kata project recommends nerdctl
  ([limitations](https://github.com/kata-containers/kata-containers/blob/main/docs/Limitations.md)).
  It needs **KVM**, and there is none in this devcontainer (measured: no `/dev/kvm`, no `vmx`/`svm`).
  Nested Docker inside Kata has mostly old or community evidence. Bind mounts go through virtio-fs,
  whose ownership semantics for the clone and the broker *socket* (a Unix socket over virtio-fs) are
  unmeasured and are R§3.1's and §3.2's questions all over again.
- **Docker Sandboxes** (launched January 2026) does exactly this for AI agents: a microVM per session
  with a private Docker daemon ([architecture](https://www.docker.com/blog/why-microvms-the-architecture-behind-docker-sandboxes/)).
  It is a Docker Desktop product, documented for macOS and Windows, not a runtime Drydock can drive on
  a Linux server (unconfirmed for Linux). It shows where the industry put this boundary. It is not an
  option for Drydock.
- **Firecracker or libkrun sandboxes** (E2B, microsandbox) are hosted or beta, and none speaks the
  devcontainer CLI.
- **Verdict:** the right boundary in principle, but per-workspace VMs under Docker are the
  least-trodden path here, and every bind mount Drydock relies on becomes a question. §3.7 gets the
  same boundary with none of those questions.

### 3.7 A separate VM for untrusted repositories, running its own Drydock

**Run a second Drydock in a VM on the dev server, for public repositories only:**

- its own GitHub App, installed only on those repositories;
- its own Anthropic account;
- its own secrets.

The host's Drydock keeps the owner's own repositories.

- **What it stops.** A hostile agent in the VM has root there at most, through an approved
  `privileged`. Docker-in-docker can stay exactly as it is. What it reaches is the VM's App key (the
  public repositories, where it could already push through its own token's repository), the VM's
  secrets (which the operator chooses to keep few), and the other untrusted workspaces. It does **not**
  reach the host's keys, the owner's repositories, the host's workspaces, or the owner's home directory
  without a hypervisor escape. **The account bridge is closed, because the two tiers sign in to
  different accounts.** It is the only option that closes step 2 and H1 for the host together.
- **What it costs Drydock: nothing in code.**
  - The installer already installs onto any systemd Ubuntu host.
  - The label prefix and database are per instance.
  - The preview domain is per instance, so a second registrable domain or subdomain is needed; the
    installer's same-site check applies.
  - The cost is in deployment and documentation: a runbook section, a second App registration, and
    the Ansible path.
- **What it costs the operator:**
  - Two UIs, at two origins.
  - The VS Code extension stores a token per origin (unmeasured whether it handles two comfortably).
  - **The Claude app shows one account at a time**, so handing a public-repo session from phone to
    laptop means switching accounts in the app. This is the same cost overall §7 already names for
    "a separate Anthropic account used only for Drydock", and the parallel exploration owns it.
  - The VM's resources come out of the server's.
  - The server must be able to run a VM (KVM; unknown for the real server).
- **What it needs to be honest about:**
  - **Network egress from the VM.** It sits on the LAN and can reach the host's Caddy (the login page,
    with its lockout) and anything else listening there. A firewall rule should allow only what
    workspaces need: the Internet, GitHub, Anthropic.
  - The VM's App key is still a single key for every public repository in that tier.
  - A hypervisor escape is the residual risk.
- **Within the VM, privileged DinD becomes an approval about the VM**, and the card's sentence
  ("root on the host") stays true of *that* host.

### 3.8 Refuse `privileged` for untrusted repositories

Cheap. It could be a per-repository "untrusted" mark that the approval gate refuses `privileged` for.
**Alone it fails, because of step 2.** The injected agent needs no `privileged` of its own: it asks the
agent in a trusted DinD workspace (this repository's own, for instance) through the shared account.
It also leaves H2 (a runc escape from the untrusted container) at host root.

It becomes meaningful only combined with a **separate Anthropic account** for the untrusted
workspaces on the same host. Per-workspace sign-in makes that mechanically possible today: *Sign in*
runs Claude Code's own login in the workspace, and nothing in Drydock checks which account it is
(unmeasured; decision 15 assumes one account). Even then, the untrusted workspace still shares the
host's daemon, kernel and default bridge with the owner's workspaces, and H2 is open. So this is
the same-host fallback if no VM is possible. It is weaker than §3.7 by exactly one runc bug.

### 3.9 Not options

- **docker-outside-of-docker**: the Feature is at 1.11.0 and bind-mounts the host's
  `/var/run/docker.sock`. Refused by §13.5: a Docker socket in a workspace is host root.
- **`userns-remap`**: refuses `privileged` (R§2.2, measured). Unchanged.
- **Incus/LXD nested containers** as the workspace layer: they hit the same AppArmor and idmap-size
  walls on Ubuntu 24.04 ([linuxcontainers forum](https://discuss.linuxcontainers.org/t/apparmor-breaking-nested-incus-on-ubuntu-noble/26353)),
  and they replace the devcontainer CLI. An Incus **VM** is a fine way to host §3.7's VM.

---

## 4. Recommendation

> **Since this was written:** [Drydock without docker-in-docker](../without-dind/without-dind-design.md)
> narrows the gap between §3.7 and §3.8. Its argument: if untrusted repositories never get
> `privileged` and their workspaces sign in to a separate Anthropic account, then on the same host
> the zero-exploit escape is gone for them and the account bridge (step 2) is closed. That is §3.8
> with its condition met. What §3.7 still buys over that is H2, protection from a runc or kernel
> escape, plus not sharing the host's daemon and default bridge.
>
> It also found a gap that §3.8 must cover: as built, an approved Compose setup is recorded as its
> file names, and the docker guard then passes every `docker compose` command. So against a hostile
> agent, an approved Compose setup is as wide as `privileged` (without-dind §3). The untrusted tier
> must be refused Compose approvals as well until that is fixed.
>
> So the choice below now turns on two things: whether one runc or kernel bug is worth a VM, and
> what the untrusted repositories use docker-in-docker for (without-dind §4). If none of them needs
> it, §3.8 with a separate account may be enough, and the VM becomes defence in depth rather than
> the main answer.

### 4.1 Recommended

1. **Put untrusted repositories in their own Drydock, in a VM, with their own GitHub App and their
   own Anthropic account** (§3.7). It is the only option that closes both the zero-exploit escape
   and the account bridge for the host's keys. It needs no Drydock code, and docker-in-docker keeps
   working unchanged inside it. Overall §13's model stays true *per instance*: each Drydock is one
   trust domain. The rule for the host becomes **"no workspace on the host reads strangers' input"**,
   and the VM is where such repositories go.
2. **Do not pursue rootless Docker for this** (§3.1). In its cheaper form it hands the keys to the
   first escape. In both forms it leaves the account bridge open. It costs the most.
3. **Keep Spike 07 as the next step for hardening the trusted host**, now second priority. Even the
   owner's own repositories read dependency READMEs and CI output (§10.4), and Sysbox (or gVisor) for
   DinD workspaces is defence in depth there. Its open design question changes: the substitutive
   guard rewrite (R§3.6) against the filter-only variant (§3.2), given §13's "do not extend the guard".

**Smallest first step: an owner-run trial of the VM tier, before any code.**

1. Create a VM on the dev server (KVM through libvirt, or an Incus VM).
2. Run the existing installer in it with a second dev App installed on one throwaway public repository
   (`krelinga/drydock-testbed-*` are private fixtures and must stay so, so use a new one).
3. Use a second Anthropic account.
4. Open a docker-in-docker workspace and approve `privileged`.
5. Measure three things:
   - that DinD works in the VM, which is expected because it is ordinary Docker;
   - that the VM cannot reach the host's Caddy or SSH once the firewall rule is in place, with a
     positive control: it can before the rule;
   - how the phone hand-off feels with two accounts.

   The third is the one that may kill the option, and the parallel exploration should run it with its
   own.

If the trial holds, the deliverable is a runbook section ("An untrusted tier") plus `test/ansible`
coverage. No Go changes.

### 4.2 Spike 07, refined

**Where it can run. Measured: not in this devcontainer.**

- Unprivileged user namespaces are blocked by the host's AppArmor sysctl (§3.4), so rootless modes
  cannot run.
- There is no `/dev/kvm` and no `vmx`/`svm`, so no Kata.
- Sysbox needs its daemons on the host kernel, and running it in a privileged container is
  unsupported (R§5.1).
- A gVisor trial inside a throwaway privileged `docker:dind` was **not run**. Fetching and registering
  `runsc` in a nested daemon was declined by this session's permission check. It needs an explicit
  go-ahead, or a disposable VM.

So R§5.1 stands: **a GitHub-hosted `ubuntu-24.04` runner via `workflow_dispatch`, or a scratch VM.**
Whether standard runners expose `/dev/kvm` is unmeasured.

**Changes to R§5.3's spec:**

- **Modes:** `rootful`, `sysbox`, **`gvisor`** (new), and **`kata`** only where `/dev/kvm` exists.
  Drop `remap`, `remap-keepid`, `rootless-self` and `rootless-dedicated` unless the owner wants rootless
  kept open after §3.1. R's measured `remap` findings stand as recorded.
- **Pins:** Sysbox v0.7.2 or newer, never older, for its late-2026 advisories. Docker 29.10.x. The
  docker-in-docker Feature at 4.1.4 or whatever is current, by digest. runsc pinned by release and
  SHA-512.
- **P5 rewritten.** The shared credential volume is gone (Drydock v0.27.0; each workspace has its own
  config volume), so the cross-runtime `mkdir` race between workspaces no longer exists. What remains:
  the owner of a `0600` file on the workspace's **own** volume as seen inside a Sysbox or gVisor
  container (`nobody` is red), and the `mkdir` race between two processes in one container.
- **P6 under `gvisor`:** expected FAIL for the host's `/proc/<pid>/net` read. Record what the host
  sees, and whether `docker exec … cat /proc/net/tcp6` inside the sandbox is a workable substitute.
- **P8 gains two variants:**
  - the CLI's real argv with the guard-style swap, as R specifies;
  - a **privileged-free DinD Feature** with no swap, which is §3.2's filter-only variant.

  Both report whether the inner `docker run hello-world` works and which inner storage driver it got.
- **New P13, a hostile-agent check list per mode.** As container root in the DinD workspace, each
  probe has a runc `--privileged` twin as its positive control (testing §4.1):
  - read a `0400` host canary standing in for `/etc/drydock`;
  - `mknod` and read, never write, the first sector of the host disk (R P9);
  - connect to a second workspace's broker socket path on the host;
  - write `release_agent` or a cgroup file outside the container's own cgroup.

  All are expected to be refused under `sysbox`, `gvisor` and `kata`, and allowed for the twin.
- **New P14, recorded and never exploited:** what kernel surface container root has. Can it create
  a user namespace, create an nf_tables table, or load an eBPF program? These are indicators of how
  much "one kernel bug" costs under each mode (§3.2), not a test of any exploit.
- **Name:** keep 07, as R's §8 Q8 settled.

---

## 5. Open questions for the owner

1. **Can the dev server run a VM** (KVM available; enough memory and disk to give a VM a share), and
   would you run a second Drydock in it for public repositories? This is the recommendation's
   precondition.
2. **Is a second Anthropic account acceptable** for public-repo workspaces, knowing the Claude app
   shows one account at a time, so phone-to-laptop hand-off for those sessions means switching
   accounts? (This is shared with the prompt-injection exploration, so decide it once.)
3. **A second GitHub App for the untrusted tier, installed only on public repositories?** Or the
   production App installed on fewer repositories, with the owner's own private ones moving to a new
   App? Either way, one App per tier.
4. **If Sysbox (or gVisor) is pursued for the trusted host, may the docker guard grow a substitutive
   rewrite**, against overall §13's "keep as built, do not extend"? Or do you prefer the filter-only
   variant, where `privileged` is never approved and DinD repositories switch to a privileged-free DinD
   Feature (§3.2)?
5. **Which public repositories need docker-in-docker at all?** If none, the VM tier could also refuse
   `privileged` (§3.8) as a belt, at no cost.
6. **May Spike 07 run on a GitHub-hosted runner**, and may an agent try gVisor inside a throwaway
   nested `docker:dind` in this devcontainer? That is a download and registration of `runsc` in the
   nested daemon only, never the host. This session's permission check declined it.
7. **How quickly is the server's kernel patched?** Under Sysbox or rootless, "one kernel bug" is the
   whole boundary, so the answer decides what those options are worth.

---

## 6. What was measured for this document, and how

These were run in this repository's devcontainer: kernel 6.8.0-147, cgroup v2, nested Docker 29.8.2
with runc 1.5.2. Containers were labelled `drydock-dindspike` and run `--rm`. The one image built
(`alpine:3.21` with `util-linux`) was removed afterwards.

- **Host sysctls.** `kernel.apparmor_restrict_unprivileged_userns=1` and
  `kernel.unprivileged_userns_clone=1`. `unshare -Ur` in the devcontainer fails writing `uid_map`.
- **`unshare -Ur id` in a container:**
  - Fails with Docker's defaults, as root and as uid 1000 (`unshare failed: Operation not
    permitted`).
  - Fails with `seccomp=unconfined,apparmor=unconfined`, as uid 1000 and as root, with `-pf
    --mount-proc` too, and with `systempaths=unconfined` added (`write failed /proc/self/uid_map`).
  - Fails under `--privileged --user 1000`.
  - Succeeds only with `--cap-add SYS_ADMIN` plus unconfined seccomp and AppArmor, as root.
- **ID-mapped mounts.** `docker run --mount type=bind,…,idmap=0:100000:65536` is refused by the
  29.8.2 CLI. `docker info` shows the runtime reporting `mountExtensions.idmap.enabled: true`.
- **No virtualization.** No `/dev/kvm`, and `/proc/cpuinfo` has no `vmx` or `svm`.
- **Not run.** gVisor in a nested `docker:dind` was declined by the session's permission check
  (§5 Q6).
- **Everything else in §3** is from vendor documentation checked in December 2026, with each source
  linked, and is unmeasured on Drydock.
