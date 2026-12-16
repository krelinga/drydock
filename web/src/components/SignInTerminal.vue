<script setup lang="ts">
// *Sign in* (per-workspace-claude design, stage 1), in Settings' Claude
// section, where the fleet banner's one Sign in to Claude leads. It opens
// the web terminal: plain interactive `claude` in the login container on the
// shared volume, which the operator reads and answers — the text style, the
// login, then `/exit`.
//
// Which sign-in terminal is open, and whose, is GET /api/terminals,
// refetched when one opens or ends: on this device it offers View (the
// re-attach the design's *View session* is in stage 1) and End; on another,
// End alone, since only the device that opened it may see or type into it.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import ActionButton from './ActionButton.vue'
import { describeError } from '../core/messages'
import { loginEnding } from '../core/lib/identity'
import { useSessionStore } from '../stores/session'
import { useStreamStore } from '../stores/stream'
import { endTerminalKey, isTerminalEvent, useTerminalsStore } from '../stores/terminals'

const stream = useStreamStore()
const session = useSessionStore()
const terminals = useTerminalsStore()
const router = useRouter()
const id = computed(() => stream.entities.identity)
const open = computed(() => terminals.signIn)
const needsSignIn = computed(() => id.value?.state === 'blanked' || id.value?.state === 'absent')
const label = computed(() => (needsSignIn.value || loginEnding(id.value) !== null ? 'Sign in to Claude' : 'Sign in again'))

// Local, and legitimately so (§4.2): this device's open request in flight,
// and its refusal.
const opening = ref(false)
const refusal = ref<string | null>(null)

let unregister: (() => void) | null = null
onMounted(() => {
  void terminals.load()
  unregister = stream.addRefetcher({ refetch: () => terminals.load(), when: isTerminalEvent })
})
onBeforeUnmount(() => unregister?.())

async function signIn(): Promise<void> {
  if (opening.value) return
  opening.value = true
  refusal.value = null
  try {
    const tid = await terminals.openSignIn(80, 24)
    if (tid !== null) await router.push({ name: 'terminal', params: { id: tid } })
  } catch (e) {
    if (session.status === 'signed-in') refusal.value = describeError(e)
  } finally {
    opening.value = false
  }
}

async function end(): Promise<void> {
  if (open.value !== null) await terminals.end(open.value.terminal_id)
}
</script>

<template>
  <div class="signin" data-test="claude-signin">
    <template v-if="open && open.mine">
      <p class="msg" role="status" data-test="signin-open-here">
        A sign-in terminal is open on this device.
      </p>
      <div class="row">
        <RouterLink :to="{ name: 'terminal', params: { id: open.terminal_id } }" class="btn primary" data-test="signin-view">
          View
        </RouterLink>
        <ActionButton label="End" :flight-key="endTerminalKey(open.terminal_id)" :run="end" />
      </div>
    </template>
    <template v-else-if="open">
      <p class="msg warn" role="status" data-test="signin-open-elsewhere">
        <span class="glyph" aria-hidden="true">!</span>
        <span>A sign-in terminal is open on another device. Only that device can see it. End it to sign in from here.</span>
      </p>
      <ActionButton label="End" :flight-key="endTerminalKey(open.terminal_id)" :run="end" />
    </template>
    <template v-else>
      <button
        type="button" class="btn" :class="{ primary: needsSignIn }" data-test="signin-open"
        :disabled="opening" :aria-busy="opening" @click="signIn"
      >
        <span v-if="opening" class="spinner" aria-hidden="true" />
        {{ label }}
      </button>
      <p class="note">
        Opens Claude Code in a terminal here. Choose a text style, sign in with your <b>Claude account</b>
        (not an Anthropic Console API key, which Remote Control cannot use), then type <span class="mono">/exit</span>, or press <b>/exit</b> on the terminal page.
        One sign-in covers every workspace: they all share this login.
      </p>
    </template>
    <div v-if="refusal" class="msg bad" role="alert" data-test="signin-refused">
      <span class="glyph" aria-hidden="true">×</span><span>{{ refusal }}</span>
    </div>
  </div>
</template>

<style scoped>
.signin { display: flex; flex-direction: column; gap: 10px; align-items: flex-start; }
.row { display: flex; gap: 8px; flex-wrap: wrap; }
.note { font-size: 12.5px; color: var(--ink-3); }
.mono { font-family: var(--mono); }
.spinner {
  width: 12px; height: 12px; border-radius: 50%; flex: none;
  border: 2px solid var(--line); border-top-color: var(--ink-2);
  animation: spin .8s linear infinite;
}
@keyframes spin { to { transform: rotate(360deg); } }
</style>
