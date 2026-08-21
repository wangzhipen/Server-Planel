package healthcheck

import (
	"context"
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
