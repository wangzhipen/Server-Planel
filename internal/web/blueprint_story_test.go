package web

import (
	"context"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/blueprint"
)

// A delivered blueprint shows on its host's story line with what it
// delivered first; runs that did not deliver, other hosts and runs outside
// the range do not.
func TestDeliveredBlueprintsJoinTheHostStory(t *testing.T) {
	ctx := context.Background()
	store := blueprint.NewMemoryStore()
	now := time.Now().UTC()
	runs := []blueprint.Run{
		{ID: "r1", HostID: "h1", Status: blueprint.RunSucceeded, Name: blueprint.T("WordPress", "WordPress"), Values: blueprint.Values{"domain": "shop.example.com"}, Sheet: []blueprint.SheetLine{{Label: blueprint.T("访问地址", "Address"), Value: "http://shop.example.com", Link: "http://shop.example.com"}}, UpdatedAt: now.Add(-time.Hour)},
		{ID: "r2", HostID: "h1", Status: blueprint.RunFailed, Name: blueprint.T("静态站点", "Static site"), UpdatedAt: now.Add(-time.Hour)},
		{ID: "r3", HostID: "h2", Status: blueprint.RunSucceeded, Name: blueprint.T("仅数据库", "Database only"), UpdatedAt: now.Add(-time.Hour)},
		{ID: "r4", HostID: "h1", Status: blueprint.RunSucceeded, Name: blueprint.T("反向代理", "Reverse proxy"), UpdatedAt: now.Add(-72 * time.Hour)},
	}
	for _, run := range runs {
		if err := store.Save(ctx, run); err != nil {
			t.Fatal(err)
		}
	}
	services := &Services{Blueprints: &blueprint.Runner{Catalog: blueprint.Builtin(), Store: store}}
	items := blueprintLaunches(services)(ctx, "h1", now.Add(-24*time.Hour), now)
	if len(items) != 1 {
		t.Fatalf("items = %+v; want only the delivered run on h1 in range", items)
	}
	item := items[0]
	if item.Kind != "launch" || item.Title != "WordPress · shop.example.com" || item.TitleEn != "WordPress · shop.example.com" || item.Detail != "http://shop.example.com" || item.ID == "" {
		t.Fatalf("item = %+v", item)
	}
	if got := blueprintLaunches(&Services{})(ctx, "h1", now.Add(-24*time.Hour), now); got != nil {
		t.Fatalf("no runner should give nothing, got %+v", got)
	}
}
