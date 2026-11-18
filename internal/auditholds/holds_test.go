package auditholds

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestHoldsCoverAndRelease(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	ctx := context.Background()
	day := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	store := &Store{DB: db, Cases: func(context.Context) ([]Hold, error) {
		return []Hold{{ID: "case:1", Name: "case", HostIDs: []string{"host-2"}, From: day.AddDate(0, 0, 5), To: day.AddDate(0, 0, 6), Investigation: "1"}}, nil
	}}
	if _, err := store.Create(ctx, Input{Name: " ", From: day}, "admin"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty name: %v", err)
	}
	if _, err := store.Create(ctx, Input{Name: "x", From: day, To: day.Add(-time.Hour)}, "admin"); !errors.Is(err, ErrInvalid) {
		t.Fatalf("backwards range: %v", err)
	}
	hold, err := store.Create(ctx, Input{Name: "breach", HostIDs: []string{"host-1", "host-1", " "}, From: day, To: day.AddDate(0, 0, 2)}, "admin")
	if err != nil || len(hold.HostIDs) != 1 {
		t.Fatalf("create %+v %v", hold, err)
	}
	set := store.Snapshot(ctx)
	if !set.Covers("host-1", day.Add(time.Hour), day.Add(2*time.Hour)) || set.Covers("host-1", day.AddDate(0, 0, 3), day.AddDate(0, 0, 4)) {
		t.Fatal("host-1 range")
	}
	if set.Covers("host-3", day, day) || !set.Covers("host-2", day.AddDate(0, 0, 5), day.AddDate(0, 0, 5)) {
		t.Fatal("investigation hold")
	}
	if !set.EarliestFor("host-1").Equal(day) || !set.EarliestFor("host-3").IsZero() || !set.Earliest().Equal(day) {
		t.Fatal("earliest")
	}
	open, err := store.Create(ctx, Input{Name: "open-ended", From: day.AddDate(0, 0, 10)}, "admin")
	if err != nil || !open.To.IsZero() {
		t.Fatalf("open-ended %+v %v", open, err)
	}
	if !store.Snapshot(ctx).Covers("host-9", day.AddDate(1, 0, 0), day.AddDate(1, 0, 0)) {
		t.Fatal("open-ended hold on every host")
	}
	released, err := store.Release(ctx, hold.ID, "admin", "case closed")
	if err != nil || released.Active() || released.ReleaseNote != "case closed" {
		t.Fatalf("release %+v %v", released, err)
	}
	if store.Snapshot(ctx).Covers("host-1", day, day) {
		t.Fatal("released hold still covers")
	}
	if _, err := store.Release(ctx, "nope", "admin", ""); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown: %v", err)
	}
	all, _ := store.List(ctx, true)
	if len(all) != 3 || all[len(all)-1].ID != hold.ID {
		t.Fatalf("list %+v", all)
	}
	// An unreadable store holds everything rather than let data go.
	broken := &Store{DB: db, Cases: func(context.Context) ([]Hold, error) { return nil, errors.New("down") }}
	if !broken.Snapshot(ctx).Covers("any", day, day) {
		t.Fatal("unreadable holds let retention through")
	}
}
