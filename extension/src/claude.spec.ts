// The per-workspace mode's Claude presses from the editor (claude.ts): each
// offered only where it can work — in the pick, the tree's context menu and
// the palette — refused in the shared mode, held to §8's rules, settled by its
// event and never the 202, and a refusal said in core's sentence. Each
// negative has its control beside it.

import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { describeError } from '../../web/src/core/messages'
import { ApiError } from '../../web/src/core/errors'
import type { WorkspaceView } from '../../web/src/core/types'
import { wsView } from '../../web/src/core/reducer.fixtures'
import {
  ALREADY, IN_CONTAINER_SIGNIN, MODE_UNKNOWN, PRESSES, SHARED, claudeCheckKey, claudeContext, claudePress, claudePresses, claudeSessionKey, type ClaudePress,
} from './claude'
import { COMMANDS, type CommandId } from './commands'
import { Dispatcher, type Handler } from './dispatch'
import { OPEN_IN_DRYDOCK, STREAM_ENDED } from './flows'
import { workspaceNodes } from './tree'
import { ELSEWHERE } from './windowRule'
import { CLAUDE_SIGNED_IN, WS, event, flowWorld, perWorkspace, type FlowWorld } from '../test/fakeDrydock'
import { ORIGIN, flush } from '../test/fakes'

const ID: Record<ClaudePress, CommandId> = {
  check: 'drydock.checkClaudeSignIn', new: 'drydock.newClaudeSession', end: 'drydock.endClaudeSession', restart: 'drydock.restartClaudeSession',
}
const RUNNING = { session: 'running', session_started_at: '2026-10-04T12:00:05.000Z' }
const OTHER = '01JA0000000000000000000011'

/** Every message answered by `pick` (by default, none); every pick with its first item; every modal by `yes`. */
function world(setup: (f: FlowWorld) => void = () => {}, remote?: string): FlowWorld {
  const f = flowWorld(remote)
  setup(f)
  f.prompter.message = async function (level, text, actions = []) {
    this.shown.push({ level, text, actions })
    return undefined
  }
  f.prompter.pickAnswers = [0, 0, 0]
  f.prompter.confirms = [true, true]
  return f
}

/** The stream open and the snapshots in. */
async function opened(f: FlowWorld): Promise<() => void> {
  const p = f.live.hold()
  await flush()
  return p
}

const presses = (f: FlowWorld) => f.server.mutations().map((r) => `${r.method} ${new URL(r.url).pathname}`)

