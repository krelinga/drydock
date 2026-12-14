// A pretend Drydock for the MSW harness (frontend §10): the three
// /api/auth/session routes, GET /api/repos and its refresh, the workspace
// routes (list, read, create, start, and Phase 6's stop, rebuild and delete,
// a delete that sticks and its resume included), the four /api/secrets
// routes with every refusal they can answer, GET /api/auth/claude and its
// check (the identity half; the login half is null), the event stream with
// Last-Event-ID replay and `resync`, and the gate's behaviour for everything
// else, shaped exactly as internal/api writes them — the same codes, the same
// statuses, the same Retry-After, the same 401-before-404 ordering for an
// unknown /api path. The specs and `npm run dev:mock` share it, so what the UI
// is developed against is what it is tested against.
//
// State is in memory and per process. There is no cookie: the browser's
// HttpOnly cookie cannot be faked from a service worker, so "signed in" is a
// flag here. That is the one place this harness is not the server, and it is
// why cookie semantics belong to the browser tier (testing §10).

import { http, HttpResponse, sse, type HttpHandler } from 'msw'
import type {
  ActionView, ApiTokenMeta, ApprovalView, BuildLogBody, DiscoveryState, PortList, PortView, ProbeResult, HostDiskView, ResourcesView, HostSettingView, CatalogView, Device, IdentityState, IdentityView, InstallationView, LoginView, PutSecretResult, RepoView, SecretMeta, SessionInfo, SessionView, Stale, StaleWorkspace, SupervisorView,
  StepView, StreamEvent, Undeliverable, UndeliverableSecret, WorkspaceDetail, WorkspaceList, WorkspaceState, WorkspaceView,
} from '../core/types'
import { checkDescription, checkName, checkReach, checkValue, type SecretRefusal } from '../lib/secretRules'
import { acceptsCode, checkCodeShape, loginLive } from '../lib/login'
import { bindWhere, loopbackSentence } from '../core/lib/portDiagnosis'

export const MOCK_PASSWORD = 'drydock'
const LOCKOUT_AFTER = 5
const LOCKOUT_SECONDS = 120

export interface MockBackend {
  /** Whether a session exists. */
  signedIn: boolean
  /** No password set: sign-in answers 503 not_configured. */
  notConfigured: boolean
  failures: number
  lockedUntil: number
  devices: Device[]
  /** Every request the harness answered, for specs that assert on what was sent. */
  log: Array<{ method: string; url: string; credentials: RequestCredentials; mode: RequestMode; contentType: string | null }>

  /** False: GET /api/repos and the refresh answer 503 app_not_configured. */
  appConfigured: boolean
  refreshedAt: string | null
  /** internal/catalog's in-memory failure: set by a failed refresh, cleared by a good one. */
  refreshError: { at: string; message: string } | null
  installations: InstallationView[]
  /** The repository cache, without the workspace join (computed from `workspaces`). */
  repos: Array<Omit<RepoView, 'workspace'>>
  workspaces: Record<string, MockWorkspace>
  /** The event log, oldest first. */
  events: StreamEvent[]
  /** How many events a reconnect may be behind and still be replayed. */
  replayWindow: number
  /** Live subscribers: the browser worker's SSE clients, or a spec's fake EventSource. */
  subscribers: Set<(ev: StreamEvent) => void>
  /** Open SSE connections in the browser harness, so one can be dropped on purpose. */
  streams: Set<{ error(): void; close(): void }>
  /**
   * `auto` finishes a refresh after `refreshDelayMs`, as the server's
   * background goroutine would. `manual` leaves it for a spec to finish with
   * `completeRefresh`, so the in-flight state can be observed.
   */
  refreshMode: 'auto' | 'manual'
  refreshDelayMs: number
  pendingRefreshes: number

  /**
   * How many workspaces may hold or build a container at once: the cap
   * `POST /api/workspaces` answers `409 at_capacity` against.
   */
  capacity: number
  /** The workspace filesystem as the sampler last read it; absent: not measured. */
  disk?: HostDiskView | null
  /**
   * `auto` plays a create's or a start's events on a timer, one per
   * `scriptIntervalMs`, as the server's own goroutine would — the create's
   * first event before the 202, since the server commits the row and its
   * event together. `manual` plays nothing: the whole script lands in
   * `scripts` for a spec to play, so the in-flight state can be observed.
   */
  scriptMode: 'auto' | 'manual'
  scriptIntervalMs: number
  scripts: Record<string, Array<() => void>>
  /** The step the next create, start or rebuild fails at, once (dev:mock's `failNext`). */
  failNext: string | null
  /**
   * Each repository's configuration's host-access subset (design §6), as
   * step 3 would compute it from what is in the clone; absent is empty. A
   * spec or dev:mock's `hostAccess` sets it — what an edit to the
   * devcontainer.json, or a Feature's metadata, would change.
   */
  hostAccess: Record<number, { hash: string; settings: HostSettingView[] }>
  /** The hash approved for each repository (config_approval's current row). */
  approved: Record<number, { hash: string; settings: HostSettingView[] }>
  /** Each config-approval POST's raw body, for the spec that asserts the hash sent. */
  approvalBodies: string[]
  /**
   * The sub-step the next stop or delete fails at, once (dev:mock's
   * `failAction`): a stop that leaves the workspace running, or a delete that
   * sticks in `deleting` until it is asked again.
   */
  failAction: string | null
  /**
   * The job each workspace has in flight, as internal/provision's `active`
   * map: one per workspace, so a stop or rebuild on a busy one is `409
   * in_progress`, and a delete joins a delete or cancels anything else.
   */
  jobs: Record<string, 'run' | 'stop' | 'delete'>
  /** The kind each in-flight job's `workspace.job` names (internal/provision's Job* kinds). */
  jobKinds: Record<string, JobKind>
  /** Each auto-mode job's pending timers, so a delete can cancel the run it replaces. */
  timers: Record<string, Array<ReturnType<typeof setTimeout>>>
  /** Hands out increasing ULID-shaped ids. */
  idSeq: number

  /** False: every /api/secrets route answers 503 secrets_not_configured, as with no --secrets-key. */
  secretsKey: boolean
  /** The secret table. `value` is the server's own; no route returns it. */
  secrets: Record<string, MockSecret>
  /**
   * The raw body of every write to /api/secrets, for the one spec that must
   * prove a value *was* sent before proving it is nowhere afterwards.
   */
  secretBodies: Array<{ method: string; url: string; body: string; ifNoneMatch: string | null }>
  /**
   * API tokens (vscode-extension §4.2), by id: the metadata the server keeps.
   * The token itself is in `tokenValues` only, as the server keeps only its
   * hash, so a spec can find out whether the UI let one escape.
   */
  tokens: Record<string, ApiTokenMeta>
  /** Every minted token, by id: what a spec's canary sweep looks for. */
  tokenValues: Record<string, string>
  /**
   * The next secret write is refused with this envelope, once, whatever it
   * sent — how a spec (or dev:mock's `refuseSecret`) reaches a server-side
   * refusal the form would have caught first.
   */
  refuseNextSecret: { status: number; code: string; message: string; detail?: string } | null
  /**
   * Workspaces internal/secrets' StaleKind hook calls
   * `needs_supervisor_restart`. Empty until Phase 5, as on the server.
   */
  staleRestart: string[]
  /**
   * The delivery condition internal/secrets' snapshot holds: null while every
   * stored secret can be delivered. GET /api/secrets reports it as is.
   */
  undeliverable: Undeliverable | null
  /**
   * Phase 5's session supervisor: when true, a workspace that reaches
   * running hands off at step 8 and its server plays starting → serving with
   * an environment and `Capacity: 1/4`, the views carry `supervisor`,
   * `session` and `environment_id`, and POST …/supervisor and GET …/logs
   * answer. False (the specs' default) is a server older than Phase 5,
   * whose views carry none of the three.
   */
  supervisor: boolean
  /**
   * How a session server restart's stop half fails, as internal/supervisor's
   * Stop records it: `stop_failed` (Docker could not be asked) or
   * `survived_kill` (the server outlived SIGKILL). The restart then writes
   * degraded with that reason and its sentence, and starts nothing. Null
   * (the default) restarts as usual.
   */
  supervisorStopFails: SupervisorStopFailure | null

  /**
   * The stored Claude identity internal/identity.Watch holds. Seeded ok and a
   * month from expiry, so a spec about something else sees no banner; a spec
   * moves it with `setIdentity`, which emits auth.identity as the watch does.
   */
  identity: IdentityView
  /** How many POST /api/auth/claude/check requests arrived. */
  identityChecks: number
  /**
   * The check running, as internal/identity.Watch runs one at a time: null
   * when none, and `requested` when a POST is owed an answer. A POST while
   * one runs does not join it — that check may have read the volume before
   * the press — but asks for the check after it, `identityQueued`, which any
   * number of POSTs share, as the watch's coalescer does. `auto` finishes a
   * requested check at once; `manual` holds it for `finishIdentityCheck`.
   */
  identityCheck: { requested: boolean } | null
  /** The check asked for while one was running: it starts as that one ends. */
  identityQueued: { requested: boolean } | null
  identityCheckMode: 'auto' | 'manual'
  /** The watch has shut down: a check is refused 503 `unavailable`, as the watch's Trigger is once its group has stopped. */
  identityWatchStopped: boolean

  /**
   * The web terminal's sign-in (per-workspace-claude design, stage 1), as
   * internal/terminal holds it: a synthetic screen, not Claude Code. `mine`
   * says whether this device opened it; a spec sets false to stand for
   * another device's. Null when none is open.
   */
  terminal: MockTerminal | null
  /** Every input the terminal route received, raw: a spec's proof of what was sent. */
  terminalInputs: Array<{ query: string; body: string }>
  /** What each open screen stream is sent, as frames change. */
  terminalStreams: Set<(frame: unknown) => void>
  /** Ends every open screen stream with no last frame: a phone that slept. */
  terminalDrops: Set<() => void>

  /** The login handshake internal/login.Manager holds (design §7.2); null when none. */
  login: LoginView | null
  /**
   * The one code the mock's login accepts; any other well-shaped code is
   * `invalid_code`, and the login stays at the prompt (Spike 01). Compared
   * and dropped: the mock keeps no submitted code but in `loginBodies`.
   */
  loginAccepts: string
  /** Every raw body the code route received: a spec's proof a code was sent, once. */
  loginBodies: Array<{ url: string; body: string }>
  /**
   * 'auto': a started login reaches awaiting_code by itself, and a code gets
   * its verdict by itself. 'manual': a spec moves it with `loginReady` and
   * `loginVerdict`, to see the in-between states.
   */
  loginMode: 'auto' | 'manual'
  /** The code waiting for its verdict, in manual mode: whether it was the accepted one. */
  loginPending: boolean | null

  /**
   * forwarded_port, retired rows included (PF §5): a row is retired, never
   * deleted, so its slug stays spent, as the server's UNIQUE keeps it.
   */
  ports: Record<string, MockPort>
  /** The preview domain; null is a Drydock with previews off (no --preview-domain). */
  previewDomain: string | null
  /**
   * `serve --vscode-ssh-host`, as internal/vscode reads it: a string is
   * configured, null is a Drydock without it, and undefined a server that
   * says nothing about VS Code (the views carry no `vscode` field).
   */
  vscodeHost?: string | null
  /** Per workspace, the container ports something listens on: what a probe finds answering. */
  listening: Record<string, number[]>
  /**
   * Per workspace, the sockets port discovery reads (PF §8.2), each with its
   * bind address. A workspace absent here is read as `listening`'s ports on
   * 0.0.0.0. `scanPorts` reads it; nothing else does.
   */
  sockets: Record<string, Array<{ port: number; bind: string }>>
  /** Discovery's memory, by workspace then port, as preview.Scanner keeps it. */
  scanTracks: Record<string, Record<number, { bind: string; streak: number; missed: number }>>
  /** Workspaces whose socket table cannot be read: a scan changes nothing there. */
  scanUnavailable: string[]
  /**
   * Workspaces whose mint budget is spent (internal/preview MintBurst): a
   * scan lists no new row there and reports `limited`. The mock models the
   * budget's effect, not its buckets.
   */
  scanLimited: string[]
  /** Per workspace, discovery's state as last reported (Scanner.Discovery); absent is 'ok'. */
  discoveryReported: Record<string, DiscoveryState>
  /** 'auto' runs a rescan's scan at once; 'manual' leaves it to a spec's `scanPorts`. */
  scanMode: 'auto' | 'manual'
  /** Hands out port row ids and slug suffixes. */
  portSeq: number
}

/** One forwarded_port row: the view the API serves, and whether it was retired. */
export interface MockPort extends PortView {
  retired: boolean
}

/** The authorize URL the mock shows: shaped like the real one, pointing nowhere real. */
export const MOCK_LOGIN_URL =
  'https://claude.com/cai/oauth/authorize?code=true&client_id=mock&response_type=code&redirect_uri=https%3A%2F%2Fplatform.claude.com%2Foauth%2Fcode%2Fcallback&scope=user%3Ainference&code_challenge=mock&code_challenge_method=S256&state=mockstate'

/** Stores the login and announces it, as internal/login does on every phase change. */
export function setLogin(b: MockBackend, view: LoginView): StreamEvent {
  b.login = view
  const level = view.phase === 'failed' || view.phase === 'timed_out' ? 'warn' : 'info'
  return emit(b, 'auth.login', { level, message: view.message, data: { login: view } })
}

/** The URL is up: starting → awaiting_code, with five minutes on the clock. */
export function loginReady(b: MockBackend): StreamEvent | null {
  if (b.login === null || b.login.phase !== 'starting') return null
  return setLogin(b, {
    ...b.login, phase: 'awaiting_code', url: MOCK_LOGIN_URL,
    deadline: new Date(Date.now() + 5 * 60e3).toISOString(),
    message: 'Open the link, sign in to Claude, and paste the code it shows you.',
  })
}

/** The verdict on the code being checked: succeeded (and the volume signed in), or invalid_code. */
export function loginVerdict(b: MockBackend): StreamEvent | null {
  const l = b.login
  if (l === null || l.phase !== 'submitting' || b.loginPending === null) return null
  const ok = b.loginPending
  b.loginPending = null
  if (!ok) {
    return setLogin(b, { ...l, phase: 'invalid_code', message: 'Claude did not accept that code. Paste it again: the link is still valid.' })
  }
  const at = new Date().toISOString()
  const ev = setLogin(b, { ...l, phase: 'succeeded', ended_at: at, deadline: null, message: 'Claude says the login succeeded. Checking the shared volume.' })
  setIdentity(b, { ...identityView('ok'), logged_in_at: at })
  return ev
}

/** Ends the login in a terminal phase other than success. */
export function endLogin(b: MockBackend, phase: 'timed_out' | 'failed' | 'cancelled', message: string, problem: string | null = null): StreamEvent | null {
  if (b.login === null) return null
  return setLogin(b, { ...b.login, phase, problem, message, deadline: null, ended_at: new Date().toISOString() })
}

