package auth

import (
	"context"
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

func openUsersDB(t *testing.T) (*Service, *sql.DB) {
	t.Helper()
	migrations, err := migration.Open(filepath.Join(t.TempDir(), "users.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { migrations.Close() })
	return NewService(NewSQLiteStore(migrations.Database()), time.Hour), migrations.Database()
}

func seedHost(t *testing.T, db *sql.DB, id string) {
	t.Helper()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := db.Exec(`INSERT OR IGNORE INTO hosts (id,name,address,ssh_port,rdp_port,os,environment,monitor_type,connection_mode,credential_id,enabled,created_at,updated_at) VALUES (?,?,?,22,3389,'linux','physical','auto','direct',NULL,1,?,?)`, id, id, "127.0.0.1", now, now); err != nil {
		t.Fatal(err)
	}
}

func TestUserCRUDAndLastAdminProtection(t *testing.T) {
	service, _ := openUsersDB(t)
	ctx := context.Background()

	// bootstrap the initial admin
	if _, err := service.BootstrapAdmin(ctx, "root", "root-pass"); err != nil {
		t.Fatal(err)
	}
	// create a member
	member, err := service.CreateUser(ctx, "alice", "alice-pass", "member")
	if err != nil {
		t.Fatal(err)
	}
	if member.Role != "member" || member.Status != "active" {
		t.Fatalf("member projection wrong: %+v", member)
	}
	// list excludes password material
	users, err := service.ListUsers(ctx)
	if err != nil || len(users) != 2 {
		t.Fatalf("list=%d err=%v", len(users), err)
	}
	// change member role to admin then back
	if _, err := service.UpdateUser(ctx, member.ID, "admin", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := service.UpdateUser(ctx, member.ID, "member", ""); err != nil {
		t.Fatal(err)
	}
	// deleting the only admin must fail
	admins, _ := service.ListUsers(ctx)
	var adminID string
	for _, u := range admins {
		if u.Role == "admin" {
			adminID = u.ID
		}
	}
	if err := service.SoftDeleteUser(ctx, adminID); err != ErrLastAdmin {
		t.Fatalf("expected ErrLastAdmin, got %v", err)
	}
	// soft delete the member works
	if err := service.SoftDeleteUser(ctx, member.ID); err != nil {
		t.Fatal(err)
	}
	users, _ = service.ListUsers(ctx)
	if len(users) != 1 {
		t.Fatalf("after soft delete expected 1 active user, got %d", len(users))
	}
	// soft-deleted user cannot authenticate
	if err := service.CheckPassword(ctx, "alice", "alice-pass"); err == nil {
		t.Fatalf("soft-deleted user must not authenticate")
	}
}

func TestUserHostPermissions(t *testing.T) {
	service, db := openUsersDB(t)
	ctx := context.Background()
	seedHost(t, db, "host-1")
	if _, err := service.CreateUser(ctx, "bob", "bob-pass", "member"); err != nil {
		t.Fatal(err)
	}
	users, _ := service.ListUsers(ctx)
	var bobID string
	for _, u := range users {
		if u.Username == "bob" {
			bobID = u.ID
		}
	}
	if err := service.GrantHost(ctx, bobID, "host-1"); err != nil {
		t.Fatal(err)
	}
	ids, err := service.ListUserHosts(ctx, bobID)
	if err != nil || len(ids) != 1 || ids[0] != "host-1" {
		t.Fatalf("grants=%v err=%v", ids, err)
	}
	if err := service.RevokeHost(ctx, bobID, "host-1"); err != nil {
		t.Fatal(err)
	}
	ids, _ = service.ListUserHosts(ctx, bobID)
	if len(ids) != 0 {
		t.Fatalf("revoke failed: %v", ids)
	}
}
