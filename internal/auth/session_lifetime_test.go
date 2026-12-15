package auth

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

type execRecorder struct {
	mu    sync.Mutex
	query string
	args  []driver.NamedValue
}

var (
	registerExecRecorder sync.Once
	execRecorderState    = &execRecorder{}
)

type execRecorderDriver struct{}
type execRecorderConn struct{}

func (execRecorderDriver) Open(string) (driver.Conn, error)  { return execRecorderConn{}, nil }
func (execRecorderConn) Prepare(string) (driver.Stmt, error) { return nil, errors.New("unused") }
func (execRecorderConn) Close() error                        { return nil }
func (execRecorderConn) Begin() (driver.Tx, error)           { return nil, errors.New("unused") }
func (execRecorderConn) ExecContext(_ context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	execRecorderState.mu.Lock()
	defer execRecorderState.mu.Unlock()
	execRecorderState.query, execRecorderState.args = query, args
	return driver.RowsAffected(1), nil
}

func TestSessionActivityStopsAtTheLifetime(t *testing.T) {
	registerExecRecorder.Do(func() { sql.Register("auth-exec-recorder", execRecorderDriver{}) })
	database, err := sql.Open("auth-exec-recorder", "")
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()
	store := NewPostgresStore(database).(*postgresStore)
	now := time.Now()
	if err := store.touchSession(context.Background(), "hash", now, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	execRecorderState.mu.Lock()
	defer execRecorderState.mu.Unlock()
	if !strings.Contains(execRecorderState.query, "LEAST(GREATEST(expires_at,$3), created_at + $4::interval)") {
		t.Fatalf("activity must be capped by the session lifetime: %s", execRecorderState.query)
	}
	if len(execRecorderState.args) != 4 || execRecorderState.args[3].Value != "2592000 seconds" {
		t.Fatalf("lifetime argument %+v", execRecorderState.args)
	}
}
