package auth

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"strings"
	"sync"
	"testing"
)

type postgresBoolFixture struct {
	salt, hash string
	consumed   bool
	expired    bool
}

var (
	registerPostgresBoolFixture sync.Once
	postgresBoolFixtureState    *postgresBoolFixture
)

type postgresBoolDriver struct{}
type postgresBoolConn struct{ state *postgresBoolFixture }
type postgresBoolRows struct {
	columns []string
	values  []driver.Value
	done    bool
}

func (postgresBoolDriver) Open(string) (driver.Conn, error) {
	return &postgresBoolConn{state: postgresBoolFixtureState}, nil
}
func (*postgresBoolConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (*postgresBoolConn) Close() error                        { return nil }
func (*postgresBoolConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }

func (c *postgresBoolConn) QueryContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Rows, error) {
	if strings.Contains(query, "password_salt,password_hash") {
		if !strings.Contains(query, "password_reset_expires_at > CURRENT_TIMESTAMP") {
			return nil, errors.New("recovery validity must be calculated by PostgreSQL")
		}
		if !strings.Contains(query, "expires_at <= CURRENT_TIMESTAMP") {
			return nil, errors.New("account expiry must be checked by PostgreSQL")
		}
		return &postgresBoolRows{
			columns: []string{"id", "username", "role", "password_salt", "password_hash", "enabled", "status", "password_reset_required", "reset_valid", "expired"},
			values:  []driver.Value{"admin-id", "recovery-admin", "admin", c.state.salt, c.state.hash, true, "active", true, !c.state.consumed, c.state.expired},
		}, nil
	}
	if strings.Contains(query, "SELECT id,username,role,enabled") {
		return &postgresBoolRows{
			columns: []string{"id", "username", "role", "enabled"},
			values:  []driver.Value{"admin-id", "recovery-admin", "admin", true},
		}, nil
	}
	return nil, errors.New("unexpected query")
}

func (c *postgresBoolConn) ExecContext(_ context.Context, query string, _ []driver.NamedValue) (driver.Result, error) {
	if !strings.Contains(query, "SET password_reset_expires_at=NULL") {
		return nil, errors.New("unexpected update")
	}
	c.state.consumed = true
	return driver.RowsAffected(1), nil
}

func (r *postgresBoolRows) Columns() []string { return r.columns }
func (*postgresBoolRows) Close() error        { return nil }
func (r *postgresBoolRows) Next(values []driver.Value) error {
	if r.done {
		return io.EOF
	}
	copy(values, r.values)
	r.done = true
	return nil
}

func TestPostgresRecoveryUsesBooleanFieldsAndConsumesTemporaryCredential(t *testing.T) {
	registerPostgresBoolFixture.Do(func() { sql.Register("panel-auth-postgres-bool-fixture", postgresBoolDriver{}) })
	salt, hash, err := hashPassword("temporary")
	if err != nil {
		t.Fatal(err)
	}
	postgresBoolFixtureState = &postgresBoolFixture{salt: salt, hash: hash}
	db, err := sql.Open("panel-auth-postgres-bool-fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewPostgresStore(db)
	ctx := context.Background()
	user, err := store.Authenticate(ctx, "recovery-admin", "temporary")
	if err != nil || !user.Enabled || user.Role != "admin" {
		t.Fatalf("temporary credential login failed: user=%+v err=%v", user, err)
	}
	if _, err := store.Authenticate(ctx, "recovery-admin", "temporary"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("temporary credential must be single-use, got %v", err)
	}
	if user, err := store.User(ctx, "admin-id"); err != nil || !user.Enabled {
		t.Fatalf("PostgreSQL boolean enabled scan failed: user=%+v err=%v", user, err)
	}
}

func TestPostgresExpiredTemporaryAccountCannotSignIn(t *testing.T) {
	registerPostgresBoolFixture.Do(func() { sql.Register("panel-auth-postgres-bool-fixture", postgresBoolDriver{}) })
	salt, hash, err := hashPassword("temporary")
	if err != nil {
		t.Fatal(err)
	}
	postgresBoolFixtureState = &postgresBoolFixture{salt: salt, hash: hash, expired: true}
	db, err := sql.Open("panel-auth-postgres-bool-fixture", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := NewPostgresStore(db).Authenticate(context.Background(), "recovery-admin", "temporary"); !errors.Is(err, ErrUnauthorized) {
		t.Fatalf("expired account signed in: %v", err)
	}
}
