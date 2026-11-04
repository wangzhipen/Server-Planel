//go:build windows

package processmetrics

import (
	"fmt"
	"syscall"
	"unsafe"
)

func Read() (Snapshot, error) {
	// Native process counters, sampled only by the opt-in isolated gate.
	var mem struct {
		Size, Faults                                                                   uint32
		PeakRSS, RSS, PeakPaged, Paged, PeakNonpaged, Nonpaged, Pagefile, PeakPagefile uintptr
	}
	mem.Size = uint32(unsafe.Sizeof(mem))
	process := ^uintptr(0) // GetCurrentProcess pseudo handle
	ok, _, err := syscall.NewLazyDLL("psapi.dll").NewProc("GetProcessMemoryInfo").Call(process, uintptr(unsafe.Pointer(&mem)), uintptr(mem.Size))
	if ok == 0 {
		return Snapshot{}, fmt.Errorf("process memory: %w", err)
	}
	var counters struct{ ReadOps, WriteOps, OtherOps, ReadBytes, WriteBytes, OtherBytes uint64 }
	ok, _, err = syscall.NewLazyDLL("kernel32.dll").NewProc("GetProcessIoCounters").Call(process, uintptr(unsafe.Pointer(&counters)))
	if ok == 0 {
		return Snapshot{}, fmt.Errorf("process I/O: %w", err)
	}
	var created, exited, kernel, user syscall.Filetime
	ok, _, err = syscall.NewLazyDLL("kernel32.dll").NewProc("GetProcessTimes").Call(process, uintptr(unsafe.Pointer(&created)), uintptr(unsafe.Pointer(&exited)), uintptr(unsafe.Pointer(&kernel)), uintptr(unsafe.Pointer(&user)))
	if ok == 0 {
		return Snapshot{}, fmt.Errorf("process CPU: %w", err)
	}
	cpu := ((uint64(kernel.HighDateTime)<<32 | uint64(kernel.LowDateTime)) + (uint64(user.HighDateTime)<<32 | uint64(user.LowDateTime))) * 100
	return Snapshot{RSS: uint64(mem.RSS), ReadBytes: counters.ReadBytes, WriteBytes: counters.WriteBytes, CPUTimeNS: cpu}, nil
}
