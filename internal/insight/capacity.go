package insight

import (
	"context"
	"sort"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

// Capacity is one host's last 30 days: how busy it was, how fast its disk
// fills, and whether it needs more room or has plenty to spare.
type Capacity struct {
	HostID     string  `json:"hostId"`
	Name       string  `json:"name"`
	CPUAvg     float64 `json:"cpuAvg"`
	CPUPeak    float64 `json:"cpuPeak"`
	MemoryAvg  float64 `json:"memoryAvg"`
	MemoryPeak float64 `json:"memoryPeak"`
	Disk       float64 `json:"disk"`
	// DiskPerMonth is the disk growth in percentage points per 30 days;
	// DiskFullDays the days until full at that pace (0: not filling).
	DiskPerMonth float64 `json:"diskPerMonth"`
	DiskFullDays float64 `json:"diskFullDays,omitempty"`
	Days         float64 `json:"days"`
	// Verdict: grow (needs more), spare (much more than it uses) or ok.
	// Reasons say why: disk, memory, cpu or idle.
	Verdict string   `json:"verdict"`
	Reasons []string `json:"reasons"`
	// NeedDays is set on a host without enough history yet: the days still
	// missing. ReadFailed says its history could not be read.
	NeedDays   float64 `json:"needDays,omitempty"`
	ReadFailed bool    `json:"readFailed,omitempty"`
}

// VerdictNoData marks a host that could not be judged.
const VerdictNoData = "nodata"

// capacityMinDays is the history a verdict needs.
const capacityMinDays = 2

var capacityWindow = monitoring.HistoryRange{Name: "30d", Duration: 30 * 24 * time.Hour, Bucket: 12 * time.Hour}

// capacityAge is how long a capacity review is reused: it reads 30 days of
// history for every host, and changes slowly.
const capacityAge = 6 * time.Hour

// Capacity reviews the given hosts (nil: all) over the last 30 days. The
// review is computed at most every six hours.
func (a *Analyzer) Capacity(ctx context.Context, hostIDs map[string]bool) []Capacity {
	if a.History == nil || a.Hosts == nil {
		return []Capacity{}
	}
	now := a.now()
	a.mu.Lock()
	cached, at := a.capacity, a.capacityAt
	a.mu.Unlock()
	if cached == nil || now.Sub(at) > capacityAge {
		cached = []Capacity{}
		complete := true
		for _, host := range a.Hosts(ctx) {
			points, err := a.History(ctx, host.ID, capacityWindow, now)
			if err != nil {
				// Not kept for six hours: the next look reads it again.
				complete = false
				cached = append(cached, Capacity{HostID: host.ID, Name: host.Name, Verdict: VerdictNoData, Reasons: []string{}, ReadFailed: true})
				continue
			}
			row, ok := CapacityOf(points)
			if !ok {
				row = Capacity{Verdict: VerdictNoData, Reasons: []string{}, Days: historyDays(points)}
				row.NeedDays = max(capacityMinDays-row.Days, 0.5)
			}
			row.HostID, row.Name = host.ID, host.Name
			cached = append(cached, row)
		}
		sort.SliceStable(cached, func(i, j int) bool {
			return verdictRank(cached[i].Verdict) > verdictRank(cached[j].Verdict)
		})
		if complete {
			a.mu.Lock()
			a.capacity, a.capacityAt = cached, now
			a.mu.Unlock()
		}
	}
	out := []Capacity{}
	for _, row := range cached {
		if hostIDs == nil || hostIDs[row.HostID] {
			out = append(out, row)
		}
	}
	return out
}

func verdictRank(verdict string) int {
	switch verdict {
	case "grow":
		return 2
	case "spare":
		return 1
	case VerdictNoData:
		return -1
	}
	return 0
}

// historyDays is how much usable history there is, oldest first.
func historyDays(points []monitoring.HistoryPoint) float64 {
	first, last := time.Time{}, time.Time{}
	for _, point := range points {
		if point.CPU.Average > 0 || point.Memory.Average > 0 {
			if first.IsZero() {
				first = point.CapturedAt
			}
			last = point.CapturedAt
		}
	}
	return round(last.Sub(first).Hours() / 24)
}

// CapacityOf sums up 30 days of samples, oldest first. It needs two days.
func CapacityOf(points []monitoring.HistoryPoint) (Capacity, bool) {
	usable := []monitoring.HistoryPoint{}
	for _, point := range points {
		if point.CPU.Average > 0 || point.Memory.Average > 0 {
			usable = append(usable, point)
		}
	}
	if len(usable) < 4 {
		return Capacity{}, false
	}
	days := usable[len(usable)-1].CapturedAt.Sub(usable[0].CapturedAt).Hours() / 24
	if days < 2 {
		return Capacity{}, false
	}
	row := Capacity{Days: round(days), Reasons: []string{}}
	var cpu, memory float64
	for _, point := range usable {
		cpu += point.CPU.Average
		memory += point.Memory.Average
		row.CPUPeak = max(row.CPUPeak, point.CPU.Maximum, point.CPU.Average)
		row.MemoryPeak = max(row.MemoryPeak, point.Memory.Maximum, point.Memory.Average)
	}
	count := float64(len(usable))
	row.CPUAvg, row.MemoryAvg = round(cpu/count), round(memory/count)
	row.CPUPeak, row.MemoryPeak = round(row.CPUPeak), round(row.MemoryPeak)
	disks := []monitoring.HistoryPoint{}
	for _, point := range usable {
		if point.DiskUsage.Average > 0 {
			disks = append(disks, point)
		}
	}
	if len(disks) > 0 {
		row.Disk = round(disks[len(disks)-1].DiskUsage.Average)
		if slope, ok := diskSlope(disks); ok && slope > 0 {
			row.DiskPerMonth = round(slope * 30)
			if slope >= 0.05 && row.Disk < 100 {
				row.DiskFullDays = round((100 - row.Disk) / slope)
			}
		}
	}
	switch {
	case row.DiskFullDays > 0 && row.DiskFullDays <= 60:
		row.Reasons = append(row.Reasons, "disk")
	case row.Disk >= 90:
		row.Reasons = append(row.Reasons, "disk")
	}
	if row.MemoryPeak >= 90 && row.MemoryAvg >= 70 {
		row.Reasons = append(row.Reasons, "memory")
	}
	if row.CPUAvg >= 70 {
		row.Reasons = append(row.Reasons, "cpu")
	}
	row.Verdict = "ok"
	if len(row.Reasons) > 0 {
		row.Verdict = "grow"
	} else if days >= 14 && row.CPUPeak < 25 && row.MemoryPeak < 40 {
		row.Verdict, row.Reasons = "spare", []string{"idle"}
	}
	return row, true
}
