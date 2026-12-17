<script setup lang="ts">
// What a save did (frontend §6.4, design §10.3's table). This is an
// operation's result, not the secret's state: it comes from the PUT's own
// answer, is shown by the screen that asked, and is gone when that screen is.
//
// A rotation lists the running workspaces holding the old value
// (`new_commands`, the server's name for them). Each one's session took its
// secrets when it started, so it keeps the old value until it restarts; its
// card offers *Restart to apply secret changes* (`secrets_changed`), and
// nothing here restarts one: Drydock never ends a session on its own.
import { RouterLink } from 'vue-router'
import type { PutOutcome } from '../../stores/secrets'

defineProps<{ name: string; outcome: PutOutcome }>()
defineEmits<{ dismiss: [] }>()
</script>

<template>
  <div class="result" role="status" data-test="save-result">
    <template v-if="outcome.created">
      <p class="msg ok"><span class="glyph" aria-hidden="true">✓</span><span>Stored {{ name }}.</span></p>
      <p data-test="result-ungranted">It is granted to nothing yet: no workspace receives it until you grant it a repository below.</p>
    </template>

    <template v-else-if="!outcome.rotated">
      <p class="msg ok"><span class="glyph" aria-hidden="true">✓</span><span>Saved.</span></p>
      <p v-if="!outcome.valueSent" data-test="result-unchanged">
        The value was kept as it is, so this was not a rotation and no workspace is stale.
      </p>
      <p v-else data-test="result-unchanged">The value is the one already stored, so this was not a rotation and no workspace is stale.</p>
    </template>

    <template v-else>
      <p class="msg ok"><span class="glyph" aria-hidden="true">✓</span><span>Replaced the value of {{ name }}.</span></p>
      <p
        v-if="outcome.stale.new_commands.length === 0"
        data-test="result-none-running"
      >
        No running workspace holds it. Each one reads the new value when it next starts.
      </p>

      <section class="kind" aria-labelledby="stale-next-h" data-test="stale-new-commands">
        <h3 id="stale-next-h">Running with the old value</h3>
        <ul v-if="outcome.stale.new_commands.length > 0">
          <li v-for="w in outcome.stale.new_commands" :key="w.workspace_id" data-test="stale-row">
            <RouterLink :to="{ name: 'workspace', params: { id: w.workspace_id } }">{{ w.full_name }}</RouterLink>
          </li>
        </ul>
        <p v-else class="none">None.</p>
        <p class="help">
          Each one's session keeps the old value until it restarts: its card offers Restart to apply secret changes.
          Drydock never restarts one on its own.
        </p>
      </section>
    </template>

    <button type="button" class="btn ghost" data-test="dismiss" @click="$emit('dismiss')">Done</button>
  </div>
</template>

<style scoped>
.result {
  display: flex; flex-direction: column; gap: 10px; align-items: flex-start;
  background: var(--surface); border: 1px solid var(--line); border-radius: var(--r); padding: 14px;
  font-size: 14px;
}
.result > .msg { align-self: stretch; }
.kind { align-self: stretch; display: flex; flex-direction: column; gap: 4px; border-top: 1px solid var(--line-soft); padding-top: 8px; }
h3 { font-size: 13.5px; font-weight: 600; margin: 0; }
ul { margin: 0; padding-left: 18px; font-family: var(--mono); font-size: 13px; }
.none { font-size: 13px; color: var(--ink-3); }
.help { font-size: 12.5px; color: var(--ink-3); }
</style>
