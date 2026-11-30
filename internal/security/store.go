package security

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Store keeps events, the whitelist and known login devices. The SQL is
// portable: the panel runs it on PostgreSQL through the compatibility bridge
// and tests run it on SQLite.
type Store struct{ DB *sql.DB }

func NewStore(ctx context.Context, db *sql.DB) (*Store, error) {
	if db == nil {
		return nil, ErrInvalid
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS security_events (
 id TEXT PRIMARY KEY, fingerprint TEXT NOT NULL, category TEXT NOT NULL, rule TEXT NOT NULL, severity TEXT NOT NULL,
 title TEXT NOT NULL, detail TEXT NOT NULL DEFAULT '', host_id TEXT NOT NULL DEFAULT '', source_ip TEXT NOT NULL DEFAULT '',
 user_agent TEXT NOT NULL DEFAULT '', device_id TEXT NOT NULL DEFAULT '', username TEXT NOT NULL DEFAULT '',
 evidence TEXT NOT NULL DEFAULT '{}', count INTEGER NOT NULL DEFAULT 1, status TEXT NOT NULL,
 first_seen TEXT NOT NULL, last_seen TEXT NOT NULL, resolved_at TEXT, resolved_by TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '')`,
		`CREATE INDEX IF NOT EXISTS security_events_open ON security_events(fingerprint, status)`,
		`CREATE INDEX IF NOT EXISTS security_events_seen ON security_events(last_seen)`,
		`CREATE TABLE IF NOT EXISTS security_whitelist (
 id TEXT PRIMARY KEY, kind TEXT NOT NULL, value TEXT NOT NULL, host_id TEXT NOT NULL DEFAULT '', note TEXT NOT NULL DEFAULT '',
 created_by TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS security_known_devices (
 user_id TEXT NOT NULL, device_id TEXT NOT NULL, ip TEXT NOT NULL, user_agent TEXT NOT NULL DEFAULT '',
 first_seen TEXT NOT NULL, last_seen TEXT NOT NULL, PRIMARY KEY(user_id, device_id, ip))`,
	} {
		if _, err := db.ExecContext(ctx, statement); err != nil {
			return nil, err
		}
	}
	if err := ensureJobSchema(ctx, db); err != nil {
		return nil, err
	}
	return &Store{DB: db}, nil
}

const eventColumns = `id,fingerprint,category,rule,severity,title,detail,host_id,source_ip,user_agent,device_id,username,evidence,count,status,first_seen,last_seen,resolved_at,resolved_by,note`

func formatTime(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }

func parseTime(value string) time.Time {
	t, _ := time.Parse(time.RFC3339Nano, value)
	return t
}

type scanner interface{ Scan(...any) error }

func scanEvent(row scanner) (Event, error) {
	var event Event
	var severity, status, evidence, first, last string
	var resolved sql.NullString
	if err := row.Scan(&event.ID, &event.Fingerprint, &event.Category, &event.Rule, &severity, &event.Title, &event.Detail, &event.HostID, &event.SourceIP, &event.UserAgent, &event.DeviceID, &event.Username, &evidence, &event.Count, &status, &first, &last, &resolved, &event.ResolvedBy, &event.Note); err != nil {
		return Event{}, err
	}
	event.Severity, event.Status = Severity(severity), Status(status)
	event.FirstSeen, event.LastSeen = parseTime(first), parseTime(last)
	if resolved.Valid && resolved.String != "" {
		t := parseTime(resolved.String)
		event.ResolvedAt = &t
	}
	if evidence != "" && evidence != "{}" {
		_ = json.Unmarshal([]byte(evidence), &event.Evidence)
	}
	return event, nil
}

func evidenceJSON(value map[string]string) string {
	if len(value) == 0 {
		return "{}"
	}
	data, _ := json.Marshal(value)
	return string(data)
}

// OpenByFingerprint returns the open event for a fingerprint, if any.
func (s *Store) OpenByFingerprint(ctx context.Context, fingerprint string) (Event, bool, error) {
	row := s.DB.QueryRowContext(ctx, `SELECT `+eventColumns+` FROM security_events WHERE fingerprint=? AND status=? ORDER BY last_seen DESC LIMIT 1`, fingerprint, string(Open))
	event, err := scanEvent(row)
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, false, nil
	}
	return event, err == nil, err
}

func (s *Store) Insert(ctx context.Context, e Event) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO security_events (`+eventColumns+`) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.ID, e.Fingerprint, e.Category, e.Rule, string(e.Severity), e.Title, e.Detail, e.HostID, e.SourceIP, e.UserAgent, e.DeviceID, e.Username,
		evidenceJSON(e.Evidence), e.Count, string(e.Status), formatTime(e.FirstSeen), formatTime(e.LastSeen), nil, e.ResolvedBy, e.Note)
	return err
}

// Touch records a repeat of an open event and may raise its severity.
func (s *Store) Touch(ctx context.Context, e Event) error {
	_, err := s.DB.ExecContext(ctx, `UPDATE security_events SET count=?, last_seen=?, severity=?, title=?, detail=?, user_agent=?, device_id=?, username=?, evidence=? WHERE id=?`,
		e.Count, formatTime(e.LastSeen), string(e.Severity), e.Title, e.Detail, e.UserAgent, e.DeviceID, e.Username, evidenceJSON(e.Evidence), e.ID)
	return err
}

func (s *Store) Get(ctx context.Context, id string) (Event, error) {
	event, err := scanEvent(s.DB.QueryRowContext(ctx, `SELECT `+eventColumns+` FROM security_events WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Event{}, ErrNotFound
	}
	return event, err
}

func (s *Store) SetStatus(ctx context.Context, id string, status Status, by, note string, at time.Time) error {
	var resolved any
	if status != Open {
		resolved = formatTime(at)
	}
	result, err := s.DB.ExecContext(ctx, `UPDATE security_events SET status=?, resolved_at=?, resolved_by=?, note=? WHERE id=?`, string(status), resolved, by, note, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) List(ctx context.Context, filter Filter) ([]Event, int, error) {
	where, args := []string{"1=1"}, []any{}
	if filter.HostID != "" {
		if filter.HostID == "panel" {
			where = append(where, "host_id=''")
		} else {
			where, args = append(where, "host_id=?"), append(args, filter.HostID)
		}
	}
	for column, value := range map[string]string{"category": filter.Category, "severity": filter.Severity, "status": filter.Status} {
		if value != "" {
			where, args = append(where, column+"=?"), append(args, value)
		}
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		like := "%" + strings.ToLower(q) + "%"
		where = append(where, "(LOWER(title) LIKE ? OR LOWER(detail) LIKE ? OR source_ip LIKE ? OR LOWER(username) LIKE ? OR LOWER(rule) LIKE ?)")
		args = append(args, like, like, like, like, like)
	}
	clause := strings.Join(where, " AND ")
	var total int
	if err := s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_events WHERE `+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT `+eventColumns+` FROM security_events WHERE `+clause+` ORDER BY last_seen DESC LIMIT ? OFFSET ?`, append(args, limit, max(filter.Offset, 0))...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, 0, err
		}
		events = append(events, event)
	}
	return events, total, rows.Err()
}

