package postgres

import "testing"

func TestMigrationColumnIntersectionAndValueNormalization(t *testing.T) {
	columns := intersectColumns([]string{"id", "enabled", "missing", "created_at"}, map[string]bool{"id": true, "enabled": true, "created_at": true})
	if len(columns) != 3 || columns[1] != "enabled" {
		t.Fatalf("columns=%v", columns)
	}
	if normalizeValue("enabled", int64(1)) != true || normalizeValue("enabled", int64(0)) != false {
		t.Fatal("boolean normalization failed")
	}
	if normalizeValue("password_hash", "ciphertext") != "ciphertext" {
		t.Fatal("ciphertext changed")
	}
}

func TestMigrationNormalizationHandlesSchemaTypedValues(t *testing.T) {
	if normalizeValue("identity_json", "") != "{}" {
		t.Fatal("empty JSON object was not normalized")
	}
	if !isTimestampColumn("worker_heartbeat_at") || !isTimestampColumn("lease_until") {
		t.Fatal("schema timestamps are not recognized")
	}
	if normalizeValue("supports_tools", int64(1)) != true || normalizeValue("supports_tools", int64(0)) != false {
		t.Fatal("provider capability boolean normalization failed")
	}
}

func TestJoinIdentifiersRejectsUnsafeNames(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("unsafe identifier did not panic")
		}
	}()
	_ = joinIdentifiers([]string{"safe", "bad;drop table users"})
}
