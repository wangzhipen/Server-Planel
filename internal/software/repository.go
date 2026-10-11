package software

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrTaskNotFound      = errors.New("software task does not exist")
	ErrInvalidTransition = errors.New("software task state does not allow this operation")
)

type Store interface {
	Create(context.Context, Task) (Task, error)
	Get(context.Context, string) (Task, error)
	List(context.Context, Filter) ([]Task, int, error)
	MarkRunning(context.Context, string, time.Time) (Task, error)
	UpdateProgress(context.Context, string, string, int, time.Time) (Task, error)
	Finish(context.Context, string, Status, string, string, string, string, *int, time.Time) (Task, error)
	Cancel(context.Context, string, time.Time) (Task, bool, error)
	AppendLog(context.Context, string, string, string, time.Time) error
	Logs(context.Context, string, int, int) ([]Log, error)
	Events(context.Context, string) ([]Event, error)
	RecoverInterrupted(context.Context, time.Time) (int, error)
}

// BatchCreator creates related tasks in one durable transaction. Bundle
// submission requires this stronger contract so partial plans cannot leave
// unowned pending tasks behind after a request or storage failure.
type BatchCreator interface {
	CreateBatch(context.Context, []Task) ([]Task, error)
}

type SQLiteStore struct {
	db  *sql.DB
	now func() time.Time
}

func NewSQLiteStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{db: db, now: time.Now} }

func (s *SQLiteStore) Create(ctx context.Context, task Task) (Task, error) {
	if s == nil || s.db == nil {
		return Task{}, errors.New("software task store is unavailable")
	}
	if task.ID == "" {
		task.ID = uuid.NewString()
	}
	if task.CreatedAt.IsZero() {
		task.CreatedAt = s.now().UTC()
	}
	if task.Status == "" {
		task.Status = Pending
	}
	if task.Phase == "" {
		task.Phase = "queued"
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer tx.Rollback()
	_, err = tx.ExecContext(ctx, `INSERT INTO software_tasks
(id,user_id,host_id,host_name,host_address,operation,software,version,target_dir,status,phase,progress,attempt,cancel_requested,error_code,error_message,message,created_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, task.ID, task.UserID, task.HostID, task.HostName, task.HostAddress, task.Operation, task.Software, task.Version, task.TargetDir, task.Status, task.Phase, task.Progress, task.Attempt, task.CancelRequested, task.ErrorCode, task.ErrorMessage, task.Message, task.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return Task{}, err
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO software_task_events (task_id,event_type,message,created_at) VALUES (?,?,?,?)`, task.ID, "created", "任务已进入部署队列", task.CreatedAt.Format(time.RFC3339Nano)); err != nil {
		return Task{}, err
	}
	if err := tx.Commit(); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, task.ID)
}

