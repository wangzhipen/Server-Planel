package postgres

import (
	"database/sql/driver"
	"testing"
)

func TestRewriteSQLTranslatesLegacyDialectLiterals(t *testing.T) {
	query := rewriteSQL(`UPDATE v88_backup_artifacts SET locked=0,lock_acquired_at='' WHERE id=? AND locked=1`)
	if query != `UPDATE v88_backup_artifacts SET locked = FALSE,lock_acquired_at = NULL WHERE id=$1 AND locked = TRUE` {
		t.Fatalf("rewritten query=%q", query)
	}
}

func TestRewriteSQLPreservesValuesInsideStrings(t *testing.T) {
	query := rewriteSQL(`INSERT INTO tasks(message) VALUES('locked=1?')`)
	if query != `INSERT INTO tasks(message) VALUES('locked=1?')` {
		t.Fatalf("rewritten literal=%q", query)
	}
}

func TestRewriteSQLNumbersPlaceholdersAcrossQuotedSegments(t *testing.T) {
	query := rewriteSQL(`INSERT INTO tasks(name,message,source) VALUES(?, 'literal ?', ?)`)
	if query != `INSERT INTO tasks(name,message,source) VALUES($1, 'literal ?', $2)` {
		t.Fatalf("rewritten placeholders=%q", query)
	}
}

func TestNormalizeArgsMapsWideInsertBooleanColumns(t *testing.T) {
	query := rewriteSQL(`INSERT INTO hosts (id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	args := make([]driver.NamedValue, 13)
	for i := range args {
		args[i] = driver.NamedValue{Ordinal: i + 1, Value: i}
	}
	args[10].Value = 1
	args[2].Value = 1 // address is deliberately numeric here; it must stay numeric.
	normalizeArgs(query, args)
	if enabled, ok := args[10].Value.(bool); !ok || !enabled {
		t.Fatalf("enabled argument was not converted to bool: %#v", args[10].Value)
	}
	if address, ok := args[2].Value.(int); !ok || address != 1 {
		t.Fatalf("non-boolean argument was converted unexpectedly: %#v", args[2].Value)
	}
}

func TestNormalizeArgsMapsAIProviderBooleanColumns(t *testing.T) {
	query := rewriteSQL(`INSERT INTO ai_providers (id,name,kind,base_url,model,reasoning,enabled,api_key_enc,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?)`)
	args := make([]driver.NamedValue, 10)
	for i := range args {
		args[i] = driver.NamedValue{Ordinal: i + 1, Value: 0}
	}
	args[6].Value = 1
	normalizeArgs(query, args)
	if reasoning, ok := args[5].Value.(bool); !ok || reasoning {
		t.Fatalf("reasoning argument was not converted to false bool: %#v", args[5].Value)
	}
	if enabled, ok := args[6].Value.(bool); !ok || !enabled {
		t.Fatalf("enabled argument was not converted to true bool: %#v", args[6].Value)
	}
}

func TestNormalizeArgsMapsProviderCapabilityBooleanColumns(t *testing.T) {
	query := rewriteSQL(`INSERT INTO provider_capabilities (provider,model,supports_chat,supports_tools,supports_stream,supports_json_mode,supports_vision,updated_at) VALUES (?,?,?,?,?,?,?,?) ON CONFLICT(provider,model) DO UPDATE SET supports_chat=excluded.supports_chat,supports_tools=excluded.supports_tools,supports_stream=excluded.supports_stream,supports_json_mode=excluded.supports_json_mode,supports_vision=excluded.supports_vision,updated_at=excluded.updated_at`)
	args := make([]driver.NamedValue, 8)
	for i := range args {
		args[i] = driver.NamedValue{Ordinal: i + 1, Value: 0}
	}
	args[2].Value = 1
	args[4].Value = 1
	normalizeArgs(query, args)
	for _, ordinal := range []int{3, 4, 5, 6, 7} {
		if _, ok := args[ordinal-1].Value.(bool); !ok {
			t.Fatalf("capability argument %d was not converted to bool: %#v", ordinal, args[ordinal-1].Value)
		}
	}
	if value := args[2].Value.(bool); !value {
		t.Fatalf("supports_chat = %v, want true", value)
	}
	if value := args[4].Value.(bool); !value {
		t.Fatalf("supports_stream = %v, want true", value)
	}
}

// guard_hosts.enabled and recovery_points.encrypted are INTEGER columns that
// their stores create at runtime; converting their 0/1 to bool made every
// write fail on PostgreSQL (inspection B8-01 / B8-03).
func TestNormalizeArgsKeepsRuntimeIntegerColumns(t *testing.T) {
	cases := []struct {
		query   string
		ordinal int
	}{
		{`INSERT INTO guard_hosts (host_id, enabled, auditd, discovered, auditd_error, updated_at) VALUES (?,?,?,?,?,?) ON CONFLICT (host_id) DO UPDATE SET enabled = excluded.enabled`, 2},
		{`UPDATE guard_hosts SET enabled = ? WHERE host_id = ?`, 1},
		{`INSERT INTO recovery_points (id,host_id,cluster_id,kind,object,label,source,actor_id,actor,storage,location,size,encrypted,manifest,meta,state,created_at,expires_at,restore,payload) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, 13},
	}
	for _, c := range cases {
		query := rewriteSQL(c.query)
		args := make([]driver.NamedValue, 20)
		for i := range args {
			args[i] = driver.NamedValue{Ordinal: i + 1, Value: 1}
		}
		normalizeArgs(query, args)
		if value, ok := args[c.ordinal-1].Value.(int); !ok || value != 1 {
			t.Fatalf("%s: integer column argument became %#v", c.query, args[c.ordinal-1].Value)
		}
	}
	if query := rewriteSQL(`SELECT host_id FROM guard_hosts WHERE enabled = 1`); query != `SELECT host_id FROM guard_hosts WHERE enabled = 1` {
		t.Fatalf("integer literal was rewritten: %q", query)
	}
	// Other tables keep the boolean conversion.
	query := rewriteSQL(`UPDATE hosts SET enabled = ? WHERE id = ?`)
	args := []driver.NamedValue{{Ordinal: 1, Value: 1}, {Ordinal: 2, Value: 1}}
	normalizeArgs(query, args)
	if value, ok := args[0].Value.(bool); !ok || !value {
		t.Fatalf("hosts.enabled was not converted: %#v", args[0].Value)
	}
}

