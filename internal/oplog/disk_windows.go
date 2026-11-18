//go:build windows

package oplog

import "golang.org/x/sys/windows"

// freeBytes is the space left for this user on dir's disk.
func freeBytes(dir string) int64 {
	value, err := windows.UTF16PtrFromString(dir)
	if err != nil {
		return 0
	}
	var free, total, totalFree uint64
	if windows.GetDiskFreeSpaceEx(value, &free, &total, &totalFree) != nil {
		return 0
	}
	return int64(free)
}
