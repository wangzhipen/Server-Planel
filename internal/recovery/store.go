package recovery

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

// stampLayout is fixed-width UTC, so stored times sort as text in any database.
const stampLayout = "2006-01-02T15:04:05.000000000Z"

func stamp(at time.Time) string { return at.UTC().Format(stampLayout) }

func parseStamp(text string) time.Time {
	at, _ := time.Parse(time.RFC3339Nano, text)
	return at
}

func newID() string {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	return hex.EncodeToString(raw)
}

// Store keeps recovery points (table recovery_points). The content of a
// panel-side point is in the payload column, sealed when Encrypted.
type Store struct {
	db    *sql.DB
	once  sync.Once
	ready error
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

const pointColumns = `id,host_id,cluster_id,kind,object,label,source,actor_id,actor,storage,location,size,encrypted,manifest,meta,state,created_at,expires_at,restore`

func (s *Store) ensure(ctx context.Context) error {
	if s == nil || s.db == nil {
		return ErrUnavailable
	}
	s.once.Do(func() {
		for _, statement := range []string{
			`CREATE TABLE IF NOT EXISTS recovery_points (id TEXT PRIMARY KEY, host_id TEXT NOT NULL DEFAULT '', cluster_id TEXT NOT NULL DEFAULT '', kind TEXT NOT NULL, object TEXT NOT NULL, label TEXT NOT NULL DEFAULT '', source TEXT NOT NULL DEFAULT 'panel', actor_id TEXT NOT NULL DEFAULT '', actor TEXT NOT NULL DEFAULT '', storage TEXT NOT NULL, location TEXT NOT NULL DEFAULT '', size BIGINT NOT NULL DEFAULT 0, encrypted INTEGER NOT NULL DEFAULT 0, manifest TEXT NOT NULL DEFAULT '{}', meta TEXT NOT NULL DEFAULT '{}', payload TEXT NOT NULL DEFAULT '', state TEXT NOT NULL, created_at TEXT NOT NULL, expires_at TEXT NOT NULL, restore TEXT NOT NULL DEFAULT '')`,
			`CREATE INDEX IF NOT EXISTS recovery_points_host ON recovery_points (host_id, created_at)`,
			`CREATE INDEX IF NOT EXISTS recovery_points_expiry ON recovery_points (state, expires_at)`,
		} {
			if _, s.ready = s.db.ExecContext(ctx, statement); s.ready != nil {
				return
			}
		}
	})
	return s.ready
}

// restoreRecord is how a Restoration is stored (with its undo data).
type restoreRecord struct {
	Restoration
	Undo map[string]string `json:"undo,omitempty"`
}

func encodeRestore(r *Restoration) string {
	if r == nil {
		return ""
	}
	data, _ := json.Marshal(restoreRecord{Restoration: *r, Undo: r.Undo})
	return string(data)
}

func decodeRestore(text string) *Restoration {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	var record restoreRecord
	if json.Unmarshal([]byte(text), &record) != nil {
		return nil
	}
	record.Restoration.Undo = record.Undo
	return &record.Restoration
}

// Add stores a point with its payload.
func (s *Store) Add(ctx context.Context, point Point, payload string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	manifest, _ := json.Marshal(point.Manifest)
	meta, _ := json.Marshal(point.Meta)
	encrypted := 0
	if point.Encrypted {
		encrypted = 1
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO recovery_points (`+pointColumns+`,payload) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		point.ID, point.HostID, point.ClusterID, string(point.Kind), point.Object, point.Label, point.Source, point.ActorID, point.Actor,
		point.Storage, point.Location, point.Size, encrypted, string(manifest), string(meta), point.State, stamp(point.CreatedAt), stamp(point.ExpiresAt), encodeRestore(point.Restore), payload)
	return err
}

// Update saves a point's state, location, manifest and latest restore.
func (s *Store) Update(ctx context.Context, point Point) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	manifest, _ := json.Marshal(point.Manifest)
	meta, _ := json.Marshal(point.Meta)
	_, err := s.db.ExecContext(ctx, `UPDATE recovery_points SET state=?, location=?, size=?, manifest=?, meta=?, expires_at=?, restore=? WHERE id=?`,
		point.State, point.Location, point.Size, string(manifest), string(meta), stamp(point.ExpiresAt), encodeRestore(point.Restore), point.ID)
	return err
}

