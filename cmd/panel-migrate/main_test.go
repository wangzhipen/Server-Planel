package main

import (
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/postgres"
)

func TestParseConnectionKeepsCredentialsOutOfDatabaseName(t *testing.T) {
	connection, err := parseConnection("postgresql://panel_user:s3cret@127.0.0.1:5432/server_panel?sslmode=disable")
	if err != nil {
		t.Fatal(err)
	}
	if connection.Database != "server_panel" || connection.User != "panel_user" || connection.Password != "s3cret" || connection.SSLMode != "disable" {
		t.Fatalf("connection=%+v", connection)
	}
	for _, item := range connection.Environment() {
		if strings.HasPrefix(item, "PANEL_DATABASE_URL=") {
			t.Fatal("raw DSN leaked into child environment")
		}
	}
}

func TestParseConnectionRejectsMissingDatabase(t *testing.T) {
	if _, err := parseConnection("postgresql://panel_user@127.0.0.1:5432"); err == nil {
		t.Fatal("missing database was accepted")
	}
}

func TestMigrationDefaultsAndSafeSummary(t *testing.T) {
	if got := postgres.NormalizeSchemaPath(""); got != "internal/migration/postgres_schema.sql" {
		t.Fatalf("schema path=%q", got)
	}
	summary := postgres.ConnectionSummary("postgresql://panel_user:s3cret@127.0.0.1:5432/server_panel?sslmode=disable")
	if summary["database"] != "server_panel" || summary["user"] != "panel_user" {
		t.Fatalf("summary=%v", summary)
	}
	if _, ok := summary["password"]; ok {
		t.Fatal("connection summary leaked password")
	}
}
