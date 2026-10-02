package main

import (
	"context"
	"os"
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

func TestPostgresBackupToolsKeepDSNCredentialsOutOfArguments(t *testing.T) {
	dsn := "postgresql://panel_user:s3cret%40key@127.0.0.1:5432/server_panel?sslmode=disable"
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	command, err := postgresToolCommand(context.Background(), dsn, executable, "pg_dump", "--format=custom")
	if err != nil {
		t.Fatal(err)
	}
	arguments := strings.Join(command.Args, " ")
	if strings.Contains(arguments, dsn) || strings.Contains(arguments, "s3cret") {
		t.Fatalf("PostgreSQL secret leaked in child argv: %q", arguments)
	}
	environment := strings.Join(command.Env, "\n")
	if !strings.Contains(environment, "PGPASSWORD=s3cret@key") || !strings.Contains(environment, "PGDATABASE=server_panel") || strings.Contains(environment, "PANEL_DATABASE_URL=") {
		t.Fatal("PostgreSQL connection was not passed through parsed libpq environment")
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
