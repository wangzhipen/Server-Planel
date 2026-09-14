package diagnostics

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func TestSQLiteSnapshotReportsDurableTables(t *testing.T) {
	path := filepath.Join(t.TempDir(), "panel.db")
	m, err := migration.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Close()
	snapshot, err := SQLite(context.Background(), m.Database(), path)
	if err != nil {
		t.Fatal(err)
	}
	if snapshot.PageCount == 0 || snapshot.PageSize == 0 || snapshot.DatabaseBytes == 0 || snapshot.WALAutoCheckpointPages <= 0 {
		t.Fatalf("invalid page metrics: %+v", snapshot)
	}
	for _, name := range []string{"audit_events", "monitoring_samples", "tasks", "ai_conversations"} {
		if _, ok := snapshot.Rows[name]; !ok {
			t.Fatalf("missing row count %s", name)
		}
	}
}
