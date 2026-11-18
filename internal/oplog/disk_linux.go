//go:build linux

package oplog

import "golang.org/x/sys/unix"

// freeBytes is the space left for unprivileged writers on dir's disk.
func freeBytes(dir string) int64 {
	var stat unix.Statfs_t
	if unix.Statfs(dir, &stat) != nil {
		return 0
	}
	return int64(stat.Bavail) * int64(stat.Bsize)
}
