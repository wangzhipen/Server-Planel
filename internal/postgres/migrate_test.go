package postgres

import (
	"testing"
	"time"
)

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
	for _, column := range []string{"deleted_at", "last_login_at", "password_reset_expires_at"} {
		if got := normalizeValue(column, ""); got != nil {
			t.Errorf("blank %s should map to NULL, got %#v", column, got)
		}
		if got := normalizeValue(column, " \t"); got != nil {
			t.Errorf("whitespace-only %s should map to NULL, got %#v", column, got)
		}
	}
	if got := normalizeValue("updated_at", "2026-10-04T08:09:15Z"); got != time.Date(2026, 10, 4, 8, 9, 15, 0, time.UTC) {
		t.Errorf("valid timestamp was not parsed: %#v", got)
	}
	wantEpoch := time.Unix(1788332364, 445060000).UTC()
	for _, input := range []any{"1788332364.44506", float64(1788332364.44506)} {
		got, ok := normalizeValue("updated_at", input).(time.Time)
		if !ok || got.Unix() != wantEpoch.Unix() || abs(got.Nanosecond()-wantEpoch.Nanosecond()) > 1000 {
			t.Errorf("Unix-seconds timestamp %v was not normalized: %#v", input, got)
		}
	}
	if got := normalizeValue("captured_at", int64(1787806987)); got != time.Unix(1787806987, 0).UTC() {
		t.Errorf("integer Unix-seconds timestamp was not normalized: %#v", got)
	}
	if got := normalizeValue("description", ""); got != "" {
		t.Errorf("non-timestamp blank string changed: %#v", got)
	}
}

func abs(value int) int {
	if value < 0 {
		return -value
	}
	return value
}

func TestJoinIdentifiersRejectsUnsafeNames(t *testing.T) {
	defer func() {
		if recover() == nil {
			t.Fatal("unsafe identifier did not panic")
		}
	}()
	_ = joinIdentifiers([]string{"safe", "bad;drop table users"})
}
