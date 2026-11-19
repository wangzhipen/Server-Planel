package k8s

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	_ "modernc.org/sqlite"
)

func TestExportsToDrop(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	items := []Export{}
	for hours := 0; hours < 10*24; hours++ {
		items = append(items, Export{ID: "a" + time.Duration(hours).String(), Namespace: "shop", At: now.Add(-time.Duration(hours) * time.Hour)})
	}
	items = append(items, Export{ID: "lone", Namespace: "old", At: now.Add(-30 * 24 * time.Hour)})
	drop := map[string]bool{}
	for _, id := range exportsToDrop(items, now) {
		drop[id] = true
	}
	kept := 0
	for _, item := range items {
		if drop[item.ID] {
			continue
		}
		kept++
		if now.Sub(item.At) > 7*24*time.Hour && item.ID != "lone" {
			t.Fatalf("kept %s past a week", item.At)
		}
	}
	if drop["lone"] || kept < 25+6 || kept > 25+8 {
		t.Fatalf("kept %d, lone dropped %v", kept, drop["lone"])
	}
}

func TestExportRoundTrip(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "panel.db"))
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	ctx := context.Background()
	if err := EnsureSchema(ctx, db); err != nil {
		t.Fatal(err)
	}
	seal := func(text string) (string, error) { return "sealed:" + text, nil }
	open := func(text string) (string, error) { return strings.TrimPrefix(text, "sealed:"), nil }
	service := &Service{Store: Store{DB: db}, Seal: seal, Open: open}
	if err := service.Store.Save(ctx, Cluster{ID: "c1", Name: "prod", Mode: "direct", Server: "https://k8s"}, "secret"); err != nil {
		t.Fatal(err)
	}
	at := time.Date(2026, 11, 19, 11, 0, 0, 0, time.UTC)
	objects := []map[string]any{{"kind": "Namespace", "metadata": map[string]any{"name": "shop"}}, {"kind": "Deployment", "metadata": map[string]any{"name": "web", "namespace": "shop"}}}
	if err := service.keepExport(ctx, "c1", "shop", objects, at); err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := db.QueryRow(`SELECT payload FROM k8s_exports`).Scan(&stored); err != nil || !strings.HasPrefix(stored, "sealed:") {
		t.Fatalf("payload not sealed: %q %v", stored, err)
	}
	export, ok := service.ExportBefore(ctx, "c1", "shop", at.Add(time.Minute))
	if !ok || export.Objects != 2 {
		t.Fatalf("export before: %+v %v", export, ok)
	}
	if _, ok := service.ExportBefore(ctx, "c1", "shop", at); ok {
		t.Fatal("an export at the delete's time is not before it")
	}
	admin := hosts.User{ID: "admin", Role: "admin"}
	_, got, err := service.ExportObjects(ctx, admin, export.ID)
	if err != nil || len(got) != 2 {
		t.Fatalf("objects %v %v", got, err)
	}
	if !service.ExportsEnabled(ctx, "c1") {
		t.Fatal("exports are on by default")
	}
	if err := service.SetExports(ctx, admin, "c1", false); err != nil || service.ExportsEnabled(ctx, "c1") {
		t.Fatalf("turning exports off: %v", err)
	}
}
