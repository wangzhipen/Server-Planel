//go:build windows

package main

import (
	"fmt"
	"time"
)

// The lab warns before this computer runs short for its machines: a disk
// that fills makes QEMU pause the machines writing to it, and memory that
// runs out makes everything crawl. The page shows the warnings; the client
// also raises a notification, since nobody may be looking at the page.

const (
	labDiskCriticalMB = 2 << 10
	labDiskLowMB      = 10 << 10
	labMemoryLowMB    = 512
	// Below these, starting a machine or taking a snapshot is refused.
	labBootMinFreeMB     = 512
	labSnapshotMinFreeMB = 1 << 10
	// Memory must stay low this many checks in a row before a notification:
	// a moment's peak is normal.
	labMemoryLowChecks = 3
	labNotifyAgain     = 6 * time.Hour
)

type labWarning struct {
	Kind   string `json:"kind"`  // disk-critical, disk-low, disk-overcommit, memory-low
	Level  string `json:"level"` // critical or warning
	FreeMB int64  `json:"freeMb"`
	NeedMB int64  `json:"needMb,omitempty"` // disk-overcommit: how far the disks can still grow
}

// warnings says what this computer is short of for the lab's machines.
func (l *Lab) warnings(diskFree, memoryFree int64) []labWarning {
	machines := l.machines()
	if len(machines) == 0 {
		return []labWarning{}
	}
	out := []labWarning{}
	running := false
	var growth int64
	for _, vm := range machines {
		if l.running(vm) {
			running = true
		}
		used, _ := statFile(l.vmDir(vm.ID), "disk.qcow2")
		if left := int64(vm.DiskGB)<<10 - used>>20; left > 0 {
			growth += left
		}
	}
	switch {
	case diskFree <= 0:
	case diskFree < labDiskCriticalMB:
		out = append(out, labWarning{Kind: "disk-critical", Level: "critical", FreeMB: diskFree})
	case diskFree < labDiskLowMB:
		out = append(out, labWarning{Kind: "disk-low", Level: "warning", FreeMB: diskFree})
	case growth > diskFree:
		out = append(out, labWarning{Kind: "disk-overcommit", Level: "warning", FreeMB: diskFree, NeedMB: growth})
	}
	if running && memoryFree > 0 && memoryFree < labMemoryLowMB {
		out = append(out, labWarning{Kind: "memory-low", Level: "warning", FreeMB: memoryFree})
	}
	return out
}

// labPressure remembers what was already said, for the watchdog.
type labPressure struct {
	lowMemoryChecks int
	told            map[string]time.Time
}

// checkPressure notifies about warnings that are new, or still there after
// a while. Overcommitted disks are only shown on the page: they may never
// fill.
func (l *Lab) checkPressure(state *labPressure, now time.Time) {
	if l.notify == nil {
		return
	}
	_, memoryFree := physicalMemory()
	l.tell(state, l.warnings(diskFreeMB(l.storage()), memoryFree), now)
}

func (l *Lab) tell(state *labPressure, warnings []labWarning, now time.Time) {
	lowMemory := false
	for _, warning := range warnings {
		if warning.Kind == "memory-low" {
			lowMemory = true
		}
	}
	if lowMemory {
		state.lowMemoryChecks++
	} else {
		state.lowMemoryChecks = 0
	}
	if state.told == nil {
		state.told = map[string]time.Time{}
	}
	for _, warning := range warnings {
		if warning.Kind == "disk-overcommit" || (warning.Kind == "memory-low" && state.lowMemoryChecks < labMemoryLowChecks) {
			continue
		}
		if at, ok := state.told[warning.Kind]; ok && now.Sub(at) < labNotifyAgain {
			continue
		}
		state.told[warning.Kind] = now
		free := gbText(warning.FreeMB)
		switch warning.Kind {
		case "disk-critical":
			l.notify(fmt.Sprintf("虚拟机所在硬盘只剩 %s", free), "硬盘写满时虚拟机会被暂停。请清理空间，或在虚拟机实验室里把存放位置换到更空的硬盘。",
				fmt.Sprintf("Only %s left on the VM lab's disk", free), "Machines are paused when it fills. Free some space, or move the lab to an emptier drive in the VM lab.", "critical")
		case "disk-low":
			l.notify(fmt.Sprintf("虚拟机所在硬盘只剩 %s", free), "空间继续减少时虚拟机可能被暂停，建议尽早清理或更换存放位置。",
				fmt.Sprintf("%s left on the VM lab's disk", free), "Machines may be paused as it shrinks; free space or move the lab soon.", "warning")
		case "memory-low":
			l.notify(fmt.Sprintf("电脑可用内存只剩 %s", free), "虚拟机和其他程序可能明显变慢。可以关闭不用的程序，或关掉部分虚拟机。",
				fmt.Sprintf("Only %s of memory free", free), "Machines and programs may slow down. Close programs you don't need, or some machines.", "warning")
		}
	}
	for kind := range state.told {
		still := false
		for _, warning := range warnings {
			still = still || warning.Kind == kind
		}
		if !still {
			delete(state.told, kind) // a later shortage is news again
		}
	}
}

func gbText(mb int64) string {
	if mb < 1024 {
		return fmt.Sprintf("%d MB", mb)
	}
	return fmt.Sprintf("%.1f GB", float64(mb)/1024)
}
