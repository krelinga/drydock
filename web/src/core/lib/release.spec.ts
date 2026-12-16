// The release rule both clients compare by (core/lib/release.ts): only two
// releases that differ say anything, and the web UI's notice says which way.

import { describe, expect, it } from 'vitest'
import { compareReleases, isRelease, releaseMoved, updateNotice } from './release'

describe('isRelease', () => {
  it('is exactly vX.Y.Z', () => {
    for (const v of ['v0.23.1', 'v1.0.0', 'v10.20.30']) expect(isRelease(v), v).toBe(true)
    for (const v of ['dev', '', '0.23.1', 'v0.23', 'v0.23.1-rc1', 'v0.23.1\n', ' v0.23.1', 'V0.23.1', null, undefined, 23]) {
      expect(isRelease(v), String(v)).toBe(false)
    }
  })
})

describe('compareReleases', () => {
  it('orders by number, not by text', () => {
    expect(compareReleases('v0.9.0', 'v0.10.0')).toBe(-1)
    expect(compareReleases('v0.10.0', 'v0.9.0')).toBe(1)
    expect(compareReleases('v1.0.0', 'v0.99.99')).toBe(1)
    expect(compareReleases('v0.23.1', 'v0.23.1')).toBe(0)
  })
})

describe('releaseMoved and updateNotice', () => {
  it('a page on one release and a server on another: a notice, saying which is newer', () => {
    expect(releaseMoved('v0.23.1', 'v0.24.0')).toBe(true)
    expect(updateNotice('v0.23.1', 'v0.24.0')).toBe(
      'Drydock was updated to v0.24.0. This page is still running v0.23.1: reload it to use the new version.')
    // A downgrade serves different code too.
    expect(releaseMoved('v0.24.0', 'v0.23.1')).toBe(true)
    expect(updateNotice('v0.24.0', 'v0.23.1')).toBe(
      'Drydock is now v0.23.1, older than the v0.24.0 this page is running: reload it to match.')
    // By number: v0.10.0 is newer than v0.9.0.
    expect(updateNotice('v0.9.0', 'v0.10.0')).toMatch(/^Drydock was updated to v0\.10\.0\./)
  })

  it('the same release, a dev build or an unknown page says nothing', () => {
    // Control: the same pair the other way is a notice (above), so these are
    // silent for what they are, not because the rule never speaks.
    expect(updateNotice('v0.24.0', 'v0.24.1')).not.toBeNull()
    for (const [own, server] of [
      ['v0.24.0', 'v0.24.0'], // nothing moved
      ['dev', 'dev'], ['dev', 'v0.24.0'], ['v0.24.0', 'dev'], // a local build is never nagged
      ['', 'v0.24.0'], [null, 'v0.24.0'], // a page Vite served: its slot is empty
      ['v0.24.0', null], // the server has not answered yet
    ] as const) {
      expect(releaseMoved(own, server), `${own} → ${server}`).toBe(false)
      expect(updateNotice(own, server), `${own} → ${server}`).toBeNull()
    }
  })
})
