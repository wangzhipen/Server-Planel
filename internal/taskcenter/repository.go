package taskcenter

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"
)

type SQLiteStore struct {
	DB  *sql.DB
	Now func() time.Time
}

func NewSQLiteStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{DB: db, Now: time.Now} }
func (s *SQLiteStore) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *SQLiteStore) Create(ctx context.Context, task Task) (Task, error) {
	if s == nil || s.DB == nil {
		return Task{}, errors.New("task store is unavailable")
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO tasks (id,user_id,source,source_id,host_id,name,status,progress,attempt,retry_of,cancel_requested,message,error_message,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, task.ID, task.UserID, task.Source, task.SourceID, task.HostID, task.Name, task.Status, task.Progress, task.Attempt, task.RetryOf, task.CancelRequested, task.Message, task.ErrorMessage, task.CreatedAt.Format(time.RFC3339Nano), task.UpdatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return Task{}, err
	}
	return task, nil
}

func (s *SQLiteStore) SetStage(ctx context.Context, stage Stage) (Stage, error) {
	if s == nil || s.DB == nil {
		return Stage{}, ErrUnavailable
	}
	if stage.Status == "" {
		stage.Status = "queued"
	}
	if stage.Sequence < 0 || stage.Name == "" {
		return Stage{}, ErrInvalidTask
	}
	now := s.now().UTC()
	if stage.StartedAt.IsZero() && stage.Status == "running" {
		stage.StartedAt = now
	}
	if stage.FinishedAt.IsZero() && (stage.Status == "success" || stage.Status == "failed" || stage.Status == "cancelled" || stage.Status == "skipped") {
		stage.FinishedAt = now
	}
	var currentStatus string
	var currentStarted, currentFinished sql.NullString
	lookupErr := s.DB.QueryRowContext(ctx, `SELECT status,started_at,finished_at FROM task_stages WHERE task_id=? AND sequence=?`, stage.TaskID, stage.Sequence).Scan(&currentStatus, &currentStarted, &currentFinished)
	exists := lookupErr == nil
	if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
		return Stage{}, lookupErr
	}
	if exists {
		if !validStageTransition(currentStatus, stage.Status) {
			return Stage{}, ErrInvalidTransition
		}
		if stage.StartedAt.IsZero() {
			stage.StartedAt = parseTime(currentStarted)
		}
		if stage.FinishedAt.IsZero() {
			stage.FinishedAt = parseTime(currentFinished)
		}
		_, err := s.DB.ExecContext(ctx, `UPDATE task_stages SET name=?,status=?,progress=?,message=?,started_at=COALESCE(?,started_at),finished_at=COALESCE(?,finished_at) WHERE task_id=? AND sequence=?`, stage.Name, stage.Status, stage.Progress, stage.Message, nullableTaskTime(stage.StartedAt), nullableTaskTime(stage.FinishedAt), stage.TaskID, stage.Sequence)
		if err != nil {
			return Stage{}, err
		}
	} else {
		_, err := s.DB.ExecContext(ctx, `INSERT INTO task_stages (task_id,sequence,name,status,progress,message,started_at,finished_at) VALUES (?,?,?,?,?,?,?,?)`, stage.TaskID, stage.Sequence, stage.Name, stage.Status, stage.Progress, stage.Message, nullableTaskTime(stage.StartedAt), nullableTaskTime(stage.FinishedAt))
		if err != nil {
			return Stage{}, err
		}
		return stage, nil
	}
	var started, finished sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT task_id,sequence,name,status,progress,message,started_at,finished_at FROM task_stages WHERE task_id=? AND sequence=?`, stage.TaskID, stage.Sequence).Scan(&stage.TaskID, &stage.Sequence, &stage.Name, &stage.Status, &stage.Progress, &stage.Message, &started, &finished)
	if err != nil {
		return Stage{}, err
	}
	stage.StartedAt, stage.FinishedAt = parseTime(started), parseTime(finished)
	return stage, nil
}

func validStageTransition(current, next string) bool {
	if current == "" || current == next {
		return true
	}
	switch current {
	case "queued":
		return next == "running" || next == "success" || next == "failed" || next == "cancelled" || next == "skipped"
	case "running":
		return next == "success" || next == "failed" || next == "cancelled"
	default:
		return false
	}
}

func (s *SQLiteStore) Stages(ctx context.Context, taskID string) ([]Stage, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT task_id,sequence,name,status,progress,message,started_at,finished_at FROM task_stages WHERE task_id=? ORDER BY sequence ASC`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Stage{}
	for rows.Next() {
		var item Stage
		var started, finished sql.NullString
		if err := rows.Scan(&item.TaskID, &item.Sequence, &item.Name, &item.Status, &item.Progress, &item.Message, &started, &finished); err != nil {
			return nil, err
		}
		item.StartedAt, item.FinishedAt = parseTime(started), parseTime(finished)
		items = append(items, item)
	}
	return items, rows.Err()
}

