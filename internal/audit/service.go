// Package audit stores a small, secret-free operator activity history.
package audit

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/google/uuid"
)

var ErrInvalidEvent = errors.New("audit event is invalid")

type Event struct {
	ID          string     `json:"id"`
	UserID      string     `json:"userId"`
	Username    string     `json:"username"`
	Role        string     `json:"role"`
	Action      string     `json:"action"`
	HostID      string     `json:"hostId,omitempty"`
	Target      string     `json:"target,omitempty"`
	Outcome     string     `json:"outcome"`
	Message     string     `json:"message,omitempty"`
	ProviderID  string     `json:"providerId,omitempty"`
	Model       string     `json:"model,omitempty"`
	StartedAt   *time.Time `json:"startedAt,omitempty"`
	CompletedAt *time.Time `json:"completedAt,omitempty"`
	CreatedAt   time.Time  `json:"createdAt"`
}

type Filter struct {
	UserID, HostID, Action, Outcome string
	Limit, Offset                   int
}

type Store interface {
	Record(context.Context, Event) error
	List(context.Context, Filter) ([]Event, error)
}

// Recorder is the narrow audit dependency used at transport boundaries.
type Recorder interface {
	Record(context.Context, Event) error
}

// RecordBestEffort keeps audit persistence from changing the outcome of a
// successful user operation. The Event validation still lives in Service.
func RecordBestEffort(ctx context.Context, recorder Recorder, event Event) {
	if recorder != nil {
		_ = recorder.Record(ctx, event)
	}
}

type Service struct{ store Store }

func NewService(store Store) *Service { return &Service{store: store} }

func (s *Service) Record(ctx context.Context, event Event) error {
	if s == nil || s.store == nil {
		return errors.New("audit service is not configured")
	}
	if event.ID == "" {
		event.ID = uuid.NewString()
	}
	if event.UserID == "" || strings.TrimSpace(event.Action) == "" || (event.Outcome != "success" && event.Outcome != "failed") || containsSecret(event.Target) || containsSecret(event.Message) {
		return ErrInvalidEvent
	}
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now().UTC()
	}
	return s.store.Record(ctx, event)
}

func (s *Service) List(ctx context.Context, filter Filter) ([]Event, error) {
	if s == nil || s.store == nil {
		return nil, errors.New("audit service is not configured")
	}
	if filter.Limit <= 0 || filter.Limit > 501 {
		filter.Limit = 100
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	return s.store.List(ctx, filter)
}

func containsSecret(value string) bool {
	lower := strings.ToLower(value)
	for _, forbidden := range []string{"password", "token", "credential", "private key", "private_key", "secret", "authorization"} {
		if strings.Contains(lower, forbidden) {
			return true
		}
	}
	return false
}

type sqliteStore struct{ database *sql.DB }

func NewSQLiteStore(database *sql.DB) Store { return &sqliteStore{database: database} }

func (s *sqliteStore) Record(ctx context.Context, event Event) error {
	_, err := s.database.ExecContext(ctx, `INSERT INTO audit_events (id,user_id,username,role,action,host_id,target,outcome,message,provider_id,model,started_at,completed_at,created_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, event.ID, event.UserID, event.Username, event.Role, event.Action, nullIfEmpty(event.HostID), event.Target, event.Outcome, event.Message, nullIfEmpty(event.ProviderID), nullIfEmpty(event.Model), nullableTime(event.StartedAt), nullableTime(event.CompletedAt), event.CreatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

func (s *sqliteStore) List(ctx context.Context, filter Filter) ([]Event, error) {
	query := `SELECT id,user_id,username,role,action,host_id,target,outcome,message,provider_id,model,started_at,completed_at,created_at FROM audit_events WHERE 1=1`
	args := []any{}
	if filter.UserID != "" {
		query += " AND user_id=?"
		args = append(args, filter.UserID)
	}
	if filter.HostID != "" {
		query += " AND host_id=?"
		args = append(args, filter.HostID)
	}
	if filter.Action != "" {
		query += " AND action=?"
		args = append(args, filter.Action)
	}
	if filter.Outcome != "" {
		query += " AND outcome=?"
		args = append(args, filter.Outcome)
	}
	query += " ORDER BY created_at DESC LIMIT ? OFFSET ?"
	args = append(args, filter.Limit, filter.Offset)
	rows, err := s.database.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Event{}
	for rows.Next() {
		var event Event
		var hostID, providerID, model, startedAt, completedAt sql.NullString
		var created string
		if err := rows.Scan(&event.ID, &event.UserID, &event.Username, &event.Role, &event.Action, &hostID, &event.Target, &event.Outcome, &event.Message, &providerID, &model, &startedAt, &completedAt, &created); err != nil {
			return nil, err
		}
		event.HostID = hostID.String
		event.ProviderID = providerID.String
		event.Model = model.String
		if startedAt.Valid {
			parsed, parseErr := time.Parse(time.RFC3339Nano, startedAt.String)
			if parseErr != nil {
				return nil, parseErr
			}
			event.StartedAt = &parsed
		}
		if completedAt.Valid {
			parsed, parseErr := time.Parse(time.RFC3339Nano, completedAt.String)
			if parseErr != nil {
				return nil, parseErr
			}
			event.CompletedAt = &parsed
		}
		event.CreatedAt, err = time.Parse(time.RFC3339Nano, created)
		if err != nil {
			return nil, err
		}
		result = append(result, event)
	}
	return result, rows.Err()
}

func nullIfEmpty(value string) any {
	if value == "" {
		return nil
	}
	return value
}

func nullableTime(value *time.Time) any {
	if value == nil || value.IsZero() {
		return nil
	}
	return value.UTC().Format(time.RFC3339Nano)
}
