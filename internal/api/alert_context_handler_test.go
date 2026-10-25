package api

import (
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

func TestCorrelateBuildsTimeline(t *testing.T) {
	start := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
	resolved := start.Add(20 * time.Minute)
	event := alerthub.Event{ID: "e1", Title: "CPU high", HostID: "h1", FirstAt: start, ResolvedAt: &resolved}
	others := []alerthub.Event{
		event,
		{ID: "e2", Title: "Site slow", HostID: "h1", FirstAt: start.Add(-10 * time.Minute)},
		{ID: "e3", Title: "Old", HostID: "h1", FirstAt: start.Add(-2 * time.Hour)},
		{ID: "e4", Title: "After", HostID: "h1", FirstAt: start.Add(5 * time.Minute)},
	}
	changes := []audit.Event{
		{Action: "docker.container_update", Username: "admin", Target: "web", Outcome: "success", CreatedAt: start.Add(-15 * time.Minute)},
		{Action: "hosts.list", CreatedAt: start.Add(-5 * time.Minute)},
		{Action: "nginx.reload", CreatedAt: start.Add(time.Minute)},
	}
	timeline := Correlate(event, others, changes)
	kinds := []string{}
	for _, item := range timeline {
		kinds = append(kinds, item.Kind+":"+item.Title)
	}
	if got := strings.Join(kinds, ","); got != "change:docker.container_update,related:Site slow,alert:CPU high,related:After,resolved:CPU high" {
		t.Fatalf("timeline %s", got)
	}
}
