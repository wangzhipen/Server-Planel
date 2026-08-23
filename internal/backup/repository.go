package backup

import (
	"context"
	"database/sql"
	"time"
)

type SQLiteStore struct{ DB *sql.DB }

func NewSQLiteStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{DB: db} }
func (s *SQLiteStore) Create(ctx context.Context, item Record) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO backups (id,kind,name,path,sha256,size,created_at) VALUES (?,?,?,?,?,?,?)`, item.ID, item.Kind, item.Name, item.Path, item.SHA256, item.Size, item.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}
func (s *SQLiteStore) Delete(ctx context.Context, id string) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM backups WHERE id=?`, id)
	return err
}
func (s *SQLiteStore) Get(ctx context.Context, id string) (Record, error) {
	var item Record
	var created string
	err := s.DB.QueryRowContext(ctx, `SELECT id,kind,name,path,sha256,size,created_at FROM backups WHERE id=?`, id).Scan(&item.ID, &item.Kind, &item.Name, &item.Path, &item.SHA256, &item.Size, &created)
	if err != nil {
		return Record{}, err
	}
	item.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
	return item, err
}
func (s *SQLiteStore) List(ctx context.Context, limit int) ([]Record, error) {
	if limit <= 0 || limit > 1000 {
		limit = 50
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM backups ORDER BY created_at DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Record{}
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
