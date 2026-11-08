//go:build windows

package diagnostics

import (
	"math"

	"golang.org/x/sys/windows"
)

func diskSpace(path string) (free, total int64, ok bool) {
	var available, size, totalFree uint64
	pointer, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, 0, false
	}
	if err = windows.GetDiskFreeSpaceEx(pointer, &available, &size, &totalFree); err != nil {
		return 0, 0, false
	}
	return clamp(available), clamp(size), true
}

func clamp(value uint64) int64 {
	if value > math.MaxInt64 {
		return math.MaxInt64
	}
	return int64(value)
}
