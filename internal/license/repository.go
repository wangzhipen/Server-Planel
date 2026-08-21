package license

import (
	"context"
	"database/sql"
	"time"
)

type SQLiteStore struct{ DB *sql.DB }

func NewSQLiteStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{DB: db} }
func (s *SQLiteStore) Get(ctx context.Context) (License, error) {
	var item License
	var expires, issued string
	err := s.DB.QueryRowContext(ctx, `SELECT id,version,expires_at,max_agents,max_users,issued_at FROM licenses WHERE id='current'`).Scan(&item.ID, &item.Version, &expires, &item.MaxAgents, &item.MaxUsers, &issued)
	if err != nil {
		return License{}, err
	}
	item.ExpiresAt, err = time.Parse(time.RFC3339Nano, expires)
	if err != nil {
		return License{}, err
	}
	item.IssuedAt, err = time.Parse(time.RFC3339Nano, issued)
	return item, err
}
func (s *SQLiteStore) Save(ctx context.Context, item License) error {
	item.ID = "current"
	_, err := s.DB.ExecContext(ctx, `INSERT INTO licenses (id,version,expires_at,max_agents,max_users,issued_at) VALUES (?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET version=excluded.version,expires_at=excluded.expires_at,max_agents=excluded.max_agents,max_users=excluded.max_users,issued_at=excluded.issued_at`, item.ID, item.Version, item.ExpiresAt.UTC().Format(time.RFC3339Nano), item.MaxAgents, item.MaxUsers, item.IssuedAt.UTC().Format(time.RFC3339Nano))
	return err
}
