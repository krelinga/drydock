// failure.ts: a request that got no response names why, in plain words,
// from causeOf's allowlisted name and code alone; on macOS a route error adds
// the Local Network hint. Everything else is core's sentence, unchanged.

import { describe, expect, it } from 'vitest'
import { ApiError } from '../../web/src/core/errors'
import { describeError } from '../../web/src/core/messages'
import { causeOf } from './client'
import { LOCAL_NETWORK_HINT, SEE_LOG, describeFailure } from './failure'

/** What client.ts throws when the transport rejects with `err`. */
const noResponse = (err: unknown) => new ApiError(0, 'network', null, causeOf(err))
const nodeError = (code: string, name = 'Error') => Object.assign(new Error('connect failed to https://drydock.example.com'), { name, code })
/** Node's fetch: a TypeError whose cause carries the code. */
const fetchFailed = (code: string) => Object.assign(new TypeError('fetch failed'), { cause: nodeError(code) })

describe('describeFailure', () => {
  const mapped: Array<[string, unknown, string]> = [
    ['EHOSTUNREACH', fetchFailed('EHOSTUNREACH'), 'no route to host'],
    ['ENETUNREACH', fetchFailed('ENETUNREACH'), 'the network is unreachable'],
    ['EHOSTDOWN', fetchFailed('EHOSTDOWN'), 'the host is down'],
    ['ECONNREFUSED', fetchFailed('ECONNREFUSED'), 'connection refused'],
    ['ECONNRESET', fetchFailed('ECONNRESET'), 'the connection was reset'],
    ['ENOTFOUND', fetchFailed('ENOTFOUND'), 'name not found'],
    ['EAI_AGAIN', fetchFailed('EAI_AGAIN'), 'name not found'],
    ['ETIMEDOUT', fetchFailed('ETIMEDOUT'), 'timed out'],
    ['UND_ERR_CONNECT_TIMEOUT', fetchFailed('UND_ERR_CONNECT_TIMEOUT'), 'timed out'],
    ['TimeoutError (AbortSignal.timeout)', Object.assign(new Error('The operation was aborted due to timeout'), { name: 'TimeoutError' }), 'timed out'],
    ['CERT_HAS_EXPIRED', fetchFailed('CERT_HAS_EXPIRED'), "the server's certificate isn't trusted"],
    ['UNABLE_TO_VERIFY_LEAF_SIGNATURE', fetchFailed('UNABLE_TO_VERIFY_LEAF_SIGNATURE'), "the server's certificate isn't trusted"],
    ['ERR_TLS_CERT_ALTNAME_INVALID', fetchFailed('ERR_TLS_CERT_ALTNAME_INVALID'), "the server's certificate isn't trusted"],
    ['SELF_SIGNED_CERT_IN_CHAIN', fetchFailed('SELF_SIGNED_CERT_IN_CHAIN'), "the server's certificate isn't trusted"],
  ]
  for (const [what, err, words] of mapped) {
    it(`${what} is said as "${words}", with where to look`, () => {
      expect(describeFailure(noResponse(err), 'linux')).toBe(`Could not reach Drydock: ${words}. Check the connection and try again. ${SEE_LOG}`)
    })
  }

  it('an unknown code is shown as itself; no code at all says no cause (both still point at Show Log)', () => {
    expect(describeFailure(noResponse(fetchFailed('EPROTO')), 'linux'))
      .toBe(`Could not reach Drydock: EPROTO. Check the connection and try again. ${SEE_LOG}`)
    expect(describeFailure(noResponse(new TypeError('fetch failed')), 'linux'))
      .toBe(`Could not reach Drydock. Check the connection and try again. ${SEE_LOG}`)
    expect(describeFailure(new ApiError(0, 'network', null, 'the event stream could not connect'), 'linux'))
      .toBe(`Could not reach Drydock. Check the connection and try again. ${SEE_LOG}`)
  })

  it('on macOS a route error adds the Local Network hint; another platform, or another cause, does not (control)', () => {
    for (const code of ['EHOSTUNREACH', 'ENETUNREACH', 'EHOSTDOWN']) {
      expect(describeFailure(noResponse(fetchFailed(code)), 'darwin')).toContain(LOCAL_NETWORK_HINT)
      expect(describeFailure(noResponse(fetchFailed(code)), 'linux')).not.toContain('Local Network')
      expect(describeFailure(noResponse(fetchFailed(code)), 'win32')).not.toContain('Local Network')
      expect(describeFailure(noResponse(fetchFailed(code)), undefined)).not.toContain('Local Network')
    }
    expect(describeFailure(noResponse(fetchFailed('ECONNREFUSED')), 'darwin')).not.toContain('Local Network')
    expect(describeFailure(noResponse(fetchFailed('EHOSTUNREACH')), 'darwin'))
      .toBe(`Could not reach Drydock: no route to host. Check the connection and try again. ${LOCAL_NETWORK_HINT} ${SEE_LOG}`)
  })

  it('never shows the error\'s message, a URL or a token; only allowlisted parts reach the sentence', () => {
    const token = `drydock_${'A'.repeat(43)}`
    const err = Object.assign(new TypeError(`fetch failed for https://u:p@drydock.example.com/?t=${token}`), { cause: nodeError('EHOSTUNREACH') })
    const s = describeFailure(noResponse(err), 'darwin')
    expect(s).not.toMatch(/https?:|drydock_|u:p|example/)
    expect(s).toContain('no route to host')
    // A message that is not causeOf's shape is never read for a cause.
    const forged = new ApiError(0, 'network', null, `https://drydock.example.com ${token} ECONNREFUSED`)
    expect(describeFailure(forged, 'linux')).toBe(`Could not reach Drydock. Check the connection and try again. ${SEE_LOG}`)
    // Parts that fail the allowlist are dropped, even after the prefix.
    const smuggled = new ApiError(0, 'network', null, `no response: ${token} HTTPS://EVIL.EXAMPLE/?T=${token.toUpperCase()}`)
    expect(describeFailure(smuggled, 'linux')).toBe(`Could not reach Drydock. Check the connection and try again. ${SEE_LOG}`)
  })

  it('any other failure is core\'s sentence, unchanged (control)', () => {
    for (const e of [new ApiError(401, 'unauthenticated'), new ApiError(503, 'unavailable', 5), new ApiError(403, 'forbidden_scope'), new Error('x')]) {
      expect(describeFailure(e, 'darwin')).toBe(describeError(e))
    }
  })
})
