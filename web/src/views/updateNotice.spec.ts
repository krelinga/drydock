// The update notice (frontend §4.3a), through the real app against the mock:
// the page's release is what its HTML says (the server's version slot), the
// server's is GET /api/meta's, asked on every stream open — so a page left
// open across an upgrade says so once Drydock is back, offers Reload, and
// never reloads by itself.

import { afterEach, describe, expect, it, vi } from 'vitest'
import { FakeEventSource } from '../test/fakeEventSource'
import { freshBackend, mountApp, settle, useMockApi } from '../test/setup'
import { navigation } from '../lib/returnPath'

useMockApi()

/** The slot internal/web fills, as a page served by a `version` build carries it. */
function servedAs(version: string): void {
  document.head.querySelectorAll('meta[name="drydock-version"]').forEach((m) => m.remove())
  const m = document.createElement('meta')
  m.name = 'drydock-version'
  m.content = version
  document.head.appendChild(m)
}

afterEach(() => {
  document.head.querySelectorAll('meta[name="drydock-version"]').forEach((m) => m.remove())
  vi.restoreAllMocks()
})

type Wrapper = Awaited<ReturnType<typeof mountApp>>['wrapper']
const notice = (w: Wrapper) => w.find('[data-test="update-notice"]')
const metaAsks = (log: Array<{ method: string; url: string }>) =>
  log.filter((r) => r.method === 'GET' && new URL(r.url).pathname === '/api/meta').length

describe('the update notice', () => {
  it('appears when the stream comes back from a newer release, and Reload is the only thing that reloads', async () => {
    const reload = vi.spyOn(navigation, 'reload').mockImplementation(() => {})
    servedAs('v0.23.1')
    const b = freshBackend({ signedIn: true, version: 'v0.23.1' })
    const { wrapper } = await mountApp('/')
    const es = FakeEventSource.latest().open()
    await settle()
    // Control: the same release on load says nothing — and was asked.
    expect(metaAsks(b.log)).toBe(1)
    expect(notice(wrapper).exists()).toBe(false)

    // The upgrade: Drydock restarts, the browser's EventSource reconnects to
    // the new binary.
    es.drop()
    b.version = 'v0.24.0'
    es.open()
    await settle()
    expect(metaAsks(b.log)).toBe(2)
    const n = notice(wrapper)
    expect(n.exists()).toBe(true)
    expect(n.text()).toContain('Drydock was updated — reload')
    expect(n.find('[data-test="update-notice-text"]').text()).toBe(
      'Drydock was updated to v0.24.0. This page is still running v0.23.1: reload it to use the new version.')
    // Nothing reloaded on its own.
    expect(reload).not.toHaveBeenCalled()

    const button = n.find('[data-test="update-reload"]')
    expect(button.element.tagName).toBe('BUTTON')
    expect(button.text()).toBe('Reload')
    await button.trigger('click')
    expect(reload).toHaveBeenCalledTimes(1)
  })

  it('appears on load when the server already runs another release', async () => {
    servedAs('v0.24.0')
    freshBackend({ signedIn: true, version: 'v0.23.1' })
    const { wrapper } = await mountApp('/')
    FakeEventSource.latest().open()
    await settle()
    expect(notice(wrapper).find('[data-test="update-notice-text"]').text()).toBe(
      'Drydock is now v0.23.1, older than the v0.24.0 this page is running: reload it to match.')
  })

  it('reflects the server: a rollback to the page’s release takes it down again', async () => {
    servedAs('v0.23.1')
    const b = freshBackend({ signedIn: true, version: 'v0.24.0' })
    const { wrapper } = await mountApp('/')
    const es = FakeEventSource.latest().open()
    await settle()
    expect(notice(wrapper).exists()).toBe(true) // control
    es.drop()
    b.version = 'v0.23.1'
    es.open()
    await settle()
    expect(notice(wrapper).exists()).toBe(false)
  })

  it('a dev build, or a page with no release in its HTML, is never nagged', async () => {
    for (const [own, server] of [['dev', 'v0.24.0'], ['v0.23.1', 'dev'], ['', 'v0.24.0'], [null, 'v0.24.0']] as const) {
      if (own === null) document.head.querySelectorAll('meta[name="drydock-version"]').forEach((m) => m.remove())
      else servedAs(own)
      const b = freshBackend({ signedIn: true, version: server })
      const { wrapper } = await mountApp('/')
      FakeEventSource.latest().open()
      await settle()
      expect(metaAsks(b.log), `${own} → ${server}`).toBe(1)
      expect(notice(wrapper).exists(), `${own} → ${server}`).toBe(false)
      wrapper.unmount()
    }
    // Control: the same mount with two releases that differ does speak.
    servedAs('v0.23.1')
    freshBackend({ signedIn: true, version: 'v0.24.0' })
    const { wrapper } = await mountApp('/')
    FakeEventSource.latest().open()
    await settle()
    expect(notice(wrapper).exists()).toBe(true)
  })
})
