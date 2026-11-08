package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"sync"
	"time"
)

// Rollup keeps an hourly average and peak of each host's main series for
// longer than Prometheus does (table monitoring_rollup), for 90-day and
// one-year views and capacity planning.
type Rollup struct {
	db    *sql.DB
	now   func() time.Time
	once  sync.Once
	ready error

	mu      sync.Mutex
	open    map[string]*rollupHour
	cleaned time.Time
}

const rollupRetention = 400 * 24 * time.Hour

// LongTermMetrics are the series kept, in column order.
var LongTermMetrics = []struct{ ID, Unit, Title, TitleZh string }{
	{"cpu", "percent", "CPU usage", "CPU 使用率"},
	{"memory", "percent", "Memory usage", "内存使用率"},
	{"disk", "percent", "Fullest disk", "磁盘使用率（最满分区）"},
	{"receive", "bytesPerSecond", "Network in", "网络接收"},
	{"transmit", "bytesPerSecond", "Network out", "网络发送"},
	{"io", "bytesPerSecond", "Disk read + write", "磁盘读写"},
	{"load", "count", "Load (1 min)", "负载（1 分钟）"},
}

var rollupColumns = []string{"cpu", "mem", "disk", "rx", "tx", "io", "load"}

type rollupHour struct {
	hour    int64
	samples int
	sum     [7]float64
	peak    [7]float64
}

func NewRollup(db *sql.DB) *Rollup {
	return &Rollup{db: db, now: time.Now, open: map[string]*rollupHour{}}
}

