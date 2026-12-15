package logaudit

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// SQLStore keeps events in the panel database (tables also in
// internal/migration/postgres_schema.sql). Times are fixed-width UTC text so
// the same statements sort and compare on SQLite and PostgreSQL.
type SQLStore struct {
	db    *sql.DB
	key   []byte
	mu    sync.Mutex // serialises chain writers and schema setup
	ready bool
	// ArchiveDir is where archived segments are kept ("" keeps everything in
	// the database).
	ArchiveDir string
}

// NewSQLStore stores events in db. key is the chain key (audit.ChainKey);
// without one the chain is plain SHA-256.
func NewSQLStore(db *sql.DB, key []byte) *SQLStore { return &SQLStore{db: db, key: key} }

var schema = []string{
	`CREATE TABLE IF NOT EXISTS log_audit_events (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, source TEXT NOT NULL, seq BIGINT NOT NULL DEFAULT 0, chain_seq BIGINT NOT NULL, kind TEXT NOT NULL, severity TEXT NOT NULL, actor TEXT NOT NULL DEFAULT '', origin TEXT NOT NULL DEFAULT '', target TEXT NOT NULL DEFAULT '', outcome TEXT NOT NULL DEFAULT '', message TEXT NOT NULL DEFAULT '', fields TEXT NOT NULL DEFAULT '{}', trace_id TEXT NOT NULL DEFAULT '', at TEXT NOT NULL, received_at TEXT NOT NULL, clock_suspect INTEGER NOT NULL DEFAULT 0, prev_hash TEXT NOT NULL, hash TEXT NOT NULL)`,
	`CREATE UNIQUE INDEX IF NOT EXISTS log_audit_events_chain ON log_audit_events(host_id, chain_seq)`,
	`CREATE INDEX IF NOT EXISTS log_audit_events_host_at ON log_audit_events(host_id, at)`,
	`CREATE INDEX IF NOT EXISTS log_audit_events_kind_at ON log_audit_events(kind, at)`,
	`CREATE INDEX IF NOT EXISTS log_audit_events_received ON log_audit_events(received_at)`,
	`CREATE TABLE IF NOT EXISTS log_audit_sources (host_id TEXT NOT NULL, source TEXT NOT NULL, epoch TEXT NOT NULL DEFAULT '', last_seq BIGINT NOT NULL DEFAULT 0, last_at TEXT NOT NULL DEFAULT '', received_at TEXT NOT NULL DEFAULT '', mode TEXT NOT NULL DEFAULT '', buffer_bytes BIGINT NOT NULL DEFAULT 0, dropped BIGINT NOT NULL DEFAULT 0, gaps BIGINT NOT NULL DEFAULT 0, error TEXT NOT NULL DEFAULT '', PRIMARY KEY (host_id, source))`,
	`CREATE TABLE IF NOT EXISTS log_audit_anchors (host_id TEXT PRIMARY KEY, chain_seq BIGINT NOT NULL, hash TEXT NOT NULL, moved_at TEXT NOT NULL)`,
	`CREATE TABLE IF NOT EXISTS log_audit_checks (host_id TEXT PRIMARY KEY, checked_at TEXT NOT NULL, result TEXT NOT NULL)`,
}

func (s *SQLStore) ensureLocked(ctx context.Context) error {
	if s.ready {
		return nil
	}
	for _, statement := range schema {
		if _, err := s.db.ExecContext(ctx, statement); err != nil && !tolerated(statement) {
			return err
		}
	}
	s.ready = true
	return nil
}

func (s *SQLStore) ensure(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ensureLocked(ctx)
}

const stampLayout = "2006-01-02T15:04:05.000000000Z"

func stamp(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.UTC().Format(stampLayout)
}

func parseStamp(text string) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, text)
	return at.UTC()
}

// hashEvent is the event's chain hash; every stored field takes part.
func hashEvent(key []byte, event Event) string {
	fields, _ := json.Marshal(sortedFields(event.Fields))
	clock := "0"
	if event.ClockSuspect {
		clock = "1"
	}
	parts := []string{strconv.FormatInt(event.ChainSeq, 10), event.PrevHash, event.ID, event.HostID, event.Source, strconv.FormatInt(event.Seq, 10), event.Kind, event.Severity, event.Actor, event.Origin, event.Target, event.Outcome, event.Message, string(fields), event.TraceID, stamp(event.At), stamp(event.ReceivedAt), clock}
	raw, _ := json.Marshal(parts)
	if len(key) == 0 {
		sum := sha256.Sum256(raw)
		return hex.EncodeToString(sum[:])
	}
	mac := hmac.New(sha256.New, key)
	mac.Write(raw)
	return hex.EncodeToString(mac.Sum(nil))
}

