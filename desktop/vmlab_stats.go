//go:build windows

package main

import (
	"encoding/json"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Each running machine is measured every labSampleEvery while a client
// looks after the lab, and the last labSamplesKept samples are kept in
// memory for the page:
//   - CPU: QEMU's processor time on Windows, as a share of the machine's
//     CPUs (100% is all of them busy);
//   - memory: what the system inside uses, from the virtio balloon's
//     statistics, and what QEMU takes from Windows;
//   - disk: the root filesystem's use, from the guest agent;
//   - network: bytes in and out per second, from the guest agent.
// What a machine cannot report (no guest agent yet, no balloon before its
// next start) is left out.

const (
	labSampleEvery = 10 * time.Second
	labSamplesKept = 90 // 15 minutes
)

type labSample struct {
	At          time.Time `json:"at"`
	CPU         float64   `json:"cpu"` // percent of the machine's CPUs
	MemUsedMB   int64     `json:"memUsedMb,omitempty"`
	MemTotalMB  int64     `json:"memTotalMb,omitempty"`
	HostMB      int64     `json:"hostMb,omitempty"` // what QEMU takes from Windows
	DiskUsedMB  int64     `json:"diskUsedMb,omitempty"`
	DiskTotalMB int64     `json:"diskTotalMb,omitempty"`
	RxBps       float64   `json:"rxBps"`
	TxBps       float64   `json:"txBps"`
	HasNet      bool      `json:"hasNet,omitempty"`
}

type labMeter struct {
	pid      int
	at       time.Time
	cpuTime  time.Duration
	rx, tx   uint64
	hasNet   bool
	polling  bool // the balloon was asked to report
	samples  []labSample
	lastDisk time.Time
	disk     [2]int64
}

type labStatsStore struct {
	mu     sync.Mutex
	meters map[string]*labMeter
}

var labStats = labStatsStore{meters: map[string]*labMeter{}}

func (s *labStatsStore) latest(id string) *labSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	meter := s.meters[id]
	if meter == nil || len(meter.samples) == 0 {
		return nil
	}
	sample := meter.samples[len(meter.samples)-1]
	if time.Since(sample.At) > 3*labSampleEvery {
		return nil
	}
	return &sample
}

func (s *labStatsStore) history(id string) []labSample {
	s.mu.Lock()
	defer s.mu.Unlock()
	if meter := s.meters[id]; meter != nil {
		return append([]labSample(nil), meter.samples...)
	}
	return []labSample{}
}

// sampleLoop measures running machines for the life of the client.
func (l *Lab) sampleLoop() {
	defer func() {
		if failure := recover(); failure != nil {
			logf("vmlab: measuring stopped: %v", failure)
		}
	}()
	for {
		live := map[string]bool{}
		if !l.ending.Load() && !l.isBusy(labStorageTarget) {
			for _, vm := range l.machines() {
				if l.status(vm) == "running" {
					live[vm.ID] = true
					l.sample(vm, time.Now())
					l.checkIdle(vm, time.Now())
				}
			}
		}
		labStats.mu.Lock()
		for id := range labStats.meters {
			if !live[id] {
				delete(labStats.meters, id)
			}
		}
		labStats.mu.Unlock()
		forgetIdle(live)
		time.Sleep(labSampleEvery)
	}
}

type processMemoryCounters struct {
	CB                         uint32
	PageFaultCount             uint32
	PeakWorkingSetSize         uintptr
	WorkingSetSize             uintptr
	QuotaPeakPagedPoolUsage    uintptr
	QuotaPagedPoolUsage        uintptr
	QuotaPeakNonPagedPoolUsage uintptr
	QuotaNonPagedPoolUsage     uintptr
	PagefileUsage              uintptr
	PeakPagefileUsage          uintptr
}

var procGetProcessMemoryInfo = kernel32.NewProc("K32GetProcessMemoryInfo")

// processUsage is a process's processor time so far and its private memory.
func processUsage(pid int) (time.Duration, int64, bool) {
	handle, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return 0, 0, false
	}
	defer windows.CloseHandle(handle)
	var created, exited, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(handle, &created, &exited, &kernel, &user); err != nil {
		return 0, 0, false
	}
	ticks := func(value windows.Filetime) int64 { return int64(value.HighDateTime)<<32 | int64(value.LowDateTime) }
	cpu := time.Duration((ticks(kernel) + ticks(user)) * 100)
	var counters processMemoryCounters
	counters.CB = uint32(unsafe.Sizeof(counters))
	memory := int64(0)
	if ok, _, _ := procGetProcessMemoryInfo.Call(uintptr(handle), uintptr(unsafe.Pointer(&counters)), uintptr(counters.CB)); ok != 0 {
		memory = int64(counters.PagefileUsage)
	}
	return cpu, memory, true
}

