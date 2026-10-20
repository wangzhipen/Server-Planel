//go:build windows

package k8s

// freeBytes is unknown on Windows development machines.
func freeBytes(string) int64 { return -1 }