// sortedFields gives the fields a stable order for hashing.
func sortedFields(fields map[string]string) [][2]string {
	keys := make([]string, 0, len(fields))
	for key := range fields {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	out := make([][2]string, 0, len(keys))
	for _, key := range keys {
		out = append(out, [2]string{key, fields[key]})
	}
	return out
}

// head is the last chain position and hash of a host: its newest event, or
// the anchor retention left, or the start.
func head(ctx context.Context, tx *sql.Tx, hostID string) (int64, string, error) {
	var seq int64
	var hash string
	err := tx.QueryRowContext(ctx, `SELECT chain_seq, hash FROM log_audit_events WHERE host_id = ? ORDER BY chain_seq DESC LIMIT 1`, hostID).Scan(&seq, &hash)
	if err == nil {
		return seq, hash, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return 0, "", err
	}
	err = tx.QueryRowContext(ctx, `SELECT chain_seq, hash FROM log_audit_anchors WHERE host_id = ?`, hostID).Scan(&seq, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, "", nil
	}
	return seq, hash, err
}

// Sources returns a host's source states ("" for every host).
func (s *SQLStore) Sources(ctx context.Context, hostID string) ([]Source, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	query := `SELECT host_id, source, epoch, last_seq, last_at, received_at, mode, buffer_bytes, dropped, gaps, error FROM log_audit_sources`
	args := []any{}
	if hostID != "" {
		query += ` WHERE host_id = ?`
		args = append(args, hostID)
	}
	rows, err := s.db.QueryContext(ctx, query+` ORDER BY host_id, source`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Source{}
	for rows.Next() {
		var item Source
		var lastAt, receivedAt string
		if err = rows.Scan(&item.HostID, &item.Source, &item.Epoch, &item.LastSeq, &lastAt, &receivedAt, &item.Mode, &item.BufferBytes, &item.Dropped, &item.Gaps, &item.Error); err != nil {
			return nil, err
		}
		item.LastAt, item.ReceivedAt = parseStamp(lastAt), parseStamp(receivedAt)
		out = append(out, item)
	}
	return out, rows.Err()
}

// Batch is what one Agent report changes: source states to save and events
// to append to the host's chain, in order.
type Batch struct {
	HostID  string
	Sources []Source
	Events  []Event
}

// Apply saves a batch in one transaction, numbering and hashing the events
// onto the host's chain. It returns the stored events.
func (s *SQLStore) Apply(ctx context.Context, batch Batch) ([]Event, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	seq, previous, err := head(ctx, tx, batch.HostID)
	if err != nil {
		return nil, err
	}
	stored := make([]Event, 0, len(batch.Events))
	for _, event := range batch.Events {
		seq++
		event.HostID, event.ChainSeq, event.PrevHash = batch.HostID, seq, previous
		if event.Fields == nil {
			event.Fields = map[string]string{}
		}
		event.Hash = hashEvent(s.key, event)
		fields, _ := json.Marshal(event.Fields)
		clock := 0
		if event.ClockSuspect {
			clock = 1
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO log_audit_events (id, host_id, source, seq, chain_seq, kind, severity, actor, origin, target, outcome, message, fields, trace_id, at, received_at, clock_suspect, prev_hash, hash) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			event.ID, event.HostID, event.Source, event.Seq, event.ChainSeq, event.Kind, event.Severity, event.Actor, event.Origin, event.Target, event.Outcome, event.Message, string(fields), event.TraceID, stamp(event.At), stamp(event.ReceivedAt), clock, event.PrevHash, event.Hash); err != nil {
			return nil, err
		}
		previous = event.Hash
		stored = append(stored, event)
	}
	for _, source := range batch.Sources {
		result, err := tx.ExecContext(ctx, `UPDATE log_audit_sources SET epoch = ?, last_seq = ?, last_at = ?, received_at = ?, mode = ?, buffer_bytes = ?, dropped = ?, gaps = ?, error = ? WHERE host_id = ? AND source = ?`,
			source.Epoch, source.LastSeq, stamp(source.LastAt), stamp(source.ReceivedAt), source.Mode, source.BufferBytes, source.Dropped, source.Gaps, source.Error, batch.HostID, source.Source)
		if err != nil {
			return nil, err
		}
		if changed, _ := result.RowsAffected(); changed == 0 {
			if _, err = tx.ExecContext(ctx, `INSERT INTO log_audit_sources (host_id, source, epoch, last_seq, last_at, received_at, mode, buffer_bytes, dropped, gaps, error) VALUES (?,?,?,?,?,?,?,?,?,?,?)`,
				batch.HostID, source.Source, source.Epoch, source.LastSeq, stamp(source.LastAt), stamp(source.ReceivedAt), source.Mode, source.BufferBytes, source.Dropped, source.Gaps, source.Error); err != nil {
				return nil, err
			}
		}
	}
	if err = tx.Commit(); err != nil {
		return nil, err
	}
	return stored, nil
}

const eventColumns = `id, host_id, source, seq, chain_seq, kind, severity, actor, origin, target, outcome, message, fields, trace_id, at, received_at, clock_suspect, prev_hash, hash`

func scanEvent(rows interface{ Scan(...any) error }) (Event, error) {
	var event Event
	var fields, at, received string
	var clock int
	if err := rows.Scan(&event.ID, &event.HostID, &event.Source, &event.Seq, &event.ChainSeq, &event.Kind, &event.Severity, &event.Actor, &event.Origin, &event.Target, &event.Outcome, &event.Message, &fields, &event.TraceID, &at, &received, &clock, &event.PrevHash, &event.Hash); err != nil {
		return Event{}, err
	}
	event.Fields = map[string]string{}
	_ = json.Unmarshal([]byte(fields), &event.Fields)
	event.At, event.ReceivedAt, event.ClockSuspect = parseStamp(at), parseStamp(received), clock == 1
	return event, nil
}

func where(filter Filter) (string, []any) {
	clauses, args := []string{}, []any{}
	if filter.HostID != "" {
		clauses, args = append(clauses, "host_id = ?"), append(args, filter.HostID)
	}
	if filter.Restricted {
		if len(filter.HostIDs) == 0 {
			clauses = append(clauses, "1 = 0")
		} else {
			marks := strings.TrimSuffix(strings.Repeat("?,", len(filter.HostIDs)), ",")
			clauses = append(clauses, "host_id IN ("+marks+")")
			for _, id := range filter.HostIDs {
				args = append(args, id)
			}
		}
	}
	if len(filter.Kinds) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(filter.Kinds)), ",")
		clauses = append(clauses, "kind IN ("+marks+")")
		for _, kind := range filter.Kinds {
			args = append(args, kind)
		}
	}
	if filter.Outcome != "" {
		clauses, args = append(clauses, "outcome = ?"), append(args, filter.Outcome)
	}
	if filter.TraceID != "" {
		clauses = append(clauses, "(trace_id = ? OR id IN (SELECT event_id FROM log_audit_attribution WHERE trace_id = ?))")
		args = append(args, filter.TraceID, filter.TraceID)
	}
	if filter.AttributedTo != "" {
		clauses, args = append(clauses, "id IN (SELECT event_id FROM log_audit_attribution WHERE user_id = ?)"), append(args, filter.AttributedTo)
	}
	if len(filter.ExcludeKinds) > 0 {
		marks := strings.TrimSuffix(strings.Repeat("?,", len(filter.ExcludeKinds)), ",")
		clauses = append(clauses, "kind NOT IN ("+marks+")")
		for _, kind := range filter.ExcludeKinds {
			args = append(args, kind)
		}
	}
	if !filter.From.IsZero() {
		clauses, args = append(clauses, "at >= ?"), append(args, stamp(filter.From))
	}
	if !filter.To.IsZero() {
		clauses, args = append(clauses, "at < ?"), append(args, stamp(filter.To))
	}
	if query := strings.ToLower(strings.TrimSpace(filter.Query)); query != "" {
		like := "%" + strings.NewReplacer("%", "", "_", "").Replace(query) + "%"
		clauses = append(clauses, "(LOWER(actor) LIKE ? OR LOWER(origin) LIKE ? OR LOWER(target) LIKE ? OR LOWER(message) LIKE ?)")
		args = append(args, like, like, like, like)
	}
	if len(clauses) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(clauses, " AND "), args
}

