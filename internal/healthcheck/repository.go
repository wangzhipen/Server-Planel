package healthcheck

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"
)

type SQLiteStore struct{ DB *sql.DB }

func NewSQLiteStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{DB: db} }

func (s *SQLiteStore) Create(ctx context.Context, check Check) error {
	items, err := json.Marshal(check.Items)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO health_checks (id,user_id,host_id,score,status,items_json,created_at) VALUES (?,?,?,?,?,?,?)`, check.ID, check.UserID, check.HostID, check.Score, check.Status, string(items), check.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}
func (s *SQLiteStore) Get(ctx context.Context, id string) (Check, error) {
	var c Check
	var items, created string
	err := s.DB.QueryRowContext(ctx, `SELECT id,user_id,host_id,score,status,items_json,created_at FROM health_checks WHERE id=?`, id).Scan(&c.ID, &c.UserID, &c.HostID, &c.Score, &c.Status, &items, &created)
	if err != nil {
		return Check{}, err
	}
	if err := json.Unmarshal([]byte(items), &c.Items); err != nil {
		return Check{}, err
	}
	c.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	return c, err
}
func (s *SQLiteStore) List(ctx context.Context, userID, hostID string, limit int) ([]Check, error) {
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	query := `SELECT id FROM health_checks WHERE 1=1`
	args := []any{}
	if userID != "" {
		query += " AND user_id=?"
		args = append(args, userID)
	}
	if hostID != "" {
		query += " AND host_id=?"
		args = append(args, hostID)
	}
	query += " ORDER BY created_at DESC LIMIT ?"
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Check{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		item, err := s.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *SQLiteStore) ListByHosts(ctx context.Context, userID string, hostIDs []string, limit int) ([]Check, error) {
	if len(hostIDs) == 0 {
		return []Check{}, nil
	}
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	placeholders := make([]string, len(hostIDs))
	args := []any{userID}
	for i, hostID := range hostIDs {
		placeholders[i] = "?"
		args = append(args, hostID)
	}
	query := `SELECT id FROM health_checks WHERE user_id=? AND host_id IN (` + strings.Join(placeholders, ",") + `) ORDER BY created_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Check{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		item, err := s.Get(ctx, id)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
