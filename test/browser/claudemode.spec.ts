// The per-workspace mode's card (per-workspace-claude design, *What the
// operator does*), in Chromium through Caddy against the real `drydock serve`
// switched to the mode the way an operator switches it: stopped, `drydock
// claude-mode per-workspace`, started with `--claude-mode per-workspace`.
//
// A running workspace is seeded into the database (the stand-in docker has
// no container for it, and nothing here needs one); each state is the row's,
// read through the real view. What is live is asserted live: a secret written
// after the session started marks *Restart to apply secret changes* from the
// stream alone (the reducer's derivation, no reload), and *New session*
// settles on its job's end with the card saying why the start failed — the
// stand-in devcontainer refuses all but Sign in, the sign-in check and a
// held session start, which fails. A Sign in that ends signed in starts the
// session with no press, and the card shows it starting. At 360 px nothing scrolls
// sideways. Switched back to shared afterwards, for the specs after it.

import { DatabaseSync } from 'node:sqlite'
import path from 'node:path'
import { UI, type Stack } from './harness'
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

// Each switch restarts Drydock whether or not it was refused
// (withDrydockStopped), so a refusal fails this file, never every spec after it.
test.beforeAll(async ({ stack }) => {
  await stack.withDrydockStopped(() => stack.setClaudeMode('per-workspace'))
})

test.afterAll(async ({ stack }) => {
  await stack.withDrydockStopped(() => {
    // The switch back refuses while any workspace row exists, so the seeded
    // one goes first; the switch is attempted even if that delete threw, and
    // runs before the rest of the cleanup, which cannot then skip it.
    try {
      db(stack, (d) => d.exec(`DELETE FROM workspace WHERE id = '${WS}'`))
    } finally {
      stack.setClaudeMode('shared')
    }
    db(stack, (d) => {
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
  await expect(s.locator('[data-test="claude-attach"]')).toContainText('tmux attach -t drydock')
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
// the sign-in's terminal open, and logs the `tmux kill-session` an End runs:
// what the button's copy says ending does.
test('a sign-in open on another device is ended and opened here from the refusal', async ({ signedIn: desktop, stack, browser }) => {
  seed(stack, { claude_signin: 'signed_out', claude_signin_at: hourAgo(), claude_session: 'none' })
  const phoneContext = await browser.newContext({ viewport: { width: 360, height: 780 } })
  try {
    await desktop.goto(`${UI}/ws/${WS}`)
    await desktop.locator('[data-test="claude-section"] [data-test="claude-signin"]').click()
    await expect(desktop).toHaveURL(/\/terminal\/[0-9a-f]{24}$/, { timeout: 30_000 })
    const theirs = desktop.url().split('/').pop()!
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
    expect(stack.devcontainerLog().filter((l) => l.endsWith('-- tmux kill-session -t signin'))).toHaveLength(0)

    await box.getByRole('button', { name: 'End it and sign in here' }).click()
    await expect(phone).toHaveURL(/\/terminal\/[0-9a-f]{24}$/, { timeout: 30_000 })
    expect(phone.url().split('/').pop()).not.toBe(theirs)
    await expect(phone.locator('[data-test="terminal-screen"]')).toContainText('Stand-in sign-in, waiting.', { timeout: 30_000 })
    // The desktop's terminal ended as closed, and its sign-in's tmux session
    // was killed: ending a sign-in stops it, as the copy says.
    await expect(desktop.locator('[data-test="terminal-ended"]')).toContainText('The sign-in terminal was closed.')
    expect(stack.devcontainerLog().filter((l) => l.endsWith('-- tmux kill-session -t signin'))).toHaveLength(1)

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

// The reviewer's case, for real: a switch `drydock claude-mode` refuses (a
// workspace row exists) leaves Drydock started again, in the mode the
// database still holds, so the specs after it still have a Drydock.
test('a refused mode switch still leaves Drydock running', async ({ signedIn: page, stack }) => {
  seed(stack, { claude_signin: 'signed_in', claude_session: 'none' })
  await expect(stack.withDrydockStopped(() => stack.setClaudeMode('shared'))).rejects.toThrow()
  expect(stack.claudeMode).toBe('per-workspace')
  // Drydock answers, still in the per-workspace mode: the card is its section
  // (boot's resume re-checks the sign-in, so the line is not pinned here).
  await page.goto(`${UI}/ws/${WS}`)
  await expect(page.locator('[data-test="claude-section"]').locator('[data-test="claude-line"]')).toBeVisible()
})
