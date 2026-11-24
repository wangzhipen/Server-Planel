package postgres

import "testing"

func TestIsNativePGSQL(t *testing.T) {
	native := []string{
		"SELECT id, name FROM hosts WHERE id = $1 AND deleted_at IS NULL",
		"INSERT INTO audit_logs (id, actor) VALUES ($1, $2) ON CONFLICT (id) DO NOTHING",
		"UPDATE settings SET value = $1 WHERE key = $2",
	}
	for _, q := range native {
		if !IsNativePGSQL(q) {
			t.Errorf("expected native PG SQL to pass through unchanged: %s (got %s)", q, rewriteSQL(q))
		}
	}

	legacy := []string{
		"SELECT id FROM hosts WHERE id = ?",
		"INSERT OR REPLACE INTO kv (k, v) VALUES (?, ?)",
	}
	for _, q := range legacy {
		if IsNativePGSQL(q) {
			t.Errorf("expected legacy SQLite query to require rewrite: %s", q)
		}
	}
}

func TestCompatHealthSnapshot(t *testing.T) {
	_ = rewriteSQL("SELECT id FROM hosts WHERE id = $1")
	_ = rewriteSQL("SELECT id FROM hosts WHERE id = ?")
	snap := CompatHealth()
	if snap.TotalQueries == 0 {
		t.Fatalf("expected non-zero TotalQueries")
	}
	if snap.NativeRatio < 0 || snap.NativeRatio > 1 {
		t.Fatalf("unexpected NativeRatio: %v", snap.NativeRatio)
	}
	if snap.CacheHitRatio < 0 || snap.CacheHitRatio > 1 {
		t.Fatalf("unexpected CacheHitRatio: %v", snap.CacheHitRatio)
	}
}
