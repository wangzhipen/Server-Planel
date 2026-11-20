package postgres

import (
	"os"
	"path/filepath"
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

func TestVMLabNameUniquenessAllowsOnlyLiveInstances(t *testing.T) {
	body, err := os.ReadFile("../../internal/migration/postgres_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	schema := string(body)
	create := regexp.MustCompile(`(?is)CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+vmlab_instances\s*\((.*?)\);`)
	match := create.FindStringSubmatch(schema)
	if len(match) != 2 {
		t.Fatal("PostgreSQL schema is missing vmlab_instances")
	}
	if regexp.MustCompile(`(?i)UNIQUE\s*\(\s*name\s*\)`).MatchString(match[1]) {
		t.Fatal("vmlab_instances still blocks a new VM name using a purged tombstone")
	}
	if !regexp.MustCompile(`(?is)ALTER\s+TABLE\s+vmlab_instances\s+DROP\s+CONSTRAINT\s+IF\s+EXISTS\s+vmlab_instances_name_key`).MatchString(schema) {
		t.Fatal("schema upgrade does not remove the old global name constraint")
	}
	if !regexp.MustCompile(`(?is)CREATE\s+UNIQUE\s+INDEX\s+IF\s+NOT\s+EXISTS\s+vmlab_instances_active_name_unique\s+ON\s+vmlab_instances\s*\(\s*name\s*\)\s+WHERE\s+state\s*<>\s*'deleted'`).MatchString(schema) {
		t.Fatal("schema does not preserve uniqueness among non-deleted VM instances")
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

func TestVMLabPostgresSchemaHasRepositoryMappingsAndSafeReferences(t *testing.T) {
	body, err := os.ReadFile("../../internal/migration/postgres_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	schema := string(body)
	expected := map[string][]string{
		"vmlab_capacity":   {"id", "cpu_total", "cpu_host_reserve", "cpu_committed", "memory_total_bytes", "memory_host_reserve_bytes", "memory_committed_bytes", "disk_total_bytes", "disk_host_reserve_bytes", "disk_committed_bytes", "measured_at", "updated_at"},
		"vmlab_images":     {"id", "distribution", "version", "architecture", "format", "source_url", "sha256", "minimum_disk_bytes", "seed_format", "state", "bytes_downloaded", "bytes_total", "cached_path", "verified_at", "created_at", "updated_at"},
		"vmlab_networks":   {"id", "cidr", "gateway", "pool_start", "pool_end", "state", "domain_name", "last_checked_at", "check_reason", "created_at", "updated_at"},
		"vmlab_instances":  {"id", "user_id", "host_id", "task_id", "name", "image_id", "vcpu", "memory_bytes", "disk_bytes", "network_id", "ipv4", "credential_id", "username", "ssh_host_key", "ssh_host_key_private_enc", "state", "reason", "idempotency_key", "config_hash", "config_json", "created_at", "updated_at"},
		"vmlab_ip_leases":  {"network_id", "address", "instance_id", "state", "created_at"},
		"vmlab_disks":      {"id", "instance_id", "kind", "label", "format", "logical_bytes", "path_key", "backing_image_id", "state", "retained", "created_at", "updated_at"},
		"vmlab_operations": {"id", "instance_id", "task_id", "operation", "idempotency_key", "phase", "checkpoint", "state", "payload_json", "reason", "created_at", "updated_at"},
	}
	create := regexp.MustCompile(`(?is)CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+([a-z_][a-z0-9_]*)\s*\((.*?)\);`)
	definitions := map[string]string{}
	for _, match := range create.FindAllStringSubmatch(schema, -1) {
		definitions[match[1]] = match[2]
	}
	column := regexp.MustCompile(`(?im)^\s*([a-z_][a-z0-9_]*)\s+`)
	for table, fields := range expected {
		definition, ok := definitions[table]
		if !ok {
			t.Fatalf("PostgreSQL VM schema is missing %s", table)
		}
		mapped := make(map[string]bool, len(migrationColumns[table]))
		for _, field := range migrationColumns[table] {
			mapped[field] = true
		}
		for _, field := range fields {
			if !mapped[field] || !column.MatchString(definition) || !strings.Contains(strings.ToLower(definition), strings.ToLower(field+" ")) {
				t.Errorf("VM schema field %s.%s lacks a durable repository migration mapping", table, field)
			}
		}
	}
	for table, definition := range definitions {
		if !strings.HasPrefix(table, "vmlab_") {
			continue
		}
		lower := strings.ToLower(definition)
		for _, forbidden := range []string{"domain_xml", "shell_command", "password text", "private_key text"} {
			if strings.Contains(lower, forbidden) {
				t.Errorf("VM schema %s stores or executes forbidden raw input %q", table, forbidden)
			}
		}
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

func TestSoftwareRepairIsSupportedByFreshAndUpgradedSchema(t *testing.T) {
	for _, file := range []string{"../../internal/migration/postgres_schema.sql", "../../internal/migration/postgres_23_to_24.sql"} {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		schema := string(body)
		if !strings.Contains(schema, "DROP CONSTRAINT IF EXISTS software_tasks_operation_check") || !strings.Contains(schema, "CHECK (operation IN ('install','upgrade','repair','uninstall'))") {
			t.Fatal("software repair has no compatible persisted operation constraint", file)
		}
	}
}

func TestVMLabRestartIsSupportedByFreshAndUpgradedSchema(t *testing.T) {
	for _, file := range []string{"../migration/postgres_schema.sql", "../migration/postgres_24_to_25.sql"} {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(body), "CHECK (operation IN ('create','start','stop','restart','delete','retain-delete'))") {
			t.Fatal("restart operation missing from schema contract", file)
		}
	}
}

func TestCredentialOwnershipIsSupportedByFreshAndUpgradedSchema(t *testing.T) {
	for _, file := range []string{"../migration/postgres_schema.sql", "../migration/postgres_25_to_26.sql"} {
		body, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		schema := string(body)
		if !strings.Contains(schema, "owner_id text") || !strings.Contains(schema, "credentials_owner_id_fkey") || !strings.Contains(schema, "credentials_owner_id") {
			t.Fatalf("credential owner schema is incomplete in %s", file)
		}
	}
	if !strings.Contains(string(mustRead(t, "../../internal/migration/postgres_schema.sql")), "INSERT INTO schema_version(version, applied_at) VALUES (28, now())") {
		t.Fatal("fresh schema does not advertise version 28")
	}
}

func TestSystemLogsExistInFreshAndUpgradedPostgresSchemas(t *testing.T) {
	for _, file := range []string{"../migration/postgres_schema.sql", "../migration/postgres_26_to_27.sql"} {
		schema := string(mustRead(t, file))
		if !strings.Contains(schema, "CREATE TABLE IF NOT EXISTS system_logs") || !strings.Contains(schema, "system_logs_created") {
			t.Fatalf("system_logs table/index missing from %s", file)
		}
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return body
}

// A store that creates its own table at runtime with an INTEGER column named
// like a boolean (enabled, encrypted, …) must be listed in integerColumns, or
// the compatibility layer turns its 0/1 into true/false and every write fails.
func TestRuntimeIntegerColumnsAreNotConverted(t *testing.T) {
	schema, err := os.ReadFile("../../internal/migration/postgres_schema.sql")
	if err != nil {
		t.Fatal(err)
	}
	inSchema := regexp.MustCompile(`(?i)CREATE\s+TABLE\s+(?:IF\s+NOT\s+EXISTS\s+)?([a-z_][a-z0-9_]*)`)
	defined := map[string]bool{}
	for _, match := range inSchema.FindAllStringSubmatch(string(schema), -1) {
		defined[strings.ToLower(match[1])] = true
	}
	// One statement: the body stops at the closing parenthesis before ";" or
	// the end of the Go string, and never runs into the next statement.
	create := regexp.MustCompile(`(?is)CREATE\s+TABLE\s+IF\s+NOT\s+EXISTS\s+([a-z_][a-z0-9_]*)\s*\(([^;` + "`" + `]*?)\)\s*(?:;|` + "`" + `)`)
	column := regexp.MustCompile(`(?i)(?:^|,)\s*([a-z_][a-z0-9_]*)\s+INTEGER\b`)
	checked := 0
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			body, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			for _, match := range create.FindAllStringSubmatch(string(body), -1) {
				table := strings.ToLower(match[1])
				if defined[table] {
					continue
				}
				for _, col := range column.FindAllStringSubmatch(match[2], -1) {
					name := strings.ToLower(col[1])
					if !isBooleanColumn(name) {
						continue
					}
					checked++
					listed := false
					for _, known := range integerColumns[table] {
						listed = listed || known == name
					}
					if !listed {
						t.Errorf("%s: runtime table %s has INTEGER column %q that the compatibility layer would convert to bool; add it to integerColumns", path, table, name)
					}
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if checked == 0 {
		t.Fatal("found no runtime INTEGER columns with boolean names; the scan no longer matches the stores")
	}
}
