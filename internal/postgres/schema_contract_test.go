package postgres

import (
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"

	runtimecontract "github.com/dapenginfo/server-panel-v4/internal/runtimecontract"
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
	if CurrentSchemaVersion != runtimecontract.CurrentSchemaVersion {
		t.Fatalf("PostgreSQL repository schema version=%d runtime contract version=%d", CurrentSchemaVersion, runtimecontract.CurrentSchemaVersion)
	}
	versionRows := regexp.MustCompile(`(?i)INSERT\s+INTO\s+schema_version\s*\(\s*version\s*,\s*applied_at\s*\)\s*VALUES\s*\(\s*([0-9]+)\s*,`).FindAllStringSubmatch(schema, -1)
	if len(versionRows) == 0 {
		t.Fatal("PostgreSQL schema does not seed schema_version")
	}
	for _, row := range versionRows {
		version, parseErr := strconv.Atoi(row[1])
		if parseErr != nil || version != runtimecontract.CurrentSchemaVersion {
			t.Fatalf("PostgreSQL schema seed version=%q runtime contract version=%d", row[1], runtimecontract.CurrentSchemaVersion)
		}
	}
}

// TestSchemaMigrationMappingContract makes schema-18 additions fail fast when
// the SQLite-to-PostgreSQL migrator has no column mapping.  The test is
// intentionally schema-driven: a newly added field cannot silently disappear
// merely because a repository still uses a wide legacy INSERT.
func TestSchemaMigrationMappingContract(t *testing.T) {
	body, err := os.ReadFile("../../internal/migration/postgres_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	schema := string(body)
	create := regexp.MustCompile(`(?is)CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+([a-z_][a-z0-9_]*)\s*\((.*?)\);`)
	column := regexp.MustCompile(`(?im)^\s*([a-z_][a-z0-9_]*)\s+(boolean|jsonb|timestamptz)\b`)
	missing := []string{}
	for _, table := range create.FindAllStringSubmatch(schema, -1) {
		mapped := make(map[string]bool, len(migrationColumns[table[1]]))
		for _, name := range migrationColumns[table[1]] {
			mapped[name] = true
		}
		for _, field := range column.FindAllStringSubmatch(table[2], -1) {
			name, kind := field[1], strings.ToLower(field[2])
			if !mapped[name] {
				missing = append(missing, table[1]+"."+name)
			}
			switch kind {
			case "boolean":
				if !isBooleanColumn(name) {
					missing = append(missing, "boolean:"+table[1]+"."+name)
				}
			case "jsonb":
				if !isJSONColumn(name) {
					missing = append(missing, "json:"+table[1]+"."+name)
				}
			case "timestamptz":
				if !isTimestampColumn(name) {
					missing = append(missing, "time:"+table[1]+"."+name)
				}
			}
		}
	}
	if len(missing) > 0 {
		sort.Strings(missing)
		t.Fatalf("PostgreSQL schema fields are not covered by migration/type mapping: %s", strings.Join(missing, ", "))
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

func TestNotificationReadStateAcceptsDerivedAlertIDs(t *testing.T) {
	body, err := os.ReadFile("../../internal/migration/postgres_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	schema := string(body)
	table := regexp.MustCompile(`(?is)CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+notification_read_state\s*\((.*?)\);`).FindStringSubmatch(schema)
	if len(table) != 2 {
		t.Fatal("PostgreSQL schema is missing notification_read_state")
	}
	if regexp.MustCompile(`(?i)notification_id\s+text\s+NOT\s+NULL\s+REFERENCES\s+notifications\s*\(`).MatchString(table[1]) {
		t.Fatal("derived task/deployment/backup/application alert IDs must not require rows in the static notifications table")
	}
	if !regexp.MustCompile(`(?i)ALTER\s+TABLE\s+notification_read_state\s+DROP\s+CONSTRAINT\s+IF\s+EXISTS\s+notification_read_state_notification_id_fkey`).MatchString(schema) {
		t.Fatal("schema upgrade must remove the existing static-notification foreign key")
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
