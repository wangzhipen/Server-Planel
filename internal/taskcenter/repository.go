package taskcenter

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

const MaxTaskLogs = 5000

type SQLiteStore struct {
	DB       *sql.DB
	Now      func() time.Time
	colsOnce sync.Once
}

func NewSQLiteStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{DB: db, Now: time.Now} }

func (s *SQLiteStore) ensureScheduleColumns(ctx context.Context) {
	if s == nil || s.DB == nil {
		return
	}
	s.colsOnce.Do(func() {
		for _, stmt := range []string{
			`ALTER TABLE tasks ADD COLUMN priority INTEGER NOT NULL DEFAULT 0`,
			`ALTER TABLE tasks ADD COLUMN run_after TEXT`,
			`ALTER TABLE tasks ADD COLUMN depends_on TEXT NOT NULL DEFAULT ''`,
			`ALTER TABLE tasks ADD COLUMN timeout_seconds INTEGER NOT NULL DEFAULT 0`,
		} {
			_, _ = s.DB.ExecContext(ctx, stmt)
		}
	})
}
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
	s.ensureScheduleColumns(ctx)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO tasks (id,user_id,source,source_id,host_id,name,status,progress,attempt,priority,run_after,depends_on,timeout_seconds,retry_of,cancel_requested,message,error_message,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, task.ID, task.UserID, task.Source, task.SourceID, task.HostID, task.Name, task.Status, task.Progress, task.Attempt, task.Priority, nullableTaskTime(task.RunAfter), task.DependsOn, task.TimeoutSeconds, task.RetryOf, task.CancelRequested, task.Message, task.ErrorMessage, task.CreatedAt.Format(time.RFC3339Nano), task.UpdatedAt.Format(time.RFC3339Nano))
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
	s.ensureScheduleColumns(ctx)
	var task Task
	var status, source, created, updated, started, finished, runAfter sql.NullString
	err := s.DB.QueryRowContext(ctx, `SELECT id,user_id,source,source_id,host_id,name,status,progress,attempt,priority,run_after,depends_on,timeout_seconds,retry_of,cancel_requested,message,error_message,created_at,updated_at,started_at,finished_at FROM tasks WHERE id=?`, id).Scan(&task.ID, &task.UserID, &source, &task.SourceID, &task.HostID, &task.Name, &status, &task.Progress, &task.Attempt, &task.Priority, &runAfter, &task.DependsOn, &task.TimeoutSeconds, &task.RetryOf, &task.CancelRequested, &task.Message, &task.ErrorMessage, &created, &updated, &started, &finished)
	if errors.Is(err, sql.ErrNoRows) {
		return Task{}, ErrNotFound
	}
	if err != nil {
		return Task{}, err
	}
	task.Source, task.Status = Source(source.String), Status(status.String)
	task.RunAfter = parseTime(runAfter)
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

func buildListWhere(filter Filter) (string, []any, error) {
	where, args := []string{"1=1"}, []any{}
	if filter.UserID != "" {
		where, args = append(where, "user_id=?"), append(args, filter.UserID)
	}
	if filter.HostID != "" {
		where, args = append(where, "host_id=?"), append(args, filter.HostID)
	}
	if len(filter.HostIDs) == 0 && filter.UserID != "" && filter.HostID == "" {
		where = append(where, "(host_id IS NULL OR host_id = '')")
	}
	if len(filter.HostIDs) > 0 && filter.HostID == "" {
		placeholders := make([]string, len(filter.HostIDs))
		for i, hostID := range filter.HostIDs {
			placeholders[i] = "?"
			args = append(args, hostID)
		}
		where = append(where, "(host_id IS NULL OR host_id = '' OR host_id IN ("+strings.Join(placeholders, ",")+"))")
	}
	if filter.Source != "" {
		where, args = append(where, "source=?"), append(args, filter.Source)
	}
	if filter.Status != "" {
		if !validStatus(filter.Status) {
			return "", nil, ErrInvalidTask
		}
		where, args = append(where, "status=?"), append(args, filter.Status)
	}
	if filter.ActiveOnly {
		where = append(where, "status IN ('queued','running','paused','cancelling')")
	}
	if filter.RetryOf != "" {
		where, args = append(where, "retry_of=?"), append(args, filter.RetryOf)
	}
	if !filter.Since.IsZero() {
		where, args = append(where, "created_at >= ?"), append(args, filter.Since.UTC().Format(time.RFC3339Nano))
	}
	if !filter.Until.IsZero() {
		where, args = append(where, "created_at <= ?"), append(args, filter.Until.UTC().Format(time.RFC3339Nano))
	}
	if q := strings.TrimSpace(strings.ToLower(filter.Query)); q != "" {
		pattern := "%" + q + "%"
		where = append(where, "(LOWER(name) LIKE ? OR LOWER(message) LIKE ? OR LOWER(error_message) LIKE ? OR LOWER(id) LIKE ?)")
		args = append(args, pattern, pattern, pattern, pattern)
	}
	return strings.Join(where, " AND "), args, nil
}

