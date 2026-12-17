// A press ends with its job (design §5, frontend §4.2): every job the server
// runs for a workspace ends with one `workspace.job` event of its kind, and
// that ends the mark whichever path the job took — even one whose other
// events imply nothing, which is how #85's and #86's buttons span forever.
// The OVER predicates still settle a mark (and the snapshot backstop still
// needs them); the job's end is the clause that needs no error path to
// remember anything.

import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { createPinia, setActivePinia } from 'pinia'
import type { ClaudeView, StreamEvent, WorkspaceList, WorkspaceView } from '../core/types'
import { FakeEventSource } from '../test/fakeEventSource'
import { freshBackend, settle, useMockApi } from '../test/setup'
import { playScript, workspaceList, WS_FAILED, WS_RUNNING, type MockBackend } from '../mocks/backend'
import { useStreamStore } from './stream'
import {
  claudeCheckKey, claudeSessionKey, deleteKey, rebuildKey, settlesJob, startKey, stopKey, useWorkspacesStore,
} from './workspaces'

useMockApi()

beforeEach(() => {
  setActivePinia(createPinia())
})

afterEach(() => {
  useStreamStore().disconnect()
})

/** A workspace.job event as the server writes it, with the next id unless one is given. */
function jobEnd(id: string, kind: string, outcome = 'failed', evId?: number): StreamEvent {
  const stream = useStreamStore()
  return {
    id: evId ?? stream.lastEventId + 1, level: 'warn', kind: 'workspace.job', message: `The ${kind} job ${outcome}.`,
    workspace_id: id, data: { kind, outcome }, at: new Date().toISOString(),
  }
}

describe('a workspace.job ends the press that started its job', () => {
  it('settles a restart whose server path wrote nothing but the end (#86\'s shape), and nothing else does', async () => {
    freshBackend({ signedIn: true, scriptMode: 'manual' })
    const stream = useStreamStore()
    const ws = useWorkspacesStore()
    // Something already on the stream, so "older than the mark" can be said.
    stream.receive({ id: 40, level: 'info', kind: 'token.issued', message: 'x', at: new Date().toISOString() })
    await ws.restartClaudeSession(WS_RUNNING)
    expect(claudeSessionKey(WS_RUNNING) in stream.inFlight).toBe(true)

    // Another kind's end, for this workspace: not this press.
    stream.receive(jobEnd(WS_RUNNING, 'stop'))
    // This kind's end, for another workspace: not this press either.
    stream.receive(jobEnd(WS_FAILED, 'session_restart'))
    // A late one, from before the mark: an earlier press's job.
    stream.receive(jobEnd(WS_RUNNING, 'session_restart', 'ok', 39))
    expect(claudeSessionKey(WS_RUNNING) in stream.inFlight).toBe(true)

    // The job's own end — no workspace.claude, no workspace.state — settles it.
    stream.receive(jobEnd(WS_RUNNING, 'session_restart', 'failed'))
    expect(claudeSessionKey(WS_RUNNING) in stream.inFlight).toBe(false)
    // And it changed no entity: the workspace is as it was, the event in its feed.
    const w = stream.entities.workspaces[WS_RUNNING]
    expect(w === undefined || w.state === null || w.state === 'running').toBe(true)
    expect(stream.entities.feeds[WS_RUNNING]?.some((e) => e.kind === 'workspace.job')).toBe(true)
  })

  it('settles each workspace action by its own kind', async () => {
    freshBackend({ signedIn: true, scriptMode: 'manual' })
    const stream = useStreamStore()
    const ws = useWorkspacesStore()
    const cases: Array<[() => Promise<void>, string, string, string]> = [
      [() => ws.stop(WS_RUNNING), stopKey(WS_RUNNING), WS_RUNNING, 'stop'],
      [() => ws.start(WS_FAILED), startKey(WS_FAILED), WS_FAILED, 'start'],
    ]
    for (const [press, key, id, kind] of cases) {
      await press()
      expect(key in stream.inFlight).toBe(true)
      stream.receive(jobEnd(id, kind === 'stop' ? 'start' : 'stop')) // the other one's
      expect(key in stream.inFlight).toBe(true)
      stream.receive(jobEnd(id, kind, 'cancelled'))
      expect(key in stream.inFlight).toBe(false)
    }
  })

  it('a withheld end settles like ok and changes nothing (signin-without-tmux, New waits)', async () => {
    freshBackend({ signedIn: true, scriptMode: 'manual' })
    const stream = useStreamStore()
    const ws = useWorkspacesStore()
    await ws.newClaudeSession(WS_RUNNING)
    expect(claudeSessionKey(WS_RUNNING) in stream.inFlight).toBe(true)
    const before = stream.entities.workspaces[WS_RUNNING]
    const withheld = { ...jobEnd(WS_RUNNING, 'session_new', 'withheld'), level: 'info' as const }
    stream.receive(withheld)
    expect(claudeSessionKey(WS_RUNNING) in stream.inFlight).toBe(false)
    expect(stream.entities.workspaces[WS_RUNNING]).toBe(before)
    expect(stream.entities.feeds[WS_RUNNING]?.some((e) => e.id === withheld.id)).toBe(true)
    // Control, same function: an ok end, which is what withheld is treated as.
    await ws.newClaudeSession(WS_RUNNING)
    expect(claudeSessionKey(WS_RUNNING) in stream.inFlight).toBe(true)
    stream.receive(jobEnd(WS_RUNNING, 'session_new', 'ok'))
    expect(claudeSessionKey(WS_RUNNING) in stream.inFlight).toBe(false)
  })

  it('settlesJob is exactly: this kind, this workspace, newer than the mark', () => {
    const ends = settlesJob(WS_RUNNING, 'rebuild', 10)
    const ev = (over: Partial<StreamEvent>): StreamEvent => ({
      id: 11, level: 'info', kind: 'workspace.job', message: '', workspace_id: WS_RUNNING,
      data: { kind: 'rebuild', outcome: 'ok' }, at: '', ...over,
    })
    expect(ends(ev({}))).toBe(true)
    expect(ends(ev({ id: 10 }))).toBe(false)
    expect(ends(ev({ workspace_id: WS_FAILED }))).toBe(false)
    expect(ends(ev({ data: { kind: 'start', outcome: 'ok' } }))).toBe(false)
    expect(ends(ev({ kind: 'workspace.state', data: { kind: 'rebuild', state: 'running' } }))).toBe(false)
  })
})

