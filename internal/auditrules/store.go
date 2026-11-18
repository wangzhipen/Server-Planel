package auditrules

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Finding is one rule hit. Repeats of the same thing (same rule, host and
// subject) within a day add to its count instead of making a new one.
type Finding struct {
	ID       string            `json:"id"`
	Rule     string            `json:"rule"`
	HostID   string            `json:"hostId,omitempty"`
	Subject  string            `json:"subject,omitempty"`
	Route    string            `json:"route"`
	Level    string            `json:"level"`
	Params   map[string]string `json:"params"`
	EventIDs []string          `json:"eventIds"`
	Count    int               `json:"count"`
	FirstAt  time.Time         `json:"firstAt"`
	LastAt   time.Time         `json:"lastAt"`
	// State is open, or resolved (a silent Agent that came back).
	State string `json:"state"`
}

// Key is what alerts and duty items call the finding.
func (f Finding) Key() string { return "audit:" + f.Rule + ":" + f.HostID + ":" + f.Subject }

const (
	StateOpen     = "open"
	StateResolved = "resolved"
	// repeatWindow is how long a repeat adds to the same finding.
	repeatWindow = 24 * time.Hour
	maxEventIDs  = 20
)

var schema = []string{
	`CREATE TABLE IF NOT EXISTS audit_rule_config (id INTEGER PRIMARY KEY, data TEXT NOT NULL, updated_at TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS audit_findings (id TEXT PRIMARY KEY, rule TEXT NOT NULL, host_id TEXT NOT NULL DEFAULT '', subject TEXT NOT NULL DEFAULT '', route TEXT NOT NULL, level TEXT NOT NULL, params TEXT NOT NULL DEFAULT '{}', event_ids TEXT NOT NULL DEFAULT '[]', count INTEGER NOT NULL DEFAULT 1, first_at TEXT NOT NULL, last_at TEXT NOT NULL, state TEXT NOT NULL DEFAULT 'open')`,
	`CREATE INDEX IF NOT EXISTS audit_findings_last ON audit_findings(last_at)`,
	`CREATE INDEX IF NOT EXISTS audit_findings_key ON audit_findings(rule, host_id, subject, last_at)`,
	`CREATE TABLE IF NOT EXISTS audit_known_origins (host_id TEXT NOT NULL, actor TEXT NOT NULL, network TEXT NOT NULL, first_at TEXT NOT NULL, last_at TEXT NOT NULL, PRIMARY KEY (host_id, actor, network))`,
}

const stampLayout = "2006-01-02T15:04:05.000000000Z"

func stamp(at time.Time) string { return at.UTC().Format(stampLayout) }

func parseStamp(text string) time.Time {
	at, err := time.Parse(stampLayout, text)
	if err != nil {
		return time.Time{}
	}
	return at
}

func (e *Engine) ensureLocked(ctx context.Context) error {
	if e.ready {
		return nil
	}
	if e.DB == nil {
		return errors.New("detection rules are unavailable")
	}
	for _, statement := range schema {
		if _, err := e.DB.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	e.ready = true
	return nil
}

func (e *Engine) configLocked(ctx context.Context) (Config, error) {
	if e.config != nil {
		return *e.config, nil
	}
	config := DefaultConfig()
	var raw string
	err := e.DB.QueryRowContext(ctx, `SELECT data FROM audit_rule_config WHERE id = 1`).Scan(&raw)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return config, err
	}
	if err == nil {
		stored := Config{}
		if json.Unmarshal([]byte(raw), &stored) == nil {
			if merged, err := normalize(stored); err == nil {
				config = merged
			}
		}
	}
	e.config = &config
	return config, nil
}

// Config returns the rule settings.
func (e *Engine) Config(ctx context.Context) (Config, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ensureLocked(ctx); err != nil {
		return DefaultConfig(), err
	}
	return e.configLocked(ctx)
}

// SaveConfig checks and stores the rule settings.
func (e *Engine) SaveConfig(ctx context.Context, config Config) (Config, error) {
	config, err := normalize(config)
	if err != nil {
		return config, err
	}
	raw, _ := json.Marshal(config)
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ensureLocked(ctx); err != nil {
		return config, err
	}
	now := stamp(e.now())
	result, err := e.DB.ExecContext(ctx, `UPDATE audit_rule_config SET data = ?, updated_at = ? WHERE id = 1`, string(raw), now)
	if err != nil {
		return config, err
	}
	if rows, _ := result.RowsAffected(); rows == 0 {
		if _, err = e.DB.ExecContext(ctx, `INSERT INTO audit_rule_config (id, data, updated_at) VALUES (1, ?, ?)`, string(raw), now); err != nil {
			return config, err
		}
	}
	e.config = &config
	return config, nil
}

func scanFinding(rows interface{ Scan(...any) error }) (Finding, error) {
	var f Finding
	var params, ids, first, last string
	if err := rows.Scan(&f.ID, &f.Rule, &f.HostID, &f.Subject, &f.Route, &f.Level, &params, &ids, &f.Count, &first, &last, &f.State); err != nil {
		return f, err
	}
	f.Params, f.EventIDs = map[string]string{}, []string{}
	_ = json.Unmarshal([]byte(params), &f.Params)
	_ = json.Unmarshal([]byte(ids), &f.EventIDs)
	f.FirstAt, f.LastAt = parseStamp(first), parseStamp(last)
	return f, nil
}

const findingColumns = `id, rule, host_id, subject, route, level, params, event_ids, count, first_at, last_at, state`

// recordLocked adds a hit: to the open finding of the same thing seen in the
// last day, or as a new one. It returns the finding and whether it is new.
func (e *Engine) recordLocked(ctx context.Context, hit Finding) (Finding, bool, error) {
	now := e.now()
	if hit.LastAt.IsZero() {
		hit.LastAt = now
	}
	row := e.DB.QueryRowContext(ctx, `SELECT `+findingColumns+` FROM audit_findings WHERE rule = ? AND host_id = ? AND subject = ? AND state = ? AND last_at >= ? ORDER BY last_at DESC LIMIT 1`,
		hit.Rule, hit.HostID, hit.Subject, StateOpen, stamp(hit.LastAt.Add(-repeatWindow)))
	existing, err := scanFinding(row)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return hit, false, err
	}
	if err == nil {
		existing.Count += max(hit.Count, 1)
		if hit.LastAt.After(existing.LastAt) {
			existing.LastAt = hit.LastAt
		}
		for key, value := range hit.Params {
			existing.Params[key] = value
		}
		existing.EventIDs = appendIDs(existing.EventIDs, hit.EventIDs)
		if levelRank(hit.Level) > levelRank(existing.Level) {
			existing.Level = hit.Level
		}
		params, _ := json.Marshal(existing.Params)
		ids, _ := json.Marshal(existing.EventIDs)
		_, err = e.DB.ExecContext(ctx, `UPDATE audit_findings SET count = ?, last_at = ?, params = ?, event_ids = ?, level = ? WHERE id = ?`, existing.Count, stamp(existing.LastAt), string(params), string(ids), existing.Level, existing.ID)
		return existing, false, err
	}
	hit.ID, hit.State = uuid.NewString(), StateOpen
	if hit.Count < 1 {
		hit.Count = 1
	}
	if hit.FirstAt.IsZero() {
		hit.FirstAt = hit.LastAt
	}
	if hit.Params == nil {
		hit.Params = map[string]string{}
	}
	hit.EventIDs = appendIDs(nil, hit.EventIDs)
	params, _ := json.Marshal(hit.Params)
	ids, _ := json.Marshal(hit.EventIDs)
	_, err = e.DB.ExecContext(ctx, `INSERT INTO audit_findings (`+findingColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		hit.ID, hit.Rule, hit.HostID, hit.Subject, hit.Route, hit.Level, string(params), string(ids), hit.Count, stamp(hit.FirstAt), stamp(hit.LastAt), hit.State)
	return hit, true, err
}

