package probe

import (
	"context"
	"strings"
	"testing"
	"time"
)

// PR-01: a check that keeps going down and back sends one flapping alert,
// holds the rest and sends one summary once it has been stable.
func TestFlapDamping(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	now := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	var sent []Alert
	service.Hosts = func(context.Context) []Node { return []Node{{ID: "h1", Name: "web01", Kind: "host"}} }
	service.Notify = func(alert Alert) int { sent = append(sent, alert); return 1 }
	check, err := service.Save(ctx, Check{Name: "Site", Spec: Spec{Kind: "tcp", Target: "site.example.com", Port: 443}, Nodes: []string{"h1"}, Enabled: true, Rules: Rules{Notify: []string{"down", "recover", "slow"}}})
	if err != nil {
		t.Fatal(err)
	}
	flap := func() {
		check.State = "down"
		service.alert(check, "down", "critical", "拨测告警："+check.Name+" 不可达", "timeout")
		now = now.Add(2 * time.Minute)
		check.State = "up"
		service.alert(check, "recover", "info", "拨测恢复："+check.Name, "ok")
		now = now.Add(5 * time.Minute)
	}
	for range 6 {
		flap()
	}
	// Two full pairs, then the flapping alert; the rest are held.
	if len(sent) != 5 || !strings.Contains(sent[4].Title, "频繁波动") {
		t.Fatalf("sent %d alerts, last %q", len(sent), sent[len(sent)-1].Title)
	}
	// The slow-response recovery is not part of the gate.
	service.alert(check, "recover", "info", "拨测恢复："+check.Name+" 响应恢复正常", "ok")
	if len(sent) != 6 {
		t.Fatalf("slow recovery was held: %d", len(sent))
	}
	service.settleFlaps([]Check{check}, now.Add(90*time.Minute))
	if len(sent) != 6 {
		t.Fatal("settled before two hours of stability")
	}
	now = now.Add(121 * time.Minute)
	service.settleFlaps([]Check{check}, now)
	if len(sent) != 7 || !strings.HasSuffix(sent[6].Title, flapSummarySuffix) || !strings.Contains(sent[6].Text, "共故障 6 次") || !sent[6].Resolved {
		t.Fatalf("summary: %+v", sent[len(sent)-1])
	}
	records, err := service.Alerts(ctx, check.ID, 100)
	if err != nil {
		t.Fatal(err)
	}
	held := 0
	for _, record := range records {
		if record.Status == "flapping" {
			held++
		}
	}
	if held != 7 {
		t.Fatalf("held records = %d, want 7", held)
	}
	// Back to normal: the next outage is sent at once.
	service.alert(check, "down", "critical", "拨测告警："+check.Name+" 不可达", "timeout")
	if len(sent) != 8 || strings.Contains(sent[7].Title, "频繁波动") {
		t.Fatalf("after settling: %d %q", len(sent), sent[len(sent)-1].Title)
	}
}

// A check that flaps and then stays down gets a down alert, not silence.
func TestFlapEndsDown(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	now := time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	var sent []Alert
	service.Hosts = func(context.Context) []Node { return []Node{{ID: "h1", Name: "web01", Kind: "host"}} }
	service.Notify = func(alert Alert) int { sent = append(sent, alert); return 1 }
	check, err := service.Save(ctx, Check{Name: "Site", Spec: Spec{Kind: "tcp", Target: "site.example.com", Port: 443}, Nodes: []string{"h1"}, Enabled: true, Rules: Rules{Notify: []string{"down", "recover"}}})
	if err != nil {
		t.Fatal(err)
	}
	for range 4 {
		service.alert(check, "down", "critical", "拨测告警：Site", "timeout")
		now = now.Add(time.Minute)
		service.alert(check, "recover", "info", "拨测恢复：Site", "ok")
		now = now.Add(time.Minute)
	}
	service.alert(check, "down", "critical", "拨测告警：Site", "timeout")
	before := len(sent)
	check.State = "down"
	service.settleFlaps([]Check{check}, now.Add(9*time.Minute))
	if len(sent) != before {
		t.Fatal("a down of 9 minutes is still part of the flapping")
	}
	now = now.Add(11 * time.Minute)
	service.settleFlaps([]Check{check}, now)
	if len(sent) != before+1 || !strings.Contains(sent[before].Title, "持续故障") || sent[before].Resolved {
		t.Fatalf("got %d alerts, last %+v", len(sent)-before, sent[len(sent)-1])
	}
}

// The production pattern (PR-01 retest, 11-28): a minute's outage every 40
// minutes all day. One flapping alert, nothing else until it is stable.
func TestFlapSpacedOutages(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	now := time.Date(2026, 11, 28, 0, 0, 0, 0, time.UTC)
	service.Now = func() time.Time { return now }
	var sent []Alert
	service.Hosts = func(context.Context) []Node { return []Node{{ID: "h1", Name: "web01", Kind: "host"}} }
	service.Notify = func(alert Alert) int { sent = append(sent, alert); return 1 }
	check, err := service.Save(ctx, Check{Name: "Site", Spec: Spec{Kind: "tcp", Target: "site.example.com", Port: 443}, Nodes: []string{"h1"}, Enabled: true, Rules: Rules{Notify: []string{"down", "recover"}}})
	if err != nil {
		t.Fatal(err)
	}
	for range 30 {
		check.State = "down"
		service.alert(check, "down", "critical", "拨测告警：Site", "timeout")
		now = now.Add(2 * time.Minute)
		check.State = "up"
		service.alert(check, "recover", "info", "拨测恢复：Site", "ok")
		now = now.Add(38 * time.Minute)
		service.settleFlaps([]Check{check}, now)
	}
	// Two pairs, then the flapping alert: 5 in 20 hours instead of 60.
	if len(sent) != 5 {
		t.Fatalf("sent %d alerts", len(sent))
	}
}
