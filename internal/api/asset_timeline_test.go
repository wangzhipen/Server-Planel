package api

import (
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/inventory"
)

func TestAssetItemsNamesChangesAndKeepsTheWindow(t *testing.T) {
	at := time.Date(2026, 11, 8, 10, 0, 0, 0, time.UTC)
	changes := []inventory.Change{
		{Category: "system", Key: "kernel", Kind: "changed", Before: "6.8.0-40", After: "6.8.0-45", ChangedAt: at},
		{Category: "software", Key: "mysql", Kind: "added", After: "8.0", ChangedAt: at},
		{Category: "network", Key: "interface:eth1", Kind: "removed", Before: "aa:bb 10.0.0.3/24", ChangedAt: at},
		{Category: "disk", Key: "/data", Kind: "changed", ChangedAt: at.Add(-2 * time.Hour)},
	}
	items := assetItems(changes, at.Add(-time.Hour), at, "h1")
	if len(items) != 3 {
		t.Fatalf("want 3 items in the window, got %d", len(items))
	}
	want := []string{
		"资产变更 / Asset change: kernel 6.8.0-40 → 6.8.0-45",
		"新增资产 / Asset added: mysql 8.0",
		"资产移除 / Asset removed: eth1 aa:bb 10.0.0.3/24",
	}
	for i, title := range want {
		if items[i].Title != title || items[i].Kind != "change" || items[i].HostID != "h1" {
			t.Fatalf("item %d: %+v", i, items[i])
		}
	}
}
