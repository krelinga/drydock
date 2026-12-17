// A workspace's Claude Code card (per-workspace-claude design, *What the
// operator does*), in Chromium through Caddy against the real `drydock serve`,
// which the harness starts per workspace — the only mode there is.
//
// A running workspace is seeded into the database (the stand-in docker has
// no container for it, and nothing here needs one); each state is the row's,
// read through the real view. What is live is asserted live: a secret written
// after the session started marks *Restart to apply secret changes* from the
// stream alone (the reducer's derivation, no reload), and *New session*
// settles on its job's end with the card saying why the start failed — the
// stand-in devcontainer refuses all but Sign in, the sign-in check and a
// held session start, which fails. A Sign in that ends signed in starts the
// session with no press, and the card shows it starting. *Sign in*'s web
// terminal survives a reload under the UI's own CSP, and what is typed in it
// reaches the PTY and nothing else (testing §10.2 item 12). At 360 px nothing
// scrolls sideways.

import { createHash, randomBytes } from 'node:crypto'
import { readFileSync } from 'node:fs'
import { DatabaseSync } from 'node:sqlite'
import path from 'node:path'
import { filesUnder, UI, type Stack } from './harness'
import { expect, putSecret, signIn, test } from './fixtures'

// A valid ULID (Crockford's alphabet, no I, L, O or U): the terminal routes refuse any other.
const WS = '01JC1A0DE00000000000000000'

function db<T>(stack: Stack, f: (d: DatabaseSync) => T): T {
  const d = new DatabaseSync(stack.db)
  try {
    d.exec('PRAGMA busy_timeout = 5000')
    return f(d)
  } finally {
    d.close()
  }
}

function seed(stack: Stack, cols: Record<string, string | number | null>): void {
  db(stack, (d) => {
    d.exec(`INSERT OR IGNORE INTO repository (id, installation_id, full_name, default_branch) VALUES (434343, 1, 'o/alpha', 'main')`)
    // Under the stack's root, where the docker guard's directory beside it
    // can be made, so an exec reaches the stand-in devcontainer.
    d.prepare(`INSERT OR IGNORE INTO workspace (id, repository_id, host_path, branch, state) VALUES (?, 434343, ?, 'main', 'running')`)
      .run(WS, path.join(stack.root, 'ws', WS, 'alpha'))
    const set = Object.keys(cols).map((k) => `${k} = ?`).join(', ')
    d.prepare(`UPDATE workspace SET ${set} WHERE id = ?`).run(...Object.values(cols), WS)
  })
}

const hourAgo = () => new Date(Date.now() - 3600_000).toISOString()

test.describe.configure({ mode: 'serial' })

// The seeded rows go once the file is done, with Drydock stopped so nothing
// it holds in memory outlives them, and started again for the specs after.
test.afterAll(async ({ stack }) => {
  await stack.withDrydockStopped(() => {
    db(stack, (d) => {
      d.exec(`DELETE FROM workspace WHERE id = '${WS}'`)
      d.exec(`DELETE FROM repository WHERE id = 434343`)
      d.exec(`DELETE FROM secret WHERE name = 'BROWSER_TIER_RESTART'`)
    })
  })
})

test.use({ viewport: { width: 360, height: 780 } })

test('a signed-out workspace offers Sign in, and no fleet banner or fleet sign-in appears', async ({ signedIn: page, stack }) => {
  seed(stack, { claude_signin: 'signed_out', claude_signin_at: hourAgo(), claude_session: 'none' })
  await page.goto(`${UI}/`)
  const card = page.locator('[data-test="claude-section"]').first()
  await expect(card.locator('[data-test="claude-line"]')).toHaveText('Claude Code is signed out')
  await expect(card.locator('[data-test="claude-signin"]')).toBeVisible()
  await expect(page.locator('[data-test="fleet-banner"]')).toHaveCount(0)
  await page.goto(`${UI}/settings`)
  await expect(page.locator('[data-test="claude-per-workspace"]')).toBeVisible()
  // Control: the shared mode's section, and its Sign in, are not here.
  await expect(page.locator('[data-test="claude-identity"]')).toHaveCount(0)
})

