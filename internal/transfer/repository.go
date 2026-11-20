package transfer

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

type Repository struct {
	db  *sql.DB
	now func() time.Time
}

func NewRepository(db *sql.DB) *Repository { return &Repository{db: db, now: time.Now} }

func (r *Repository) RecoverRunning(ctx context.Context, now time.Time) error {
	if r == nil || r.db == nil {
		return errors.New("transfer repository is unavailable")
	}
	_, err := r.db.ExecContext(ctx, `UPDATE transfer_tasks SET status=?,updated_at=? WHERE status=?`, Interrupted, now.UTC().Format(time.RFC3339Nano), Running)
	return err
}

func (r *Repository) Create(ctx context.Context, task Task) (Task, error) {
	if r == nil || r.db == nil {
		return Task{}, errors.New("transfer repository is unavailable")
	}
	if task.CreatedAt.IsZero() {
		task.CreatedAt = r.now().UTC()
	}
	task.UpdatedAt = task.CreatedAt
	_, err := r.db.ExecContext(ctx, `INSERT INTO transfer_tasks (id,user_id,source_type,source_host_id,source_path,destination_type,destination_host_id,destination_path,size,transferred,checksum,status,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, task.ID, task.UserID, task.SourceType, task.SourceHostID, task.SourcePath, task.DestinationType, task.DestinationHostID, task.DestinationPath, task.Size, task.Transferred, task.Checksum, task.Status, task.CreatedAt.Format(time.RFC3339Nano), task.UpdatedAt.Format(time.RFC3339Nano))
	return task, err
}
func (r *Repository) Get(ctx context.Context, id string) (Task, error) {
	var t Task
	var created, updated string
	err := r.db.QueryRowContext(ctx, `SELECT id,user_id,source_type,COALESCE(source_host_id,''),source_path,destination_type,COALESCE(destination_host_id,''),COALESCE(destination_path,''),size,transferred,COALESCE(checksum,''),status,created_at,updated_at,COALESCE(last_error,'') FROM transfer_tasks WHERE id=?`, id).Scan(&t.ID, &t.UserID, &t.SourceType, &t.SourceHostID, &t.SourcePath, &t.DestinationType, &t.DestinationHostID, &t.DestinationPath, &t.Size, &t.Transferred, &t.Checksum, &t.Status, &created, &updated, &t.Error)
	if err != nil {
		return Task{}, err
	}
	t.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	t.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return t, nil
}
func (r *Repository) List(ctx context.Context, userID string, status Status) ([]Task, error) {
	query := `SELECT id,user_id,source_type,COALESCE(source_host_id,''),source_path,destination_type,COALESCE(destination_host_id,''),COALESCE(destination_path,''),size,transferred,COALESCE(checksum,''),status,created_at,updated_at,COALESCE(last_error,'') FROM transfer_tasks WHERE user_id=?`
	args := []any{userID}
	if status != "" {
		query += " AND status=?"
		args = append(args, status)
	}
	query += " ORDER BY updated_at DESC"
	rows, err := r.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Task{}
	for rows.Next() {
		var t Task
		var created, updated string
		if err := rows.Scan(&t.ID, &t.UserID, &t.SourceType, &t.SourceHostID, &t.SourcePath, &t.DestinationType, &t.DestinationHostID, &t.DestinationPath, &t.Size, &t.Transferred, &t.Checksum, &t.Status, &created, &updated, &t.Error); err != nil {
			return nil, err
		}
		t.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		t.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		items = append(items, t)
	}
	return items, rows.Err()
}

// ListAll is upgrade-only lifecycle reconciliation.  Normal browser reads
// remain scoped by user through List.
func (r *Repository) ListAll(ctx context.Context) ([]Task, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT id,user_id,source_type,COALESCE(source_host_id,''),source_path,destination_type,COALESCE(destination_host_id,''),COALESCE(destination_path,''),size,transferred,COALESCE(checksum,''),status,created_at,updated_at,COALESCE(last_error,'') FROM transfer_tasks ORDER BY updated_at ASC,id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Task{}
	for rows.Next() {
		var item Task
		var created, updated string
		if err := rows.Scan(&item.ID, &item.UserID, &item.SourceType, &item.SourceHostID, &item.SourcePath, &item.DestinationType, &item.DestinationHostID, &item.DestinationPath, &item.Size, &item.Transferred, &item.Checksum, &item.Status, &created, &updated, &item.Error); err != nil {
			return nil, err
		}
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		items = append(items, item)
	}
	return items, rows.Err()
}
func (r *Repository) Update(ctx context.Context, task Task) error {
	task.UpdatedAt = r.now().UTC()
	_, err := r.db.ExecContext(ctx, `UPDATE transfer_tasks SET transferred=?,checksum=?,status=?,last_error=?,updated_at=? WHERE id=?`, task.Transferred, task.Checksum, task.Status, task.Error, task.UpdatedAt.Format(time.RFC3339Nano), task.ID)
	return err
}
