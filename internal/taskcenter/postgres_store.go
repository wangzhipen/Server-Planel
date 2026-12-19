package taskcenter

import (
	"context"
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"time"
)

// PostgresStore adds PostgreSQL lease semantics to the shared Store methods.
// The embedded implementation stays behind the Store interface so handlers
// and services do not know the storage engine.
type PostgresStore struct{ *SQLiteStore }

func NewPostgresStore(db *sql.DB) *PostgresStore {
	return &PostgresStore{SQLiteStore: NewSQLiteStore(db)}
}

// CreateRetry locks the durable parent row, not a process mutex. PostgreSQL
// cannot use SQLite's BEGIN IMMEDIATE; serializing siblings under the parent
// also keeps retries idempotent when an older database lacks a unique index.
func (s *PostgresStore) CreateRetry(ctx context.Context, task Task) (Task, error) {
	if s == nil || s.DB == nil || task.RetryOf == "" || task.UserID == "" {
		return Task{}, ErrInvalidTask
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	var parentID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE id=$1 AND user_id=$2 FOR UPDATE`, task.RetryOf, task.UserID).Scan(&parentID)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	var existingID string
	err = tx.QueryRowContext(ctx, `SELECT id FROM tasks WHERE retry_of=$1 AND user_id=$2 ORDER BY attempt DESC,created_at ASC,id ASC LIMIT 1`, task.RetryOf, task.UserID).Scan(&existingID)
	if err == nil {
		if err = tx.Commit(); err != nil {
			return Task{}, err
		}
		return s.Get(ctx, existingID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return Task{}, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO tasks (id,user_id,source,source_id,host_id,name,status,progress,attempt,retry_of,cancel_requested,message,error_message,created_at,updated_at) VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15)`, task.ID, task.UserID, task.Source, task.SourceID, task.HostID, task.Name, task.Status, task.Progress, task.Attempt, task.RetryOf, task.CancelRequested, task.Message, task.ErrorMessage, task.CreatedAt, task.UpdatedAt)
	if err != nil {
		return Task{}, err
	}
	if err = tx.Commit(); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, task.ID)
}

