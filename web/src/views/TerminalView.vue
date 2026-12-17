<script setup lang="ts">
// /terminal/:id — the web terminal (per-workspace-claude design, *Stage 1, as
// decided*; Spike 11's server renderer and input). The screen is rendered
// on the server (internal/terminal's Screen) and arrives as frames of styled
// runs on GET /api/terminals/:id/screen; this page draws them and does no
// terminal logic. Input is a line box (Send ⏎: the text, then Enter; Type:
// the text alone) and a key row, each a POST. Type in portrait: in landscape
// a phone's keyboard covers the screen (Spike 11).
//
// A frame is the terminal's own transient stream, never an entity: nothing
// here reaches the reducer, storage or the URL. What is typed is taken out of
// the field, the field cleared, and the text sent in a request body.
//
// The stream ends with a last frame carrying the ended terminal. A stream
// that ends without one — a phone that slept, a network change — is opened
// again: the terminal outlived it (S2), and this is the re-attach.
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRoute } from 'vue-router'
import ActionButton from '../components/ActionButton.vue'
import * as api from '../api/client'
import { describeError } from '../core/messages'
import type { TerminalFrame, TerminalRun, TerminalView } from '../core/types'
import { fit, KEY_ROW, runStyle, safeHref, SseReader } from '../lib/terminal'
import { useSessionStore } from '../stores/session'
import { useStreamStore } from '../stores/stream'
import { endTerminalKey, isTerminalEvent, useTerminalsStore } from '../stores/terminals'
import { useWorkspacesStore } from '../stores/workspaces'

const route = useRoute()
const stream = useStreamStore()
const session = useSessionStore()
const terminals = useTerminalsStore()
const workspaces = useWorkspacesStore()
const id = computed(() => String(route.params.id ?? ''))

// The latest frame and the scrollback it last sent: the server's, shown as is.
const frame = ref<TerminalFrame | null>(null)
const scrollback = ref<TerminalRun[][]>([])
// Not this device's to see: unknown, ended and gone, or another device's.
const gone = ref(false)
// It ended while the stream was down, and its end was not heard.
const endedUnseen = ref(false)
// terminal.ended for this terminal, as the event stream carried it.
const heardEnd = ref<TerminalView | null>(null)
const line = ref('')
const refusal = ref<string | null>(null)
const screenEl = ref<HTMLElement | null>(null)
const cellEl = ref<HTMLElement | null>(null)

const view = computed(() => frame.value?.terminal ?? null)
const ended = computed(() => view.value?.state === 'ended')
const running = computed(() => view.value?.state === 'running' && !endedUnseen.value)
const otherDevices = computed(() => terminals.open.find((t) => t.terminal_id === id.value && !t.mine) ?? null)

// A workspace's own terminal, in the per-workspace mode: its *Sign in* or
// its *View session*. It leads back to the workspace, not to Settings, and
// a sign-in's verdict is the workspace's own.
const workspaceId = computed(() => view.value?.workspace_id ?? otherDevices.value?.workspace_id ?? null)
const isSession = computed(() => (view.value?.kind ?? otherDevices.value?.kind) === 'session')
const title = computed(() => (isSession.value ? 'Claude Code session' : 'Sign in to Claude'))
const back = computed(() => (workspaceId.value !== null
  ? { to: { name: 'workspace', params: { id: workspaceId.value } }, label: 'Back to the workspace' }
  : { to: { name: 'settings', hash: '#claude' }, label: 'Back to Settings' }))
const wsClaude = computed(() => (workspaceId.value !== null ? stream.entities.workspaces[workspaceId.value]?.claude ?? null : null))

// After a sign-in whose Claude Code exited by itself (an `/exit`), the
// identity watch checks the volume (S6), and the verdict is the reducer's
// identity once a check after the end has answered. Any other end — a
// failed start, End, an idle close — says its own sentence and nothing
// more: a verdict there would bury the real cause.
const identity = computed(() => stream.entities.identity)
const exited = computed(() => view.value?.state === 'ended' && view.value.reason === 'exited')
const after = (at: string | null | undefined) => {
  const end = view.value?.ended_at
  return end != null && at != null && Date.parse(at) >= Date.parse(end)
}
// A check that failed is no verdict on the sign-in: its own sentence.
const checkFailed = computed(() => (workspaceId.value === null && identity.value?.checkError && after(identity.value.checkError.at)
  ? identity.value.checkError : null))