describe('offered only where it can work', () => {
  it('per workspace, running: Check always; New with no session; End and Restart with one — as the web card offers them', async () => {
    const rows: Array<[Partial<WorkspaceView['claude'] & object>, ClaudePress[]]> = [
      [{}, ['check', 'new']],
      [RUNNING, ['check', 'end', 'restart']],
      [{ ...RUNNING, session: 'parked' }, ['check', 'end', 'restart']],
      [{ session: 'none', session_started_at: '2026-10-04T12:00:05.000Z' }, ['check', 'new', 'restart']],
      [{ signin: 'signed_out' }, ['check']],
      [{ signin: 'no_organization' }, ['check']],
    ]
    for (const [claude, want] of rows) {
      const f = world((f) => perWorkspace(f, claude))
      const release = await opened(f)
      const w = f.live.entities.workspaces[WS]!
      expect(claudePresses(w, f.live.entities, f.live.perWorkspace), JSON.stringify(claude)).toEqual(want)
      release()
    }
  })

  it('none in the shared mode or for a workspace that is not running; the same workspace per workspace and running offers them (control)', async () => {
    const shared = world((f) => { f.server.claudeMode = 'shared' })
    let release = await opened(shared)
    expect(claudePresses(shared.live.entities.workspaces[WS]!, shared.live.entities, shared.live.perWorkspace)).toEqual([])
    release()
    const stopped = world((f) => {
      perWorkspace(f)
      f.server.workspaces[0] = { ...f.server.workspaces[0]!, state: 'stopped', container_id: null } as WorkspaceView
    })
    release = await opened(stopped)
    expect(claudePresses(stopped.live.entities.workspaces[WS]!, stopped.live.entities, stopped.live.perWorkspace)).toEqual([])
    release()
    const running = world((f) => perWorkspace(f))
    release = await opened(running)
    expect(claudePresses(running.live.entities.workspaces[WS]!, running.live.entities, running.live.perWorkspace)).toEqual(['check', 'new'])
    release()
  })

  it("the pick lists only the workspaces offering the press; one that offers it is listed (control)", async () => {
    const f = world((f) => {
      perWorkspace(f, RUNNING)
      f.server.workspaces.push(wsView({ id: OTHER, repository_id: 2, full_name: 'krelinga/homelab', state: 'running',
        claude: { ...CLAUDE_SIGNED_IN } } as Partial<WorkspaceView>))
    })
    f.prompter.pickAnswers = [undefined, undefined]
    await claudePress(f, 'new')
    await claudePress(f, 'end')
    expect(f.prompter.picks.map((p) => p.items.map((i) => i.value))).toEqual([[OTHER], [WS]])
    expect(f.prompter.picks[0]!.items[0]!.description).toBe('No session')
    expect(f.server.mutations()).toEqual([])
  })

  it('with no workspace offering it, says so and shows no pick; with one, picks (control)', async () => {
    const f = world((f) => perWorkspace(f))
    await claudePress(f, 'end')
    expect(f.prompter.picks).toEqual([])
    expect(f.prompter.shown.at(-1)).toMatchObject({ text: PRESSES.end.none, actions: [OPEN_IN_DRYDOCK] })
    expect(f.server.mutations()).toEqual([])
    await claudePress(f, 'new')
    expect(f.prompter.picks).toHaveLength(1)
    expect(presses(f)).toEqual([`POST /api/workspaces/${WS}/session`])
  })

  it('in the shared mode every press is refused with one sentence before any pick; per workspace, the same press picks (control)', async () => {
    for (const p of Object.keys(PRESSES) as ClaudePress[]) {
      const f = world((f) => { f.server.claudeMode = 'shared' })
      await claudePress(f, p)
      expect(f.prompter.picks, p).toEqual([])
      expect(f.prompter.texts(), p).toEqual([SHARED])
      expect(f.server.mutations(), p).toEqual([])
    }
    const f = world((f) => perWorkspace(f))
    await claudePress(f, 'check')
    expect(f.prompter.picks).toHaveLength(1)
  })
})

describe('what the pick offered is checked again after it', () => {
  /** A pick during which `during` runs, as if the stream moved while the operator chose. */
  function pickWhile(f: FlowWorld, during: () => void) {
    const pick = f.prompter.pick.bind(f.prompter)
    f.prompter.pick = async (items, opts) => {
      during()
      await flush()
      return pick(items, opts)
    }
  }

  it('a session started elsewhere while the pick was open: New is not sent, and it says so; with no change, New is sent (control)', async () => {
    const f = world((f) => perWorkspace(f))
    pickWhile(f, () => f.server.emit(event(f.server.nextId++, 'workspace.claude', WS, { claude: { ...CLAUDE_SIGNED_IN, ...RUNNING } })))
    await claudePress(f, 'new')
    expect(f.server.mutations()).toEqual([])
    expect(f.prompter.shown.at(-1)).toMatchObject({ text: 'krelinga/drydock cannot do that now. Session running.', actions: [OPEN_IN_DRYDOCK] })

    const ok = world((f) => perWorkspace(f))
    pickWhile(ok, () => {})
    await claudePress(ok, 'new')
    expect(presses(ok)).toEqual([`POST /api/workspaces/${WS}/session`])
  })
})

describe('a dismissed wait', () => {
  it('ends the mark, so the stream may go idle; while the wait is shown, the mark holds it (control)', async () => {
    const shown = world((f) => perWorkspace(f))
    shown.server.holdClaudeEvents = true
    const done = claudePress(shown, 'new')
    await flush()
    expect(shown.live.marks.has(claudeSessionKey(WS))).toBe(true)
    expect(shown.live.held).toBe(true)
    shown.server.releaseClaude()
    await done

    const f = world((f) => perWorkspace(f))
    f.server.holdClaudeEvents = true
    f.prompter.dismissNow = true
    await claudePress(f, 'new')
    expect(f.server.claudePresses).toHaveLength(1)
    expect(f.live.marks.has(claudeSessionKey(WS))).toBe(false)
    expect(f.live.held).toBe(false)
  })
})

