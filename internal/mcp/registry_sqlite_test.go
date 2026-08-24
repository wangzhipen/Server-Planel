package mcp

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func TestRegistryPersistsConnectorLifecycleInSQLite(t *testing.T) {
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "mcp.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()
	registry := NewRegistry(migrations.Database())
	manifest := testManifest()
	manifest.ID, manifest.Name = "test-connector", "Test Connector"
	manifest.Tools[0].Connector = manifest.ID
	if err := registry.Register(testConnector{manifest: manifest}); err != nil {
		t.Fatal(err)
	}
	view, err := registry.SetEnabled(context.Background(), manifest.ID, false)
	if err != nil || view.Enabled {
		t.Fatalf("disable view=%#v err=%v", view, err)
	}
	updated, err := registry.Update(context.Background(), manifest.ID, "2.0.0")
	if err != nil || updated.Manifest.Version != "2.0.0" {
		t.Fatalf("update view=%#v err=%v", updated, err)
	}
	if err := registry.Remove(context.Background(), manifest.ID); err != nil {
		t.Fatal(err)
	}
	var count int
	if err := migrations.Database().QueryRow(`SELECT count(*) FROM mcp_connectors WHERE id=?`, manifest.ID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("removed connector rows=%d", count)
	}
}
