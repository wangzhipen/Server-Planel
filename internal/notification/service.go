// Package notification stores durable, user-scoped notification read state.
// Notification records themselves are derived from domain resources; this
// package only owns the acknowledgement state so a refresh or restart cannot
// make a user's notifications unread again.
package notification

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"time"
)

var (
	ErrUnavailable = errors.New("notification store unavailable")
	ErrInvalid     = errors.New("notification input is invalid")
)

const (
	maxNotificationID = 256
	maxBatchSize      = 1000
)

type ReadState struct {
	NotificationID string    `json:"notificationId"`
	ReadAt         time.Time `json:"readAt"`
}

type Store interface {
	List(context.Context, string) ([]ReadState, error)
	MarkRead(context.Context, string, string, time.Time) error
	MarkUnread(context.Context, string, string) error
	MarkAllRead(context.Context, string, []string, time.Time) error
}

type Service struct{ Store Store }

func NewService(store Store) *Service { return &Service{Store: store} }

func (s *Service) List(ctx context.Context, userID string) ([]ReadState, error) {
	userID = strings.TrimSpace(userID)
	if err := validateUser(userID); err != nil {
		return nil, err
	}
	if s == nil || s.Store == nil {
		return nil, ErrUnavailable
	}
	return s.Store.List(ctx, userID)
}

func (s *Service) MarkRead(ctx context.Context, userID, id string, now time.Time) error {
	userID, id = strings.TrimSpace(userID), strings.TrimSpace(id)
	if err := validateUser(userID); err != nil {
		return err
	}
	if err := validateID(id); err != nil {
		return err
	}
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return s.Store.MarkRead(ctx, userID, id, now.UTC())
}

func (s *Service) MarkUnread(ctx context.Context, userID, id string) error {
	userID, id = strings.TrimSpace(userID), strings.TrimSpace(id)
	if err := validateUser(userID); err != nil {
		return err
	}
	if err := validateID(id); err != nil {
		return err
	}
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	return s.Store.MarkUnread(ctx, userID, id)
}

func (s *Service) MarkAllRead(ctx context.Context, userID string, ids []string, now time.Time) error {
	userID = strings.TrimSpace(userID)
	if err := validateUser(userID); err != nil {
		return err
	}
	if len(ids) > maxBatchSize {
		return ErrInvalid
	}
	normalized := make([]string, 0, len(ids))
	seen := make(map[string]struct{}, len(ids))
	for _, rawID := range ids {
		id := strings.TrimSpace(rawID)
		if err := validateID(id); err != nil {
			return err
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		normalized = append(normalized, id)
	}
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	return s.Store.MarkAllRead(ctx, userID, normalized, now.UTC())
}

func validateUser(value string) error {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > maxNotificationID {
		return ErrInvalid
	}
	return nil
}

func validateID(value string) error {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > maxNotificationID || strings.ContainsRune(value, 0) {
		return ErrInvalid
	}
	return nil
}

// SQLiteStore is intentionally idempotent: marking a missing/expired source
// notification is still safe and simply records the acknowledgement.
type SQLiteStore struct{ DB *sql.DB }

func NewSQLiteStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{DB: db} }

func (s *SQLiteStore) List(ctx context.Context, userID string) ([]ReadState, error) {
	if s == nil || s.DB == nil {
		return nil, ErrUnavailable
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT notification_id, read_at FROM notification_read_state WHERE user_id=? ORDER BY read_at DESC, notification_id ASC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []ReadState{}
	for rows.Next() {
		var item ReadState
		var raw string
		if err := rows.Scan(&item.NotificationID, &raw); err != nil {
			return nil, err
		}
		item.ReadAt, err = time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return nil, err
		}
		result = append(result, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return result, nil
}

func (s *SQLiteStore) MarkRead(ctx context.Context, userID, id string, now time.Time) error {
	if s == nil || s.DB == nil {
		return ErrUnavailable
	}
	_, err := s.DB.ExecContext(ctx, `INSERT INTO notification_read_state(user_id, notification_id, read_at) VALUES (?,?,?) ON CONFLICT(user_id, notification_id) DO UPDATE SET read_at=excluded.read_at`, userID, id, now.Format(time.RFC3339Nano))
	return err
}

func (s *SQLiteStore) MarkUnread(ctx context.Context, userID, id string) error {
	if s == nil || s.DB == nil {
		return ErrUnavailable
	}
	_, err := s.DB.ExecContext(ctx, `DELETE FROM notification_read_state WHERE user_id=? AND notification_id=?`, userID, id)
	return err
}

func (s *SQLiteStore) MarkAllRead(ctx context.Context, userID string, ids []string, now time.Time) error {
	if s == nil || s.DB == nil {
		return ErrUnavailable
	}
	if len(ids) == 0 {
		return nil
	}
	tx, err := s.DB.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, id := range ids {
		if _, err := tx.ExecContext(ctx, `INSERT INTO notification_read_state(user_id, notification_id, read_at) VALUES (?,?,?) ON CONFLICT(user_id, notification_id) DO UPDATE SET read_at=excluded.read_at`, userID, id, now.Format(time.RFC3339Nano)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func SortedIDs(states []ReadState) []string {
	ids := make([]string, 0, len(states))
	for _, state := range states {
		ids = append(ids, state.NotificationID)
	}
	sort.Strings(ids)
	return ids
}
