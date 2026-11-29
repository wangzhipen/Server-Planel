package audit

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func (m *memoryStore) Summary(context.Context, Filter) (Summary, error) { return Summary{}, nil }

func TestAuditFiltersHideNoiseAndMatchCategoryTimeAndText(t *testing.T) {
	db, err := migration.Open(filepath.Join(t.TempDir(), "audit.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(NewSQLiteStore(db.Database()))
	now := time.Now().UTC()
	for _, event := range []Event{
		{ID: "1", UserID: "alice", Username: "alice", Action: "api.v8.request", Outcome: "success", CreatedAt: now},
		{ID: "2", UserID: "alice", Username: "alice", Action: "service.restart", Target: "nginx", Outcome: "success", CreatedAt: now},
		{ID: "3", UserID: "bob", Username: "bob", Action: "auth.login", Outcome: "success", CreatedAt: now},
		{ID: "4", UserID: "bob", Username: "bob", Action: "website.settings.save", Target: "example.com", Outcome: "failed", CreatedAt: now.Add(-48 * time.Hour)},
		{ID: "5", UserID: "probe-engine", Action: "host_operation.exec.powershell", Outcome: "failed", CreatedAt: now.Add(-72 * time.Hour)},
	} {
		if err := service.Record(context.Background(), event); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(filter Filter) []string {
		items, err := service.List(context.Background(), filter)
		if err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, item := range items {
			out = append(out, item.ID)
		}
		return out
	}
	if got := ids(Filter{}); len(got) != 3 {
		t.Fatalf("noise should be hidden: %v", got)
	}
	if got := ids(Filter{IncludeSystem: true}); len(got) != 5 {
		t.Fatalf("system view: %v", got)
	}
	if got := ids(Filter{Category: "account"}); len(got) != 1 || got[0] != "3" {
		t.Fatalf("account category: %v", got)
	}
	if got := ids(Filter{Since: now.Add(-24 * time.Hour)}); len(got) != 2 {
		t.Fatalf("since: %v", got)
	}
	if got := ids(Filter{Query: "NGINX"}); len(got) != 1 || got[0] != "2" {
		t.Fatalf("query: %v", got)
	}
	if got := ids(Filter{Outcome: "failed"}); len(got) != 1 || got[0] != "4" {
		t.Fatalf("failed: %v", got)
	}
	summary, err := service.Summary(context.Background(), Filter{})
	if err != nil || summary.Total != 3 || summary.Failed != 1 || summary.Logins != 1 || summary.Users != 2 || summary.Changes != 2 {
		t.Fatalf("summary = %+v, %v", summary, err)
	}
}
