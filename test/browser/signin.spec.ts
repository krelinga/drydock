// Sign in through the web terminal, through the real stack (per-workspace-
// claude design, stage 1; testing §10.2 item 12): Chromium, Caddy on the
// shipped Caddyfile, the real `drydock serve` and its terminal relay on a real
// PTY — with fakeclaude's plain interactive `claude` (a synthetic first run
// around the recorded login) behind the harness's stand-in docker, where the
// login container's claude would be.
//
// Item 12 is why the terminal outlives the page: the operator leaves for their
// browser to authorize, and the page may be discarded meanwhile. A reload is a
// real navigation, so only this tier reaches the re-attach. The page runs
// under the UI's own CSP, which the server renderer must need nothing relaxed
// for (Spike 11 A3): every violation is counted. Then the code's path: it goes
// up in a request body as raw text, is typed into the PTY, and is in nothing
// the stack writes or any URL a request carried.

import { readFileSync } from 'node:fs'
import { createHash } from 'node:crypto'
import path from 'node:path'
import { filesUnder, UI } from './harness'
import { expect, test } from './fixtures'

// The Console choice leaves no login, and the page says so in S6's sentence.
// The stand-in docker serves a credential only once a sign-in has had a code
// accepted, so the login a test before this one made is taken off first: the
// test holds whatever order it runs in.
test('a Console login leaves no Claude account login, and the page says so', async ({ signedIn: page, stack }) => {
  stack.forgetLogin()
  await page.goto(`${UI}/settings#claude`)
  const section = page.locator('[data-test="claude-identity"]')
  // Whatever a test before left stored, the button is there: Sign in to
  // Claude when no login is stored, Sign in again beside one.
  await section.getByRole('button', { name: /^Sign in (to Claude|again)$/ }).click()
  const screen = page.locator('[data-test="terminal-screen"]')
  await expect(screen).toContainText('Choose the text style', { timeout: 30_000 })
  await page.locator('[data-test="key-enter"]').click()
  await expect(screen).toContainText('Select login method')
  await page.locator('[data-test="key-down"]').click()
  await page.locator('[data-test="key-enter"]').click()
  await expect(screen).toContainText('synthetic prompt', { timeout: 30_000 })
  // The one-press /exit ends it, and at 360 px the key row wraps: no sideways scroll.
  await page.setViewportSize({ width: 360, height: 740 })
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true)
  await page.locator('[data-test="key-exit"]').click()
  await expect(page.locator('[data-test="signin-not-claude"]')).toContainText('Anthropic Console API key', { timeout: 30_000 })
  await expect(page.locator('[data-test="signin-ok"]')).toHaveCount(0)
})