func (s *SQLiteStore) List(ctx context.Context, filter Filter) ([]Task, int, error) {
	s.ensureScheduleColumns(ctx)
	clause, args, err := buildListWhere(filter)
	if err != nil {
		return nil, 0, err
	}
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
	rows, err := s.DB.QueryContext(ctx, "SELECT id,user_id,source,source_id,host_id,name,status,progress,attempt,priority,run_after,depends_on,timeout_seconds,retry_of,cancel_requested,message,error_message,created_at,updated_at,started_at,finished_at FROM tasks WHERE "+clause+" ORDER BY created_at DESC,id DESC LIMIT ? OFFSET ?", append(args, limit, offset)...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	items := []Task{}
	for rows.Next() {
		var task Task
		var status, source, created, updated, started, finished, runAfter sql.NullString
		if err := rows.Scan(&task.ID, &task.UserID, &source, &task.SourceID, &task.HostID, &task.Name, &status, &task.Progress, &task.Attempt, &task.Priority, &runAfter, &task.DependsOn, &task.TimeoutSeconds, &task.RetryOf, &task.CancelRequested, &task.Message, &task.ErrorMessage, &created, &updated, &started, &finished); err != nil {
			return nil, 0, err
		}
		task.Source, task.Status = Source(source.String), Status(status.String)
		task.RunAfter = parseTime(runAfter)
		task.CreatedAt = parseTime(created)
		task.UpdatedAt = parseTime(updated)
		task.StartedAt = parseTime(started)
		task.FinishedAt = parseTime(finished)
		items = append(items, task)
	}
	return items, total, rows.Err()
}

func (s *SQLiteStore) UpdateSchedule(ctx context.Context, id string, patch ScheduleUpdate, now time.Time) (Task, error) {
	if s == nil || s.DB == nil {
		return Task{}, ErrUnavailable
	}
	s.ensureScheduleColumns(ctx)
	current, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if current.Status != Queued {
		return Task{}, ErrInvalidTransition
	}
	priority := current.Priority
	if patch.Priority != nil {
		priority = *patch.Priority
	}
	runAfter := current.RunAfter
	if patch.RunAfter != nil {
		runAfter = *patch.RunAfter
	}
	dependsOn := current.DependsOn
	if patch.DependsOn != nil {
		dependsOn = strings.TrimSpace(*patch.DependsOn)
	}
	timeoutSeconds := current.TimeoutSeconds
	if patch.TimeoutSeconds != nil {
		timeoutSeconds = *patch.TimeoutSeconds
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE tasks SET priority=?,run_after=?,depends_on=?,timeout_seconds=?,updated_at=? WHERE id=? AND status='queued'`, priority, nullableTaskTime(runAfter), dependsOn, timeoutSeconds, now.UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return Task{}, err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return Task{}, ErrInvalidTransition
	}
	return s.Get(ctx, id)
}

func (s *SQLiteStore) Delete(ctx context.Context, id string) error {
	if s == nil || s.DB == nil {
		return ErrUnavailable
	}
	current, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if !current.Terminal() {
		return ErrInvalidTransition
	}
	result, err := s.DB.ExecContext(ctx, `DELETE FROM tasks WHERE id=? AND status IN ('success','failed','cancelled','interrupted')`, id)
	if err != nil {
		return err
	}
	if affected, _ := result.RowsAffected(); affected == 0 {
		return ErrInvalidTransition
	}
	return nil
}

func (s *SQLiteStore) Summary(ctx context.Context, filter Filter, now time.Time) (Summary, error) {
	if s == nil || s.DB == nil {
		return Summary{}, ErrUnavailable
	}
	// Summary ignores Status/ActiveOnly/Limit/Offset so the KPI bar always shows
	// the full distribution for the current user/host/source/time scope.
	scopeFilter := filter
	scopeFilter.Status = ""
	scopeFilter.ActiveOnly = false
	clause, args, err := buildListWhere(scopeFilter)
	if err != nil {
		return Summary{}, err
	}
	summary := Summary{
		TopFailingSources: []SummaryBucket{},
		TopFailingHosts:   []SummaryBucket{},
	}
	statusRows, err := s.DB.QueryContext(ctx, "SELECT status, COUNT(*) FROM tasks WHERE "+clause+" GROUP BY status", args...)
	if err != nil {
		return Summary{}, err
	}
	for statusRows.Next() {
		var status string
		var count int
		if scanErr := statusRows.Scan(&status, &count); scanErr != nil {
			statusRows.Close()
			return Summary{}, scanErr
		}
		summary.Total += count
		switch Status(status) {
		case Queued:
			summary.Queued = count
		case Running:
			summary.Running = count
		case Paused:
			summary.Paused = count
		case Cancelling:
			summary.Cancelling = count
		case Success:
			summary.Success = count
		case Failed:
			summary.Failed = count
		case Cancelled:
			summary.Cancelled = count
		case Interrupted:
			summary.Interrupted = count
		}
	}
	_ = statusRows.Close()
	summary.Active = summary.Queued + summary.Running + summary.Paused + summary.Cancelling
	terminal := summary.Success + summary.Failed + summary.Cancelled + summary.Interrupted
	if terminal > 0 {
		summary.SuccessRate = float64(summary.Success) * 100 / float64(terminal)
	}
	cutoff24h := now.UTC().Add(-24 * time.Hour).Format(time.RFC3339Nano)
	args24h := append(append([]any{}, args...), cutoff24h)
	_ = s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM tasks WHERE "+clause+" AND status IN ('failed','interrupted') AND updated_at >= ?", args24h...).Scan(&summary.Failed24h)
	_ = s.DB.QueryRowContext(ctx, "SELECT COUNT(*) FROM tasks WHERE "+clause+" AND status IN ('success','failed','cancelled','interrupted') AND updated_at >= ?", args24h...).Scan(&summary.Completed24h)

	// Duration stats over the last week's finished tasks in scope. Older rows
	// hold finish times that earlier releases moved on every restart.
	argsWeek := append(append([]any{}, args...), now.UTC().AddDate(0, 0, -7).Format(time.RFC3339Nano))
	durRows, err := s.DB.QueryContext(ctx, "SELECT started_at, finished_at FROM tasks WHERE "+clause+" AND started_at IS NOT NULL AND finished_at IS NOT NULL AND finished_at >= ? ORDER BY finished_at DESC LIMIT 2000", argsWeek...)
	if err == nil {
		durations := []int64{}
		var sum int64
		for durRows.Next() {
			var started, finished sql.NullString
			if scanErr := durRows.Scan(&started, &finished); scanErr == nil {
				st, ft := parseTime(started), parseTime(finished)
				if !st.IsZero() && !ft.IsZero() && !ft.Before(st) {
					ms := ft.Sub(st).Milliseconds()
					durations = append(durations, ms)
					sum += ms
				}
			}
		}
		_ = durRows.Close()
		if len(durations) > 0 {
			summary.AvgDurationMs = sum / int64(len(durations))
			sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
			p95Idx := int(float64(len(durations)-1) * 0.95)
			if p95Idx < 0 {
				p95Idx = 0
			}
			if p95Idx >= len(durations) {
				p95Idx = len(durations) - 1
			}
			summary.P95DurationMs = durations[p95Idx]
		}
	}

	// Top failing sources & hosts.
	srcRows, err := s.DB.QueryContext(ctx, "SELECT source, COUNT(*) AS cnt FROM tasks WHERE "+clause+" AND status IN ('failed','interrupted') GROUP BY source ORDER BY cnt DESC LIMIT 5", args...)
	if err == nil {
		for srcRows.Next() {
			var bucket SummaryBucket
			if scanErr := srcRows.Scan(&bucket.Key, &bucket.Count); scanErr == nil && bucket.Key != "" {
				summary.TopFailingSources = append(summary.TopFailingSources, bucket)
			}
		}
		_ = srcRows.Close()
	}
	hostRows, err := s.DB.QueryContext(ctx, "SELECT host_id, COUNT(*) AS cnt FROM tasks WHERE "+clause+" AND status IN ('failed','interrupted') AND host_id IS NOT NULL AND host_id <> '' GROUP BY host_id ORDER BY cnt DESC LIMIT 5", args...)
	if err == nil {
		for hostRows.Next() {
			var bucket SummaryBucket
			if scanErr := hostRows.Scan(&bucket.Key, &bucket.Count); scanErr == nil && bucket.Key != "" {
				summary.TopFailingHosts = append(summary.TopFailingHosts, bucket)
			}
		}
		_ = hostRows.Close()
	}
	return summary, nil
}

func (s *SQLiteStore) Transition(ctx context.Context, id string, status Status, message string, now time.Time) (Task, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return Task{}, err
	}
	if !validTransition(current.Status, status) {
		return Task{}, ErrInvalidTransition
	}
	var started, finished any
	if status == Running && current.StartedAt.IsZero() {
		started = now.UTC()
	}
	// A task finishes once: mirroring it again (on every start, for software
	// tasks) must not move its finish time to now (2026-11 inspection).
	if (status == Success || status == Failed || status == Cancelled || status == Interrupted) {
		finished = now.UTC()
	}
	// Bind either a real time.Time or NULL. This is accepted by PostgreSQL
	// timestamptz columns and SQLite alike, while preserving the existing
	// timestamp when the transition does not cross that lifecycle boundary.
	result, err := s.DB.ExecContext(ctx, `UPDATE tasks SET status=?,message=?,updated_at=?,started_at=COALESCE(?,started_at),finished_at=COALESCE(finished_at,?) WHERE id=? AND status=?`, status, message, now.Format(time.RFC3339Nano), started, finished, id, current.Status)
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
	var started, finished any
	if status == Running && current.StartedAt.IsZero() {
		started = now.UTC()
	}
	// A task finishes once: mirroring it again (on every start, for software
	// tasks) must not move its finish time to now (2026-11 inspection).
	if (status == Success || status == Failed || status == Cancelled || status == Interrupted) {
		finished = now.UTC()
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE tasks SET status=?,progress=?,message=?,error_message=?,updated_at=?,started_at=COALESCE(?,started_at),finished_at=COALESCE(finished_at,?) WHERE id=? AND status=?`, status, progress, message, errorMessage, now.Format(time.RFC3339Nano), started, finished, id, current.Status)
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
	for attempt := 0; attempt < 6; attempt++ {
		tx, err := s.DB.BeginTx(ctx, nil)
		if err != nil {
			if isSQLiteRetryable(err) && attempt < 5 {
				time.Sleep(time.Duration(attempt+1) * 8 * time.Millisecond)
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
		var maxSeq int
		if err = tx.QueryRowContext(ctx, "SELECT COALESCE(MAX(sequence),0) FROM task_logs WHERE task_id=?", id).Scan(&maxSeq); err != nil {
			_ = tx.Rollback()
			return err
		}
		if maxSeq >= MaxTaskLogs {
			_ = tx.Rollback()
			return nil
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO task_logs (task_id,sequence,stream,message,created_at) VALUES (?,?,?,?,?)`, id, maxSeq+1, stream, message, now.Format(time.RFC3339Nano))
		if err == nil {
			err = tx.Commit()
		}
		if err == nil {
			return nil
		}
		_ = tx.Rollback()
		if isSQLiteRetryable(err) && attempt < 5 {
			time.Sleep(time.Duration(attempt+1) * 8 * time.Millisecond)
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
	const chunkSize = 200
	for start := 0; start < len(ids); start += chunkSize {
		end := start + chunkSize
		if end > len(ids) {
			end = len(ids)
		}
		chunk := ids[start:end]
		placeholders := make([]string, len(chunk))
		deleteArgs := make([]any, 0, len(chunk)+1)
		for i, id := range chunk {
			placeholders[i] = "?"
			deleteArgs = append(deleteArgs, id)
		}
		deleteArgs = append(deleteArgs, cutoffValue)
		result, err := tx.ExecContext(ctx, `DELETE FROM tasks WHERE id IN (`+strings.Join(placeholders, ",")+`) AND status IN ('success','failed','cancelled','interrupted') AND updated_at < ?`, deleteArgs...)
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
	raw := strings.TrimSpace(value.String)
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999 -0700 MST",
		"2006-01-02 15:04:05 -0700 MST",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, raw); err == nil {
			return parsed.UTC()
		}
	}
	return time.Time{}
}
