//go:build windows

package publish

// isNotDir is for other systems: here such a path simply does not exist.
func isNotDir(error) bool { return false }
