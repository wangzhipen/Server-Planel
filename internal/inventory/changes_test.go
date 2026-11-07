package inventory

import (
	"context"
	"database/sql"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func item(category, key, value string) Item { return Item{Category: category, Key: key, Value: value} }

func TestDiffTracksWhatTheMachineIs(t *testing.T) {
	previous := []Item{
		item("system", "kernel", "6.8.0-40"),
		item("system", "hostname", "web01"),
		item("cpu", "load", "0.1 0.2 0.3"),
		item("memory", "total_bytes", "2047000000"),
		item("memory", "used_bytes", "100"),
		item("disk", "/", `{"device":"/dev/vda1","filesystem":"ext4","mount":"/","totalBytes":42949672960,"freeBytes":1}`),
		item("network", "interface:eth0", `{"name":"eth0","mac":"aa:bb","flags":"up","addresses":["10.0.0.2/24"]}`),
		item("software", "nginx", `{"installed":true,"status":"active","version":"nginx/1.24.0"}`),
		item("software", "redis", `{"installed":true,"status":"active","version":"7.0"}`),
		item("agent", "collected_at", "a"),
	}
	next := []Item{
		item("system", "kernel", "6.8.0-45"),
		item("system", "hostname", "web01"),
		item("cpu", "load", "3 3 3"),
		item("memory", "total_bytes", "2047100000"),
		item("memory", "used_bytes", "999"),
		item("disk", "/", `{"device":"/dev/vda1","filesystem":"ext4","mount":"/","totalBytes":42949672960,"freeBytes":999}`),
		item("network", "interface:eth0", `{"name":"eth0","mac":"aa:bb","flags":"up|running","addresses":["10.0.0.2/24"]}`),
		item("software", "nginx", `{"installed":true,"status":"inactive","version":"nginx/1.26.1"}`),
		item("software", "mysql", `{"installed":true,"status":"active","version":"8.0"}`),
		item("agent", "collected_at", "b"),
	}
	changes := Diff(previous, next)
	got := map[string]Change{}
	for _, change := range changes {
		got[change.Category+"/"+change.Key] = change
	}
	if len(changes) != 4 {
		t.Fatalf("want 4 changes (kernel, nginx, mysql, redis), got %d: %+v", len(changes), changes)
	}
	if c := got["system/kernel"]; c.Kind != "changed" || c.Before != "6.8.0-40" || c.After != "6.8.0-45" {
		t.Fatalf("kernel: %+v", c)
	}
	if c := got["software/nginx"]; c.Kind != "changed" || c.After != "nginx/1.26.1" {
		t.Fatalf("nginx: %+v", c)
	}
	if got["software/mysql"].Kind != "added" || got["software/redis"].Kind != "removed" {
		t.Fatalf("software added/removed: %+v", changes)
	}
}

func TestDiffIgnoresContainerChurnAndMissingCategories(t *testing.T) {
	previous := []Item{
		item("network", "interface:veth12ab", `{"mac":"x","addresses":[]}`),
		item("disk", "/var/lib/docker/overlay2/abc/merged", `{"device":"overlay","filesystem":"overlay","totalBytes":1}`),
		item("disk", "/data", `{"device":"/dev/vdb","filesystem":"xfs","totalBytes":107374182400}`),
		item("software", "nginx", `{"installed":true,"version":"1"}`),
	}
	// This report has no software or disk section at all (a probe failed).
	next := []Item{item("network", "interface:veth99zz", `{"mac":"y","addresses":[]}`)}
	if changes := Diff(previous, next); len(changes) != 0 {
		t.Fatalf("want no changes, got %+v", changes)
	}
}

func TestDiffSeesDiskResizeAndMemoryUpgrade(t *testing.T) {
	previous := []Item{item("disk", "/", `{"device":"/dev/vda1","filesystem":"ext4","totalBytes":42949672960}`), item("memory", "total_bytes", "2147483648")}
	next := []Item{item("disk", "/", `{"device":"/dev/vda1","filesystem":"ext4","totalBytes":107374182400}`), item("memory", "total_bytes", "4294967296")}
	changes := Diff(previous, next)
	if len(changes) != 2 || changes[0].After != "/dev/vda1 ext4 100 GiB" || changes[1].Before != "2 GiB" || changes[1].After != "4 GiB" {
		t.Fatalf("got %+v", changes)
	}
}

func TestServiceRecordsChangesAfterTheFirstReport(t *testing.T) {
	log := NewMemoryChangeLog()
	service := NewService(NewMemoryStore()).WithChangeLog(log)
	ctx := context.Background()
	if err := service.Replace(ctx, "h1", []Item{item("system", "kernel", "a")}); err != nil {
		t.Fatal(err)
	}
	if rows, _ := service.Changes(ctx, "h1", 10); len(rows) != 0 {
		t.Fatalf("baseline recorded as change: %+v", rows)
	}
	if err := service.Replace(ctx, "h1", []Item{item("system", "kernel", "b")}); err != nil {
		t.Fatal(err)
	}
	rows, err := service.Changes(ctx, "h1", 10)
	if err != nil || len(rows) != 1 || rows[0].HostID != "h1" || rows[0].ChangedAt.IsZero() {
		t.Fatalf("got %+v %v", rows, err)
	}
	if _, err := NewService(NewMemoryStore()).Changes(ctx, "h1", 10); err != ErrNoChangeLog {
		t.Fatalf("want ErrNoChangeLog, got %v", err)
	}
}

func TestMemoryChangeLogKeepsNewest(t *testing.T) {
	log := NewMemoryChangeLog()
	for i := 0; i < MaxChangesPerHost+5; i++ {
		_ = log.Record(context.Background(), "h", []Change{{Category: "system", Key: "kernel", Kind: "changed"}}, time.Unix(int64(i), 0))
	}
	rows, _ := log.List(context.Background(), "h", 0)
	if len(rows) != MaxChangesPerHost || rows[0].ChangedAt.Unix() != int64(MaxChangesPerHost+4) {
		t.Fatalf("kept %d, newest %v", len(rows), rows[0].ChangedAt)
	}
}

func TestClipTextKeepsRunesWhole(t *testing.T) {
	if got := clipText("主机名", 4); got != "主" {
		t.Fatalf("got %q", got)
	}
}

func TestSQLChangeLogRoundTripAndTrim(t *testing.T) {
	db, err := sql.Open("sqlite", "file:"+t.TempDir()+"/inv.db")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	changeLog := NewSQLChangeLog(db)
	ctx := context.Background()
	if rows, err := changeLog.List(ctx, "h1", 10); err != nil || len(rows) != 0 {
		t.Fatalf("empty list: %v %v", rows, err)
	}
	base := time.Date(2026, 11, 8, 0, 0, 0, 0, time.UTC)
	for i := 0; i < MaxChangesPerHost+3; i++ {
		if err := changeLog.Record(ctx, "h1", []Change{{Category: "system", Key: "kernel", Kind: "changed", Before: "a", After: "b"}}, base.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	_ = changeLog.Record(ctx, "h2", []Change{{Category: "cpu", Key: "cores", Kind: "added", After: "4"}}, base)
	rows, err := changeLog.List(ctx, "h1", MaxChangesPerHost)
	if err != nil || len(rows) != MaxChangesPerHost {
		t.Fatalf("kept %d rows: %v", len(rows), err)
	}
	if !rows[0].ChangedAt.Equal(base.Add(time.Duration(MaxChangesPerHost+2) * time.Second)) || rows[0].Before != "a" || rows[0].HostID != "h1" {
		t.Fatalf("newest row: %+v", rows[0])
	}
	if other, _ := changeLog.List(ctx, "h2", 10); len(other) != 1 || other[0].After != "4" {
		t.Fatalf("other host: %+v", other)
	}
}