func (s *SQLiteStore) CreateBatch(ctx context.Context, tasks []Task) ([]Task, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("software task store is unavailable")
	}
	if len(tasks) == 0 {
		return []Task{}, nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	created := make([]Task, 0, len(tasks))
	for _, task := range tasks {
		if task.ID == "" {
			task.ID = uuid.NewString()
		}
		if task.CreatedAt.IsZero() {
			task.CreatedAt = s.now().UTC()
		}
		if task.Status == "" {
			task.Status = Pending
		}
		if task.Phase == "" {
			task.Phase = "queued"
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO software_tasks
(id,user_id,host_id,host_name,host_address,operation,software,version,target_dir,status,phase,progress,attempt,cancel_requested,error_code,error_message,message,created_at)
VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, task.ID, task.UserID, task.HostID, task.HostName, task.HostAddress, task.Operation, task.Software, task.Version, task.TargetDir, task.Status, task.Phase, task.Progress, task.Attempt, task.CancelRequested, task.ErrorCode, task.ErrorMessage, task.Message, task.CreatedAt.Format(time.RFC3339Nano)); err != nil {
			return nil, err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO software_task_events (task_id,event_type,message,created_at) VALUES (?,?,?,?)`, task.ID, "created", "任务已进入部署队列", task.CreatedAt.Format(time.RFC3339Nano)); err != nil {
			return nil, err
		}
		created = append(created, task)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return created, nil
}

func (s *SQLiteStore) Get(ctx context.Context, id string) (Task, error) {
	if s == nil || s.db == nil {
		return Task{}, errors.New("software task store is unavailable")
	}
	row := s.db.QueryRowContext(ctx, `SELECT id,user_id,host_id,host_name,host_address,operation,software,version,target_dir,status,phase,progress,attempt,cancel_requested,exit_code,error_code,error_message,message,created_at,started_at,finished_at FROM software_tasks WHERE id=?`, id)
	return scanTask(row)
}

func (s *SQLiteStore) List(ctx context.Context, filter Filter) ([]Task, int, error) {
	if s == nil || s.db == nil {
		return nil, 0, errors.New("software task store is unavailable")
	}
	if filter.Limit <= 0 || filter.Limit > 100 {
		filter.Limit = 50
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	where := []string{"1=1"}
	args := []any{}
	if filter.UserID != "" {
		where = append(where, "user_id=?")
		args = append(args, filter.UserID)
	}
	if filter.HostID != "" {
		where = append(where, "host_id=?")
		args = append(args, filter.HostID)
	}
	if filter.Status != "" {
		switch filter.Status {
		case Pending, Running, Success, Failed, Cancelled:
		default:
			return nil, 0, errors.New("software task status filter is invalid")
		}
		where = append(where, "status=?")
		args = append(args, filter.Status)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM software_tasks WHERE "+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id FROM software_tasks WHERE "+clause+" ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?", append(args, filter.Limit, filter.Offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := make([]Task, 0)
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, 0, err
		}
		item, err := s.Get(ctx, id)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, item)
	}
	return items, total, rows.Err()
}

func (s *SQLiteStore) MarkRunning(ctx context.Context, id string, now time.Time) (Task, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE software_tasks SET status=?,phase=?,progress=?,attempt=attempt+1,started_at=?,worker_heartbeat_at=? WHERE id=? AND status=?`, Running, "running", 5, now.UTC().Format(time.RFC3339Nano), now.UTC().Format(time.RFC3339Nano), id, Pending)
	if err != nil {
		return Task{}, err
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return Task{}, ErrInvalidTransition
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO software_task_events (task_id,event_type,message,created_at) VALUES (?,?,?,?)`, id, "started", "任务已开始执行", now.UTC().Format(time.RFC3339Nano)); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

func (s *SQLiteStore) UpdateProgress(ctx context.Context, id, phase string, progress int, now time.Time) (Task, error) {
	if progress < 0 {
		progress = 0
	}
	if progress > 100 {
		progress = 100
	}
	result, err := s.db.ExecContext(ctx, `UPDATE software_tasks SET phase=?,progress=?,worker_heartbeat_at=? WHERE id=? AND status=?`, phase, progress, now.UTC().Format(time.RFC3339Nano), id, Running)
	if err != nil {
		return Task{}, err
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return Task{}, ErrInvalidTransition
	}
	return s.Get(ctx, id)
}

func (s *SQLiteStore) Finish(ctx context.Context, id string, status Status, phase, errorCode, errorMessage, message string, exitCode *int, now time.Time) (Task, error) {
	if status != Success && status != Failed && status != Cancelled {
		return Task{}, errors.New("software task result is invalid")
	}
	progress := 0
	if status == Success {
		progress = 100
	} else if current, err := s.Get(ctx, id); err == nil {
		progress = current.Progress
	}
	result, err := s.db.ExecContext(ctx, `UPDATE software_tasks SET status=?,phase=?,progress=?,finished_at=?,worker_heartbeat_at=?,exit_code=?,error_code=?,error_message=?,message=? WHERE id=? AND status=?`, status, phase, progress, now.UTC().Format(time.RFC3339Nano), now.UTC().Format(time.RFC3339Nano), exitCode, errorCode, errorMessage, message, id, Running)
	if err != nil {
		return Task{}, err
	}
	if count, _ := result.RowsAffected(); count != 1 {
		return Task{}, ErrInvalidTransition
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO software_task_events (task_id,event_type,message,created_at) VALUES (?,?,?,?)`, id, string(status), message, now.UTC().Format(time.RFC3339Nano)); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

func (s *SQLiteStore) Cancel(ctx context.Context, id string, now time.Time) (Task, bool, error) {
	task, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, false, err
	}
	switch task.Status {
	case Pending:
		_, err = s.db.ExecContext(ctx, `UPDATE software_tasks SET status=?,phase=?,cancel_requested=1,finished_at=?,error_code=?,error_message=?,message=? WHERE id=? AND status=?`, Cancelled, "cancelled", now.UTC().Format(time.RFC3339Nano), "TASK_CANCELLED", "任务在开始前已取消", "任务已取消", id, Pending)
		if err != nil {
			return Task{}, false, err
		}
		if _, err := s.db.ExecContext(ctx, `INSERT INTO software_task_events (task_id,event_type,message,created_at) VALUES (?,?,?,?)`, id, "cancelled", "任务在开始前已取消", now.UTC().Format(time.RFC3339Nano)); err != nil {
			return Task{}, false, err
		}
		updated, getErr := s.Get(ctx, id)
		return updated, false, getErr
	case Running:
		_, err = s.db.ExecContext(ctx, `UPDATE software_tasks SET cancel_requested=1,phase=?,worker_heartbeat_at=? WHERE id=? AND status=?`, "cancelling", now.UTC().Format(time.RFC3339Nano), id, Running)
		if err != nil {
			return Task{}, true, err
		}
		updated, getErr := s.Get(ctx, id)
		return updated, true, getErr
	default:
		return Task{}, false, ErrInvalidTransition
	}
}

func (s *SQLiteStore) AppendLog(ctx context.Context, id, stream, message string, now time.Time) error {
	if len(message) > 16<<10 {
		message = message[:16<<10]
	}
	for attempt := 0; attempt < 4; attempt++ {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			if softwareSQLiteRetryable(err) && attempt < 3 {
				time.Sleep(time.Duration(attempt+1) * 5 * time.Millisecond)
				continue
			}
			return err
		}
		_, err = tx.ExecContext(ctx, "INSERT INTO software_task_logs (task_id,sequence,stream,message,created_at) SELECT ?,COALESCE(MAX(sequence),0)+1,?,?,? FROM software_task_logs WHERE task_id=?", id, stream, message, now.UTC().Format(time.RFC3339Nano), id)
		if err == nil {
			err = tx.Commit()
		}
		if err == nil {
			return nil
		}
		_ = tx.Rollback()
		if softwareSQLiteRetryable(err) && attempt < 3 {
			time.Sleep(time.Duration(attempt+1) * 5 * time.Millisecond)
			continue
		}
		return err
	}
	return errors.New("software task log write failed")
}

