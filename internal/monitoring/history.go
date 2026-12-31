package monitoring

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Collector is the normalized current-sample boundary shared by Direct and future Agent collectors.
type Collector interface {
	Collect(context.Context, hosts.User, string) (Sample, error)
}

// AlertSink is called after a successful normalized sample. Keeping this
// interface in monitoring avoids a package cycle while ensuring alert
// evaluation remains server-side rather than browser-timer driven.
type AlertSink interface {
	Evaluate(context.Context, hosts.User, string, Sample) error
}

type HistoryRange struct {
	Name     string
	Duration time.Duration
	Bucket   time.Duration
}

type HistoryPoint struct {
	CapturedAt      time.Time `json:"capturedAt"`
	CPU             Metric    `json:"cpu"`
	Memory          Metric    `json:"memory"`
	DiskUsage       Metric    `json:"diskUsage"`
	DiskIORead      Metric    `json:"diskIORead"`
	DiskIOWrite     Metric    `json:"diskIOWrite"`
	NetworkReceive  Metric    `json:"networkReceive"`
	NetworkTransmit Metric    `json:"networkTransmit"`
	Load            Metric    `json:"load"`
	ProcessCount    Metric    `json:"processCount"`
}

type Metric struct {
	Average float64 `json:"avg"`
	Minimum float64 `json:"min"`
	Maximum float64 `json:"max"`
}

type HistoryRepository interface {
	Save(context.Context, string, Sample) error
	History(context.Context, string, HistoryRange, time.Time) ([]HistoryPoint, error)
}

// Service makes Current and History consume exactly one normalized MonitoringSample model.
type Service struct {
	Collector Collector
	HistoryDB HistoryRepository
	// Top keeps each host's busiest processes over time; optional.
	Top *TopHistory
	// Rollup keeps hourly averages for long views; optional.
	Rollup        *Rollup
	Alerts        AlertSink
	Hosts         HostReader
	Now           func() time.Time
	mu            sync.Mutex
	samplerCancel context.CancelFunc
	samplerDone   chan struct{}
	cores         map[string]int
}

// Cores is the CPU core count of a host's latest sample, or 0 before the
// first sample.
func (s *Service) Cores(hostID string) int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cores[hostID]
}

const samplerConcurrency = 8

func NewService(collector Collector, history HistoryRepository) *Service {
	return &Service{Collector: collector, HistoryDB: history, Now: time.Now}
}

// StartSampler continuously refreshes the process-local telemetry registry
// through the same Current path used by the API. It keeps Direct SSH and
// Agent hosts on one bounded sampling cadence so Prometheus remains the only
// historical authority while the panel still receives fresh samples when no
// browser is open.
func (s *Service) StartSampler(ctx context.Context, user hosts.User, interval time.Duration) {
	if s == nil || s.Hosts == nil || s.Collector == nil {
		return
	}
	if interval <= 0 {
		interval = 15 * time.Second
	}
	s.StopSampler()
	samplerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	s.mu.Lock()
	s.samplerCancel, s.samplerDone = cancel, done
	s.mu.Unlock()
	go func() {
		defer close(done)
		run := func() {
			visible, err := s.Hosts.AccessibleHosts(user)
			if err != nil {
				return
			}
			// Hosts are sampled concurrently (bounded) so one slow or
			// unreachable host cannot delay every other host's sample.
			slots := make(chan struct{}, samplerConcurrency)
			var wg sync.WaitGroup
			for _, host := range visible {
				if samplerCtx.Err() != nil {
					break
				}
				slots <- struct{}{}
				wg.Add(1)
				go func(hostID string) {
					defer wg.Done()
					defer func() { <-slots }()
					hostCtx, cancel := context.WithTimeout(samplerCtx, interval+5*time.Second)
					defer cancel()
					_, _ = s.Current(hostCtx, user, hostID)
				}(host.ID)
			}
			wg.Wait()
		}
		run()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-samplerCtx.Done():
				return
			case <-ticker.C:
				run()
			}
		}
	}()
}

func (s *Service) StopSampler() {
	if s == nil {
		return
	}
	s.mu.Lock()
	cancel, done := s.samplerCancel, s.samplerDone
	s.samplerCancel, s.samplerDone = nil, nil
	s.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	if done != nil {
		<-done
	}
}

// Collect keeps the existing web collector seam while delegating to the transactional Current path.
func (s *Service) Collect(ctx context.Context, user hosts.User, hostID string) (Sample, error) {
	return s.Current(ctx, user, hostID)
}

// Snapshot reads a normalized sample for incidental context, without
// treating an assistant request as a scheduled monitoring observation.
func (s *Service) Snapshot(ctx context.Context, user hosts.User, hostID string) (Sample, error) {
	if s == nil || s.Collector == nil {
		return Sample{}, errors.New("monitoring service is not configured")
	}
	sample, err := s.Collector.Collect(ctx, user, hostID)
	if err != nil {
		return Sample{}, err
	}
	sample.Disk = HostDisks(sample.Disk)
	return sample, nil
}

