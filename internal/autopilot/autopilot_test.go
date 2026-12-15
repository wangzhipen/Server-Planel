package autopilot

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/alerthub"
)

type memoryStore map[string]string

func (m memoryStore) GetJSON(_ context.Context, key string, target any) (bool, error) {
	raw, ok := m[key]
	if !ok {
		return false, nil
	}
	return true, json.Unmarshal([]byte(raw), target)
}

func (m memoryStore) SetJSON(_ context.Context, key string, value any) error {
	raw, err := json.Marshal(value)
	m[key] = string(raw)
	return err
}

func TestInWindowHandlesWindowsPastMidnight(t *testing.T) {
	at := func(clock string) time.Time {
		value, _ := time.Parse("15:04", clock)
		return value
	}
	cases := []struct {
		start, end, at string
		want           bool
	}{
		{"23:00", "08:00", "23:30", true},
		{"23:00", "08:00", "07:59", true},
		{"23:00", "08:00", "08:00", false},
		{"23:00", "08:00", "12:00", false},
		{"12:00", "13:00", "12:30", true},
		{"12:00", "13:00", "13:30", false},
	}
	for _, item := range cases {
		if got := inWindow(item.start, item.end, at(item.at)); got != item.want {
			t.Fatalf("%+v: %v", item, got)
		}
	}
}

func TestQuietHoursLetOnlyCriticalAlertsThrough(t *testing.T) {
	service := &Service{Store: memoryStore{}, Location: time.UTC}
	if _, err := service.Save(context.Background(), Settings{Quiet: QuietSettings{Enabled: true, Start: "23:00", End: "08:00"}}); err != nil {
		t.Fatal(err)
	}
	night := time.Date(2026, 10, 27, 2, 0, 0, 0, time.UTC)
	if !service.Quiet("warning", night) || service.Quiet("critical", night) || service.Quiet("warning", night.Add(8*time.Hour)) {
		t.Fatal("quiet hours wrong")
	}
	if _, err := service.Save(context.Background(), Settings{Quiet: QuietSettings{Start: "25:00"}}); err == nil {
		t.Fatal("bad time accepted")
	}
	settings := service.Settings(context.Background())
	if settings.Autonomy.Actions["disk_cleanup"] != "suggest" || len(settings.Autonomy.Hosts) != 0 {
		t.Fatalf("automatic fixes must start off: %+v", settings.Autonomy)
	}
}

func TestBriefScoresAndOrdersWhatMatters(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 27, 8, 0, 0, 0, time.UTC)
	hub := &alerthub.Hub{Store: alerthub.NewMemoryStore(), Now: func() time.Time { return now }}
	hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "cpu", Level: "warning", Title: "CPU 高", HostID: "h1"})
	hub.Quiet = func(string, time.Time) bool { return true }
	hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "mem", Level: "warning", Title: "内存高", HostID: "h1"})
	service := &Service{Store: memoryStore{}, Location: time.UTC, Now: func() time.Time { return now }, Sources: Sources{
		Hub:           hub,
		DiskForecasts: func() map[string]float64 { return map[string]float64{"h2": 2, "h3": 30} },
		Certificates: func(context.Context) []Certificate {
			return []Certificate{{Domain: "a.example", NotAfter: now.Add(10 * 24 * time.Hour)}, {Domain: "b.example", NotAfter: now.Add(90 * 24 * time.Hour)}}
		},
		OutdatedAgents: func(context.Context) []string { return []string{"win"} },
		HostName:       func(id string) string { return map[string]string{"h1": "web01", "h2": "web03"}[id] },
	}}
	brief := service.Brief(ctx)
	if brief.State != "attention" || brief.Firing != 2 || brief.Score != 100-5-5-10-5-2 {
		t.Fatalf("state %s firing %d score %d", brief.State, brief.Firing, brief.Score)
	}
	if brief.Items[0].Kind != "disk" || !strings.Contains(brief.Items[0].Title, "web03") || brief.Items[len(brief.Items)-1].Kind != "agent" {
		t.Fatalf("order %+v", brief.Items)
	}
	if len(brief.Overnight) != 1 || !strings.Contains(brief.Overnight[0], "1 条") {
		t.Fatalf("overnight %v", brief.Overnight)
	}
	hub.Quiet = nil
	hub.Fire(ctx, alerthub.Signal{Source: "monitor", Key: "down", Level: "critical", Title: "Agent 离线", HostID: "h1"})
	if service.Brief(ctx).State != "trouble" {
		t.Fatal("a critical alert is trouble")
	}
	// A cluster alert carries the cluster's ID, which is no host: the item
	// shows no raw ID under its title.
	hub.Fire(ctx, alerthub.Signal{Source: "k8s", Key: "lost", Level: "critical", Title: "[K8s k8s2] 集群失联", HostID: "pGWejBg5L8wOSTKh"})
	for _, item := range service.Brief(ctx).Items {
		if item.Title == "[K8s k8s2] 集群失联" && item.Detail != "" {
			t.Fatalf("cluster alert detail %q", item.Detail)
		}
		if item.Title == "Agent 离线" && item.Detail != "web01" {
			t.Fatalf("host alert detail %q", item.Detail)
		}
	}
	title, text := brief.Text()
	if !strings.Contains(title, "健康分 73") || !strings.Contains(text, "1. web03 磁盘约 2 天后写满") {
		t.Fatalf("%s\n%s", title, text)
	}
}