describe('the mode not yet known', () => {
  it('a server that has not said its mode gets an accurate sentence, not the shared one; one that says shared gets that (control)', async () => {
    const old = world() // GET /api/meta with no claude_mode, as an older server answers, and no view carries claude
    await claudePress(old, 'check')
    expect(old.prompter.texts()).toEqual([MODE_UNKNOWN])
    expect(old.prompter.picks).toEqual([])
    expect(old.server.mutations()).toEqual([])

    const shared = world((f) => { f.server.claudeMode = 'shared' })
    await claudePress(shared, 'check')
    expect(shared.prompter.texts()).toEqual([SHARED])
  })
})

describe('the menus and the palette show only what can work', () => {
  const manifest = JSON.parse(readFileSync(resolve(process.cwd(), 'package.json'), 'utf8'))
  const itemMenu: Array<{ command: string; when: string }> = manifest.contributes.menus['view/item/context']
  /** The viewItem regex a tree context-menu entry for `command` matches against. */
  const viewItem = (command: string) => {
    const when = itemMenu.find((e) => e.command === command)!.when
    const m = /viewItem =~ \/(.*)\/$/.exec(when)!
    return new RegExp(m[1]!)
  }
  /** VS Code's `when` for the bare keys, `!`, `&&` and `||` (no parentheses: && binds tighter). */
  const holds = (when: string, ctx: Record<string, boolean>) =>
    when.split('||').some((conj) => conj.split('&&').every((t) => {
      const term = t.trim()
      return term.startsWith('!') ? !ctx[term.slice(1).trim()] : ctx[term] === true
    }))
  const palette = (id: string) => (manifest.contributes.menus.commandPalette as Array<{ command: string; when: string }>).find((e) => e.command === id)!.when

  it("a tree item's context menu lists exactly the presses its workspace offers, and Connect still matches a running one", async () => {
    const f = world((f) => perWorkspace(f, RUNNING))
    const release = await opened(f)
    const node = workspaceNodes(f.live.entities, f.live.perWorkspace)[0]!
    release()
    expect(node.contextValue).toBe('workspace.running claude.check claude.end claude.restart')
    const shown = (Object.values(ID)).filter((c) => viewItem(c).test(node.contextValue))
    expect(shown).toEqual(['drydock.checkClaudeSignIn', 'drydock.endClaudeSession', 'drydock.restartClaudeSession'])
    expect(viewItem('drydock.connect').test(node.contextValue)).toBe(true)
    // The shared mode's item: Connect, and no Claude press.
    expect(Object.values(ID).filter((c) => viewItem(c).test('workspace.running'))).toEqual([])
    expect(viewItem('drydock.connect').test('workspace.running')).toBe(true)
    expect(viewItem('drydock.connect').test('workspace.stopped')).toBe(false)
  })

  it('the palette: listed before the window knows; once it does, only a press some workspace offers; never in the shared mode', async () => {
    // Before anything is known (no stream): every press is listed, and says why when it cannot work.
    const cold = world((f) => perWorkspace(f, RUNNING))
    const before = claudeContext(cold.live)
    for (const id of Object.values(ID)) expect(holds(palette(id), before), id).toBe(true)

    const release = await opened(cold)
    const known = claudeContext(cold.live)
    expect(Object.values(ID).filter((id) => holds(palette(id), known)))
      .toEqual(['drydock.checkClaudeSignIn', 'drydock.endClaudeSession', 'drydock.restartClaudeSession'])
    release()

    const shared = world((f) => { f.server.claudeMode = 'shared' })
    const r2 = await opened(shared)
    expect(Object.values(ID).filter((id) => holds(palette(id), claudeContext(shared.live)))).toEqual([])
    r2()
  })

  it('every context key the palette reads is one claudeContext sets', () => {
    const keys = new Set(Object.keys(claudeContext(flowWorld().live)))
    for (const id of Object.values(ID)) {
      for (const t of palette(id).split(/&&|\|\|/)) expect(keys.has(t.trim().replace(/^!/, '')), `${id}: ${t}`).toBe(true)
    }
  })
})

