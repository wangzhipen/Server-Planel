package auth

import (
	"context"
	"testing"
)

func TestRevocationRemovesLegacyMigrationSource(t *testing.T) {
	s, db := openUsersDB(t)
	ctx := context.Background()
	seedHost(t, db, "h")
	if err := s.store.CreateUser(ctx, User{ID: "u", Username: "legacy", Role: RoleUser, Password: "fixture", Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if err := s.GrantHost(ctx, "u", "h"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO user_host_access VALUES ('u','h','2026-11-04T00:00:00Z')"); err != nil {
		t.Fatal(err)
	}
	if err := s.RevokeHost(ctx, "u", "h"); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"user_host_access", "user_host_permissions"} {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM " + table + " WHERE user_id='u' AND host_id='h'").Scan(&n); err != nil {
			t.Fatal(err)
		}
		if n != 0 {
			t.Fatalf("%s retains revoked access", table)
		}
	}
}