const checkedAfterEnd = computed(() => (workspaceId.value !== null
  ? after(wsClaude.value?.signinCheckedAt)
  : checkFailed.value === null && after(identity.value?.lastCheckedAt)))
// A workspace's check that will record no verdict, so "Checking…" would
// never end: the check said so (workspace.claude_checked, after the end:
// the workspace stopped, its container paused, or the record was refused;
// its message is the server's sentence, shown and never parsed), or the
// workspace is no longer running, so no check of it will answer.
const wsCheckSkipped = computed((): string | null => {
  const ws = workspaceId.value
  if (ws === null || checkedAfterEnd.value) return null
  const e = stream.entities
  const said = (e.feeds[ws] ?? []).find((ev) => ev.kind === 'workspace.claude_checked' && after(ev.at))
  if (said !== undefined) return `${said.message} Press Check now on the workspace once it is running.`
  const w = e.workspaces[ws]
  if (e.gone[ws] !== undefined) return 'The workspace was deleted, so its sign-in was not checked.'
  if (w !== undefined && w.state !== null && w.state !== 'running') {
    return 'The workspace is no longer running, so Drydock could not check the sign-in. It is checked again when the workspace starts.'
  }
  return null
})
const signedIn = computed(() => (workspaceId.value !== null
  ? wsClaude.value?.signin === 'signed_in'
  : ['ok', 'expiring', 'expired'].includes(identity.value?.state ?? '')))

let abort: AbortController | null = null
let retry: ReturnType<typeof setTimeout> | null = null
let stopped = false
// Re-attach backoff: 1 s, doubling to 15 s, reset by a frame.
const RETRY_MIN = 1000
const RETRY_MAX = 15000
let backoff = RETRY_MIN
// Shown while the stream is down and being opened again.
const reconnecting = ref(false)

async function attach(): Promise<void> {
  abort?.abort()
  const ac = new AbortController()
  abort = ac
  let resp: Response
  try {
    resp = await api.openStream(`/api/terminals/${encodeURIComponent(id.value)}/screen`, ac.signal)
  } catch (e) {
    if (ac.signal.aborted || stopped) return
    if (e instanceof api.ApiError && e.status === 404) {
      reconnecting.value = false
      if (frame.value !== null && !ended.value) {
        // It ended while the stream was down. Its own end, when this page
        // heard terminal.ended for it on the event stream, is shown as the
        // last frame would have been; else a sentence that says so.
        if (heardEnd.value !== null) {
          frame.value = { terminal: heardEnd.value, screen: null }
          scrollback.value = []
        } else {
          endedUnseen.value = true
        }
      } else if (frame.value === null) {
        gone.value = true
      }
      void terminals.load()
      return
    }
    if (session.status !== 'signed-in') return
    scheduleRetry()
    return
  }
  const reader = resp.body?.getReader()
  if (reader === undefined) return
  const dec = new TextDecoder()
  const sse = new SseReader()
  try {
    for (;;) {
      const { value, done } = await reader.read()
      if (done) break
      for (const f of sse.push(dec.decode(value, { stream: true }))) apply(f)
    }
  } catch {
    // Aborted, or the connection dropped: below.
  }
  if (!stopped && !ac.signal.aborted && !ended.value) scheduleRetry()
}

function scheduleRetry(): void {
  if (retry !== null) clearTimeout(retry)
  reconnecting.value = true
  const wait = backoff
  backoff = Math.min(backoff * 2, RETRY_MAX)
  retry = setTimeout(() => { retry = null; void attach() }, wait)
}

function apply(f: TerminalFrame): void {
  reconnecting.value = false
  backoff = RETRY_MIN
  const first = frame.value === null || frame.value.screen === null
  frame.value = f
  if (f.screen?.sb !== undefined) scrollback.value = f.screen.sb
  if (f.terminal.state === 'ended') scrollback.value = []
  if (first && f.screen !== null) void nextTick(fitNow)
}