test('Sign in runs Claude Code in the web terminal, survives a reload, and the code reaches the PTY and nothing else', async ({ signedIn: page, stack }) => {
  // Every CSP violation the page raises, across navigations.
  await page.addInitScript(() => {
    const w = window as unknown as { __csp?: string[] }
    w.__csp = []
    document.addEventListener('securitypolicyviolation', (e) => { w.__csp!.push(`${e.violatedDirective} ${e.sourceFile}`) })
  })
  const violations = async () => page.evaluate(() => (window as unknown as { __csp?: string[] }).__csp ?? [])

  await page.goto(`${UI}/settings#claude`)
  const section = page.locator('[data-test="claude-identity"]')
  await expect(section.locator('[data-test="claude-state"]')).toHaveText('No one has signed in yet.')
  await expect(page.getByRole('link', { name: 'Sign in to Claude' })).toHaveCount(0)
  await section.getByRole('button', { name: 'Sign in to Claude' }).click()

  await expect(page).toHaveURL(/\/terminal\/[0-9a-f]{24}$/, { timeout: 30_000 })
  const screen = page.locator('[data-test="terminal-screen"]')
  await expect(screen).toContainText('Choose the text style', { timeout: 30_000 })
  await page.locator('[data-test="key-enter"]').click()
  await expect(screen).toContainText('Select login method')
  await page.locator('[data-test="key-enter"]').click()

  const link = page.locator('[data-test="terminal-link"]').first()
  await expect(link).toBeVisible({ timeout: 30_000 })
  const url = await link.getAttribute('href')
  expect(url).toMatch(/^https:\/\/claude\.com\/cai\/oauth\/authorize\?/)
  expect(await link.getAttribute('rel')).toBe('noopener noreferrer')

  // The app switch: the page is gone and comes back to the same terminal.
  await page.reload()
  await expect(page.locator('[data-test="terminal-link"]').first()).toHaveAttribute('href', url!, { timeout: 30_000 })

  stack.apiTap.clear()
  const line = page.locator('[data-test="terminal-line"]')
  await line.fill(stack.loginCode)
  await page.locator('[data-test="terminal-send"]').click()
  await expect(line).toHaveValue('')
  await expect(screen).toContainText('synthetic prompt', { timeout: 30_000 })
  await line.fill('/exit')
  await line.press('Enter')
  await expect(page.locator('[data-test="terminal-ended"]')).toBeVisible({ timeout: 30_000 })
  // The check after a sign-in found the login the terminal made.
  await expect(page.locator('[data-test="signin-ok"]')).toBeVisible({ timeout: 30_000 })
  // No CSP violation on the terminal page, since its last load (the reload):
  // the server renderer needs nothing relaxed (Spike 11 A3).
  expect(await violations()).toEqual([])
  await page.goto(`${UI}/settings#claude`)
  await expect(section.locator('[data-test="claude-account"]')).toHaveText('fixture@example.invalid', { timeout: 30_000 })

  // The code's request: a POST with the UI's Origin and the text in its body
  // — never in its path, whose query says only that it is a line.
  const inputs = stack.apiTap.seen.filter((s) => s.method === 'POST' && /^\/api\/terminals\/[0-9a-f]{24}\/input\?type=line$/.test(s.path))
  expect(inputs.length).toBe(2)
  for (const s of inputs) {
    expect(s.origin).toBe(UI)
    expect(s.status).toBe(204)
  }

  // Control: the code really reached the PTY — fakeclaude logs its hash.
  const evs = readFileSync(path.join(stack.root, 'fakeclaude-state', 'events.jsonl'), 'utf8')
  const sha = createHash('sha256').update(stack.loginCode).digest('hex')
  expect(evs).toContain(`"sha256":"${sha}","len":${stack.loginCode.length},"verdict":"accepted"`)
  expect(evs).not.toContain('"kind":"violation"')

  // Control: the listener hears a violation when one happens — an inline
  // style attribute, which the CSP refuses and :style's CSSOM writes never are.
  await page.evaluate(() => { const d = document.createElement('div'); d.setAttribute('style', 'color: red'); document.body.append(d) })
  await expect.poll(violations).not.toEqual([])

  // The sweep: every file the stack wrote — Caddy's log, Drydock's log, the
  // database and its WAL, the stand-in docker's argv log — every URL any
  // request carried, and the page as it stands.
  const [code, state] = stack.loginCode.split('#') as [string, string]
  const written = filesUnder(stack.root)
  expect(written.some((f) => f.endsWith('drydock.db'))).toBe(true) // control: the sweep sees the store
  // Control: the storage read sees what is there (vue-router keeps history.state).
  expect(await page.evaluate(() => JSON.stringify(history.state))).toContain('current')
  for (const part of [stack.loginCode, code, state]) {
    for (const f of written) {
      expect(readFileSync(f).includes(part), `${f} holds the code`).toBe(false)
    }
    for (const s of stack.apiTap.seen) expect(s.path).not.toContain(part)
    expect(page.url()).not.toContain(part)
    expect(await page.content()).not.toContain(part)
    const values = await page.locator('input, textarea').evaluateAll((els) => els.map((e) => (e as HTMLInputElement).value))
    expect(values.join('\n')).not.toContain(part)
    // Nothing the page keeps across loads holds it either.
    const kept = await page.evaluate(() => JSON.stringify([
      Object.entries(localStorage), Object.entries(sessionStorage), history.state,
    ]))
    expect(kept).not.toContain(part)
  }
})
