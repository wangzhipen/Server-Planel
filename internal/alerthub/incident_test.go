package alerthub

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

type sentLog struct {
	mu       sync.Mutex
	messages []Message
}

func (s *sentLog) send(message Message) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.messages = append(s.messages, message)
	return 1
}

func (s *sentLog) titles() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []string{}
	for _, message := range s.messages {
		out = append(out, message.Title)
	}
	return out
}

func incidentHub() (*Hub, *sentLog, *[]string) {
	sent := &sentLog{}
	analysed := &[]string{}
	hub := &Hub{Store: NewMemoryStore(), Send: sent.send, GroupHold: time.Hour}
	hub.Analyze = func(signal Signal) { *analysed = append(*analysed, signal.Title) }
	hub.HostLabel = func(id string) (string, string) {
		return map[string]string{"h1": "web01", "h2": "web03", "h3": "nas"}[id], map[string]string{"h1": "192.168.64.10", "h2": "192.168.64.100", "h3": "192.168.64.20"}[id]
	}
	return hub, sent, analysed
}

func offline(id string, resolved bool) Signal {
	return Signal{Source: "monitor", Key: "offline:" + id, Level: Critical, Title: "Agent 离线 · " + id, HostID: id, HostDown: true, Group: GroupHostDown, Resolved: resolved}
}

func TestHostsGoingOfflineTogetherAreOneIncident(t *testing.T) {
	ctx := context.Background()
	hub, sent, analysed := incidentHub()
	hub.Fire(ctx, offline("h1", false))
	hub.Fire(ctx, offline("h2", false))
	hub.Fire(ctx, offline("h1", false)) // a repeat while held
	if len(sent.titles()) != 0 {
		t.Fatalf("held alerts were sent: %v", sent.titles())
	}
	hub.flushGroup(GroupHostDown)
	titles := sent.titles()
	if len(titles) != 1 || !strings.Contains(titles[0], "2 台主机同时离线") || !strings.Contains(titles[0], "web01") {
		t.Fatalf("one incident message: %v", titles)
	}
	if len(*analysed) != 1 {
		t.Fatalf("the incident is analysed once: %v", *analysed)
	}
	top, _, _ := hub.List(ctx, Filter{State: Firing, TopLevel: true})
	if len(top) != 1 || top[0].Source != SourceIncident || !strings.Contains(top[0].Text, "192.168.64.x") || hub.Summary(ctx).Firing != 1 {
		t.Fatalf("top level %+v summary %+v", top, hub.Summary(ctx))
	}
	incident := top[0]
	if members := hub.Members(ctx, incident.ID); len(members) != 2 {
		t.Fatalf("members %+v", members)
	}

	// A third host a few minutes later joins without a message.
	hub.Fire(ctx, offline("h3", false))
	if len(sent.titles()) != 1 || len(hub.Members(ctx, incident.ID)) != 3 {
		t.Fatalf("late host: sent %v members %d", sent.titles(), len(hub.Members(ctx, incident.ID)))
	}
	if updated, _ := hub.Get(ctx, incident.ID); !strings.Contains(updated.Title, "3 台主机") {
		t.Fatalf("incident title not updated: %s", updated.Title)
	}

	hub.Fire(ctx, offline("h1", true))
	hub.Fire(ctx, offline("h2", true))
	if len(sent.titles()) != 1 {
		t.Fatalf("members resolve quietly: %v", sent.titles())
	}
	hub.Fire(ctx, offline("h3", true))
	titles = sent.titles()
	if len(titles) != 2 || !strings.Contains(titles[1], "已恢复") {
		t.Fatalf("one recovery for the incident: %v", titles)
	}
	if closed, _ := hub.Get(ctx, incident.ID); closed.State != Resolved {
		t.Fatalf("incident %+v", closed)
	}
}

func TestOneHostOfflineIsNotifiedAsItselfAfterTheHold(t *testing.T) {
	ctx := context.Background()
	hub, sent, _ := incidentHub()
	hub.Fire(ctx, offline("h1", false))
	hub.flushGroup(GroupHostDown)
	if titles := sent.titles(); len(titles) != 1 || titles[0] != "Agent 离线 · h1" {
		t.Fatalf("sent %v", titles)
	}
	hub.Fire(ctx, offline("h1", true))
	if titles := sent.titles(); len(titles) != 2 {
		t.Fatalf("recovery of a notified alert: %v", titles)
	}
}

func TestAHostBackWithinTheHoldIsNeverNotified(t *testing.T) {
	ctx := context.Background()
	hub, sent, _ := incidentHub()
	hub.Fire(ctx, offline("h1", false))
	hub.Fire(ctx, offline("h1", true))
	hub.flushGroup(GroupHostDown)
	if titles := sent.titles(); len(titles) != 0 {
		t.Fatalf("a blip was notified: %v", titles)
	}
}

