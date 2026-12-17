// The web terminal's Sign in (per-workspace-claude design, stage 1): the
// Settings section that opens it or offers View and End, the page that draws
// the server's frames and sends a line, a key and End, and what it says when
// the sign-in ends — against the mock backend's synthetic terminal.

import { readFileSync } from 'node:fs'
import { resolve } from 'node:path'
import { describe, expect, it } from 'vitest'
import { nextTick } from 'vue'
import {
  dropMockTerminalStreams, emit, endMockTerminal, failMockTerminal, finishIdentityCheck, identityView, openMockTerminal,
  WS_FAILED, WS_RUNNING,
} from '../mocks/backend'
import { useStreamStore } from '../stores/stream'
import { fit, KEY_ROW, safeHref, SseReader } from '../lib/terminal'
import { freshBackend, mountApp, settle, useMockApi } from '../test/setup'
import { FakeEventSource } from '../test/fakeEventSource'

useMockApi()

async function until(what: string, ok: () => boolean): Promise<void> {
  for (let i = 0; i < 100; i++) {
    if (ok()) return
    await settle()
  }
  throw new Error(`never ${what}`)
}

describe('Sign in, end to end against the mock', () => {
  it('opens the terminal, sends a key and a line as raw text, and says signed in after the check', async () => {
    const b = freshBackend({ signedIn: true, identity: identityView('absent') })
    const { wrapper, router } = await mountApp('/settings#claude')
    FakeEventSource.latest().open().pipe(b)
    const open = wrapper.find('[data-test="signin-open"]')
    expect(open.text()).toBe('Sign in to Claude')
    await open.trigger('click')
    await until('the terminal page', () => router.currentRoute.value.name === 'terminal')
    const id = String(router.currentRoute.value.params.id)
    expect(id).toBe(b.terminal?.id)
    await until('the first frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))

    await wrapper.find('[data-test="key-enter"]').trigger('click')
    await until('the link', () => wrapper.find('[data-test="terminal-link"]').exists())
    const link = wrapper.find('[data-test="terminal-link"]')
    expect(link.attributes('href')).toBe('https://claude.com/cai/oauth/authorize?mock=1')
    expect(link.attributes('rel')).toBe('noopener noreferrer')

    const field = wrapper.find<HTMLInputElement>('[data-test="terminal-line"]')
    await field.setValue('code#state')
    await wrapper.find('[data-test="terminal-send"]').trigger('click')
    // Taken out of the field before the request.
    expect(field.element.value).toBe('')
    await until('the prompt', () => wrapper.find('[data-test="terminal-screen"]').text().includes('Type /exit'))
    expect(b.terminalInputs.map((x) => [x.query, x.body])).toEqual([['?key=enter', ''], ['?type=line', 'code#state']])

    await field.setValue('/exit')
    await field.trigger('keydown', { key: 'Enter' })
    await until('the end', () => wrapper.find('[data-test="terminal-ended"]').exists())
    await until('the verdict', () => wrapper.find('[data-test="signin-ok"]').exists())
    expect(wrapper.find('[data-test="signin-not-claude"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="terminal-screen"]').text()).not.toContain('Type /exit')
    // What was typed is in no URL a request carried.
    expect(router.currentRoute.value.fullPath).not.toContain('code')
  })

  it('a sign-in that leaves no Claude account login says so, naming the Console choice (S6)', async () => {
    const b = freshBackend({ signedIn: true, identity: identityView('absent') })
    const t = openMockTerminal(b)
    const { wrapper } = await mountApp(`/terminal/${t.id}`)
    FakeEventSource.latest().open().pipe(b)
    await until('the first frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))
    await wrapper.find('[data-test="key-enter"]').trigger('click')
    await until('the link', () => wrapper.find('[data-test="terminal-link"]').exists())
    const field = wrapper.find('[data-test="terminal-line"]')
    await field.setValue('console')
    await wrapper.find('[data-test="terminal-send"]').trigger('click')
    await until('the prompt', () => wrapper.find('[data-test="terminal-screen"]').text().includes('Type /exit'))
    await field.setValue('/exit')
    await wrapper.find('[data-test="terminal-send"]').trigger('click')
    await until('the verdict', () => wrapper.find('[data-test="signin-not-claude"]').exists())
    expect(wrapper.find('[data-test="signin-not-claude"]').text()).toContain('Anthropic Console API key')
    expect(wrapper.find('[data-test="signin-ok"]').exists()).toBe(false)
  })

  it("this device's open sign-in offers View and End; End ends it", async () => {
    const b = freshBackend({ signedIn: true })
    const t = openMockTerminal(b)
    const { wrapper, router } = await mountApp('/settings#claude')
    FakeEventSource.latest().open().pipe(b)
    await until('the open one', () => wrapper.find('[data-test="signin-open-here"]').exists())
    expect(wrapper.find('[data-test="signin-open"]').exists()).toBe(false)
    await wrapper.find('[data-test="signin-view"]').trigger('click')
    await until('the terminal page', () => router.currentRoute.value.name === 'terminal')
    expect(router.currentRoute.value.params.id).toBe(t.id)
    await until('the first frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))
    await wrapper.findAll('button').find((x) => x.text() === 'End')!.trigger('click')
    await until('the end', () => wrapper.find('[data-test="terminal-ended"]').exists())
    expect(b.terminal).toBeNull()
  })

  it("another device's sign-in is offered End alone, and nothing of it is shown", async () => {
    const b = freshBackend({ signedIn: true })
    openMockTerminal(b, false)
    const { wrapper } = await mountApp('/settings#claude')
    FakeEventSource.latest().open().pipe(b)
    await until('the open one', () => wrapper.find('[data-test="signin-open-elsewhere"]').exists())
    expect(wrapper.find('[data-test="signin-view"]').exists()).toBe(false)
    await wrapper.find('[data-test="claude-signin"]').findAll('button').find((x) => x.text() === 'End')!.trigger('click')
    await until('the sign-in button again', () => wrapper.find('[data-test="signin-open"]').exists())
    expect(b.terminal).toBeNull()
  })

  it("another device's terminal, opened by its URL, shows nothing of it and offers End", async () => {
    const b = freshBackend({ signedIn: true })
    const t = openMockTerminal(b, false)
    const { wrapper } = await mountApp(`/terminal/${t.id}`)
    FakeEventSource.latest().open().pipe(b)
    await until('the refusal', () => wrapper.find('[data-test="terminal-gone"]').text().includes('another device'))
    expect(wrapper.find('[data-test="terminal-row"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="terminal-line"]').exists()).toBe(false)
  })
})

describe('how a sign-in ends', () => {
  const S6 = '[data-test="signin-not-claude"]'
  const CHECKING = '[data-test="signin-checking"]'

  it("a failed start says Drydock's own sentence, and no verdict on a sign-in that never ran", async () => {
    const b = freshBackend({ signedIn: true, identity: identityView('absent') })
    const t = openMockTerminal(b)
    const { wrapper } = await mountApp(`/terminal/${t.id}`)
    FakeEventSource.latest().open().pipe(b)
    await until('the first frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))
    failMockTerminal(b, 'The login could not start: the shared Claude volume holds files that belong to uid 1001.')
    await until('the end', () => wrapper.find('[data-test="terminal-ended"]').exists())
    for (let i = 0; i < 5; i++) await settle()
    expect(wrapper.find('[data-test="terminal-ended"]').text()).toContain('belong to uid 1001')
    expect(wrapper.find(S6).exists()).toBe(false)
    expect(wrapper.find(CHECKING).exists()).toBe(false)
    expect(wrapper.find('[data-test="signin-ok"]').exists()).toBe(false)
  })

  it('End says it was closed, and no verdict', async () => {
    const b = freshBackend({ signedIn: true, identity: identityView('absent') })
    const t = openMockTerminal(b)
    const { wrapper } = await mountApp(`/terminal/${t.id}`)
    FakeEventSource.latest().open().pipe(b)
    await until('the first frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))
    await wrapper.findAll('button').find((x) => x.text() === 'End')!.trigger('click')
    await until('the end', () => wrapper.find('[data-test="terminal-ended"]').exists())
    for (let i = 0; i < 5; i++) await settle()
    expect(wrapper.find('[data-test="terminal-ended"]').text()).toContain('closed')
    expect(wrapper.find(S6).exists()).toBe(false)
    expect(wrapper.find(CHECKING).exists()).toBe(false)
  })

  it("a check that fails after an /exit says the check failed, never a stale verdict", async () => {
    const b = freshBackend({ signedIn: true, identity: identityView('absent'), identityCheckMode: 'manual' })
    const t = openMockTerminal(b)
    const { wrapper } = await mountApp(`/terminal/${t.id}`)
    FakeEventSource.latest().open().pipe(b)
    await until('the first frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))
    await wrapper.find('[data-test="key-enter"]').trigger('click')
    await until('the link', () => wrapper.find('[data-test="terminal-link"]').exists())
    const field = wrapper.find('[data-test="terminal-line"]')
    await field.setValue('console')
    await wrapper.find('[data-test="terminal-send"]').trigger('click')
    await until('the prompt', () => wrapper.find('[data-test="terminal-screen"]').text().includes('Type /exit'))
    await field.setValue('/exit')
    await wrapper.find('[data-test="terminal-send"]').trigger('click')
    await until('checking', () => wrapper.find(CHECKING).exists())
    finishIdentityCheck(b, 'fail')
    await until('the failure', () => wrapper.find('[data-test="signin-check-failed"]').exists())
    expect(wrapper.find(S6).exists()).toBe(false)
    expect(wrapper.find('[data-test="signin-ok"]').exists()).toBe(false)
  })
})

// The per-workspace mode's sign-in: its verdict is the workspace's own check,
// which may record none — the workspace stopped or paused meanwhile
// (workspace.claude_checked), or it is no longer running — and then
// "Checking the sign-in…" must end, saying why, rather than spin.
describe("how a workspace's sign-in ends", () => {
  const CHECKING = '[data-test="signin-checking"]'
  const SKIPPED = '[data-test="signin-check-skipped"]'

  async function exitedSignIn() {
    const b = freshBackend({ signedIn: true })
    const t = openMockTerminal(b, true, WS_RUNNING)
    const { wrapper } = await mountApp(`/terminal/${t.id}`)
    FakeEventSource.latest().open().pipe(b)
    await until('the first frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))
    await until('the workspace', () => useStreamStore().entities.workspaces[WS_RUNNING]?.state === 'running')
    endMockTerminal(b, 'exited', 0)
    await until('checking', () => wrapper.find(CHECKING).exists())
    expect(wrapper.find('[data-test="terminal-back"]').text()).toBe('Back to the workspace')
    return { b, wrapper }
  }

  it("ends on the check's claude_checked, saying the server's sentence", async () => {
    const { b, wrapper } = await exitedSignIn()
    // Another workspace's says nothing about this one.
    emit(b, 'workspace.claude_checked', { workspace_id: WS_FAILED, message: 'Drydock did not check Claude Code\'s sign-in: the workspace is not running.', data: { reason: 'not_running' } })
    for (let i = 0; i < 5; i++) await settle()
    expect(wrapper.find(CHECKING).exists()).toBe(true)
    emit(b, 'workspace.claude_checked', {
      workspace_id: WS_RUNNING, message: "Drydock did not check Claude Code's sign-in: the workspace's container is paused.", data: { reason: 'paused' },
    })
    await until('the sentence', () => wrapper.find(SKIPPED).exists())
    expect(wrapper.find(SKIPPED).text()).toContain('container is paused')
    expect(wrapper.find(CHECKING).exists()).toBe(false)
    expect(wrapper.find('[data-test="signin-ok"]').exists()).toBe(false)
  })

  it('ends when the workspace stops, since no check of it will answer', async () => {
    const { b, wrapper } = await exitedSignIn()
    emit(b, 'workspace.state', { workspace_id: WS_RUNNING, message: 'Stopped.', data: { state: 'stopped', from: 'running' } })
    await until('the sentence', () => wrapper.find(SKIPPED).exists())
    expect(wrapper.find(SKIPPED).text()).toContain('no longer running')
    expect(wrapper.find(CHECKING).exists()).toBe(false)
  })

  it('the control: a verdict recorded after the end says signed in', async () => {
    const { b, wrapper } = await exitedSignIn()
    emit(b, 'workspace.claude', {
      workspace_id: WS_RUNNING, message: 'Claude Code is signed in.', data: {
        claude: {
          signin: 'signed_in', signin_checked_at: new Date(Date.now() + 1000).toISOString(), session: null, session_started_at: null,
          session_detail: null, version: null, version_fallback: false, secrets_changed: false,
        },
      },
    })
    await until('the verdict', () => wrapper.find('[data-test="signin-ok"]').exists())
    expect(wrapper.find(SKIPPED).exists()).toBe(false)
    // Decision 19: the session starts by itself; no press is asked for.
    expect(wrapper.find('[data-test="signin-ok"]').text()).toContain('Drydock starts this workspace’s session by itself')
  })
})

// The per-workspace mode's Sign in and View session, refused because another
// device holds that terminal: the refusal offers End-and-open right there,
// which ends the other device's terminal and opens it here only once its
// terminal.ended has settled the End — never on the DELETE's 202.
describe("a workspace's terminal open on another device", () => {
  function claude(signin: string, session: string | null) {
    return {
      signin, signin_checked_at: new Date().toISOString(), session,
      session_started_at: session === null ? null : new Date().toISOString(),
      session_detail: null, version: null, version_fallback: false, secrets_changed: false,
    }
  }

  async function refused(kind: 'signin' | 'session') {
    const b = freshBackend({ signedIn: true })
    const theirs = openMockTerminal(b, false, WS_RUNNING, kind)
    const { wrapper, router } = await mountApp(`/ws/${WS_RUNNING}`)
    FakeEventSource.latest().open().pipe(b)
    emit(b, 'workspace.claude', {
      workspace_id: WS_RUNNING, message: 'Claude Code.',
      data: { claude: kind === 'signin' ? claude('signed_out', null) : claude('signed_in', 'running') },
    })
    const press = kind === 'signin' ? '[data-test="claude-signin"]' : '[data-test="claude-view"]'
    await until('the press', () => wrapper.find(press).exists())
    await wrapper.find(press).trigger('click')
    await until('the refusal', () => wrapper.find('[data-test="claude-elsewhere"]').exists())
    return { b, wrapper, router, theirs }
  }

  it('Sign in: says ending stops that sign-in, never points at Settings, and End-and-open opens it here once ended', async () => {
    const { b, wrapper, router, theirs } = await refused('signin')
    const box = wrapper.find('[data-test="claude-elsewhere"]')
    expect(box.text()).toContain('Ending it stops that sign-in, and whatever was done in it so far is lost.')
    expect(wrapper.find('[data-test="claude-section"]').text()).not.toContain('Settings')
    const button = box.find('button')
    expect(button.text()).toBe('End it and sign in here')
    expect(button.attributes('disabled')).toBeUndefined()

    // The DELETE is answered 202 and its terminal.ended held: nothing opens.
    b.holdTerminalEnd = true
    await button.trigger('click')
    for (let i = 0; i < 10; i++) await settle()
    expect(b.terminal?.id).toBe(theirs.id)
    expect(router.currentRoute.value.name).toBe('workspace')
    expect(wrapper.find('[data-test="claude-elsewhere"] button').attributes('disabled')).toBeDefined()

    endMockTerminal(b, 'closed')
    await until('the terminal page', () => router.currentRoute.value.name === 'terminal')
    expect(b.terminal).not.toBeNull()
    expect(b.terminal!.id).not.toBe(theirs.id)
    expect(b.terminal!.mine).toBe(true)
    expect(b.terminal!.kind).toBe('signin')
    expect(b.terminal!.workspace_id).toBe(WS_RUNNING)
    expect(router.currentRoute.value.params.id).toBe(b.terminal!.id)
  })

  it('View session: says the session keeps running, and End-and-open views it here', async () => {
    const { b, wrapper, router, theirs } = await refused('session')
    const box = wrapper.find('[data-test="claude-elsewhere"]')
    expect(box.text()).toContain('the session keeps running')
    expect(wrapper.find('[data-test="claude-section"]').text()).not.toContain('Settings')
    expect(box.find('button').text()).toBe('End it and view here')
    await box.find('button').trigger('click')
    await until('the terminal page', () => router.currentRoute.value.name === 'terminal')
    expect(b.terminal!.id).not.toBe(theirs.id)
    expect(b.terminal!.kind).toBe('session')
    expect(router.currentRoute.value.params.id).toBe(b.terminal!.id)
  })

  it("an End whose terminal.ended is lost settles on a list without that terminal, and opens it here", async () => {
    const { b, wrapper, router, theirs } = await refused('signin')
    b.holdTerminalEnd = true
    await wrapper.find('[data-test="claude-elsewhere"] button').trigger('click')
    for (let i = 0; i < 10; i++) await settle()
    // Control: a list that still holds it keeps the End in flight.
    useStreamStore().runRefetchers()
    for (let i = 0; i < 10; i++) await settle()
    expect(router.currentRoute.value.name).toBe('workspace')
    expect(wrapper.find('[data-test="claude-elsewhere"] button').attributes('disabled')).toBeDefined()

    // It ended, and its terminal.ended fell in a gap: only the list says so.
    b.terminal = null
    useStreamStore().runRefetchers()
    await until('the terminal page', () => router.currentRoute.value.name === 'terminal')
    expect(b.terminal!.id).not.toBe(theirs.id)
    expect(router.currentRoute.value.params.id).toBe(b.terminal!.id)
  })

  it('an end from the other device takes the refusal down, and opens nothing here', async () => {
    const { b, wrapper, router } = await refused('signin')
    endMockTerminal(b, 'closed')
    await until('the refusal gone', () => !wrapper.find('[data-test="claude-elsewhere"]').exists())
    for (let i = 0; i < 10; i++) await settle()
    expect(router.currentRoute.value.name).toBe('workspace')
    expect(b.terminal).toBeNull()
    // Control: Sign in is still there to press.
    expect(wrapper.find('[data-test="claude-signin"]').exists()).toBe(true)
  })

  for (const [kind, says] of [['signin', 'Ending it stops the sign-in in progress there, and whatever was done in it so far is lost.'], ['session', 'Ending it closes only that view: the session keeps running.']] as const) {
    it(`the terminal page of another device's ${kind} says what ending it does`, async () => {
      const b = freshBackend({ signedIn: true })
      const t = openMockTerminal(b, false, WS_RUNNING, kind)
      const { wrapper } = await mountApp(`/terminal/${t.id}`)
      FakeEventSource.latest().open().pipe(b)
      await until('the refusal', () => wrapper.find('[data-test="terminal-gone"]').text().includes('another device'))
      expect(wrapper.find('[data-test="terminal-gone"]').text()).toContain(says)
    })
  }
})

describe('the stream drops', () => {
  it('a stream that ends with no last frame is opened again, saying so meanwhile', async () => {
    const b = freshBackend({ signedIn: true })
    const t = openMockTerminal(b)
    const { wrapper } = await mountApp(`/terminal/${t.id}`)
    FakeEventSource.latest().open().pipe(b)
    await until('the first frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))
    const screens = () => b.log.filter((r) => r.method === 'GET' && r.url.endsWith(`/api/terminals/${t.id}/screen`)).length
    expect(screens()).toBe(1)
    dropMockTerminalStreams(b)
    await until('reconnecting', () => wrapper.find('[data-test="terminal-reconnecting"]').exists())
    // The first retry is a second away.
    await new Promise((r) => setTimeout(r, 1200))
    await until('the second stream', () => screens() === 2)
    await until('reconnected', () => !wrapper.find('[data-test="terminal-reconnecting"]').exists())
    // The new stream is live: a key changes the screen.
    await wrapper.find('[data-test="key-enter"]').trigger('click')
    await until('the link', () => wrapper.find('[data-test="terminal-link"]').exists())
  })
})

describe('it ended while the stream was down', () => {
  it('its own end, when the event stream carried it', async () => {
    const b = freshBackend({ signedIn: true })
    const t = openMockTerminal(b)
    const { wrapper } = await mountApp(`/terminal/${t.id}`)
    FakeEventSource.latest().open().pipe(b)
    await until('the first frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))
    dropMockTerminalStreams(b)
    endMockTerminal(b, 'closed')
    await new Promise((r) => setTimeout(r, 1200))
    await until('the end', () => wrapper.find('[data-test="terminal-ended"]').exists())
    expect(wrapper.find('[data-test="terminal-ended"]').text()).toContain('was closed')
    expect(wrapper.find('[data-test="terminal-ended-unseen"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="terminal-line"]').exists()).toBe(false)
  })

  it('a sentence saying so, when nothing carried it', async () => {
    const b = freshBackend({ signedIn: true })
    const t = openMockTerminal(b)
    const { wrapper } = await mountApp(`/terminal/${t.id}`)
    const es = FakeEventSource.latest().open().pipe(b)
    await until('the first frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))
    es.unpipe?.()
    dropMockTerminalStreams(b)
    endMockTerminal(b, 'closed')
    await new Promise((r) => setTimeout(r, 1200))
    await until('the sentence', () => wrapper.find('[data-test="terminal-ended-unseen"]').exists())
    expect(wrapper.find('[data-test="terminal-line"]').exists()).toBe(false)
    expect(wrapper.find('[data-test="terminal-reconnecting"]').exists()).toBe(false)
  })
})

describe('another terminal', () => {
  it('a new id starts clean: no Reconnecting, no backoff carried over', async () => {
    const b = freshBackend({ signedIn: true })
    const t = openMockTerminal(b)
    const { wrapper, router } = await mountApp(`/terminal/${t.id}`)
    FakeEventSource.latest().open().pipe(b)
    await until('the first frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))
    dropMockTerminalStreams(b)
    await until('reconnecting', () => wrapper.find('[data-test="terminal-reconnecting"]').exists())
    const t2 = openMockTerminal(b) // the first is gone; a new one stands
    await router.push(`/terminal/${t2.id}`)
    // Before the new stream has answered (the mock answers on a macrotask).
    await nextTick()
    expect(wrapper.find('[data-test="terminal-reconnecting"]').exists()).toBe(false)
    // At once, not after the first's pending retry.
    await until('the new frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))
  })
})

describe('the one-press /exit', () => {
  async function open(kind: 'signin' | 'session' | 'shell', workspace?: string) {
    const b = freshBackend({ signedIn: true })
    const t = openMockTerminal(b, true, workspace, kind as 'signin')
    const { wrapper } = await mountApp(`/terminal/${t.id}`)
    FakeEventSource.latest().open().pipe(b)
    await until('the first frame', () => wrapper.find('[data-test="terminal-screen"]').text().includes('text style'))
    return { b, wrapper }
  }

  for (const [what, ws] of [['the shared mode', undefined], ["a workspace's", WS_RUNNING]] as const) {
    it(`${what} Sign in has it, and it sends exactly the /exit line`, async () => {
      const { b, wrapper } = await open('signin', ws)
      const btn = wrapper.find('[data-test="key-exit"]')
      expect(btn.exists()).toBe(true)
      expect(btn.text()).toBe('/exit')
      await btn.trigger('click')
      await until('the input', () => b.terminalInputs.length > 0)
      expect(b.terminalInputs.map((x) => [x.query, x.body])).toEqual([['?type=line', '/exit']])
      // Not disabled once the send has settled.
      await until('settled', () => btn.attributes('disabled') === undefined)
    })
  }

  it("View session never has it: /exit there would end the workspace's own session", async () => {
    const { wrapper } = await open('session', WS_RUNNING)
    // The control: the other keys are there, so the page rendered its row.
    expect(wrapper.find('[data-test="key-enter"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="key-exit"]').exists()).toBe(false)
  })

  it('a kind it does not know (a future shell) never has it: only Sign in does', async () => {
    const { wrapper } = await open('shell', WS_RUNNING)
    expect(wrapper.find('[data-test="key-enter"]').exists()).toBe(true)
    expect(wrapper.find('[data-test="key-exit"]').exists()).toBe(false)
  })
})

describe('the page logic', () => {
  it('reads SSE frames split anywhere, and skips comments', () => {
    const r = new SseReader()
    const f = JSON.stringify({ terminal: { state: 'running' }, screen: null })
    const text = `: ping\n\ndata: ${f}\n\ndata: ${f}\r\n\r\n`
    const got = []
    for (const ch of text) got.push(...r.push(ch))
    expect(got.length).toBe(2)
  })

  it('makes only an absolute http(s) target a link', () => {
    expect(safeHref('https://claude.com/x')).toBe('https://claude.com/x')
    expect(safeHref('http://example.com/')).toBe('http://example.com/')
    for (const bad of ['javascript:alert(1)', 'data:text/html,x', '/api/terminals', 'JAVASCRIPT:x', '', undefined, 'file:///etc/passwd']) {
      expect(safeHref(bad)).toBeNull()
    }
  })

  it('fits within the server bounds', () => {
    expect(fit(390, 500, 7.2, 15.6)).toEqual({ cols: 54, rows: 32 })
    expect(fit(20, 20, 7, 15)).toEqual({ cols: 10, rows: 4 })
    expect(fit(1e5, 1e5, 7, 15)).toEqual({ cols: 500, rows: 200 })
  })

  it('names exactly the keys the server takes', () => {
    // internal/terminal.Keys, less ctrl-l, ctrl-o and ctrl-r, which Claude
    // Code's first run does not ask for.
    expect(KEY_ROW.map((k) => k.key).sort()).toEqual(
      ['backspace', 'backtab', 'ctrl-c', 'ctrl-d', 'down', 'enter', 'esc', 'left', 'pgdn', 'pgup', 'right', 'tab', 'up'])
  })
})

describe('the screen asks for text presentation', () => {
  it('sets font-variant-emoji: text on the screen, so a symbol is never a colour emoji that ignores its run', () => {
    const vue = readFileSync(resolve(process.cwd(), 'src/views/TerminalView.vue'), 'utf8')
    const screen = /\n\.screen \{([^}]*)\}/.exec(vue)
    expect(screen, 'the .screen rule').not.toBeNull()
    expect(screen![1]).toMatch(/font-variant-emoji:\s*text;/)
  })
})