func nullableTaskTime(value time.Time) any {
	if value.IsZero() {
		return nil
	}
	return value.UTC().Format(time.RFC3339Nano)
}

func (s *SQLiteStore) Get(ctx context.Context, id string) (Task, error) {
	var task Task
	var status, source, created, updated, started, finished sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT id,user_id,source,source_id,host_id,name,status,progress,attempt,retry_of,cancel_requested,message,error_message,created_at,updated_at,started_at,finished_at FROM tasks WHERE id=?`, id).Scan(&task.ID, &task.UserID, &source, &task.SourceID, &task.HostID, &task.Name, &status, &task.Progress, &task.Attempt, &task.RetryOf, &task.CancelRequested, &task.Message, &task.ErrorMessage, &created, &updated, &started, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	task.Source, task.Status = Source(source.String), Status(status.String)
	task.CreatedAt = parseTime(created)
	task.UpdatedAt = parseTime(updated)
	task.StartedAt = parseTime(started)
	task.FinishedAt = parseTime(finished)
	return task, nil
}

// FindRetry returns the durable child created for a parent task.  Retry
// requests can be repeated after a browser reconnect or process restart; the
// parent/user predicate prevents another user from observing a retry record.
func (s *SQLiteStore) FindRetry(ctx context.Context, parentID, userID string) (Task, error) {
	if s == nil || s.DB == nil || strings.TrimSpace(parentID) == "" || strings.TrimSpace(userID) == "" {
		return Task{}, ErrNotFound
	}
	var id string
	err := s.DB.QueryRowContext(ctx, `SELECT id FROM tasks WHERE retry_of=? AND user_id=? ORDER BY attempt DESC,created_at ASC,id ASC LIMIT 1`, parentID, userID).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

// CreateRetry serializes the durable parent lookup and child insert with an
// IMMEDIATE SQLite transaction. This remains idempotent on legacy databases
// where migration cannot add a unique index without rewriting duplicate rows.
func (s *SQLiteStore) CreateRetry(ctx context.Context, task Task) (Task, error) {
	if s == nil || s.DB == nil {
		return Task{}, errors.New("task store is unavailable")
	}
	connection, err := s.DB.Conn(ctx)
	if err != nil {
		return Task{}, err
	}
	defer connection.Close()
	if _, err = connection.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return Task{}, err
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = connection.ExecContext(context.Background(), "ROLLBACK")
		}
	}()
	var existingID string
	lookupErr := connection.QueryRowContext(ctx, `SELECT id FROM tasks WHERE retry_of=? AND user_id=? ORDER BY attempt DESC,created_at ASC,id ASC LIMIT 1`, task.RetryOf, task.UserID).Scan(&existingID)
	if lookupErr == nil {
		if _, err = connection.ExecContext(ctx, "COMMIT"); err != nil {
			return Task{}, err
		}
		committed = true
		return s.Get(ctx, existingID)
	}
	if !errors.Is(lookupErr, sql.ErrNoRows) {
		return Task{}, lookupErr
	}
	_, err = connection.ExecContext(ctx, `INSERT INTO tasks (id,user_id,source,source_id,host_id,name,status,progress,attempt,retry_of,cancel_requested,message,error_message,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, task.ID, task.UserID, task.Source, task.SourceID, task.HostID, task.Name, task.Status, task.Progress, task.Attempt, task.RetryOf, task.CancelRequested, task.Message, task.ErrorMessage, task.CreatedAt.Format(time.RFC3339Nano), task.UpdatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return Task{}, err
	}
	if _, err = connection.ExecContext(ctx, "COMMIT"); err != nil {
		return Task{}, err
	}
	committed = true
	return task, nil
}

