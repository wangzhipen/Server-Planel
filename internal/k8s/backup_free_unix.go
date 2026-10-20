//go:build !windows

package k8s

import "syscall"

// freeBytes is the free space under path (-1 when unknown).
func freeBytes(path string) int64 {
	var stat syscall.Statfs_t
	if syscall.Statfs(path, &stat) != nil {
		return -1
	}
	return int64(stat.Bavail) * int64(stat.Bsize)
}
