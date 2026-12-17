// A workspace's own Claude Code in the per-workspace mode
// (per-workspace-claude design): written by views and by workspace.claude,
// each the whole ClaudeView, newest wins; held to the server's words; and
// *Restart to apply secret changes* derived from secret.* events too.

import { describe, expect, it } from 'vitest'
import type { ClaudeView, StreamEvent, WorkspaceView } from './types'
import { WS, listBody, wsView } from './reducer.fixtures'
import { emptyEntities, reduce, reduceAll, secretsChanged, toClaude, type Entities } from './reducer'
import { claudeCard } from './lib/claudeCard'
import { cardStatus } from './lib/workspaceCard'

const T0 = '2026-12-01T10:00:00Z'
const view = (over: Partial<ClaudeView> = {}): ClaudeView => ({
  signin: 'signed_in', signin_checked_at: T0, session: 'running', session_started_at: T0, session_detail: null,
  version: '2.1.300', version_fallback: false, secrets_changed: false, ...over,
})
const list = (at: number, over: Partial<WorkspaceView>): Entities =>
  reduce(emptyEntities(), { type: 'workspaces', at, view: listBody(wsView(over)) })
const claudeEv = (id: number, c: ClaudeView): StreamEvent =>
  ({ id, workspace_id: WS, kind: 'workspace.claude', message: 'm', level: 'info', at: T0, data: { claude: c } })
const secretEv = (id: number, kind: string, at: string): StreamEvent =>
  ({ id, kind, message: 'm', level: 'info', at, data: { secret: { id: 's1', name: 'X' } } })
const apply = (e: Entities, evs: StreamEvent[]) => reduceAll(e, evs.map((event) => ({ type: 'event' as const, event })))

describe('the claude entity', () => {
  it('comes from the view, and a body without the field keeps it', () => {
    const e = list(20, { claude: view() })
    expect(e.workspaces[WS]!.claude).toMatchObject({ signin: 'signed_in', session: 'running', version: '2.1.300' })
    const later = reduce(e, { type: 'workspaces', at: 30, view: listBody(wsView()) })
    expect(later.workspaces[WS]!.claude).not.toBeNull()
    // A null is a value, and clears it.
    const cleared = reduce(e, { type: 'workspaces', at: 40, view: listBody(wsView({ claude: null })) })
    expect(cleared.workspaces[WS]!.claude).toBeNull()
  })

  it('workspace.claude replaces it, and an older one does not', () => {
    const e = apply(list(20, { claude: view() }), [claudeEv(25, view({ session: 'parked', session_detail: 'why' }))])
    expect(e.workspaces[WS]!.claude).toMatchObject({ session: 'parked', sessionDetail: 'why' })
    const stale = apply(e, [claudeEv(22, view({ session: 'none' }))])
    expect(stale.workspaces[WS]!.claude!.session).toBe('parked')
    // A view older than the event changes nothing either.
    const old = reduce(e, { type: 'workspaces', at: 24, view: listBody(wsView({ claude: view({ session: 'none' }) })) })
    expect(old.workspaces[WS]!.claude!.session).toBe('parked')
  })

  it('holds the server to its words', () => {
    expect(toClaude({ ...view(), signin: 'yes', session: 'zooming' })).toMatchObject({ signin: null, session: null })
    expect(toClaude('nope')).toBeNull()
    // The control: the words it knows pass.
    expect(toClaude(view({ signin: 'no_organization', session: 'backoff' }))).toMatchObject({ signin: 'no_organization', session: 'backoff' })
  })

  // The shared mode is retired from the UI (stage 3): its kinds, still in an
  // older log, are activity and nothing more. No entity is made from them.
  it('the retired shared-mode kinds reach the feed and change no entity', () => {
    const e = list(20, { claude: view() })
    const old: StreamEvent[] = [
      { id: 21, workspace_id: WS, kind: 'supervisor.state', message: 'The session server is serving.', level: 'info', at: T0,
        data: { state: 'serving', from: 'starting', reason: 'connected', detail: '', restart_count: 0 } },
      { id: 22, workspace_id: WS, kind: 'session.status', message: 'Capacity 1/4.', level: 'info', at: T0,
        data: { environment_id: 'env_x', url: 'https://claude.ai/code?environment=env_x', capacity_used: 1, capacity_total: 4, sessions: 1 } },
      { id: 23, kind: 'auth.identity', message: 'Signed out. Sign in again.', level: 'warn', at: T0, data: { state: 'blanked' } },
      { id: 24, kind: 'auth.identity_check_failed', message: 'The check failed.', level: 'warn', at: T0, data: {} },
    ]
    const after = apply(e, old)
    const { lastEventId: _a, feeds: _f, ...rest } = after
    const { lastEventId: _b, feeds: _g, ...restBefore } = e
    expect(rest).toEqual(restBefore)
    expect(after.feeds[WS]!.map((ev) => ev.kind)).toEqual(expect.arrayContaining(['supervisor.state', 'session.status']))
    // Control: a workspace.claude after them does change the entity.
    const changed = apply(after, [claudeEv(25, view({ session: 'none' }))])
    expect(changed.workspaces[WS]!.claude!.session).toBe('none')
    expect(changed.workspaces[WS]).not.toEqual(after.workspaces[WS])
  })
})