func TestClosingAnIncidentClosesItsAlerts(t *testing.T) {
	ctx := context.Background()
	hub, _, _ := incidentHub()
	hub.Fire(ctx, offline("h1", false))
	hub.Fire(ctx, offline("h2", false))
	hub.flushGroup(GroupHostDown)
	top, _, _ := hub.List(ctx, Filter{State: Firing, TopLevel: true})
	if _, err := hub.Acknowledge(ctx, top[0].ID, "admin"); err != nil {
		t.Fatal(err)
	}
	for _, member := range hub.Members(ctx, top[0].ID) {
		if member.AckAt == nil {
			t.Fatalf("member not acknowledged: %+v", member)
		}
	}
	if _, err := hub.Close(ctx, top[0].ID); err != nil {
		t.Fatal(err)
	}
	if firing, _, _ := hub.List(ctx, Filter{State: Firing}); len(firing) != 0 {
		t.Fatalf("still firing: %+v", firing)
	}
}

func TestCommonSubnet(t *testing.T) {
	cases := map[string][]string{
		"192.168.64.x": {"192.168.64.10", "192.168.64.100:22"},
		"":             {"192.168.64.10", "10.0.0.1"},
	}
	for want, addresses := range cases {
		if got := commonSubnet(addresses); got != want {
			t.Fatalf("%v: %q", addresses, got)
		}
	}
	if commonSubnet([]string{"192.168.64.10"}) != "" || commonSubnet([]string{"web01", "web02"}) != "" {
		t.Fatal("one address or names have no common subnet")
	}
}

func TestMaintenanceKeepsAHostQuietAndSpeaksUpAfter(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 27, 10, 0, 0, 0, time.UTC)
	hub, sent, _ := incidentHub()
	hub.Now = func() time.Time { return now }
	first, err := hub.Maintain(ctx, "h1", KindChange, "Agent 升级", now.Add(20*time.Minute), "panel")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := hub.Maintain(ctx, "h1", KindChange, "Agent 升级", now.Add(10*time.Minute), "panel")
	if again.ID != first.ID || !again.EndsAt.Equal(now.Add(20*time.Minute)) {
		t.Fatalf("a second change window is merged and never shortened: %+v", again)
	}
	decision := hub.Fire(ctx, Signal{Source: "monitor", Key: "cpu:h1", Level: Warning, Title: "CPU 高", HostID: "h1"})
	hub.Fire(ctx, Signal{Source: "monitor", Key: "cpu:h2", Level: Warning, Title: "CPU 高 h2", HostID: "h2"})
	if decision.Silenced == "" || len(sent.titles()) != 1 {
		t.Fatalf("decision %+v sent %v", decision, sent.titles())
	}
	if err := hub.EndMaintenance(ctx, "h1", KindChange, 3*time.Minute); err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Minute)
	hub.releaseEnded(ctx, now)
	if len(sent.titles()) != 1 {
		t.Fatalf("released during the grace: %v", sent.titles())
	}
	now = now.Add(2 * time.Minute)
	hub.releaseEnded(ctx, now)
	hub.releaseEnded(ctx, now)
	if titles := sent.titles(); len(titles) != 2 || titles[1] != "CPU 高" {
		t.Fatalf("a still-firing alert is notified once after the window: %v", titles)
	}
	if _, err := hub.Maintain(ctx, "h1", KindMaintenance, "x", now.Add(8*24*time.Hour), "admin"); err == nil {
		t.Fatal("maintenance longer than 7 days accepted")
	}
}

func TestMessagesLinkToTheAlert(t *testing.T) {
	ctx := context.Background()
	sent := &sentLog{}
	hub := &Hub{Store: NewMemoryStore(), Send: sent.send, Link: func(id string) string { return "https://panel.test/alerts?event=" + id }}
	decision := hub.Fire(ctx, Signal{Source: "monitor", Key: "cpu", Level: Warning, Title: "CPU", Text: "high", HostID: "h1"})
	hub.Fire(ctx, Signal{Source: "monitor", Key: "cpu", Resolved: true})
	if len(sent.messages) != 2 || !strings.HasSuffix(sent.messages[0].Text, "https://panel.test/alerts?event="+decision.EventID) || strings.Contains(sent.messages[1].Text, "https://") {
		t.Fatalf("messages %+v", sent.messages)
	}
}

func TestNoiseFindsAlertsThatClearByThemselves(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 27, 12, 0, 0, 0, time.UTC)
	hub := &Hub{Store: NewMemoryStore(), Now: func() time.Time { return now }}
	for i := 0; i < 6; i++ {
		hub.Fire(ctx, Signal{Source: "monitor", Key: "load:h1", Level: Warning, Title: "负载高", HostID: "h1"})
		now = now.Add(2 * time.Minute)
		hub.Fire(ctx, Signal{Source: "monitor", Key: "load:h1", Resolved: true})
		hub.Fire(ctx, Signal{Source: "monitor", Key: "disk:h1", Level: Warning, Title: "磁盘", HostID: "h1"})
		now = now.Add(time.Hour)
		hub.Fire(ctx, Signal{Source: "monitor", Key: "disk:h1", Resolved: true})
	}
	noise := hub.Noise(ctx)
	if len(noise) != 1 || noise[0].Key != "load:h1" || noise[0].Kind != "flapping" || noise[0].Count != 6 || noise[0].Brief != 6 {
		t.Fatalf("noise %+v", noise)
	}
}
