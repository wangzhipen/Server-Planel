package monitoring

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
)

type historyCollector struct{ sample Sample }

func (c historyCollector) Collect(context.Context, hosts.User, string) (Sample, error) {
	return c.sample, nil
}

type sampleCounts struct {
	HistoryRepository
	saves, evaluations int
}

func (s *sampleCounts) Save(context.Context, string, Sample) error {
	s.saves++
	return nil
}

func (s *sampleCounts) Evaluate(context.Context, hosts.User, string, Sample) error {
	s.evaluations++
	return nil
}

func TestMonitoringSnapshotDoesNotRecordOrEvaluate(t *testing.T) {
	counts := new(sampleCounts)
	service := NewService(historyCollector{sample: Sample{CPU: CPUSample{Cores: 8, Usage: 22}}}, counts)
	service.Alerts = counts
	ctx := context.Background()
	user := hosts.User{ID: "user-1"}
	sample, err := service.Snapshot(ctx, user, "h1")
	if err != nil || sample.CPU.Usage != 22 || counts.saves != 0 || counts.evaluations != 0 || service.Cores("h1") != 0 {
		t.Fatalf("unexpected preview: %v %v %+v", err, sample.CPU, counts)
	}
	if _, err := service.Collect(ctx, user, "h1"); err != nil || counts.saves != 1 || counts.evaluations != 1 || service.Cores("h1") != 8 {
		t.Fatalf("actual monitoring lost side effects: %v %+v", err, counts)
	}
}

func TestHistoryRepositoryAggregatesPersistedSamples(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(`CREATE TABLE monitoring_samples (host_id TEXT NOT NULL,captured_at INTEGER NOT NULL,cpu_usage REAL NOT NULL,memory_usage REAL NOT NULL,disk_usage REAL NOT NULL,disk_io_read REAL NOT NULL,disk_io_write REAL NOT NULL,network_receive REAL NOT NULL,network_transmit REAL NOT NULL,load_one REAL NOT NULL,process_count INTEGER NOT NULL, PRIMARY KEY(host_id,captured_at))`); err != nil {
		t.Fatal(err)
	}
	repository := NewSQLiteHistoryRepository(database)
	first := Sample{CapturedAt: time.Date(2026, 8, 15, 8, 1, 0, 0, time.UTC), CPU: CPUSample{Usage: 10}, Memory: MemorySample{Usage: 40}, Disk: []DiskSample{{Usage: 50}}, Network: []NetworkSample{{ReceiveRateBytes: 3, TransmitRateBytes: 4}}, Load: LoadSample{One: 1}, ProcessCount: 10}
	second := first
	second.CapturedAt = first.CapturedAt.Add(time.Minute)
	second.CPU.Usage = 30
	second.Memory.Usage = 60
	second.Disk[0].Usage = 70
	second.ProcessCount = 20
	if err = repository.Save(context.Background(), "host-a", first); err != nil {
		t.Fatal(err)
	}
	if err = repository.Save(context.Background(), "host-a", second); err != nil {
		t.Fatal(err)
	}
	if err = repository.Save(context.Background(), "host-a", second); err != nil {
		t.Fatalf("same-second refresh must update rather than fail: %v", err)
	}
	points, err := repository.History(context.Background(), "host-a", ParseHistoryRange("1h"), time.Date(2026, 8, 15, 8, 30, 0, 0, time.UTC))
	if err != nil || len(points) != 1 {
		t.Fatalf("history = %#v, %v", points, err)
	}
	if points[0].CPU.Average != 20 || points[0].CPU.Minimum != 10 || points[0].CPU.Maximum != 30 || points[0].ProcessCount.Maximum != 20 {
		t.Fatalf("aggregated point = %#v", points[0])
	}
}

func TestHistoryRepositoryExpiresSamplesOlderThanFifteenDays(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(`CREATE TABLE monitoring_samples (host_id TEXT NOT NULL,captured_at INTEGER NOT NULL,cpu_usage REAL NOT NULL,memory_usage REAL NOT NULL,disk_usage REAL NOT NULL,disk_io_read REAL NOT NULL,disk_io_write REAL NOT NULL,network_receive REAL NOT NULL,network_transmit REAL NOT NULL,load_one REAL NOT NULL,process_count INTEGER NOT NULL, PRIMARY KEY(host_id,captured_at))`); err != nil {
		t.Fatal(err)
	}
	repository := NewSQLiteHistoryRepository(database)
	now := time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC)
	if err = repository.Save(context.Background(), "host-a", Sample{CapturedAt: now.Add(-16 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err = repository.Save(context.Background(), "host-a", Sample{CapturedAt: now}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = database.QueryRow("SELECT COUNT(*) FROM monitoring_samples").Scan(&count); err != nil || count != 1 {
		t.Fatalf("retained samples = %d, %v", count, err)
	}
}

func TestHistoryRepositoryUsesConfiguredRetention(t *testing.T) {
	database, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	if _, err = database.Exec(`CREATE TABLE monitoring_samples (host_id TEXT NOT NULL,captured_at INTEGER NOT NULL,cpu_usage REAL NOT NULL,memory_usage REAL NOT NULL,disk_usage REAL NOT NULL,disk_io_read REAL NOT NULL,disk_io_write REAL NOT NULL,network_receive REAL NOT NULL,network_transmit REAL NOT NULL,load_one REAL NOT NULL,process_count INTEGER NOT NULL, PRIMARY KEY(host_id,captured_at))`); err != nil {
		t.Fatal(err)
	}
	repository := NewSQLiteHistoryRepository(database)
	repository.RetentionDays = func() int { return 7 }
	now := time.Date(2026, 8, 15, 12, 0, 0, 0, time.UTC)
	if err = repository.Save(context.Background(), "host-a", Sample{CapturedAt: now.Add(-8 * 24 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err = repository.Save(context.Background(), "host-a", Sample{CapturedAt: now}); err != nil {
		t.Fatal(err)
	}
	var count int
	if err = database.QueryRow("SELECT COUNT(*) FROM monitoring_samples").Scan(&count); err != nil || count != 1 {
		t.Fatalf("configured retention did not expire old sample: count=%d err=%v", count, err)
	}
}

func TestParseHistoryRangeUsesSupportedRanges(t *testing.T) {
	if got := ParseHistoryRange("15m"); got.Duration != 15*time.Minute || got.Bucket != time.Minute {
		t.Fatalf("15m range = %#v", got)
	}
	if got := ParseHistoryRange("7d"); got.Duration != 7*24*time.Hour || got.Bucket != 6*time.Hour {
		t.Fatalf("range = %#v", got)
	}
	if got := ParseHistoryRange("invalid"); got.Name != "1h" {
		t.Fatalf("fallback = %#v", got)
	}
}
