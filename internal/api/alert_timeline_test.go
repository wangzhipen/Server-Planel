package api

import "testing"

func TestTimelineMergesRepeatedChangesOnly(t *testing.T) {
	items := mergeChanges([]TimelineItem{
		{Kind: "change", Title: "firewall", Detail: "a"},
		{Kind: "change", Title: "firewall", Detail: "b"},
		{Kind: "alert", Title: "cpu"},
		{Kind: "alert", Title: "cpu"},
		{Kind: "change", Title: "firewall", Detail: "c"},
	})
	if len(items) != 4 || items[0].Detail != "a (×2)" || items[3].Detail != "c" {
		t.Fatalf("items=%+v", items)
	}
}
