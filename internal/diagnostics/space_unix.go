//go:build !windows

package diagnostics

import (
	"math"

	"golang.org/x/sys/unix"
)

func diskSpace(path string) (free, total int64, ok bool) {
	var stat unix.Statfs_t
	if err := unix.Statfs(path, &stat); err != nil {
		return 0, 0, false
	}
	return clamp(uint64(stat.Bavail) * uint64(stat.Bsize)), clamp(uint64(stat.Blocks) * uint64(stat.Bsize)), true
}

func clamp(value uint64) int64 {
	if value > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(value)
}