/**
 * A stored identity as the watch writes it: login details only beside a
 * login. As a real sign-in leaves them (2026-10-08): the access token about
 * eight hours out (past, when expired) and the login thirty days out —
 * `loginExpiresInMs` out when expiring. The two dates move independently, as
 * they do for real: `refreshed(view)` moves only the access token's.
 */
export function identityView(state: IdentityState | null, loginExpiresInMs = 30 * 86400e3, accessExpiresInMs?: number): IdentityView {
  const live = state === 'ok' || state === 'expiring' || state === 'expired'
  const now = Date.now()
  const access = accessExpiresInMs ?? (state === 'expired' ? -3600e3 : 8 * 3600e3)
  return {
    state,
    account_email: live ? 'operator@example.invalid' : null,
    expires_at: live ? new Date(now + access).toISOString() : null,
    // 35 days, not 30: relativeTime turns "month" at exactly 30 days, so a
    // spec reading this a moment after it was made under load flipped between
    // "in 1 month" and "in 30 days". 35 is "in 1 month" with days to spare.
    login_expires_at: live ? new Date(now + (state === 'expiring' ? loginExpiresInMs : 35 * 86400e3)).toISOString() : null,
    logged_in_at: live ? new Date(now - 20 * 86400e3).toISOString() : null,
    last_checked_at: state === null ? null : new Date(now - 60e3).toISOString(),
    volume: 'drydock-claude-config',
    check_error: null,
  }
}

/**
 * The same login after a refresh: a new access token, its expiry `byMs`
 * later, and the login's own date untouched — what every eight hours of a
 * running session server looks like to the watch.
 */
export function refreshed(view: IdentityView, byMs = 8 * 3600e3): IdentityView {
  const base = view.expires_at !== null ? Date.parse(view.expires_at) : Date.now()
  return { ...view, expires_at: new Date(base + byMs).toISOString() }
}

/** Stores a new identity and announces it, as a check that saw it would. */
export function setIdentity(b: MockBackend, view: IdentityView): StreamEvent {
  b.identity = view
  const level = view.state === 'blanked' ? 'error' : view.state === 'expiring' ? 'warn' : 'info'
  return emit(b, 'auth.identity', { level, message: `Claude identity: ${view.state}`, data: { identity: view } })
}

/** A check that could not read its inputs: the stored state stands. */
export function failIdentityCheck(b: MockBackend, message = 'Could not check the Claude login: Docker did not answer. The last known state is kept.'): StreamEvent {
  const check_error = { at: new Date().toISOString(), problem: 'docker', message }
  b.identity = { ...b.identity, check_error, last_checked_at: check_error.at }
  if (b.identityCheck !== null) b.identityCheck.requested = false // answered, as fail() is
  return emit(b, 'auth.identity_check_failed', { level: 'warn', message, data: { check_error } })
}

/**
 * A check is asked for — the interval's (`requested` false) or a POST's. With
 * none running it begins; with one running it is queued to begin as that one
 * ends, never joined to it, and every request meanwhile shares the queued one.
 */
export function startIdentityCheck(b: MockBackend, requested: boolean): void {
  if (b.identityCheck === null) b.identityCheck = { requested }
  else if (b.identityQueued === null) b.identityQueued = { requested }
  else if (requested) b.identityQueued.requested = true
}

/**
 * The running check ends, exactly as internal/identity.Watch's does: it
 * stores what it `found` (the stored login, unchanged, by default) and
 * announces auth.identity only when the stored view changed or a standing
 * failure cleared; otherwise a check a POST asked for is answered by
 * auth.identity_checked, and the interval's says nothing. `'fail'` is a check
 * that could not read its inputs. A check queued behind it then begins —
 * held in `manual` mode, finished at once in `auto` if a POST asked for it.
 */
export function finishIdentityCheck(b: MockBackend, found: IdentityView | 'fail' = b.identity): StreamEvent | null {
  const run = b.identityCheck
  if (run === null) throw new Error('finishIdentityCheck: no check is running')
  let ev: StreamEvent | null = null
  if (found === 'fail') {
    ev = failIdentityCheck(b)
  } else {
    const prev = b.identity
    const at = new Date().toISOString()
    const next: IdentityView = { ...found, check_error: null, last_checked_at: at }
    const changed = (['state', 'account_email', 'expires_at', 'login_expires_at', 'logged_in_at'] as const).some((k) => prev[k] !== next[k])
    if (changed || prev.check_error !== null) {
      run.requested = false
      ev = setIdentity(b, next)
    } else {
      b.identity = next
    }
  }
  if (run.requested) {
    ev = emit(b, 'auth.identity_checked', { level: 'info', message: 'Checked the Claude login: nothing has changed.', data: { identity: b.identity } })
  }
  b.identityCheck = b.identityQueued
  b.identityQueued = null
  if (b.identityCheck?.requested && b.identityCheckMode === 'auto') scheduleIdentityCheck(b)
  return ev
}

/** `auto` mode: the running check finishes on the next tick. */
function scheduleIdentityCheck(b: MockBackend): void {
  setTimeout(() => {
    if (b.identityCheck !== null) finishIdentityCheck(b)
  }, 0)
}

/** The interval's check: start to end, unrequested — silent unless something changed. */
export function intervalIdentityCheck(b: MockBackend, found?: IdentityView | 'fail'): StreamEvent | null {
  // A spec running the interval's check over a running one means a queue it is not driving.
  if (b.identityCheck !== null) throw new Error('intervalIdentityCheck: a check is already running')
  startIdentityCheck(b, false)
  return finishIdentityCheck(b, found)
}

export interface MockSecret {
  name: string
  value: string
  reach: string
  description: string
  all_repos: boolean
  grants: number[]
  created_at: string
  rotated_at: string | null
  last_access_at: string | null
  accessed_by: string[]
}

export interface MockWorkspace {
  id: string
  repository_id: number
  branch: string
  state: WorkspaceState
  state_detail: string | null
  container_id: string | null
  created_at: string
  steps: Record<string, StepView>
  /** The latest workspace.action event, as internal/workspace's view reads it; absent is none. */
  last_action?: ActionView | null
  /** The latest supervisor.state and session.status, as the view reads them back. */
  supervisor?: SupervisorView | null
  session?: SessionView | null
  environment_id?: string | null
  /** The host-access request it waits on (design §6), or none. */
  approval?: ApprovalView | null
  /** The latest failed up's build log the server holds (design §12); absent: none. */
  buildLog?: BuildLogBody
  /** The sampler's latest measurements (design §6 *Resources*); absent: none. */
  resources?: ResourcesView | null
  /** The stopped run's --remove-existing-container, which an approval continues. */
  approvalRebuild?: boolean
}

const CURRENT_ID = 'c0ffee0000000000000000000000000000000000000000000000000000000001'

function sampleDevices(now: number): Device[] {
  const iso = (msAgo: number) => new Date(now - msAgo).toISOString()
  return [
    {
      id: CURRENT_ID, label: 'iPhone Safari', created_ip: '192.168.1.24',
      created_at: iso(3 * 86400e3), last_seen_at: iso(20e3), expires_at: iso(-27 * 86400e3), is_current: true,
    },
    {
      id: 'c0ffee0000000000000000000000000000000000000000000000000000000002', label: 'Mac Firefox', created_ip: '192.168.1.31',
      created_at: iso(12 * 86400e3), last_seen_at: iso(2 * 3600e3), expires_at: iso(-18 * 86400e3), is_current: false,
    },
    {
      id: 'c0ffee0000000000000000000000000000000000000000000000000000000003', label: 'Linux Chrome', created_ip: '192.168.1.40',
      created_at: iso(20 * 86400e3), last_seen_at: iso(9 * 86400e3), expires_at: iso(-10 * 86400e3), is_current: false,
    },
  ]
}

export const SAMPLE_INSTALLATIONS: InstallationView[] = [
  { id: 101, account: 'krelinga', settings_url: 'https://github.com/settings/installations/101' },
]

/** ULIDs, so they sort by creation like the server's. */
export const WS_RUNNING = '01JA0000000000000000000001'
export const WS_FAILED = '01JA0000000000000000000002'
export const WS_REMOVED = '01JA0000000000000000000003'

function sampleRepos(now: number): Array<Omit<RepoView, 'workspace'>> {
  const iso = (msAgo: number) => new Date(now - msAgo).toISOString()
  const r = (id: number, name: string, dc: boolean | null, ago: number, extra: Partial<RepoView> = {}) => ({
    id, installation_id: 101, full_name: name, default_branch: 'main', private: true, archived: false,
    has_devcontainer: dc, pushed_at: iso(ago), removed: false, ...extra,
  })
  return [
    r(1, 'krelinga/drydock', true, 3600e3),
    r(2, 'krelinga/homelab', false, 2 * 86400e3),
    r(3, 'krelinga/notes', null, 5 * 86400e3, { private: false }),
    r(4, 'krelinga/old-site', true, 90 * 86400e3, { archived: true }),
    r(5, 'krelinga/scratch', true, 40 * 86400e3, { removed: true }),
  ]
}

/**
 * The sample workspaces, made the way the server makes them: by playing
 * their events into the log, so each one's row, steps and history agree.
 * WS_RUNNING cloned and came up; WS_FAILED failed at `up`; WS_REMOVED ran and
 * was stopped. Nothing is subscribed yet, so this publishes to no one.
 */
function seedWorkspaces(b: MockBackend, now: number): void {
  const plays: Array<[string, number, string | undefined, number]> = [
    [WS_RUNNING, 1, undefined, 3 * 3600e3],
    [WS_FAILED, 2, 'up', 26 * 3600e3],
    [WS_REMOVED, 5, undefined, 9 * 86400e3],
  ]
  // Oldest first, so the log's ids run in time order like the server's.
  for (const [id, repo, failAt, ago] of plays.sort((x, y) => y[3] - x[3])) {
    cloneScript(b, repo, id, failAt).forEach((play, i) => play(new Date(now - ago + i * 4000).toISOString()))
    if (id === WS_REMOVED) {
      emit(b, 'workspace.state', {
        workspace_id: id, at: new Date(now - ago + 3600e3).toISOString(),
        message: 'Stopped.', data: { state: 'stopped', from: 'running' },
      })
    }
  }
}

export function newBackend(overrides: Partial<MockBackend> = {}): MockBackend {
  const now = Date.now()
  const b = newBackendBare(now, overrides)
  if (overrides.workspaces === undefined && overrides.events === undefined) seedWorkspaces(b, now)
  return b
}

function newBackendBare(now: number, overrides: Partial<MockBackend>): MockBackend {
  return {
    signedIn: false,
    notConfigured: false,
    failures: 0,
    lockedUntil: 0,
    devices: sampleDevices(now),
    log: [],
    appConfigured: true,
    refreshedAt: new Date(now - 600e3).toISOString(),
    refreshError: null,
    installations: SAMPLE_INSTALLATIONS,
    repos: sampleRepos(now),
    workspaces: {},
    events: [],
    replayWindow: 1000,
    subscribers: new Set(),
    streams: new Set(),
    refreshMode: 'auto',
    refreshDelayMs: 1200,
    pendingRefreshes: 0,
    capacity: 4,
    scriptMode: 'auto',
    scriptIntervalMs: 900,
    scripts: {},
    failNext: null,
    hostAccess: {},
    approved: {},
    approvalBodies: [],
    failAction: null,
    jobs: {},
    jobKinds: {},
    timers: {},
    idSeq: 0,
    secretsKey: true,
    secrets: sampleSecrets(now),
    secretBodies: [],
    tokens: {},
    tokenValues: {},
    refuseNextSecret: null,
    staleRestart: [],
    undeliverable: null,
    identity: identityView('ok'),
    identityChecks: 0,
    identityCheck: null,
    identityQueued: null,
    identityCheckMode: 'auto',
    identityWatchStopped: false,
    supervisor: false,
    supervisorStopFails: null,
    terminal: null,
    terminalInputs: [],
    terminalStreams: new Set(),
    terminalDrops: new Set(),
    login: null,
    loginAccepts: 'mockcode123#mockstate',
    loginBodies: [],
    loginMode: 'auto',
    loginPending: null,
    ports: {},
    previewDomain: 'drydock-preview.test',
    listening: {},
    sockets: {},
    scanTracks: {},
    scanUnavailable: [],
    scanLimited: [],
    discoveryReported: {},
    scanMode: 'auto',
    portSeq: 0,
    ...overrides,
  }
}

/**
 * Three secrets, one per grant shape: one repository (and fetched by its
 * running workspace), every repository, and nothing at all — default deny.
 * Seeded as rows without events, as a database from an earlier run would be.
 */
function sampleSecrets(now: number): Record<string, MockSecret> {
  const iso = (msAgo: number) => new Date(now - msAgo).toISOString()
  const list: MockSecret[] = [
    {
      name: 'NPM_READ_TOKEN', value: 'npm_mock_value_not_a_real_token',
      reach: 'Read packages from the private npm registry. It cannot publish.',
      description: 'npm automation token, read-only. Rotate at npmjs.com → Access Tokens.',
      all_repos: true, grants: [], created_at: iso(30 * 86400e3), rotated_at: null,
      last_access_at: iso(5 * 60e3), accessed_by: [WS_RUNNING],
    },
    {
      name: 'STAGING_DB_URL', value: 'postgres://mock@staging.invalid/app',
      reach: 'Read and write the staging database, which holds synthetic data only.',
      description: '', all_repos: false, grants: [], created_at: iso(2 * 86400e3), rotated_at: null,
      last_access_at: null, accessed_by: [],
    },
    {
      name: 'STRIPE_TEST_KEY', value: 'sk_test_mock_value',
      reach: 'Create charges and customers in the Stripe test account. Test mode only: no real money moves.',
      description: 'Stripe dashboard → Developers → API keys (test mode). Roll it there, then paste the new one here.',
      all_repos: false, grants: [1], created_at: iso(10 * 86400e3), rotated_at: iso(3 * 86400e3),
      last_access_at: iso(90e3), accessed_by: [WS_RUNNING],
    },
  ]
  return Object.fromEntries(list.map((s) => [s.name, s]))
}

/** internal/secrets.Meta for a row: everything but the value. */
export function secretMeta(b: MockBackend, s: MockSecret): SecretMeta {
  return {
    name: s.name,
    reach: s.reach,
    description: s.description,
    all_repos: s.all_repos,
    grants: [...s.grants].sort((x, y) => x - y).map((id) => ({
      repository_id: id, full_name: b.repos.find((r) => r.id === id)?.full_name ?? '',
    })),
    created_at: s.created_at,
    rotated_at: s.rotated_at,
    last_access_at: s.last_access_at,
    accessed_by: [...s.accessed_by],
  }
}