// List returns matching events, newest first, and how many match.
func (s *SQLStore) List(ctx context.Context, filter Filter) ([]Event, int, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, 0, err
	}
	clause, args := where(filter)
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM log_audit_events`+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := filter.Limit
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+eventColumns+` FROM log_audit_events`+clause+` ORDER BY at DESC, chain_seq DESC LIMIT ? OFFSET ?`, append(args, limit, max(filter.Offset, 0))...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, event)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	rows.Close()
	// Archived records are all older than the table's: they follow it.
	offset := max(filter.Offset, 0)
	need := offset + limit - total
	archived, more, err := s.archivedMatches(ctx, filter, max(need, 0))
	if err != nil {
		return nil, 0, err
	}
	if need > 0 {
		skip := min(max(offset-total, 0), len(archived))
		for _, event := range archived[skip:] {
			if len(out) >= limit {
				break
			}
			out = append(out, event)
		}
	}
	return out, total + more, nil
}

// CountKinds counts a host's events by kind since a time.
func (s *SQLStore) CountKinds(ctx context.Context, hostID string, since time.Time) (map[string]int, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT kind, COUNT(*) FROM log_audit_events WHERE host_id = ? AND at >= ? GROUP BY kind`, hostID, stamp(since))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var kind string
		var count int
		if err = rows.Scan(&kind, &count); err != nil {
			return nil, err
		}
		out[kind] = count
	}
	return out, rows.Err()
}

