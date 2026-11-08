package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strconv"
	"sync"
	"time"
)

// TopHistory keeps the busiest processes and containers of each host over
// time (table monitoring_top), so a past spike can be traced to what caused
// it. Prometheus holds the host series; these rows are too many-labelled for it.
type TopHistory struct {
	db    *sql.DB
	now   func() time.Time
	once  sync.Once
	ready error

	mu      sync.Mutex
	last    map[string]time.Time
	cleaned time.Time
}

const (
	TopProcess   = "process"
	TopContainer = "container"

	topEvery     = time.Minute
	topKeep      = 10
	topRetention = 7 * 24 * time.Hour
)

// TopEntry is one process or container in one sample.
type TopEntry struct {
	Name   string
	Ident  string
	User   string
	CPU    float64
	Memory float64
}

// TopRank is how a process or container behaved over a window.
type TopRank struct {
	Name      string  `json:"name"`
	User      string  `json:"user,omitempty"`
	AvgCPU    float64 `json:"avgCpu"`
	MaxCPU    float64 `json:"maxCpu"`
	AvgMemory float64 `json:"avgMemory"`
	MaxMemory float64 `json:"maxMemory"`
	// Seen is the share of samples in the window it was among the busiest, 0 to 1.
	Seen float64 `json:"seen"`
	// PeakAt is when its CPU was highest, in unix seconds.
	PeakAt int64 `json:"peakAt"`
}

func NewTopHistory(db *sql.DB) *TopHistory {
	return &TopHistory{db: db, now: time.Now, last: map[string]time.Time{}}
}

func (h *TopHistory) ensure(ctx context.Context) error {
	if h == nil || h.db == nil {
		return errors.New("process history is unavailable")
	}
	h.once.Do(func() {
		_, h.ready = h.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS monitoring_top (host_id TEXT NOT NULL, kind TEXT NOT NULL, captured_at INTEGER NOT NULL, name TEXT NOT NULL, ident TEXT NOT NULL DEFAULT '', username TEXT NOT NULL DEFAULT '', cpu REAL NOT NULL, memory REAL NOT NULL)`)
		if h.ready == nil {
			_, h.ready = h.db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS monitoring_top_host ON monitoring_top (host_id, kind, captured_at)`)
		}
	})
	return h.ready
}

// Due reports whether a host's kind is due for a new record.
func (h *TopHistory) Due(hostID, kind string, every time.Duration) bool {
	if h == nil {
		return false
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	last, ok := h.last[kind+"|"+hostID]
	return !ok || h.now().Sub(last) >= every
}

// RecordSample keeps a sample's busiest processes, at most once a minute per host.
func (h *TopHistory) RecordSample(ctx context.Context, hostID string, sample Sample) error {
	if h == nil || len(sample.ProcessTop) == 0 || !h.Due(hostID, TopProcess, topEvery) {
		return nil
	}
	entries := make([]TopEntry, 0, len(sample.ProcessTop))
	for _, process := range sample.ProcessTop {
		if process.Name == "" {
			continue
		}
		entries = append(entries, TopEntry{Name: process.Name, Ident: strconv.Itoa(process.PID), User: process.User, CPU: process.CPU, Memory: process.Memory})
	}
	at := sample.CapturedAt
	if at.IsZero() {
		at = h.now()
	}
	return h.Record(ctx, hostID, TopProcess, at, entries)
}

// Record keeps the busiest entries of one moment.
func (h *TopHistory) Record(ctx context.Context, hostID, kind string, at time.Time, entries []TopEntry) error {
	if err := h.ensure(ctx); err != nil {
		return err
	}
	h.mu.Lock()
	h.last[kind+"|"+hostID] = h.now()
	clean := h.now().Sub(h.cleaned) >= time.Hour
	if clean {
		h.cleaned = h.now()
	}
	h.mu.Unlock()
	sorted := append([]TopEntry(nil), entries...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].CPU+sorted[i].Memory > sorted[j].CPU+sorted[j].Memory })
	if len(sorted) > topKeep {
		sorted = sorted[:topKeep]
	}
	stamp := at.UTC().Unix()
	for _, entry := range sorted {
		if _, err := h.db.ExecContext(ctx, `INSERT INTO monitoring_top (host_id,kind,captured_at,name,ident,username,cpu,memory) VALUES (?,?,?,?,?,?,?,?)`, hostID, kind, stamp, entry.Name, entry.Ident, entry.User, entry.CPU, entry.Memory); err != nil {
			return err
		}
	}
	if clean {
		_, err := h.db.ExecContext(ctx, `DELETE FROM monitoring_top WHERE captured_at < ?`, h.now().Add(-topRetention).UTC().Unix())
		return err
	}
	return nil
}

