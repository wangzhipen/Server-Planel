package plugin

import (
	"context"
	"database/sql"
	_ "modernc.org/sqlite"
	"path/filepath"
	"testing"
	"time"
)

func TestLifecycleJournalSurvivesDatabaseReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "plugins.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(db)
	j := LifecycleJournal{Owner: "first", PluginID: "demo", Expires: time.Now().Add(-time.Second)}
	if err := s.BeginLifecycle(ctx, j); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()
	db, err = sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	s = NewService(db)
	got, err := s.Lifecycle(ctx)
	if err != nil || got == nil || got.Owner != "first" {
		t.Fatal(got, err)
	}
	replacement := *got
	replacement.Owner = "recovery"
	if ok, err := s.ClaimLifecycle(ctx, "first", replacement); err != nil || !ok {
		t.Fatal(ok, err)
	}
	if ok, err := s.ClaimLifecycle(ctx, "first", replacement); err != nil || ok {
		t.Fatal("stale owner reclaimed", ok, err)
	}
	if err := s.ClearLifecycle(ctx, "first"); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Lifecycle(ctx)
	if got == nil {
		t.Fatal("stale owner cleared journal")
	}
	if err := s.ClearLifecycle(ctx, "recovery"); err != nil {
		t.Fatal(err)
	}
}
