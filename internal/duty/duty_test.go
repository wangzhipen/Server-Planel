package duty

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func fixedService(now *time.Time, sources ...Source) *Service {
	return &Service{Sources: sources, State: NewMemoryStateStore(), Now: func() time.Time { return *now }, Location: time.UTC}
}

func staticSource(name string, items ...Item) Source {
	return Source{Name: name, Read: func(context.Context, time.Time) ([]Item, error) { return items, nil }}
}

func group(feed Feed, name string) GroupView {
	for _, view := range feed.Groups {
		if view.Group == name {
			return view
		}
	}
	return GroupView{}
}

func TestFeedGroupsSortsAndNamesUnreadSources(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	warn := New(GroupDecide, KindBackupOverdue, "b1", map[string]string{"name": "db"})
	warn.Level, warn.At = "warning", now
	crit := New(GroupDecide, KindProbeDown, "p1", map[string]string{"name": "site"})
	crit.Level, crit.At = "critical", now.Add(-time.Hour)
	old := New(GroupHandled, KindCertRenewed, "c1", map[string]string{"domain": "a.example"})
	old.At = now.Add(-3 * time.Hour)
	recent := New(GroupHandled, KindCertRenewed, "c2", map[string]string{"domain": "b.example"})
	recent.At = now.Add(-time.Hour)
	broken := Source{Name: "broken", Read: func(context.Context, time.Time) ([]Item, error) { return nil, errors.New("down") }}
	panicky := Source{Name: "panicky", Read: func(context.Context, time.Time) ([]Item, error) { panic("boom") }}
	service := fixedService(&now, staticSource("a", warn, crit, old, recent, warn), broken, panicky)
	feed, err := service.Feed(context.Background(), Viewer{UserID: "u", Role: "admin"})
	if err != nil {
		t.Fatal(err)
	}
	decide := group(feed, GroupDecide)
	if decide.Total != 2 || decide.Items[0].Key != "p1" {
		t.Fatalf("decide = %+v, want the critical item first and the duplicate dropped", decide)
	}
	if handled := group(feed, GroupHandled); handled.Items[0].Key != "c2" {
		t.Fatalf("handled not newest first: %+v", handled.Items)
	}
	if strings.Join(feed.Unread, ",") != "broken,panicky" {
		t.Fatalf("unread = %v", feed.Unread)
	}
	if feed.DefaultOpen != GroupDecide {
		t.Fatalf("personal profile with decisions waiting opens %q", feed.DefaultOpen)
	}
	calm := fixedService(&now, staticSource("a", old, recent))
	if feed, _ := calm.Feed(context.Background(), Viewer{UserID: "u", Role: "admin"}); feed.DefaultOpen != GroupHandled {
		t.Fatalf("calm personal profile opens %q", feed.DefaultOpen)
	}
	service.Profile = func(context.Context) string { return "business" }
	feed, _ = service.Feed(context.Background(), Viewer{UserID: "u", Role: "admin"})
	if feed.DefaultOpen != GroupDecide {
		t.Fatalf("business profile opens %q", feed.DefaultOpen)
	}
}

func TestFeedFiltersHostsAdminItemsAndReadOnlyActions(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	mine := New(GroupDecide, KindProbeDown, "mine", nil)
	mine.Ref.HostID = "h1"
	theirs := New(GroupDecide, KindProbeDown, "theirs", nil)
	theirs.Ref.HostID = "h2"
	admin := New(GroupDecide, KindSecurityHigh, "sec", nil)
	admin.AdminOnly = true
	change := New(GroupHandled, KindAIChange, "change", nil)
	change.Actions, change.Undo = []string{ActionUndo}, &Undo{Method: "POST", Path: "/x"}
	service := fixedService(&now, staticSource("a", mine, theirs, admin, change))
	member := Viewer{UserID: "m", Role: "member", CanHost: func(id string) bool { return id == "h1" }}
	feed, _ := service.Feed(context.Background(), member)
	if decide := group(feed, GroupDecide); decide.Total != 1 || decide.Items[0].Key != "mine" {
		t.Fatalf("member sees %+v", decide.Items)
	}
	if _, err := service.Dismiss(context.Background(), member, "theirs", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("member dismissed another host's item: %v", err)
	}
	if _, err := service.Dismiss(context.Background(), member, "sec", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("member dismissed an admin item: %v", err)
	}
	reader := Viewer{UserID: "r", Role: "readonly", ReadOnly: true}
	feed, _ = service.Feed(context.Background(), reader)
	for _, item := range group(feed, GroupHandled).Items {
		if len(item.Actions) != 1 || item.Actions[0] != ActionOpen || item.Undo != nil {
			t.Fatalf("read-only viewer may act: %+v", item)
		}
	}
	if _, err := service.Snooze(context.Background(), reader, "mine", ""); !errors.Is(err, ErrReadOnly) {
		t.Fatalf("read-only snooze = %v", err)
	}
}