// The size that fits, sent when it differs from the screen's.
let fitTimer: ReturnType<typeof setTimeout> | null = null
function fitNow(): void {
  const box = screenEl.value
  const cell = cellEl.value
  const s = frame.value?.screen
  if (box === null || cell === null || s == null || !running.value) return
  const r = cell.getBoundingClientRect()
  const want = fit(box.clientWidth - 8, Math.max(box.clientHeight, window.innerHeight * 0.5) - 8, r.width / 10, r.height)
  if (want.cols === s.cols && want.rows === s.rows) return
  terminals.resize(id.value, want.cols, want.rows).catch(() => {})
}
function onResize(): void {
  if (fitTimer !== null) clearTimeout(fitTimer)
  fitTimer = setTimeout(fitNow, 200)
}

let unregister: (() => void) | null = null
onMounted(() => {
  void attach()
  window.addEventListener('resize', onResize)
  unregister = stream.addRefetcher({
    refetch: () => terminals.load(),
    // `when` is the stream store's question "is this refetch owed?", asked of
    // every event; it is used here also to keep one thing off the event
    // stream — a side effect a predicate does not usually have, deliberately
    // and alone: the terminal.ended for this terminal, for the one case the
    // screen stream cannot tell, that it ended while the stream was down (no
    // last frame reached the page). The answer it returns is unchanged.
    when: (ev) => {
      if (ev.kind === 'terminal.ended') {
        const t = (ev.data ?? {}).terminal as TerminalView | undefined
        if (t !== undefined && t !== null && t.terminal_id === id.value) heardEnd.value = t
      }
      return isTerminalEvent(ev)
    },
  })
})
onBeforeUnmount(() => {
  stopped = true
  abort?.abort()
  if (retry !== null) clearTimeout(retry)
  if (fitTimer !== null) clearTimeout(fitTimer)
  window.removeEventListener('resize', onResize)
  unregister?.()
  line.value = ''
})
// A workspace's terminal reads that workspace's state, sign-in and feed:
// loaded here, so a page opened by its URL or reloaded has them too.
watch(workspaceId, (ws) => {
  if (ws !== null) void workspaces.loadOne(ws)
}, { immediate: true })
watch(id, () => {
  frame.value = null
  scrollback.value = []
  gone.value = false
  endedUnseen.value = false
  heardEnd.value = null
  // A new terminal starts with no retry owed and no backoff.
  if (retry !== null) clearTimeout(retry)
  retry = null
  backoff = RETRY_MIN
  reconnecting.value = false
  void attach()
})

async function send(kind: 'line' | 'text'): Promise<void> {
  const text = line.value
  if (kind === 'text' && text === '') return
  line.value = ''
  refusal.value = null
  try {
    await terminals.input(id.value, kind === 'line' ? { line: text } : { text })
  } catch (e) {
    if (session.status === 'signed-in') refusal.value = describeError(e)
  }
}

// The one-press /exit. Only a Sign in terminal offers it: on the per-workspace
// View session terminal (kind 'session', or any kind but 'signin': it fails
// closed) /exit would end the workspace's own
// Claude Code session, and that page already has End session. The mark is only
// "a request is in flight".
const exiting = ref(false)
async function sendExit(): Promise<void> {
  if (exiting.value) return
  exiting.value = true
  refusal.value = null
  try {
    await terminals.input(id.value, { line: '/exit' })
  } catch (e) {
    if (session.status === 'signed-in') refusal.value = describeError(e)
  } finally {
    exiting.value = false
  }
}

async function key(name: string): Promise<void> {
  refusal.value = null
  try {
    await terminals.input(id.value, { key: name })
  } catch (e) {
    if (session.status === 'signed-in') refusal.value = describeError(e)
  }
}

async function end(): Promise<void> {
  await terminals.end(id.value)
}

function styleOf(i: number) {
  return runStyle(frame.value?.screen?.styles[i])
}
function hrefOf(i: number): string | null {
  return safeHref(frame.value?.screen?.styles[i]?.h)
}
function isCursor(i: number): boolean {
  return frame.value?.screen?.styles[i]?.c === true
}
</script>

