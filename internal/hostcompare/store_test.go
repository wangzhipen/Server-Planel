package hostcompare

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestSQLStoreKeepsTheSwitchAndTheLastResult(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/groups.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	store := NewSQLStore(db)
	check, err := store.Get(ctx, "g1")
	if err != nil || check.Enabled || check.CheckedAt != nil || check.Outliers == nil {
		t.Fatalf("unknown group = %+v %v", check, err)
	}
	if !Due(GroupCheck{Enabled: true}, time.Now()) || Due(check, time.Now()) {
		t.Fatal("due")
	}
	if check, err = store.SetEnabled(ctx, "g1", true); err != nil || !check.Enabled {
		t.Fatalf("enable = %+v %v", check, err)
	}
	at := time.Now().UTC().Truncate(time.Second)
	check.CheckedAt, check.Hosts = &at, 3
	check.Outliers = []Outlier{{HostID: "h3", Name: "web03", Count: 1, Entries: []Entry{{Category: "software", Key: "redis", Value: "7.2", UsualMissing: true}}}}
	if err := store.SaveResult(ctx, check); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetEnabled(ctx, "g1", true); err != nil {
		t.Fatal(err)
	}
	got, err := store.Get(ctx, "g1")
	if err != nil || !got.Enabled || got.Hosts != 3 || len(got.Outliers) != 1 || got.Outliers[0].Entries[0].Key != "redis" || !got.CheckedAt.Equal(at) {
		t.Fatalf("stored = %+v %v", got, err)
	}
	if Due(got, at.Add(time.Hour)) || !Due(got, at.Add(25*time.Hour)) {
		t.Fatal("due after a day")
	}
	if _, err := store.SetEnabled(ctx, "g1", false); err != nil {
		t.Fatal(err)
	}
	if list, err := store.List(ctx); err != nil || len(list) != 1 || list[0].Enabled {
		t.Fatalf("list = %+v %v", list, err)
	}
	if err := store.Forget(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	if list, _ := store.List(ctx); len(list) != 0 {
		t.Fatalf("forgotten = %+v", list)
	}
}
