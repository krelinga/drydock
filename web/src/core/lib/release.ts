// Release versions, and the one rule both clients compare them by.
//
// A release is exactly `vX.Y.Z`, as `deploy/package.sh` stamps it into the
// binary (`-X main.version=`). Anything else — `dev` from a local build, an
// empty string from a page Vite served, whatever a server says — is not one,
// and a comparison with it says nothing: a dev build is never nagged, and a
// page whose own version is unknown never claims the server moved.
//
// Shared with the VS Code extension (vscode-extension §9.1, §9.2): its
// version notice and its download URL take a release by this test, and the
// web UI's update notice (frontend §4.3a) by the same one.

const RELEASE = /^v\d+\.\d+\.\d+$/

/** Whether `v` is a release version, `vX.Y.Z`. */
export function isRelease(v: unknown): v is string {
  return typeof v === 'string' && RELEASE.test(v)
}

const parts = (v: string) => v.slice(1).split('.').map(Number)

/** -1, 0 or 1 as release `a` is older than, the same as, or newer than `b`. */
export function compareReleases(a: string, b: string): number {
  const x = parts(a)
  const y = parts(b)
  for (let i = 0; i < 3; i++) if (x[i] !== y[i]) return x[i]! < y[i]! ? -1 : 1
  return 0
}

/**
 * Whether a page loaded from release `own` should be reloaded to run the
 * server's release `server`: both releases, and different. Either way round —
 * a downgrade serves different code too.
 */
export function releaseMoved(own: unknown, server: unknown): boolean {
  return isRelease(own) && isRelease(server) && own !== server
}

/**
 * The web UI's update notice for a page loaded from `own` and a server now
 * running `server`, or null when there is nothing to say (releaseMoved).
 */
export function updateNotice(own: unknown, server: unknown): string | null {
  if (!releaseMoved(own, server)) return null
  const o = own as string
  const s = server as string
  return compareReleases(s, o) > 0
    ? `Drydock was updated to ${s}. This page is still running ${o}: reload it to use the new version.`
    : `Drydock is now ${s}, older than the ${o} this page is running: reload it to match.`
}
