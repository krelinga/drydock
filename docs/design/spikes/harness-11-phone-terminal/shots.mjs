// Headless check of the page at phone size (390×844): each renderer, three
// programs, screenshots into ./screenshots, and the CSP violations the page
// counted. Never starts live claude or bash.
//
//   node shots.mjs '<url with #t=…>' [chromium|webkit] [dom|webgl] [suffix]
//
// Playwright comes from web/node_modules (npm ci there first), or from the
// package.json PLAYWRIGHT_FROM names.
import { createRequire } from 'node:module';
import { mkdirSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import path from 'node:path';

const here = path.dirname(fileURLToPath(import.meta.url));
const require = createRequire(process.env.PLAYWRIGHT_FROM || path.join(here, '../../../../web/package.json'));
const pw = require('playwright');

const [url, engine = 'chromium', renderer = 'dom', suffix = ''] = process.argv.slice(2);
if (!url || !url.includes('#t=')) {
  console.error('usage: node shots.mjs <url with #t=…> [chromium|webkit] [dom|webgl] [suffix]');
  process.exit(2);
}
const out = path.join(here, 'screenshots');
mkdirSync(out, { recursive: true });

const browser = await pw[engine].launch();
const ctx = await browser.newContext({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 1, isMobile: engine === 'chromium', hasTouch: true });
const page = await ctx.newPage();
await page.goto(url);
await page.evaluate((r) => localStorage.setItem('spike11.renderer', r), renderer);
await page.reload();
await page.waitForFunction(() => document.querySelector('#program').options.length > 0);

const token = new URL(url).hash.slice(3);
const api = (p, body) => page.evaluate(async ([p, body, token]) => {
  const r = await fetch(p, { method: 'POST', headers: { 'X-Spike-Token': token, 'Content-Type': 'application/json' }, body: JSON.stringify(body) });
  return r.status;
}, [p, body, token]);
const wait = (ms) => page.waitForTimeout(ms);
const tag = `${engine}-${renderer}${suffix}`;
const shot = async (name) => {
  for (const view of ['xterm', 'html']) {
    await page.click(`[data-view="${view}"]`);
    await wait(400);
    const file = path.join(out, `${name}-${view === 'xterm' ? 'xterm' : 'server'}-${tag}.png`);
    await page.screenshot({ path: file });
    console.log('wrote', path.relative(here, file));
  }
};

await wait(800); // the fit-to-width resize
await api('/api/start', { mode: 'replay:login' });
await wait(1500);
await page.fill('#line', 'not-the-code');
await page.click('#send');
await wait(2000);
await shot('login');

await api('/api/start', { mode: 'replay:serve' });
await wait(8000);
await shot('serve');

await api('/api/start', { mode: 'demo' });
await wait(1000);
// Typed straight into xterm.js, as a phone keyboard would…
await page.click('[data-view="xterm"]');
await page.click('#xterm');
await page.keyboard.type('typed into xterm');
await page.keyboard.press('Enter');
await wait(5500);
await page.keyboard.press('Enter'); // answer the menu
await wait(500);
// …then a line from the form, and a menu key from the button row.
await page.fill('#line', 'sent from the form');
await page.click('#send');
await wait(5500);
await page.click('[data-key="down"]');
await wait(400);
const screen = await page.textContent('#screen');
console.log('xterm keyboard reached the program:', screen.includes('typed into xterm') || (await page.textContent('#sb')).includes('typed into xterm'));
console.log('form line reached the program:', screen.includes('sent from the form'));
await shot('demo');

console.log('status:', await page.textContent('#status'));
await browser.close();
