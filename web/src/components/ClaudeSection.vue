<script setup lang="ts">
// A workspace's own Claude Code, in the per-workspace mode
// (per-workspace-claude design, *What the operator does*): its sign-in and its
// one conversation, from core/lib/claudeCard.ts, and the presses that can
// work now — Sign in, New, View, Restart and End session, and Check now.
//
// Every line is the reducer's; every press is §4.2's: Sign in and View open a
// terminal and go to it (the open's id is the one response read: the
// terminal's id is no entity state); New, End and Restart are jobs, settled by their
// workspace.job; Check now by its workspace.claude or workspace.claude_checked.
// Compact (the running card) shows the line and the first press; the detail
// view shows everything, the laptop's attach command included.
//
// Only one device may hold a workspace's terminal of a kind. When the open is
// refused because another device holds it, the refusal offers the press that
// works from here: End it there (any device may End one), then open it here,
// once its terminal.ended has settled the End. Ending a sign-in's terminal
// stops the sign-in in progress (internal/wsclaude kills its tmux session);
// ending a session's view only detaches, and the conversation runs on.
import { computed, onBeforeUnmount, onMounted, ref, watch } from 'vue'
import { useRouter } from 'vue-router'
import ActionButton from './ActionButton.vue'
import { describeError } from '../core/messages'
import { ATTACH_COMMAND, claudeCard, type ClaudeButton } from '../core/lib/claudeCard'
import { relativeTime } from '../core/lib/time'
import type { Workspace } from '../core/reducer'
import { useSessionStore } from '../stores/session'
import { useStreamStore } from '../stores/stream'
import { endTerminalKey, isTerminalEvent, useTerminalsStore } from '../stores/terminals'
import { claudeCheckKey, claudeSessionKey, useWorkspacesStore } from '../stores/workspaces'

const props = defineProps<{ workspace: Workspace; compact?: boolean }>()
const stream = useStreamStore()
const session = useSessionStore()
const terminals = useTerminalsStore()
const workspaces = useWorkspacesStore()
const router = useRouter()

const card = computed(() => claudeCard(props.workspace, stream.entities))
const shown = computed<ClaudeButton[]>(() => (props.compact ? card.value.buttons.slice(0, 1) : card.value.buttons))
const id = () => props.workspace.id

// Local, and legitimately so (§4.2): this device's open request, and its refusal.
const opening = ref(false)
const refusal = ref<string | null>(null)
// This device's open refused because another device holds that terminal:
// which kind it asked for. What is shown is the terminals list's, read live,
// so an end from anywhere takes the refusal down.
const heldElsewhere = ref<'signin' | 'session' | null>(null)
const other = computed(() => {
  if (heldElsewhere.value === null) return null
  const t = terminals.forWorkspace(heldElsewhere.value, id())
  return t !== null && !t.mine ? t : null
})
// This device's End-and-open, its End accepted: the open waits for the
// End's in-flight mark to end, which only its terminal.ended does.
const takeover = ref<{ kind: 'signin' | 'session'; terminalId: string } | null>(null)
watch(
  () => takeover.value !== null && !(endTerminalKey(takeover.value.terminalId) in stream.inFlight),
  (ended) => {
    if (!ended || takeover.value === null) return
    const kind = takeover.value.kind
    takeover.value = null
    void open(kind)
  },
)

async function endAndOpen(): Promise<void> {
  const t = other.value
  if (t === null || heldElsewhere.value === null) return
  const kind = heldElsewhere.value
  await terminals.end(t.terminal_id)
  takeover.value = { kind, terminalId: t.terminal_id }
}

let unregister: (() => void) | null = null
onMounted(() => {
  void terminals.load()
  unregister = stream.addRefetcher({ refetch: () => terminals.load(), when: isTerminalEvent })
})
onBeforeUnmount(() => unregister?.())

async function open(kind: 'signin' | 'session'): Promise<void> {
  if (opening.value) return
  opening.value = true
  refusal.value = null
  heldElsewhere.value = null
  try {
    let tid = await terminals.openForWorkspace(kind, id(), 80, 24)
    if (tid === null) {
      // One is open already: this device's re-attaches; another's is
      // offered End-and-open (heldElsewhere, rendered from the list).
      const t = terminals.forWorkspace(kind, id())
      if (t !== null && t.mine) tid = t.terminal_id
      else heldElsewhere.value = kind
    }
    if (tid !== null) await router.push({ name: 'terminal', params: { id: tid } })
  } catch (e) {
    if (session.status === 'signed-in') refusal.value = describeError(e)
  } finally {
    opening.value = false
  }
}
</script>

