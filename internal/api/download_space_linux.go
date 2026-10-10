//go:build linux

package api

import "golang.org/x/sys/unix"

func downloadSpaceAvailable(root string) bool {
	var stat unix.Statfs_t
	return unix.Statfs(root, &stat) == nil && uint64(stat.Bavail)*uint64(stat.Bsize) >= 640<<20
}