func (r *Rollup) ensure(ctx context.Context) error {
	if r == nil || r.db == nil {
		return errors.New("long-term history is unavailable")
	}
	r.once.Do(func() {
		columns := ""
		for _, name := range rollupColumns {
			columns += ", " + name + "_avg REAL NOT NULL, " + name + "_max REAL NOT NULL"
		}
		_, r.ready = r.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS monitoring_rollup (host_id TEXT NOT NULL, hour INTEGER NOT NULL, samples INTEGER NOT NULL`+columns+`, PRIMARY KEY (host_id, hour))`)
	})
	return r.ready
}

func sampleValues(sample Sample) [7]float64 {
	disk, read, write, receive, transmit := summaryValues(sample)
	return [7]float64{sample.CPU.Usage, sample.Memory.Usage, disk, receive, transmit, read + write, sample.Load.One}
}

// Add counts a sample into its hour; a finished hour is written out.
func (r *Rollup) Add(ctx context.Context, hostID string, sample Sample) error {
	if r == nil {
		return nil
	}
	at := sample.CapturedAt
	if at.IsZero() {
		at = r.now()
	}
	hour := at.UTC().Unix() / 3600 * 3600
	values := sampleValues(sample)
	r.mu.Lock()
	current := r.open[hostID]
	var done *rollupHour
	if current != nil && current.hour != hour {
		if hour < current.hour {
			// A late sample from a finished hour is dropped.
			r.mu.Unlock()
			return nil
		}
		done, current = current, nil
	}
	if current == nil {
		current = &rollupHour{hour: hour}
		r.open[hostID] = current
	}
	current.samples++
	for index, value := range values {
		current.sum[index] += value
		if value > current.peak[index] {
			current.peak[index] = value
		}
	}
	r.mu.Unlock()
	if done == nil {
		return nil
	}
	return r.write(ctx, hostID, done)
}

// write merges an hour into what is stored, so a restart mid-hour adds up.
func (r *Rollup) write(ctx context.Context, hostID string, hour *rollupHour) error {
	if err := r.ensure(ctx); err != nil {
		return err
	}
	stored, err := r.read(ctx, `WHERE host_id=? AND hour=?`, hostID, hour.hour)
	if err != nil {
		return err
	}
	if len(stored) == 1 {
		old := stored[0]
		for index := range hour.sum {
			hour.sum[index] += old.sum[index]
			if old.peak[index] > hour.peak[index] {
				hour.peak[index] = old.peak[index]
			}
		}
		hour.samples += old.samples
		if _, err := r.db.ExecContext(ctx, `DELETE FROM monitoring_rollup WHERE host_id=? AND hour=?`, hostID, hour.hour); err != nil {
			return err
		}
	}
	columns, marks := "host_id,hour,samples", "?,?,?"
	args := []any{hostID, hour.hour, hour.samples}
	for index, name := range rollupColumns {
		columns += "," + name + "_avg," + name + "_max"
		marks += ",?,?"
		args = append(args, hour.sum[index]/float64(hour.samples), hour.peak[index])
	}
	if _, err := r.db.ExecContext(ctx, `INSERT INTO monitoring_rollup (`+columns+`) VALUES (`+marks+`)`, args...); err != nil {
		return err
	}
	r.mu.Lock()
	clean := r.now().Sub(r.cleaned) >= 24*time.Hour
	if clean {
		r.cleaned = r.now()
	}
	r.mu.Unlock()
	if clean {
		_, err = r.db.ExecContext(ctx, `DELETE FROM monitoring_rollup WHERE hour < ?`, r.now().Add(-rollupRetention).UTC().Unix())
	}
	return err
}

func (r *Rollup) read(ctx context.Context, where string, args ...any) ([]rollupHour, error) {
	columns := "hour,samples"
	for _, name := range rollupColumns {
		columns += "," + name + "_avg," + name + "_max"
	}
	rows, err := r.db.QueryContext(ctx, `SELECT `+columns+` FROM monitoring_rollup `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []rollupHour{}
	for rows.Next() {
		var hour rollupHour
		var avg [7]float64
		targets := []any{&hour.hour, &hour.samples}
		for index := range rollupColumns {
			targets = append(targets, &avg[index], &hour.peak[index])
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		for index := range avg {
			hour.sum[index] = avg[index] * float64(hour.samples)
		}
		out = append(out, hour)
	}
	return out, rows.Err()
}

// LongTermSeries is one metric over a long window: [time, average, peak] points.
type LongTermSeries struct {
	Metric  string      `json:"metric"`
	Unit    string      `json:"unit"`
	Title   string      `json:"title"`
	TitleZh string      `json:"titleZh"`
	Points  [][]float64 `json:"points"`
}

// Series reads [from, to] in buckets of step seconds (a multiple of an hour).
func (r *Rollup) Series(ctx context.Context, hostID string, from, to time.Time, step int64) ([]LongTermSeries, error) {
	if err := r.ensure(ctx); err != nil {
		return nil, err
	}
	if step < 3600 {
		step = 3600
	}
	step = step / 3600 * 3600
	hours, err := r.read(ctx, `WHERE host_id=? AND hour>=? AND hour<=? ORDER BY hour`, hostID, from.UTC().Unix()/3600*3600, to.UTC().Unix())
	if err != nil {
		return nil, err
	}
	// The hour still being counted is shown too.
	r.mu.Lock()
	if current := r.open[hostID]; current != nil && current.hour >= from.Unix()/3600*3600 && current.hour <= to.Unix() {
		hours = append(hours, *current)
	}
	r.mu.Unlock()
	buckets := map[int64]*rollupHour{}
	for _, hour := range hours {
		key := hour.hour / step * step
		bucket := buckets[key]
		if bucket == nil {
			bucket = &rollupHour{hour: key}
			buckets[key] = bucket
		}
		bucket.samples += hour.samples
		for index := range hour.sum {
			bucket.sum[index] += hour.sum[index]
			if hour.peak[index] > bucket.peak[index] {
				bucket.peak[index] = hour.peak[index]
			}
		}
	}
	keys := make([]int64, 0, len(buckets))
	for key := range buckets {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
	out := make([]LongTermSeries, len(LongTermMetrics))
	for index, metric := range LongTermMetrics {
		out[index] = LongTermSeries{Metric: metric.ID, Unit: metric.Unit, Title: metric.Title, TitleZh: metric.TitleZh, Points: make([][]float64, 0, len(keys))}
		for _, key := range keys {
			bucket := buckets[key]
			if bucket.samples == 0 {
				continue
			}
			out[index].Points = append(out[index].Points, []float64{float64(key), round2(bucket.sum[index] / float64(bucket.samples)), round2(bucket.peak[index])})
		}
	}
	return out, nil
}
