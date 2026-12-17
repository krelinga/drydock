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
    // The shared mode's null is a value, and clears it.
    const shared = reduce(e, { type: 'workspaces', at: 40, view: listBody(wsView({ claude: null })) })
    expect(shared.workspaces[WS]!.claude).toBeNull()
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

  it('leaves the workspace half Running with Stop, never the shared mode’s Start session', () => {
    const e = list(20, { supervisor: null, claude: view({ session: 'none' }) })
    expect(cardStatus(e.workspaces[WS]!, null, true)).toMatchObject({ line: 'Running', action: 'stop' })
    // Control: the shared mode's reading of the same row offers the session server.
    expect(cardStatus(e.workspaces[WS]!, null, false).action).toBe('start_session')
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
