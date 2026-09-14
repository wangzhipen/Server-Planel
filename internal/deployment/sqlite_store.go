package deployment

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

type SQLiteStore struct {
	db      *sql.DB
	initErr error
}

func NewSQLiteStore(db *sql.DB) *SQLiteStore {
	store := &SQLiteStore{db: db}
	if db != nil {
		store.initErr = store.ensureSchema(context.Background())
	}
	return store
}

func (s *SQLiteStore) ready() error {
	if s == nil || s.db == nil {
		return errors.New("deployment task store is unavailable")
	}
	return s.initErr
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
application_instance_id TEXT NOT NULL DEFAULT '',
status TEXT NOT NULL,
phase TEXT NOT NULL,
progress INTEGER NOT NULL DEFAULT 0,
error TEXT NOT NULL DEFAULT '',
rollback_available INTEGER NOT NULL DEFAULT 0,
recovery_state TEXT NOT NULL DEFAULT '',
retry_of TEXT NOT NULL DEFAULT '',
attempt INTEGER NOT NULL DEFAULT 0,
pre_state TEXT NOT NULL DEFAULT '{}',
applied_steps TEXT NOT NULL DEFAULT '[]',
rollback_steps TEXT NOT NULL DEFAULT '[]',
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
	for _, column := range []struct{ name, definition string }{{"application_instance_id", "TEXT NOT NULL DEFAULT ''"}, {"recovery_state", "TEXT NOT NULL DEFAULT ''"}, {"retry_of", "TEXT NOT NULL DEFAULT ''"}, {"attempt", "INTEGER NOT NULL DEFAULT 0"}, {"pre_state", "TEXT NOT NULL DEFAULT '{}'"}, {"applied_steps", "TEXT NOT NULL DEFAULT '[]'"}, {"rollback_steps", "TEXT NOT NULL DEFAULT '[]'"}} {
		if _, alterErr := s.db.ExecContext(ctx, `ALTER TABLE deployment_tasks ADD COLUMN `+column.name+` `+column.definition); alterErr != nil && !strings.Contains(strings.ToLower(alterErr.Error()), "duplicate column") {
			return alterErr
		}
	}
	return nil
}

