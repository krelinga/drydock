// The update notice (frontend §4.3a; #244), in Chromium through Caddy against
// the real `drydock serve`: a page left open while Drydock is upgraded learns
// it when its stream comes back from the new binary, says so, and reloads
// only when Reload is pressed — after which it runs the new release and says
// nothing. Its control: a restart onto the same release asks the server its
// release just the same, and says nothing.
//
// The upgrade is played with two binaries stamped as releases
// (Stack.buildRelease: `-X main.version=`, as deploy/package.sh stamps one),
// swapped in while Drydock is stopped, as an upgrade swaps it. The tier's own
// binary says `dev`, which is never nagged, and is put back afterwards.

import { UI } from './harness'
import { expect, seenBy, test } from './fixtures'

test('a page open across an upgrade offers Reload, and only Reload reloads it', async ({ signedIn: page, stack }) => {
  test.setTimeout(240_000)
  const original = stack.bin
  const v1 = stack.buildRelease('v0.0.1')
  const v2 = stack.buildRelease('v0.0.2')
  const notice = page.locator('[data-test="update-notice"]')
  /** The page asked the server its release since the tap was last cleared. */
  const askedMeta = () => seenBy(stack.apiTap.seen, (s) => s.method === 'GET' && s.path === '/api/meta' && s.status === 200,
    'GET /api/meta', 60_000)
  try {
    await stack.withDrydockStopped(() => { stack.bin = v1 })
    await page.setViewportSize({ width: 360, height: 740 })
    stack.apiTap.clear()
    await page.goto(`${UI}/`)
    await expect(page.getByRole('heading', { name: 'Workspaces' })).toBeVisible()
    // The page is v0.0.1's: the server wrote its release into the HTML.
    expect(await page.locator('meta[name="drydock-version"]').getAttribute('content')).toBe('v0.0.1')
    await askedMeta()
    await expect(notice).toHaveCount(0)

    // A marker that lives only as long as this document does.
    await page.evaluate(() => { (window as unknown as { __before: boolean }).__before = true })

    // Control: Drydock restarts onto the same release. The stream comes back,
    // the page asks again, and there is nothing to say.
    await stack.withDrydockStopped(() => { stack.bin = v1 })
    stack.apiTap.clear()
    await askedMeta()
    await expect(page.getByRole('heading', { name: 'Workspaces' })).toBeVisible()
    await expect(notice).toHaveCount(0)

    // The upgrade.
    await stack.withDrydockStopped(() => { stack.bin = v2 })
    await expect(notice).toBeVisible({ timeout: 60_000 })
    await expect(notice).toContainText('Drydock was updated — reload')
    await expect(notice).toContainText('Drydock was updated to v0.0.2. This page is still running v0.0.1')
    // At 360 px nothing scrolls sideways.
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true)
    // It has not reloaded by itself.
    expect(await page.evaluate(() => (window as unknown as { __before?: boolean }).__before)).toBe(true)

    stack.apiTap.clear()
    await Promise.all([page.waitForEvent('load'), notice.getByRole('button', { name: 'Reload' }).click()])
    // A new document, from the new binary, asking again — and saying nothing.
    expect(await page.evaluate(() => (window as unknown as { __before?: boolean }).__before)).toBeUndefined()
    expect(await page.locator('meta[name="drydock-version"]').getAttribute('content')).toBe('v0.0.2')
    await expect(page.getByRole('heading', { name: 'Workspaces' })).toBeVisible()
    await askedMeta()
    await expect(notice).toHaveCount(0)
  } finally {
    await stack.withDrydockStopped(() => { stack.bin = original })
  }
})
