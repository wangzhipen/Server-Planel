package alerthub

import (
	"context"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"
)

type recorder struct {
	mu       sync.Mutex
	messages []Message
	analyzed []Signal
}

func (r *recorder) send(message Message) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.messages = append(r.messages, message)
	return 1
}

func (r *recorder) count() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return len(r.messages)
}

func newHub(now *time.Time) (*Hub, *recorder) {
	rec := &recorder{}
	hub := &Hub{Store: NewMemoryStore(), Send: rec.send, Analyze: func(s Signal) { rec.analyzed = append(rec.analyzed, s) }, Now: func() time.Time { return *now }}
	return hub, rec
}

func TestFireGroupsRepeatsAndResolves(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
	hub, rec := newHub(&now)
	first := hub.Fire(ctx, Signal{Source: "probe", Key: "site", Level: "warning", Title: "site down"})
	if first.Sent != 1 || len(rec.analyzed) != 1 {
		t.Fatalf("first %+v analyzed %d", first, len(rec.analyzed))
	}
	now = now.Add(time.Minute)
	repeat := hub.Fire(ctx, Signal{Source: "probe", Key: "site", Level: "warning", Title: "site down"})
	if !repeat.Grouped || repeat.Sent != 0 || repeat.EventID != first.EventID {
		t.Fatalf("repeat %+v", repeat)
	}
	worse := hub.Fire(ctx, Signal{Source: "probe", Key: "site", Level: "critical", Title: "site down"})
	if worse.Sent != 1 {
		t.Fatalf("escalation was not sent: %+v", worse)
	}
	// Past the group window: a source that paces its own repeats notifies
	// again, others do not.
	now = now.Add(15 * time.Minute)
	if again := hub.Fire(ctx, Signal{Source: "probe", Key: "site", Level: "critical", Title: "site down", Repeat: true}); again.Sent != 1 {
		t.Fatalf("paced repeat %+v", again)
	}
	now = now.Add(15 * time.Minute)
	if quiet := hub.Fire(ctx, Signal{Source: "probe", Key: "site", Level: "critical", Title: "site down"}); quiet.Sent != 0 {
		t.Fatalf("unpaced repeat %+v", quiet)
	}
	event, _ := hub.Store.GetEvent(ctx, first.EventID)
	if event.Count != 5 || event.Level != Critical {
		t.Fatalf("event %+v", event)
	}
	resolved := hub.Fire(ctx, Signal{Source: "probe", Key: "site", Level: "recovery", Title: "site up"})
	if resolved.Sent != 1 {
		t.Fatalf("resolution %+v", resolved)
	}
	if event, _ = hub.Store.GetEvent(ctx, first.EventID); event.State != Resolved {
		t.Fatalf("state %s", event.State)
	}
	if last := rec.messages[len(rec.messages)-1]; last.Kind != "alert.resolved" {
		t.Fatalf("resolution kind %q", last.Kind)
	}
}

func TestSilencesAndMaintenanceWindows(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 26, 10, 0, 0, 0, time.Local)
	hub, rec := newHub(&now)
	end := now.Add(time.Hour)
	if _, err := hub.SaveSilence(ctx, Silence{Name: "upgrade web01", HostIDs: []string{"h1"}, EndsAt: &end, Enabled: true}, "admin"); err != nil {
		t.Fatal(err)
	}
	if _, err := hub.SaveSilence(ctx, Silence{Name: "bad", Enabled: true}, "admin"); err == nil {
		t.Fatal("a silence without an end or window was accepted")
	}
	quiet := hub.Fire(ctx, Signal{Source: "monitor", Key: "disk:h1", HostID: "h1", Level: "warning", Title: "disk"})
	if quiet.Silenced != "upgrade web01" || quiet.Sent != 0 || len(rec.analyzed) != 0 {
		t.Fatalf("silenced %+v", quiet)
	}
	if loud := hub.Fire(ctx, Signal{Source: "monitor", Key: "disk:h2", HostID: "h2", Level: "warning", Title: "disk"}); loud.Sent != 1 {
		t.Fatalf("other host was silenced: %+v", loud)
	}
	// A silenced alert that resolves sends nothing either.
	if done := hub.Fire(ctx, Signal{Source: "monitor", Key: "disk:h1", HostID: "h1", Resolved: true, Title: "disk ok"}); done.Sent != 0 {
		t.Fatalf("resolution of a silenced alert was sent: %+v", done)
	}
	// Nightly window 23:00-02:00 for backups.
	if _, err := hub.SaveSilence(ctx, Silence{Name: "nightly", Sources: []string{"cron"}, Windows: []Window{{Start: "23:00", End: "02:00"}}, Enabled: true}, "admin"); err != nil {
		t.Fatal(err)
	}
	now = time.Date(2026, 10, 27, 1, 30, 0, 0, time.Local)
	if in := hub.Fire(ctx, Signal{Source: "cron", Key: "job", Title: "job failed"}); in.Silenced != "nightly" {
		t.Fatalf("inside the window %+v", in)
	}
	now = time.Date(2026, 10, 27, 3, 0, 0, 0, time.Local)
	if out := hub.Fire(ctx, Signal{Source: "cron", Key: "job2", Title: "job failed"}); out.Silenced != "" || out.Sent != 1 {
		t.Fatalf("outside the window %+v", out)
	}
	if summary := hub.Summary(ctx); summary.ActiveSilences != 0 || summary.Firing < 2 {
		t.Fatalf("summary %+v", summary)
	}
}

