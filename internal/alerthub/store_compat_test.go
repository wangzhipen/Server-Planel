package alerthub

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"strings"
	"testing"
)

// stringTimes is a database driver that answers every query with one alert
// row whose timestamps are RFC 3339 strings, as the panel's PostgreSQL
// compatibility layer delivers them.
type stringTimes struct{}

func (stringTimes) Open(string) (driver.Conn, error) { return stringConn{}, nil }

type stringConn struct{}

func (stringConn) Prepare(query string) (driver.Stmt, error) { return stringStmt{query}, nil }
func (stringConn) Close() error                              { return nil }
func (stringConn) Begin() (driver.Tx, error)                 { return nil, driver.ErrSkip }

type stringStmt struct{ query string }

func (stringStmt) Close() error                               { return nil }
func (stringStmt) NumInput() int                              { return -1 }
func (stringStmt) Exec([]driver.Value) (driver.Result, error) { return driver.RowsAffected(0), nil }
func (s stringStmt) Query([]driver.Value) (driver.Rows, error) {
	if strings.Contains(s.query, "COUNT(*)") {
		return &stringRows{columns: []string{"count"}, rows: [][]driver.Value{{int64(1)}}}, nil
	}
	if strings.Contains(s.query, "alert_hub_silences") {
		return &stringRows{columns: strings.Split("id,name,spec,starts_at,ends_at,enabled,created_by,created_at,updated_at", ","), rows: [][]driver.Value{{"s1", "night", "{}", "2026-10-26T08:00:00Z", nil, int64(1), "admin", "2026-10-26T08:00:00Z", "2026-10-26T08:00:00.5Z"}}}, nil
	}
	return &stringRows{columns: strings.Split(eventColumns, ","), rows: [][]driver.Value{{"e1", "host", "k", "critical", "CPU", "", "h1", "firing", int64(2), "2026-10-26T08:03:55.52939004Z", "2026-10-26T08:05:00Z", nil, "2026-10-26T08:03:56Z", "", "", "", nil, "", "", ""}}}, nil
}

type stringRows struct {
	columns []string
	rows    [][]driver.Value
}

func (r *stringRows) Columns() []string { return r.columns }
func (r *stringRows) Close() error      { return nil }
func (r *stringRows) Next(dest []driver.Value) error {
	if len(r.rows) == 0 {
		return io.EOF
	}
	copy(dest, r.rows[0])
	r.rows = r.rows[1:]
	return nil
}

func TestStoreReadsCompatibilityLayerTimestamps(t *testing.T) {
	sql.Register("alerthub-string-times", stringTimes{})
	db, err := sql.Open("alerthub-string-times", "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store := NewPostgresStore(db)
	events, total, err := store.ListEvents(context.Background(), Filter{State: Firing})
	if err != nil || total != 1 || len(events) != 1 || events[0].FirstAt.IsZero() || events[0].NotifiedAt == nil || events[0].ResolvedAt != nil {
		t.Fatalf("events=%+v total=%d err=%v", events, total, err)
	}
	silences, err := store.ListSilences(context.Background())
	if err != nil || len(silences) != 1 || silences[0].StartsAt == nil || silences[0].EndsAt != nil || silences[0].UpdatedAt.IsZero() || !silences[0].Enabled {
		t.Fatalf("silences=%+v err=%v", silences, err)
	}
}