describe('§8: from a local or SSH window only, the target the operator picks, End and Restart confirmed', () => {
  function dispatcher(f: FlowWorld) {
    const handlers = Object.fromEntries(COMMANDS.map((c) => [c.id, async () => {}])) as Record<CommandId, Handler>
    for (const [p, id] of Object.entries(ID)) handlers[id] = () => claudePress(f, p as ClaudePress)
    return new Dispatcher({ prompter: f.prompter, window: f.window, opener: f.opener, settings: f.settings, log: f.log, signIn: async () => {}, platform: 'linux' }, handlers)
  }

  it('in a container window nothing is sent and it says why; in a local window the same press is sent (control)', async () => {
    const c = world((f) => perWorkspace(f), 'attached-container')
    await dispatcher(c).run('drydock.newClaudeSession')(WS)
    expect(c.server.transport.requests).toEqual([])
    expect(c.prompter.texts()).toEqual([ELSEWHERE])
    const l = world((f) => perWorkspace(f))
    await dispatcher(l).run('drydock.newClaudeSession')(WS)
    expect(presses(l)).toEqual([`POST /api/workspaces/${WS}/session`])
  })

  it('a workspace id passed in is ignored: the press goes to the one picked', async () => {
    const f = world((f) => {
      perWorkspace(f)
      f.server.workspaces.push(wsView({ id: OTHER, repository_id: 2, full_name: 'krelinga/homelab', state: 'running',
        claude: { ...CLAUDE_SIGNED_IN } } as Partial<WorkspaceView>))
    })
    // Sorted by name: krelinga/drydock (WS) first, krelinga/homelab second.
    f.prompter.pickAnswers = [1]
    await dispatcher(f).run('drydock.checkClaudeSignIn')(WS)
    expect(presses(f)).toEqual([`POST /api/workspaces/${OTHER}/claude/check`])
  })

  it('End and Restart ask in a modal, and a No sends nothing; a Yes sends (control); New and Check do not ask', async () => {
    for (const p of ['end', 'restart'] as const) {
      const no = world((f) => perWorkspace(f, RUNNING))
      no.prompter.confirms = [false]
      await claudePress(no, p)
      expect(no.prompter.confirmed.map((c) => c.action), p).toEqual([PRESSES[p].confirm!.action])
      expect(no.server.mutations(), p).toEqual([])
      const yes = world((f) => perWorkspace(f, RUNNING))
      await claudePress(yes, p)
      expect(presses(yes), p).toEqual([p === 'end' ? `DELETE /api/workspaces/${WS}/session` : `POST /api/workspaces/${WS}/session/restart`])
    }
    for (const p of ['new', 'check'] as const) {
      const f = world((f) => perWorkspace(f))
      await claudePress(f, p)
      expect(f.prompter.confirmed, p).toEqual([])
      expect(f.server.claudePresses, p).toHaveLength(1)
    }
  })
})

