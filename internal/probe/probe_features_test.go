package probe

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestMaintenanceWindows(t *testing.T) {
	windows, err := normalizeWindows([]Window{{Start: "3:00", End: "04:30"}, {Days: []int{6, 0, 6}, Start: "23:00", End: "01:00"}})
	if err != nil || windows[0].Start != "03:00" || windows[1].Days[0] != 0 || len(windows[1].Days) != 2 {
		t.Fatalf("windows=%+v err=%v", windows, err)
	}
	at := func(weekday time.Weekday, hour, minute int) time.Time {
		// 2026-10-18 is a Sunday.
		return time.Date(2026, 10, 18+int(weekday), hour, minute, 0, 0, time.Local)
	}
	cases := []struct {
		when time.Time
		want bool
	}{
		{at(time.Wednesday, 3, 30), true},  // every day 03:00–04:30
		{at(time.Wednesday, 4, 30), false}, // the end is exclusive
		{at(time.Saturday, 23, 30), true},  // weekend night window
		{at(time.Sunday, 0, 30), true},     // ... crossing into Sunday (started Saturday)
		{at(time.Monday, 0, 30), true},     // ... and into Monday (started Sunday)
		{at(time.Tuesday, 0, 30), false},   // Monday night is not in the window
		{at(time.Friday, 23, 30), false},
	}
	for _, item := range cases {
		if got := inMaintenance(windows, item.when); got != item.want {
			t.Fatalf("%s: got %v want %v", item.when.Format("Mon 15:04"), got, item.want)
		}
	}
	if _, err := normalizeWindows([]Window{{Start: "03:00", End: "03:00"}}); err == nil {
		t.Fatal("an empty window must be refused")
	}
	if _, err := normalizeWindows([]Window{{Days: []int{7}, Start: "01:00", End: "02:00"}}); err == nil {
		t.Fatal("days are 0–6")
	}
}

