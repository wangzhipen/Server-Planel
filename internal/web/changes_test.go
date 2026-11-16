package web

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/duty"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
)

func TestChangeItemsGroupAndAgeOut(t *testing.T) {
	now := time.Date(2026, 11, 16, 10, 0, 0, 0, time.UTC)
	ctx := context.Background()
	log := inventory.NewMemoryChangeLog()
	record := func(at time.Time, changes ...inventory.Change) {
		if err := log.Record(ctx, "h1", changes, at); err != nil {
			t.Fatal(err)
		}
	}
	record(now.Add(-time.Hour),
		inventory.Change{Category: "account", Key: "key:root:a", Kind: "added", Source: "outside", Sensitive: true},
		inventory.Change{Category: "account", Key: "key:root:b", Kind: "added", Source: "outside", Sensitive: true},
		inventory.Change{Category: "config", Key: "/etc/nginx/nginx.conf", Kind: "changed", Source: "outside"},
		inventory.Change{Category: "unit", Key: "nginx.service", Kind: "changed", Source: "panel"},
	)
	record(now.Add(-48*time.Hour), inventory.Change{Category: "cron", Key: "/etc/cron.d/x", Kind: "added", Source: "outside"})
	record(now.Add(-72*time.Hour), inventory.Change{Category: "firewall", Key: "nftables", Kind: "changed", Source: "outside", Sensitive: true})
	items, err := changeItems(ctx, log, func(id string) string { return "web" }, now)
	if err != nil {
		t.Fatal(err)
	}
	decide, watching := 0, 0
	for _, item := range items {
		switch item.Kind {
		case duty.KindChangeSensitive:
			decide++
			if len(item.Actions) != 2 || item.Params["host"] != "web" {
				t.Fatalf("sensitive item: %+v", item)
			}
			if item.Params["category"] == "account" && item.Params["count"] != "2" {
				t.Fatalf("two keys found together are not one item: %+v", item.Params)
			}
		case duty.KindChangeOutside:
			watching++
		}
	}
	// Two sensitive groups (keys, the 3-day-old firewall) wait for an
	// answer; only the recent ordinary change is watched, the 2-day-old
	// cron entry has aged out.
	if decide != 2 || watching != 1 {
		t.Fatalf("decide %d watching %d: %+v", decide, watching, items)
	}
	if _, err := changeItems(ctx, failingLog{log}, func(id string) string { return id }, now); err == nil {
		t.Fatal("an unreadable change log was not reported")
	}
}

type failingLog struct{ inventory.ChangeLog }

func (failingLog) Pending(context.Context, time.Time) ([]inventory.Change, error) {
	return nil, errors.New("database is down")
}

func TestChangeRowsTagWhoMadeIt(t *testing.T) {
	long := make([]byte, 400)
	for index := range long {
		long[index] = 'x'
	}
	rows := changeRows([]inventory.Change{{Category: "config", Key: "/etc/a", Kind: "changed", After: string(long), Source: "outside", Hint: "ann@203.0.113.9", Sensitive: true}, {Category: "unit", Key: "a.service", Source: "panel", AuditID: "a1"}})
	if rows[0]["source"] != "outside" || rows[0]["loggedIn"] != "ann@203.0.113.9" || rows[0]["sensitive"] != true || len(rows[0]["after"].(string)) > 170 {
		t.Fatalf("outside row: %+v", rows[0])
	}
	if rows[1]["auditId"] != "a1" || rows[1]["ackState"] != nil {
		t.Fatalf("panel row: %+v", rows[1])
	}
}