<template>
  <div class="claude" :class="{ compact }" data-test="claude-section">
    <p class="line" :class="card.tone" data-test="claude-line">{{ card.line }}</p>
    <p v-if="card.note" class="detail" data-test="claude-note">{{ card.note }}</p>
    <p v-if="card.restartForSecrets" class="msg warn" data-test="claude-secrets">
      <span class="glyph" aria-hidden="true">!</span>
      <span>Restart to apply secret changes: the session started before a secret it may use changed.</span>
    </p>
    <p v-if="!compact && card.version" class="detail" data-test="claude-version">{{ card.version }}</p>
    <p v-if="!compact && card.checkedAt && workspace.state !== 'running'" class="detail" data-test="claude-checked">
      Sign-in last checked {{ relativeTime(card.checkedAt) }}.
    </p>
    <div v-if="shown.length > 0" class="row">
      <template v-for="(b, i) in shown" :key="b">
        <button
          v-if="b === 'signin'" type="button" class="btn" :class="{ primary: i === 0 }" :disabled="opening"
          data-test="claude-signin" @click="open('signin')"
        >Sign in</button>
        <button
          v-else-if="b === 'view_session'" type="button" class="btn" :class="{ primary: i === 0 }" :disabled="opening"
          data-test="claude-view" @click="open('session')"
        >View session</button>
        <ActionButton
          v-else-if="b === 'new_session'" label="New session" :primary="i === 0"
          :flight-key="claudeSessionKey(workspace.id)" :run="() => workspaces.newClaudeSession(id())" data-test="claude-new"
        />
        <ActionButton
          v-else-if="b === 'restart_session'" label="Restart session" :primary="i === 0 || card.restartForSecrets"
          :flight-key="claudeSessionKey(workspace.id)" :run="() => workspaces.restartClaudeSession(id())" data-test="claude-restart"
        />
        <ActionButton
          v-else-if="b === 'end_session'" label="End session" danger
          :flight-key="claudeSessionKey(workspace.id)" :run="() => workspaces.endClaudeSession(id())" data-test="claude-end"
        />
        <ActionButton
          v-else-if="b === 'check_signin'" label="Check now" :primary="i === 0"
          :flight-key="claudeCheckKey(workspace.id)" :run="() => workspaces.checkClaude(id())" data-test="claude-check"
        />
      </template>
    </div>
    <p v-if="refusal" class="msg bad" role="alert" data-test="claude-refusal">{{ refusal }}</p>
    <div v-if="other" class="elsewhere" data-test="claude-elsewhere">
      <p class="msg warn" role="status" data-test="claude-elsewhere-line">
        <span class="glyph" aria-hidden="true">!</span>
        <span v-if="other.kind === 'signin'">Sign in is open on another device, and only that device can see it. Ending it stops that sign-in, and whatever was done in it so far is lost.</span>
        <span v-else>View session is open on another device, and only that device can see it. Ending it there closes only that view: the session keeps running.</span>
      </p>
      <ActionButton
        :label="other.kind === 'signin' ? 'End it and sign in here' : 'End it and view here'" primary
        :flight-key="endTerminalKey(other.terminal_id)" :run="endAndOpen" data-test="claude-takeover"
      />
    </div>
    <p v-if="!compact && card.buttons.includes('view_session')" class="detail" data-test="claude-attach">
      From a VS Code terminal attached to this workspace: <code>{{ ATTACH_COMMAND }}</code>
    </p>
  </div>
</template>

<style scoped>
.claude { display: flex; flex-direction: column; gap: 6px; min-width: 0; }
.line { margin: 0; font-size: 12.5px; color: var(--ink-2); }
.line.ok { color: var(--ok); }
.line.bad { color: var(--bad); }
.line.busy { color: var(--warn); }
.line.idle { color: var(--ink-3); }
.detail { margin: 0; font-size: 12.5px; color: var(--ink-3); }
.row { display: flex; flex-wrap: wrap; gap: 8px; }
.elsewhere { display: flex; flex-direction: column; gap: 6px; align-items: flex-start; }
code { font-family: var(--mono); font-size: 12px; overflow-wrap: anywhere; }
</style>