func softwareSQLiteRetryable(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "database is locked") || strings.Contains(message, "database is busy") || strings.Contains(message, "unique constraint")
}
func nextSequence(ctx context.Context, db *sql.DB, id string) int {
	var sequence int
	_ = db.QueryRowContext(ctx, `SELECT COALESCE(MAX(sequence),0)+1 FROM software_task_logs WHERE task_id=?`, id).Scan(&sequence)
	return sequence
}

func (s *SQLiteStore) Logs(ctx context.Context, id string, after, limit int) ([]Log, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	rows, err := s.db.QueryContext(ctx, `SELECT sequence,stream,message,created_at FROM software_task_logs WHERE task_id=? AND sequence>? ORDER BY sequence ASC LIMIT ?`, id, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Log{}
	for rows.Next() {
		var item Log
		var created string
		if err := rows.Scan(&item.Sequence, &item.Stream, &item.Message, &created); err != nil {
			return nil, err
		}
		item.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *SQLiteStore) Events(ctx context.Context, id string) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT event_type,message,created_at FROM software_task_events WHERE task_id=? ORDER BY created_at ASC,id ASC`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Event{}
	for rows.Next() {
		var item Event
		var created string
		if err := rows.Scan(&item.Type, &item.Message, &created); err != nil {
			return nil, err
		}
		item.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *SQLiteStore) RecoverInterrupted(ctx context.Context, now time.Time) (int, error) {
	result, err := s.db.ExecContext(ctx, `UPDATE software_tasks SET status=?,phase=?,finished_at=?,error_code=?,error_message=?,message=? WHERE status=?`, Failed, "interrupted", now.UTC().Format(time.RFC3339Nano), "TASK_INTERRUPTED", "服务进程重启，无法确认远程最终状态", "任务已标记为中断", Running)
	if err != nil {
		return 0, err
	}
	count, _ := result.RowsAffected()
	return int(count), nil
}

type scanner interface{ Scan(...any) error }

func scanTask(row scanner) (Task, error) {
	var task Task
	var status, created, started, finished string
	var startedNull, finishedNull sql.NullString
	var exitCode sql.NullInt64
	if err := row.Scan(&task.ID, &task.UserID, &task.HostID, &task.HostName, &task.HostAddress, &task.Operation, &task.Software, &task.Version, &task.TargetDir, &status, &task.Phase, &task.Progress, &task.Attempt, &task.CancelRequested, &exitCode, &task.ErrorCode, &task.ErrorMessage, &task.Message, &created, &startedNull, &finishedNull); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Task{}, ErrTaskNotFound
		}
		return Task{}, err
	}
	task.Status = Status(status)
	task.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	started = startedNull.String
	finished = finishedNull.String
	if started != "" {
		task.StartedAt, _ = time.Parse(time.RFC3339Nano, started)
	}
	if finished != "" {
		task.FinishedAt, _ = time.Parse(time.RFC3339Nano, finished)
	}
	if exitCode.Valid {
		value := int(exitCode.Int64)
		task.ExitCode = &value
	}
	return task, nil
}

func taskError(message string) error { return fmt.Errorf("software task: %s", message) }
