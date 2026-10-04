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
	if got := normalizeValue("permissions", "host.read, host.write"); got != `["host.read","host.write"]` {
		t.Fatalf("legacy comma-delimited permissions were not preserved as a JSON array: %#v", got)
	}
	if got := normalizeValue("capabilities", "docker.read"); got != `["docker.read"]` {
		t.Fatalf("legacy scalar capability was not normalized to a JSON array: %#v", got)
	}
	if got := normalizeValue("permissions", `["host.read"]`); got != `["host.read"]` {
		t.Fatalf("valid JSON array changed during migration: %#v", got)
	}
	if got := normalizeValue("contract_json", "not-json"); got != "not-json" {
		t.Fatalf("malformed object payload should fail closed rather than be coerced: %#v", got)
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
	if got := normalizeValue("captured_at", int64(1787806987)); got != int64(1787806987) {
		t.Errorf("monitoring Unix-seconds key must remain BIGINT: %#v", got)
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

func TestStaleOrphanAgentEnrollmentsAreTheOnlyOmittedEnrollmentRows(t *testing.T) {
	now := time.Date(2026, 10, 4, 12, 0, 0, 0, time.UTC)
	columns := []string{"token_hash", "expires_at", "used_at", "created_by"}
	row := func(expires, used any) []any { return []any{"hashed-token", expires, used, "deleted-user"} }
	tests := []struct {
		name          string
		values        []any
		creatorExists bool
		wantOmit      bool
	}{
		{name: "expired orphan", values: row("2026-10-04T11:00:00Z", nil), wantOmit: true},
		{name: "consumed orphan", values: row("2026-10-04T13:00:00Z", "2026-10-04T11:30:00Z"), wantOmit: true},
		{name: "active orphan", values: row("2026-10-04T13:00:00Z", nil), wantOmit: false},
		{name: "owned but expired", values: row("2026-10-04T11:00:00Z", nil), creatorExists: true, wantOmit: false},
		{name: "unknown expiry", values: row("invalid", nil), wantOmit: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			creatorIndex := 3
			creator := "deleted-user"
			if test.creatorExists {
				creator = "existing-user"
			}
			test.values[creatorIndex] = creator
			got, reason := shouldOmitStaleOrphanEnrollmentRow(columns, test.values, test.creatorExists, now)
			if got != test.wantOmit {
				t.Fatalf("omit=%v, want %v", got, test.wantOmit)
			}
			if got && reason != staleOrphanEnrollmentOmissionReason {
				t.Fatalf("omission reason=%q", reason)
			}
		})
	}
	if ownershipColumnCount("audit_events") != 0 {
		t.Fatal("historical audit actor IDs must not require a live user row")
	}
}

func TestHistoricalHealthChecksWithoutLiveOwnershipAreOmitted(t *testing.T) {
	tests := []struct {
		name       string
		userExists bool
		hostExists bool
		wantOmit   bool
	}{
		{name: "orphan user", userExists: false, hostExists: true, wantOmit: true},
		{name: "orphan host", userExists: true, hostExists: false, wantOmit: true},
		{name: "both orphaned", userExists: false, hostExists: false, wantOmit: true},
		{name: "valid association", userExists: true, hostExists: true, wantOmit: false},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, reason := shouldOmitOrphanHealthCheckRow(test.userExists, test.hostExists)
			if got != test.wantOmit {
				t.Fatalf("omit=%v, want %v", got, test.wantOmit)
			}
			if got && reason != historicalHealthCheckOmissionReason {
				t.Fatalf("omission reason=%q", reason)
			}
		})
	}
}
