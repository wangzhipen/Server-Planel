//go:build !linux && !windows

package api

// Unsupported platforms fail closed rather than claiming a staging budget.
func downloadSpaceAvailable(root string) bool { return false }