<template>
  <main class="page" data-test="terminal" :data-state="view?.state ?? (gone ? 'gone' : 'loading')">
    <h1 class="title">{{ title }}</h1>

    <template v-if="gone">
      <div class="msg warn" role="status" data-test="terminal-gone">
        <span class="glyph" aria-hidden="true">!</span>
        <span v-if="otherDevices">This terminal is open on another device, and only that device can see it.
          {{ isSession ? 'Ending it closes only that view: the session keeps running.' : 'Ending it stops the sign-in in progress there, and whatever was done in it so far is lost.' }}</span>
        <span v-else>This terminal is not open on this device: it has ended.</span>
      </div>
      <ActionButton v-if="otherDevices" label="End it" :flight-key="endTerminalKey(id)" :run="end" />
      <RouterLink :to="back.to" class="btn" data-test="terminal-back">{{ back.label }}</RouterLink>
    </template>

    <template v-else>
      <p v-if="view?.state === 'starting' || frame === null" class="state" role="status" data-test="terminal-starting">
        <span class="spinner" aria-hidden="true" />
        Starting Claude Code… The first time, Drydock builds the image it runs in, which can take a few minutes.
      </p>
      <p v-else-if="running && isSession" class="note" data-test="session-note">
        This is the workspace's Claude Code conversation, running in tmux. Leaving this page leaves it running;
        End session on the workspace ends it. Type in portrait: in landscape the keyboard covers the screen.
      </p>
      <p v-else-if="running" class="note">
        Choose a text style, choose your <b>Claude account</b> to sign in with (not an Anthropic Console
        API key), and answer anything else Claude Code asks, such as whether to trust its folder. Then
        type <span class="mono">/exit</span>, or press <b>/exit</b>. Type in portrait: in landscape the keyboard covers the screen.
      </p>
      <p v-if="reconnecting && !ended" class="state" role="status" data-test="terminal-reconnecting">
        <span class="spinner" aria-hidden="true" /> Reconnecting… The terminal is still running.
      </p>

      <div ref="screenEl" class="screen" role="log" aria-live="off" aria-label="Terminal" data-test="terminal-screen">
        <span ref="cellEl" class="cell-probe" aria-hidden="true">MMMMMMMMMM</span>
        <div v-for="(row, y) in scrollback" :key="'sb' + y" class="row sb">
          <template v-for="(r, x) in row" :key="x">
            <a v-if="hrefOf(r[1])" :href="hrefOf(r[1])!" target="_blank" rel="noopener noreferrer" :style="styleOf(r[1])">{{ r[0] }}</a>
            <span v-else :style="styleOf(r[1])">{{ r[0] }}</span>
          </template>
        </div>
        <div v-for="(row, y) in frame?.screen?.lines ?? []" :key="y" class="row" data-test="terminal-row">
          <template v-for="(r, x) in row" :key="x">
            <a v-if="hrefOf(r[1])" :href="hrefOf(r[1])!" target="_blank" rel="noopener noreferrer" :style="styleOf(r[1])" data-test="terminal-link">{{ r[0] }}</a>
            <span v-else :class="{ cursor: isCursor(r[1]) }" :style="styleOf(r[1])">{{ r[0] }}</span>
          </template>
        </div>
      </div>

      <template v-if="endedUnseen">
        <div class="msg warn" role="status" data-test="terminal-ended-unseen">
          <span class="glyph" aria-hidden="true">!</span>
          <span>The terminal ended while this page was disconnected, so its last screen was not seen.{{ isSession ? '' : workspaceId !== null ? ' The workspace shows whether the sign-in worked.' : ' Settings shows whether the sign-in worked.' }}</span>
        </div>
        <RouterLink :to="back.to" class="btn" data-test="terminal-back">{{ back.label }}</RouterLink>
      </template>

      <template v-else-if="ended && view">
        <div class="msg" role="status" data-test="terminal-ended">
          <span>{{ view.message }}</span>
        </div>
        <template v-if="view.kind === 'signin' && exited">
          <div v-if="checkFailed" class="msg warn" role="status" data-test="signin-check-failed">
            <span class="glyph" aria-hidden="true">!</span>
            <span>Drydock could not check the sign-in: {{ checkFailed.message }} Press Check now in Settings.</span>
          </div>
          <div v-else-if="wsCheckSkipped" class="msg warn" role="status" data-test="signin-check-skipped">
            <span class="glyph" aria-hidden="true">!</span>
            <span>{{ wsCheckSkipped }}</span>
          </div>
          <p v-else-if="!checkedAfterEnd" class="state" role="status" data-test="signin-checking">
            <span class="spinner" aria-hidden="true" /> Checking the sign-in…
          </p>
          <p v-else-if="signedIn" class="msg ok" role="status" data-test="signin-ok">
            <span class="glyph" aria-hidden="true">✓</span><span>{{ workspaceId !== null ? 'Signed in. Drydock starts this workspace’s session by itself, unless one is already running; its page shows it.' : 'Signed in. Every workspace uses this login.' }}</span>
          </p>
          <p v-else class="msg warn" role="status" data-test="signin-not-claude">
            <span class="glyph" aria-hidden="true">!</span>
            <span>The sign-in ended without a Claude account login. Sign in again and choose your Claude subscription: Remote Control cannot use an Anthropic Console API key.</span>
          </p>
        </template>
        <RouterLink :to="back.to" class="btn" data-test="terminal-back">{{ back.label }}</RouterLink>
      </template>

      <template v-else-if="running">
        <div class="keys" role="group" aria-label="Keys">
          <button
            v-for="k in KEY_ROW" :key="k.key" type="button" class="btn key" :aria-label="k.aria"
            :data-test="'key-' + k.key" @click="key(k.key)"
          >{{ k.label }}</button>
          <button
            v-if="view?.kind === 'signin'" type="button" class="btn key" data-test="key-exit" aria-label="Send /exit and Enter"
            :disabled="exiting" @click="sendExit"
          >/exit</button>
        </div>
        <!-- No <form>: nothing here may be offered to autofill or a password
             manager, and Enter is Send's. -->
        <div class="line">
          <input
            v-model="line" data-test="terminal-line" type="text" enterkeyhint="send" aria-label="Line to send"
            autocomplete="off" autocapitalize="off" autocorrect="off" spellcheck="false" placeholder="Type a line"
            @keydown.enter.prevent="send('line')"
          >
          <button type="button" class="btn primary" data-test="terminal-send" @click="send('line')">Send ⏎</button>
          <button type="button" class="btn" data-test="terminal-type" @click="send('text')">Type</button>
        </div>
        <div v-if="refusal" class="msg bad" role="alert" data-test="terminal-refused">
          <span class="glyph" aria-hidden="true">×</span><span>{{ refusal }}</span>
        </div>
        <ActionButton label="End" :flight-key="endTerminalKey(id)" :run="end" danger />
      </template>
    </template>
  </main>