/** The running workspaces a secret reaches, by kind — internal/secrets' `stale`. */
function staleFor(b: MockBackend, s: MockSecret): Stale {
  const out: Stale = { new_commands: [], needs_supervisor_restart: [] }
  const running = Object.values(b.workspaces)
    .filter((w) => w.state === 'running' && (s.all_repos || s.grants.includes(w.repository_id)))
    .sort((x, y) => x.id.localeCompare(y.id))
  for (const w of running) {
    const sw: StaleWorkspace = {
      workspace_id: w.id, repository_id: w.repository_id,
      full_name: b.repos.find((r) => r.id === w.repository_id)?.full_name ?? '',
    }
    if (b.staleRestart.includes(w.id)) out.needs_supervisor_restart.push(sw)
    else out.new_commands.push(sw)
  }
  return out
}

/**
 * A workspace fetched the secrets granted to it, as GET-SECRETS records it:
 * a `secret_access` row per secret and no event. Only a refetch of the list
 * shows it.
 */
export function recordSecretFetch(b: MockBackend, workspaceId: string): string[] {
  const w = b.workspaces[workspaceId]
  if (w === undefined) return []
  const at = new Date().toISOString()
  const got = Object.values(b.secrets).filter((s) => s.all_repos || s.grants.includes(w.repository_id))
  for (const s of got) {
    s.last_access_at = at
    s.accessed_by = [workspaceId, ...s.accessed_by.filter((x) => x !== workspaceId)]
  }
  return got.map((s) => s.name)
}

/**
 * Stored secrets stop being deliverable (internal/secrets noteLocked): the
 * named rows join the condition GET /api/secrets reports, and the change is
 * announced. By default the master key no longer opens STRIPE_TEST_KEY — what
 * a replaced key does — so storing its value again repairs it.
 */
export function secretUndeliverable(
  b: MockBackend,
  rows: UndeliverableSecret[] = [{ name: 'STRIPE_TEST_KEY', reason: 'does_not_open' }],
): StreamEvent {
  const known = b.undeliverable?.secrets ?? []
  const secrets = [...known, ...rows.filter((r) => !known.some((k) => k.name === r.name))]
    .sort((x, y) => x.name.localeCompare(y.name))
  b.undeliverable = { since: b.undeliverable?.since ?? new Date().toISOString(), secrets }
  return emit(b, 'secret.undeliverable', {
    level: 'error',
    message: `Stored secrets cannot be delivered, so every workspace's commands will fail until this is fixed: ${
      secrets.map((s) => `secrets: secret ${s.name} ${s.reason === 'does_not_open' ? 'does not decrypt under this master key' : 'fails the write-time rules'}`).join('; ')}`,
    data: { undeliverable: b.undeliverable },
  })
}

/**
 * A write that repairs a row: a PUT with a value repairs one the key could
 * not open, a delete repairs either kind. The last repair is
 * secret.deliverable; one that leaves others broken is a new report.
 */
function repairDelivery(b: MockBackend, name: string, onlyReason?: string): void {
  const u = b.undeliverable
  if (u === null || !u.secrets.some((s) => s.name === name && (onlyReason === undefined || s.reason === onlyReason))) return
  const rest = u.secrets.filter((s) => s.name !== name)
  if (rest.length === 0) {
    b.undeliverable = null
    emit(b, 'secret.deliverable', { message: 'Stored secrets can be delivered again.', data: {} })
    return
  }
  b.undeliverable = { since: u.since, secrets: [] }
  secretUndeliverable(b, rest)
}

/** A fresh ULID-shaped id that sorts after every sample and every earlier one. */
export function nextWorkspaceId(b: MockBackend): string {
  b.idSeq++
  return `01JC${String(b.idSeq).padStart(22, '0')}`
}

/** States that count against the cap: what is building or running. */
const OCCUPYING = new Set<WorkspaceState>(['pending', 'cloning', 'building', 'running'])

/** One row as `GET /api/workspaces` writes it. */
export function workspaceView(b: MockBackend, w: MockWorkspace): WorkspaceView {
  return {
    id: w.id,
    repository_id: w.repository_id,
    full_name: b.repos.find((r) => r.id === w.repository_id)?.full_name ?? '',
    branch: w.branch,
    state: w.state,
    state_detail: w.state_detail,
    container_id: w.container_id,
    created_at: w.created_at,
    steps: structuredClone(w.steps),
    last_action: w.last_action ? { ...w.last_action } : null,
    approval: w.approval ? structuredClone(w.approval) : null,
    ...(w.resources !== undefined ? { resources: structuredClone(w.resources) } : {}),
    ...(b.vscodeHost !== undefined ? { vscode: vscodeView(b.vscodeHost, w, b.repos.find((r) => r.id === w.repository_id)?.full_name ?? '') } : {}),
    ...(b.supervisor ? {
      supervisor: w.supervisor ? { ...w.supervisor } : null,
      session: w.session ? { ...w.session } : null,
      environment_id: w.environment_id ?? null,
    } : {}),
  }
}

const hex = (s: string) => Array.from(new TextEncoder().encode(s), (c) => c.toString(16).padStart(2, '0')).join('')

/**
 * internal/vscode's link for a mock workspace: Remote-SSH's authority as the
 * Dev Containers extension writes one (a bare lowercase host, else hex JSON),
 * and the attached-container authority naming a container the mock calls
 * /mock_<repo>, at /workspaces/<repo> — a link only while running, as the
 * server reads a running container from Docker.
 */
export function vscodeURLFor(host: string, container: string, folder: string): string {
  const m = /^(?:([^@]+)@)?([^:]+)(?::(\d+))?$/.exec(host)
  const [, user, name, port] = m ?? [undefined, undefined, host, undefined]
  const plain = user === undefined && port === undefined && name === name!.toLowerCase()
  const ssh = plain ? name! : hex(JSON.stringify({ hostName: name, ...(user ? { user } : {}), ...(port ? { port: Number(port) } : {}) }))
  return `vscode://vscode-remote/attached-container+${hex(JSON.stringify({ containerName: container }))}@ssh-remote+${ssh}${folder}`
}

function vscodeView(host: string | null, w: MockWorkspace, fullName: string): { configured: boolean; url: string | null } {
  if (host === null) return { configured: false, url: null }
  if (w.state !== 'running') return { configured: true, url: null }
  const repo = String(w.repository_id)
  // The clone is named after the repository (design §6 step 2), so the
  // workspace folder is /workspaces/<name>.
  return { configured: true, url: vscodeURLFor(host, `/mock_${repo}`, `/workspaces/${fullName.split('/')[1] ?? ''}`) }
}

/** The cap and the occupied count, as internal/workspace CapacityOf counts the list's rows. */
export function capacityView(b: MockBackend): { cap: number; occupied: number } {
  return { cap: b.capacity, occupied: Object.values(b.workspaces).filter((w) => OCCUPYING.has(w.state)).length }
}

/** `GET /api/workspaces`: every row, newest first. */
export function workspaceList(b: MockBackend): WorkspaceList {
  return {
    workspaces: Object.values(b.workspaces)
      .sort((x, y) => y.id.localeCompare(x.id))
      .map((w) => workspaceView(b, w)),
    capacity: capacityView(b),
    ...(b.disk !== undefined ? { disk: structuredClone(b.disk) } : {}),
  }
}

/** `GET /api/workspaces/:id`: the row and its latest 50 events, newest first. */
export function workspaceDetail(b: MockBackend, w: MockWorkspace): WorkspaceDetail {
  // Without port discovery's, as events.Log.Feed reads them.
  const events = b.events.filter((e) => e.workspace_id === w.id && (e.data as { source?: unknown } | undefined)?.source !== 'discovery')
    .slice(-50).reverse()
  return { ...workspaceView(b, w), events }
}

/** GET /api/repos, joined as internal/catalog/view.go joins it. */
export function catalogView(b: MockBackend): CatalogView {
  return {
    refreshed_at: b.refreshedAt,
    last_refresh_error: b.refreshError,
    installations: b.installations,
    repos: b.repos.map((r) => {
      const ws = Object.values(b.workspaces)
        .filter((w) => w.repository_id === r.id && w.state !== 'deleting')
        .sort((x, y) => y.id.localeCompare(x.id))[0]
      return { ...r, workspace: ws ? { id: ws.id, state: ws.state } : null }
    }),
  }
}

/**
 * Appends to the event log and publishes to every subscriber, as
 * internal/events.Log.Append does. Workspace events also move the backend's
 * own rows, so GET /api/repos agrees with the stream.
 */
/** The mock's web terminal: a synthetic screen of plain lines. */
export interface MockTerminal {
  id: string
  mine: boolean
  started_at: string
  cols: number
  rows: number
  lines: string[]
}

function terminalView(t: MockTerminal, ended?: { reason: string; exit: number | null; message: string }) {
  return {
    terminal_id: t.id, kind: 'signin', workspace_id: null,
    state: ended ? 'ended' : 'running', started_at: t.started_at,
    ended_at: ended ? new Date().toISOString() : null,
    reason: ended?.reason ?? null, exit_code: ended?.exit ?? null,
    message: ended?.message ?? 'The sign-in terminal is running.',
  }
}

function terminalFrame(t: MockTerminal) {
  const rows = t.lines.slice(-t.rows)
  return {
    terminal: terminalView(t),
    screen: {
      cols: t.cols, rows: t.rows, alt: false, sbv: 0, v: 0, appCursor: false, paste: false,
      styles: [{}, { h: 'https://claude.com/cai/oauth/authorize?mock=1' }],
      lines: rows.map((l) => (l.startsWith('https://') ? [[l, 1]] : [[l, 0]])),
    },
  }
}

/** Opens the mock's sign-in terminal, as POST /api/terminals does. */
export function openMockTerminal(b: MockBackend, mine = true): MockTerminal {
  const t: MockTerminal = {
    id: Math.random().toString(16).slice(2, 14).padEnd(12, '0') + '000000000000', mine,
    started_at: new Date().toISOString(), cols: 80, rows: 24,
    lines: ['[mock] Choose the text style, then press Enter', '❯ 1. Dark mode', '  2. Light mode'],
  }
  b.terminal = t
  emit(b, 'terminal.opened', { message: 'Starting Claude Code to sign in.', data: { terminal: terminalView(t) } })
  return t
}

/** Ends it: the last frame to every stream, terminal.ended, then the check (S6). */
export function endMockTerminal(b: MockBackend, reason: string, exit: number | null = null): void {
  const t = b.terminal
  if (t === null) return
  b.terminal = null
  const message = reason === 'exited' ? 'The sign-in terminal ended: Claude Code exited.' : 'The sign-in terminal was closed.'
  const view = terminalView(t, { reason, exit, message })
  for (const f of b.terminalStreams) f({ terminal: view, screen: null })
  b.terminalStreams.clear()
  emit(b, 'terminal.ended', { message, data: { terminal: view } })
  const running = b.identityCheck !== null
  startIdentityCheck(b, true)
  if (!running && b.identityCheckMode === 'auto') scheduleIdentityCheck(b)
}

/** Every open screen stream ends with no last frame, as a sleeping phone's does. */
export function dropMockTerminalStreams(b: MockBackend): void {
  for (const d of [...b.terminalDrops]) d()
}

/** The sign-in's program could not start: it ends failed, with Drydock's sentence. */
export function failMockTerminal(b: MockBackend, message: string): void {
  const t = b.terminal
  if (t === null) return
  b.terminal = null
  const view = terminalView(t, { reason: 'failed', exit: null, message })
  for (const f of b.terminalStreams) f({ terminal: view, screen: null })
  b.terminalStreams.clear()
  emit(b, 'terminal.ended', { level: 'warn', message, data: { terminal: view } })
}

function pushTerminal(b: MockBackend): void {
  const t = b.terminal
  if (t === null) return
  const f = terminalFrame(t)
  for (const send of b.terminalStreams) send(f)
}

export function emit(
  b: MockBackend,
  kind: string,
  fields: {
    workspace_id?: string; level?: StreamEvent['level']; message?: string; data?: Record<string, unknown>
    /** Backdates the event; the seed uses it. */
    at?: string
  } = {},
): StreamEvent {
  const last = b.events[b.events.length - 1]
  const ev: StreamEvent = {
    id: (last?.id ?? 0) + 1,
    level: fields.level ?? 'info',
    kind,
    message: fields.message ?? kind,
    at: fields.at ?? new Date().toISOString(),
    ...(fields.workspace_id !== undefined ? { workspace_id: fields.workspace_id } : {}),
    ...(fields.data !== undefined ? { data: fields.data } : {}),
  }
  b.events.push(ev)
  const id = fields.workspace_id
  const d = fields.data ?? {}
  if (id !== undefined && kind === 'workspace.state' && typeof d.state === 'string') {
    const cur = b.workspaces[id]
    const repository_id = typeof d.repository_id === 'number' ? d.repository_id : cur?.repository_id
    if (repository_id !== undefined) {
      const state = d.state as WorkspaceState
      const row: MockWorkspace = cur ?? {
        id, repository_id, branch: 'main', state, state_detail: null, container_id: null, created_at: ev.at, steps: {},
      }
      b.workspaces[id] = {
        ...row,
        repository_id,
        branch: String(d.branch ?? row.branch),
        state,
        state_detail: typeof d.detail === 'string' ? d.detail : null,
        // The move to running carries the container id, as the server's does
        // (design §6); a create starts clean.
        container_id: typeof d.container_id === 'string' ? d.container_id
          : state === 'pending' ? null : row.container_id,
        steps: state === 'pending' ? {} : row.steps,
        created_at: state === 'pending' && cur === undefined ? ev.at : row.created_at,
        // Every workspace.state event carries the request or clears it, as
        // the server's row does (any move clears pending_approval).
        approval: d.approval !== undefined && d.approval !== null ? structuredClone(d.approval as ApprovalView) : null,
      }
    }
  }
  if (id !== undefined && kind === 'workspace.step' && typeof d.step === 'string') {
    const cur = b.workspaces[id]
    if (cur !== undefined) {
      const step: StepView = { status: d.status as StepView['status'], at: ev.at }
      if (typeof d.detail === 'string') step.detail = d.detail
      b.workspaces[id] = { ...cur, steps: { ...cur.steps, [d.step]: step } }
    }
  }
  if (id !== undefined && kind === 'workspace.action' && typeof d.step === 'string' && typeof d.action === 'string') {
    const cur = b.workspaces[id]
    if (cur !== undefined) {
      const last: ActionView = { action: d.action, step: d.step, status: d.status as ActionView['status'], at: ev.at }
      if (typeof d.detail === 'string') last.detail = d.detail
      b.workspaces[id] = { ...cur, last_action: last }
    }
  }
  if (id !== undefined && kind === 'workspace.adopted' && typeof d.container_id === 'string') {
    const cur = b.workspaces[id]
    if (cur !== undefined) b.workspaces[id] = { ...cur, container_id: d.container_id }
  }
  if (id !== undefined && kind === 'supervisor.state') {
    const cur = b.workspaces[id]
    if (cur !== undefined) b.workspaces[id] = { ...cur, supervisor: { ...(d as unknown as SupervisorView), at: ev.at } }
  }
  if (id !== undefined && kind === 'session.status') {
    const cur = b.workspaces[id]
    if (cur !== undefined) {
      const env = typeof d.environment_id === 'string' ? d.environment_id : cur.environment_id ?? null
      b.workspaces[id] = { ...cur, session: { ...(d as unknown as SessionView), at: ev.at }, environment_id: env }
    }
  }
  if (id !== undefined && kind === 'workspace.gone') {
    delete b.workspaces[id]
    // workspace.Remove retires its ports in the same commit; nothing is said
    // of them on the stream but the gone itself.
    for (const p of Object.values(b.ports)) {
      if (p.workspace_id === id && !p.retired) b.ports[p.id] = { ...p, retired: true, enabled: false, url: null }
    }
  }
  for (const s of b.subscribers) s(ev)
  return ev
}

