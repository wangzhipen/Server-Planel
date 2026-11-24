//go:build windows

package agentclient

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"
	"unsafe"

	"github.com/dapenginfo/server-panel-v4/internal/blackbox"
)

type winMemoryStatusEx struct {
	Length               uint32
	MemoryLoad           uint32
	TotalPhys            uint64
	AvailPhys            uint64
	TotalPageFile        uint64
	AvailPageFile        uint64
	TotalVirtual         uint64
	AvailVirtual         uint64
	AvailExtendedVirtual uint64
}

type winFileTime struct {
	LowDateTime  uint32
	HighDateTime uint32
}

func (ft winFileTime) uint64() uint64 {
	return uint64(ft.HighDateTime)<<32 | uint64(ft.LowDateTime)
}

// StartBlackbox starts the Windows black box recorder (O2) and intercepts
// SIGINT/SIGTERM so clean shutdowns do not look like sudden crashes.
func StartBlackbox(ctx context.Context, config Config, configPath string) {
	sampler := &windowsBlackboxSampler{}
	interval := 1
	if sampler.Small() {
		interval = 5
	}
	recorder := &blackbox.Recorder{Dir: blackboxDir(configPath), Interval: interval}
	runCtx, cancel := context.WithCancel(ctx)
	stopped := make(chan struct{})
	go runBlackbox(runCtx, config, recorder, sampler, stopped)
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	go func() {
		<-signals
		cancel()
		select {
		case <-stopped:
		case <-time.After(5 * time.Second):
		}
		signal.Reset(os.Interrupt, syscall.SIGTERM)
		os.Exit(0)
	}()
}

type windowsBlackboxSampler struct {
	prevIdle   uint64
	prevKernel uint64
	prevUser   uint64
	hasCPU     bool
	smallSet   bool
	small      bool
	bootID     string
}

func readWinMemoryStatus() (winMemoryStatusEx, bool) {
	var mem winMemoryStatusEx
	mem.Length = uint32(unsafe.Sizeof(mem))
	r1, _, _ := procGlobalMemoryStatusEx.Call(uintptr(unsafe.Pointer(&mem)))
	return mem, r1 != 0
}

func readWinSystemTimes() (idle, kernel, user uint64, ok bool) {
	var i, k, u winFileTime
	r1, _, _ := procGetSystemTimes.Call(
		uintptr(unsafe.Pointer(&i)),
		uintptr(unsafe.Pointer(&k)),
		uintptr(unsafe.Pointer(&u)),
	)
	if r1 == 0 {
		return 0, 0, 0, false
	}
	return i.uint64(), k.uint64(), u.uint64(), true
}

func (s *windowsBlackboxSampler) Small() bool {
	if !s.smallSet {
		s.smallSet = true
		mem, ok := readWinMemoryStatus()
		s.small = runtime.NumCPU() < 2 || (ok && mem.TotalPhys < 1<<30)
	}
	return s.small
}

func (s *windowsBlackboxSampler) BootID() string {
	if s.bootID != "" {
		return s.bootID
	}
	uptimeMs, _, _ := procGetTickCount64.Call()
	// Quantize boot timestamp to 10-second buckets so slight jitter never looks like a reboot.
	bootEpoch := (time.Now().UnixMilli() - int64(uptimeMs)) / 10000
	s.bootID = fmt.Sprintf("win-%d", bootEpoch)
	return s.bootID
}

// OOMKills has no direct Windows kernel counter equivalent; return false cleanly.
func (s *windowsBlackboxSampler) OOMKills() (uint64, bool) {
	return 0, false
}

func (s *windowsBlackboxSampler) Point(now time.Time) []float64 {
	point := make([]float64, blackbox.Columns)
	point[blackbox.ColTime] = float64(now.Unix())

	if idle, kernel, user, ok := readWinSystemTimes(); ok {
		if s.hasCPU {
			dIdle := idle - s.prevIdle
			dKernel := kernel - s.prevKernel
			dUser := user - s.prevUser
			total := dKernel + dUser
			if total > 0 && dIdle <= total {
				point[blackbox.ColCPU] = 100 * float64(total-dIdle) / float64(total)
			}
		}
		s.prevIdle, s.prevKernel, s.prevUser, s.hasCPU = idle, kernel, user, true
	}

	if mem, ok := readWinMemoryStatus(); ok && mem.TotalPhys > 0 {
		used := mem.TotalPhys - mem.AvailPhys
		point[blackbox.ColMemory] = 100 * float64(used) / float64(mem.TotalPhys)
		point[blackbox.ColMemUsed] = float64(used)
		if mem.TotalPageFile > mem.AvailPageFile {
			point[blackbox.ColSwapUsed] = float64(mem.TotalPageFile - mem.AvailPageFile)
		}
	}
	return point
}

func (s *windowsBlackboxSampler) Top(now time.Time) blackbox.Top {
	return blackbox.Top{
		At:    now.Unix(),
		Procs: []blackbox.Proc{},
	}
}
