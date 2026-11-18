package inventory

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// ChangeQuery selects a host's changes, newest first.
type ChangeQuery struct {
	HostID   string
	Source   string
	Category string
	Since    time.Time
	Until    time.Time
	Limit    int
	// HostEventIDs keeps changes a host audit event explains (log audit).
	HostEventIDs []string
}

// ChangeLog keeps asset and state changes per host.
type ChangeLog interface {
	Record(context.Context, string, []Change, time.Time) error
	List(ctx context.Context, hostID string, limit int) ([]Change, error)
	Query(ctx context.Context, query ChangeQuery) ([]Change, error)
	Get(ctx context.Context, hostID, id string) (Change, error)
	// Ack records whose an outside change was (mine, not_mine, ignored).
	Ack(ctx context.Context, hostID, id, state, by, note string, at time.Time) (Change, error)
	// Pending is every outside change since a time that nobody answered yet.
	Pending(ctx context.Context, since time.Time) ([]Change, error)
}

// ErrChangeNotFound: no such change on that host.
var ErrChangeNotFound = errors.New("change not found")

// ErrAlreadyAnswered: someone already said whose the change was.
var ErrAlreadyAnswered = errors.New("this change was already answered")

type SQLChangeLog struct {
	db    *sql.DB
	mu    sync.Mutex
	ready bool
}

func NewSQLChangeLog(db *sql.DB) *SQLChangeLog { return &SQLChangeLog{db: db} }

// changeColumns added after the table first shipped (also in
// internal/migration/postgres_schema.sql).
var changeColumns = []string{
	"source TEXT NOT NULL DEFAULT ''", "actor_kind TEXT NOT NULL DEFAULT ''", "actor_id TEXT NOT NULL DEFAULT ''",
	"audit_id TEXT NOT NULL DEFAULT ''", "sensitive INTEGER NOT NULL DEFAULT 0", "ack_state TEXT NOT NULL DEFAULT ''",
	"ack_by TEXT NOT NULL DEFAULT ''", "ack_at TEXT NOT NULL DEFAULT ''", "ack_note TEXT NOT NULL DEFAULT ''", "hint TEXT NOT NULL DEFAULT ''", "host_event_id TEXT NOT NULL DEFAULT ''",
}

func (l *SQLChangeLog) ensure(ctx context.Context) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ready {
		return nil
	}
	for _, statement := range []string{
		`CREATE TABLE IF NOT EXISTS host_asset_changes (id TEXT PRIMARY KEY, host_id TEXT NOT NULL, category TEXT NOT NULL, item_key TEXT NOT NULL, kind TEXT NOT NULL, before_value TEXT NOT NULL DEFAULT '', after_value TEXT NOT NULL DEFAULT '', changed_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS host_asset_changes_host ON host_asset_changes(host_id, changed_at)`,
	} {
		if _, err := l.db.ExecContext(ctx, statement); err != nil {
			return err
		}
	}
	existing := map[string]bool{}
	if rows, err := l.db.QueryContext(ctx, `SELECT * FROM host_asset_changes WHERE 1=0`); err == nil {
		names, _ := rows.Columns()
		_ = rows.Close()
		for _, name := range names {
			existing[strings.ToLower(name)] = true
		}
	}
	for _, column := range changeColumns {
		name, _, _ := strings.Cut(column, " ")
		if existing[name] {
			continue
		}
		if _, err := l.db.ExecContext(ctx, `ALTER TABLE host_asset_changes ADD COLUMN `+column); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate") && !strings.Contains(strings.ToLower(err.Error()), "already exists") {
			return err
		}
	}
	_, _ = l.db.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS host_asset_changes_pending ON host_asset_changes(source, ack_state, changed_at)`)
	l.ready = true
	return nil
}

func flag(value bool) int {
	if value {
		return 1
	}
	return 0
}

func (l *SQLChangeLog) Record(ctx context.Context, hostID string, changes []Change, at time.Time) error {
	if l == nil || l.db == nil || len(changes) == 0 {
		return nil
	}
	if err := l.ensure(ctx); err != nil {
		return err
	}
	tx, err := l.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	stamp := at.UTC().Format(time.RFC3339Nano)
	for _, change := range changes {
		if _, err = tx.ExecContext(ctx, `INSERT INTO host_asset_changes (id,host_id,category,item_key,kind,before_value,after_value,changed_at,source,actor_kind,actor_id,audit_id,sensitive,ack_state,ack_by,ack_at,ack_note,hint,host_event_id) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			uuid.NewString(), hostID, change.Category, clipText(change.Key, 256), change.Kind, clipText(change.Before, 2000), clipText(change.After, 2000), stamp,
			change.Source, change.ActorKind, clipText(change.ActorID, 128), change.AuditID, flag(change.Sensitive), change.AckState, change.AckBy, "", clipText(change.AckNote, 500), clipText(change.Hint, 500), change.HostEventID); err != nil {
			return err
		}
	}
	// Keep the newest rows within the retention only.
	if _, err = tx.ExecContext(ctx, `DELETE FROM host_asset_changes WHERE host_id=? AND (changed_at < ? OR id NOT IN (SELECT id FROM host_asset_changes WHERE host_id=? ORDER BY changed_at DESC LIMIT ?))`, hostID, at.Add(-ChangeRetention).UTC().Format(time.RFC3339Nano), hostID, MaxChangesPerHost); err != nil {
		return err
	}
	return tx.Commit()
}

