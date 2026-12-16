<script setup lang="ts">
// Frontend §4.3a: this page runs one release and the server now runs
// another, so what the page does may no longer be what the server expects
// (an old tab once ran a sign-in the new server had replaced). Rendered from
// stores/release.ts — two facts the server said — and nothing else. It offers
// Reload and never reloads by itself: a sign-in terminal or a half-typed
// secret on this page is the operator's to give up.
import { useReleaseStore } from '../stores/release'
import { navigation } from '../lib/returnPath'

const release = useReleaseStore()
</script>

<template>
  <div v-if="release.notice" class="msg warn" role="status" data-test="update-notice">
    <span class="glyph" aria-hidden="true">!</span>
    <div class="body">
      <b>Drydock was updated — reload</b>
      <p data-test="update-notice-text">{{ release.notice }}</p>
      <div class="act">
        <button type="button" class="btn primary" data-test="update-reload" @click="navigation.reload()">Reload</button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.body { display: flex; flex-direction: column; gap: 4px; min-width: 0; overflow-wrap: anywhere; }
.body p { margin: 0; }
.act { display: flex; flex-wrap: wrap; gap: 8px; align-items: center; margin-top: 4px; }
</style>