describe('the mock ends every job with one workspace.job, as the server does', () => {
  async function live(b: MockBackend) {
    const stream = useStreamStore()
    const ws = useWorkspacesStore()
    stream.connect()
    FakeEventSource.latest().open().pipe(b)
    await ws.loadList()
    return { stream, ws }
  }
  const ends = (b: MockBackend, id: string, since: number) =>
    b.events.filter((e) => e.kind === 'workspace.job' && e.workspace_id === id && e.id > since).map((e) => e.data)

  it('a rebuild cut off by a delete ends cancelled, after the move to deleting and before the delete\'s first sub-step', async () => {
    const b = freshBackend({ signedIn: true, scriptMode: 'manual' })
    const { stream, ws } = await live(b)
    const mark = b.events[b.events.length - 1]!.id
    await ws.rebuild(WS_RUNNING)
    playScript(b, WS_RUNNING, 2)
    await ws.remove(WS_RUNNING, 'krelinga/drydock')
    playScript(b, WS_RUNNING, 1) // the move to deleting
    await settle()
    expect(ends(b, WS_RUNNING, mark)).toEqual([])
    playScript(b, WS_RUNNING, 1) // the cut rebuild's end
    await settle()
    expect(ends(b, WS_RUNNING, mark)).toEqual([{ kind: 'rebuild', outcome: 'cancelled' }])
    expect(rebuildKey(WS_RUNNING) in stream.inFlight).toBe(false)
    playScript(b, WS_RUNNING)
    await settle()
    expect(ends(b, WS_RUNNING, mark)).toEqual([{ kind: 'rebuild', outcome: 'cancelled' }, { kind: 'delete', outcome: 'ok' }])
    const evs = b.events.filter((e) => e.workspace_id === WS_RUNNING && e.id > mark)
    const kinds = evs.map((e) => e.kind)
    const deleting = evs.findIndex((e) => e.kind === 'workspace.state' && e.data?.state === 'deleting')
    expect(deleting).toBeGreaterThanOrEqual(0)
    expect(deleting).toBeLessThan(kinds.indexOf('workspace.job'))
    expect(kinds.indexOf('workspace.job')).toBeLessThan(kinds.indexOf('workspace.action'))
    expect(kinds[kinds.length - 1]).toBe('workspace.job')
    expect(deleteKey(WS_RUNNING) in stream.inFlight).toBe(false)
  })
})