func (s *Service) Current(ctx context.Context, user hosts.User, hostID string) (Sample, error) {
	sample, err := s.Snapshot(ctx, user, hostID)
	if err != nil {
		return Sample{}, err
	}
	if sample.CPU.Cores > 0 {
		s.mu.Lock()
		if s.cores == nil {
			s.cores = map[string]int{}
		}
		s.cores[hostID] = sample.CPU.Cores
		s.mu.Unlock()
	}
	if s.HistoryDB != nil {
		if err := s.HistoryDB.Save(ctx, hostID, sample); err != nil {
			return Sample{}, fmt.Errorf("persist monitoring sample: %w", err)
		}
	}
	if s.Top != nil {
		if err := s.Top.RecordSample(ctx, hostID, sample); err != nil {
			logAlertFailure(hostID, fmt.Errorf("process history: %w", err))
		}
	}
	if s.Rollup != nil {
		if err := s.Rollup.Add(ctx, hostID, sample); err != nil {
			logAlertFailure(hostID, fmt.Errorf("long-term history: %w", err))
		}
	}
	// Alerts are a side effect of reading a sample; a failure there is logged
	// and must never stop the monitoring view from showing the host.
	if s.Alerts != nil {
		if err := s.Alerts.Evaluate(ctx, user, hostID, sample); err != nil {
			logAlertFailure(hostID, fmt.Errorf("evaluate alerts: %w", err))
		}
	}
	return sample, nil
}

func (s *Service) History(ctx context.Context, hostID, rawRange string) ([]HistoryPoint, error) {
	if s == nil || s.HistoryDB == nil {
		return nil, errors.New("monitoring history is not configured")
	}
	now := time.Now()
	if s.Now != nil {
		now = s.Now()
	}
	return s.HistoryDB.History(ctx, hostID, ParseHistoryRange(rawRange), now)
}

func ParseHistoryRange(value string) HistoryRange {
	switch value {
	case "1h":
		return HistoryRange{Name: value, Duration: time.Hour, Bucket: 5 * time.Minute}
	case "15m":
		return HistoryRange{Name: value, Duration: 15 * time.Minute, Bucket: time.Minute}
	case "6h":
		return HistoryRange{Name: value, Duration: 6 * time.Hour, Bucket: 15 * time.Minute}
	case "24h":
		return HistoryRange{Name: value, Duration: 24 * time.Hour, Bucket: time.Hour}
	case "7d":
		return HistoryRange{Name: value, Duration: 7 * 24 * time.Hour, Bucket: 6 * time.Hour}
	case "30d":
		// Keep the response bounded (~60 points) while retaining enough detail
		// for capacity and incident review over a month.
		return HistoryRange{Name: value, Duration: 30 * 24 * time.Hour, Bucket: 12 * time.Hour}
	default:
		return HistoryRange{Name: "1h", Duration: time.Hour, Bucket: 5 * time.Minute}
	}
}

type SQLiteHistoryRepository struct {
	database      *sql.DB
	RetentionDays func() int
	pruneMu       sync.Mutex
	lastPruned    time.Time
}

type RetentionSummary struct {
	RetentionDays int   `json:"retentionDays"`
	Rows          int64 `json:"rows"`
	OldestUnix    int64 `json:"oldestUnix"`
}

func NewSQLiteHistoryRepository(database *sql.DB) *SQLiteHistoryRepository {
	return &SQLiteHistoryRepository{database: database}
}

// RetentionSummary reports the effective cleanup policy and current storage
// footprint without mutating samples. It is used by diagnostics and long-run
// acceptance checks to prove that configured retention is actually applied.
func (r *SQLiteHistoryRepository) RetentionSummary(ctx context.Context) (RetentionSummary, error) {
	if r == nil || r.database == nil {
		return RetentionSummary{}, errors.New("monitoring history database is not configured")
	}
	retentionDays := int(r.retentionDuration() / (24 * time.Hour))
	var rows, oldest sql.NullInt64
	if err := r.database.QueryRowContext(ctx, `SELECT COUNT(*), MIN(captured_at) FROM monitoring_samples`).Scan(&rows, &oldest); err != nil {
		return RetentionSummary{}, err
	}
	return RetentionSummary{RetentionDays: retentionDays, Rows: rows.Int64, OldestUnix: oldest.Int64}, nil
}

func (r *SQLiteHistoryRepository) retentionDuration() time.Duration {
	days := 15
	if r != nil && r.RetentionDays != nil {
		candidate := r.RetentionDays()
		if candidate >= 1 && candidate <= 90 {
			days = candidate
		}
	}
	return time.Duration(days) * 24 * time.Hour
}