</template>

<style scoped>
.page { display: flex; flex-direction: column; gap: 10px; padding: 12px 16px; max-width: 100%; }
.title { font-size: 18px; }
.note { font-size: 12.5px; color: var(--ink-3); }
.mono { font-family: var(--mono); }
.state { display: flex; gap: 8px; align-items: center; font-size: 13px; }
.screen {
  position: relative; overflow-x: auto; overflow-y: auto; min-height: 40vh; max-height: 70vh;
  background: #1e1e1e; color: #d4d4d4; border-radius: var(--r); padding: 4px;
  font-family: var(--mono); font-size: 12px; line-height: 1.3;
  /* Claude Code's symbols as text in the run's colour, never a colour emoji
     (the server adds VS15 too: internal/terminal's textDefault). */
  font-variant-emoji: text;
}
.row { white-space: pre; min-height: 1.3em; }
.row.sb { opacity: 0.85; }
.row a { color: inherit; text-decoration: underline; }
.cursor { outline: 1px solid #d4d4d4; }
.cell-probe { position: absolute; visibility: hidden; white-space: pre; pointer-events: none; }
.keys { display: flex; flex-wrap: wrap; gap: 6px; }
.key { min-width: 40px; font-family: var(--mono); }
.line { display: flex; gap: 6px; align-self: stretch; }
.line input {
  flex: 1; min-width: 0; font-family: var(--mono); font-size: 16px; padding: 8px 10px;
  border: 1px solid var(--line); border-radius: var(--r); background: var(--surface); color: var(--ink);
}
.spinner {
  width: 12px; height: 12px; border-radius: 50%; flex: none;
  border: 2px solid var(--line); border-top-color: var(--ink-2);
  animation: spin .8s linear infinite;
}
@keyframes spin { to { transform: rotate(360deg); } }
</style>
