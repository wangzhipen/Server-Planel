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
		{Action: "docker.container_update", Outcome: "failed", CreatedAt: start.Add(-14 * time.Minute)},
		{Action: "api.v8.request", UserID: "u1", Message: "POST /api/v8/hosts/h1/database/data/query", Outcome: "success", CreatedAt: start.Add(-13 * time.Minute)},
		{Action: "api.v8.request", UserID: "u1", Message: "GET /api/v8/hosts/h1/files → 500", Outcome: "failed", CreatedAt: start.Add(-12 * time.Minute)},
		{Action: "api.v8.request", UserID: "u1", Message: "PUT /api/v8/hosts/h1/cron/c1", Outcome: "success", CreatedAt: start.Add(-11 * time.Minute)},
		{Action: "api.v8.request", UserID: "u2", Message: "POST /api/v8/hosts/h1/docker", Outcome: "success", CreatedAt: start.Add(-8 * time.Minute)},
		{Action: "docker.container_restart", UserID: "u2", Outcome: "success", CreatedAt: start.Add(-8*time.Minute + 2*time.Second)},
		{Action: "terminal.agent.shell.session.open", CreatedAt: start.Add(-7 * time.Minute)},
	}
	readRoute := func(path, method string) bool { return strings.HasSuffix(path, "/query") }
	timeline := Correlate(event, others, changes, readRoute)
	kinds := []string{}
	for _, item := range timeline {
		kinds = append(kinds, item.Kind+":"+item.Title)
	}
	if got := strings.Join(kinds, ","); got != "change:docker.container_update,change:PUT /api/v8/hosts/h1/cron/c1,related:Site slow,change:docker.container_restart,alert:CPU high,related:After,resolved:CPU high" {
		t.Fatalf("timeline %s", got)
	}
}
