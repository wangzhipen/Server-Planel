package probe

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"
)

// Store keeps checks (JSON documents), raw results for 7 days, hourly
// roll-ups for 90 days and incidents. Node "*" carries the run-level verdict
// so availability counts runs, not node answers.
type Store struct{ DB *sql.DB }

const (
	rawRetention    = 7 * 24 * time.Hour
	hourlyRetention = 90 * 24 * time.Hour
	RunNode         = "*"
)

func NewStore(ctx context.Context, db *sql.DB) (*Store, error) {
	if db == nil {
		return nil, errors.New("probe store needs a database")
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS probe_checks (id TEXT PRIMARY KEY, data TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS probe_results (check_id TEXT NOT NULL, node TEXT NOT NULL, at TEXT NOT NULL, ok INTEGER NOT NULL, latency_us INTEGER NOT NULL, code INTEGER NOT NULL, error TEXT NOT NULL, detail TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS probe_results_check_at ON probe_results (check_id, at)`,
		`CREATE TABLE IF NOT EXISTS probe_hourly (check_id TEXT NOT NULL, node TEXT NOT NULL, hour TEXT NOT NULL, total INTEGER NOT NULL, ok INTEGER NOT NULL, latency_sum_us INTEGER NOT NULL, latency_max_us INTEGER NOT NULL, PRIMARY KEY (check_id, node, hour))`,
		`CREATE TABLE IF NOT EXISTS probe_incidents (id TEXT PRIMARY KEY, check_id TEXT NOT NULL, kind TEXT NOT NULL, started_at TEXT NOT NULL, resolved_at TEXT NOT NULL, reason TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS probe_incidents_check ON probe_incidents (check_id, started_at)`,
		`CREATE TABLE IF NOT EXISTS probe_alerts (id TEXT PRIMARY KEY, check_id TEXT NOT NULL, at TEXT NOT NULL, data TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS probe_alerts_at ON probe_alerts (at)`,
		`CREATE TABLE IF NOT EXISTS probe_settings (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return nil, err
		}
	}
	return &Store{DB: db}, nil
}

func formatTime(at time.Time) string { return at.UTC().Format(time.RFC3339Nano) }
func parseTime(value string) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, value)
	return at
}

func (s *Store) SaveCheck(ctx context.Context, check Check) error {
	data, err := json.Marshal(check)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO probe_checks (id,data,updated_at) VALUES (?,?,?) ON CONFLICT (id) DO UPDATE SET data=excluded.data, updated_at=excluded.updated_at`, check.ID, string(data), formatTime(time.Now()))
	return err
}

func (s *Store) Checks(ctx context.Context) ([]Check, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT data FROM probe_checks ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	checks := []Check{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var check Check
		if json.Unmarshal([]byte(data), &check) == nil {
			checks = append(checks, check)
		}
	}
	return checks, rows.Err()
}

func (s *Store) Check(ctx context.Context, id string) (Check, error) {
	var data string
	err := s.DB.QueryRowContext(ctx, `SELECT data FROM probe_checks WHERE id=?`, id).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		return Check{}, ErrNotFound
	}
	if err != nil {
		return Check{}, err
	}
	var check Check
	return check, json.Unmarshal([]byte(data), &check)
}

func (s *Store) DeleteCheck(ctx context.Context, id string) error {
	for _, statement := range []string{`DELETE FROM probe_checks WHERE id=?`, `DELETE FROM probe_results WHERE check_id=?`, `DELETE FROM probe_hourly WHERE check_id=?`, `DELETE FROM probe_incidents WHERE check_id=?`, `DELETE FROM probe_alerts WHERE check_id=?`} {
		if _, err := s.DB.ExecContext(ctx, statement, id); err != nil {
			return err
		}
	}
	return nil
}

func micro(ms float64) int64 { return int64(ms * 1000) }

// AddResults stores one run: every node's answer plus the run verdict.
func (s *Store) AddResults(ctx context.Context, checkID string, results []Result, run Result) error {
	for _, result := range append(append([]Result(nil), results...), run) {
		stored := result.Detail
		if result.Skipped {
			stored = map[string]any{}
			for key, value := range result.Detail {
				stored[key] = value
			}
			stored["skipped"] = true
		}
		detail, _ := json.Marshal(stored)
		if stored == nil {
			detail = []byte("{}")
		}
		ok := 0
		if result.OK {
			ok = 1
		}
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO probe_results (check_id,node,at,ok,latency_us,code,error,detail) VALUES (?,?,?,?,?,?,?,?)`, checkID, result.Node, formatTime(result.At), ok, micro(result.Latency), result.Code, result.Error, string(detail)); err != nil {
			return err
		}
		if result.Skipped {
			continue
		}
		hour := formatTime(result.At.UTC().Truncate(time.Hour))
		if _, err := s.DB.ExecContext(ctx, `INSERT INTO probe_hourly (check_id,node,hour,total,ok,latency_sum_us,latency_max_us) VALUES (?,?,?,1,?,?,?)
ON CONFLICT (check_id,node,hour) DO UPDATE SET total=probe_hourly.total+1, ok=probe_hourly.ok+excluded.ok, latency_sum_us=probe_hourly.latency_sum_us+excluded.latency_sum_us,
latency_max_us=CASE WHEN excluded.latency_max_us > probe_hourly.latency_max_us THEN excluded.latency_max_us ELSE probe_hourly.latency_max_us END`, checkID, result.Node, hour, ok, micro(result.Latency), micro(result.Latency)); err != nil {
			return err
		}
	}
	return nil
}