test('a running session shows its presses and version, and a secret change marks Restart live', async ({ signedIn: page, stack }) => {
  seed(stack, {
    claude_signin: 'signed_in', claude_signin_at: hourAgo(), claude_session: 'running',
    claude_session_started_at: hourAgo(), claude_session_id: '0b0e1c3a-1d1e-4f00-8a00-000000000001',
    claude_version: '2.1.400 (Claude Code)', claude_version_fallback: 1,
  })
  await page.goto(`${UI}/ws/${WS}`)
  const s = page.locator('[data-test="claude-section"]')
  await expect(s.locator('[data-test="claude-line"]')).toHaveText('Session running')
  await expect(s.locator('[data-test="claude-view"]')).toBeVisible()
  await expect(s.getByRole('button', { name: 'Restart session' })).toBeVisible()
  await expect(s.getByRole('button', { name: 'End session' })).toBeVisible()
  await expect(s.locator('[data-test="claude-version"]')).toHaveText('Claude Code 2.1.400 (Claude Code) (the Feature’s fallback)')
  await expect(s.locator('[data-test="claude-attach"]')).toContainText('drydock attach')
  await expect(s.locator('[data-test="claude-secrets"]')).toHaveCount(0)

  // A secret written now, after the session started: the stream alone marks it.
  expect(await putSecret(page, 'BROWSER_TIER_RESTART')).toBe(200)
  await expect(s.locator('[data-test="claude-secrets"]')).toBeVisible()

  const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
  expect(overflow, 'horizontal scroll at 360 px').toBeLessThanOrEqual(0)
})

test('New session settles on its job, and the card says why the start failed', async ({ signedIn: page, stack }) => {
  seed(stack, { claude_signin: 'signed_in', claude_session: 'none', claude_session_started_at: null, claude_session_id: null, claude_version: null })
  await page.goto(`${UI}/ws/${WS}`)
  const s = page.locator('[data-test="claude-section"]')
  await expect(s.locator('[data-test="claude-line"]')).toHaveText('No session')
  const press = s.getByRole('button', { name: 'New session' })
  await press.click()
  // The exec ran and failed in the stand-in: the in-container sentence, never
  // the one a refused id or an unreadable workspace would give.
  await expect(s.locator('[data-test="claude-note"]')).toHaveText("Drydock could not start the session in the workspace's container.")
  await expect(press).toBeEnabled()
})

test('a parked session says where to look', async ({ signedIn: page, stack }) => {
  seed(stack, { claude_signin: 'signed_in', claude_session: 'parked', claude_session_started_at: hourAgo(), claude_session_detail: null })
  await page.goto(`${UI}/ws/${WS}`)
  await expect(page.locator('[data-test="claude-section"]').locator('[data-test="claude-line"]')).toHaveText('Session parked. View session shows why.')
})

// The owner's case: a sign-in open on the desktop, Sign in pressed on the
// phone. Two auth sessions (two browser contexts, each signed in); the phone
// is refused, offered End-and-open right there (never a pointer at Settings,
// whose Claude section this mode replaces), and once the desktop's terminal
// has ended it opens its own. The stand-in devcontainer (harness.ts) holds
// the sign-in's terminal open, and logs the `drydock signin --end` an End runs:
// what the button's copy says ending does.
test('a sign-in open on another device is ended and opened here from the refusal', async ({ signedIn: desktop, stack, browser }) => {
  seed(stack, { claude_signin: 'signed_out', claude_signin_at: hourAgo(), claude_session: 'none' })
  const phoneContext = await browser.newContext({ viewport: { width: 360, height: 780 } })
  try {
    await desktop.goto(`${UI}/ws/${WS}`)
    await desktop.locator('[data-test="claude-section"] [data-test="claude-signin"]').click()
    await expect(desktop).toHaveURL(/\/terminal\/[0-9a-f]{24}$/, { timeout: 30_000 })
    const theirs = desktop.url().split('/').pop()!
    // The End of the desktop's sign-in: `--end web-<nonce>-<its relay id>`.
    const endsTheirs = (l: string) => l.includes('-- drydock signin --end web-') && l.endsWith(`-${theirs}`)
    await expect(desktop.locator('[data-test="terminal-screen"]')).toContainText('Stand-in sign-in, waiting.', { timeout: 30_000 })

    const phone = await phoneContext.newPage()
    await phone.goto(`${UI}/signin`)
    expect(await signIn(phone, stack.password)).toBe(204)
    await phone.goto(`${UI}/ws/${WS}`)
    const s = phone.locator('[data-test="claude-section"]')
    await s.locator('[data-test="claude-signin"]').click()
    const box = s.locator('[data-test="claude-elsewhere"]')
    await expect(box).toContainText('Sign in is open on another device')
    await expect(box).toContainText('Ending it stops that sign-in, and whatever was done in it so far is lost.')
    await expect(s).not.toContainText('Settings')
    const overflow = await phone.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth)
    expect(overflow, 'horizontal scroll at 360 px').toBeLessThanOrEqual(0)
    expect(stack.devcontainerLog().filter(endsTheirs)).toHaveLength(0)

    await box.getByRole('button', { name: 'End it and sign in here' }).click()
    await expect(phone).toHaveURL(/\/terminal\/[0-9a-f]{24}$/, { timeout: 30_000 })
    expect(phone.url().split('/').pop()).not.toBe(theirs)
    await expect(phone.locator('[data-test="terminal-screen"]')).toContainText('Stand-in sign-in, waiting.', { timeout: 30_000 })
    // The desktop's terminal ended as closed, and its sign-in was ended in the
    // container by its own id: ending a sign-in stops it, as the copy says.
    await expect(desktop.locator('[data-test="terminal-ended"]')).toContainText('The sign-in terminal was closed.')
    expect(stack.devcontainerLog().filter(endsTheirs)).toHaveLength(1)

    // The phone's own: ended from its page, so the specs after this have none open.
    await phone.getByRole('button', { name: 'End', exact: true }).click()
    await expect(phone.locator('[data-test="terminal-ended"]')).toBeVisible()
  } finally {
    await phoneContext.close()
  }
})

