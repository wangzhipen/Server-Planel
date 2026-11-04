//go:build windows

package api

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

func performanceGateEnabled() bool { return os.Getenv("PANEL_PERFORMANCE_GATE") == "1" }
func readGateResources() (gateResources, error) {
	// Native process counters, sampled only by the opt-in isolated gate.
	var mem struct {
		Size, Faults                                                                   uint32
		PeakRSS, RSS, PeakPaged, Paged, PeakNonpaged, Nonpaged, Pagefile, PeakPagefile uintptr
	}
	mem.Size = uint32(unsafe.Sizeof(mem))
	process := ^uintptr(0) // GetCurrentProcess pseudo handle
	ok, _, err := syscall.NewLazyDLL("psapi.dll").NewProc("GetProcessMemoryInfo").Call(process, uintptr(unsafe.Pointer(&mem)), uintptr(mem.Size))
	if ok == 0 {
		return gateResources{}, fmt.Errorf("process memory: %w", err)
	}
	var counters struct{ ReadOps, WriteOps, OtherOps, ReadBytes, WriteBytes, OtherBytes uint64 }
	ok, _, err = syscall.NewLazyDLL("kernel32.dll").NewProc("GetProcessIoCounters").Call(process, uintptr(unsafe.Pointer(&counters)))
	if ok == 0 {
		return gateResources{}, fmt.Errorf("process I/O: %w", err)
	}
	return gateResources{RSS: uint64(mem.RSS), ReadBytes: counters.ReadBytes, WriteBytes: counters.WriteBytes}, nil
}
