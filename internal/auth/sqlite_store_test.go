package auth

import (
	"context"
	"encoding/base64"
	"path/filepath"
	"testing"
	"time"

	"golang.org/x/crypto/scrypt"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func TestSQLiteSessionsPersistOnlyTheTokenHash(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "panel.db")
	migrations, err := migration.Open(databasePath)
	if err != nil {
		t.Fatal(err)
	}
	defer migrations.Close()

	password := "correct-password"
	salt := []byte("1234567890123456")
	hash, err := scrypt.Key([]byte(password), salt, 16384, 8, 1, 64)
	if err != nil {
		t.Fatal(err)
	}
	_, err = migrations.Database().Exec(`INSERT INTO users (id, username, role, password_salt, password_hash, enabled, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, "admin-1", "admin", "admin", base64.StdEncoding.EncodeToString(salt), base64.StdEncoding.EncodeToString(hash), 1, "2026-01-01T00:00:00Z", "2026-01-01T00:00:00Z")
	if err != nil {
		t.Fatal(err)
	}

	service := NewService(NewSQLiteStore(migrations.Database()), time.Hour)
	session, _, err := service.Login(context.Background(), "admin", password)
	if err != nil {
		t.Fatal(err)
	}
	var stored string
	if err := migrations.Database().QueryRow("SELECT token_hash FROM sessions WHERE user_id = ?", "admin-1").Scan(&stored); err != nil {
		t.Fatal(err)
	}
	if stored == session.Token || stored != tokenKey(session.Token) {
		t.Fatalf("stored session token must be the server-side hash, got %q", stored)
	}
	if _, err := service.CurrentUser(context.Background(), session.Token); err != nil {
		t.Fatalf("durable session did not resolve: %v", err)
	}
	if err := service.Logout(context.Background(), session.Token); err != nil {
		t.Fatal(err)
	}
	var remaining int
	if err := migrations.Database().QueryRow("SELECT count(*) FROM sessions").Scan(&remaining); err != nil {
		t.Fatal(err)
	}
	if remaining != 0 {
		t.Fatalf("logout left %d durable sessions", remaining)
	}
}
