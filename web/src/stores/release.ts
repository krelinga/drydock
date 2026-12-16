// The release store (frontend §4.3a): which release this page's code is, and
// which one the server now runs — the update notice's two facts.
//
// The page's own release is what the server wrote into index.html's version
// slot when it served this page (internal/web, VersionSlot): the binary that
// served the HTML is the one whose code the page runs, however late it asks.
// The server's is GET /api/meta's `version`, read on every stream `open`
// (stream.ts) — the first, so a page learns it on load, and each one after a
// drop, which an upgrade always is: Drydock restarts, and the stream comes
// back from the new binary. Nothing here is invented: both are read from the
// server, and the notice (components/UpdateNotice.vue) is a pure function of
// them (core/lib/release.ts `updateNotice`), which says nothing unless both
// are releases — a `dev` build, or a page Vite served with an empty slot (the
// mock, `npm run dev`), is never nagged.
//
// It never reloads: the notice offers Reload, so nothing in flight — a
// sign-in terminal, a half-typed secret — is lost without the operator's say.

import { defineStore } from 'pinia'
import * as api from '../api/client'
import type { MetaView } from '../core/types'
import { updateNotice } from '../core/lib/release'

/** The `<meta name="drydock-version">` the server filled, or null with none. */
export function pageRelease(doc: Document = document): string | null {
  return doc.querySelector<HTMLMetaElement>('meta[name="drydock-version"]')?.content ?? null
}

// Bumped by each check, so an answer that lands after a later check began
// cannot write over it (two opens in quick succession).
let seq = 0

export const useReleaseStore = defineStore('release', {
  state: () => ({
    /** This page's release, read once from the HTML it was served in. */
    own: pageRelease(),
    /** GET /api/meta's `version` at the latest stream open; null until one answered. */
    server: null as string | null,
  }),
  getters: {
    notice: (s): string | null => updateNotice(s.own, s.server),
  },
  actions: {
    /**
     * Asks the server its release. A failure leaves what was known: a 401
     * has gone down the client's one 401 path already, and anything else is
     * asked again at the next open.
     */
    async check(): Promise<void> {
      const mine = ++seq
      let meta: MetaView
      try {
        meta = await api.get<MetaView>('/api/meta')
      } catch {
        return
      }
      if (mine !== seq || typeof meta?.version !== 'string') return
      this.server = meta.version
    },
  },
})