func TestSnoozeExpiresAndDismissIsPerKey(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	first := New(GroupDecide, KindBackupOverdue, "backup:p1:a1", nil)
	other := New(GroupDecide, KindBackupOverdue, "backup:p1:a2", nil)
	late := New(GroupDecide, KindProbeDown, "probe", nil)
	service := fixedService(&now, staticSource("a", first, other, late))
	admin := Viewer{UserID: "boss", Role: "admin"}
	state, err := service.Dismiss(context.Background(), admin, "backup:p1:a1", "known")
	if err != nil || state.By != "boss" || !state.Dismissed {
		t.Fatalf("dismiss = %+v, %v", state, err)
	}
	if _, err := service.Snooze(context.Background(), admin, "probe", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := service.Snooze(context.Background(), admin, "missing", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("snoozing an unknown item = %v", err)
	}
	// Panel-wide: another admin no longer sees them either.
	feed, _ := service.Feed(context.Background(), Viewer{UserID: "other", Role: "admin"})
	if decide := group(feed, GroupDecide); decide.Total != 1 || decide.Items[0].Key != "backup:p1:a2" {
		t.Fatalf("after dismiss and snooze: %+v", decide.Items)
	}
	now = now.Add(SnoozeFor + time.Minute)
	service.Invalidate()
	feed, _ = service.Feed(context.Background(), admin)
	if group(feed, GroupDecide).Total != 2 {
		t.Fatalf("snooze did not expire: %+v", group(feed, GroupDecide).Items)
	}
}

func TestViewerSourcesAreReadPerViewer(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	service := fixedService(&now)
	service.ViewerSources = []ViewerSource{{Name: "ai", Read: func(_ context.Context, viewer Viewer, _ time.Time) ([]Item, error) {
		if viewer.UserID == "broken" {
			return nil, errors.New("no")
		}
		return []Item{New(GroupDecide, KindAIWaiting, "ai:"+viewer.UserID, map[string]string{"summary": "x"})}, nil
	}}}
	for _, user := range []string{"a", "b"} {
		feed, _ := service.Feed(context.Background(), Viewer{UserID: user, Role: "member"})
		if items := group(feed, GroupDecide).Items; len(items) != 1 || items[0].Key != "ai:"+user {
			t.Fatalf("viewer %s sees %+v", user, items)
		}
	}
	feed, _ := service.Feed(context.Background(), Viewer{UserID: "broken", Role: "member"})
	if len(feed.Unread) != 1 || feed.Unread[0] != "ai" {
		t.Fatalf("unread = %v", feed.Unread)
	}
}

func TestStreakCountsDaysWithoutNewDecisions(t *testing.T) {
	now := time.Date(2026, 11, 10, 9, 0, 0, 0, time.UTC)
	items := []Item{}
	source := Source{Name: "a", Read: func(context.Context, time.Time) ([]Item, error) { return items, nil }}
	service := fixedService(&now, source)
	admin := Viewer{UserID: "u", Role: "admin"}
	streak := func() int {
		service.Invalidate()
		service.Observe(context.Background())
		feed, _ := service.Feed(context.Background(), admin)
		return feed.Streak
	}
	if got := streak(); got != 1 {
		t.Fatalf("first day streak = %d", got)
	}
	now = now.Add(3 * 24 * time.Hour)
	if got := streak(); got != 4 {
		t.Fatalf("streak after quiet days = %d", got)
	}
	// A suggestion does not break it; a failure does.
	suggestion := New(GroupDecide, KindLadderSuggest, "suggest", nil)
	suggestion.NoStreak = true
	items = []Item{suggestion}
	if got := streak(); got != 4 {
		t.Fatalf("suggestion broke the streak: %d", got)
	}
	items = []Item{suggestion, New(GroupDecide, KindBackupFailed, "fail", nil)}
	if got := streak(); got != 0 {
		t.Fatalf("streak with a new failure today = %d", got)
	}
	now = now.Add(24 * time.Hour)
	if got := streak(); got != 1 {
		t.Fatalf("streak the day after (same failure is not new) = %d", got)
	}
}

func TestSQLStateStoreRoundTrip(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/duty.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewSQLStateStore(db)
	ctx := context.Background()
	at := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	if err := store.SaveState(ctx, State{Key: "k", SnoozedUntil: at.Add(time.Hour), By: "u", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveState(ctx, State{Key: "k", Dismissed: true, Reason: "known", By: "v", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	states, err := store.States(ctx)
	if err != nil || len(states) != 1 || !states[0].Dismissed || states[0].By != "v" || !states[0].SnoozedUntil.IsZero() {
		t.Fatalf("states = %+v, %v", states, err)
	}
	last, started, err := store.LastSeen(ctx)
	if err != nil || !last.IsZero() || !started.IsZero() {
		t.Fatalf("empty LastSeen = %v %v %v", last, started, err)
	}
	if err := store.Seen(ctx, []string{"a"}, at); err != nil {
		t.Fatal(err)
	}
	if err := store.Seen(ctx, []string{"a", "b"}, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	last, started, err = store.LastSeen(ctx)
	if err != nil || !last.Equal(at.Add(time.Hour)) || !started.Equal(at) {
		t.Fatalf("LastSeen = %v %v %v", last, started, err)
	}
}

func TestHandoverFactsMatchFeedAndDropInventedNarration(t *testing.T) {
	now := time.Date(2026, 11, 16, 8, 0, 0, 0, time.UTC)
	item := New(GroupDecide, KindHostExpiring, "host", map[string]string{"name": "web-01", "days": "3", "date": "2026-11-19"})
	service := fixedService(&now, staticSource("a", item))
	saved, pushed := 0, 0
	hooks := HandoverHooks{
		Config: func(context.Context) HandoverConfig { return HandoverConfig{Enabled: true, Hour: 8} },
		Narrate: func(context.Context, string) (string, error) {
			return "web-01 expires in 3 days; db-07 is also down.", nil
		},
		Save:   func(context.Context, Handover) (string, error) { saved++; return "r1", nil },
		Latest: func(context.Context) ([]time.Time, error) { return nil, nil },
		Push:   func(string, string) int { pushed++; return 1 },
	}
	handover, sent, err := service.RunHandover(context.Background(), hooks, true)
	if err != nil || sent != 1 || saved != 1 || pushed != 1 || handover.ID != "r1" {
		t.Fatalf("handover = %+v sent=%d err=%v", handover, sent, err)
	}
	if handover.Summary != "" || !handover.SummaryDropped {
		t.Fatalf("an invented host was kept: %q", handover.Summary)
	}
	if !strings.Contains(handover.Text, item.Title) {
		t.Fatalf("handover text lacks the feed item: %s", handover.Text)
	}
	hooks.Narrate = func(context.Context, string) (string, error) { return "One server, web-01, expires in 3 days.", nil }
	if handover = service.BuildHandover(context.Background(), hooks); handover.Summary == "" {
		t.Fatalf("a grounded opening was dropped")
	}
}

func TestHandoverQuietDayAndSchedule(t *testing.T) {
	now := time.Date(2026, 11, 16, 7, 0, 0, 0, time.UTC)
	service := fixedService(&now)
	config := HandoverConfig{Enabled: true, Hour: 8}
	stored := []time.Time{}
	pushed := 0
	hooks := HandoverHooks{
		Config: func(context.Context) HandoverConfig { return config },
		Save:   func(_ context.Context, h Handover) (string, error) { stored = append(stored, h.To); return "x", nil },
		Latest: func(context.Context) ([]time.Time, error) { return stored, nil },
		Push:   func(string, string) int { pushed++; return 1 },
	}
	if service.due(context.Background(), hooks, now) {
		t.Fatal("due before the hour")
	}
	now = now.Add(2 * time.Hour)
	if !service.due(context.Background(), hooks, now) {
		t.Fatal("not due at the hour")
	}
	handover, sent, _ := service.RunHandover(context.Background(), hooks, true)
	if !handover.Empty || sent != 0 || pushed != 0 {
		t.Fatalf("a quiet day was pushed without SendEmpty: %+v", handover)
	}
	if service.due(context.Background(), hooks, now) {
		t.Fatal("due twice in one day")
	}
	config.SendEmpty = true
	if _, sent, _ = service.RunHandover(context.Background(), hooks, true); sent != 1 {
		t.Fatal("SendEmpty did not send the quiet day")
	}
	config.Enabled = false
	if service.due(context.Background(), hooks, now.Add(24*time.Hour)) {
		t.Fatal("due while switched off")
	}
	failing := hooks
	failing.Save = func(context.Context, Handover) (string, error) { return "", errors.New("disk full") }
	if _, sent, err := service.RunHandover(context.Background(), failing, true); err == nil || sent != 0 {
		t.Fatalf("a handover that was not stored was pushed: sent=%d err=%v", sent, err)
	}
}

func TestGrounded(t *testing.T) {
	facts := "- Server expires in 3 days: web-01\n- Backup overdue: db.example.com"
	for text, want := range map[string]bool{
		"web-01 expires in 3 days.":         true,
		"db.example.com backup is overdue.": true,
		"web-02 expires in 3 days.":         false,
		"web-01 expires in 4 days.":         false,
		"Two things need you today.":        true,
		"api.example.com is fine.":          false,
	} {
		if got := grounded(text, facts); got != want {
			t.Errorf("grounded(%q) = %v, want %v", text, got, want)
		}
	}
}
