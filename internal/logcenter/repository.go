package logcenter

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

type SQLiteStore struct{ DB *sql.DB }

func NewSQLiteStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{DB: db} }

func (s *SQLiteStore) Record(ctx context.Context, entry Entry) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO system_logs (id,source,level,user_id,host_id,task_id,message,created_at) VALUES (?,?,?,?,?,?,?,?)`, entry.ID, entry.Source, entry.Level, nullIfEmpty(entry.UserID), nullIfEmpty(entry.HostID), nullIfEmpty(entry.TaskID), entry.Message, entry.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *SQLiteStore) List(ctx context.Context, filter Filter) ([]Entry, int, error) {
	where, args := []string{"1=1"}, []any{}
	if filter.UserID != "" {
		where, args = append(where, "user_id=?"), append(args, filter.UserID)
	}
	if filter.HostID != "" {
		where, args = append(where, "host_id=?"), append(args, filter.HostID)
	}
	if len(filter.HostIDs) == 0 && filter.UserID != "" && filter.HostID == "" {
		where = append(where, "host_id IS NULL")
	}
	if len(filter.HostIDs) > 0 && filter.HostID == "" {
		placeholders := make([]string, len(filter.HostIDs))
		for i, hostID := range filter.HostIDs {
			placeholders[i] = "?"
			args = append(args, hostID)
		}
		where = append(where, "host_id IN ("+strings.Join(placeholders, ",")+")")
	}
	if filter.Source != "" {
		where, args = append(where, "source=?"), append(args, filter.Source)
	}
	if filter.Level != "" {
		where, args = append(where, "level=?"), append(args, filter.Level)
	}
	if filter.Query != "" {
		where, args = append(where, "message LIKE ?"), append(args, "%"+filter.Query+"%")
	}
	if !filter.From.IsZero() {
		where, args = append(where, "created_at>=?"), append(args, filter.From.UTC().Format(time.RFC3339Nano))
	}
	if !filter.To.IsZero() {
		where, args = append(where, "created_at<=?"), append(args, filter.To.UTC().Format(time.RFC3339Nano))
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM system_logs WHERE "+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, "SELECT id,source,level,COALESCE(user_id,''),COALESCE(host_id,''),COALESCE(task_id,''),message,created_at FROM system_logs WHERE "+clause+" ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?", append(args, limit, filter.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Entry{}
	for rows.Next() {
		var item Entry
		var created string
		if err := rows.Scan(&item.ID, &item.Source, &item.Level, &item.UserID, &item.HostID, &item.TaskID, &item.Message, &created); err != nil {
			return nil, 0, err
		}
		item.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (s *SQLiteStore) PurgeBefore(ctx context.Context, before time.Time) (int, error) {
	result, err := s.DB.ExecContext(ctx, `DELETE FROM system_logs WHERE created_at < ?`, before.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return 0, err
	}
	count, _ := result.RowsAffected()
	return int(count), nil
}

func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}