// The owner's decision 19: a Sign in that ends signed in starts the session
// by itself, through New session's own job — no press. The stand-in's check
// says signed in once the "login" is done; its session start is held, so
// the card can be seen starting (a page loaded meanwhile included: the view
// carries it), then fails as with no container, with New session's own
// sentence, and the activity says it was after Sign in.
test('a Sign in that ends signed in starts the session by itself, and the card shows it starting', async ({ signedIn: page, stack }) => {
  seed(stack, {
    claude_signin: 'signed_out', claude_signin_at: hourAgo(), claude_session: 'none', claude_session_started_at: null,
    claude_session_id: null, claude_session_detail: null, claude_version: null,
  })
  const startArgv = (l: string) => l.includes('-- tmux new-session -d -s drydock -- drydock-session ')
  const startsBefore = stack.devcontainerLog().filter(startArgv).length
  stack.holdSessionStart(true)
  try {
    await page.goto(`${UI}/ws/${WS}`)
    const s = page.locator('[data-test="claude-section"]')
    await s.locator('[data-test="claude-signin"]').click()
    await expect(page).toHaveURL(/\/terminal\/[0-9a-f]{24}$/, { timeout: 30_000 })
    await expect(page.locator('[data-test="terminal-screen"]')).toContainText('Stand-in sign-in, waiting.', { timeout: 30_000 })
    // The login is done in the terminal: the check after it will say so.
    stack.wsLoggedIn(true)
    await page.locator('[data-test="key-exit"]').click()
    await expect(page.locator('[data-test="signin-ok"]')).toContainText('Drydock starts this workspace’s session by itself', { timeout: 30_000 })
    await page.locator('[data-test="terminal-back"]').click()
    await expect(s.locator('[data-test="claude-line"]')).toHaveText('Starting the session…', { timeout: 30_000 })
    await expect(s.getByRole('button', { name: 'New session' })).toHaveCount(0)
    // A page loaded now shows it too: the view carries the start.
    await page.reload()
    await expect(s.locator('[data-test="claude-line"]')).toHaveText('Starting the session…')
    expect(stack.devcontainerLog().filter(startArgv)).toHaveLength(startsBefore + 1)

    stack.holdSessionStart(false)
    await expect(s.locator('[data-test="claude-note"]')).toHaveText("Drydock could not start the session in the workspace's container.", { timeout: 30_000 })
    await expect(s.locator('[data-test="claude-line"]')).toHaveText('No session')
    await expect(s.getByRole('button', { name: 'New session' })).toBeVisible()
    await expect(page.locator('[data-test="event-message"]').filter({ hasText: 'The Claude Code session did not start after Sign in.' })).toHaveCount(1)
    expect(stack.devcontainerLog().filter(startArgv)).toHaveLength(startsBefore + 1)
  } finally {
    stack.holdSessionStart(false)
    stack.wsLoggedIn(false)
  }
})

