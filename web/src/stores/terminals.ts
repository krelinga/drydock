// The web terminal's store (per-workspace-claude design, *Stage 1, as
// decided*): which terminals are open, the open that the Sign in button
// sends, input, resize and End.
//
// The open terminals are not entities. GET /api/terminals reads the relay's
// own memory — `mine` is per device, which no event can say — so the list is
// a read, refetched when terminal.opened or terminal.ended lands (the page
// registers that with the stream store), like the build log. Nothing here
// applies a mutation's response to it.
//
// The one response read is the open's 202 `terminal_id`: an operation's
// result for the screen that asked (sendForResult), which navigates to the
// terminal it opened. A 409 in_progress is answered by refetching the list,
// which says whose the open one is.
//
// What is typed passes through `input` into a request body and nowhere else:
// no store, no storage, no URL, no in-flight key.

import { defineStore } from 'pinia'
import * as api from '../api/client'
import type { StreamEvent, TerminalList, TerminalView } from '../core/types'
import { useStreamStore } from './stream'

export const OPEN_SIGNIN_KEY = 'terminal:signin:open'
export const endTerminalKey = (id: string) => `terminal:${id}:end`
const isEndKey = (key: string) => key.startsWith('terminal:') && key.endsWith(':end')

export type OpenTerminal = TerminalView & { mine: boolean }

/** Whether ev is a terminal's opening or end, which the list follows. */
export function isTerminalEvent(ev: StreamEvent): boolean {
  return ev.kind === 'terminal.opened' || ev.kind === 'terminal.ended'
}

function eventTerminalId(ev: StreamEvent): string | null {
  const t = (ev.data ?? {}).terminal as { terminal_id?: unknown } | undefined
  return t !== undefined && t !== null && typeof t.terminal_id === 'string' ? t.terminal_id : null
}

let inFlight: Promise<void> | null = null
let again = false

export const useTerminalsStore = defineStore('terminals', {
  state: () => ({
    open: [] as OpenTerminal[],
    loaded: false,
    error: null as api.ApiError | null,
  }),
  getters: {
    signIn(): OpenTerminal | null {
      return this.open.find((t) => t.kind === 'signin' && t.workspace_id === null) ?? null
    },
    /** A workspace's own open terminal of kind, in the per-workspace mode. */
    forWorkspace(): (kind: string, workspaceId: string) => OpenTerminal | null {
      return (kind, workspaceId) => this.open.find((t) => t.kind === kind && t.workspace_id === workspaceId) ?? null
    },
  },
  actions: {
    /** GET /api/terminals; joined like the other loads. */
    load(): Promise<void> {
      if (inFlight !== null) {
        again = true
        return inFlight
      }
      inFlight = (async () => {
        try {
          do {
            again = false
            try {
              // Tagged before the GET: a list asked for after an End was
              // accepted, without that terminal, ends its mark (end()).
              const { tick } = useStreamStore().snapshotTag()
              const l = await api.get<TerminalList>('/api/terminals')
              this.open = l.terminals
              this.loaded = true
              this.error = null
              useStreamStore().readSnapshot(tick, isEndKey)
            } catch (e) {
              const err = e instanceof api.ApiError ? e : new api.ApiError(0, 'network')
              if (err.status !== 401) this.error = err
            }
          } while (again)
        } finally {
          inFlight = null
        }
      })()
      return inFlight
    },

    /**
     * POST /api/terminals for *Sign in*: the id of the terminal it opened,
     * or null when one was already open (the list, refetched, says whose).
     * In flight until the request is answered: the open is its own result.
     */
    async openSignIn(cols: number, rows: number): Promise<string | null> {
      try {
        const r = await api.sendForResult<{ terminal_id: string }>('POST', '/api/terminals', { kind: 'signin', cols, rows })
        return r.terminal_id
      } catch (e) {
        if (e instanceof api.ApiError && e.code === 'in_progress') {
          await this.load()
          return null
        }
        throw e
      }
    },

    /**
     * POST /api/terminals for a workspace's own terminal, in the
     * per-workspace mode: `signin` (*Sign in*, plain `claude` in its
     * container) or `session` (*View session*, attached to its
     * conversation). The id it opened, or null when one was already open.
     */
    async openForWorkspace(kind: 'signin' | 'session', workspaceId: string, cols: number, rows: number): Promise<string | null> {
      try {
        const r = await api.sendForResult<{ terminal_id: string }>('POST', '/api/terminals', { kind, workspace_id: workspaceId, cols, rows })
        return r.terminal_id
      } catch (e) {
        if (e instanceof api.ApiError && e.code === 'in_progress') {
          await this.load()
          return null
        }
        throw e
      }
    },

    /**
     * *End*: any device's. In flight until its terminal.ended, or until a
     * terminals list asked for after the End was accepted no longer holds it
     * — the path when that event fell in a resync's gap, or Drydock restarted
     * after accepting the End.
     */
    async end(id: string): Promise<void> {
      const stream = useStreamStore()
      const key = endTerminalKey(id)
      if (key in stream.inFlight) return
      const from = stream.lastEventId
      stream.begin(
        key,
        (ev) => ev.id > from && ev.kind === 'terminal.ended' && eventTerminalId(ev) === id,
        () => !this.open.some((t) => t.terminal_id === id),
      )
      try {
        await api.send('DELETE', `/api/terminals/${encodeURIComponent(id)}`)
        stream.accepted(key)
      } catch (e) {
        stream.end(key)
        if (e instanceof api.ApiError && e.status === 404) {
          // Already over: nothing to wait for.
          await this.load()
          return
        }
        throw e
      }
    },

    /** One line (text, then Enter), text with no Enter, or a key. */
    async input(id: string, what: { line: string } | { text: string } | { key: string }): Promise<void> {
      const base = `/api/terminals/${encodeURIComponent(id)}/input`
      if ('key' in what) {
        await api.send('POST', `${base}?key=${encodeURIComponent(what.key)}`)
      } else if ('line' in what) {
        await api.sendText(`${base}?type=line`, what.line)
      } else {
        await api.sendText(`${base}?type=text`, what.text)
      }
    },

    async resize(id: string, cols: number, rows: number): Promise<void> {
      await api.send('POST', `/api/terminals/${encodeURIComponent(id)}/resize`, { cols, rows })
    },
  },
})
