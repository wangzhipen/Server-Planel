package blackbox

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestStoreKeepsTheNewestSegmentsAndHandsOutRequests(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/bb.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	now := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	store := NewStore(db)
	store.Now = func() time.Time { return now }
	for i := 0; i < KeepPerHost+3; i++ {
		to := now.Add(time.Duration(i) * time.Hour)
		segment := Segment{Reason: ReasonAlert, Detail: "cpu", From: to.Add(-Before), To: to, Interval: 1, Points: [][]float64{point(to.Add(-time.Minute), 50, 60), point(to, 99, 61)}, Tops: []Top{{At: to.Unix(), Procs: []Proc{{PID: 1, Name: "java", CPU: 90, Memory: 30}}}}}
		if _, err := store.Save(ctx, "h1", segment); err != nil {
			t.Fatal(err)
		}
	}
	list, err := store.List(ctx, "h1")
	if err != nil || len(list) != KeepPerHost || !list[0].To.Equal(now.Add(time.Duration(KeepPerHost+2)*time.Hour)) {
		t.Fatalf("list = %d %v", len(list), err)
	}
	meta, segment, err := store.Get(ctx, "h1", list[0].ID)
	if err != nil || meta.Points != 2 || len(segment.Points) != 2 || segment.Tops[0].Procs[0].Name != "java" {
		t.Fatalf("get = %+v %+v %v", meta, segment, err)
	}
	if _, _, err := store.Get(ctx, "h2", list[0].ID); err != ErrNotFound {
		t.Fatalf("another host's segment = %v", err)
	}
	covering, ok, _ := store.Covering(ctx, "h1", list[0].To.Add(-10*time.Minute))
	if !ok || covering.ID != list[0].ID {
		t.Fatalf("covering = %+v %v", covering, ok)
	}
	if _, ok, _ := store.Covering(ctx, "h1", now.Add(-24*time.Hour)); ok {
		t.Fatal("nothing covers a day before")
	}
	if err := store.RequestSeal(ctx, "h1", SealRequest{Reason: ReasonAlert, Detail: "a", At: now}); err != nil {
		t.Fatal(err)
	}
	_ = store.RequestSeal(ctx, "h1", SealRequest{Reason: ReasonAlert, Detail: "b", At: now.Add(time.Minute)})
	_ = store.RequestSeal(ctx, "h1", SealRequest{Reason: ReasonManual, At: now.Add(20 * time.Minute)})
	_ = store.RequestSeal(ctx, "h1", SealRequest{Reason: ReasonAlert, At: now.Add(-2 * time.Hour)})
	if err := store.RequestSeal(ctx, "h1", SealRequest{Reason: "bad", At: now}); err == nil {
		t.Fatal("bad reason accepted")
	}
	taken, err := store.TakeRequests(ctx, "h1")
	if err != nil || len(taken) != 2 || taken[0].Detail != "a" || taken[1].Reason != ReasonManual {
		t.Fatalf("taken = %+v %v", taken, err)
	}
	if again, _ := store.TakeRequests(ctx, "h1"); len(again) != 0 {
		t.Fatalf("taken twice = %+v", again)
	}
	if err := store.Forget(ctx, "h1"); err != nil {
		t.Fatal(err)
	}
	if list, _ := store.List(ctx, "h1"); len(list) != 0 {
		t.Fatalf("after forget = %d", len(list))
	}
}
