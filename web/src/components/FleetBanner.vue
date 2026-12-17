<script setup lang="ts">
// The fleet-wide banner slot. One fault with one cause gets one message
// here, above every card, rather than one on each.
//
// One fault reaches it: stored secrets that cannot be delivered. When the
// broker finds a stored secret it cannot deliver it fails *every*
// workspace's fetch rather than hand out half an environment (design
// §10.3), so every workspace's commands stop at once and none of them is at
// fault.
//
// It is entity state like any other (frontend §4.5): a GET carries it, so a
// reload shows a standing fault, and an event clears it. This component
// loads it for that reason — on every screen, since the banner is on every
// screen — and refetches it when the stream reopens. It renders only what
// the reducer holds.
import { computed, watch } from 'vue'
import { RouterLink } from 'vue-router'
import { useStreamRefetch } from '../lib/refetch'
import { relativeTime } from '../core/lib/time'
import { useSecretsStore } from '../stores/secrets'
import { useSessionStore } from '../stores/session'
import { useStreamStore } from '../stores/stream'

interface Banner {
  key: string
  tone: 'warn' | 'bad'
  title: string
  body: string
  /** One line per secret at fault: its name and what repairs it. */
  items: Array<{ name: string; fix: string }>
  link?: { to: string; label: string; button: boolean }
}

const stream = useStreamStore()
const secrets = useSecretsStore()
const session = useSessionStore()
watch(() => session.status, (s) => {
  if (s === 'signed-in') {
    void secrets.load()
  }
}, { immediate: true })
useStreamRefetch({ refetch: () => secrets.load() })

/** What repairs each reason (internal/secrets ReasonDoesNotOpen, ReasonBreaksRules). */
function fixFor(reason: string): string {
  switch (reason) {
    case 'does_not_open':
      return "Drydock's secrets key cannot open it. Store its value again."
    case 'breaks_write_rules':
      return 'It breaks the rules every write is held to, so it was stored around them. Delete it.'
  }
  return 'It cannot be delivered.'
}

const banners = computed<Banner[]>(() => {
  const out: Banner[] = []
  const fault = stream.entities.secretFault
  if (fault !== null) {
    const since = fault.since !== null ? ` Since ${relativeTime(fault.since)}.` : ''
    out.push({
      key: 'secrets', tone: 'bad',
      title: 'Stored secrets cannot be delivered.',
      body: `Every workspace's commands fail until this is fixed.${since}`,
      items: fault.secrets.map((s) => ({ name: s.name, fix: fixFor(s.reason) })),
      link: { to: '/secrets', label: 'Secrets', button: false },
    })
  }
  return out
})
</script>

<template>
  <div v-if="banners.length > 0" class="fleet">
    <div
      v-for="b in banners" :key="b.key" class="msg" :class="b.tone" :role="b.tone === 'bad' ? 'alert' : 'status'"
      data-test="fleet-banner" :data-banner="b.key"
    >
      <span class="glyph" aria-hidden="true">!</span>
      <div class="body">
        <b data-test="fleet-title">{{ b.title }}</b>
        <p>{{ b.body }}</p>
        <ul v-if="b.items.length > 0" class="items" data-test="fleet-items">
          <li v-for="i in b.items" :key="i.name" data-test="fleet-item">
            <span class="mono">{{ i.name }}</span>: {{ i.fix }}
          </li>
        </ul>
        <div v-if="b.link" class="act">
          <RouterLink v-if="b.link" :to="b.link.to" :class="{ btn: b.link.button }" data-test="fleet-action">
            {{ b.link.label }}
          </RouterLink>
        </div>
      </div>
    </div>
  </div>
</template>

<style scoped>
.fleet { display: flex; flex-direction: column; gap: 8px; }
.body { display: flex; flex-direction: column; gap: 4px; min-width: 0; }
.items { margin: 4px 0; padding-left: 18px; font-size: 13px; }
.mono { font-family: var(--mono); font-size: 12px; overflow-wrap: anywhere; }
.act { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin-top: 4px; }
</style>