describe('the per-workspace presses (per-workspace-claude design)', () => {
  it('New, End and Restart session each settle on their own job kind', async () => {
    freshBackend({ signedIn: true, scriptMode: 'manual' })
    const stream = useStreamStore()
    const ws = useWorkspacesStore()
    const cases: Array<[() => Promise<void>, string, string]> = [
      [() => ws.newClaudeSession(WS_RUNNING), 'session_new', 'session_end'],
      [() => ws.endClaudeSession(WS_RUNNING), 'session_end', 'session_restart'],
      [() => ws.restartClaudeSession(WS_RUNNING), 'session_restart', 'session_new'],
    ]
    for (const [press, kind, other] of cases) {
      await press()
      expect(claudeSessionKey(WS_RUNNING) in stream.inFlight).toBe(true)
      stream.receive(jobEnd(WS_RUNNING, other))
      expect(claudeSessionKey(WS_RUNNING) in stream.inFlight).toBe(true)
      stream.receive(jobEnd(WS_RUNNING, kind, 'ok'))
      expect(claudeSessionKey(WS_RUNNING) in stream.inFlight).toBe(false)
    }
  })

  it('Check now settles on its verdict or claude_checked, never on a periodic check', async () => {
    freshBackend({ signedIn: true, scriptMode: 'manual' })
    const stream = useStreamStore()
    const ws = useWorkspacesStore()
    const ev = (kind: string, data: Record<string, unknown> = {}): StreamEvent => ({
      id: stream.lastEventId + 1, level: 'info', kind, message: 'm', workspace_id: WS_RUNNING, data, at: new Date().toISOString(),
    })
    for (const settling of ['workspace.claude', 'workspace.claude_checked']) {
      await ws.checkClaude(WS_RUNNING)
      expect(claudeCheckKey(WS_RUNNING) in stream.inFlight).toBe(true)
      stream.receive(ev(settling, { source: 'periodic' }))
      expect(claudeCheckKey(WS_RUNNING) in stream.inFlight).toBe(true)
      stream.receive(ev(settling))
      expect(claudeCheckKey(WS_RUNNING) in stream.inFlight).toBe(false)
    }
  })

  // Its verdict can fall in a resync's gap, and a Drydock restart mid-check
  // leaves it unanswered: either way no event will end the mark, so the
  // snapshot a reconnect fetches must, or *Check now* says "Checking…" until
  // a reload.
  it('Check now ends on a snapshot showing the check over: a new check time, or the workspace no longer running', async () => {
    const b = freshBackend({ signedIn: true, scriptMode: 'manual' })
    const stream = useStreamStore()
    const ws = useWorkspacesStore()
    const claude = (checked: string | null): ClaudeView => ({
      signin: 'signed_in', signin_checked_at: checked, session: null, session_started_at: null, session_detail: null,
      version: null, version_fallback: false, secrets_changed: false,
    })
    const list = (over: Partial<WorkspaceView>): WorkspaceList => {
      const l = workspaceList(b)
      return { ...l, workspaces: l.workspaces.map((v) => (v.id === WS_RUNNING ? { ...v, ...over } : v)) }
    }
    const snap = (view: WorkspaceList) => {
      const { at, tick } = stream.snapshotTag()
      stream.snapshot({ type: 'workspaces', at, view }, tick)
    }
    const key = claudeCheckKey(WS_RUNNING)
    snap(list({ claude: claude('2026-10-04T12:00:00Z') }))

    await ws.checkClaude(WS_RUNNING)
    // The control: a snapshot that shows the same check time is not an answer.
    snap(list({ claude: claude('2026-10-04T12:00:00Z') }))
    expect(key in stream.inFlight).toBe(true)
    snap(list({ claude: claude('2026-10-04T12:05:00Z') }))
    expect(key in stream.inFlight).toBe(false)

    await ws.checkClaude(WS_RUNNING)
    snap(list({}))
    expect(key in stream.inFlight).toBe(true)
    snap(list({ state: 'stopped' }))
    expect(key in stream.inFlight).toBe(false)
  })
})