func (l *Lab) sample(vm labVM, now time.Time) {
	cpuTime, private, ok := processUsage(vm.PID)
	if !ok {
		return
	}
	labStats.mu.Lock()
	meter := labStats.meters[vm.ID]
	if meter == nil || meter.pid != vm.PID {
		meter = &labMeter{pid: vm.PID}
		labStats.meters[vm.ID] = meter
	}
	previous := *meter
	labStats.mu.Unlock()

	sample := labSample{At: now, HostMB: private >> 20}
	if !previous.at.IsZero() && vm.CPUs > 0 {
		elapsed := now.Sub(previous.at)
		if elapsed > 0 {
			sample.CPU = min(100, 100*float64(cpuTime-previous.cpuTime)/float64(elapsed)/float64(vm.CPUs))
		}
	}

	// Memory inside, from the balloon (asked to report on first use).
	polling := previous.polling
	if !polling {
		_, err := qmp(vm.QMPPort, "qom-set", map[string]any{"path": "/machine/peripheral/balloon0", "property": "guest-stats-polling-interval", "value": int(labSampleEvery / time.Second)})
		polling = err == nil
	}
	if polling {
		if raw, err := qmp(vm.QMPPort, "qom-get", map[string]any{"path": "/machine/peripheral/balloon0", "property": "guest-stats"}); err == nil {
			var stats struct {
				Stats map[string]int64 `json:"stats"`
			}
			if json.Unmarshal(raw, &stats) == nil {
				total, available := stats.Stats["stat-total-memory"], stats.Stats["stat-available-memory"]
				if available <= 0 {
					available = stats.Stats["stat-free-memory"]
				}
				if total > 0 && available >= 0 && available <= total {
					sample.MemTotalMB, sample.MemUsedMB = total>>20, (total-available)>>20
				}
			}
		}
	}

	// Network, every sample; the disk changes slowly, once a minute.
	rx, tx, hasNet := guestTraffic(vm.AgentPort)
	if hasNet && previous.hasNet && !previous.at.IsZero() && rx >= previous.rx && tx >= previous.tx {
		seconds := now.Sub(previous.at).Seconds()
		sample.RxBps, sample.TxBps, sample.HasNet = float64(rx-previous.rx)/seconds, float64(tx-previous.tx)/seconds, true
	}
	disk, diskAt := previous.disk, previous.lastDisk
	if now.Sub(diskAt) >= time.Minute {
		if used, total, ok := guestRootDisk(vm.AgentPort); ok {
			disk, diskAt = [2]int64{used >> 20, total >> 20}, now
		}
	}
	sample.DiskUsedMB, sample.DiskTotalMB = disk[0], disk[1]

	labStats.mu.Lock()
	defer labStats.mu.Unlock()
	if current := labStats.meters[vm.ID]; current != meter {
		return
	}
	meter.at, meter.cpuTime, meter.polling = now, cpuTime, polling
	meter.rx, meter.tx, meter.hasNet = rx, tx, hasNet
	meter.disk, meter.lastDisk = disk, diskAt
	if !previous.at.IsZero() {
		meter.samples = append(meter.samples, sample)
		if len(meter.samples) > labSamplesKept {
			meter.samples = meter.samples[len(meter.samples)-labSamplesKept:]
		}
	}
}

// guestTraffic is the bytes received and sent by the machine's interfaces
// other than loopback.
func guestTraffic(port int) (uint64, uint64, bool) {
	raw, err := guestAgent(port, "guest-get-network-interfaces", nil, 3*time.Second)
	if err != nil {
		return 0, 0, false
	}
	var interfaces []struct {
		Name       string `json:"name"`
		Statistics *struct {
			Rx uint64 `json:"rx-bytes"`
			Tx uint64 `json:"tx-bytes"`
		} `json:"statistics"`
	}
	if json.Unmarshal(raw, &interfaces) != nil {
		return 0, 0, false
	}
	var rx, tx uint64
	found := false
	for _, item := range interfaces {
		if item.Name == "lo" || item.Statistics == nil {
			continue
		}
		rx, tx, found = rx+item.Statistics.Rx, tx+item.Statistics.Tx, true
	}
	return rx, tx, found
}

// guestRootDisk is the root filesystem's used and total bytes.
func guestRootDisk(port int) (int64, int64, bool) {
	raw, err := guestAgent(port, "guest-get-fsinfo", nil, 5*time.Second)
	if err != nil {
		return 0, 0, false
	}
	var filesystems []struct {
		Mountpoint string `json:"mountpoint"`
		Used       *int64 `json:"used-bytes"`
		Total      *int64 `json:"total-bytes"`
	}
	if json.Unmarshal(raw, &filesystems) != nil {
		return 0, 0, false
	}
	for _, filesystem := range filesystems {
		if filesystem.Mountpoint == "/" && filesystem.Used != nil && filesystem.Total != nil {
			return *filesystem.Used, *filesystem.Total, true
		}
	}
	return 0, 0, false
}
