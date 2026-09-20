package postgres

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestCheckedInSchemaMatchesRuntimeVersionAndAIPlanTable(t *testing.T) {
	body, err := os.ReadFile("../../internal/migration/postgres_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	schema := string(body)
	if !strings.Contains(schema, "CREATE TABLE IF NOT EXISTS ai_execution_plans") {
		t.Fatal("PostgreSQL schema is missing ai_execution_plans")
	}
	if !strings.Contains(schema, "VALUES (18, now())") {
		t.Fatalf("PostgreSQL schema does not record runtime version %d", CurrentSchemaVersion)
	}
}

func TestCheckedInSchemaCreatesPluginTableBeforeCompatibilityAlterations(t *testing.T) {
	body, err := os.ReadFile("../../internal/migration/postgres_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	schema := string(body)
	create := strings.Index(schema, "CREATE TABLE IF NOT EXISTS plugins")
	alter := strings.Index(schema, "ALTER TABLE plugins ADD COLUMN IF NOT EXISTS")
	if create < 0 || alter < 0 || create > alter {
		t.Fatal("plugins base table must be created before compatibility ALTER statements")
	}
}

func TestCheckedInSchemaIncludesRuntimeHostPermissionTable(t *testing.T) {
	body, err := os.ReadFile("../../internal/migration/postgres_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	schema := string(body)
	if !strings.Contains(schema, "CREATE TABLE IF NOT EXISTS user_host_permissions") {
		t.Fatal("PostgreSQL runtime schema is missing user_host_permissions")
	}
}

func TestCheckedInSchemaIncludesDatabaseBackupTable(t *testing.T) {
	body, err := os.ReadFile("../../internal/migration/postgres_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(body), "CREATE TABLE IF NOT EXISTS database_backups") {
		t.Fatal("PostgreSQL runtime schema is missing database_backups")
	}
}

func TestCompatibilityBooleanRegistryCoversPostgresSchema(t *testing.T) {
	body, err := os.ReadFile("../../internal/migration/postgres_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	booleanColumn := regexp.MustCompile(`(?im)\b([a-z_][a-z0-9_]*)\s+boolean\b`)
	for _, match := range booleanColumn.FindAllStringSubmatch(string(body), -1) {
		if !isBooleanColumn(match[1]) {
			t.Fatalf("PostgreSQL boolean column %q is missing from the compatibility registry", match[1])
		}
	}
}