// OpenEvents returns every open event (bounded); the overview is built from it.
func (s *Store) OpenEvents(ctx context.Context) ([]Event, error) {
	all := []Event{}
	for offset := 0; ; offset += 500 {
		events, _, err := s.List(ctx, Filter{Status: string(Open), Limit: 500, Offset: offset})
		if err != nil {
			return nil, err
		}
		all = append(all, events...)
		if len(events) < 500 {
			return all, nil
		}
	}
}

// Since returns events seen or closed after the cutoff (bounded), for reports.
func (s *Store) Since(ctx context.Context, since time.Time) ([]Event, error) {
	cutoff := formatTime(since)
	rows, err := s.DB.QueryContext(ctx, `SELECT `+eventColumns+` FROM security_events WHERE last_seen>=? OR resolved_at>=? ORDER BY last_seen DESC LIMIT 5000`, cutoff, cutoff)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	events := []Event{}
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

// Prune drops closed events older than the cutoff so the table stays small.
func (s *Store) Prune(ctx context.Context, before time.Time) error {
	_, err := s.DB.ExecContext(ctx, `DELETE FROM security_events WHERE status<>? AND last_seen<?`, string(Open), formatTime(before))
	return err
}

func (s *Store) Whitelist(ctx context.Context) ([]WhitelistEntry, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,kind,value,host_id,note,created_by,created_at FROM security_whitelist ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	entries := []WhitelistEntry{}
	for rows.Next() {
		var entry WhitelistEntry
		var created string
		if err := rows.Scan(&entry.ID, &entry.Kind, &entry.Value, &entry.HostID, &entry.Note, &entry.CreatedBy, &created); err != nil {
			return nil, err
		}
		entry.CreatedAt = parseTime(created)
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}

func (s *Store) AddWhitelist(ctx context.Context, entry WhitelistEntry) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO security_whitelist (id,kind,value,host_id,note,created_by,created_at) VALUES (?,?,?,?,?,?,?)`, entry.ID, entry.Kind, entry.Value, entry.HostID, entry.Note, entry.CreatedBy, formatTime(entry.CreatedAt))
	return err
}

func (s *Store) DeleteWhitelist(ctx context.Context, id string) error {
	result, err := s.DB.ExecContext(ctx, `DELETE FROM security_whitelist WHERE id=?`, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// SeenDevice records a login and reports whether this device and this
// address were already known for the account, and whether the account had
// any earlier login at all.
func (s *Store) SeenDevice(ctx context.Context, device KnownDevice) (knownDevice, knownIP, anyBefore bool, err error) {
	var n int
	if err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_known_devices WHERE user_id=?`, device.UserID).Scan(&n); err != nil {
		return
	}
	anyBefore = n > 0
	if err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_known_devices WHERE user_id=? AND device_id=?`, device.UserID, device.DeviceID).Scan(&n); err != nil {
		return
	}
	knownDevice = n > 0
	if err = s.DB.QueryRowContext(ctx, `SELECT COUNT(*) FROM security_known_devices WHERE user_id=? AND ip=?`, device.UserID, device.IP).Scan(&n); err != nil {
		return
	}
	knownIP = n > 0
	now := formatTime(device.LastSeen)
	result, err := s.DB.ExecContext(ctx, `UPDATE security_known_devices SET last_seen=?, user_agent=? WHERE user_id=? AND device_id=? AND ip=?`, now, device.UserAgent, device.UserID, device.DeviceID, device.IP)
	if err != nil {
		return
	}
	if updated, _ := result.RowsAffected(); updated == 0 {
		_, err = s.DB.ExecContext(ctx, `INSERT INTO security_known_devices (user_id,device_id,ip,user_agent,first_seen,last_seen) VALUES (?,?,?,?,?,?)`, device.UserID, device.DeviceID, device.IP, device.UserAgent, now, now)
	}
	return
}
