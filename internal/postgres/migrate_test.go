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

func TestJoinIdentifiersRejectsUnsafeNames(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("unsafe identifier did not panic")
		}
	}()
	_ = joinIdentifiers([]string{"safe", "bad;drop table users"})
}
