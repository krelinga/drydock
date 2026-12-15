// The Claude identity store (frontend §4.1, §6.6): a read model over the
// stream store's one identity field, the fetch that feeds it, and "check now".
//
// It writes no entity itself. GET /api/auth/claude is handed to the reducer
// as a snapshot tagged with the stream position it was asked at; the verdict
// after that arrives as auth.identity, a failed check as
// auth.identity_check_failed, and a check someone asked for that found
// nothing to announce as auth.identity_checked. POST /api/auth/claude/check
// answers 202 and its body is discarded (§2.1): the check's outcome is the
// event, and every request is answered by one of the three.
//
// Signing in is the web terminal's (stores/terminals.ts).

import { defineStore } from 'pinia'
import * as api from '../api/client'
import type { ClaudeIdentityBody } from '../core/types'
import { loginEnding } from '../core/lib/identity'
import type { ClaudeIdentity } from '../core/reducer'
import { useStreamStore } from './stream'
import { settlesCheck } from '../core/settle'

// Shared with the extension (vscode-extension §5.2); re-exported.
export { CHECK_SETTLERS, settlesCheck } from '../core/settle'

export const CHECK_KEY = 'claude:check'
let inFlight: Promise<void> | null = null
let again = false

export const useIdentityStore = defineStore('identity', {
  state: () => ({
    status: 'idle' as 'idle' | 'loading' | 'ready' | 'error',
    error: null as api.ApiError | null,
    /** The expiring banner put away, for this countdown only: the login_expires_at it was put away at. */
    dismissedFor: null as string | null,
    /**
     * The per-workspace mode (per-workspace-claude design): the server has
     * no fleet-wide login and answers GET /api/auth/claude `409
     * claude_per_workspace`. Configuration, not entity state: each
     * workspace's sign-in is on its card, and there is no banner for one.
     */
    perWorkspace: false,
  }),
  getters: {
    identity(): ClaudeIdentity | null {
      return useStreamStore().entities.identity
    },
  },
  actions: {
    /** GET /api/auth/claude into the reducer; joined like the other loads. */
    load(): Promise<void> {
      if (inFlight !== null) {
        again = true
        return inFlight
      }
      inFlight = (async () => {
        try {
          do {
            again = false
            await this.fetchOnce()
          } while (again)
        } finally {
          inFlight = null
        }
      })()
      return inFlight
    },

    /** @internal */
    async fetchOnce(): Promise<void> {
      const stream = useStreamStore()
      const { at, tick } = stream.snapshotTag()
      if (this.status !== 'ready') this.status = 'loading'
      try {
        const view = await api.get<ClaudeIdentityBody>('/api/auth/claude')
        stream.snapshot({ type: 'identity', at, view }, tick)
        this.status = 'ready'
        this.error = null
      } catch (e) {
        const err = e instanceof api.ApiError ? e : new api.ApiError(0, 'network')
        if (err.status === 401) return
        if (err.code === 'claude_per_workspace') {
          this.perWorkspace = true
          this.status = 'ready'
          this.error = null
          return
        }
        this.error = err
        if (this.status !== 'ready') this.status = 'error'
      }
    },

    /**
     * POST /api/auth/claude/check. In flight until one of the check's events
     * lands newer than the request (`settlesCheck`), or the request is
     * refused. The server answers every request — one made during a check
     * with the check after it — and an unchanged verdict with auth.identity_checked
     * (design §7.3), which a check nobody asked for never writes.
     */
    async check(): Promise<void> {
      const stream = useStreamStore()
      if (CHECK_KEY in stream.inFlight) return
      const from = stream.lastEventId
      stream.begin(CHECK_KEY, (ev) => ev.id > from && settlesCheck(ev))
      try {
        await api.send('POST', '/api/auth/claude/check')
      } catch (e) {
        stream.end(CHECK_KEY)
        throw e
      }
    },

    dismiss(): void {
      this.dismissedFor = loginEnding(this.identity) ?? ''
    },
  },
})