func (r *SQLiteHistoryRepository) Save(ctx context.Context, hostID string, sample Sample) error {
	if r == nil || r.database == nil {
		return errors.New("monitoring history database is not configured")
	}
	diskUsage, diskRead, diskWrite, networkReceive, networkTransmit := summaryValues(sample)
	_, err := r.database.ExecContext(ctx, `INSERT INTO monitoring_samples (host_id,captured_at,cpu_usage,memory_usage,disk_usage,disk_io_read,disk_io_write,network_receive,network_transmit,load_one,process_count) VALUES (?,?,?,?,?,?,?,?,?,?,?) ON CONFLICT(host_id,captured_at) DO UPDATE SET cpu_usage=excluded.cpu_usage,memory_usage=excluded.memory_usage,disk_usage=excluded.disk_usage,disk_io_read=excluded.disk_io_read,disk_io_write=excluded.disk_io_write,network_receive=excluded.network_receive,network_transmit=excluded.network_transmit,load_one=excluded.load_one,process_count=excluded.process_count`, hostID, sample.CapturedAt.UTC().Unix(), sample.CPU.Usage, sample.Memory.Usage, diskUsage, diskRead, diskWrite, networkReceive, networkTransmit, sample.Load.One, sample.ProcessCount)
	if err != nil {
		return err
	}
	shouldPrune := false
	pruneAt := sample.CapturedAt.UTC()
	if pruneAt.IsZero() {
		pruneAt = time.Now().UTC()
	}
	r.pruneMu.Lock()
	if r.lastPruned.IsZero() || pruneAt.Sub(r.lastPruned) >= 5*time.Minute {
		r.lastPruned = pruneAt
		shouldPrune = true
	}
	r.pruneMu.Unlock()
	if !shouldPrune {
		return nil
	}
	_, err = r.database.ExecContext(ctx, "DELETE FROM monitoring_samples WHERE captured_at < ?", sample.CapturedAt.UTC().Add(-r.retentionDuration()).Unix())
	return err
}

func (r *SQLiteHistoryRepository) History(ctx context.Context, hostID string, rangeValue HistoryRange, now time.Time) ([]HistoryPoint, error) {
	if r == nil || r.database == nil {
		return nil, errors.New("monitoring history database is not configured")
	}
	bucket := int64(rangeValue.Bucket.Seconds())
	from := now.Add(-rangeValue.Duration).UTC().Unix()
	rows, err := r.database.QueryContext(ctx, `SELECT (captured_at / ?) * ? AS bucket, AVG(cpu_usage), MIN(cpu_usage), MAX(cpu_usage), AVG(memory_usage), MIN(memory_usage), MAX(memory_usage), AVG(disk_usage), MIN(disk_usage), MAX(disk_usage), AVG(disk_io_read), MIN(disk_io_read), MAX(disk_io_read), AVG(disk_io_write), MIN(disk_io_write), MAX(disk_io_write), AVG(network_receive), MIN(network_receive), MAX(network_receive), AVG(network_transmit), MIN(network_transmit), MAX(network_transmit), AVG(load_one), MIN(load_one), MAX(load_one), AVG(process_count), MIN(process_count), MAX(process_count) FROM monitoring_samples WHERE host_id=? AND captured_at>=? GROUP BY bucket ORDER BY bucket`, bucket, bucket, hostID, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	points := []HistoryPoint{}
	for rows.Next() {
		var point HistoryPoint
		var captured int64
		if err := rows.Scan(&captured, &point.CPU.Average, &point.CPU.Minimum, &point.CPU.Maximum, &point.Memory.Average, &point.Memory.Minimum, &point.Memory.Maximum, &point.DiskUsage.Average, &point.DiskUsage.Minimum, &point.DiskUsage.Maximum, &point.DiskIORead.Average, &point.DiskIORead.Minimum, &point.DiskIORead.Maximum, &point.DiskIOWrite.Average, &point.DiskIOWrite.Minimum, &point.DiskIOWrite.Maximum, &point.NetworkReceive.Average, &point.NetworkReceive.Minimum, &point.NetworkReceive.Maximum, &point.NetworkTransmit.Average, &point.NetworkTransmit.Minimum, &point.NetworkTransmit.Maximum, &point.Load.Average, &point.Load.Minimum, &point.Load.Maximum, &point.ProcessCount.Average, &point.ProcessCount.Minimum, &point.ProcessCount.Maximum); err != nil {
			return nil, err
		}
		point.CapturedAt = time.Unix(captured, 0).UTC()
		points = append(points, point)
	}
	return points, rows.Err()
}

func summaryValues(sample Sample) (float64, float64, float64, float64, float64) {
	var diskUsage, diskRead, diskWrite, receive, transmit float64
	for _, disk := range sample.Disk {
		if disk.Usage > diskUsage {
			diskUsage = disk.Usage
		}
	}
	for _, item := range sample.DiskIO {
		diskRead += item.ReadRateBytes
		diskWrite += item.WriteRateBytes
	}
	for _, item := range sample.Network {
		receive += item.ReceiveRateBytes
		transmit += item.TransmitRateBytes
	}
	return diskUsage, diskRead, diskWrite, receive, transmit
}

var alertFailures = struct {
	sync.Mutex
	last map[string]time.Time
}{last: map[string]time.Time{}}

// logAlertFailure reports an alert evaluation error at most every ten
// minutes per host; the views poll every few seconds.
func logAlertFailure(hostID string, err error) {
	alertFailures.Lock()
	quiet := time.Since(alertFailures.last[hostID]) < 10*time.Minute
	if !quiet {
		alertFailures.last[hostID] = time.Now()
	}
	alertFailures.Unlock()
	if !quiet {
		log.Printf("monitoring: %s: %v", hostID, err)
	}
}
