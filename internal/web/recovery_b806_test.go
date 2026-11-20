package web

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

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

// Entries of JSON lists (Git deploy apps, DNS accounts, MCP servers, AI
// prompts) are kept when deleted and put back by a restore (B8-06).
func TestB806ListItemsRoundTrip(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, statement := range []string{
		`CREATE TABLE settings (key TEXT PRIMARY KEY, value TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE site_ssl_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE ai_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`INSERT INTO settings VALUES ('gitdeploy.apps','[{"id":"a1","name":"shop"},{"id":"a2","name":"blog"}]','x')`,
		`INSERT INTO settings VALUES ('ai.prompts.user.u1','[{"id":"p1","title":"check disk"}]','x')`,
		`INSERT INTO site_ssl_settings VALUES ('dns.accounts','[{"id":"d1","name":"cf","secret":"sealed"}]')`,
		`INSERT INTO ai_settings VALUES ('mcp.servers','[{"id":"m1","name":"docs"}]')`,
	} {
		if _, err := db.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	services := &Services{Database: db}
	user := hosts.User{ID: "u1", Role: "admin"}
	restorer := listItemRestorer{db: db}
	for name, id := range map[string]string{"gitdeploy.delete": "a1", "siteSsl.dnsAccountRemove": "d1", "mcp.server.delete": "m1", "ai.prompt.delete": "p1"} {
		entry := listItems[name]
		if routeKey(name) == "" {
			t.Fatalf("%s: unknown route", name)
		}
		c, _ := gin.CreateTestContext(httptest.NewRecorder())
		c.Params = gin.Params{{Key: entry.param, Value: id}}
		capture, ok := listItemGuard(services, entry)(c, user)
		if !ok {
			t.Fatalf("%s: not guarded", name)
		}
		taken, err := capture.Take(context.Background())
		if err != nil || taken.Meta["list"] != "true" || taken.Meta["label"] == "" {
			t.Fatalf("%s: take %v meta %v", name, err, taken.Meta)
		}
		var snapshot listItemSnapshot
		_ = json.Unmarshal(taken.Payload, &snapshot)
		list, _, _ := readList(context.Background(), db, snapshot.Table, snapshot.Key)
		index := indexOfItem(list, id)
		_ = writeList(context.Background(), db, snapshot.Table, snapshot.Key, append(list[:index], list[index+1:]...), true)
		point := &recovery.Point{Object: id, Meta: taken.Meta}
		restoration, err := restorer.Restore(context.Background(), user, point, taken.Payload, recovery.Options{})
		if err != nil || !restoration.Verified {
			t.Fatalf("%s: restore %v %+v", name, err, restoration)
		}
		if _, err := restorer.Restore(context.Background(), user, point, taken.Payload, recovery.Options{}); err == nil {
			t.Fatalf("%s: restoring twice must refuse", name)
		}
		if err := restorer.Revert(context.Background(), user, point, restoration); err != nil {
			t.Fatal(err)
		}
		if list, _, _ := readList(context.Background(), db, snapshot.Table, snapshot.Key); indexOfItem(list, id) >= 0 {
			t.Fatalf("%s: revert left the entry", name)
		}
	}
	var apps string
	_ = db.QueryRow(`SELECT value FROM settings WHERE key='gitdeploy.apps'`).Scan(&apps)
	if !strings.Contains(apps, `"a2"`) {
		t.Fatalf("other entries were lost: %s", apps)
	}
}
