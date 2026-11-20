package web

import (
	"context"
	"database/sql"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
	_ "modernc.org/sqlite"
)

// The panel objects that kept nothing when deleted (B8-06, 2026-11
// inspection) now keep their row, and restoring puts it back.
func TestB806PanelObjectsRoundTrip(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range []string{
		`CREATE TABLE v88_backup_offsite_targets (id TEXT PRIMARY KEY, name TEXT, kind TEXT, secret TEXT)`,
		`CREATE TABLE ai_knowledge (id TEXT PRIMARY KEY, problem TEXT, solution TEXT)`,
		`CREATE TABLE k8s_build_sources (id TEXT PRIMARY KEY, cluster_id TEXT, data TEXT)`,
		`INSERT INTO v88_backup_offsite_targets VALUES ('t1','offsite','s3','sealed')`,
		`INSERT INTO ai_knowledge VALUES ('k1','disk full','clean logs')`,
		`INSERT INTO k8s_build_sources VALUES ('s1','c1','{}')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	for name, key := range map[string]string{"backups.offsite.target.delete": "t1", "ai.knowledge.delete": "k1", "k8s.builds.source.delete": "s1"} {
		entry, ok := panelObjects[name]
		if !ok || routeKey(name) == "" {
			t.Fatalf("%s is not guarded", name)
		}
		taken, _, err := recovery.SnapshotRows(context.Background(), db, entry.object, key)
		if err != nil {
			t.Fatalf("%s: snapshot: %v", name, err)
		}
		table := entry.object.Rows[0].Table
		if _, err := db.Exec(`DELETE FROM `+table+` WHERE id=?`, key); err != nil {
			t.Fatal(err)
		}
		if _, err := (recovery.RowsHandler{DB: db}).Restore(context.Background(), hosts.User{ID: "admin-1", Role: "admin"}, &recovery.Point{}, taken.Payload, recovery.Options{}); err != nil {
			t.Fatalf("%s: restore: %v", name, err)
		}
		var count int
		if err := db.QueryRow(`SELECT COUNT(*) FROM `+table+` WHERE id=?`, key).Scan(&count); err != nil || count != 1 {
			t.Fatalf("%s: row not back (count=%d, err=%v)", name, count, err)
		}
	}
}
