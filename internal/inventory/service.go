// Package inventory stores the extensible key/value inventory reported by an
// Agent. The panel never executes discovery commands for an Agent host.
package inventory

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
)

var ErrInvalid = errors.New("inventory item is invalid")

const MaxItems = 2000

type Item struct {
	ID        string    `json:"id,omitempty"`
	HostID    string    `json:"hostId"`
	Category  string    `json:"category"`
	Key       string    `json:"key"`
	Value     string    `json:"value"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Store interface {
	Replace(context.Context, string, []Item) error
	List(context.Context, string) ([]Item, error)
}

type Service struct {
	store   Store
	now     func() time.Time
	changes ChangeLog
	// attribute decides who made new changes (design C).
	attribute Attributor
}

func NewService(store Store) *Service { return &Service{store: store, now: time.Now} }

func (s *Service) Replace(ctx context.Context, hostID string, items []Item) error {
	if s == nil || s.store == nil || strings.TrimSpace(hostID) == "" {
		return ErrInvalid
	}
	now := time.Now
	if s.now != nil {
		now = s.now
	}
	stamp := now().UTC()
	validated := make([]Item, 0, len(items))
	if len(items) > MaxItems {
		return ErrInvalid
	}
	// A repeated category/key keeps the last value: hosts legitimately list
	// one mount point twice (stacked mounts) or one route more than once, and
	// rejecting the whole report would leave the host with no inventory.
	seen := map[string]int{}
	for _, item := range items {
		item.HostID = hostID
		item.Category = strings.TrimSpace(item.Category)
		item.Key = strings.TrimSpace(item.Key)
		if item.Category == "" || item.Key == "" || len(item.Category) > 64 || len(item.Key) > 256 || len(item.Value) > 1<<20 {
			return ErrInvalid
		}
		// PostgreSQL text cannot hold NUL bytes.
		item.Value = strings.ReplaceAll(item.Value, "\x00", "")
		item.ID = uuid.NewString()
		item.UpdatedAt = stamp
		identity := item.Category + "\x00" + item.Key
		if index, ok := seen[identity]; ok {
			validated[index] = item
			continue
		}
		seen[identity] = len(validated)
		validated = append(validated, item)
	}
	var previous []Item
	if s.changes != nil {
		previous, _ = s.store.List(ctx, hostID)
	}
	if err := s.store.Replace(ctx, hostID, validated); err != nil {
		return err
	}
	// The first report is the baseline, not a change. History is best effort:
	// failing to keep it must not lose the inventory itself.
	if s.changes != nil && len(previous) > 0 {
		if changes := Diff(previous, validated); len(changes) > 0 {
			if s.attribute != nil {
				changes = s.attribute(ctx, hostID, changes, validated, stamp)
			}
			if err := s.changes.Record(ctx, hostID, changes, stamp); err != nil {
				log.Printf("inventory: record asset changes for %s: %v", hostID, err)
			}
		}
	}
	return nil
}

func (s *Service) List(ctx context.Context, hostID string) ([]Item, error) {
	if s == nil || s.store == nil || strings.TrimSpace(hostID) == "" {
		return nil, ErrInvalid
	}
	return s.store.List(ctx, hostID)
}

type SQLiteStore struct{ Database *sql.DB }

func NewSQLiteStore(database *sql.DB) Store { return &SQLiteStore{Database: database} }

func (s *SQLiteStore) Replace(ctx context.Context, hostID string, items []Item) error {
	tx, err := s.Database.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM host_inventory WHERE host_id=?", hostID); err != nil {
		return err
	}
	for _, item := range items {
		if _, err = tx.ExecContext(ctx, `INSERT INTO host_inventory (id,host_id,category,key,value,updated_at) VALUES (?,?,?,?,?,?)`, item.ID, hostID, item.Category, item.Key, item.Value, item.UpdatedAt.UTC().Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *SQLiteStore) List(ctx context.Context, hostID string) ([]Item, error) {
	rows, err := s.Database.QueryContext(ctx, `SELECT id,host_id,category,key,value,updated_at FROM host_inventory WHERE host_id=? ORDER BY category,key`, hostID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Item{}
	for rows.Next() {
		var item Item
		var stamp string
		if err = rows.Scan(&item.ID, &item.HostID, &item.Category, &item.Key, &item.Value, &stamp); err != nil {
			return nil, err
		}
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, stamp)
		items = append(items, item)
	}
	return items, rows.Err()
}

type MemoryStore struct{ rows map[string][]Item }

func NewMemoryStore() *MemoryStore { return &MemoryStore{rows: map[string][]Item{}} }

func (s *MemoryStore) Replace(_ context.Context, hostID string, items []Item) error {
	copyItems := append([]Item(nil), items...)
	s.rows[hostID] = copyItems
	return nil
}

func (s *MemoryStore) List(_ context.Context, hostID string) ([]Item, error) {
	return append([]Item(nil), s.rows[hostID]...), nil
}
