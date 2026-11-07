package hostprofile

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestNormalizeChecksFields(t *testing.T) {
	good, err := Normalize(Profile{HostID: " h1 ", ExpiresOn: "2026-12-31", RenewURL: "https://console.example.com/renew", Provider: " 腾讯云 "})
	if err != nil || good.HostID != "h1" || good.Provider != "腾讯云" {
		t.Fatalf("got %+v %v", good, err)
	}
	for _, bad := range []Profile{
		{HostID: ""},
		{HostID: "h", ExpiresOn: "31/12/2026"},
		{HostID: "h", ExpiresOn: "1999-01-01"},
		{HostID: "h", RenewURL: "javascript:alert(1)"},
		{HostID: "h", RenewURL: "ftp://x"},
	} {
		if _, err := Normalize(bad); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%+v: want ErrInvalid, got %v", bad, err)
		}
	}
}

func TestDaysLeftCountsCalendarDays(t *testing.T) {
	loc := time.FixedZone("CST", 8*3600)
	now := time.Date(2026, 11, 8, 23, 30, 0, 0, loc)
	cases := map[string]int{"2026-11-08": 0, "2026-11-09": 1, "2026-12-08": 30, "2026-11-01": -7}
	for day, want := range cases {
		if got, ok := DaysLeft(Profile{ExpiresOn: day}, now, loc); !ok || got != want {
			t.Fatalf("%s: got %d (%v), want %d", day, got, ok, want)
		}
	}
	if _, ok := DaysLeft(Profile{}, now, loc); ok {
		t.Fatal("no date must not count")
	}
}

func TestRemindersEscalate(t *testing.T) {
	loc := time.UTC
	now := time.Date(2026, 11, 8, 12, 0, 0, 0, loc)
	reminders := Reminders([]Profile{
		{HostID: "far", ExpiresOn: "2027-01-01"},
		{HostID: "soon", ExpiresOn: "2026-11-30"},
		{HostID: "urgent", ExpiresOn: "2026-11-12"},
		{HostID: "gone", ExpiresOn: "2026-11-01"},
		{HostID: "nodate", Owner: "ops"},
	}, now, loc)
	want := map[string]string{"far": "", "soon": "warning", "urgent": "critical", "gone": "critical", "nodate": ""}
	for _, reminder := range reminders {
		if reminder.Level != want[reminder.HostID] || reminder.Resolved != (want[reminder.HostID] == "") {
			t.Fatalf("%s: %+v", reminder.HostID, reminder)
		}
		if reminder.Key != "host-expiry:"+reminder.HostID {
			t.Fatalf("key %q", reminder.Key)
		}
	}
}

func TestStoreSaveListEmptyAndForget(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/p.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewStore(db)
	ctx := context.Background()
	if got, err := store.Get(ctx, "h1"); err != nil || !got.Empty() {
		t.Fatalf("missing profile: %+v %v", got, err)
	}
	saved, err := store.Save(ctx, Profile{HostID: "h1", ExpiresOn: "2026-12-31", Owner: "ops"})
	if err != nil || saved.UpdatedAt.IsZero() {
		t.Fatalf("save: %+v %v", saved, err)
	}
	if _, err := store.Save(ctx, Profile{HostID: "h1", ExpiresOn: "2027-01-31", Note: "renewed"}); err != nil {
		t.Fatal(err)
	}
	_, _ = store.Save(ctx, Profile{HostID: "h2", Provider: "aliyun"})
	got, _ := store.Get(ctx, "h1")
	if got.ExpiresOn != "2027-01-31" || got.Owner != "" || got.Note != "renewed" {
		t.Fatalf("replace: %+v", got)
	}
	if _, err := store.Save(ctx, Profile{HostID: "h2"}); err != nil {
		t.Fatal(err)
	}
	items, _ := store.List(ctx)
	if len(items) != 1 || items[0].HostID != "h1" {
		t.Fatalf("empty profile should be removed: %+v", items)
	}
	if err := store.Forget(ctx, map[string]bool{}); err != nil {
		t.Fatal(err)
	}
	if items, _ := store.List(ctx); len(items) != 0 {
		t.Fatalf("forget: %+v", items)
	}
	if _, err := store.Save(ctx, Profile{HostID: "h3", ExpiresOn: "bad"}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid save: %v", err)
	}
}
