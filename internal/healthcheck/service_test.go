package healthcheck

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/monitoring"
)

type fakeHosts struct{}

func (fakeHosts) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	return hosts.Host{ID: id}, nil
}

type fakeMonitor struct{}

func (fakeMonitor) Collect(context.Context, hosts.User, string) (monitoring.Sample, error) {
	return monitoring.Sample{CPU: monitoring.CPUSample{Usage: 82}, Memory: monitoring.MemorySample{Usage: 20}, ProcessCount: 5, CapturedAt: time.Now()}, nil
}

type fakeStore struct{ check Check }

func (s *fakeStore) Create(_ context.Context, check Check) error { s.check = check; return nil }
func (s *fakeStore) Get(context.Context, string) (Check, error)  { return s.check, nil }
func (s *fakeStore) List(context.Context, string, string, int) ([]Check, error) {
	return []Check{s.check}, nil
}
func TestRunPersistsScoreAndItems(t *testing.T) {
	store := &fakeStore{}
	service := NewService(fakeHosts{}, fakeMonitor{}, store)
	result, err := service.Run(context.Background(), hosts.User{ID: "u", Role: "member"}, "h")
	if err != nil {
		t.Fatal(err)
	}
	if result.Status != Warning || result.Score >= 100 || len(store.check.Items) < 6 {
		t.Fatalf("unexpected check: %+v", result)
	}
	seenLoad := false
	for _, item := range result.Items {
		if item.Metric == "load" {
			seenLoad = true
		}
	}
	if !seenLoad {
		t.Fatal("health check omitted load metric")
	}
}

type schedulerHosts struct {
	mu  sync.Mutex
	ids []string
}

func (h *schedulerHosts) AuthorizeHost(_ hosts.User, id string) (hosts.Host, error) {
	return hosts.Host{ID: id, Enabled: true}, nil
}
func (h *schedulerHosts) AccessibleHosts(hosts.User) ([]hosts.Host, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	items := make([]hosts.Host, 0, len(h.ids))
	for _, id := range h.ids {
		items = append(items, hosts.Host{ID: id, Enabled: true})
	}
	return items, nil
}
func (h *schedulerHosts) set(ids ...string) {
	h.mu.Lock()
	h.ids = append([]string(nil), ids...)
	h.mu.Unlock()
}

type schedulerStore struct {
	mu    sync.Mutex
	items []Check
}

func (s *schedulerStore) Create(_ context.Context, check Check) error {
	s.mu.Lock()
	s.items = append(s.items, check)
	s.mu.Unlock()
	return nil
}
func (s *schedulerStore) Get(context.Context, string) (Check, error) { return Check{}, nil }
func (s *schedulerStore) List(context.Context, string, string, int) ([]Check, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]Check(nil), s.items...), nil
}
func (s *schedulerStore) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.items)
}

func TestSchedulerRefreshesHostsAndStops(t *testing.T) {
	hostsRepo := &schedulerHosts{}
	hostsRepo.set("h1")
	store := &schedulerStore{}
	service := NewService(hostsRepo, fakeMonitor{}, store)
	service.StartScheduler(context.Background(), hosts.User{ID: "scheduler", Role: "admin"}, nil, 10*time.Millisecond)
	deadline := time.Now().Add(time.Second)
	for store.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if store.count() == 0 {
		t.Fatal("scheduler did not run initial host")
	}
	hostsRepo.set("h1", "h2")
	deadline = time.Now().Add(time.Second)
	for store.count() < 2 && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	if store.count() < 2 {
		t.Fatal("scheduler did not refresh host list")
	}
	service.StopScheduler()
	count := store.count()
	time.Sleep(40 * time.Millisecond)
	if store.count() != count {
		t.Fatalf("scheduler continued after stop: before=%d after=%d", count, store.count())
	}
}

func TestHealthProcessAndServiceSignalsRecover(t *testing.T) {
	now := time.Date(2026, 8, 21, 12, 0, 0, 0, time.UTC)
	degraded := evaluate("u", "h", monitoring.Sample{CapturedAt: now, ProcessCount: 0, ProcessStatus: "critical", ServiceStatus: "offline"}, now)
	if degraded.Status != Critical || degraded.Score != 50 {
		t.Fatalf("degraded health = %+v", degraded)
	}
	recovered := evaluate("u", "h", monitoring.Sample{CapturedAt: now, ProcessCount: 12, ProcessStatus: "healthy", ServiceStatus: "online"}, now)
	if recovered.Status != Normal || recovered.Score != 100 {
		t.Fatalf("recovered health = %+v", recovered)
	}
}
