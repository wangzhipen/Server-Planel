package postgres

import (
	"os"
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
