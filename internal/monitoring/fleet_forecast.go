package monitoring

import (
	"math"
	"sort"
	"time"
)

// HostCapacityItem summarizes one host's capacity exhaustion risk and idle status.
type HostCapacityItem struct {
	HostID        string         `json:"hostId"`
	HostName      string         `json:"hostName"`
	Disk          MetricForecast `json:"disk"`
	Memory        MetricForecast `json:"memory"`
	MaxCPU        float64        `json:"maxCpu"`
	MaxMemory     float64        `json:"maxMemory"`
	IdleCandidate bool           `json:"idleCandidate"`
	Risk          string         `json:"risk"` // critical | warning | idle | healthy
}

// FleetCapacitySummary aggregates risk counts across visible hosts.
type FleetCapacitySummary struct {
	TotalHosts     int `json:"totalHosts"`
	CriticalCount  int `json:"criticalCount"`
	WarningCount   int `json:"warningCount"`
	IdleCount      int `json:"idleCount"`
	HealthyCount   int `json:"healthyCount"`
}

// FleetCapacityReport is returned by GET /api/v8/monitoring/capacity.
type FleetCapacityReport struct {
	GeneratedAt string               `json:"generatedAt"`
	Hosts       []HostCapacityItem   `json:"hosts"`
	Summary     FleetCapacitySummary `json:"summary"`
}

// EvaluateHostCapacity computes disk/memory exhaustion forecasts and idle detection for one host.
func EvaluateHostCapacity(hostID, hostName string, points []HistoryPoint) HostCapacityItem {
	disk := ComputeMetricForecast("disk", points, func(p HistoryPoint) float64 { return p.DiskUsage.Maximum }, 95)
	mem := ComputeMetricForecast("memory", points, func(p HistoryPoint) float64 { return p.Memory.Maximum }, 95)
	var maxCPU, maxMem float64
	for _, pt := range points {
		if pt.CPU.Maximum > maxCPU {
			maxCPU = pt.CPU.Maximum
		}
		if pt.Memory.Maximum > maxMem {
			maxMem = pt.Memory.Maximum
		}
	}
	maxCPU = math.Round(maxCPU*10) / 10
	maxMem = math.Round(maxMem*10) / 10
	idle := len(points) >= 12 && maxCPU < 15 && maxMem < 30 && disk.CurrentPercent < 80

	risk := "healthy"
	switch {
	case disk.Warning7Days || mem.Warning7Days || (disk.DaysUntilFull >= 0 && disk.DaysUntilFull <= 7) || (mem.DaysUntilFull >= 0 && mem.DaysUntilFull <= 7):
		risk = "critical"
	case (disk.DaysUntilFull > 7 && disk.DaysUntilFull <= 30) || (mem.DaysUntilFull > 7 && mem.DaysUntilFull <= 30) || disk.CurrentPercent >= 85 || mem.CurrentPercent >= 85:
		risk = "warning"
	case idle:
		risk = "idle"
	}

	return HostCapacityItem{
		HostID:        hostID,
		HostName:      hostName,
		Disk:          disk,
		Memory:        mem,
		MaxCPU:        maxCPU,
		MaxMemory:     maxMem,
		IdleCandidate: idle,
		Risk:          risk,
	}
}

func riskRank(risk string) int {
	switch risk {
	case "critical":
		return 0
	case "warning":
		return 1
	case "idle":
		return 2
	default:
		return 3
	}
}

// BuildFleetCapacityReport sorts hosts by severity and populates fleet totals.
func BuildFleetCapacityReport(items []HostCapacityItem, now time.Time) FleetCapacityReport {
	if items == nil {
		items = []HostCapacityItem{}
	}
	sort.SliceStable(items, func(i, j int) bool {
		ri, rj := riskRank(items[i].Risk), riskRank(items[j].Risk)
		if ri != rj {
			return ri < rj
		}
		return items[i].Disk.CurrentPercent > items[j].Disk.CurrentPercent
	})
	summary := FleetCapacitySummary{TotalHosts: len(items)}
	for _, it := range items {
		switch it.Risk {
		case "critical":
			summary.CriticalCount++
		case "warning":
			summary.WarningCount++
		case "idle":
			summary.IdleCount++
		default:
			summary.HealthyCount++
		}
	}
	return FleetCapacityReport{
		GeneratedAt: now.UTC().Format(time.RFC3339),
		Hosts:       items,
		Summary:     summary,
	}
}