describe('settled on the event, never the 202', () => {
  it('New: the mark (the web card\'s key) outlives the 202 and ends on its workspace.job; then the card\'s line is said', async () => {
    const f = world((f) => perWorkspace(f))
    f.server.holdClaudeEvents = true
    const done = claudePress(f, 'new')
    await flush()
    expect(f.server.claudePresses).toHaveLength(1)
    // Accepted, and still in flight: the 202 settled nothing.
    expect(f.live.marks.has(claudeSessionKey(WS))).toBe(true)
    expect(f.prompter.progresses.map((p) => p.title)).toEqual(['Drydock: starting a Claude session in krelinga/drydock'])
    f.server.releaseClaude()
    await done
    expect(f.live.marks.has(claudeSessionKey(WS))).toBe(false)
    expect(f.prompter.shown.at(-1)).toMatchObject({ level: 'info', text: 'krelinga/drydock: Session running.' })
  })

  it("a job's end of another kind, or for another workspace, does not settle it; its own does (control)", async () => {
    const f = world((f) => perWorkspace(f, RUNNING))
    f.server.holdClaudeEvents = true
    const done = claudePress(f, 'restart')
    await flush()
    f.server.emit(event(f.server.nextId++, 'workspace.job', WS, { kind: 'session_new', outcome: 'ok' }))
    f.server.emit(event(f.server.nextId++, 'workspace.job', OTHER, { kind: 'session_restart', outcome: 'ok' }))
    await flush()
    expect(f.live.marks.has(claudeSessionKey(WS))).toBe(true)
    f.server.emit(event(f.server.nextId++, 'workspace.job', WS, { kind: 'session_restart', outcome: 'failed' }))
    await done
    expect(f.live.marks.has(claudeSessionKey(WS))).toBe(false)
  })

  it('Check: a periodic check does not settle it; the asked check\'s workspace.claude_checked does (control)', async () => {
    const f = world((f) => perWorkspace(f))
    f.server.holdClaudeEvents = true
    const done = claudePress(f, 'check')
    await flush()
    expect(f.live.marks.has(claudeCheckKey(WS))).toBe(true)
    f.server.emit(event(f.server.nextId++, 'workspace.claude', WS, { claude: { ...CLAUDE_SIGNED_IN }, source: 'periodic' }))
    await flush()
    expect(f.live.marks.has(claudeCheckKey(WS))).toBe(true)
    f.server.emit(event(f.server.nextId++, 'workspace.claude_checked', WS, {}))
    await done
    expect(f.live.marks.has(claudeCheckKey(WS))).toBe(false)
    expect(f.prompter.shown.at(-1)!.text).toBe('krelinga/drydock: No session.')
  })

  it("Check's verdict is said as the card says it: signed out is a warning", async () => {
    const f = world((f) => perWorkspace(f))
    f.server.checkVerdict = 'signed_out'
    await claudePress(f, 'check')
    expect(f.prompter.shown.at(-1)).toMatchObject({ level: 'warning', text: 'krelinga/drydock: Claude Code is signed out.' })
  })

  it('a press already in flight (from this window or a card) is not sent again', async () => {
    const f = world((f) => perWorkspace(f))
    f.server.holdClaudeEvents = true
    const first = claudePress(f, 'new')
    await flush()
    f.prompter.pickAnswers = [0]
    // The live view still offers New (its event is held), so the pick does too.
    await claudePress(f, 'new')
    expect(f.server.claudePresses).toHaveLength(1)
    expect(f.prompter.texts()).toContain(`krelinga/drydock: ${ALREADY}`)
    f.server.releaseClaude()
    await first
  })

  it('the stream ending under the wait says why, never the card as if settled', async () => {
    const f = world((f) => perWorkspace(f))
    f.server.holdClaudeEvents = true
    const done = claudePress(f, 'new')
    await flush()
    f.live.close('signed_out')
    await done
    expect(f.prompter.shown.at(-1)).toMatchObject({ level: 'warning', text: `Stopped waiting for krelinga/drydock: ${STREAM_ENDED.signed_out}` })
  })
})

describe("refusals say the server's code in core's sentence", () => {
  it('409 not_signed_in ends the mark and says to sign in, with Open in Drydock and the container\'s drydock signin; a signed-in press goes through (control)', async () => {
    const f = world((f) => perWorkspace(f))
    // Offered as signed in; the server has since read it signed out.
    const release = await opened(f)
    f.server.workspaces[0]!.claude = { ...CLAUDE_SIGNED_IN, signin: 'signed_out' }
    f.prompter.message = async function (level, text, actions = []) {
      this.shown.push({ level, text, actions })
      return actions.includes(OPEN_IN_DRYDOCK) ? OPEN_IN_DRYDOCK : undefined
    }
    await claudePress(f, 'new')
    release()
    expect(f.prompter.shown.at(-1)).toMatchObject({
      level: 'warning', text: `${describeError(new ApiError(409, 'not_signed_in'))} ${IN_CONTAINER_SIGNIN}`, actions: [OPEN_IN_DRYDOCK],
    })
    expect(f.prompter.shown.at(-1)!.text).toContain('not signed in')
    expect(f.prompter.shown.at(-1)!.text).toContain('drydock signin')
    expect(f.opener.opened).toEqual([`${ORIGIN}/ws/${WS}`])
    expect(f.live.marks.has(claudeSessionKey(WS))).toBe(false)
    expect(f.server.claudePresses).toEqual([])

    const ok = world((f) => perWorkspace(f))
    await claudePress(ok, 'new')
    expect(ok.server.claudePresses).toHaveLength(1)
  })

  it('any other refusal is thrown for the dispatcher to say in core\'s sentence, and its mark ends', async () => {
    const f = world((f) => perWorkspace(f, RUNNING))
    f.server.scopes = ['read', 'self']
    await expect(claudePress(f, 'end')).rejects.toMatchObject({ status: 403, code: 'forbidden_scope' })
    expect(f.live.marks.has(claudeSessionKey(WS))).toBe(false)
  })
})
