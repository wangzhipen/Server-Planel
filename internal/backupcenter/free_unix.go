//go:build !windows

package backupcenter

import (
	"math"
	"path/filepath"

	"golang.org/x/sys/unix"
)

func storageFreeBytes(root string) (int64, bool) {
	var stat unix.Statfs_t
	if err := unix.Statfs(filepath.Clean(root), &stat); err != nil {
		return -1, false
	}
	free := uint64(stat.Bavail) * uint64(stat.Bsize)
	if free > math.MaxInt64 {
		return math.MaxInt64, true
	}
	return int64(free), true
}