/** Finishes one pending refresh, the way internal/catalog reports it. */
export function completeRefresh(b: MockBackend, ok = true): StreamEvent {
  b.pendingRefreshes = Math.max(0, b.pendingRefreshes - 1)
  if (!ok) {
    const message = 'Could not refresh the repository list from GitHub: GitHub answered 401 (Bad credentials).'
    b.refreshError = { at: new Date().toISOString(), message }
    return emit(b, 'repo.refresh_failed', { level: 'warn', data: {}, message })
  }
  b.refreshError = null
  b.refreshedAt = new Date().toISOString()
  return emit(b, 'repo.refreshed', {
    message: `Repository list refreshed: ${b.repos.length} repositories.`,
    data: { count: b.repos.length, added: 0, removed: 0 },
  })
}

/** A job's kind, as a `workspace.job` event names it (internal/provision's Job* kinds). */
export type JobKind = 'create' | 'start' | 'rebuild' | 'approve' | 'stop' | 'delete' | 'supervisor'

/**
 * A job's events, in order. `outcome` is how it ends (absent: ok), and
 * `endAt` where its `workspace.job` goes when events follow the job's end —
 * a restarted session server goes on serving after the restart job returns.
 * `schedule` adds the end, as internal/provision's launch does.
 */
export type Script = Array<(at?: string) => void> & { outcome?: 'ok' | 'failed'; endAt?: number }

function failed(out: Array<(at?: string) => void>): Script {
  return Object.assign(out, { outcome: 'failed' as const })
}

/** The one `workspace.job` event every job ends with (internal/workspace KindJob). */
function emitJob(b: MockBackend, id: string, kind: JobKind, outcome: 'ok' | 'failed' | 'cancelled', at?: string): void {
  const said = outcome === 'ok' ? 'finished' : outcome === 'cancelled' ? 'was cut off' : 'failed'
  emit(b, 'workspace.job', {
    workspace_id: id, level: outcome === 'ok' ? 'info' : 'warn', message: `The ${kind} job ${said}.`,
    data: { kind, outcome }, ...(at ? { at } : {}),
  })
}

/**
 * The events a clone emits, in the order internal/workspace writes them: the
 * create, then each step's started/done around the state moves. `failAt`
 * ends it with that step failed and the workspace failed, naming the step.
 */
export function cloneScript(
  b: MockBackend, repositoryId: number, id: string, failAt?: string, branch = 'main',
): Script {
  const steps = new ScriptSteps(b, id)
  const out: Array<(at?: string) => void> = [
    steps.state('pending', { repository_id: repositoryId, branch }, 'Workspace created.'),
  ]
  const plan: Array<[string, WorkspaceState | null]> = [
    ['allocate', null], ['clone', 'cloning'], ['resolve_config', null], ['credential_volume', null],
    ['broker_socket', null], ['up', 'building'], ['verify', null],
  ]
  // Phase 2 stops at verify: session_server is Phase 5's supervisor.
  return steps.run(out, plan, 'pending', failAt)
}

/**
 * The events a start emits, as internal/provision's Start runs it: from step
 * 3 (resolve_config) in `building` when the clone's last step said done, and
 * from step 2 in `cloning` otherwise. Steps before that are not rerun, so
 * their rows keep the earlier run's events — and a step the earlier run
 * reached past this run's failure keeps its old status too, which is what
 * the UI's runSteps exists to leave out.
 */
export function startScript(b: MockBackend, id: string, failAt?: string, rebuild = false): Script {
  const w = b.workspaces[id]
  const from = w?.state ?? 'stopped'
  const steps = new ScriptSteps(b, id)
  steps.rebuild = rebuild || from === 'failed'
  const rest: Array<[string, WorkspaceState | null]> = [['credential_volume', null], ['broker_socket', null], ['up', null], ['verify', null]]
  const plan: Array<[string, WorkspaceState | null]> = w?.steps.clone?.status === 'done'
    ? [['resolve_config', 'building'], ...rest]
    : [['clone', 'cloning'], ['resolve_config', null], ...rest.map(([n]): [string, WorkspaceState | null] => [n, n === 'up' ? 'building' : null])]
  return steps.run([], plan, from, failAt)
}

/** internal/container ITEM lists: compared element by element; runArgs is argv, and must equal. */
const ITEM_LISTS = new Set(['capAdd', 'securityOpt', 'mounts'])

/** container.Covered: every current entry within the approved set — the same, or (an item list) fewer. */
function covered(approved: HostSettingView[], current: HostSettingView[]): boolean {
  const by = new Map(approved.map((s) => [`${s.field}\u0000${s.source}`, s]))
  return current.every((s) => {
    const a = by.get(`${s.field}\u0000${s.source}`)
    if (a === undefined) return false
    if (JSON.stringify(a.value) === JSON.stringify(s.value)) return true
    if (!ITEM_LISTS.has(s.field) || !Array.isArray(a.value) || !Array.isArray(s.value)) return false
    const have = new Set(a.value.map((e) => JSON.stringify(e)))
    return s.value.every((e) => have.has(JSON.stringify(e)))
  })
}

/**
 * Step 3's question (design §6): the repository's subset, compared with the
 * one approved for it. Null when it is empty or within the approved set; otherwise the
 * request — the difference from the approved subset — and its sentence.
 */
function askFor(b: MockBackend, id: string): { approval: ApprovalView; sentence: string } | null {
  const repo = b.workspaces[id]?.repository_id
  if (repo === undefined) return null
  const cur = b.hostAccess[repo]
  if (cur === undefined || cur.settings.length === 0) return null
  const was = b.approved[repo]
  if (was !== undefined && covered(was.settings, cur.settings)) return null
  const key = (s: HostSettingView) => `${s.field}\u0000${s.source}`
  const before = new Map((was?.settings ?? []).map((s) => [key(s), s]))
  const now = new Set(cur.settings.map(key))
  const added = cur.settings.filter((s) => !before.has(key(s)))
  const changed = cur.settings.filter((s) => before.has(key(s)) && JSON.stringify(before.get(key(s))!.value) !== JSON.stringify(s.value))
    .map((s) => ({ field: s.field, source: s.source, from: before.get(key(s))!.value, to: s.value }))
  const removed = (was?.settings ?? []).filter((s) => !now.has(key(s)))
  const names = [...new Set([...added, ...changed].map((s) => s.field))]
  const what = was === undefined
    ? 'This configuration asks for host access that has not been approved for this repository'
    : "This configuration's host access differs from what was approved for this repository"
  return {
    approval: { hash: cur.hash, added, changed, removed },
    sentence: `${what}${names.length > 0 ? `: ${names.join(', ')}` : ''}. Approve it to continue, or remove it from devcontainer.json.`,
  }
}

/** A stop's and a delete's sub-steps (internal/provision lifecycle.go), in order. */
const STOP_SUBSTEPS = ['session_server', 'container', 'broker_socket']
const DELETE_SUBSTEPS = ['session_server', 'containers', 'broker_socket', 'files']

/** What a sub-step says when it fails: lifecycle.go's `workspace.Public` sentences. */
const ACTION_FAILED: Record<string, string> = {
  session_server: 'Drydock could not stop the session server.',
  container: "docker could not stop the workspace's container.",
  containers: "A container carrying the workspace's label is still there.",
  broker_socket: "Drydock could not close the workspace's GitHub access socket.",
  files: "Drydock could not remove the workspace's directory; files inside may belong to another user.",
}

/** The note a sub-step that did nothing, or something worth saying, ends `done` with. */
function actionNote(b: MockBackend, id: string, step: string): string | undefined {
  if (step === 'session_server') {
    return b.supervisor
      ? 'Stopped the session server, SIGTERM first, so its environment is kept for the next start.'
      : 'Nothing to do yet: the Claude Code session server arrives with Claude support.'
  }
  if (step === 'containers') return b.workspaces[id]?.container_id ? 'Removed its container.' : 'No container to remove.'
  return undefined
}

/** internal/provision StopFailedDetail: the annotation a failed stop leaves. */
export function stopFailedDetail(pub: string): string {
  return `The stop did not finish: ${pub} Stop again to retry.`
}

/**
 * The events a stop emits, as internal/provision's stopJob writes them: each
 * sub-step started and done, then running → stopped. `failAt` ends it with
 * that sub-step failed and the workspace still running, annotated with the
 * sub-step's sentence (Annotate: a running → running state event).
 */
export function stopScript(b: MockBackend, id: string, failAt?: string): Script {
  const steps = new ScriptSteps(b, id)
  const out: Array<(at?: string) => void> = []
  for (const sub of STOP_SUBSTEPS) {
    out.push(steps.action('stop', sub, 'started'))
    if (sub === failAt) {
      const pub = ACTION_FAILED[sub] ?? 'The step failed.'
      const detail = stopFailedDetail(pub)
      out.push(
        steps.action('stop', sub, 'failed', pub),
        steps.state('running', { from: 'running', detail }, `Running. ${detail}`, 'warn'),
      )
      return failed(out)
    }
    out.push(steps.action('stop', sub, 'done', actionNote(b, id, sub)))
    if (sub === 'session_server' && b.supervisor) out.push(steps.supervisor('exited', 'stopped', 'The session server was stopped.'))
  }
  out.push(steps.state('stopped', { from: 'running' }, 'Stopped.'))
  return out
}

/**
 * The events a delete emits, as internal/provision's startDelete and
 * deleteJob write them: the move to deleting (not on a resume, which finds
 * the workspace there already), each sub-step, then `workspace.gone`.
 * `failAt` sticks it: the sub-step fails, and Annotate writes a deleting →
 * deleting state event whose detail names it. Asking again resumes.
 */
export function deleteScript(
  b: MockBackend, id: string, from: WorkspaceState | null, failAt?: string, cancelled?: JobKind,
): Script {
  const steps = new ScriptSteps(b, id)
  const out: Array<(at?: string) => void> = from === null ? [] : [steps.state('deleting', { from }, 'Deleting.')]
  // The job the delete cut off ends after the move to deleting — the server
  // persists that first, then cancels it and waits — and before the
  // delete's first sub-step.
  if (cancelled !== undefined) out.push((at?: string) => emitJob(b, id, cancelled, 'cancelled', at))
  for (const sub of DELETE_SUBSTEPS) {
    out.push(steps.action('delete', sub, 'started'))
    if (sub === failAt) {
      const pub = ACTION_FAILED[sub] ?? 'The step failed.'
      const detail = `The delete stopped part-way: ${pub} Delete again to retry.`
      out.push(
        steps.action('delete', sub, 'failed', pub),
        steps.state('deleting', { from: 'deleting', detail }, `Deleting. ${detail}`, 'warn'),
      )
      return failed(out)
    }
    out.push(steps.action('delete', sub, 'done', actionNote(b, id, sub)))
  }
  out.push((at?: string) => {
    emit(b, 'workspace.gone', { workspace_id: id, message: 'Workspace deleted.', data: {}, ...(at ? { at } : {}) })
  })
  return out
}

/** The id `up` reports for a workspace's container: deterministic, so specs can name it. */
export function mockContainerId(id: string): string {
  return `c0ffee${id.slice(-10).toLowerCase()}${'0'.repeat(48)}`.slice(0, 64)
}

/** What a failed step says: a `workspace.Public` sentence, never a raw error. */
const FAILED_SENTENCE: Record<string, string> = {
  allocate: 'Could not allocate the workspace directory.',
  clone: 'Could not clone the repository from GitHub.',
  resolve_config: 'Could not read the dev container configuration.',
  credential_volume: 'Could not prepare the credential volume.',
  broker_socket: 'Could not open the broker socket.',
  up: 'The container did not start. The service log has the build output.',
  verify: 'The container started but did not pass its checks.',
}

class ScriptSteps {
  /** Whether this run passes --remove-existing-container: a rebuild, or a start from failed. */
  rebuild = false
  constructor(private b: MockBackend, private id: string) {}

  state(state: WorkspaceState, data: Record<string, unknown>, message: string, level: StreamEvent['level'] = 'info') {
    return (at?: string) => {
      emit(this.b, 'workspace.state', { workspace_id: this.id, level, message, data: { state, ...data }, ...(at ? { at } : {}) })
    }
  }

  action(action: string, step: string, status: string, detail?: string) {
    const word = action.charAt(0).toUpperCase() + action.slice(1)
    const message = detail ? `${word}: ${step} ${status}. ${detail}` : `${word}: ${step} ${status}.`
    return (at?: string) => {
      emit(this.b, 'workspace.action', {
        workspace_id: this.id, level: status === 'failed' ? 'error' : 'info', message,
        data: { action, step, status, ...(detail ? { detail } : {}) }, ...(at ? { at } : {}),
      })
    }
  }

  step(name: string, status: string, detail?: string) {
    const message = status === 'failed' ? detail ?? `Step ${name} failed.` : `Step ${name} ${status}.`
    return (at?: string) => {
      emit(this.b, 'workspace.step', {
        workspace_id: this.id, level: status === 'failed' ? 'error' : 'info', message,
        data: { step: name, status, ...(detail ? { detail } : {}) }, ...(at ? { at } : {}),
      })
    }
  }

  supervisor(state: string, reason: string, detail: string, level: StreamEvent['level'] = 'info') {
    return (at?: string) => {
      const prev = this.b.workspaces[this.id]?.supervisor
      emit(this.b, 'supervisor.state', {
        workspace_id: this.id, level, message: detail || `The session server is ${state}.`,
        data: { state, from: prev?.state ?? '', reason, detail, restart_count: prev?.restart_count ?? 0 },
        ...(at ? { at } : {}),
      })
    }
  }

  session(used: number) {
    return (at?: string) => {
      const env = mockEnvironmentId(this.id)
      emit(this.b, 'session.status', {
        workspace_id: this.id, message: `Capacity ${used}/4.`,
        data: { environment_id: env, url: `https://claude.ai/code?environment=${env}`, capacity_used: used, capacity_total: 4, sessions: used },
        ...(at ? { at } : {}),
      })
    }
  }

  /** §6 step 8 and §8: the hand-off, then the server starting and serving. */
  serve(out: Array<(at?: string) => void>): void {
    out.push(
      this.step('session_server', 'started'),
      this.step('session_server', 'done', 'Handed to the session supervisor, which starts the Claude Code session server.'),
      this.supervisor('starting', 'launching', 'Starting the session server.'),
      this.supervisor('serving', 'connected', ''),
      this.session(1),
    )
  }

