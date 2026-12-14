//go:build linux

package terminal

// SetAfterLaunch sets m's seam between a launch and drive.
func SetAfterLaunch(m *Manager, f func()) { m.afterLaunch = f }
