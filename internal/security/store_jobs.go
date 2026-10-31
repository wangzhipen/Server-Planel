package security

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Job is one scan run on a host.
type Job struct {
	ID         string          `json:"id"`
	HostID     string          `json:"hostId"`
	Tool       string          `json:"tool"`   // lynis | clamav
	Scope      string          `json:"scope"`  // clamav: quick | full
	Status     string          `json:"status"` // running | done | failed
	StartedBy  string          `json:"startedBy"`
	StartedAt  time.Time       `json:"startedAt"`
	FinishedAt *time.Time      `json:"finishedAt,omitempty"`
	Summary    json.RawMessage `json:"summary,omitempty"`
	Error      string          `json:"error,omitempty"`
}

func ensureJobSchema(ctx context.Context, db *sql.DB) error {
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS security_jobs (
 id TEXT PRIMARY KEY, host_id TEXT NOT NULL, tool TEXT NOT NULL, scope TEXT NOT NULL DEFAULT '', status TEXT NOT NULL,
 started_by TEXT NOT NULL DEFAULT '', started_at TEXT NOT NULL, finished_at TEXT, summary TEXT NOT NULL DEFAULT '', error TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX IF NOT EXISTS security_jobs_host ON security_jobs(host_id, started_at)`,
		`CREATE TABLE IF NOT EXISTS security_reports (host_id TEXT NOT NULL, tool TEXT NOT NULL, created_at TEXT NOT NULL, data TEXT NOT NULL, PRIMARY KEY(host_id, tool))`,
		`CREATE TABLE IF NOT EXISTS security_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	if err := ensureBatchSchema(ctx, db); err != nil {
		return err
	}
	if err := ensurePolicySchema(ctx, db); err != nil {
		return err
	}
	return ensureTamperSchema(ctx, db)
}

const jobColumns = `id,host_id,tool,scope,status,started_by,started_at,finished_at,summary,error`

func scanJob(row scanner) (Job, error) {
	var job Job
	var started, summary string
	var finished sql.NullString
	if err := row.Scan(&job.ID, &job.HostID, &job.Tool, &job.Scope, &job.Status, &job.StartedBy, &started, &finished, &summary, &job.Error); err != nil {
		return Job{}, err
	}
	job.StartedAt = parseTime(started)
	if finished.Valid && finished.String != "" {
		t := parseTime(finished.String)
		job.FinishedAt = &t
	}
	if summary != "" {
		job.Summary = json.RawMessage(summary)
	}
	return job, nil
}

func (s *Store) InsertJob(ctx context.Context, job Job) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO security_jobs (`+jobColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?)`, job.ID, job.HostID, job.Tool, job.Scope, job.Status, job.StartedBy, formatTime(job.StartedAt), nil, "", "")
	return err
}

func (s *Store) FinishJob(ctx context.Context, id, status string, summary any, message string, at time.Time) error {
	data := ""
	if summary != nil {
		encoded, _ := json.Marshal(summary)
		data = string(encoded)
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE security_jobs SET status=?, finished_at=?, summary=?, error=? WHERE id=?`, status, formatTime(at), data, message, id)
	return err
}

func (s *Store) Job(ctx context.Context, id string) (Job, error) {
	job, err := scanJob(s.DB.QueryRowContext(ctx, `SELECT `+jobColumns+` FROM security_jobs WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Job{}, ErrNotFound
	}
	return job, err
}

// Jobs lists recent jobs, optionally for one host, or only running ones.
func (s *Store) Jobs(ctx context.Context, hostID string, runningOnly bool, limit int) ([]Job, error) {
	query, args := `SELECT `+jobColumns+` FROM security_jobs WHERE 1=1`, []any{}
	if hostID != "" {
		query, args = query+` AND host_id=?`, append(args, hostID)
	}
	if runningOnly {
		query += ` AND status='running'`
	}
	rows, err := s.DB.QueryContext(ctx, query+` ORDER BY started_at DESC LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	jobs := []Job{}
	for rows.Next() {
		job, err := scanJob(rows)
		if err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (s *Store) SaveReport(ctx context.Context, hostID, tool string, data any, at time.Time) error {
	encoded, err := json.Marshal(data)
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM security_reports WHERE host_id=? AND tool=?`, hostID, tool); err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO security_reports (host_id,tool,created_at,data) VALUES (?,?,?,?)`, hostID, tool, formatTime(at), string(encoded))
	return err
}

// Report returns the latest stored report for a host and tool.
func (s *Store) Report(ctx context.Context, hostID, tool string) (json.RawMessage, time.Time, error) {
	var data, created string
	err := s.DB.QueryRowContext(ctx, `SELECT data, created_at FROM security_reports WHERE host_id=? AND tool=?`, hostID, tool).Scan(&data, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, time.Time{}, ErrNotFound
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	return json.RawMessage(data), parseTime(created), nil
}

func (s *Store) Setting(ctx context.Context, key string, target any) error {
	var value string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM security_settings WHERE key=?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return json.Unmarshal([]byte(value), target)
}

func (s *Store) SaveSetting(ctx context.Context, key string, value any) error {
	encoded, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if _, err := s.DB.ExecContext(ctx, `DELETE FROM security_settings WHERE key=?`, key); err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO security_settings (key,value) VALUES (?,?)`, key, string(encoded))
	return err
}

// ResolveMissing closes open events whose fingerprint starts with prefix
// but which the latest check no longer reports.
// OpenFingerprints lists the open events whose fingerprint starts with prefix.
func (s *Store) OpenFingerprints(ctx context.Context, prefix string) ([]string, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT fingerprint FROM security_events WHERE status=? AND fingerprint LIKE ?`, string(Open), prefix+"%")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	fingerprints := []string{}
	for rows.Next() {
		var fingerprint string
		if err := rows.Scan(&fingerprint); err != nil {
			return nil, err
		}
		fingerprints = append(fingerprints, fingerprint)
	}
	return fingerprints, rows.Err()
}

func (s *Store) ResolveMissing(ctx context.Context, prefix string, still map[string]bool, at time.Time) (int, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id, fingerprint FROM security_events WHERE status=? AND fingerprint LIKE ?`, string(Open), prefix+"%")
	if err != nil {
		return 0, err
	}
	stale := []string{}
	for rows.Next() {
		var id, fingerprint string
		if err := rows.Scan(&id, &fingerprint); err != nil {
			rows.Close()
			return 0, err
		}
		if !still[fingerprint] {
			stale = append(stale, id)
		}
	}
	rows.Close()
	for _, id := range stale {
		if err := s.SetStatus(ctx, id, Resolved, "system", "复查时已不存在 / no longer reported", at); err != nil {
			return 0, err
		}
	}
	return len(stale), nil
}