func (s *SQLiteStore) Create(ctx context.Context, task Task) (Task, error) {
	if err := s.ready(); err != nil {
		return Task{}, err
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
	normalizeTaskState(&task)
	preState, appliedSteps, rollbackSteps, err := encodeTaskState(task)
	if err != nil {
		return Task{}, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Task{}, err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.ExecContext(ctx, `INSERT INTO deployment_tasks (id,user_id,deployment_id,deployment_name,application_instance_id,host_id,status,phase,progress,error,rollback_available,recovery_state,retry_of,attempt,pre_state,applied_steps,rollback_steps,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, task.ID, task.UserID, task.DeploymentID, task.DeploymentName, task.ApplicationInstanceID, task.HostID, task.Status, task.Phase, task.Progress, task.Error, boolInt(task.RollbackAvailable), task.RecoveryState, task.RetryOf, task.Attempt, preState, appliedSteps, rollbackSteps, task.CreatedAt.Format(time.RFC3339Nano), task.UpdatedAt.Format(time.RFC3339Nano)); err != nil {
		return Task{}, err
	}
	entry := Log{ID: uuid.NewString(), Phase: "queued", Level: "info", Message: "任务已创建，等待用户确认后执行", CreatedAt: task.CreatedAt}
	if _, err = tx.ExecContext(ctx, `INSERT INTO deployment_task_logs (id,task_id,phase,message,level,created_at) VALUES (?,?,?,?,?,?)`, entry.ID, task.ID, entry.Phase, entry.Message, entry.Level, entry.CreatedAt.Format(time.RFC3339Nano)); err != nil {
		return Task{}, err
	}
	if err = tx.Commit(); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, task.ID)
}

func (s *SQLiteStore) Get(ctx context.Context, id string) (Task, error) {
	if err := s.ready(); err != nil {
		return Task{}, err
	}
	row := s.db.QueryRowContext(ctx, `SELECT id,user_id,deployment_id,deployment_name,application_instance_id,host_id,status,phase,progress,error,rollback_available,recovery_state,retry_of,attempt,pre_state,applied_steps,rollback_steps,created_at,updated_at FROM deployment_tasks WHERE id=?`, strings.TrimSpace(id))
	return s.scanTask(row)
}

func (s *SQLiteStore) List(ctx context.Context, userID, hostID string) ([]Task, error) {
	if err := s.ready(); err != nil {
		return nil, err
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
	rows, err := s.db.QueryContext(ctx, `SELECT id,user_id,deployment_id,deployment_name,application_instance_id,host_id,status,phase,progress,error,rollback_available,recovery_state,retry_of,attempt,pre_state,applied_steps,rollback_steps,created_at,updated_at FROM deployment_tasks WHERE `+where+` ORDER BY created_at DESC,id DESC`, args...)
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
	if err := s.ready(); err != nil {
		return Task{}, err
	}
	// Callers advance status and UpdatedAt before persisting the transition.
	// The store records the persisted CAS values on every read. They survive a
	// caller changing status and UpdatedAt in memory, while still rejecting a
	// concurrent writer. For callers that construct a Task directly, fall back
	// to one read before the atomic update.
	expectedStatus := task.expectedStatus
	expectedUpdated := task.expectedUpdatedAt
	if expectedStatus == "" || expectedUpdated.IsZero() {
		current, currentErr := s.Get(ctx, task.ID)
		if currentErr != nil {
			return Task{}, currentErr
		}
		expectedStatus = current.Status
		expectedUpdated = current.UpdatedAt
	}
	if task.UpdatedAt.IsZero() {
		task.UpdatedAt = time.Now().UTC()
	}
	normalizeTaskState(&task)
	preState, appliedSteps, rollbackSteps, err := encodeTaskState(task)
	if err != nil {
		return Task{}, err
	}
	// UpdatedAt is the optimistic-concurrency token read by the caller. A
	// stale worker must not overwrite a newer terminal result or rollback.
	query := `UPDATE deployment_tasks SET status=?,phase=?,progress=?,error=?,rollback_available=?,recovery_state=?,pre_state=?,applied_steps=?,rollback_steps=?,updated_at=? WHERE id=? AND status=?`
	args := []any{task.Status, task.Phase, task.Progress, task.Error, boolInt(task.RollbackAvailable), task.RecoveryState, preState, appliedSteps, rollbackSteps, task.UpdatedAt.Format(time.RFC3339Nano), task.ID, expectedStatus, expectedUpdated.Format(time.RFC3339Nano)}
	query += ` AND updated_at=?`
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return Task{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		latest, latestErr := s.Get(ctx, task.ID)
		if latestErr != nil {
			return Task{}, latestErr
		}
		if latest.Status != task.Status || !latest.UpdatedAt.Equal(expectedUpdated) {
			return Task{}, ErrTaskConflict
		}
		return latest, ErrTaskConflict
	}
	return s.Get(ctx, task.ID)
}

func (s *SQLiteStore) AppendLog(ctx context.Context, taskID string, entry Log) error {
	if err := s.ready(); err != nil {
		return err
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
	if err := s.ready(); err != nil {
		return nil, err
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
	var recoveryState string
	var preStateJSON, appliedStepsJSON, rollbackStepsJSON string
	var created, updated string
	if err := row.Scan(&task.ID, &task.UserID, &task.DeploymentID, &task.DeploymentName, &task.ApplicationInstanceID, &task.HostID, &status, &task.Phase, &task.Progress, &task.Error, &rollback, &recoveryState, &retryOf, &attempt, &preStateJSON, &appliedStepsJSON, &rollbackStepsJSON, &created, &updated); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Task{}, ErrTaskNotFound
		}
		return Task{}, err
	}
	task.Status = Status(status)
	task.RollbackAvailable = rollback != 0
	task.RecoveryState = recoveryState
	task.RetryOf, task.Attempt = retryOf, attempt
	if task.Attempt < 1 {
		task.Attempt = 1
	}
	task.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	task.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	task.expectedStatus = task.Status
	task.expectedUpdatedAt = task.UpdatedAt
	_ = json.Unmarshal([]byte(preStateJSON), &task.PreState)
	_ = json.Unmarshal([]byte(appliedStepsJSON), &task.AppliedSteps)
	_ = json.Unmarshal([]byte(rollbackStepsJSON), &task.RollbackSteps)
	normalizeTaskState(&task)
	task.Manifest, _ = Find(task.DeploymentID)
	return task, nil
}

func encodeTaskState(task Task) (string, string, string, error) {
	preState, err := json.Marshal(sanitizePreState(task.PreState))
	if err != nil {
		return "", "", "", err
	}
	appliedSteps, err := json.Marshal(sanitizeAppliedSteps(task.AppliedSteps))
	if err != nil {
		return "", "", "", err
	}
	rollbackSteps, err := json.Marshal(sanitizeRollbackSteps(task.RollbackSteps))
	if err != nil {
		return "", "", "", err
	}
	return string(preState), string(appliedSteps), string(rollbackSteps), nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
