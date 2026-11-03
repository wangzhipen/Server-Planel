package hosts

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func TestModernGrantCannotBeElevatedByLegacyAccess(t *testing.T) {
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "grants.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, q := range []string{
		"CREATE TABLE user_host_permissions(user_id TEXT,host_id TEXT,level TEXT,expires_at TEXT)",
		"CREATE TABLE user_host_access(user_id TEXT,host_id TEXT)",
		"INSERT INTO user_host_access VALUES ('u','h')",
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatal(err)
		}
	}
	lookup := sqlGrantLevel(db, func(int) string { return "?" })
	if got, err := lookup("u", "h"); err != nil || got != LevelOperate {
		t.Fatalf("legacy-only: %v %v", got, err)
	}
	for _, tc := range []struct {
		level, expiry string
		want          Level
	}{
		{"view", "", LevelView},
		{"view", time.Now().Add(-time.Hour).UTC().Format(time.RFC3339), LevelNone},
		{"operate", time.Now().Add(time.Hour).UTC().Format(time.RFC3339), LevelOperate},
		{"invalid", "", LevelNone},
	} {
		if _, err := db.Exec("DELETE FROM user_host_permissions"); err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec("INSERT INTO user_host_permissions VALUES ('u','h',?,?)", tc.level, tc.expiry); err != nil {
			t.Fatal(err)
		}
		if got, err := lookup("u", "h"); err != nil || got != tc.want {
			t.Errorf("%s expiry=%q: got %v, %v; want %v", tc.level, tc.expiry, got, err, tc.want)
		}
	}
}
