<script setup lang="ts">
// A workspace's own Claude Code, in the per-workspace mode
// (per-workspace-claude design, *What the operator does*): its sign-in and its
// one conversation, from core/lib/claudeCard.ts, and the presses that can
// work now — Sign in, New, View, Restart and End session, and Check now.
//
// Every line is the reducer's; every press is §4.2's: Sign in and View open a
// terminal and go to it (the open's id is the one response read, as the
// fleet sign-in's is); New, End and Restart are jobs, settled by their
// workspace.job; Check now by its workspace.claude or workspace.claude_checked.
// Compact (the running card) shows the line and the first press; the detail
// view shows everything, the laptop's attach command included.
import { computed, onBeforeUnmount, onMounted, ref } from 'vue'
import { useRouter } from 'vue-router'
import ActionButton from './ActionButton.vue'
import { describeError } from '../core/messages'
import { ATTACH_COMMAND, claudeCard, type ClaudeButton } from '../core/lib/claudeCard'
import { relativeTime } from '../core/lib/time'
import type { Workspace } from '../core/reducer'
import { useSessionStore } from '../stores/session'
import { useStreamStore } from '../stores/stream'
import { isTerminalEvent, useTerminalsStore } from '../stores/terminals'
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
  try {
    let tid = await terminals.openForWorkspace(kind, id(), 80, 24)
    if (tid === null) {
      // One is open already: this device's re-attaches, another's says so.
      const t = terminals.forWorkspace(kind, id())
      if (t !== null && t.mine) tid = t.terminal_id
      else refusal.value = 'That terminal is open on another device. End it there, or from Settings, to open it here.'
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
code { font-family: var(--mono); font-size: 12px; overflow-wrap: anywhere; }
</style>
