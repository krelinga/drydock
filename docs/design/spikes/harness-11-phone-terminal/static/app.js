// Spike 11's page: one PTY, two renderers.
//
//  - xterm.js (vendored, static/vendor/) fed raw PTY bytes over /ws;
//  - the server's own emulator, whose rendered rows arrive over /api/screen
//    (Server-Sent Events read with fetch, so the token can ride in a header)
//    and are drawn here as plain DOM text — no terminal logic in the page.
//
// The token is in the URL's fragment (#t=…), which the browser never sends;
// it goes to the server only in the X-Spike-Token header and as the
// websocket's first message. Nothing typed is stored or logged.
import { Terminal } from './vendor/xterm.mjs';

const $ = (s) => document.querySelector(s);
const token = new URLSearchParams(location.hash.slice(1)).get('t') || '';
const store = {
  get(k, d) { try { return localStorage.getItem('spike11.' + k) ?? d; } catch { return d; } },
  set(k, v) { try { localStorage.setItem('spike11.' + k, v); } catch { /* private mode */ } },
};

const state = {
  programs: [], mode: '', running: false, exit: null, error: '',
  cols: 80, rows: 30, wsUp: false, sseUp: false,
  csp: [], fontSize: Number(store.get('font', 13)) || 13,
  colsChoice: store.get('cols', 'fit'), rowsChoice: store.get('rows', 'fit'),
  view: store.get('view', 'xterm'), lastFrame: 0,
  renderer: store.get('renderer', 'dom'), glNote: '',
};

document.addEventListener('securitypolicyviolation', (e) => {
  // Which file asked, so a renderer's violations are told from the other's.
  const from = (e.sourceFile || '').split('/').pop() || 'page';
  state.csp.push(`${e.effectiveDirective || e.violatedDirective} from ${from}`);
  renderStatus();
});