func (s *SQLiteStore) List(ctx context.Context, filter Filter) ([]Task, int, error) {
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
	if filter.Status != "" {
		if !validStatus(filter.Status) {
			return nil, 0, ErrInvalidTask
		}
		where, args = append(where, "status=?"), append(args, filter.Status)
	}
	clause := strings.Join(where, " AND ")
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
	rows, err := s.DB.QueryContext(ctx, "SELECT id FROM tasks WHERE "+clause+" ORDER BY updated_at DESC,id DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Task{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, 0, err
		}
		task, err := s.Get(ctx, id)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, task)
	}
	return items, total, rows.Err()
}

func (s *SQLiteStore) Transition(ctx context.Context, id string, status Status, message string, now time.Time) (Task, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if !validTransition(current.Status, status) {
		return Task{}, ErrInvalidTransition
	}
	started, finished := "", ""
	if !current.StartedAt.IsZero() {
		started = current.StartedAt.Format(time.RFC3339Nano)
	}
	if status == Running && started == "" {
		started = now.Format(time.RFC3339Nano)
	}
	if status == Success || status == Failed || status == Cancelled || status == Interrupted {
		finished = now.Format(time.RFC3339Nano)
	}
	// Keep the optional timestamp parameters type-safe for PostgreSQL as well
	// as SQLite.  A CASE expression that compares an untyped empty string to a
	// timestamptz parameter can be accepted by SQLite but rejected by pgx while
	// a source task is being cancelled or completed.  NULLIF + COALESCE lets
	// the target column provide the timestamp type and retains the old value
	// when no lifecycle boundary is reached.
	result, err := s.DB.ExecContext(ctx, `UPDATE tasks SET status=?,message=?,updated_at=?,started_at=COALESCE(NULLIF(?,''),started_at),finished_at=COALESCE(NULLIF(?,''),finished_at) WHERE id=? AND status=?`, status, message, now.Format(time.RFC3339Nano), started, finished, id, current.Status)
	if err != nil {
		return Task{}, err
	}
	if affected, rowsErr := result.RowsAffected(); rowsErr == nil && affected == 0 {
		latest, latestErr := s.Get(ctx, id)
		if latestErr != nil {
			return Task{}, latestErr
		}
		if latest.Status == status {
			return latest, nil
		}
		return Task{}, ErrInvalidTransition
	}
	return s.Get(ctx, id)
}