func TestHostOfflineHoldsBackOtherAlerts(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
	hub, rec := newHub(&now)
	hub.HostDown = func(id string) bool { return id == "h1" }
	if down := hub.Fire(ctx, Signal{Source: "monitor", Key: "offline:h1", HostID: "h1", HostDown: true, Level: "critical", Title: "Agent offline"}); down.Sent != 1 {
		t.Fatalf("offline alert held back: %+v", down)
	}
	held := hub.Fire(ctx, Signal{Source: "probe", Key: "site", HostID: "h1", Title: "site down"})
	if held.Suppressed != "host_offline" || held.Sent != 0 || rec.count() != 1 {
		t.Fatalf("held %+v", held)
	}
	if hub.Remind(ctx, Signal{Source: "probe", Key: "site", HostID: "h1", Title: "site down"}) != 0 {
		t.Fatal("reminder for an offline host was sent")
	}
	// A-04: once the host is back, the next reminder lifts the hold.
	hub.HostDown = func(string) bool { return false }
	if hub.Remind(ctx, Signal{Source: "probe", Key: "site", HostID: "h1", Title: "site down · renamed"}) != 1 {
		t.Fatal("held alert not sent after the host came back")
	}
	if active, found, _ := hub.Store.Active(ctx, "probe", "site"); !found || active.Suppressed != "" || active.Title != "site down · renamed" {
		t.Fatalf("hold not lifted: %+v", active)
	}
}

func TestStormIsDigested(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
	hub, rec := newHub(&now)
	hub.StormLimit = 3
	for i := 0; i < 6; i++ {
		hub.Fire(ctx, Signal{Source: "k8s", Key: string(rune('a' + i)), Title: "pod crash " + string(rune('a'+i))})
	}
	if rec.count() != 3 {
		t.Fatalf("sent %d before the digest", rec.count())
	}
	hub.flush()
	last := rec.messages[len(rec.messages)-1]
	if !strings.Contains(last.Title, "3") || !strings.Contains(last.Text, "pod crash d") {
		t.Fatalf("digest %+v", last)
	}
	events, total, _ := hub.List(ctx, Filter{Source: "k8s"})
	if total != 6 || len(events) != 6 {
		t.Fatalf("recorded %d", total)
	}
}

func TestAcknowledgeStopsReminders(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
	hub, _ := newHub(&now)
	fired := hub.Fire(ctx, Signal{Source: "monitor", Key: "cpu", Title: "cpu"})
	if hub.Remind(ctx, Signal{Source: "monitor", Key: "cpu", Title: "cpu"}) != 1 {
		t.Fatal("reminder not sent")
	}
	if _, err := hub.Acknowledge(ctx, fired.EventID, "admin"); err != nil {
		t.Fatal(err)
	}
	if hub.Remind(ctx, Signal{Source: "monitor", Key: "cpu", Title: "cpu"}) != 0 {
		t.Fatal("reminder sent after acknowledgement")
	}
	now = now.Add(time.Hour)
	if again := hub.Fire(ctx, Signal{Source: "monitor", Key: "cpu", Title: "cpu"}); again.Sent != 0 {
		t.Fatalf("acknowledged alert repeated: %+v", again)
	}
}

