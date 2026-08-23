package logcenter

import (
	"context"
	"encoding/csv"
	"errors"
	"io"
	"strings"
	"time"

	"github.com/google/uuid"
)

var (
	ErrUnavailable = errors.New("log center is unavailable")
	ErrInvalid     = errors.New("log entry is invalid")
	ErrSecret      = errors.New("secret content is not allowed in logs")
)

type Store interface {
	Record(context.Context, Entry) error
	List(context.Context, Filter) ([]Entry, int, error)
}

type Service struct {
	Store Store
	Now   func() time.Time
}

type Purger interface {
	PurgeBefore(context.Context, time.Time) (int, error)
}

func (s *Service) PurgeBefore(ctx context.Context, before time.Time) (int, error) {
	if s == nil || s.Store == nil {
		return 0, ErrUnavailable
	}
	purger, ok := s.Store.(Purger)
	if !ok {
		return 0, ErrUnavailable
	}
	return purger.PurgeBefore(ctx, before)
}

func NewService(store Store) *Service { return &Service{Store: store, Now: time.Now} }

func (s *Service) Record(ctx context.Context, entry Entry) error {
	if s == nil || s.Store == nil {
		return ErrUnavailable
	}
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	entry.Source = strings.TrimSpace(strings.ToLower(entry.Source))
	entry.Level = strings.TrimSpace(strings.ToLower(entry.Level))
	if entry.Source == "" || entry.Message == "" || (entry.Level != "info" && entry.Level != "warn" && entry.Level != "error") {
		return ErrInvalid
	}
	if containsSecret(entry.Message) || containsSecret(entry.TaskID) {
		return ErrSecret
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = s.Now().UTC()
	}
	if len(entry.Message) > 16<<10 {
		entry.Message = entry.Message[:16<<10]
	}
	return s.Store.Record(ctx, entry)
}

func (s *Service) List(ctx context.Context, filter Filter) ([]Entry, int, error) {
	if s == nil || s.Store == nil {
		return nil, 0, ErrUnavailable
	}
	if filter.Limit <= 0 || filter.Limit > 500 {
		filter.Limit = 100
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	return s.Store.List(ctx, filter)
}

func (s *Service) ExportCSV(ctx context.Context, filter Filter, writer io.Writer) error {
	filter.Limit = 500
	items, _, err := s.List(ctx, filter)
	if err != nil {
		return err
	}
	output := csv.NewWriter(writer)
	if err := output.Write([]string{"time", "source", "level", "userId", "hostId", "taskId", "message"}); err != nil {
		return err
	}
	for _, item := range items {
		if err := output.Write([]string{item.CreatedAt.UTC().Format(time.RFC3339Nano), item.Source, item.Level, item.UserID, item.HostID, item.TaskID, item.Message}); err != nil {
			return err
		}
	}
	output.Flush()
	return output.Error()
}

func containsSecret(value string) bool {
	lower := strings.ToLower(value)
	for _, key := range []string{"password", "token", "credential", "private key", "private_key", "secret", "authorization", "api key", "api_key", "api-key", "apikey"} {
		if strings.Contains(lower, key) {
			return true
		}
	}
	return false
}