const changeSelect = `SELECT id,host_id,category,item_key,kind,before_value,after_value,changed_at,source,actor_kind,actor_id,audit_id,sensitive,ack_state,ack_by,ack_at,ack_note,hint,host_event_id FROM host_asset_changes`

func scanChanges(rows *sql.Rows) ([]Change, error) {
	defer rows.Close()
	changes := []Change{}
	for rows.Next() {
		var change Change
		var stamp, ackAt string
		var sensitive int
		if err := rows.Scan(&change.ID, &change.HostID, &change.Category, &change.Key, &change.Kind, &change.Before, &change.After, &stamp,
			&change.Source, &change.ActorKind, &change.ActorID, &change.AuditID, &sensitive, &change.AckState, &change.AckBy, &ackAt, &change.AckNote, &change.Hint, &change.HostEventID); err != nil {
			return nil, err
		}
		change.ChangedAt, _ = time.Parse(time.RFC3339Nano, stamp)
		change.Sensitive = sensitive == 1
		if parsed, err := time.Parse(time.RFC3339Nano, ackAt); err == nil {
			change.AckAt = &parsed
		}
		changes = append(changes, change)
	}
	return changes, rows.Err()
}

func (l *SQLChangeLog) List(ctx context.Context, hostID string, limit int) ([]Change, error) {
	return l.Query(ctx, ChangeQuery{HostID: hostID, Limit: limit})
}

func (l *SQLChangeLog) Query(ctx context.Context, query ChangeQuery) ([]Change, error) {
	if l == nil || l.db == nil {
		return []Change{}, nil
	}
	if err := l.ensure(ctx); err != nil {
		return nil, err
	}
	if query.Limit <= 0 || query.Limit > MaxChangesPerHost {
		query.Limit = 200
	}
	where, args := []string{"host_id=?"}, []any{query.HostID}
	if len(query.HostEventIDs) > 0 {
		where = append(where, "host_event_id IN ("+strings.TrimSuffix(strings.Repeat("?,", len(query.HostEventIDs)), ",")+")")
		for _, id := range query.HostEventIDs {
			args = append(args, id)
		}
	}
	if query.Source != "" {
		where, args = append(where, "source=?"), append(args, query.Source)
	}
	if query.Category != "" {
		where, args = append(where, "category=?"), append(args, query.Category)
	}
	if !query.Since.IsZero() {
		where, args = append(where, "changed_at>=?"), append(args, query.Since.UTC().Format(time.RFC3339Nano))
	}
	if !query.Until.IsZero() {
		where, args = append(where, "changed_at<=?"), append(args, query.Until.UTC().Format(time.RFC3339Nano))
	}
	rows, err := l.db.QueryContext(ctx, changeSelect+` WHERE `+strings.Join(where, " AND ")+` ORDER BY changed_at DESC, category, item_key LIMIT ?`, append(args, query.Limit)...)
	if err != nil {
		return nil, err
	}
	return scanChanges(rows)
}

func (l *SQLChangeLog) Get(ctx context.Context, hostID, id string) (Change, error) {
	if l == nil || l.db == nil {
		return Change{}, ErrChangeNotFound
	}
	if err := l.ensure(ctx); err != nil {
		return Change{}, err
	}
	rows, err := l.db.QueryContext(ctx, changeSelect+` WHERE host_id=? AND id=?`, hostID, id)
	if err != nil {
		return Change{}, err
	}
	changes, err := scanChanges(rows)
	if err != nil {
		return Change{}, err
	}
	if len(changes) == 0 {
		return Change{}, ErrChangeNotFound
	}
	return changes[0], nil
}

func (l *SQLChangeLog) Ack(ctx context.Context, hostID, id, state, by, note string, at time.Time) (Change, error) {
	change, err := l.Get(ctx, hostID, id)
	if err != nil {
		return Change{}, err
	}
	if change.AckState != "" {
		return change, ErrAlreadyAnswered
	}
	stamp := at.UTC().Format(time.RFC3339Nano)
	result, err := l.db.ExecContext(ctx, `UPDATE host_asset_changes SET ack_state=?, ack_by=?, ack_at=?, ack_note=? WHERE host_id=? AND id=? AND ack_state=''`, state, by, stamp, clipText(note, 500), hostID, id)
	if err != nil {
		return Change{}, err
	}
	if count, _ := result.RowsAffected(); count == 0 {
		return change, ErrAlreadyAnswered
	}
	return l.Get(ctx, hostID, id)
}

