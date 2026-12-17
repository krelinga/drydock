//go:build linux

package terminal

// SetAfterLaunch sets m's seam between a launch and drive.
func SetAfterLaunch(m *Manager, f func()) { m.afterLaunch = f }

// SetNoBareLinks switches m's relays' bare-URL links off, so a link's
// target can only be the program's own OSC 8.
func SetNoBareLinks(m *Manager) { m.noBareLinks = true }