// Results returns raw results since a time, oldest first.
func (s *Store) Results(ctx context.Context, checkID string, since time.Time, limit int) ([]Result, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT node,at,ok,latency_us,code,error,detail FROM probe_results WHERE check_id=? AND at>=? ORDER BY at DESC LIMIT ?`, checkID, formatTime(since), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	results := []Result{}
	for rows.Next() {
		var result Result
		var at, detail string
		var ok int
		var latency int64
		if err := rows.Scan(&result.Node, &at, &ok, &latency, &result.Code, &result.Error, &detail); err != nil {
			return nil, err
		}
		result.CheckID, result.At, result.OK, result.Latency = checkID, parseTime(at), ok == 1, float64(latency)/1000
		_ = json.Unmarshal([]byte(detail), &result.Detail)
		if skipped, _ := result.Detail["skipped"].(bool); skipped {
			result.Skipped = true
			delete(result.Detail, "skipped")
		}
		results = append(results, result)
	}
	for i, j := 0, len(results)-1; i < j; i, j = i+1, j-1 {
		results[i], results[j] = results[j], results[i]
	}
	return results, rows.Err()
}

// Hourly is one roll-up bucket.
type Hourly struct {
	Node  string    `json:"node"`
	Hour  time.Time `json:"hour"`
	Total int       `json:"total"`
	OK    int       `json:"ok"`
	AvgMs float64   `json:"avgMs"`
	MaxMs float64   `json:"maxMs"`
}

func (s *Store) Hourly(ctx context.Context, checkID string, since time.Time) ([]Hourly, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT node,hour,total,ok,latency_sum_us,latency_max_us FROM probe_hourly WHERE check_id=? AND hour>=? ORDER BY hour`, checkID, formatTime(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	buckets := []Hourly{}
	for rows.Next() {
		var bucket Hourly
		var hour string
		var sum, maximum int64
		if err := rows.Scan(&bucket.Node, &hour, &bucket.Total, &bucket.OK, &sum, &maximum); err != nil {
			return nil, err
		}
		bucket.Hour = parseTime(hour)
		if bucket.Total > 0 {
			bucket.AvgMs = float64(sum) / float64(bucket.Total) / 1000
		}
		bucket.MaxMs = float64(maximum) / 1000
		buckets = append(buckets, bucket)
	}
	return buckets, rows.Err()
}

// Availability is the share of successful runs since a time (-1 = no runs).
func (s *Store) Availability(ctx context.Context, checkID string, since time.Time) (float64, float64, error) {
	var total, ok, sum sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT SUM(total),SUM(ok),SUM(latency_sum_us) FROM probe_hourly WHERE check_id=? AND node=? AND hour>=?`, checkID, RunNode, formatTime(since.UTC().Truncate(time.Hour))).Scan(&total, &ok, &sum)
	if err != nil {
		return -1, 0, err
	}
	if !total.Valid || total.Int64 == 0 {
		return -1, 0, nil
	}
	return float64(ok.Int64) * 100 / float64(total.Int64), float64(sum.Int64) / float64(total.Int64) / 1000, nil
}

// RunCount is how many counted runs happened since a time.
func (s *Store) RunCount(ctx context.Context, checkID string, since time.Time) (int, error) {
	var total sql.NullInt64
	err := s.DB.QueryRowContext(ctx, `SELECT SUM(total) FROM probe_hourly WHERE check_id=? AND node=? AND hour>=?`, checkID, RunNode, formatTime(since.UTC().Truncate(time.Hour))).Scan(&total)
	return int(total.Int64), err
}

func (s *Store) OpenIncident(ctx context.Context, incident Incident) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO probe_incidents (id,check_id,kind,started_at,resolved_at,reason) VALUES (?,?,?,?,?,?)`, incident.ID, incident.CheckID, incident.Kind, formatTime(incident.StartedAt), "", incident.Reason)
	return err
}

