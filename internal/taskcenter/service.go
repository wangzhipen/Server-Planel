package taskcenter

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var (
	ErrNotFound          = errors.New("task does not exist")
	ErrDenied            = errors.New("task access denied")
	ErrInvalidTransition = errors.New("task state does not allow this operation")
	ErrInvalidTask       = errors.New("task is invalid")
	ErrNotCancellable    = errors.New("task cannot be cancelled while its source operation is running")
)

type Store interface {
	Create(context.Context, Task) (Task, error)
	Get(context.Context, string) (Task, error)
	List(context.Context, Filter) ([]Task, int, error)
	Transition(context.Context, string, Status, string, time.Time) (Task, error)
	AddLog(context.Context, string, string, string, time.Time) error
	Logs(context.Context, string, int, int) ([]Log, error)
}
type fieldUpdater interface {
	UpdateFields(context.Context, string, Status, int, string, string, time.Time) (Task, error)
}
type retryUpdater interface {
	UpdateRetry(context.Context, string, string, int) (Task, error)
}

type Service struct {
	Store             Store
	Now               func() time.Time
	AccessibleHostIDs func(context.Context, string, string) ([]string, error)
	// Source adapters let the shared lifecycle delegate cancel/retry to the
	// underlying Transfer or Software executor without importing those
	// packages. A non-empty returned Task is the mirrored source record.
	CancelSource func(context.Context, Task) (Task, error)
	RetrySource  func(context.Context, Task) (Task, error)
	mu           sync.Mutex
}

func NewService(store Store) *Service { return &Service{Store: store, Now: time.Now} }

func (s *Service) now() time.Time {
	if s != nil && s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}

func (s *Service) Create(ctx context.Context, task Task) (Task, error) {
	if s == nil || s.Store == nil {
		return Task{}, errors.New("task center is unavailable")
	}
	if task.UserID == "" || task.Source == "" || task.Name == "" {
		return Task{}, ErrInvalidTask
	}
	if !validSource(task.Source) {
		return Task{}, ErrInvalidTask
	}
	if task.ID == "" {
		task.ID = uuid.NewString()
	}
	if task.Status == "" {
		task.Status = Queued
	}
	if task.Status != Queued {
		return Task{}, ErrInvalidTask
	}
	task.Message = redact(task.Message)
	task.ErrorMessage = redact(task.ErrorMessage)
	task.CreatedAt, task.UpdatedAt = s.now(), s.now()
	if task.Attempt < 1 {
		task.Attempt = 1
	}
	return s.Store.Create(ctx, task)
}

func validSource(source Source) bool {
	return source == SourceTransfer || source == SourceSoftware || source == SourceOperations || source == SourceDocker || source == SourceBatch || source == SourceAutomation || source == SourceDatabase || source == SourceBackup
}

func (s *Service) Get(ctx context.Context, userID, role, id string) (Task, error) {
	task, err := s.Store.Get(ctx, id)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			return Task{}, ErrNotFound
		}
		return Task{}, err
	}
	if role != "admin" && task.UserID != userID {
		return Task{}, ErrDenied
	}
	return task, nil
}

func (s *Service) List(ctx context.Context, userID, role string, filter Filter) ([]Task, int, error) {
	if role != "admin" {
		filter.UserID = userID
		if filter.HostID == "" && s.AccessibleHostIDs != nil {
			hostIDs, err := s.AccessibleHostIDs(ctx, userID, role)
			if err != nil {
				return nil, 0, err
			}
			filter.HostIDs = hostIDs
		}
	}
	return s.Store.List(ctx, filter)
}

func (s *Service) Transition(ctx context.Context, userID, role, id string, status Status, message string) (Task, error) {
	task, err := s.Get(ctx, userID, role, id)
	if err != nil {
		return Task{}, err
	}
	if !validStatus(status) || !validTransition(task.Status, status) {
		return Task{}, ErrInvalidTransition
	}
	if status == Running && task.StartedAt.IsZero() {
		task.StartedAt = s.now()
	}
	if status == Success || status == Failed || status == Cancelled {
		task.FinishedAt = s.now()
	}
	updated, err := s.Store.Transition(ctx, id, status, redact(message), s.now())
	if err != nil {
		return Task{}, err
	}
	updated.StartedAt, updated.FinishedAt = task.StartedAt, task.FinishedAt
	return updated, nil
}

// UpdateFields mirrors source-specific progress and failure details while
// retaining the same permission and transition checks as Transition.
func (s *Service) UpdateFields(ctx context.Context, userID, role, id string, status Status, progress int, message, errorMessage string) (Task, error) {
	task, err := s.Get(ctx, userID, role, id)
	if err != nil {
		return Task{}, err
	}
	if !validStatus(status) || !validTransition(task.Status, status) {
		return Task{}, ErrInvalidTransition
	}
	if updater, ok := s.Store.(fieldUpdater); ok {
		if progress < 0 {
			progress = task.Progress
		}
		return updater.UpdateFields(ctx, id, status, progress, redact(message), redact(errorMessage), s.now())
	}
	return s.Transition(ctx, userID, role, id, status, message)
}

func (s *Service) Cancel(ctx context.Context, userID, role, id string) (Task, error) {
	if s != nil && s.CancelSource != nil {
		current, err := s.Get(ctx, userID, role, id)
		if err != nil {
			return Task{}, err
		}
		if updated, err := s.CancelSource(ctx, current); err != nil {
			return Task{}, err
		} else if updated.ID != "" {
			return updated, nil
		}
	}
	return s.Transition(ctx, userID, role, id, Cancelled, "任务已取消")
}

func (s *Service) Retry(ctx context.Context, userID, role, id string) (Task, error) {
	previous, err := s.Get(ctx, userID, role, id)
	if err != nil {
		return Task{}, err
	}
	if previous.Status != Failed && previous.Status != Cancelled {
		return Task{}, ErrInvalidTransition
	}
	if s != nil && s.RetrySource != nil {
		if retried, err := s.RetrySource(ctx, previous); err != nil {
			return Task{}, err
		} else if retried.ID != "" {
			retried.RetryOf = previous.ID
			retried.Attempt = previous.Attempt + 1
			if updater, ok := s.Store.(retryUpdater); ok {
				return updater.UpdateRetry(ctx, retried.ID, retried.RetryOf, retried.Attempt)
			}
			return retried, nil
		}
	}
	return s.Create(ctx, Task{UserID: previous.UserID, Source: previous.Source, SourceID: previous.SourceID, HostID: previous.HostID, Name: previous.Name, RetryOf: previous.ID, Attempt: previous.Attempt + 1})
}

func (s *Service) AddLog(ctx context.Context, userID, role, id, stream, message string) error {
	if _, err := s.Get(ctx, userID, role, id); err != nil {
		return err
	}
	return s.Store.AddLog(ctx, id, stream, redact(message), s.now())
}

func (s *Service) Logs(ctx context.Context, userID, role, id string, after, limit int) ([]Log, error) {
	if _, err := s.Get(ctx, userID, role, id); err != nil {
		return nil, err
	}
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	return s.Store.Logs(ctx, id, after, limit)
}

func redact(value string) string {
	value = strings.ReplaceAll(value, "\r", "")
	lower := strings.ToLower(value)
	for _, key := range []string{"password", "token", "credential", "private key", "private_key", "secret", "authorization", "api key", "api_key", "api-key", "apikey"} {
		if strings.Contains(lower, key) {
			return "[REDACTED]"
		}
	}
	if len(value) > 16<<10 {
		return value[:16<<10]
	}
	return value
}