func TestCompatRewriteCacheAndStats(t *testing.T) {
	before := CompatStats()
	nativeQuery := `SELECT id, username FROM users WHERE id = $1 AND enabled = TRUE`
	if got := rewriteSQL(nativeQuery); got != nativeQuery {
		t.Fatalf("native query altered: %q", got)
	}
	if got := rewriteSQL(nativeQuery); got != nativeQuery {
		t.Fatalf("cached native query altered: %q", got)
	}
	legacyQuery := `SELECT id FROM hosts WHERE name = ? COLLATE NOCASE`
	wantLegacy := `SELECT id FROM hosts WHERE LOWER(name) = LOWER($1)`
	if got := rewriteSQL(legacyQuery); got != wantLegacy {
		t.Fatalf("legacy rewrite = %q, want %q", got, wantLegacy)
	}
	if got := rewriteSQL(legacyQuery); got != wantLegacy {
		t.Fatalf("cached legacy rewrite = %q, want %q", got, wantLegacy)
	}
	after := CompatStats()
	if after.NativePassthrough < before.NativePassthrough+1 {
		t.Fatalf("expected NativePassthrough increment: before=%+v after=%+v", before, after)
	}
	if after.LegacyRewritten < before.LegacyRewritten+1 {
		t.Fatalf("expected LegacyRewritten increment: before=%+v after=%+v", before, after)
	}
	if after.CacheHits < before.CacheHits+2 {
		t.Fatalf("expected CacheHits increment: before=%+v after=%+v", before, after)
	}
}
