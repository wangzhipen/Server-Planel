package probe

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Window is a recurring maintenance period in the panel server's local
// time. While one is open the check is not probed and sends no alerts, so a
// planned restart or backup does not count as an outage.
type Window struct {
	Days  []int  `json:"days,omitempty"` // 0 = Sunday … 6 = Saturday; empty = every day
	Start string `json:"start"`          // "HH:MM"
	End   string `json:"end"`            // "HH:MM"; at or before Start = ends the next day
}

func clockMinutes(value string) (int, bool) {
	hours, minutes, found := strings.Cut(strings.TrimSpace(value), ":")
	if !found {
		return 0, false
	}
	h, err1 := strconv.Atoi(hours)
	m, err2 := strconv.Atoi(minutes)
	if err1 != nil || err2 != nil || h < 0 || h > 23 || m < 0 || m > 59 || len(minutes) != 2 {
		return 0, false
	}
	return h*60 + m, true
}

func normalizeWindows(windows []Window) ([]Window, error) {
	if len(windows) > 10 {
		return nil, fmt.Errorf("%w: at most 10 maintenance windows", ErrInvalid)
	}
	clean := []Window{}
	for _, window := range windows {
		start, ok1 := clockMinutes(window.Start)
		end, ok2 := clockMinutes(window.End)
		if !ok1 || !ok2 || start == end {
			return nil, fmt.Errorf("%w: maintenance windows need a start and an end like 03:00", ErrInvalid)
		}
		seen := map[int]bool{}
		days := []int{}
		for _, day := range window.Days {
			if day < 0 || day > 6 {
				return nil, fmt.Errorf("%w: maintenance day", ErrInvalid)
			}
			if !seen[day] {
				seen[day] = true
				days = append(days, day)
			}
		}
		sort.Ints(days)
		if len(days) == 7 {
			days = nil
		}
		clean = append(clean, Window{Days: days, Start: fmt.Sprintf("%02d:%02d", start/60, start%60), End: fmt.Sprintf("%02d:%02d", end/60, end%60)})
	}
	return clean, nil
}

func (w Window) onDay(day time.Weekday) bool {
	if len(w.Days) == 0 {
		return true
	}
	for _, value := range w.Days {
		if time.Weekday(value) == day {
			return true
		}
	}
	return false
}

// inMaintenance reports whether any window covers the moment (local time).
func inMaintenance(windows []Window, at time.Time) bool {
	local := at.Local()
	minute := local.Hour()*60 + local.Minute()
	for _, window := range windows {
		start, _ := clockMinutes(window.Start)
		end, _ := clockMinutes(window.End)
		if start < end {
			if window.onDay(local.Weekday()) && minute >= start && minute < end {
				return true
			}
			continue
		}
		// Crosses midnight: the window belongs to the day it starts on.
		if window.onDay(local.Weekday()) && minute >= start {
			return true
		}
		if window.onDay(local.AddDate(0, 0, -1).Weekday()) && minute < end {
			return true
		}
	}
	return false
}

// NodeStat is one node's last 24 hours: availability and the response time
// distribution, to compare regions and networks.
type NodeStat struct {
	Node         string  `json:"node"`
	Name         string  `json:"name"`
	Runs         int     `json:"runs"`
	OK           int     `json:"ok"`
	Availability float64 `json:"availability"` // percent, -1 = no answers
	AvgMs        float64 `json:"avgMs"`
	P50Ms        float64 `json:"p50Ms"`
	P95Ms        float64 `json:"p95Ms"`
	P99Ms        float64 `json:"p99Ms"`
	MaxMs        float64 `json:"maxMs"`
}

// percentile uses the nearest-rank method on sorted values.
func percentile(sorted []float64, q float64) float64 {
	if len(sorted) == 0 {
		return 0
	}
	rank := int(math.Ceil(q*float64(len(sorted)))) - 1
	if rank < 0 {
		rank = 0
	}
	return sorted[rank]
}

// nodeStats condenses raw results per node; the run verdict ("*") comes
// first as the overall line.
func nodeStats(results []Result, names map[string]string) []NodeStat {
	type bucket struct {
		runs, ok  int
		latencies []float64
	}
	buckets := map[string]*bucket{}
	order := []string{}
	for _, result := range results {
		if result.Skipped {
			continue
		}
		entry := buckets[result.Node]
		if entry == nil {
			entry = &bucket{}
			buckets[result.Node] = entry
			order = append(order, result.Node)
		}
		entry.runs++
		if result.OK {
			entry.ok++
			entry.latencies = append(entry.latencies, result.Latency)
		}
	}
	sort.SliceStable(order, func(i, j int) bool { return order[i] == RunNode && order[j] != RunNode })
	stats := []NodeStat{}
	for _, node := range order {
		entry := buckets[node]
		stat := NodeStat{Node: node, Name: names[node], Runs: entry.runs, OK: entry.ok, Availability: -1}
		if node == RunNode {
			stat.Name = "整体（按次判定）"
		}
		if entry.runs > 0 {
			stat.Availability = math.Round(float64(entry.ok)*10000/float64(entry.runs)) / 100
		}
		if len(entry.latencies) > 0 {
			sort.Float64s(entry.latencies)
			sum := 0.0
			for _, value := range entry.latencies {
				sum += value
			}
			stat.AvgMs = math.Round(sum/float64(len(entry.latencies))*100) / 100
			stat.P50Ms, stat.P95Ms, stat.P99Ms = percentile(entry.latencies, 0.5), percentile(entry.latencies, 0.95), percentile(entry.latencies, 0.99)
			stat.MaxMs = entry.latencies[len(entry.latencies)-1]
		}
		stats = append(stats, stat)
	}
	return stats
}