// Item 12 is why the terminal outlives the page: the operator leaves for
// their browser to authorize, and the page may be discarded meanwhile. A
// reload is a real navigation, so only this tier reaches the re-attach. The
// page runs under the UI's own CSP, which the server renderer must need
// nothing relaxed for (Spike 11 A3): every violation is counted. Then what is
// typed — a login code, in the real thing: it goes up in a request body, is
// written to the PTY (the stand-in records its hash, with echo off as Claude
// Code's login prompt has it), and is in nothing the stack writes, any URL a
// request carried, or the page.
test('Sign in\'s terminal survives a reload under the CSP, and what is typed reaches the PTY and nothing else', async ({ signedIn: page, stack }) => {
  seed(stack, {
    claude_signin: 'signed_out', claude_signin_at: hourAgo(), claude_session: 'none', claude_session_started_at: null,
    claude_session_id: null, claude_session_detail: null, claude_version: null,
  })
  // Every CSP violation the page raises, across navigations.
  await page.addInitScript(() => {
    const w = window as unknown as { __csp?: string[] }
    w.__csp = []
    document.addEventListener('securitypolicyviolation', (e) => { w.__csp!.push(`${e.violatedDirective} ${e.sourceFile}`) })
  })
  const violations = async () => page.evaluate(() => (window as unknown as { __csp?: string[] }).__csp ?? [])
  const code = `cnryTYPED${randomBytes(16).toString('hex')}`
  const sha = createHash('sha256').update(code).digest('hex')

  await page.goto(`${UI}/ws/${WS}`)
  await page.locator('[data-test="claude-section"] [data-test="claude-signin"]').click()
  await expect(page).toHaveURL(/\/terminal\/[0-9a-f]{24}$/, { timeout: 30_000 })
  const screen = page.locator('[data-test="terminal-screen"]')
  await expect(screen).toContainText('Stand-in sign-in, waiting.', { timeout: 30_000 })

  // The app switch: the page is gone and comes back to the same terminal.
  const id = page.url().split('/').pop()
  await page.reload()
  await expect(screen).toContainText('Stand-in sign-in, waiting.', { timeout: 30_000 })
  expect(page.url().split('/').pop()).toBe(id)

  stack.apiTap.clear()
  const line = page.locator('[data-test="terminal-line"]')
  await line.fill(code)
  await page.locator('[data-test="terminal-send"]').click()
  await expect(line).toHaveValue('')
  // Control: it reached the PTY, as typed — the stand-in logs its hash.
  await expect.poll(() => stack.typedHashes()).toContain(sha)

  // Its request: a POST with the UI's Origin and the text in its body —
  // never in its path, whose query says only that it is a line.
  const inputs = stack.apiTap.seen.filter((s) => s.method === 'POST' && /^\/api\/terminals\/[0-9a-f]{24}\/input\?type=line$/.test(s.path))
  expect(inputs.length).toBe(1)
  expect(inputs[0]!.origin).toBe(UI)
  expect(inputs[0]!.status).toBe(204)

  // No CSP violation on the terminal page since its last load (the reload):
  // the server renderer needs nothing relaxed (Spike 11 A3).
  expect(await violations()).toEqual([])

  // The sweep: every file the stack wrote — Caddy's log, Drydock's log, the
  // database and its WAL, the stand-ins' logs — every URL any request
  // carried, and the page as it stands.
  const written = filesUnder(stack.root)
  expect(written.some((f) => f.endsWith('drydock.db'))).toBe(true) // control: the sweep sees the store
  expect(written.some((f) => readFileSync(f).includes(sha))).toBe(true) // control: and reads what is in a file
  // Control: the storage read sees what is there (vue-router keeps history.state).
  expect(await page.evaluate(() => JSON.stringify(history.state))).toContain('current')
  for (const f of written) {
    expect(readFileSync(f).includes(code), `${f} holds what was typed`).toBe(false)
  }
  for (const s of stack.apiTap.seen) expect(s.path).not.toContain(code)
  expect(page.url()).not.toContain(code)
  expect(await page.content()).not.toContain(code)
  const values = await page.locator('input, textarea').evaluateAll((els) => els.map((e) => (e as HTMLInputElement).value))
  expect(values.join('\n')).not.toContain(code)
  // Nothing the page keeps across loads holds it either.
  const kept = await page.evaluate(() => JSON.stringify([
    Object.entries(localStorage), Object.entries(sessionStorage), history.state,
  ]))
  expect(kept).not.toContain(code)

  // Control: the listener hears a violation when one happens — an inline
  // style attribute, which the CSP refuses and :style's CSSOM writes never are.
  await page.evaluate(() => { const d = document.createElement('div'); d.setAttribute('style', 'color: red'); document.body.append(d) })
  await expect.poll(violations).not.toEqual([])

  // Ended, so the specs after this have none open; the check after it finds
  // the workspace still signed out, and starts nothing.
  await page.locator('[data-test="key-exit"]').click()
  await expect(page.locator('[data-test="terminal-ended"]')).toBeVisible({ timeout: 30_000 })
})
