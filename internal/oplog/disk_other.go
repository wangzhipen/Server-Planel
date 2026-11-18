//go:build !linux && !windows

package oplog

// freeBytes is unknown here; only the configured cap applies.
func freeBytes(string) int64 { return 0 }