func appendIDs(have, more []string) []string {
	out := append([]string{}, have...)
	for _, id := range more {
		if id == "" || len(out) >= maxEventIDs {
			continue
		}
		known := false
		for _, existing := range out {
			known = known || existing == id
		}
		if !known {
			out = append(out, id)
		}
	}
	return out
}

func levelRank(level string) int {
	switch level {
	case LevelCritical:
		return 2
	case LevelWarning:
		return 1
	}
	return 0
}

// resolveLocked closes the open findings of a rule on a host (and subject,
// when given), returning them.
func (e *Engine) resolveLocked(ctx context.Context, rule, hostID, subject string) ([]Finding, error) {
	query, args := `SELECT `+findingColumns+` FROM audit_findings WHERE rule = ? AND host_id = ? AND state = ?`, []any{rule, hostID, StateOpen}
	if subject != "" {
		query += ` AND subject = ?`
		args = append(args, subject)
	}
	rows, err := e.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	found := []Finding{}
	for rows.Next() {
		item, err := scanFinding(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		found = append(found, item)
	}
	rows.Close()
	for i := range found {
		found[i].State = StateResolved
		if _, err := e.DB.ExecContext(ctx, `UPDATE audit_findings SET state = ? WHERE id = ?`, StateResolved, found[i].ID); err != nil {
			return nil, err
		}
	}
	return found, nil
}

// Filter narrows a findings listing. HostIDs nil means every host; empty
// means none (and panel-wide findings, which have no host).
type Filter struct {
	Since   time.Time
	HostIDs []string
	Rule    string
	Route   string
	Open    bool
	Limit   int
}

// Findings lists findings, newest first.
func (e *Engine) Findings(ctx context.Context, filter Filter) ([]Finding, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ensureLocked(ctx); err != nil {
		return nil, err
	}
	query, args := `SELECT `+findingColumns+` FROM audit_findings WHERE last_at >= ?`, []any{stamp(filter.Since)}
	if filter.HostIDs != nil {
		if len(filter.HostIDs) == 0 {
			return []Finding{}, nil
		}
		query += ` AND host_id IN (` + strings.TrimSuffix(strings.Repeat("?, ", len(filter.HostIDs)), ", ") + `)`
		for _, id := range filter.HostIDs {
			args = append(args, id)
		}
	}
	if filter.Rule != "" {
		query += ` AND rule = ?`
		args = append(args, filter.Rule)
	}
	if filter.Route != "" {
		query += ` AND route = ?`
		args = append(args, filter.Route)
	}
	if filter.Open {
		query += ` AND state = ?`
		args = append(args, StateOpen)
	}
	limit := filter.Limit
	if limit <= 0 || limit > 1000 {
		limit = 200
	}
	query += ` ORDER BY last_at DESC LIMIT ` + itoa(limit)
	rows, err := e.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Finding{}
	for rows.Next() {
		item, err := scanFinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Purge removes findings older than days.
func (e *Engine) Purge(ctx context.Context, days int) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ensureLocked(ctx); err != nil {
		return err
	}
	_, err := e.DB.ExecContext(ctx, `DELETE FROM audit_findings WHERE last_at < ?`, stamp(e.now().AddDate(0, 0, -days)))
	return err
}

// learnDays is how long the panel learns a host's usual login places
// before a new one is worth mentioning.
const learnDays = 7

// knownOriginLocked reports whether an account has logged in to a host from
// a network before, and remembers it; learning says the host's logins have
// been watched for less than learnDays (nothing is "new" yet).
func (e *Engine) knownOriginLocked(ctx context.Context, hostID, actor, network string, at time.Time) (known, learning bool, err error) {
	var last string
	err = e.DB.QueryRowContext(ctx, `SELECT last_at FROM audit_known_origins WHERE host_id = ? AND actor = ? AND network = ?`, hostID, actor, network).Scan(&last)
	if err == nil {
		_, err = e.DB.ExecContext(ctx, `UPDATE audit_known_origins SET last_at = ? WHERE host_id = ? AND actor = ? AND network = ?`, stamp(at), hostID, actor, network)
		return true, false, err
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return false, false, err
	}
	var oldest sql.NullString
	if err = e.DB.QueryRowContext(ctx, `SELECT MIN(first_at) FROM audit_known_origins WHERE host_id = ?`, hostID).Scan(&oldest); err != nil {
		return false, false, err
	}
	since := parseStamp(oldest.String)
	learning = !oldest.Valid || since.IsZero() || at.Sub(since) < learnDays*24*time.Hour
	_, err = e.DB.ExecContext(ctx, `INSERT INTO audit_known_origins (host_id, actor, network, first_at, last_at) VALUES (?, ?, ?, ?, ?)`, hostID, actor, network, stamp(at), stamp(at))
	return false, learning, err
}

// ClaimWeek records that the weekly report for week (e.g. "2026-W47") is
// being sent; false means it already was.
func (e *Engine) ClaimWeek(ctx context.Context, week string) (bool, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if err := e.ensureLocked(ctx); err != nil {
		return false, err
	}
	var last string
	err := e.DB.QueryRowContext(ctx, `SELECT data FROM audit_rule_config WHERE id = 2`).Scan(&last)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return false, err
	}
	if last == week {
		return false, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		_, err = e.DB.ExecContext(ctx, `INSERT INTO audit_rule_config (id, data, updated_at) VALUES (2, ?, ?)`, week, stamp(e.now()))
	} else {
		_, err = e.DB.ExecContext(ctx, `UPDATE audit_rule_config SET data = ?, updated_at = ? WHERE id = 2`, week, stamp(e.now()))
	}
	return err == nil, err
}