  run(
    out: Array<(at?: string) => void>, plan: Array<[string, WorkspaceState | null]>, from: WorkspaceState, failAt?: string,
  ): Script {
    const said: Partial<Record<WorkspaceState, string>> = { cloning: 'Cloning.', building: 'Building the container.' }
    for (const [name, enter] of plan) {
      if (enter !== null) {
        out.push(this.state(enter, { from }, said[enter] ?? enter))
        from = enter
      }
      out.push(this.step(name, 'started'))
      if (name === 'resolve_config') {
        const ask = askFor(this.b, this.id)
        if (ask !== null) {
          // Design §6: not a failure — the run stops before anything reaches
          // the host, and the workspace waits, stopped, with the request.
          const detail = ask.sentence
          out.push(
            this.step(name, 'needs_approval', detail),
            (at?: string) => {
              const w = this.b.workspaces[this.id]
              if (w !== undefined) this.b.workspaces[this.id] = { ...w, approvalRebuild: this.rebuild }
              emit(this.b, 'workspace.state', {
                workspace_id: this.id, level: 'warn', message: `Stopped. ${detail}`,
                data: { state: 'stopped', from, detail, approval: ask.approval }, ...(at ? { at } : {}),
              })
            },
          )
          return out
        }
      }
      if (name === failAt) {
        const detail = FAILED_SENTENCE[name] ?? `The ${name} step failed.`
        out.push(this.step(name, 'failed', detail), this.state('failed', { from, detail }, `Failed. ${detail}`, 'error'))
        return failed(out)
      }
      out.push(this.step(name, 'done'))
    }
    out.push(this.state('running', { from, container_id: mockContainerId(this.id) }, 'Running.'))
    if (this.b.supervisor) this.serve(out)
    return out
  }
}

/** The environment a mock workspace's server advertises: stable per workspace, as the real one is. */
export function mockEnvironmentId(id: string): string {
  return `env_01${id.slice(-12).replace(/[^A-Za-z0-9]/g, '')}`
}

export type SupervisorStopFailure = 'stop_failed' | 'survived_kill'

/** internal/supervisor's stopFailedSentence, word for word. */
export const STOP_FAILED_SENTENCE: Record<SupervisorStopFailure, string> = {
  stop_failed: 'Drydock could not stop the session server: Docker did not answer when asked to signal it or whether it had exited, so it may still be running. Ask again once Docker answers.',
  survived_kill: 'The session server was still running after SIGKILL, so Drydock could not stop it, and it may still hold the workspace\'s environment. Only its container going ends it: Rebuild the workspace to replace the container; the clone is kept.',
}

/**
 * A session server restart (POST …/supervisor), as internal/supervisor's
 * Restart writes it: the old server stopped, then the new one starting —
 * where the restart job ends (`endAt`) — and serving; or, when its stop
 * fails (`supervisorStopFails`), degraded with the failure's reason, nothing
 * started, and the job failed.
 */
export function supervisorScript(b: MockBackend, id: string): Script {
  const steps = new ScriptSteps(b, id)
  const fails = b.supervisorStopFails
  if (fails !== null) return failed([steps.supervisor('degraded', fails, STOP_FAILED_SENTENCE[fails], 'error')])
  return Object.assign([
    steps.supervisor('exited', 'stopped', 'The session server was stopped.'),
    steps.supervisor('starting', 'launching', 'Starting the session server.'),
    steps.supervisor('serving', 'connected', ''),
    steps.session(1),
  ], { endAt: 2 })
}

/**
 * Plays a script as the server would: its first event now — the server
 * commits the transition and its event before answering 202 — and the rest
 * from a goroutine. In `manual` mode all of it is held for a spec. The job
 * ends with one `workspace.job` event of kind `job`, as internal/provision's
 * launch writes it — after the script's events, or at its `endAt` — and the
 * workspace's job is `kind` until then.
 */
function schedule(
  b: MockBackend, id: string, steps: Script, job: JobKind, kind: 'run' | 'stop' | 'delete' = 'run',
): void {
  b.jobs[id] = kind
  b.jobKinds[id] = job
  const outcome = steps.outcome ?? 'ok'
  const at = steps.endAt ?? steps.length
  const end = (when?: string) => {
    emitJob(b, id, job, outcome, when)
    if (b.jobs[id] === kind) {
      delete b.jobs[id]
      delete b.jobKinds[id]
    }
  }
  const script = [...steps.slice(0, at), end, ...steps.slice(at)]
  const last = script.length - 1
  const tail = script[last]!
  script[last] = (when?: string) => {
    tail(when)
    delete b.timers[id]
  }
  if (b.scriptMode === 'manual') {
    b.scripts[id] = script
    return
  }
  script[0]?.()
  b.timers[id] = script.slice(1).map((play, i) => setTimeout(() => play(), (i + 1) * b.scriptIntervalMs))
}

/**
 * Ends a workspace's job where it stands: what a delete's cancel does to a
 * run. Returns the job's kind, whose `workspace.job` — cancelled — the
 * delete's script writes after its move to deleting and before its first
 * sub-step, as the server's does.
 */
function cancelJob(b: MockBackend, id: string): JobKind | undefined {
  for (const t of b.timers[id] ?? []) clearTimeout(t)
  delete b.timers[id]
  delete b.scripts[id]
  const job = b.jobs[id] !== undefined ? b.jobKinds[id] : undefined
  delete b.jobs[id]
  delete b.jobKinds[id]
  return job
}

/**
 * A retry's ClearDetail: the annotation a failed stop or a stuck delete left
 * goes as the retry starts, before the 202, as the server clears it under the
 * lock before launching the job (frontend §4.5 #15, #16).
 */
function clearDetail(b: MockBackend, id: string, state: WorkspaceState): void {
  const w = b.workspaces[id]
  if (w === undefined || w.state !== state || w.state_detail === null) return
  const said: Partial<Record<WorkspaceState, string>> = { running: 'Running.', deleting: 'Deleting.' }
  emit(b, 'workspace.state', { workspace_id: id, message: said[state] ?? state, data: { state, from: state } })
}

/** Starts a stop, as the route does — also how dev:mock plays one "from another device". */
export function scheduleStop(b: MockBackend, id: string): void {
  clearDetail(b, id, 'running')
  const failAt = b.failAction ?? undefined
  b.failAction = null
  schedule(b, id, stopScript(b, id, failAt), 'stop', 'stop')
}

/** Starts a delete, or resumes a stuck one; joins one already in flight, and cancels any other job. */
export function scheduleDelete(b: MockBackend, id: string): void {
  const w = b.workspaces[id]
  if (w === undefined || b.jobs[id] === 'delete') return
  const cancelled = cancelJob(b, id)
  clearDetail(b, id, 'deleting')
  const failAt = b.failAction ?? undefined
  b.failAction = null
  schedule(b, id, deleteScript(b, id, w.state === 'deleting' ? null : w.state, failAt, cancelled), 'delete', 'delete')
}

/** Plays a held script (manual mode) to the end, or its first `n` events. */
export function playScript(b: MockBackend, id: string, n?: number): void {
  const script = b.scripts[id] ?? []
  const now = script.splice(0, n ?? script.length)
  for (const play of now) play()
}

/** Whether a bind address is loopback, as net/netip reads it (a mapped one included). */
function loopbackAddr(a: string | null): boolean {
  if (a === null) return false
  const v4 = a.startsWith('::ffff:') ? a.slice(7) : a
  return /^127\.\d+\.\d+\.\d+$/.test(v4) || a === '::1'
}

/** A port row as the API serves it (internal/preview Port): host with a domain, url only while enabled. */
export function portView(b: MockBackend, p: MockPort): PortView {
  const { retired: _retired, ...v } = p
  const host = b.previewDomain === null ? null : `${p.slug}.${b.previewDomain}`
  return { ...v, host, url: host !== null && p.enabled ? `https://${host}/` : null, loopback: loopbackAddr(p.bind_addr) }
}

/** `<repo>-<port>-<4 chars>` (PF §4), never one any row — retired or not — holds. */
function mintSlug(b: MockBackend, wsId: string, port: number): string {
  const w = b.workspaces[wsId]
  const full = b.repos.find((r) => r.id === w?.repository_id)?.full_name ?? ''
  const base = (full.split('/').pop() ?? '').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '') || 'port'
  const taken = new Set(Object.values(b.ports).map((p) => p.slug))
  for (;;) {
    const n = ++b.portSeq
    const suffix = n.toString(36).padStart(4, '0').slice(-4)
    const slug = `${base}-${port}-${suffix}`
    if (!taken.has(slug)) return slug
  }
}

/** Lists a port on a workspace, off, and emits port.added — the registry's Add, or its declared sync. */
export function addMockPort(
  b: MockBackend, wsId: string, port: number,
  opts: { label?: string | null; declared?: boolean; hostHeader?: 'localhost' | 'passthrough'; scheme?: 'http' | 'https' } = {},
): MockPort {
  const id = `01JP${String(++b.portSeq).padStart(22, '0')}`
  const row: MockPort = {
    id, workspace_id: wsId, container_port: port, slug: mintSlug(b, wsId, port), host: null, url: null,
    label: opts.label ?? null, upstream_scheme: opts.scheme ?? 'http', host_header: opts.hostHeader ?? 'localhost',
    enabled: false, hidden: false, declared: opts.declared === true, observed: false, manual: opts.declared !== true,
    bind_addr: null, loopback: false, observed_state: null, last_seen_at: null, created_at: new Date().toISOString(), retired: false,
  }
  b.ports[id] = row
  emit(b, 'port.added', {
    workspace_id: wsId,
    message: opts.declared ? `Port ${port} is declared by the dev container configuration.` : `Port ${port} added to the ports list.`,
    data: { port: portView(b, row) },
  })
  return row
}

/** dev:mock's ports: the running sample declares a Vite server, listening, and a Storybook that is not. */
export function seedPorts(b: MockBackend): void {
  if (b.workspaces[WS_RUNNING] === undefined) return
  addMockPort(b, WS_RUNNING, 5173, { label: 'vite dev server', declared: true })
  addMockPort(b, WS_RUNNING, 6006, { label: 'storybook', declared: true })
  b.listening[WS_RUNNING] = [5173]
}

/**
 * Port discovery's constants (internal/preview): a port is listed after two
 * consecutive scans see it at one bind address, and goes after its grace —
 * DefaultGrace / DefaultScanInterval, three scans here, since the mock counts
 * scans rather than seconds. At most 32 rows of discovery's own.
 */
export const SCAN_APPEAR_AFTER = 2
export const SCAN_GRACE_SCANS = 3
/**
 * A row only discovery holds stays listed, gone, for RetireAfter (ten
 * minutes: 120 scans here) before it is retired, so a server that comes back
 * keeps its row and slug. The server's per-workspace budgets on new rows and
 * on changes (internal/preview MintBurst, ChangeBurst) are not mocked: they
 * bound a container churning ports, which no spec plays.
 */
export const SCAN_RETIRE_SCANS = 120
const MAX_OBSERVED = 32

/** What a workspace's container is listening on, as discovery reads it. */
function mockSockets(b: MockBackend, wsId: string): Array<{ port: number; bind: string }> {
  return b.sockets[wsId] ?? (b.listening[wsId] ?? []).map((port) => ({ port, bind: '0.0.0.0' }))
}

/** The widest bind of a port's sockets — 0.0.0.0, ::, another, loopback — as bindsByPort picks. */
function widestBind(binds: string[]): string {
  const rank = (a: string) => (a === '0.0.0.0' ? 0 : a === '::' ? 1 : loopbackAddr(a) ? 3 : 2)
  return [...binds].sort((x, y) => rank(x) - rank(y) || (x < y ? -1 : x > y ? 1 : 0))[0]!
}

/** Kept when it stops listening: held by the operator or the configuration (preview.held). */
const heldPort = (p: MockPort) => p.enabled || p.manual || p.declared || p.hidden

/**
 * One discovery round, as preview.Scanner runs it (internal/preview
 * discover.go): every running workspace, every one with a row still
 * waiting on discovery (a stopped one is read as empty), and every one in
 * `asked`, which each get a port.scanned. Debounced: listed after
 * SCAN_APPEAR_AFTER scans at one bind, gone after SCAN_GRACE_SCANS without
 * one, and discovery's own retired SCAN_RETIRE_SCANS after it was last seen. Merged onto
 * live rows by port, never a retired one; a new row is born off. Every event
 * carries `source: 'discovery'`. It never writes `enabled`.
 */
export function scanPorts(b: MockBackend, asked: string[] = []): void {
  const liveRows = (id: string) => Object.values(b.ports).filter((p) => p.workspace_id === id && !p.retired)
  const observedOnly = (p: MockPort) => p.observed && !heldPort(p)
  // A row still waiting on discovery: listening (to go), or discovery's own and gone (to be retired).
  const pending = (p: MockPort) => p.observed_state === 'listening' || (observedOnly(p) && p.observed_state === 'gone')
  const targets = Object.values(b.workspaces)
    .filter((w) => w.state !== 'deleting' && (w.state === 'running' || liveRows(w.id).some(pending) || asked.includes(w.id)))
    .sort((x, y) => (x.id < y.id ? -1 : x.id > y.id ? 1 : 0))
  for (const w of targets) {
    const note = asked.includes(w.id)
    if (w.state === 'running' && b.scanUnavailable.includes(w.id)) {
      reportDiscovery(b, w.id, 'unavailable', note)
      continue
    }
    let held = 0
    const seen = new Map<number, string[]>()
    if (w.state === 'running') {
      for (const s of mockSockets(b, w.id)) seen.set(s.port, [...(seen.get(s.port) ?? []), s.bind])
    }
    const tracks = b.scanTracks[w.id] ?? (b.scanTracks[w.id] = {})
    for (const [port, binds] of seen) {
      const bind = widestBind(binds)
      const t = tracks[port]
      if (t !== undefined && t.streak > 0 && t.bind === bind) t.streak++
      else tracks[port] = { bind, streak: 1, missed: 0 }
      tracks[port]!.missed = 0
    }
    const live = new Map(liveRows(w.id).map((p) => [p.container_port, p]))
    for (const [port, p] of live) if (tracks[port] === undefined && pending(p)) tracks[port] = { bind: '', streak: 0, missed: 0 }
    const ports = Object.keys(tracks).map(Number).sort((x, y) => x - y)
    for (const port of ports) {
      const t = tracks[port]!
      const row = live.get(port)
      if (seen.has(port)) {
        if (t.streak < SCAN_APPEAR_AFTER || (row?.observed_state === 'listening' && row.bind_addr === t.bind)) continue
        const now = new Date().toISOString()
        if (row !== undefined) {
          const next: MockPort = { ...row, observed: true, observed_state: 'listening', bind_addr: t.bind, last_seen_at: now }
          b.ports[row.id] = next
          emit(b, 'port.updated', { workspace_id: w.id, message: `Port ${port} is listening.`, data: { port: portView(b, next), source: 'discovery' } })
          continue
        }
        const all = liveRows(w.id)
        if (all.length >= 64 || all.filter(observedOnly).length >= MAX_OBSERVED) continue
        if (b.scanLimited.includes(w.id)) {
          held++ // the budget holds it back; the next scan derives it again
          continue
        }
        const id = `01JP${String(++b.portSeq).padStart(22, '0')}`
        const fresh: MockPort = {
          id, workspace_id: w.id, container_port: port, slug: mintSlug(b, w.id, port), host: null, url: null,
          label: null, upstream_scheme: 'http', host_header: 'localhost',
          enabled: false, hidden: false, declared: false, observed: true, manual: false,
          bind_addr: t.bind, loopback: false, observed_state: 'listening', last_seen_at: now, created_at: now, retired: false,
        }
        b.ports[id] = fresh
        emit(b, 'port.added', { workspace_id: w.id, message: `Port ${port} is listening. It is not previewed.`, data: { port: portView(b, fresh), source: 'discovery' } })
        continue
      }
      t.streak = 0
      if (row === undefined || !pending(row)) {
        delete tracks[port] // nothing seen and nothing waiting: nothing pending
        continue
      }
      t.missed++
      if (row.observed_state === 'listening') {
        if (t.missed < SCAN_GRACE_SCANS) continue
        const next: MockPort = { ...row, observed_state: 'gone' }
        b.ports[row.id] = next
        emit(b, 'port.updated', { workspace_id: w.id, message: `Port ${port} stopped listening.`, data: { port: portView(b, next), source: 'discovery' } })
        continue
      }
      // Discovery's own, gone: retired once nothing has listened for RetireAfter.
      if (t.missed < SCAN_RETIRE_SCANS) continue
      b.ports[row.id] = { ...row, retired: true, enabled: false }
      delete tracks[port]
      emit(b, 'port.retired', {
        workspace_id: w.id, message: `Port ${port} removed from the ports list: nothing has listened on it for a while.`,
        data: { port_id: row.id, container_port: port, source: 'discovery' },
      })
    }
    reportDiscovery(b, w.id, held > 0 ? 'limited' : 'ok', note)
  }
}