describe('Restart to apply secret changes', () => {
  it('follows a secret change after the session started, and not one before', () => {
    const e = list(20, { claude: view() })
    const w = () => e.workspaces[WS]!
    expect(secretsChanged(w(), e)).toBe(false)
    const before = apply(e, [secretEv(21, 'secret.rotated', '2026-12-01T09:00:00Z')])
    expect(secretsChanged(before.workspaces[WS]!, before)).toBe(false)
    const after = apply(e, [secretEv(21, 'secret.grants', '2026-12-01T11:00:00Z')])
    expect(secretsChanged(after.workspaces[WS]!, after)).toBe(true)
    expect(claudeCard(after.workspaces[WS]!, after).restartForSecrets).toBe(true)
    // A restart starts the session after the change: the mark goes.
    const restarted = apply(after, [claudeEv(30, view({ session_started_at: '2026-12-01T12:00:00Z' }))])
    expect(secretsChanged(restarted.workspaces[WS]!, restarted)).toBe(false)
  })

  it('takes the server’s verdict, and says nothing without a live session', () => {
    const e = list(20, { claude: view({ secrets_changed: true }) })
    expect(secretsChanged(e.workspaces[WS]!, e)).toBe(true)
    const none = apply(e, [claudeEv(21, view({ session: 'none', secrets_changed: true })), secretEv(22, 'secret.created', '2026-12-02T00:00:00Z')])
    expect(secretsChanged(none.workspaces[WS]!, none)).toBe(false)
  })
})

describe('the Claude half of the card', () => {
  const card = (c: Partial<ClaudeView>, state: WorkspaceView['state'] = 'running') => {
    const e = list(20, { state, claude: view(c) })
    return claudeCard(e.workspaces[WS]!, e)
  }
  it.each([
    [{ signin: 'signed_out' }, 'Claude Code is signed out', ['signin']],
    [{ signin: 'no_organization' }, 'Signed in without an organization', ['signin']],
    [{ signin: 'unknown' }, 'Could not tell whether Claude Code is signed in', ['check_signin', 'signin']],
    [{ signin: null }, 'Checking Claude Code’s sign-in…', []],
    [{ session: 'running' }, 'Session running', ['view_session', 'restart_session', 'end_session']],
    [{ session: 'backoff' }, 'Session crashed; restarting', ['view_session', 'end_session']],
    [{ session: 'parked' }, 'Session parked. View session shows why.', ['view_session', 'restart_session', 'end_session']],
    [{ session: 'none', session_started_at: null }, 'No session', ['new_session']],
    [{ session: 'none' }, 'No session', ['new_session', 'restart_session']],
  ] as const)('%o → %s', (c, line, buttons) => {
    expect(card(c as Partial<ClaudeView>)).toMatchObject({ line, buttons })
  })

  it('leaves the workspace half Running with Stop, whatever the session is', () => {
    for (const session of ['none', 'running', 'backoff', 'parked', null]) {
      const e = list(20, { claude: view({ session }) })
      expect(cardStatus(e.workspaces[WS]!)).toMatchObject({ line: 'Running', tone: 'ok', action: 'stop' })
    }
    // Control: the same row stopped is read as stopped, so the half reads the state.
    const stopped = list(20, { state: 'stopped', claude: view({ session: 'none' }) })
    expect(cardStatus(stopped.workspaces[WS]!)).toMatchObject({ line: 'Stopped', action: 'start' })
  })

  // Decision 19: the start after a Sign in is nobody's press, so no in-flight
  // mark shows it; the server's word does — the event that announced it, or
  // a view read meanwhile — until the start's own settling write replaces
  // it. A live session outranks the mark.
  it('shows the session starting after a Sign in, from the server’s word alone', () => {
    expect(card({ session: 'none', session_started_at: null, session_starting: true }))
      .toMatchObject({ line: 'Starting the session…', tone: 'busy', buttons: [] })
    const e = list(20, { claude: view({ session: 'none', session_started_at: null }) })
    const starting = apply(e, [claudeEv(21, view({ session: 'none', session_started_at: null, session_starting: true }))])
    expect(claudeCard(starting.workspaces[WS]!, starting)).toMatchObject({ line: 'Starting the session…', tone: 'busy', buttons: [] })
    const settled = apply(starting, [claudeEv(22, view({ session: 'running' }))])
    expect(claudeCard(settled.workspaces[WS]!, settled)).toMatchObject({ line: 'Session running' })
    const failed = apply(starting, [claudeEv(22, view({ session: 'none', session_started_at: null, session_detail: 'Drydock could not start the session.' }))])
    expect(claudeCard(failed.workspaces[WS]!, failed)).toMatchObject({ line: 'No session', buttons: ['new_session'], note: 'Drydock could not start the session.' })
    // The control: the same row, unannounced, offers New session.
    expect(claudeCard(e.workspaces[WS]!, e)).toMatchObject({ line: 'No session', buttons: ['new_session'] })
    expect(card({ session: 'running', session_starting: true }).line).toBe('Session running')
  })

  it('offers nothing on a workspace that is not running', () => {
    expect(card({}, 'stopped')).toMatchObject({ line: 'Claude Code was signed in', buttons: [] })
  })

  it('names the version, and the fallback', () => {
    expect(card({}).version).toBe('Claude Code 2.1.300')
    expect(card({ version_fallback: true }).version).toBe('Claude Code 2.1.300 (the Feature’s fallback)')
  })
})