func TestHostLinesShowEachNodesOwnPingAndTCPHistory(t *testing.T) {
	service := newTestService(t)
	ctx := context.Background()
	now := time.Now()
	service.Now = func() time.Time { return now }
	save := func(id, kind string, enabled bool, nodes ...string) {
		t.Helper()
		if err := service.Store.SaveCheck(ctx, Check{ID: id, Name: id, Spec: Spec{Kind: kind, Target: "example.com"}, Nodes: nodes, Enabled: enabled}); err != nil {
			t.Fatal(err)
		}
	}
	save("telecom", KindPing, true, "h1", "panel", "public:cn")
	save("port", KindTCP, true, "h1")
	save("site", KindHTTP, true, "h1")
	save("paused", KindPing, false, "h1")
	for index := 0; index < lineSamples+5; index++ {
		at := now.Add(time.Duration(index-lineSamples-5) * time.Minute)
		results := []Result{
			{Node: "h1", At: at, OK: true, Latency: float64(index + 1), Detail: map[string]any{"lossPercent": float64(index % 2)}},
			{Node: "panel", At: at, Skipped: true},
			{Node: "public:cn", At: at, OK: true, Latency: 9},
		}
		if err := service.Store.AddResults(ctx, "telecom", results, Result{Node: RunNode, At: at, OK: true}); err != nil {
			t.Fatal(err)
		}
	}
	if err := service.Store.AddResults(ctx, "port", []Result{{Node: "h1", At: now, OK: false}}, Result{Node: RunNode, At: now}); err != nil {
		t.Fatal(err)
	}
	lines, err := service.HostLines(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(lines["public:cn"]) != 0 || len(lines["panel"]) != 1 || len(lines["h1"]) != 2 {
		t.Fatalf("lines=%+v", lines)
	}
	var ping, port HostLine
	for _, line := range lines["h1"] {
		if line.Kind == KindPing {
			ping = line
		} else {
			port = line
		}
	}
	if len(ping.Samples) != lineSamples || ping.Samples[lineSamples-1].LatencyMs != float64(lineSamples+5) {
		t.Fatalf("a line keeps its latest runs, oldest first: %+v", ping.Samples)
	}
	if ping.Samples[0].LossPercent == nil || port.Samples[0].LossPercent != nil || port.Samples[0].OK {
		t.Fatalf("loss is only known for ping: ping=%+v port=%+v", ping.Samples[0], port.Samples[0])
	}
	if !lines["panel"][0].Samples[0].Skipped {
		t.Fatalf("a run the node could not make stays marked: %+v", lines["panel"][0].Samples[0])
	}
}

func TestNodeStatsPercentiles(t *testing.T) {
	results := []Result{}
	for index := 1; index <= 100; index++ {
		results = append(results, Result{Node: "panel", OK: true, Latency: float64(index)})
	}
	results = append(results, Result{Node: "panel", OK: false}, Result{Node: RunNode, OK: true, Latency: 5}, Result{Node: "h1", Skipped: true})
	stats := nodeStats(results, map[string]string{"panel": "面板服务器"})
	if len(stats) != 2 || stats[0].Node != RunNode {
		t.Fatalf("the overall line comes first and skipped answers are left out: %+v", stats)
	}
	panel := stats[1]
	if panel.Runs != 101 || panel.OK != 100 || panel.P50Ms != 50 || panel.P95Ms != 95 || panel.P99Ms != 99 || panel.MaxMs != 100 || panel.Availability != 99.01 {
		t.Fatalf("panel=%+v", panel)
	}
}

func TestStatusPageLifecycle(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	check, err := service.Save(ctx, Check{Name: "官网", Spec: Spec{Kind: KindHTTP, Target: "https://example.com/"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.SaveStatusPage(ctx, StatusPage{Title: "x", Checks: []string{"pc-missing"}}, false); err == nil {
		t.Fatal("unknown checks must be refused")
	}
	page, err := service.SaveStatusPage(ctx, StatusPage{Title: "服务状态", Checks: []string{check.ID, check.ID}, Enabled: true}, false)
	if err != nil || len(page.Checks) != 1 || !statusTokenPattern.MatchString(page.Token) {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	html, err := service.RenderStatus(ctx, page.Token)
	if err != nil || !strings.Contains(string(html), "官网") || strings.Contains(string(html), "example.com") {
		t.Fatalf("targets stay hidden unless asked: err=%v", err)
	}
	if !strings.Contains(string(html), "所有服务运行正常") {
		t.Fatal("overall banner")
	}
	page.ShowTargets = true
	rotated, err := service.SaveStatusPage(ctx, page, true)
	if err != nil || rotated.Token == page.Token {
		t.Fatalf("rotate: %+v %v", rotated, err)
	}
	if _, err := service.RenderStatus(ctx, page.Token); err == nil {
		t.Fatal("the old link must stop working after a rotate")
	}
	if html, _ := service.RenderStatus(ctx, rotated.Token); !strings.Contains(string(html), "example.com") {
		t.Fatal("targets shown when asked")
	}
	rotated.Enabled = false
	_, _ = service.SaveStatusPage(ctx, rotated, false)
	if _, err := service.RenderStatus(ctx, rotated.Token); err == nil {
		t.Fatal("a disabled page is not served")
	}
	if _, err := service.RenderStatus(ctx, "../../etc/passwd"); err == nil {
		t.Fatal("malformed tokens are refused")
	}
	if err := service.DeleteStatusPage(ctx, rotated.ID); err != nil {
		t.Fatal(err)
	}
}

func TestMaintenanceSuppressesAlerts(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	sent := 0
	service.Notify = func(Alert) int { sent++; return 1 }
	now := time.Now()
	window := Window{Start: now.Add(-time.Hour).Local().Format("15:04"), End: now.Add(time.Hour).Local().Format("15:04")}
	check := Check{ID: "pc-1", Name: "t", Maintenance: []Window{window}, Rules: Rules{}}
	service.alert(check, "down", "critical", "t", "x")
	alerts, _ := service.Store.Alerts(ctx, "pc-1", 10)
	if sent != 0 || len(alerts) != 1 || alerts[0].Status != "maintenance" {
		t.Fatalf("sent=%d alerts=%+v", sent, alerts)
	}
}