async function api(path, body) {
  const r = await fetch(path, {
    method: body === undefined ? 'GET' : 'POST',
    headers: { 'X-Spike-Token': token, 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
    cache: 'no-store',
  });
  if (!r.ok) throw new Error(`${path}: ${r.status} ${(await r.text()).trim()}`);
  return r.status === 204 ? null : r.json();
}

// --- status and warning -----------------------------------------------------

function current() { return state.programs.find((p) => p.name === state.mode); }

function renderStatus() {
  const p = current();
  const parts = [];
  parts.push(state.mode ? `${state.mode}: ${state.running ? 'running' : state.exit !== null ? `exited ${state.exit}` : '…'}` : 'nothing running');
  parts.push(`${state.cols}×${state.rows}`);
  parts.push(`xterm ${state.wsUp ? '●' : '○'}`, `server ${state.sseUp ? '●' : '○'}`);
  parts.push(state.glNote || (state.renderer === 'webgl' ? 'xterm: WebGL…' : 'xterm: DOM'));
  if (state.cspMode === 'drydock') parts.push("CSP: Drydock UI's");
  const el = $('#status');
  el.textContent = parts.join(' · ');
  if (state.cspMode && state.cspMode !== 'drydock') {
    const s = document.createElement('span');
    s.className = 'bad';
    s.textContent = ` · COMPARISON ONLY: CSP ${state.cspMode}, not the policy Drydock's UI sends`;
    el.append(s);
  }
  if (state.csp.length) {
    const s = document.createElement('span');
    s.className = 'bad';
    const kinds = [...new Set(state.csp)].join(', ');
    s.textContent = ` · CSP blocked ${state.csp.length} (${kinds})`;
    el.append(s);
  }
  if (state.error) {
    const s = document.createElement('span');
    s.className = 'bad';
    s.textContent = ` · ${state.error}`;
    el.append(s);
  }
  const w = $('#warning');
  if (p && p.kind === 'claude') {
    w.hidden = false;
    w.textContent = 'LIVE Claude Code on the REAL account (this workspace\'s shared login). It can run commands with your approval. Quit with /exit. Do not run /login or /logout here.';
  } else if (p && p.kind === 'bash') {
    w.hidden = false;
    w.textContent = 'A real shell in the workspace, for whoever passes the preview gate. Exit with exit or ^D.';
  } else if (p && p.kind === 'demo') {
    w.hidden = false;
    w.textContent = 'Synthetic TUI: generic shapes, NOT a recording of Claude Code.';
  } else {
    w.hidden = true;
  }
}

// --- xterm.js ---------------------------------------------------------------

const term = new Terminal({
  fontFamily: getComputedStyle(document.documentElement).getPropertyValue('--mono'),
  fontSize: state.fontSize,
  theme: { background: '#1e1e1e', foreground: '#d4d4d4', cursor: '#d4d4d4' },
  scrollback: 2000,
  cursorBlink: false,
  cols: state.cols,
  rows: state.rows,
});
term.open($('#xterm'));

// xterm.js's default renderer is the DOM one, which injects <style> elements
// and style attributes — exactly what a style-src 'self' policy blocks. The
// WebGL renderer draws cells on a canvas instead; whether that is enough
// under Drydock's policy is one of the things this page measures.
let gl = null;
async function applyRenderer() {
  for (const b of document.querySelectorAll('[data-gl]')) b.classList.toggle('on', b.dataset.gl === state.renderer);
  if (state.renderer === 'webgl' && !gl) {
    try {
      const { WebglAddon } = await import('./vendor/addon-webgl.mjs');
      gl = new WebglAddon();
      gl.onContextLoss(() => { gl.dispose(); gl = null; state.glNote = 'WebGL context lost: back on DOM'; renderStatus(); });
      term.loadAddon(gl);
      state.glNote = 'xterm: WebGL';
    } catch (e) {
      gl = null;
      state.glNote = `WebGL failed: ${e.message || e}`;
    }
  } else if (state.renderer !== 'webgl' && gl) {
    gl.dispose(); gl = null;
    state.glNote = '';
  }
  renderStatus();
}

// The server's emulator answers the program's queries (cursor position,
// device attributes, colours); xterm.js answers them too, through onData.
// Its answers are dropped here so the program gets one, not two.
const REPLY = /^(\x1b\[[?>]?[\d;]*[cRn]|\x1b\[\?[\d;]*\$y|\x1b\[\?\d*u|\x1b\]\d+;rgb:[^\x07\x1b]*(\x07|\x1b\\)|\x1bP[^\x1b]*\x1b\\)$/;

let ws = null;
let wsDelay = 500;
function connectWS() {
  const url = `${location.protocol === 'https:' ? 'wss' : 'ws'}://${location.host}/ws`;
  ws = new WebSocket(url);
  ws.binaryType = 'arraybuffer';
  ws.onopen = () => { ws.send(token); state.wsUp = true; wsDelay = 500; renderStatus(); };
  ws.onmessage = (e) => {
    if (typeof e.data !== 'string') { term.write(new Uint8Array(e.data)); return; }
    const m = JSON.parse(e.data);
    if (m.type === 'reset') { term.reset(); term.resize(m.cols, m.rows); }
    else if (m.type === 'size') { term.resize(m.cols, m.rows); }
    else if (m.type === 'exit') { term.write(`\r\n\x1b[2m[exited ${m.code}]\x1b[0m\r\n`); }
    else if (m.type === 'forbidden') { state.error = 'token refused'; renderStatus(); }
  };
  ws.onclose = () => {
    state.wsUp = false; renderStatus();
    setTimeout(connectWS, wsDelay);
    wsDelay = Math.min(wsDelay * 2, 10000);
  };
}
term.onData((d) => { if (!REPLY.test(d) && ws && ws.readyState === 1) ws.send(d); });

// --- the server's renderer ----------------------------------------------------

let sbv = -1;
// stick: follow the bottom, as a terminal does, until the reader scrolls up.
let stick = true;
$('#html-view').addEventListener('scroll', () => {
  const v = $('#html-view');
  stick = v.scrollTop + v.clientHeight >= v.scrollHeight - 8;
});
function line(runs, styles) {
  const div = document.createElement('div');
  div.className = 'ln';
  for (const [text, si] of runs) {
    const st = styles[si] || {};
    let el;
    if (st.h && /^https?:\/\//i.test(st.h)) {
      el = document.createElement('a');
      el.href = st.h; el.target = '_blank'; el.rel = 'noopener noreferrer';
    } else {
      el = document.createElement('span');
    }
    el.textContent = text;
    if (st.fg) el.style.color = st.fg;
    if (st.bg) el.style.backgroundColor = st.bg;
    if (st.b) el.style.fontWeight = 'bold';
    if (st.d) el.style.opacity = '0.6';
    if (st.i) el.style.fontStyle = 'italic';
    const deco = [st.u && 'underline', st.s && 'line-through'].filter(Boolean).join(' ');
    if (deco) el.style.textDecoration = deco;
    if (st.c) el.className = 'cur';
    div.append(el);
  }
  return div;
}

function renderFrame(f) {
  state.mode = f.mode; state.running = f.running; state.exit = f.exit ?? null; state.error = f.error || '';
  state.cols = f.screen.cols; state.rows = f.screen.rows; state.lastFrame = Date.now();
  const view = $('#html-view');
  const s = f.screen;
  if (s.sbv !== sbv) {
    sbv = s.sbv;
    $('#sb').replaceChildren(...(s.sb || []).map((r) => line(r, s.styles)));
  }
  $('#screen').replaceChildren(...s.lines.map((r) => line(r, s.styles)));
  if (stick) view.scrollTop = view.scrollHeight;
  if ($('#program').value !== f.mode && f.mode) $('#program').value = f.mode;
  renderStatus();
}

async function streamScreen() {
  for (let delay = 500; ; delay = Math.min(delay * 2, 10000)) {
    try {
      const r = await fetch('/api/screen', { headers: { 'X-Spike-Token': token }, cache: 'no-store' });
      if (!r.ok) throw new Error(`screen: ${r.status}`);
      state.sseUp = true; sbv = -1; delay = 500; renderStatus();
      const reader = r.body.getReader();
      const dec = new TextDecoder();
      let buf = '';
      for (;;) {
        const { value, done } = await reader.read();
        if (done) break;
        buf += dec.decode(value, { stream: true });
        let i;
        while ((i = buf.indexOf('\n\n')) >= 0) {
          const ev = buf.slice(0, i); buf = buf.slice(i + 2);
          if (ev.startsWith('data: ')) renderFrame(JSON.parse(ev.slice(6)));
        }
      }
    } catch (e) {
      state.error = String(e.message || e);
    }
    state.sseUp = false; renderStatus();
    await new Promise((res) => setTimeout(res, delay));
  }
}

// --- sizing -------------------------------------------------------------------

function cellSize() {
  const m = document.createElement('span');
  m.id = 'measure';
  m.style.fontSize = state.fontSize + 'px';
  m.textContent = 'M'.repeat(50);
  document.body.append(m);
  let w = m.getBoundingClientRect().width / 50;
  let h = state.fontSize * 1.2;
  m.remove();
  // xterm.js measures its own cell, a little wider than the span's; one PTY
  // width must fit both renderers, so the larger cell wins.
  const scr = document.querySelector('#xterm .xterm-screen');
  const r = scr ? scr.getBoundingClientRect() : null;
  if (r && r.width > 0 && term.cols > 0) {
    w = Math.max(w, r.width / term.cols);
    h = Math.max(h, r.height / term.rows);
  }
  return { w, h };
}

let resizeTimer = 0;
function applySize() {
  clearTimeout(resizeTimer);
  resizeTimer = setTimeout(async () => {
    const box = $('#views');
    const c = cellSize();
    const cols = state.colsChoice === 'fit' ? Math.max(20, Math.floor((box.clientWidth - 8) / c.w)) : Number(state.colsChoice);
    const rows = state.rowsChoice === 'fit' ? Math.max(8, Math.floor((box.clientHeight - 8) / c.h)) : Number(state.rowsChoice);
    try { await api('/api/resize', { cols, rows }); } catch (e) { state.error = e.message; renderStatus(); }
  }, 200);
}

function applyFont() {
  document.documentElement.style.setProperty('--font', state.fontSize + 'px');
  term.options.fontSize = state.fontSize;
  $('#font-size').textContent = state.fontSize;
  store.set('font', state.fontSize);
}

function markChoices() {
  for (const b of document.querySelectorAll('[data-cols]')) b.classList.toggle('on', b.dataset.cols === state.colsChoice);
  for (const b of document.querySelectorAll('[data-rows]')) b.classList.toggle('on', b.dataset.rows === state.rowsChoice);
}

function showView(v) {
  state.view = v; store.set('view', v);
  $('#xterm-view').hidden = v !== 'xterm';
  $('#html-view').hidden = v !== 'html';
  for (const b of document.querySelectorAll('[data-view]')) b.setAttribute('aria-selected', String(b.dataset.view === v));
  if (v === 'html' && stick) $("#html-view").scrollTop = $("#html-view").scrollHeight;
}

// --- wiring -------------------------------------------------------------------

async function send(body) {
  try { await api('/api/input', body); } catch (e) { state.error = e.message; renderStatus(); }
}

function wire() {
  for (const b of document.querySelectorAll('[data-view]')) b.addEventListener('click', () => showView(b.dataset.view));
  for (const b of document.querySelectorAll('[data-key]')) {
    // pointerdown + preventDefault keeps the phone's keyboard (and focus) where it was.
    b.addEventListener('pointerdown', (e) => e.preventDefault());
    b.addEventListener('click', () => send({ key: b.dataset.key }));
  }
  $('#line-form').addEventListener('submit', (e) => {
    e.preventDefault();
    const v = $('#line').value; $('#line').value = '';
    send({ line: v });
  });
  $('#type').addEventListener('click', () => {
    const v = $('#line').value; $('#line').value = '';
    if (v) send({ text: v });
  });
  $('#start').addEventListener('click', async () => {
    const name = $('#program').value;
    const p = state.programs.find((x) => x.name === name);
    if (p && p.kind === 'claude' && !confirm('Start the REAL claude on the real account? Quit it with /exit. Never /login or /logout here.')) return;
    if (p && p.kind === 'bash' && !confirm('Start a real shell in the workspace?')) return;
    const btn = $('#start');
    btn.disabled = true; // the server serialises Starts too; this just stops a double tap queuing two
    try { await api('/api/start', { mode: name }); } catch (e) { state.error = e.message; renderStatus(); }
    finally { btn.disabled = false; }
  });
  for (const b of document.querySelectorAll('[data-font]')) {
    b.addEventListener('click', () => {
      state.fontSize = Math.min(28, Math.max(6, state.fontSize + Number(b.dataset.font)));
      applyFont(); applySize();
    });
  }
  for (const b of document.querySelectorAll('[data-cols]')) {
    b.addEventListener('click', () => { state.colsChoice = b.dataset.cols; store.set('cols', state.colsChoice); markChoices(); applySize(); });
  }
  for (const b of document.querySelectorAll('[data-rows]')) {
    b.addEventListener('click', () => { state.rowsChoice = b.dataset.rows; store.set('rows', state.rowsChoice); markChoices(); applySize(); });
  }
  for (const b of document.querySelectorAll('[data-gl]')) {
    b.addEventListener('click', () => { state.renderer = b.dataset.gl; store.set('renderer', state.renderer); applyRenderer(); });
  }
  const wrap = $('#wrap');
  wrap.checked = store.get('wrap', '0') === '1';
  $('#html-view').classList.toggle('wrap', wrap.checked);
  wrap.addEventListener('change', () => { $('#html-view').classList.toggle('wrap', wrap.checked); store.set('wrap', wrap.checked ? '1' : '0'); });
  window.addEventListener('resize', applySize);
}

async function main() {
  wire();
  showView(state.view);
  applyFont();
  markChoices();
  applyRenderer();
  if (!token) {
    // The fragment can be lost on the way through the preview handshake, and
    // typing a URL on a phone is worse than typing twelve characters.
    const f = $('#token-form');
    f.hidden = false;
    f.addEventListener('submit', (e) => {
      e.preventDefault();
      location.hash = 't=' + encodeURIComponent($('#token-in').value.trim().toLowerCase());
      location.reload();
    });
    state.error = 'no token yet';
    renderStatus();
    return;
  }
  try {
    const info = await api('/api/info');
    state.programs = info.programs;
    state.cspMode = info.csp;
    const sel = $('#program');
    for (const p of info.programs) {
      const o = document.createElement('option');
      o.value = p.name; o.textContent = p.label; o.title = p.note || '';
      sel.append(o);
    }
  } catch (e) {
    state.error = e.message; renderStatus(); return;
  }
  connectWS();
  streamScreen();
  applySize();
}

// Editing only the fragment in the address bar is a same-document
// navigation: no reload, so the page would stay at "no token". Reload when
// the token in it changes.
window.addEventListener('hashchange', () => {
  if ((new URLSearchParams(location.hash.slice(1)).get('t') || '') !== token) location.reload();
});

main();