// Delete drops a point's record.
func (s *Store) Delete(ctx context.Context, id string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM recovery_points WHERE id=?`, id)
	return err
}

// Get returns one point.
func (s *Store) Get(ctx context.Context, id string) (Point, error) {
	if err := s.ensure(ctx); err != nil {
		return Point{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT `+pointColumns+` FROM recovery_points WHERE id=?`, id)
	if err != nil {
		return Point{}, err
	}
	points, err := scanPoints(rows)
	if err != nil {
		return Point{}, err
	}
	if len(points) == 0 {
		return Point{}, ErrNotFound
	}
	return points[0], nil
}

// Payload returns a panel-side point's stored content.
func (s *Store) Payload(ctx context.Context, id string) (string, error) {
	if err := s.ensure(ctx); err != nil {
		return "", err
	}
	var payload string
	err := s.db.QueryRowContext(ctx, `SELECT payload FROM recovery_points WHERE id=?`, id).Scan(&payload)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return payload, err
}

// ClearPayload empties a purged panel-side point's content.
func (s *Store) ClearPayload(ctx context.Context, id string) error {
	if err := s.ensure(ctx); err != nil {
		return err
	}
	_, err := s.db.ExecContext(ctx, `UPDATE recovery_points SET payload='' WHERE id=?`, id)
	return err
}

// Filter narrows a listing.
type Filter struct {
	HostID    string
	ClusterID string
	// AnyHost lists every host's points (HostID ignored).
	AnyHost bool
	Kind    Kind
	// States limits the states; empty means every state but purged.
	States []string
	// ExpiredBy lists points whose expiry is before it.
	ExpiredBy time.Time
	Limit     int
}

// List returns points, newest first.
func (s *Store) List(ctx context.Context, filter Filter) ([]Point, error) {
	if err := s.ensure(ctx); err != nil {
		return nil, err
	}
	where, args := []string{}, []any{}
	if !filter.AnyHost {
		where, args = append(where, "host_id=?"), append(args, filter.HostID)
	}
	if filter.ClusterID != "" {
		where, args = append(where, "cluster_id=?"), append(args, filter.ClusterID)
	}
	if filter.Kind != "" {
		where, args = append(where, "kind=?"), append(args, string(filter.Kind))
	}
	if len(filter.States) == 0 {
		where, args = append(where, "state<>?"), append(args, StatePurged)
	} else {
		marks := make([]string, len(filter.States))
		for i, state := range filter.States {
			marks[i] = "?"
			args = append(args, state)
		}
		where = append(where, "state IN ("+strings.Join(marks, ",")+")")
	}
	if !filter.ExpiredBy.IsZero() {
		where, args = append(where, "expires_at<?"), append(args, stamp(filter.ExpiredBy))
	}
	query := `SELECT ` + pointColumns + ` FROM recovery_points`
	if len(where) > 0 {
		query += " WHERE " + strings.Join(where, " AND ")
	}
	query += " ORDER BY created_at DESC, id DESC"
	if filter.Limit > 0 {
		query += " LIMIT ?"
		args = append(args, filter.Limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	return scanPoints(rows)
}

func scanPoints(rows *sql.Rows) ([]Point, error) {
	defer rows.Close()
	out := []Point{}
	for rows.Next() {
		var point Point
		var kind, manifest, meta, created, expires, restore string
		var encrypted int
		if err := rows.Scan(&point.ID, &point.HostID, &point.ClusterID, &kind, &point.Object, &point.Label, &point.Source, &point.ActorID, &point.Actor,
			&point.Storage, &point.Location, &point.Size, &encrypted, &manifest, &meta, &point.State, &created, &expires, &restore); err != nil {
			return nil, err
		}
		point.Kind, point.Encrypted = Kind(kind), encrypted == 1
		_ = json.Unmarshal([]byte(manifest), &point.Manifest)
		_ = json.Unmarshal([]byte(meta), &point.Meta)
		point.CreatedAt, point.ExpiresAt = parseStamp(created), parseStamp(expires)
		point.Restore = decodeRestore(restore)
		out = append(out, point)
	}
	return out, rows.Err()
}