/**
 * The round's report of a workspace's discovery state, as Scanner.observe
 * writes it: port.scanned with the verdict when it was asked about, else
 * port.discovery when the verdict differs from the last report. (The status
 * budget is the server's alone; no spec flaps it.)
 */
function reportDiscovery(b: MockBackend, wsId: string, verdict: DiscoveryState, asked: boolean): void {
  const last = b.discoveryReported[wsId] ?? 'ok'
  const said: Record<DiscoveryState, string> = {
    ok: 'Port discovery records what this workspace\'s container listens on.',
    unavailable: "Could not read what this workspace's container is listening on.",
    limited: "This workspace's ports are changing faster than discovery records them; some changes are held back.",
  }
  if (asked) {
    emit(b, 'port.scanned', {
      workspace_id: wsId, message: verdict === 'ok' ? 'Ports scanned.' : `Ports scanned. ${said[verdict]}`,
      data: { discovery: verdict, source: 'discovery' },
    })
  } else if (verdict !== last) {
    emit(b, 'port.discovery', { workspace_id: wsId, message: said[verdict], data: { discovery: verdict, source: 'discovery' } })
  } else {
    return
  }
  b.discoveryReported[wsId] = verdict
}

const PORT_PATCH_FIELDS = { enabled: 'boolean', hidden: 'boolean', label: 'string', host_header: 'string' } as const

function envelope(status: number, code: string, message: string, headers: Record<string, string> = {}, detail?: string) {
  return HttpResponse.json({ error: { code, message, ...(detail ? { detail } : {}) } }, { status, headers })
}

/** internal/secrets.Invalid's messages, by code: the server's prose, which the UI never shows. */
const INVALID_MESSAGE: Record<string, string> = {
  secret_name_invalid: "A secret's name is its environment variable name.",
  secret_value_empty: 'A secret needs a value.',
  secret_value_too_long: 'That value is too long.',
  secret_value_control_character: "A secret's value must be a single line with no control characters.",
  secret_reach_required: 'Say what someone could do with this secret.',
  secret_reach_too_long: 'The reach is too long.',
  secret_description_too_long: 'The description is too long.',
  secret_description_invalid: 'The description must be text.',
}

const refused = (r: SecretRefusal, name: string) =>
  envelope(400, r.code, r.code === 'secret_name_reserved' ? `${name} is reserved.` : INVALID_MESSAGE[r.code] ?? r.code, {}, r.detail)

/**
 * Reads a body the way internal/api's `decode` does: a JSON object, every
 * field of the right type, and no field it does not know.
 */
function strictBody(text: string, fields: Record<string, 'string' | 'boolean' | 'number' | 'ints' | 'strings'>): Record<string, unknown> | null {
  let body: unknown
  try {
    body = JSON.parse(text)
  } catch {
    return null
  }
  if (body === null || typeof body !== 'object' || Array.isArray(body)) return null
  for (const [k, v] of Object.entries(body)) {
    const want = fields[k]
    if (want === undefined) return null
    if (want === 'strings') {
      if (!Array.isArray(v) || !v.every((x) => typeof x === 'string')) return null
      continue
    }
    if (want === 'ints' ? !(v === null || (Array.isArray(v) && v.every(Number.isInteger))) : typeof v !== want) return null
  }
  return body as Record<string, unknown>
}

const unauthenticated = () => envelope(401, 'unauthenticated', 'Sign in to continue.')
const busy = () => envelope(409, 'in_progress',
  'This repository already has a workspace, or this workspace is busy or not in a state that allows this.')
const appNotConfigured = () =>
  envelope(503, 'app_not_configured', 'No GitHub App is configured, so there is no repository list.')