func (s *PostgresStore) Get(ctx context.Context, id string) (Task, error) {
	s.ensureScheduleColumns(ctx)
	var task Task
	var status, source, created, updated, started, finished, leaseOwner, leaseExpires, runAfter sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT id,user_id,source,source_id,host_id,name,status,progress,attempt,priority,run_after,depends_on,timeout_seconds,retry_of,cancel_requested,lease_owner,lease_expires_at,message,error_message,created_at,updated_at,started_at,finished_at FROM tasks WHERE id=$1`, id).Scan(&task.ID, &task.UserID, &source, &task.SourceID, &task.HostID, &task.Name, &status, &task.Progress, &task.Attempt, &task.Priority, &runAfter, &task.DependsOn, &task.TimeoutSeconds, &task.RetryOf, &task.CancelRequested, &leaseOwner, &leaseExpires, &task.Message, &task.ErrorMessage, &created, &updated, &started, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	task.Source, task.Status = Source(source.String), Status(status.String)
	task.RunAfter = parseTime(runAfter)
	task.CreatedAt, task.UpdatedAt = parseTime(created), parseTime(updated)
	task.StartedAt, task.FinishedAt = parseTime(started), parseTime(finished)
	task.LeaseOwner, task.LeaseExpiresAt = leaseOwner.String, parseTime(leaseExpires)
	return task, nil
}

func pgBindPlaceholders(clause string) (string, int) {
	var b strings.Builder
	b.Grow(len(clause) + 8)
	n := 0
	for i := 0; i < len(clause); i++ {
		if clause[i] == '?' {
			n++
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
		} else {
			b.WriteByte(clause[i])
		}
	}
	return b.String(), n
}

func (s *PostgresStore) List(ctx context.Context, filter Filter) ([]Task, int, error) {
	s.ensureScheduleColumns(ctx)
	rawClause, args, err := buildListWhere(filter)
	if err != nil {
		return nil, 0, err
	}
	clause, boundCount := pgBindPlaceholders(rawClause)
	var total int
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM tasks WHERE "+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := filter.Limit
	if limit <= 0 || limit > 100 {
		limit = 50
	}
	offset := filter.Offset
	if offset < 0 {
		offset = 0
	}
	limitParam := "$" + strconv.Itoa(boundCount+1)
	offsetParam := "$" + strconv.Itoa(boundCount+2)
	rows, err := s.DB.QueryContext(ctx, "SELECT id,user_id,source,source_id,host_id,name,status,progress,attempt,priority,run_after,depends_on,timeout_seconds,retry_of,cancel_requested,lease_owner,lease_expires_at,message,error_message,created_at,updated_at,started_at,finished_at FROM tasks WHERE "+clause+" ORDER BY created_at DESC,id DESC LIMIT "+limitParam+" OFFSET "+offsetParam, append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Task{}
	for rows.Next() {
		var task Task
		var status, source, created, updated, started, finished, leaseOwner, leaseExpires, runAfter sql.NullString
		if err := rows.Scan(&task.ID, &task.UserID, &source, &task.SourceID, &task.HostID, &task.Name, &status, &task.Progress, &task.Attempt, &task.Priority, &runAfter, &task.DependsOn, &task.TimeoutSeconds, &task.RetryOf, &task.CancelRequested, &leaseOwner, &leaseExpires, &task.Message, &task.ErrorMessage, &created, &updated, &started, &finished); err != nil {
			return nil, 0, err
		}
		task.Source, task.Status = Source(source.String), Status(status.String)
		task.RunAfter = parseTime(runAfter)
		task.CreatedAt, task.UpdatedAt = parseTime(created), parseTime(updated)
		task.StartedAt, task.FinishedAt = parseTime(started), parseTime(finished)
		task.LeaseOwner, task.LeaseExpiresAt = leaseOwner.String, parseTime(leaseExpires)
		items = append(items, task)
	}
	return items, total, rows.Err()
}

type LeaseStore interface {
	ClaimNext(context.Context, string, time.Duration) (Task, error)
	HeartbeatLease(context.Context, string, string, time.Duration) error
	ReleaseLease(context.Context, string, string) error
	RecoverExpiredLeases(context.Context, time.Time) (int64, error)
}

func (s *PostgresStore) ClaimNext(ctx context.Context, worker string, ttl time.Duration) (Task, error) {
	if s == nil || s.DB == nil || worker == "" || ttl <= 0 {
		return Task{}, ErrUnavailable
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	var id string
	err = tx.QueryRowContext(ctx, `SELECT id FROM tasks
WHERE (
	status='queued'
	AND (run_after IS NULL OR run_after <= CURRENT_TIMESTAMP)
	AND (depends_on = '' OR EXISTS (SELECT 1 FROM tasks dep WHERE dep.id = tasks.depends_on AND dep.status = 'success'))
) OR (status IN ('running','cancelling') AND lease_expires_at IS NOT NULL AND lease_expires_at <= CURRENT_TIMESTAMP)
ORDER BY priority DESC, created_at ASC, id ASC
FOR UPDATE SKIP LOCKED LIMIT 1`).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	now := time.Now().UTC()
	_, err = tx.ExecContext(ctx, `UPDATE tasks SET status='running',lease_owner=$1,lease_expires_at=CURRENT_TIMESTAMP + ($2 * INTERVAL '1 microsecond'),started_at=COALESCE(started_at,$3),updated_at=$3 WHERE id=$4`, worker, ttl.Microseconds(), now, id)
	if err != nil {
		return Task{}, err
	}
	if err = tx.Commit(); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

func (s *PostgresStore) HeartbeatLease(ctx context.Context, id, worker string, ttl time.Duration) error {
	if s == nil || s.DB == nil || id == "" || worker == "" || ttl <= 0 {
		return ErrUnavailable
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE tasks SET lease_expires_at=CURRENT_TIMESTAMP + ($1 * INTERVAL '1 microsecond'),updated_at=CURRENT_TIMESTAMP WHERE id=$2 AND lease_owner=$3 AND status IN ('running','cancelling')`, ttl.Microseconds(), id, worker)
	if err != nil {
		return err
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return ErrDenied
	}
	return nil
}

func (s *PostgresStore) ReleaseLease(ctx context.Context, id, worker string) error {
	if s == nil || s.DB == nil || id == "" || worker == "" {
		return ErrUnavailable
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE tasks SET lease_owner='',lease_expires_at=NULL,updated_at=CURRENT_TIMESTAMP WHERE id=$1 AND lease_owner=$2`, id, worker)
	if err != nil {
		return err
	}
	changed, _ := result.RowsAffected()
	if changed != 1 {
		return ErrDenied
	}
	return nil
}

func (s *PostgresStore) RecoverExpiredLeases(ctx context.Context, now time.Time) (int64, error) {
	if s == nil || s.DB == nil {
		return 0, ErrUnavailable
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE tasks SET status=CASE WHEN source IN ('transfer','software','docker','backup','deployment') THEN 'queued' ELSE 'interrupted' END,lease_owner='',lease_expires_at=NULL,updated_at=$1 WHERE status IN ('running','cancelling') AND lease_expires_at IS NOT NULL AND lease_expires_at <= $1`, now.UTC())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

var _ LeaseStore = (*PostgresStore)(nil)