// TopOrigins counts where a host's events of one kind came from.
func (s *SQLStore) TopOrigins(ctx context.Context, hostID, kind string, since time.Time, limit int) ([]Count, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT origin, COUNT(*) AS n FROM log_audit_events WHERE host_id = ? AND kind = ? AND at >= ? AND origin <> '' GROUP BY origin ORDER BY n DESC, origin LIMIT ?`, hostID, kind, stamp(since), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Count{}
	for rows.Next() {
		var item Count
		if err = rows.Scan(&item.Value, &item.Count); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// Hosts lists the hosts that have a chain.
func (s *SQLStore) Hosts(ctx context.Context) ([]string, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT DISTINCT host_id FROM log_audit_events UNION SELECT host_id FROM log_audit_anchors`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []string{}
	for rows.Next() {
		var id string
		if err = rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	sort.Strings(out)
	return out, rows.Err()
}

// Verify walks a host's chain from its anchor and reports the first record
// that does not hash or link correctly.
func (s *SQLStore) Verify(ctx context.Context, hostID string) (Verify, error) {
	if err := s.ensure(ctx); err != nil {
		return Verify{}, err
	}
	result := Verify{Intact: true}
	var previous string
	err := s.db.QueryRowContext(ctx, `SELECT chain_seq, hash FROM log_audit_anchors WHERE host_id = ?`, hostID).Scan(&result.AnchorSeq, &previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return Verify{}, err
	}
	// The archived part of the chain first, up to the anchor.
	archived, broken, problem, err := s.verifySegments(ctx, hostID, result.AnchorSeq, previous)
	if err != nil {
		return Verify{}, err
	}
	result.Checked, result.Archived = archived, archived
	if broken != 0 {
		result.Intact, result.Problem, result.BrokenAt = false, problem, broken
	}
	expected := result.AnchorSeq + 1
	rows, err := s.db.QueryContext(ctx, `SELECT `+eventColumns+` FROM log_audit_events WHERE host_id = ? ORDER BY chain_seq`, hostID)
	if err != nil {
		return Verify{}, err
	}
	defer rows.Close()
	for rows.Next() {
		event, err := scanEvent(rows)
		if err != nil {
			return Verify{}, err
		}
		result.Checked++
		result.HeadSeq = event.ChainSeq
		if !result.Intact {
			continue
		}
		switch {
		case event.ChainSeq != expected:
			result.Intact, result.Problem = false, "missing"
		case event.PrevHash != previous:
			result.Intact, result.Problem = false, "link"
		case !hmac.Equal([]byte(hashEvent(s.key, event)), []byte(event.Hash)):
			result.Intact, result.Problem = false, "changed"
		}
		if !result.Intact {
			result.BrokenAt, result.BrokenID = event.ChainSeq, event.ID
		}
		expected, previous = event.ChainSeq+1, event.Hash
	}
	return result, rows.Err()
}

// SaveCheck keeps the latest verification of a host.
func (s *SQLStore) SaveCheck(ctx context.Context, hostID string, at time.Time, result Verify) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	raw, _ := json.Marshal(result)
	res, err := s.db.ExecContext(ctx, `UPDATE log_audit_checks SET checked_at = ?, result = ? WHERE host_id = ?`, stamp(at), string(raw), hostID)
	if err != nil {
		return err
	}
	if changed, _ := res.RowsAffected(); changed == 0 {
		_, err = s.db.ExecContext(ctx, `INSERT INTO log_audit_checks (host_id, checked_at, result) VALUES (?,?,?)`, hostID, stamp(at), string(raw))
	}
	return err
}