// Rank lists what was busiest on a host over [from, to], by "cpu" or "memory".
func (h *TopHistory) Rank(ctx context.Context, hostID, kind string, from, to time.Time, by string, limit int) ([]TopRank, int, error) {
	if err := h.ensure(ctx); err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > 50 {
		limit = 15
	}
	rows, err := h.db.QueryContext(ctx, `SELECT captured_at,name,username,cpu,memory FROM monitoring_top WHERE host_id=? AND kind=? AND captured_at>=? AND captured_at<=? ORDER BY captured_at`, hostID, kind, from.UTC().Unix(), to.UTC().Unix())
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	type sum struct {
		rank TopRank
		// Each moment's total: several processes of one name (php-fpm
		// workers) add up, for the averages and the peaks alike.
		moments map[int64]*[2]float64
	}
	byName := map[string]*sum{}
	moments := map[int64]bool{}
	for rows.Next() {
		var at int64
		var name, user string
		var cpu, memory float64
		if err := rows.Scan(&at, &name, &user, &cpu, &memory); err != nil {
			return nil, 0, err
		}
		moments[at] = true
		entry := byName[name]
		if entry == nil {
			entry = &sum{rank: TopRank{Name: name, User: user}, moments: map[int64]*[2]float64{}}
			byName[name] = entry
		}
		moment := entry.moments[at]
		if moment == nil {
			moment = &[2]float64{}
			entry.moments[at] = moment
		}
		moment[0] += cpu
		moment[1] += memory
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	out := make([]TopRank, 0, len(byName))
	for _, entry := range byName {
		// Averages are over the whole window: absent moments count as idle.
		total := float64(len(moments))
		var cpu, memory float64
		for at, moment := range entry.moments {
			cpu += moment[0]
			memory += moment[1]
			if moment[0] > entry.rank.MaxCPU || (moment[0] == entry.rank.MaxCPU && at > entry.rank.PeakAt) {
				entry.rank.MaxCPU, entry.rank.PeakAt = moment[0], at
			}
			entry.rank.MaxMemory = max(entry.rank.MaxMemory, moment[1])
		}
		entry.rank.MaxCPU, entry.rank.MaxMemory = round2(entry.rank.MaxCPU), round2(entry.rank.MaxMemory)
		entry.rank.AvgCPU = round2(cpu / total)
		entry.rank.AvgMemory = round2(memory / total)
		entry.rank.Seen = round2(float64(len(entry.moments)) / total)
		out = append(out, entry.rank)
	}
	sort.Slice(out, func(i, j int) bool {
		if by == "memory" {
			if out[i].AvgMemory != out[j].AvgMemory {
				return out[i].AvgMemory > out[j].AvgMemory
			}
		} else if out[i].AvgCPU != out[j].AvgCPU {
			return out[i].AvgCPU > out[j].AvgCPU
		}
		return out[i].Name < out[j].Name
	})
	if len(out) > limit {
		out = out[:limit]
	}
	return out, len(moments), nil
}

func round2(value float64) float64 { return float64(int64(value*100+0.5)) / 100 }

const (
	containerEvery   = 5 * time.Minute
	containerBackoff = 6 * time.Hour
)

// StartContainers records each host's busiest containers every five minutes.
// A host without Docker, or one that fails, is left alone for six hours.
func (h *TopHistory) StartContainers(ctx context.Context, list func() ([]string, error), sample func(context.Context, string) ([]TopEntry, error)) {
	if h == nil || list == nil || sample == nil {
		return
	}
	skip := map[string]time.Time{}
	go func() {
		ticker := time.NewTicker(containerEvery)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			}
			hostIDs, err := list()
			if err != nil {
				continue
			}
			for _, hostID := range hostIDs {
				if ctx.Err() != nil {
					return
				}
				if until, ok := skip[hostID]; ok && h.now().Before(until) {
					continue
				}
				hostCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
				entries, err := sample(hostCtx, hostID)
				if err == nil {
					err = h.Record(hostCtx, hostID, TopContainer, h.now(), entries)
				}
				cancel()
				if err != nil || len(entries) == 0 {
					skip[hostID] = h.now().Add(containerBackoff)
				}
			}
		}
	}()
}

// TopPoint is one moment of a process's history: its processes of that
// name added up.
type TopPoint struct {
	At     int64   `json:"at"`
	CPU    float64 `json:"cpu"`
	Memory float64 `json:"memory"`
	Count  int     `json:"count"`
}

// Trend is the history of one process name over [from, to]. Only moments
// when it was among the busiest were kept, so gaps mean it was quiet.
func (h *TopHistory) Trend(ctx context.Context, hostID, kind, name string, from, to time.Time) ([]TopPoint, error) {
	if err := h.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := h.db.QueryContext(ctx, `SELECT captured_at, SUM(cpu), SUM(memory), COUNT(*) FROM monitoring_top WHERE host_id=? AND kind=? AND name=? AND captured_at>=? AND captured_at<=? GROUP BY captured_at ORDER BY captured_at LIMIT 20000`, hostID, kind, name, from.UTC().Unix(), to.UTC().Unix())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := []TopPoint{}
	for rows.Next() {
		var point TopPoint
		if err := rows.Scan(&point.At, &point.CPU, &point.Memory, &point.Count); err != nil {
			return nil, err
		}
		points = append(points, point)
	}
	return points, rows.Err()
}