func TestReconcileClosesDuplicatesAndAlertsTheSourceEnded(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	base := time.Date(2026, 10, 26, 0, 0, 0, 0, time.UTC)
	for index, item := range []Event{
		{ID: "old", Source: "monitor", Key: "offline:web01", State: Firing, LastAt: base},
		{ID: "new", Source: "monitor", Key: "offline:web01", State: Firing, LastAt: base.Add(time.Hour)},
		{ID: "live", Source: "monitor", Key: "offline:web03", State: Firing, LastAt: base},
		{ID: "k8s-old", Source: "k8s", Key: "cluster", State: Firing, LastAt: base},
		{ID: "k8s-new", Source: "k8s", Key: "cluster", State: Firing, LastAt: base.Add(time.Minute)},
	} {
		item.FirstAt = item.LastAt
		if err := store.SaveEvent(ctx, item); err != nil {
			t.Fatal(index, err)
		}
	}
	hub := &Hub{Store: store, Now: func() time.Time { return base.Add(2 * time.Hour) }}
	resolved, err := hub.Reconcile(ctx, base.Add(2*time.Hour), map[string]func(string) bool{"monitor": func(key string) bool { return key == "offline:web03" }})
	if err != nil || resolved != 3 {
		t.Fatalf("resolved=%d err=%v", resolved, err)
	}
	open, _, _ := store.ListEvents(ctx, Filter{State: Firing})
	ids := []string{}
	for _, event := range open {
		ids = append(ids, event.ID)
	}
	sort.Strings(ids)
	if strings.Join(ids, ",") != "k8s-new,live" {
		t.Fatalf("still open: %v", ids)
	}
	// An alert that fired after the source was read is left open.
	_ = store.SaveEvent(ctx, Event{ID: "late", Source: "monitor", Key: "offline:web02", State: Firing, FirstAt: base.Add(3 * time.Hour), LastAt: base.Add(3 * time.Hour)})
	if resolved, _ := hub.Reconcile(ctx, base.Add(2*time.Hour), map[string]func(string) bool{"monitor": func(string) bool { return false }}); resolved != 1 {
		t.Fatalf("resolved %d, want only the old web03 alert", resolved)
	}
}

func TestCloseQuietLeavesCriticalRecentAndOtherSources(t *testing.T) {
	ctx := context.Background()
	store := NewMemoryStore()
	base := time.Date(2026, 11, 29, 0, 0, 0, 0, time.UTC)
	for _, item := range []Event{
		{ID: "quiet", Source: "audit", Level: "warning", LastAt: base.AddDate(0, 0, -4)},
		{ID: "recent", Source: "audit", Level: "warning", LastAt: base.AddDate(0, 0, -1)},
		{ID: "critical", Source: "audit", Level: "critical", LastAt: base.AddDate(0, 0, -9)},
		{ID: "other", Source: "monitor", Level: "warning", LastAt: base.AddDate(0, 0, -9)},
	} {
		item.Key, item.State, item.FirstAt = item.ID, Firing, item.LastAt
		if err := store.SaveEvent(ctx, item); err != nil {
			t.Fatal(err)
		}
	}
	hub := &Hub{Store: store, Now: func() time.Time { return base }}
	if closed, err := hub.CloseQuiet(ctx, base.AddDate(0, 0, -3), "audit", "site"); err != nil || closed != 1 {
		t.Fatalf("closed=%d err=%v", closed, err)
	}
	if _, found, _ := store.Active(ctx, "audit", "quiet"); found {
		t.Fatal("the quiet warning is still open")
	}
}

func TestResolvedWithNoOpenAlertSendsNothing(t *testing.T) {
	now := time.Date(2026, 10, 26, 10, 0, 0, 0, time.UTC)
	hub, rec := newHub(&now)
	if done := hub.Fire(context.Background(), Signal{Source: "clock", Key: "h1", Resolved: true, Title: "clock ok"}); done.Sent != 0 || rec.count() != 0 {
		t.Fatalf("resolution of nothing was sent: %+v", done)
	}
}

func TestIgnoredHostsRaiseNothing(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	hub, rec := newHub(&now)
	hub.Ignore = func(id string) bool { return id == "drill-host" }
	if decision := hub.Fire(ctx, Signal{Source: "monitor", Key: "offline:drill-host", HostID: "drill-host", HostDown: true, Level: "critical", Title: "Agent offline"}); decision.EventID != "" || decision.Sent != 0 {
		t.Fatalf("a drill host's alert was recorded: %+v", decision)
	}
	if hub.Remind(ctx, Signal{Source: "monitor", Key: "offline:drill-host", HostID: "drill-host", Title: "Agent offline"}) != 0 || rec.count() != 0 || len(rec.analyzed) != 0 {
		t.Fatal("a drill host's alert reached someone")
	}
	if events, _, _ := hub.List(ctx, Filter{}); len(events) != 0 {
		t.Fatalf("events %+v", events)
	}
	if decision := hub.Fire(ctx, Signal{Source: "monitor", Key: "offline:web", HostID: "web", HostDown: true, Level: "critical", Title: "Agent offline"}); decision.Sent != 1 {
		t.Fatalf("other hosts must still alert: %+v", decision)
	}
}