func (s *Store) ResolveIncidents(ctx context.Context, checkID, kind string, at time.Time) (int64, error) {
	result, err := s.DB.ExecContext(ctx, `UPDATE probe_incidents SET resolved_at=? WHERE check_id=? AND kind=? AND resolved_at=''`, formatTime(at), checkID, kind)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

// ResolveOpen closes every open incident of a check.
func (s *Store) ResolveOpen(ctx context.Context, checkID string, at time.Time) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE probe_incidents SET resolved_at=? WHERE check_id=? AND resolved_at=''`, formatTime(at), checkID)
	return err
}

func (s *Store) Incidents(ctx context.Context, checkID string, limit int) ([]Incident, error) {
	query, args := `SELECT id,check_id,kind,started_at,resolved_at,reason FROM probe_incidents ORDER BY started_at DESC LIMIT ?`, []any{limit}
	if checkID != "" {
		query, args = `SELECT id,check_id,kind,started_at,resolved_at,reason FROM probe_incidents WHERE check_id=? ORDER BY started_at DESC LIMIT ?`, []any{checkID, limit}
	}
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	incidents := []Incident{}
	for rows.Next() {
		var incident Incident
		var started, resolved string
		if err := rows.Scan(&incident.ID, &incident.CheckID, &incident.Kind, &started, &resolved, &incident.Reason); err != nil {
			return nil, err
		}
		incident.StartedAt = parseTime(started)
		if resolved != "" {
			at := parseTime(resolved)
			incident.ResolvedAt = &at
		}
		incidents = append(incidents, incident)
	}
	return incidents, rows.Err()
}

func (s *Store) Prune(ctx context.Context, now time.Time) error {
	for statement, cutoff := range map[string]time.Time{
		`DELETE FROM probe_results WHERE at<?`:                               now.Add(-rawRetention),
		`DELETE FROM probe_hourly WHERE hour<?`:                              now.Add(-hourlyRetention),
		`DELETE FROM probe_incidents WHERE resolved_at<>'' AND started_at<?`: now.Add(-180 * 24 * time.Hour),
		`DELETE FROM probe_alerts WHERE at<?`:                                now.Add(-90 * 24 * time.Hour),
	} {
		if _, err := s.DB.ExecContext(ctx, statement, formatTime(cutoff)); err != nil {
			return err
		}
	}
	return nil
}

// AlertRecord is one alert and where it was delivered.
type AlertRecord struct {
	ID         string     `json:"id"`
	CheckID    string     `json:"checkId"`
	CheckName  string     `json:"checkName"`
	Kind       string     `json:"kind"` // down | recover | slow | cert | availability | schedule
	Level      string     `json:"level"`
	Title      string     `json:"title"`
	Text       string     `json:"text"`
	At         time.Time  `json:"at"`
	Status     string     `json:"status"` // sent | partial | failed | sending | muted | no-channel
	Deliveries []Delivery `json:"deliveries"`
}

type Delivery struct {
	Channel string    `json:"channel"`
	Name    string    `json:"name"`
	OK      bool      `json:"ok"`
	Error   string    `json:"error,omitempty"`
	At      time.Time `json:"at"`
}

func (s *Store) SaveAlert(ctx context.Context, record AlertRecord) error {
	data, err := json.Marshal(record)
	if err != nil {
		return err
	}
	_, err = s.DB.ExecContext(ctx, `INSERT INTO probe_alerts (id,check_id,at,data) VALUES (?,?,?,?) ON CONFLICT (id) DO UPDATE SET data=excluded.data`, record.ID, record.CheckID, formatTime(record.At), string(data))
	return err
}

func (s *Store) Alert(ctx context.Context, id string) (AlertRecord, error) {
	var data string
	if err := s.DB.QueryRowContext(ctx, `SELECT data FROM probe_alerts WHERE id=?`, id).Scan(&data); err != nil {
		return AlertRecord{}, err
	}
	var record AlertRecord
	return record, json.Unmarshal([]byte(data), &record)
}

// Alerts lists the newest alerts, of one check or all.
func (s *Store) Alerts(ctx context.Context, checkID string, limit int) ([]AlertRecord, error) {
	query, args := `SELECT data FROM probe_alerts ORDER BY at DESC LIMIT ?`, []any{limit}
	if checkID != "" {
		query, args = `SELECT data FROM probe_alerts WHERE check_id=? ORDER BY at DESC LIMIT ?`, []any{checkID, limit}
	}
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []AlertRecord{}
	for rows.Next() {
		var data string
		if err := rows.Scan(&data); err != nil {
			return nil, err
		}
		var record AlertRecord
		if json.Unmarshal([]byte(data), &record) == nil {
			records = append(records, record)
		}
	}
	return records, rows.Err()
}

func (s *Store) Setting(ctx context.Context, key string) (string, error) {
	var value string
	err := s.DB.QueryRowContext(ctx, `SELECT value FROM probe_settings WHERE key=?`, key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return value, err
}

func (s *Store) SetSetting(ctx context.Context, key, value string) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO probe_settings (key,value) VALUES (?,?) ON CONFLICT (key) DO UPDATE SET value=excluded.value`, key, value)
	return err
}
