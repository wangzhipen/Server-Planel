package deployment

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

type SQLiteStore struct{ db *sql.DB }

func NewSQLiteStore(db *sql.DB) *SQLiteStore {
	store := &SQLiteStore{db: db}
	if db != nil {
		_ = store.ensureSchema(context.Background())
	}
	return store
}

func (s *SQLiteStore) ensureSchema(ctx context.Context) error {
	if s == nil || s.db == nil {
		return errors.New("deployment task store is unavailable")
	}
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS deployment_tasks (
id TEXT PRIMARY KEY,
user_id TEXT NOT NULL,
deployment_id TEXT NOT NULL,
deployment_name TEXT NOT NULL,
host_id TEXT NOT NULL,
status TEXT NOT NULL,
phase TEXT NOT NULL,
progress INTEGER NOT NULL DEFAULT 0,
error TEXT NOT NULL DEFAULT '',
rollback_available INTEGER NOT NULL DEFAULT 0,
retry_of TEXT NOT NULL DEFAULT '',
attempt INTEGER NOT NULL DEFAULT 0,
created_at TEXT NOT NULL,
updated_at TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS deployment_tasks_user_created ON deployment_tasks(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS deployment_tasks_host_status ON deployment_tasks(host_id, status);
CREATE TABLE IF NOT EXISTS deployment_task_logs (
id TEXT PRIMARY KEY,
task_id TEXT NOT NULL,
phase TEXT NOT NULL,
message TEXT NOT NULL,
level TEXT NOT NULL,
created_at TEXT NOT NULL,
FOREIGN KEY (task_id) REFERENCES deployment_tasks(id) ON DELETE CASCADE
);`)
	if err != nil {
		return err
	}
	for _, column := range []struct{ name, definition string }{{"retry_of", "TEXT NOT NULL DEFAULT ''"}, {"attempt", "INTEGER NOT NULL DEFAULT 0"}} {
		if _, alterErr := s.db.ExecContext(ctx, `ALTER TABLE deployment_tasks ADD COLUMN `+column.name+` `+column.definition); alterErr != nil && !strings.Contains(strings.ToLower(alterErr.Error()), "duplicate column") {
			return alterErr
		}
	}
	return nil
}

func (s *SQLiteStore) Create(ctx context.Context, task Task) (Task, error) {
	if s == nil || s.db == nil {
		return Task{}, errors.New("deployment task store is unavailable")
	}
	if task.ID == "" {
		task.ID = uuid.NewString()
	}
	if task.CreatedAt.IsZero() {
		task.CreatedAt = time.Now().UTC()
	}
	if task.UpdatedAt.IsZero() {
		task.UpdatedAt = task.CreatedAt
	}
	if task.Status == "" {
		task.Status = Pending
	}
	if task.Attempt < 1 {
		task.Attempt = 1
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO deployment_tasks (id,user_id,deployment_id,deployment_name,host_id,status,phase,progress,error,rollback_available,retry_of,attempt,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, task.ID, task.UserID, task.DeploymentID, task.DeploymentName, task.HostID, task.Status, task.Phase, task.Progress, task.Error, boolInt(task.RollbackAvailable), task.RetryOf, task.Attempt, task.CreatedAt.Format(time.RFC3339Nano), task.UpdatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return Task{}, err
	}
	_ = s.AppendLog(ctx, task.ID, Log{Phase: "queued", Level: "info", Message: "任务已创建，等待用户确认后执行", CreatedAt: task.CreatedAt})
	return s.Get(ctx, task.ID)
}

func (s *SQLiteStore) Get(ctx context.Context, id string) (Task, error) {
	if s == nil || s.db == nil {
		return Task{}, errors.New("deployment task store is unavailable")
	}
	row := s.db.QueryRowContext(ctx, `SELECT id,user_id,deployment_id,deployment_name,host_id,status,phase,progress,error,rollback_available,retry_of,attempt,created_at,updated_at FROM deployment_tasks WHERE id=?`, strings.TrimSpace(id))
	return s.scanTask(row)
}

func (s *SQLiteStore) List(ctx context.Context, userID, hostID string) ([]Task, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("deployment task store is unavailable")
	}
	where, args := "1=1", []any{}
	if userID != "" {
		where += " AND user_id=?"
		args = append(args, userID)
	}
	if hostID != "" {
		where += " AND host_id=?"
		args = append(args, hostID)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,user_id,deployment_id,deployment_name,host_id,status,phase,progress,error,rollback_available,retry_of,attempt,created_at,updated_at FROM deployment_tasks WHERE `+where+` ORDER BY created_at DESC,id DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Task{}
	for rows.Next() {
		item, scanErr := s.scanTaskRows(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s *SQLiteStore) Update(ctx context.Context, task Task) (Task, error) {
	if s == nil || s.db == nil {
		return Task{}, errors.New("deployment task store is unavailable")
	}
	if task.UpdatedAt.IsZero() {
		task.UpdatedAt = time.Now().UTC()
	}
	result, err := s.db.ExecContext(ctx, `UPDATE deployment_tasks SET status=?,phase=?,progress=?,error=?,rollback_available=?,updated_at=? WHERE id=?`, task.Status, task.Phase, task.Progress, task.Error, boolInt(task.RollbackAvailable), task.UpdatedAt.Format(time.RFC3339Nano), task.ID)
	if err != nil {
		return Task{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return Task{}, ErrTaskNotFound
	}
	return s.Get(ctx, task.ID)
}

func (s *SQLiteStore) AppendLog(ctx context.Context, taskID string, entry Log) error {
	if s == nil || s.db == nil {
		return errors.New("deployment task store is unavailable")
	}
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO deployment_task_logs (id,task_id,phase,message,level,created_at) SELECT ?,?,?,?,?,? WHERE EXISTS (SELECT 1 FROM deployment_tasks WHERE id=?)`, entry.ID, taskID, entry.Phase, entry.Message, entry.Level, entry.CreatedAt.Format(time.RFC3339Nano), taskID)
	return err
}

func (s *SQLiteStore) Logs(ctx context.Context, taskID string) ([]Log, error) {
	if s == nil || s.db == nil {
		return nil, errors.New("deployment task store is unavailable")
	}
	if _, err := s.Get(ctx, taskID); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id,phase,message,level,created_at FROM deployment_task_logs WHERE task_id=? ORDER BY created_at,id`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Log{}
	for rows.Next() {
		var item Log
		var created string
		if err := rows.Scan(&item.ID, &item.Phase, &item.Message, &item.Level, &created); err != nil {
			return nil, err
		}
		item.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

type scanner interface{ Scan(...any) error }

func (s *SQLiteStore) scanTask(row scanner) (Task, error)        { return scanDeploymentTask(row) }
func (s *SQLiteStore) scanTaskRows(rows *sql.Rows) (Task, error) { return scanDeploymentTask(rows) }

func scanDeploymentTask(row scanner) (Task, error) {
	var task Task
	var status string
	var rollback int
	var retryOf string
	var attempt int
	var created, updated string
	if err := row.Scan(&task.ID, &task.UserID, &task.DeploymentID, &task.DeploymentName, &task.HostID, &status, &task.Phase, &task.Progress, &task.Error, &rollback, &retryOf, &attempt, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Task{}, ErrTaskNotFound
		}
		return Task{}, err
	}
	task.Status = Status(status)
	task.RollbackAvailable = rollback != 0
	task.RetryOf, task.Attempt = retryOf, attempt
	if task.Attempt < 1 {
		task.Attempt = 1
	}
	task.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	task.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	task.Manifest, _ = Find(task.DeploymentID)
	return task, nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
