// What the extension says about a failed request: core's sentence for the
// code (core/messages.ts), except for a request that got no response at all
// (`network`), which also names why, so a failure is diagnosable from the
// notification alone — Show Log may be cleared before anyone reads it.
//
// The cause is read only from causeOf's text (client.ts): an error's name
// and machine codes. What is shown is a fixed phrase for a known one, or an
// unknown code itself only when it matches causeOf's code pattern, so nothing
// else — a URL, a token, a server's prose — can reach the sentence.

import { ApiError } from '../../web/src/core/errors'
import { describeError } from '../../web/src/core/messages'

export const UNREACHABLE = 'Could not reach Drydock'
export const SEE_LOG = 'Show Log has the details.'
/** macOS refuses a LAN address to an app the operator has not allowed, as a route error. */
export const LOCAL_NETWORK_HINT =
  'On a Mac, check System Settings → Privacy & Security → Local Network, and allow Visual Studio Code.'

const CODE = /^[A-Z0-9_]{1,60}$/
const ROUTE_CODES = new Set(['EHOSTUNREACH', 'ENETUNREACH', 'EHOSTDOWN'])

const WORDS: Record<string, string> = {
  EHOSTUNREACH: 'no route to host',
  ENETUNREACH: 'the network is unreachable',
  EHOSTDOWN: 'the host is down',
  ECONNREFUSED: 'connection refused',
  ECONNRESET: 'the connection was reset',
  ENOTFOUND: 'name not found',
  EAI_AGAIN: 'name not found',
  ETIMEDOUT: 'timed out',
  TimeoutError: 'timed out',
  UND_ERR_CONNECT_TIMEOUT: 'timed out',
}

const UNTRUSTED = "the server's certificate isn't trusted"
function untrusted(code: string): boolean {
  return code.startsWith('CERT_') || code.startsWith('UNABLE_TO_VERIFY_') || code === 'ERR_TLS_CERT_ALTNAME_INVALID'
    || code === 'DEPTH_ZERO_SELF_SIGNED_CERT' || code === 'SELF_SIGNED_CERT_IN_CHAIN'
}

/**
 * The parts of causeOf's `no response: <name> <code>…`, or none. Only a
 * part in WORDS or matching CODE is ever shown (networkCause).
 */
function causeParts(e: ApiError): string[] {
  const m = /^no response: (.*)$/.exec(e.message)
  return m === null ? [] : (m[1] ?? '').split(' ')
}

/** Why no response came, in plain words, and whether it is a route error; null when nothing says. */
export function networkCause(e: ApiError): { words: string; route: boolean } | null {
  const parts = causeParts(e)
  for (const p of parts) {
    const w = WORDS[p]
    if (w !== undefined) return { words: w, route: ROUTE_CODES.has(p) }
  }
  for (const p of parts) if (untrusted(p)) return { words: UNTRUSTED, route: false }
  // An unknown machine code is shown as itself: it is what someone will search for.
  for (const p of parts) if (CODE.test(p) && /[A-Z]/.test(p)) return { words: p, route: false }
  return null
}

/**
 * The sentence for a failed request. `platform` is Node's process.platform,
 * which the adapter passes (the pure layer has no process).
 */
export function describeFailure(e: unknown, platform: string | undefined): string {
  if (!(e instanceof ApiError) || e.code !== 'network') return describeError(e)
  const cause = networkCause(e)
  const head = cause === null ? `${UNREACHABLE}.` : `${UNREACHABLE}: ${cause.words}.`
  const hint = cause?.route === true && platform === 'darwin' ? ` ${LOCAL_NETWORK_HINT}` : ''
  return `${head} Check the connection and try again.${hint} ${SEE_LOG}`
}