/** The handlers, closed over one backend so a spec can reach in and change it. */
export function handlersFor(b: MockBackend): HttpHandler[] {
  // internal/api writeProvisionError: the detail names the configured cap.
  const atCapacity = () => envelope(409, 'at_capacity',
    'Drydock is at its concurrent-container cap. Stop a workspace to make room.', {}, `The cap is ${b.capacity}.`)
  // internal/api writeProvisionError's disk_full: the pre-flight (design §12),
  // refusing while the sampler's last reading of the workspace disk is over.
  const diskFull = () => {
    const d = b.disk
    if (d === undefined || d === null || !d.over) return null
    const pct = d.total_bytes > 0 ? Math.floor((d.used_bytes * 100) / d.total_bytes) : 0
    return envelope(507, 'disk_full',
      'The disk that holds the workspaces is too full to clone or build another. Delete a workspace you no longer need.',
      {}, `The workspace disk is ${pct}% full; Drydock refuses at ${d.limit_percent}%.`)
  }
  const record = (request: Request) => {
    b.log.push({
      method: request.method,
      url: request.url,
      credentials: request.credentials,
      mode: request.mode,
      contentType: request.headers.get('Content-Type'),
    })
  }

  /** Records a secret write, raw body included, and returns the body for parsing. */
  const secretWrite = async (request: Request): Promise<string> => {
    record(request)
    const body = await request.text()
    b.secretBodies.push({ method: request.method, url: request.url, body, ifNoneMatch: request.headers.get('If-None-Match') })
    return body
  }
  const takeRefusal = () => {
    const r = b.refuseNextSecret
    if (r === null) return null
    b.refuseNextSecret = null
    return envelope(r.status, r.code, r.message, {}, r.detail)
  }
  const secretsNotConfigured = () => envelope(503, 'secrets_not_configured',
    'No secrets master key is configured, so secrets cannot be stored.',
    {}, 'Start drydock serve with --secrets-key; the installer creates the key.')

  return [
    http.post('/api/auth/session', async ({ request }) => {
      record(request)
      const now = Date.now()
      if (b.lockedUntil > now) {
        const ra = String(Math.ceil((b.lockedUntil - now) / 1000))
        return envelope(429, 'locked_out', 'Too many failed sign-ins. Wait before trying again.', { 'Retry-After': ra })
      }
      let password: unknown
      try {
        password = ((await request.json()) as { password?: unknown }).password
      } catch {
        password = undefined
      }
      if (typeof password !== 'string' || password === '') {
        return envelope(400, 'bad_request', 'Send a JSON body with a password.')
      }
      if (b.notConfigured) {
        return envelope(503, 'not_configured', 'Drydock has no password yet. Run `drydock passwd` on the host.')
      }
      if (password !== MOCK_PASSWORD) {
        b.failures++
        if (b.failures >= LOCKOUT_AFTER) b.lockedUntil = now + LOCKOUT_SECONDS * 1000
        return envelope(401, 'bad_password', 'That password is not right.')
      }
      // internal/api's sign-in: 200 with the failures since the last
      // success (design §12), or the bare 204 when there were none.
      const failed = b.failures
      b.failures = 0
      b.signedIn = true
      if (!b.devices.some((d) => d.is_current)) b.devices = sampleDevices(now)
      if (failed > 0) return HttpResponse.json({ failed_attempts: failed, failed_sources: ['192.0.2.66'] })
      return new HttpResponse(null, { status: 204 })
    }),

    http.get('/api/auth/session', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const cur = b.devices.find((d) => d.is_current)
      const body: SessionInfo = { current: cur?.id ?? '', devices: b.devices }
      return HttpResponse.json(body, { headers: { 'Cache-Control': 'no-store' } })
    }),

    http.delete('/api/auth/session', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      // The server refuses the ?all=true this route once took (phase T).
      if (new URL(request.url).searchParams.has('all')) {
        return envelope(400, 'bad_request', 'Sign out everywhere is DELETE /api/auth/sessions.')
      }
      b.devices = b.devices.filter((d) => !d.is_current)
      b.signedIn = false
      return new HttpResponse(null, { status: 204 })
    }),

    http.delete('/api/auth/sessions', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      b.devices = []
      b.signedIn = false
      return new HttpResponse(null, { status: 204 })
    }),

    http.get('/api/repos', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      if (!b.appConfigured) return appNotConfigured()
      return HttpResponse.json(catalogView(b), { headers: { 'Cache-Control': 'no-store' } })
    }),

    http.post('/api/repos/refresh', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      if (!b.appConfigured) return appNotConfigured()
      // Concurrent refreshes are joined, as Catalog.Trigger joins them.
      if (b.pendingRefreshes === 0) {
        b.pendingRefreshes = 1
        if (b.refreshMode === 'auto') setTimeout(() => completeRefresh(b), b.refreshDelayMs)
      }
      return HttpResponse.json({}, { status: 202 })
    }),

    http.get('/api/workspaces', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      return HttpResponse.json(workspaceList(b), { headers: { 'Cache-Control': 'no-store' } })
    }),

    // POST /api/workspaces, checked in the order the server's one IMMEDIATE
    // transaction checks it: the body, the repository, the duplicate, the cap.
    http.post('/api/workspaces', async ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      if (!b.appConfigured) return appNotConfigured()
      let body: { repository_id?: unknown; branch?: unknown } | null
      try {
        body = (await request.json()) as typeof body
      } catch {
        body = null
      }
      const repoId = body?.repository_id
      const branch = body?.branch
      if (body === null || typeof body !== 'object' || !Number.isInteger(repoId)
        || (branch !== undefined && (typeof branch !== 'string' || branch === ''))) {
        return envelope(400, 'bad_request', 'Send a JSON body with a repository_id.')
      }
      const repo = b.repos.find((r) => r.id === repoId)
      if (repo === undefined || repo.removed) return envelope(404, 'not_found', 'No such repository.')
      const rows = Object.values(b.workspaces)
      // One repository, one workspace, until a delete finishes (design §5):
      // a row in any state — failed, stopped and deleting included — refuses.
      if (rows.some((w) => w.repository_id === repoId)) {
        return envelope(409, 'in_progress', 'That repository already has a workspace.')
      }
      const full = diskFull()
      if (full !== null) return full
      if (rows.filter((w) => OCCUPYING.has(w.state)).length >= b.capacity) return atCapacity()
      const id = nextWorkspaceId(b)
      const failAt = b.failNext ?? undefined
      b.failNext = null
      schedule(b, id, cloneScript(b, repo.id, id, failAt, typeof branch === 'string' ? branch : repo.default_branch), 'create')
      return HttpResponse.json({ id }, { status: 202 })
    }),

    http.get('/api/workspaces/:id', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const w = b.workspaces[String(params.id)]
      if (w === undefined) return envelope(404, 'not_found', 'No such workspace.')
      return HttpResponse.json(workspaceDetail(b, w), { headers: { 'Cache-Control': 'no-store' } })
    }),

    http.post('/api/workspaces/:id/start', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      const w = b.workspaces[id]
      if (w === undefined) return envelope(404, 'not_found', 'No such workspace.')
      if (w.state !== 'stopped' && w.state !== 'failed') {
        return envelope(409, 'in_progress', 'The workspace is not stopped or failed.')
      }
      // A start takes a container slot, so the cap applies as to a create.
      const full = diskFull()
      if (full !== null) return full
      if (Object.values(b.workspaces).filter((x) => OCCUPYING.has(x.state)).length >= b.capacity) return atCapacity()
      const failAt = b.failNext ?? undefined
      b.failNext = null
      schedule(b, id, startScript(b, id, failAt), 'start')
      return HttpResponse.json({}, { status: 202 })
    }),

    // Phase 6 (internal/api/workspace_routes.go, internal/provision
    // lifecycle.go): each answers 202 {} once its job is started.
    http.post('/api/workspaces/:id/stop', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      const w = b.workspaces[id]
      if (w === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      // Only a running workspace with nothing in flight stops: a build is
      // refused rather than cancelled (design §6).
      if (w.state !== 'running' || b.jobs[id] !== undefined) return busy()
      scheduleStop(b, id)
      return HttpResponse.json({}, { status: 202 })
    }),

    // Phase 5 (internal/api/supervisor_routes.go): start or restart the
    // session server, on a running workspace with nothing in flight.
    http.post('/api/workspaces/:id/supervisor', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      const w = b.workspaces[id]
      if (w === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      if (!b.supervisor) return envelope(501, 'not_implemented', 'Not implemented.')
      if (w.state !== 'running' || b.jobs[id] !== undefined) {
        return envelope(409, 'in_progress', 'The session server can be restarted only on a running workspace with nothing else in progress.')
      }
      schedule(b, id, supervisorScript(b, id), 'supervisor')
      return HttpResponse.json({}, { status: 202 })
    }),

    // The session server's log: redacted lines, in memory on the server.
    // Design §12's build log: what the server holds of the latest failed up.
    http.get('/api/workspaces/:id/build-log', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const w = b.workspaces[String(params.id)]
      if (w === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      return HttpResponse.json(w.buildLog ?? { lines: [], at: null, held: false })
    }),

    http.get('/api/workspaces/:id/logs', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      const w = b.workspaces[id]
      if (w === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      if (!b.supervisor || !w.supervisor) return HttpResponse.json({ lines: [], truncated: false, held: false })
      const at = w.supervisor.at
      const env = mockEnvironmentId(id)
      const text = [
        '— Starting the session server.', 'Remote Control v2.1.289', 'Spawn mode: worktree',
        'Max concurrent sessions: 4', `Environment ID: ${env}`, '·✔︎· Connected · repo',
        '    Capacity: 1/4 · New sessions will be created in an isolated worktree',
        `Continue coding in the Claude mobile app or https://claude.ai/code?environment=${env}`,
        'token in output: [redacted]',
      ]
      return HttpResponse.json({ lines: text.map((t, i) => ({ n: i + 1, at, text: t })), truncated: false, held: true })
    }),

    // Rebuild is start's run with --remove-existing-container: from step 3,
    // or step 2 for a failed clone — the same events as a start.
    http.post('/api/workspaces/:id/rebuild', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      if (!b.appConfigured) {
        return envelope(503, 'app_not_configured', 'No GitHub App is configured, so Drydock cannot clone, start or rebuild a workspace.')
      }
      const id = String(params.id)
      const w = b.workspaces[id]
      if (w === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      if (b.jobs[id] !== undefined || !['running', 'stopped', 'failed'].includes(w.state)) return busy()
      // A running workspace holds its slot already; a stopped or failed one takes one.
      if (w.state !== 'running' && Object.values(b.workspaces).filter((x) => OCCUPYING.has(x.state)).length >= b.capacity) {
        return atCapacity()
      }
      const failAt = b.failNext ?? undefined
      b.failNext = null
      schedule(b, id, startScript(b, id, failAt, true), 'rebuild')
      return HttpResponse.json({}, { status: 202 })
    }),

    // Design §6's host-access approval (internal/api/workspace_routes.go
    // approve and decline). Approve takes the hash the page showed and
    // refuses any other; it records the approval, writes config.approved, and
    // continues the stopped run as a start (or a rebuild) under the cap.
    http.post('/api/workspaces/:id/config-approval', async ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      const w = b.workspaces[id]
      if (w === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      const text = await request.text()
      b.approvalBodies.push(text)
      const body = strictBody(text, { hash: 'string' })
      if (body === null || body.hash === '') return envelope(400, 'bad_request', 'The request needs the hash of the host access being approved.')
      if (w.state !== 'stopped' || !w.approval || b.jobs[id] !== undefined) {
        return envelope(409, 'approval_not_pending', 'This workspace is not waiting for a host-access approval.')
      }
      if (body.hash !== w.approval.hash) {
        return envelope(409, 'approval_stale', 'The configuration changed after it was shown, so nothing was approved. Review the new request.')
      }
      const full = diskFull()
      if (full !== null) return full
      if (Object.values(b.workspaces).filter((x) => OCCUPYING.has(x.state)).length >= b.capacity) return atCapacity()
      const cur = b.hostAccess[w.repository_id]
      if (cur !== undefined) b.approved[w.repository_id] = structuredClone(cur)
      emit(b, 'config.approved', {
        workspace_id: id, level: 'warn', message: "Host access approved for this repository's configuration.",
        data: { repository_id: w.repository_id, hash: w.approval.hash },
      })
      schedule(b, id, startScript(b, id, undefined, w.approvalRebuild === true), 'approve')
      return HttpResponse.json({}, { status: 202 })
    }),
    http.delete('/api/workspaces/:id/config-approval', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      const w = b.workspaces[id]
      if (w === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      if (w.state !== 'stopped' || !w.approval || b.jobs[id] !== undefined) {
        return envelope(409, 'approval_not_pending', 'This workspace is not waiting for a host-access approval.')
      }
      const detail = 'Host access was not approved, so the workspace stays stopped. Start asks again.'
      emit(b, 'workspace.state', { workspace_id: id, message: `Stopped. ${detail}`, data: { state: 'stopped', from: 'stopped', detail } })
      return HttpResponse.json({}, { status: 202 })
    }),

    // DELETE ?confirm=<full_name>, compared exactly — no trimming, no case
    // folding. A delete in flight is joined, one that stuck is resumed, and
    // any other job is cancelled first.
    http.delete('/api/workspaces/:id', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      const w = b.workspaces[id]
      if (w === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      const fullName = b.repos.find((r) => r.id === w.repository_id)?.full_name ?? ''
      const confirm = new URL(request.url).searchParams.get('confirm') ?? ''
      if (fullName === '' || confirm !== fullName) {
        return envelope(400, 'confirm_mismatch', "To delete this workspace, confirm with the repository's full name, exactly.")
      }
      scheduleDelete(b, id)
      return HttpResponse.json({}, { status: 202 })
    }),

    // The port registry (PF §6, §13 step 4), internal/api/port_routes.go:
    // every mutation 202 and settled by its one port.* event, which carries
    // the row; refusals as writePortError answers them.
    http.get('/api/workspaces/:id/ports', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      if (b.workspaces[id] === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      const hidden = new URL(request.url).searchParams.get('hidden') === 'true'
      const ports = Object.values(b.ports)
        .filter((p) => p.workspace_id === id && !p.retired && (hidden || !p.hidden))
        .sort((x, y) => x.container_port - y.container_port)
        .map((p) => portView(b, p))
      return HttpResponse.json({ ports, previews: b.previewDomain !== null, discovery: b.discoveryReported[id] ?? 'ok' } satisfies PortList)
    }),

    // POST …/ports/rescan (§13 step 5): 202, then a scan that answers it
    // with port.scanned — at once in 'auto' mode, by a spec's scanPorts in
    // 'manual'.
    http.post('/api/workspaces/:id/ports/rescan', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      const w = b.workspaces[id]
      if (w === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      if (w.state === 'deleting') return envelope(409, 'in_progress', 'This workspace is being deleted.')
      if (b.scanMode === 'auto') setTimeout(() => scanPorts(b, [id]), 0)
      return HttpResponse.json({}, { status: 202 })
    }),

    http.post('/api/workspaces/:id/ports', async ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      const body = strictBody(await request.text(),
        { container_port: 'number', label: 'string', upstream_scheme: 'string', host_header: 'string' })
      const port = body?.container_port
      if (body === null || typeof port !== 'number' || !Number.isInteger(port)) {
        return envelope(400, 'bad_request', 'The request needs a container_port, and optionally a label, upstream_scheme and host_header.')
      }
      if (port < 1 || port > 65535) return envelope(400, 'bad_request', 'A port is a number from 1 to 65535.')
      const scheme = body.upstream_scheme ?? 'http'
      const hostHeader = body.host_header ?? 'localhost'
      if (scheme !== 'http' && scheme !== 'https') return envelope(400, 'bad_request', 'upstream_scheme is http or https.')
      if (hostHeader !== 'localhost' && hostHeader !== 'passthrough') return envelope(400, 'bad_request', 'host_header is localhost or passthrough.')
      const label = typeof body.label === 'string' ? body.label.trim() : ''
      if (label.length > 100 || /\p{Cc}/u.test(label)) return envelope(400, 'bad_request', 'A label is at most 100 bytes of one line.')
      const w = b.workspaces[id]
      if (w === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      if (w.state === 'deleting') return envelope(409, 'in_progress', 'This workspace is being deleted.')
      const live = Object.values(b.ports).filter((p) => p.workspace_id === id && !p.retired)
      if (live.length >= 64) return envelope(409, 'too_many_ports', 'This workspace lists as many ports as it may. Remove one first.')
      if (live.some((p) => p.container_port === port)) {
        return envelope(409, 'port_exists', 'This workspace already lists that port. Enable it where it is.')
      }
      const row = addMockPort(b, id, port, { label: label === '' ? null : label, hostHeader, scheme })
      return HttpResponse.json({ id: row.id }, { status: 202 })
    }),

    http.patch('/api/workspaces/:id/ports/:port', async ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      const body = strictBody(await request.text(), PORT_PATCH_FIELDS)
      if (body === null || Object.keys(body).length === 0) {
        return envelope(400, 'bad_request', 'The request changes one or more of enabled, hidden, label and host_header.')
      }
      if (body.host_header !== undefined && body.host_header !== 'localhost' && body.host_header !== 'passthrough') {
        return envelope(400, 'bad_request', 'host_header is localhost or passthrough.')
      }
      const label = typeof body.label === 'string' ? body.label.trim() : undefined
      if (label !== undefined && (label.length > 100 || /\p{Cc}/u.test(label))) {
        return envelope(400, 'bad_request', 'A label is at most 100 bytes of one line.')
      }
      if (body.enabled === true && b.previewDomain === null) {
        return envelope(503, 'previews_not_configured', 'No preview domain is configured, so no port can be previewed.',
          {}, 'Install with --preview-domain and its wildcard certificate.')
      }
      const w = b.workspaces[id]
      if (w === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      const cur = b.ports[String(params.port)]
      if (cur === undefined || cur.retired || cur.workspace_id !== id) return envelope(404, 'not_found', 'This workspace lists no such port.')
      if (body.enabled === true && w.state === 'deleting') return envelope(409, 'in_progress', 'This workspace is being deleted.')
      if (body.enabled === true && cur.observed_state === 'listening' && loopbackAddr(cur.bind_addr)) {
        return envelope(409, 'port_loopback',
          'This port is listening on loopback only, which nothing outside the container can reach. Start the dev server with --host 0.0.0.0.')
      }
      const next: MockPort = {
        ...cur,
        ...(typeof body.hidden === 'boolean' ? { hidden: body.hidden } : {}),
        ...(label !== undefined ? { label: label === '' ? null : label } : {}),
        ...(body.host_header !== undefined ? { host_header: body.host_header as 'localhost' | 'passthrough' } : {}),
        ...(typeof body.enabled === 'boolean' ? { enabled: body.enabled } : {}),
      }
      b.ports[cur.id] = next
      // One event per PATCH, as Update writes: the switch's when it was named.
      const kind = typeof body.enabled === 'boolean' ? (body.enabled ? 'port.enabled' : 'port.disabled') : 'port.updated'
      const view = portView(b, next)
      const message = kind === 'port.enabled' ? `Port ${next.container_port} previewed at ${view.url}.`
        : kind === 'port.disabled' ? `Port ${next.container_port} no longer previewed.` : `Port ${next.container_port} updated.`
      emit(b, kind, { workspace_id: id, message, data: { port: view } })
      return HttpResponse.json({}, { status: 202 })
    }),

    http.delete('/api/workspaces/:id/ports/:port', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      if (b.workspaces[id] === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      const cur = b.ports[String(params.port)]
      if (cur === undefined || cur.retired || cur.workspace_id !== id) return envelope(404, 'not_found', 'This workspace lists no such port.')
      b.ports[cur.id] = { ...cur, retired: true, enabled: false }
      emit(b, 'port.retired', {
        workspace_id: id, message: `Port ${cur.container_port} removed from the ports list.`,
        data: { port_id: cur.id, container_port: cur.container_port },
      })
      return HttpResponse.json({}, { status: 202 })
    }),

    http.get('/api/workspaces/:id/ports/:port/probe', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const id = String(params.id)
      const w = b.workspaces[id]
      if (w === undefined) return envelope(404, 'not_found', 'There is no such workspace.')
      const cur = b.ports[String(params.port)]
      if (cur === undefined || cur.retired || cur.workspace_id !== id) return envelope(404, 'not_found', 'This workspace lists no such port.')
      const n = cur.container_port
      // internal/preview Probe: a loopback-only port from the row, with no
      // dial; then OutcomeSentence's words, a refusal on a port seen gone
      // saying nothing listens.
      const result: ProbeResult = cur.observed_state === 'listening' && loopbackAddr(cur.bind_addr)
        ? { outcome: 'loopback', message: loopbackSentence(bindWhere(cur.bind_addr, n)) }
        : w.state !== 'running'
          ? { outcome: 'not_running', message: "This workspace has no running container to reach." }
          : mockSockets(b, id).some((s) => s.port === n && !loopbackAddr(s.bind))
            ? { outcome: 'answering', message: `Something is answering on port ${n} in this workspace's container.` }
            : cur.observed_state === 'gone'
              ? {
                outcome: 'not_listening',
                message: `Nothing is listening on port ${n} in this workspace's container: the dev server has not been started, or it has stopped.`,
              }
              : {
                outcome: 'refused',
                message: `Nothing is answering on port ${n} in this workspace's container. Is the dev server running, and listening on 0.0.0.0 rather than 127.0.0.1?`,
              }
      return HttpResponse.json(result)
    }),

    // The Claude identity (design §7.3) and the login handshake (§7.2),
    // internal/api/claude_routes.go.
    http.get('/api/auth/claude', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      return HttpResponse.json({ identity: b.identity, login: b.login }, { headers: { 'Cache-Control': 'no-store' } })
    }),

    http.post('/api/auth/claude/login', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      if (b.login !== null && loginLive(b.login.phase)) return envelope(409, 'in_progress', 'A Claude login is already in progress.')
      const id = (++b.idSeq).toString(16).padStart(24, '0')
      setLogin(b, {
        login_id: id, phase: 'starting', url: null, deadline: null, started_at: new Date().toISOString(),
        ended_at: null, attempts: 0, problem: null,
        message: 'Starting a login container for Claude. One sign-in covers every workspace.',
      })
      if (b.loginMode === 'auto') setTimeout(() => loginReady(b), 0)
      return HttpResponse.json({ login_id: id }, { status: 202 })
    }),

    // The code goes into loginBodies (the spec's control) and is otherwise
    // compared and dropped, as the server types it and keeps nothing.
    http.post('/api/auth/claude/login/:lid/code', async ({ request, params }) => {
      record(request)
      const body = await request.text()
      b.loginBodies.push({ url: request.url, body })
      if (!b.signedIn) return unauthenticated()
      let code: unknown
      try {
        const parsed = JSON.parse(body) as Record<string, unknown>
        if (Object.keys(parsed).length !== 1) throw new Error('fields')
        code = parsed.code
      } catch {
        return envelope(400, 'bad_request', 'The body must be {"code": "..."}.')
      }
      if (typeof code !== 'string') return envelope(400, 'bad_request', 'The body must be {"code": "..."}.')
      const rule = checkCodeShape(code)
      if (rule !== null) return envelope(400, 'login_code_invalid', 'That does not look like a whole login code.', {}, rule)
      const l = b.login
      if (l === null || l.login_id !== String(params.lid)) return envelope(404, 'not_found', 'No such login.')
      if (!loginLive(l.phase)) return envelope(409, 'login_ended', 'That login has ended. Start a new one.')
      if (!acceptsCode(l.phase)) return envelope(409, 'login_not_awaiting_code', 'The login is not waiting for a code right now.')
      b.loginPending = code.trim() === b.loginAccepts
      setLogin(b, { ...l, phase: 'submitting', attempts: l.attempts + 1, message: 'Checking the code with Claude.' })
      if (b.loginMode === 'auto') setTimeout(() => loginVerdict(b), 0)
      return HttpResponse.json({}, { status: 202 })
    }),

    http.delete('/api/auth/claude/login/:lid', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const l = b.login
      if (l === null || l.login_id !== String(params.lid)) return envelope(404, 'not_found', 'No such login.')
      if (!loginLive(l.phase)) return envelope(409, 'login_ended', 'That login has already ended.')
      b.loginPending = null
      setTimeout(() => endLogin(b, 'cancelled', 'The login was cancelled.'), 0)
      return HttpResponse.json({}, { status: 202 })
    }),

    // A check reads the stored login again and answers the request as the
    // watch does after a 202 (finishIdentityCheck): auth.identity only for a
    // change, auth.identity_checked for none. A POST while a check runs is
    // answered by the check after it; `manual` holds the check for the spec.
    // The web terminal (internal/api terminal_routes.go), with a synthetic
    // screen: Enter at the style, then a link and a code prompt, then a
    // prompt that /exit ends.
    http.get('/api/terminals', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const t = b.terminal
      return HttpResponse.json({ terminals: t === null ? [] : [{ ...terminalView(t), mine: t.mine }] }, { headers: { 'Cache-Control': 'no-store' } })
    }),
    http.post('/api/terminals', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      if (b.terminal !== null) return envelope(409, 'in_progress', 'A sign-in terminal is already open.', {}, b.terminal.id)
      const t = openMockTerminal(b)
      return HttpResponse.json({ terminal_id: t.id }, { status: 202 })
    }),
    http.get('/api/terminals/:tid/screen', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const t = b.terminal
      if (t === null || !t.mine || t.id !== params.tid) return envelope(404, 'not_found', 'No such terminal.')
      const enc = new TextEncoder()
      let send: ((f: unknown) => void) | null = null
      const body = new ReadableStream<Uint8Array>({
        start(ctl) {
          send = (f) => {
            ctl.enqueue(enc.encode(`data: ${JSON.stringify(f)}\n\n`))
            if ((f as { terminal: { state: string } }).terminal.state === 'ended') {
              b.terminalStreams.delete(send!)
              ctl.close()
            }
          }
          b.terminalStreams.add(send)
          const drop = () => {
            b.terminalStreams.delete(send!)
            b.terminalDrops.delete(drop)
            ctl.close()
          }
          b.terminalDrops.add(drop)
          send(terminalFrame(t))
        },
        cancel() { if (send !== null) b.terminalStreams.delete(send) },
      })
      return new HttpResponse(body, { headers: { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-store' } })
    }),
    http.post('/api/terminals/:tid/input', async ({ request, params }) => {
      const url = new URL(request.url)
      const body = await request.text()
      record(request)
      if (!b.signedIn) return unauthenticated()
      const t = b.terminal
      if (t === null || !t.mine || t.id !== params.tid) return envelope(404, 'not_found', 'No such terminal.')
      b.terminalInputs.push({ query: url.search, body })
      const type = url.searchParams.get('type')
      const key = url.searchParams.get('key')
      if (t.lines[0]!.includes('text style') && (key === 'enter' || type === 'line')) {
        t.lines = ['Open this link to sign in:', 'https://claude.com/cai/oauth/authorize?mock=1', 'Paste code here if prompted >']
      } else if (type === 'line' && t.lines[0]!.startsWith('Open this link')) {
        // Any code signs in, but `console`, which stands for an Anthropic
        // Console (API key) login: it leaves no claude.ai login (S6).
        if (body !== 'console') b.identity = identityView('ok')
        t.lines = ['Login successful.', '[mock] Type /exit to leave.', '>']
      } else if (type === 'line' && body === '/exit') {
        endMockTerminal(b, 'exited', 0)
        return new HttpResponse(null, { status: 204 })
      }
      pushTerminal(b)
      return new HttpResponse(null, { status: 204 })
    }),
    http.post('/api/terminals/:tid/resize', async ({ request, params }) => {
      const parsed = (await request.json().catch(() => null)) as { cols?: number; rows?: number } | null
      record(request)
      if (!b.signedIn) return unauthenticated()
      const t = b.terminal
      if (t === null || !t.mine || t.id !== params.tid) return envelope(404, 'not_found', 'No such terminal.')
      t.cols = parsed?.cols ?? t.cols
      t.rows = parsed?.rows ?? t.rows
      pushTerminal(b)
      return new HttpResponse(null, { status: 204 })
    }),
    http.delete('/api/terminals/:tid', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      if (b.terminal === null || b.terminal.id !== params.tid) return envelope(404, 'not_found', 'No such terminal.')
      endMockTerminal(b, 'closed')
      return HttpResponse.json({}, { status: 202 })
    }),

    http.post('/api/auth/claude/check', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      b.identityChecks++
      if (b.identityWatchStopped) return envelope(503, 'unavailable', 'Drydock is shutting down.')
      const running = b.identityCheck !== null
      startIdentityCheck(b, true)
      if (!running && b.identityCheckMode === 'auto') scheduleIdentityCheck(b)
      return HttpResponse.json({}, { status: 202 })
    }),

    // /api/secrets (design §10, internal/api/secret_routes.go). 200 and 204,
    // not 202. No route returns a value: secretMeta has nowhere to put one.
    http.get('/api/secrets', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      if (!b.secretsKey) return secretsNotConfigured()
      const secrets = Object.values(b.secrets).sort((x, y) => x.name.localeCompare(y.name)).map((s) => secretMeta(b, s))
      return HttpResponse.json({ secrets, undeliverable: b.undeliverable }, { headers: { 'Cache-Control': 'no-store' } })
    }),

    http.put('/api/secrets/:name/grants', async ({ request, params }) => {
      const body = await secretWrite(request)
      if (!b.signedIn) return unauthenticated()
      if (!b.secretsKey) return secretsNotConfigured()
      const forced = takeRefusal()
      if (forced) return forced
      const parsed = strictBody(body, { repository_ids: 'ints', all_repos: 'boolean' })
      if (parsed === null) return envelope(400, 'bad_request', 'Send a JSON object with the documented fields.')
      const s = b.secrets[String(params.name)]
      if (s === undefined) return envelope(404, 'not_found', 'There is no secret by that name.')
      const ids = [...new Set((parsed.repository_ids as number[] | null | undefined) ?? [])]
      const unknown = ids.find((id) => !b.repos.some((r) => r.id === id))
      if (unknown !== undefined) {
        return envelope(400, 'unknown_repository', 'That repository is not in the catalog.', {},
          `No repository has id ${unknown}. Refresh the repository list and try again.`)
      }
      s.grants = ids
      s.all_repos = parsed.all_repos === true
      const meta = secretMeta(b, s)
      emit(b, 'secret.grants', {
        message: s.all_repos ? `Granted the secret ${s.name} to every repository.` : `Granted the secret ${s.name} to ${ids.length} repositories.`,
        data: { secret: meta },
      })
      return HttpResponse.json({ secret: meta })
    }),

    http.put('/api/secrets/:name', async ({ request, params }) => {
      const body = await secretWrite(request)
      if (!b.signedIn) return unauthenticated()
      if (!b.secretsKey) return secretsNotConfigured()
      const forced = takeRefusal()
      if (forced) return forced
      // If-None-Match: * makes the PUT a create, which never replaces
      // (internal/api secret_routes.go put): any other value is a bad request.
      const inm = request.headers.get('If-None-Match')
      if (inm !== null && inm.trim() !== '*') {
        return envelope(400, 'bad_request', 'If-None-Match is only understood as *: create, never replace.')
      }
      const createOnly = inm !== null
      const parsed = strictBody(body, { value: 'string', reach: 'string', description: 'string' })
      if (parsed === null) return envelope(400, 'bad_request', 'Send a JSON object with the documented fields.')
      const name = String(params.name)
      // An absent value keeps the stored one; "" is a value, and refused
      // (internal/api optionalValue). A null fails strictBody's type check
      // above, as the server's decoder refuses it.
      const kept = !('value' in parsed)
      if (createOnly && kept) {
        return envelope(400, 'secret_value_required', 'A new secret needs a value.', {}, 'A create has no stored value to keep.')
      }
      const reach = String(parsed.reach ?? '')
      const description = String(parsed.description ?? '')
      // internal/secrets Put's order: name, value, reach, description.
      for (const r of [checkName(name), kept ? null : checkValue(String(parsed.value)), checkReach(reach), checkDescription(description)]) {
        if (r !== null) return refused(r, name)
      }
      const now = new Date().toISOString()
      const cur = b.secrets[name]
      if (createOnly && cur !== undefined) {
        return envelope(412, 'secret_exists', 'A secret by that name already exists.', {},
          'Nothing was changed. Edit that secret to replace its value.')
      }
      if (kept && cur === undefined) {
        return envelope(400, 'secret_value_required', 'A new secret needs a value.', {},
          'There is no secret by this name, so there is no stored value to keep.')
      }
      const value = kept ? cur!.value : String(parsed.value)
      const res: PutSecretResult = {
        created: cur === undefined, rotated: false,
        stale: { new_commands: [], needs_supervisor_restart: [] },
        secret: undefined as unknown as SecretMeta,
      }
      if (cur === undefined) {
        b.secrets[name] = {
          name, value, reach, description, all_repos: false, grants: [], created_at: now, rotated_at: null,
          last_access_at: null, accessed_by: [],
        }
      } else {
        res.rotated = cur.value !== value
        b.secrets[name] = { ...cur, value, reach, description, rotated_at: res.rotated ? now : cur.rotated_at }
      }
      const s = b.secrets[name]!
      if (res.rotated) res.stale = staleFor(b, s)
      res.secret = secretMeta(b, s)
      if (res.created) {
        emit(b, 'secret.created', { message: `Stored the secret ${name}. It is granted to nothing yet.`, data: { secret: res.secret } })
      } else if (res.rotated) {
        const n = res.stale.new_commands.length + res.stale.needs_supervisor_restart.length
        emit(b, 'secret.rotated', { message: `Rotated the secret ${name}; ${n} running workspaces hold it.`, data: { secret: res.secret, stale: res.stale } })
      } else {
        emit(b, 'secret.updated', { message: `Updated the reach and description of the secret ${name}; its value is unchanged.`, data: { secret: res.secret } })
      }
      // Storing a value again is how a row the key cannot open is repaired.
      if (!kept) repairDelivery(b, name, 'does_not_open')
      return HttpResponse.json(res)
    }),

    // API tokens (vscode-extension §4.2): the operator's session only. The
    // mint's 201 is the one body carrying a token; its event carries the
    // metadata alone, as internal/auth's does.
    http.get('/api/tokens', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const tokens = Object.values(b.tokens).sort((x, y) => y.created_at.localeCompare(x.created_at))
      return HttpResponse.json({ tokens }, { headers: { 'Cache-Control': 'no-store' } })
    }),

    http.post('/api/tokens', async ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const body = strictBody(await request.text(), { label: 'string', scopes: 'strings', expires_in_days: 'number' })
      const label = typeof body?.label === 'string' ? body.label.trim() : ''
      const scopes = Array.isArray(body?.scopes) ? (body.scopes as string[]) : []
      const days = typeof body?.expires_in_days === 'number' ? body.expires_in_days : 90
      const known = ['read', 'lifecycle', 'approve']
      if (body === null || label === '' || [...label].length > 100 || !scopes.includes('read') ||
        scopes.some((s, i) => !known.includes(s) || scopes.indexOf(s) !== i) ||
        !Number.isInteger(days) || days < 1 || days > 365) {
        return envelope(400, 'bad_request', 'That is not a token Drydock can mint.')
      }
      const now = Date.now()
      const id = `tok_${(++b.idSeq).toString(16).padStart(20, '0')}`
      const chars = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_'
      const rnd = new Uint8Array(43)
      crypto.getRandomValues(rnd)
      const token = 'drydock_' + Array.from(rnd, (n) => chars[n % 64]).join('')
      const meta: ApiTokenMeta = {
        id, label, scopes: known.filter((s) => scopes.includes(s)),
        created_at: new Date(now).toISOString(), last_used_at: null,
        expires_at: new Date(now + days * 86400e3).toISOString(), revoked_at: null,
      }
      b.tokens[id] = meta
      b.tokenValues[id] = token
      emit(b, 'api_token.created', { message: 'An API token was created.', data: { token: { ...meta } } })
      return HttpResponse.json({ ...meta, token }, { status: 201, headers: { 'Cache-Control': 'no-store' } })
    }),

    http.delete('/api/tokens/:id', ({ request, params }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      const t = b.tokens[String(params.id)]
      if (t === undefined || t.revoked_at !== null) return envelope(404, 'not_found', 'There is no such live token.')
      t.revoked_at = new Date().toISOString()
      emit(b, 'api_token.revoked', { message: 'An API token was revoked.', data: { token: { ...t } } })
      return HttpResponse.json({}, { status: 202 })
    }),

    http.delete('/api/secrets/:name', async ({ request, params }) => {
      await secretWrite(request)
      if (!b.signedIn) return unauthenticated()
      if (!b.secretsKey) return secretsNotConfigured()
      const forced = takeRefusal()
      if (forced) return forced
      const name = String(params.name)
      if (b.secrets[name] === undefined) return envelope(404, 'not_found', 'There is no secret by that name.')
      delete b.secrets[name]
      emit(b, 'secret.deleted', { message: `Deleted the secret ${name}.`, data: { name } })
      repairDelivery(b, name)
      return new HttpResponse(null, { status: 204 })
    }),

    // The stream. The gate first, as internal/api runs it: a 401 here is
    // what closes an EventSource for good (frontend §2.3).
    http.get('/api/events', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      return undefined // fall through to the stream itself
    }),
    sse<{ message: string; resync: string }>('/api/events', ({ request, client }) => {
      // Replay after Last-Event-ID, or a named resync when the gap is wider
      // than the window — events_routes.go's rules.
      // The header, or the query a hard retry carries; the header wins, as
      // on the server (internal/api/events_routes.go).
      const h = request.headers.get('Last-Event-ID') ?? new URL(request.url).searchParams.get('last_event_id')
      if (h !== null) {
        const last = Number(h)
        const first = b.events[0]?.id ?? 1
        const behind = b.events.filter((e) => e.id > last)
        const latest = b.events[b.events.length - 1]?.id ?? 0
        if (!Number.isInteger(last) || last < 0 || (behind.length > 0 && last < first - 1) || behind.length > b.replayWindow) {
          client.send({ id: String(latest), event: 'resync', data: '{}' })
        } else {
          for (const e of behind) client.send({ id: String(e.id), data: JSON.stringify(e) })
        }
      }
      const sub = (e: StreamEvent) => {
        if (!b.signedIn) {
          client.close()
          b.subscribers.delete(sub)
          return
        }
        client.send({ id: String(e.id), data: JSON.stringify(e) })
      }
      b.subscribers.add(sub)
      b.streams.add(client)
      request.signal.addEventListener('abort', () => {
        b.subscribers.delete(sub)
        b.streams.delete(client)
      })
    }),

    // The gate, for every other /api path: 401 before anything else, then a
    // JSON 404. Never HTML. (The real server answers its declared-but-unbuilt
    // routes 501; nothing in Phase 1's UI calls one.)
    http.all('/api/*', ({ request }) => {
      record(request)
      if (!b.signedIn) return unauthenticated()
      return envelope(404, 'not_found', 'No such API route.')
    }),
  ]
}