// LastCheck is the latest saved verification of a host.
func (s *SQLStore) LastCheck(ctx context.Context, hostID string) (Verify, time.Time, bool, error) {
	if err := s.ensure(ctx); err != nil {
		return Verify{}, time.Time{}, false, err
	}
	var at, raw string
	err := s.db.QueryRowContext(ctx, `SELECT checked_at, result FROM log_audit_checks WHERE host_id = ?`, hostID).Scan(&at, &raw)
	if errors.Is(err, sql.ErrNoRows) {
		return Verify{}, time.Time{}, false, nil
	}
	if err != nil {
		return Verify{}, time.Time{}, false, err
	}
	var result Verify
	_ = json.Unmarshal([]byte(raw), &result)
	return result, parseStamp(at), true, nil
}

// PurgeBefore removes events received before the cutoff, oldest first, and
// moves each host's anchor to the last removed record so the chain that is
// left still verifies.
//
// holdFrom, when set, returns the earliest moment a legal hold covers on a
// host (zero for none); nothing received from then on is removed.
func (s *SQLStore) PurgeBefore(ctx context.Context, cutoff time.Time, holdFrom func(hostID string) time.Time) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.ensureLocked(ctx); err != nil {
		return 0, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT host_id, MAX(chain_seq) FROM log_audit_events WHERE received_at < ? GROUP BY host_id`, stamp(cutoff))
	if err != nil {
		return 0, err
	}
	type mark struct {
		host string
		seq  int64
	}
	marks := []mark{}
	for rows.Next() {
		var item mark
		if err = rows.Scan(&item.host, &item.seq); err != nil {
			rows.Close()
			return 0, err
		}
		marks = append(marks, item)
	}
	rows.Close()
	removed := 0
	for _, item := range marks {
		if holdFrom != nil {
			if from := holdFrom(item.host); !from.IsZero() && from.Before(cutoff) {
				var held sql.NullInt64
				if err = s.db.QueryRowContext(ctx, `SELECT MAX(chain_seq) FROM log_audit_events WHERE host_id = ? AND received_at < ?`, item.host, stamp(from.Add(-time.Hour))).Scan(&held); err != nil {
					return removed, err
				}
				if !held.Valid {
					continue
				}
				item.seq = held.Int64
			}
		}
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return removed, err
		}
		var hash string
		if err = tx.QueryRowContext(ctx, `SELECT hash FROM log_audit_events WHERE host_id = ? AND chain_seq = ?`, item.host, item.seq).Scan(&hash); err != nil {
			tx.Rollback()
			return removed, err
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM log_audit_events WHERE host_id = ? AND chain_seq <= ?`, item.host, item.seq)
		if err != nil {
			tx.Rollback()
			return removed, err
		}
		count, _ := result.RowsAffected()
		updated, err := tx.ExecContext(ctx, `UPDATE log_audit_anchors SET chain_seq = ?, hash = ?, moved_at = ? WHERE host_id = ?`, item.seq, hash, stamp(time.Now()), item.host)
		if err != nil {
			tx.Rollback()
			return removed, err
		}
		if changed, _ := updated.RowsAffected(); changed == 0 {
			if _, err = tx.ExecContext(ctx, `INSERT INTO log_audit_anchors (host_id, chain_seq, hash, moved_at) VALUES (?,?,?,?)`, item.host, item.seq, hash, stamp(time.Now())); err != nil {
				tx.Rollback()
				return removed, err
			}
		}
		if err = tx.Commit(); err != nil {
			return removed, err
		}
		removed += int(count)
	}
	return removed, nil
}