func (s *SQLiteStore) RequestCancel(ctx context.Context, id string, now time.Time) (Task, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if current.Terminal() || current.Status == Success || current.Status == Failed || current.Status == Cancelled {
		return Task{}, ErrInvalidTransition
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE tasks SET cancel_requested=1,updated_at=? WHERE id=? AND status IN ('queued','running','paused','cancelling')`, now.Format(time.RFC3339Nano), id)
	if err != nil {
		return Task{}, err
	}
	if affected, rowsErr := result.RowsAffected(); rowsErr == nil && affected == 0 {
		latest, latestErr := s.Get(ctx, id)
		if latestErr != nil {
			return Task{}, latestErr
		}
		// Repeating an already persisted request is idempotent, while a
		// concurrent terminal transition must be surfaced to the caller.
		if latest.CancelRequested && !latest.Terminal() {
			return latest, nil
		}
		return Task{}, ErrInvalidTransition
	}
	return s.Get(ctx, id)
}

func (s *SQLiteStore) UpdateFields(ctx context.Context, id string, status Status, progress int, message, errorMessage string, now time.Time) (Task, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if !validTransition(current.Status, status) {
		return Task{}, ErrInvalidTransition
	}
	if progress < 0 {
		progress = current.Progress
	}
	if progress > 100 {
		progress = 100
	}
	started, finished := "", ""
	if !current.StartedAt.IsZero() {
		started = current.StartedAt.Format(time.RFC3339Nano)
	}
	if status == Running && started == "" {
		started = now.Format(time.RFC3339Nano)
	}
	if status == Success || status == Failed || status == Cancelled || status == Interrupted {
		finished = now.Format(time.RFC3339Nano)
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE tasks SET status=?,progress=?,message=?,error_message=?,updated_at=?,started_at=COALESCE(NULLIF(?,''),started_at),finished_at=COALESCE(NULLIF(?,''),finished_at) WHERE id=? AND status=?`, status, progress, message, errorMessage, now.Format(time.RFC3339Nano), started, finished, id, current.Status)
	if err != nil {
		return Task{}, err
	}
	if affected, rowsErr := result.RowsAffected(); rowsErr == nil && affected == 0 {
		latest, latestErr := s.Get(ctx, id)
		if latestErr != nil {
			return Task{}, latestErr
		}
		if latest.Status != status {
			return Task{}, ErrInvalidTransition
		}
		// Another writer made the same transition. Retry the field update
		// against the current version so stale workers cannot overwrite a
		// newer terminal state.
		result, err = s.DB.ExecContext(ctx, `UPDATE tasks SET progress=?,message=?,error_message=?,updated_at=? WHERE id=? AND status=? AND updated_at=?`, progress, message, errorMessage, now.Format(time.RFC3339Nano), id, latest.Status, latest.UpdatedAt.Format(time.RFC3339Nano))
		if err != nil {
			return Task{}, err
		}
		if affected, rowsErr := result.RowsAffected(); rowsErr != nil {
			return Task{}, rowsErr
		} else if affected == 0 {
			return Task{}, ErrInvalidTransition
		}
	}
	return s.Get(ctx, id)
}

func (s *SQLiteStore) UpdateRetry(ctx context.Context, id, retryOf string, attempt int) (Task, error) {
	if attempt < 1 {
		attempt = 1
	}
	current, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if current.RetryOf == retryOf && current.Attempt == attempt {
		return current, nil
	}
	result, err := s.DB.ExecContext(ctx, "UPDATE tasks SET retry_of=?,attempt=? WHERE id=? AND retry_of=? AND attempt=?", retryOf, attempt, id, current.RetryOf, current.Attempt)
	if err != nil {
		return Task{}, err
	}
	if affected, rowsErr := result.RowsAffected(); rowsErr == nil && affected == 0 {
		latest, latestErr := s.Get(ctx, id)
		if latestErr != nil {
			return Task{}, latestErr
		}
		if latest.RetryOf != retryOf || latest.Attempt != attempt {
			return Task{}, ErrInvalidTransition
		}
		return latest, nil
	}
	return s.Get(ctx, id)
}

func (s *SQLiteStore) UpdateRetryMetadata(ctx context.Context, id, sourceID, hostID, name string) (Task, error) {
	if s == nil || s.DB == nil {
		return Task{}, errors.New("task store is unavailable")
	}
	if _, err := s.DB.ExecContext(ctx, `UPDATE tasks SET source_id=?,host_id=?,name=?,updated_at=? WHERE id=?`, sourceID, hostID, name, time.Now().UTC().Format(time.RFC3339Nano), id); err != nil {
		return Task{}, err
	}
	return s.Get(ctx, id)
}