func TestTheBriefIsPushedOnceADayAtItsHour(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 27, 7, 59, 0, 0, time.UTC)
	sent := 0
	service := &Service{Store: memoryStore{}, Location: time.UTC, Now: func() time.Time { return now }, Notify: func(string, string, string, []string) int { sent++; return 1 }}
	if _, err := service.Save(ctx, Settings{Brief: BriefSettings{Enabled: true, Hour: 8}}); err != nil {
		t.Fatal(err)
	}
	service.tick(ctx)
	now = now.Add(2 * time.Minute)
	service.tick(ctx)
	service.tick(ctx)
	if sent != 1 {
		t.Fatalf("sent %d", sent)
	}
	now = now.Add(24 * time.Hour)
	service.tick(ctx)
	if sent != 2 {
		t.Fatalf("next day: sent %d", sent)
	}
}

func TestBriefAsksToConfirmKnowledgeAndWarnsOnTheAIBudget(t *testing.T) {
	now := time.Date(2026, 10, 27, 9, 0, 0, 0, time.UTC)
	service := &Service{Store: memoryStore{}, Location: time.UTC, Now: func() time.Time { return now }, Sources: Sources{
		PendingKnowledge: func() int { return 3 },
		AIUsage:          func(context.Context) (int64, int64) { return 900, 1000 },
	}}
	brief := service.Brief(context.Background())
	if brief.AI == nil || brief.AI.Used != 900 || brief.AI.Budget != 1000 {
		t.Fatalf("usage = %+v", brief.AI)
	}
	kinds := map[string]string{}
	for _, item := range brief.Items {
		kinds[item.Kind] = item.Level
	}
	if kinds["ai"] != "warning" || kinds["knowledge"] != "info" {
		t.Fatalf("items = %+v", brief.Items)
	}
	if brief.Items[0].Kind != "ai" {
		t.Fatalf("the budget warning should come first: %+v", brief.Items)
	}
}

func TestTheFirstBriefOfTheMonthCarriesTheCapacityReview(t *testing.T) {
	now := time.Date(2026, 11, 1, 9, 0, 0, 0, time.UTC)
	service := &Service{Store: memoryStore{}, Location: time.UTC, Now: func() time.Time { return now }, Sources: Sources{
		Budgets: func(context.Context) []Budget {
			return []Budget{{Name: "shop", Target: 99.9, Remaining: -20}, {Name: "blog", Target: 99, Remaining: 80}}
		},
		Capacity: func(context.Context) ([]string, []string) { return []string{"web01"}, []string{"lab"} },
	}}
	brief := service.Brief(context.Background())
	kinds := map[string]int{}
	for _, item := range brief.Items {
		kinds[item.Kind]++
	}
	if kinds["slo"] != 1 || kinds["capacity"] != 1 {
		t.Fatalf("items = %+v", brief.Items)
	}
	if len(brief.Overnight) != 1 || !strings.Contains(brief.Overnight[0], "web01") || !strings.Contains(brief.Overnight[0], "lab") {
		t.Fatalf("overnight = %+v", brief.Overnight)
	}
	now = now.AddDate(0, 0, 1)
	if brief := service.Brief(context.Background()); len(brief.Overnight) != 0 {
		t.Fatalf("the review is monthly: %+v", brief.Overnight)
	}
}
