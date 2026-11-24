package blackbox

import (
	"sort"
	"time"
)

// Summary is what a segment says in a few facts, for the alert evidence
// and the AI: the peaks, the first moment something was off, and the
// process whose memory grew the most.
type Summary struct {
	Points   int        `json:"points"`
	PeakCPU  *Peak      `json:"peakCpu,omitempty"`
	PeakMem  *Peak      `json:"peakMemory,omitempty"`
	FirstHot *time.Time `json:"firstHot,omitempty"`
	// Grower is the process with the largest rise in memory share across
	// the top lists, when one rose by at least GrowthFloor points.
	Grower *Growth `json:"grower,omitempty"`
	// Busiest is the process most often at the top by CPU.
	Busiest string `json:"busiest,omitempty"`
}

// Peak is a highest value and when it was read.
type Peak struct {
	Value float64   `json:"value"`
	At    time.Time `json:"at"`
}

// Growth is a process whose memory share rose.
type Growth struct {
	Name string  `json:"name"`
	From float64 `json:"from"`
	To   float64 `json:"to"`
}

// HotLevel is the percent of CPU or memory counted as "off".
const HotLevel = 90

// GrowthFloor is the smallest rise in memory share worth naming.
const GrowthFloor = 5

func Summarize(segment Segment) Summary {
	summary := Summary{Points: len(segment.Points)}
	for _, point := range segment.Points {
		at := time.Unix(int64(point[ColTime]), 0).UTC()
		if summary.PeakCPU == nil || point[ColCPU] > summary.PeakCPU.Value {
			summary.PeakCPU = &Peak{Value: point[ColCPU], At: at}
		}
		if summary.PeakMem == nil || point[ColMemory] > summary.PeakMem.Value {
			summary.PeakMem = &Peak{Value: point[ColMemory], At: at}
		}
		if summary.FirstHot == nil && (point[ColCPU] >= HotLevel || point[ColMemory] >= HotLevel) {
			hot := at
			summary.FirstHot = &hot
		}
	}
	first, last := map[string]float64{}, map[string]float64{}
	topCount := map[string]int{}
	for _, top := range segment.Tops {
		seen := map[string]float64{}
		for _, proc := range top.Procs {
			seen[proc.Name] += proc.Memory
		}
		for name, memory := range seen {
			if _, ok := first[name]; !ok {
				first[name] = memory
			}
			if memory > last[name] {
				last[name] = memory
			}
		}
		if len(top.Procs) > 0 {
			busiest := top.Procs[0]
			for _, proc := range top.Procs[1:] {
				if proc.CPU > busiest.CPU {
					busiest = proc
				}
			}
			topCount[busiest.Name]++
		}
	}
	names := make([]string, 0, len(first))
	for name := range first {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		rise := last[name] - first[name]
		if rise >= GrowthFloor && (summary.Grower == nil || rise > summary.Grower.To-summary.Grower.From) {
			summary.Grower = &Growth{Name: name, From: first[name], To: last[name]}
		}
	}
	best := 0
	for _, name := range sortedKeys(topCount) {
		if topCount[name] > best {
			best, summary.Busiest = topCount[name], name
		}
	}
	return summary
}

func sortedKeys(values map[string]int) []string {
	out := make([]string, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	sort.Strings(out)
	return out
}