func (s *SQLiteStore) AddLog(ctx context.Context, id, stream, message string, now time.Time) error {
	for attempt := 0; attempt < 4; attempt++ {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			if isSQLiteRetryable(err) && attempt < 3 {
				time.Sleep(time.Duration(attempt+1) * 5 * time.Millisecond)
				continue
			}
			return err
		}
		var exists int
		if err = tx.QueryRowContext(ctx, "SELECT COUNT(*) FROM tasks WHERE id=?", id).Scan(&exists); err != nil {
			_ = tx.Rollback()
			return err
		}
		if exists == 0 {
			_ = tx.Rollback()
			return ErrNotFound
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO task_logs (task_id,sequence,stream,message,created_at) SELECT ?,COALESCE(MAX(sequence),0)+1,?,?,? FROM task_logs WHERE task_id=?`, id, stream, message, now.Format(time.RFC3339Nano), id)
		if err == nil {
			err = tx.Commit()
		}
		if err == nil {
			return nil
		}
		_ = tx.Rollback()
		if isSQLiteRetryable(err) && attempt < 3 {
			time.Sleep(time.Duration(attempt+1) * 5 * time.Millisecond)
			continue
		}
		return err
	}
	return errors.New("task log write failed")
}

func isSQLiteRetryable(err error) bool {
	if err == nil {
		return false
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "database is locked") || strings.Contains(message, "database is busy") || strings.Contains(message, "unique constraint")
}

func nextSequence(ctx context.Context, db *sql.DB, id string) int {
	var value int
	_ = db.QueryRowContext(ctx, "SELECT COALESCE(MAX(sequence),0)+1 FROM task_logs WHERE task_id=?", id).Scan(&value)
	return value
}

func (s *SQLiteStore) Logs(ctx context.Context, id string, after, limit int) ([]Log, error) {
	var exists int
	if err := s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM tasks WHERE id=?", id).Scan(&exists); err != nil || exists == 0 {
		return nil, ErrNotFound
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT sequence,stream,message,created_at FROM task_logs WHERE task_id=? AND sequence>? ORDER BY sequence ASC LIMIT ?`, id, after, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	logs := []Log{}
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
		logs = append(logs, item)
	}
	return logs, rows.Err()
}

func (s *SQLiteStore) Prune(ctx context.Context, cutoff time.Time, batchSize int, dryRun bool) (RetentionReport, error) {
	if s == nil || s.DB == nil {
		return RetentionReport{}, errors.New("task store is unavailable")
	}
	if batchSize <= 0 || batchSize > 1000 {
		batchSize = 100
	}
	cutoffValue := cutoff.UTC().Format(time.RFC3339Nano)
	var candidates int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM tasks WHERE status IN ('success','failed','cancelled','interrupted') AND updated_at < ?`, cutoffValue).Scan(&candidates); err != nil {
		return RetentionReport{}, err
	}
	report := RetentionReport{Cutoff: cutoff.UTC(), Candidates: candidates}
	if dryRun || candidates == 0 {
		return report, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id FROM tasks WHERE status IN ('success','failed','cancelled','interrupted') AND updated_at < ? ORDER BY updated_at ASC,id ASC LIMIT ?`, cutoffValue, batchSize)
	if err != nil {
		return report, err
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return report, err
		}
		ids = append(ids, id)
	}
	if err := rows.Close(); err != nil {
		return report, err
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return report, err
	}
	defer tx.Rollback()
	for _, id := range ids {
		result, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE id=? AND status IN ('success','failed','cancelled','interrupted') AND updated_at < ?`, id, cutoffValue)
		if err != nil {
			return report, err
		}
		if affected, _ := result.RowsAffected(); affected > 0 {
			report.Deleted += int(affected)
		}
	}
	if err := tx.Commit(); err != nil {
		return report, err
	}
	return report, nil
}

func parseTime(value sql.NullString) time.Time {
	if !value.Valid || value.String == "" {
		return time.Time{}
	}
	parsed, _ := time.Parse(time.RFC3339Nano, value.String)
	return parsed
}