func (l *SQLChangeLog) Pending(ctx context.Context, since time.Time) ([]Change, error) {
	if l == nil || l.db == nil {
		return []Change{}, nil
	}
	if err := l.ensure(ctx); err != nil {
		return nil, err
	}
	rows, err := l.db.QueryContext(ctx, changeSelect+` WHERE source='outside' AND ack_state='' AND changed_at>=? ORDER BY changed_at DESC LIMIT 500`, since.UTC().Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	return scanChanges(rows)
}

func clipText(value string, limit int) string {
	if len(value) <= limit {
		return value
	}
	cut := limit
	for cut > 0 && cut < len(value) && (value[cut]&0xC0) == 0x80 {
		cut--
	}
	return value[:cut]
}

// MemoryChangeLog is for tests and for running without a database.
type MemoryChangeLog struct {
	mu   sync.Mutex
	rows map[string][]Change
}

func NewMemoryChangeLog() *MemoryChangeLog { return &MemoryChangeLog{rows: map[string][]Change{}} }

func (l *MemoryChangeLog) Record(_ context.Context, hostID string, changes []Change, at time.Time) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, change := range changes {
		change.ID, change.HostID, change.ChangedAt = uuid.NewString(), hostID, at
		l.rows[hostID] = append([]Change{change}, l.rows[hostID]...)
	}
	if len(l.rows[hostID]) > MaxChangesPerHost {
		l.rows[hostID] = l.rows[hostID][:MaxChangesPerHost]
	}
	return nil
}

func (l *MemoryChangeLog) List(ctx context.Context, hostID string, limit int) ([]Change, error) {
	return l.Query(ctx, ChangeQuery{HostID: hostID, Limit: limit})
}

func (l *MemoryChangeLog) Query(_ context.Context, query ChangeQuery) ([]Change, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Change{}
	for _, change := range l.rows[query.HostID] {
		if query.Source != "" && change.Source != query.Source || query.Category != "" && change.Category != query.Category ||
			!query.Since.IsZero() && change.ChangedAt.Before(query.Since) || !query.Until.IsZero() && change.ChangedAt.After(query.Until) {
			continue
		}
		out = append(out, change)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ChangedAt.After(out[j].ChangedAt) })
	if query.Limit > 0 && len(out) > query.Limit {
		out = out[:query.Limit]
	}
	return out, nil
}

func (l *MemoryChangeLog) Get(_ context.Context, hostID, id string) (Change, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, change := range l.rows[hostID] {
		if change.ID == id {
			return change, nil
		}
	}
	return Change{}, ErrChangeNotFound
}

func (l *MemoryChangeLog) Ack(_ context.Context, hostID, id, state, by, note string, at time.Time) (Change, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	for index, change := range l.rows[hostID] {
		if change.ID != id {
			continue
		}
		if change.AckState != "" {
			return change, ErrAlreadyAnswered
		}
		change.AckState, change.AckBy, change.AckNote, change.AckAt = state, by, note, &at
		l.rows[hostID][index] = change
		return change, nil
	}
	return Change{}, ErrChangeNotFound
}

func (l *MemoryChangeLog) Pending(_ context.Context, since time.Time) ([]Change, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := []Change{}
	for _, rows := range l.rows {
		for _, change := range rows {
			if change.Source == "outside" && change.AckState == "" && !change.ChangedAt.Before(since) {
				out = append(out, change)
			}
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ChangedAt.After(out[j].ChangedAt) })
	return out, nil
}

// ErrNoChangeLog is returned when history is asked for but not kept.
var ErrNoChangeLog = errors.New("asset change history is not available")

// Attributor decides who made each change (design C) before it is stored.
type Attributor func(ctx context.Context, hostID string, changes []Change, items []Item, at time.Time) []Change

// WithChangeLog makes Replace record what changed since the last report.
func (s *Service) WithChangeLog(log ChangeLog) *Service {
	s.changes = log
	return s
}

// WithAttributor sets who-made-it for new changes.
func (s *Service) WithAttributor(attribute Attributor) *Service {
	s.attribute = attribute
	return s
}

// ChangeLog is the history store (nil when none is kept).
func (s *Service) ChangeLog() ChangeLog {
	if s == nil {
		return nil
	}
	return s.changes
}

func (s *Service) Changes(ctx context.Context, hostID string, limit int) ([]Change, error) {
	if s == nil || s.changes == nil {
		return nil, ErrNoChangeLog
	}
	if strings.TrimSpace(hostID) == "" {
		return nil, ErrInvalid
	}
	return s.changes.List(ctx, hostID, limit)
}

// QueryChanges selects a host's changes.
func (s *Service) QueryChanges(ctx context.Context, query ChangeQuery) ([]Change, error) {
	if s == nil || s.changes == nil {
		return nil, ErrNoChangeLog
	}
	if strings.TrimSpace(query.HostID) == "" {
		return nil, ErrInvalid
	}
	return s.changes.Query(ctx, query)
}
