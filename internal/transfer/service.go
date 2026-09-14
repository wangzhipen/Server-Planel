package transfer

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"sync"
	"time"
)

var ErrNotFound = errors.New("transfer task not found")
var ErrInvalidTransition = errors.New("invalid transfer state transition")

type Authorizer interface {
	AuthorizeTransfer(context.Context, string, string, string) error
}
type Store interface {
	Create(context.Context, Task) (Task, error)
	Get(context.Context, string) (Task, error)
	Update(context.Context, Task) error
	List(context.Context, string, Status) ([]Task, error)
}
type recoveryStore interface {
	RecoverRunning(context.Context, time.Time) error
}
type Service struct {
	mu    sync.Mutex
	tasks map[string]Task
	now   func() time.Time
	auth  Authorizer
	store Store
	// OnCreate and OnUpdate mirror durable transfer lifecycle events into the
	// unified Task Center without changing the transfer API contract.
	OnCreate func(context.Context, Task)
	OnUpdate func(context.Context, Task)
}

func New(auth Authorizer) *Service {
	return &Service{tasks: map[string]Task{}, now: time.Now, auth: auth}
}
func NewWithStore(auth Authorizer, store Store) *Service { s := New(auth); s.store = store; return s }
func (s *Service) Create(ctx context.Context, t Task) (Task, error) {
	if s.auth != nil {
		if err := s.auth.AuthorizeTransfer(ctx, t.UserID, t.SourceHostID, t.DestinationHostID); err != nil {
			return Task{}, err
		}
	}
	if t.ID == "" {
		t.ID = uuid.NewString()
	}
	t.Status = Queued
	t.CreatedAt = s.now().UTC()
	t.UpdatedAt = t.CreatedAt
	if s.store != nil {
		created, err := s.store.Create(ctx, t)
		if err == nil && s.OnCreate != nil {
			s.OnCreate(ctx, created)
		}
		return created, err
	}
	s.mu.Lock()
	s.tasks[t.ID] = t
	s.mu.Unlock()
	if s.OnCreate != nil {
		s.OnCreate(ctx, t)
	}
	return t, nil
}
func (s *Service) Get(ctx context.Context, id string) (Task, error) {
	if s.store != nil {
		return s.store.Get(ctx, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t, ok := s.tasks[id]
	if !ok {
		return Task{}, ErrNotFound
	}
	return t, nil
}
func (s *Service) List(ctx context.Context, userID string, status Status) ([]Task, error) {
	if s.store != nil {
		return s.store.List(ctx, userID, status)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	items := make([]Task, 0)
	for _, t := range s.tasks {
		if t.UserID == userID && (status == "" || t.Status == status) {
			items = append(items, t)
		}
	}
	return items, nil
}

// RecoverInterrupted prevents a Panel restart from leaving orphaned relays in
// running forever. Their last acknowledged offset remains resumable.
func (s *Service) RecoverInterrupted(ctx context.Context) error {
	now := s.now().UTC()
	if store, ok := s.store.(recoveryStore); ok {
		return store.RecoverRunning(ctx, now)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, task := range s.tasks {
		if task.Status == Running {
			task.Status = Interrupted
			task.UpdatedAt = now
			s.tasks[id] = task
		}
	}
	return nil
}
func (s *Service) Update(id string, n Status, bytes int64, checksum string) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var t Task
	var ok bool
	if s.store != nil {
		var err error
		t, err = s.store.Get(context.Background(), id)
		if err != nil {
			return Task{}, err
		}
		ok = true
	} else {
		t, ok = s.tasks[id]
	}
	if !ok {
		return Task{}, ErrNotFound
	}
	if t.Terminal() {
		return t, nil
	}
	if !validTransition(t.Status, n) {
		return Task{}, ErrInvalidTransition
	}
	t.Status = n
	if bytes >= 0 {
		t.Transferred = bytes
	}
	if checksum != "" {
		t.Checksum = checksum
	}
	t.UpdatedAt = s.now().UTC()
	if s.store != nil {
		if err := s.store.Update(context.Background(), t); err != nil {
			return Task{}, err
		}
	} else {
		s.tasks[id] = t
	}
	if s.OnUpdate != nil {
		s.OnUpdate(context.Background(), t)
	}
	return t, nil
}

func validTransition(from, to Status) bool {
	if from == to {
		return true
	}
	switch from {
	case Queued:
		return to == Running || to == Success || to == Cancelled || to == Failed
	case Running:
		return to == Paused || to == Interrupted || to == Success || to == Failed || to == Cancelled
	case Paused, Interrupted:
		return to == Running || to == Cancelled || to == Failed
	default:
		return false
	}
}

func (s *Service) Start(id string) (Task, error) { return s.Update(id, Running, -1, "") }
func (s *Service) Progress(id string, bytes int64) (Task, error) {
	return s.Update(id, Running, bytes, "")
}
func (s *Service) Pause(id string) (Task, error)  { return s.Update(id, Paused, -1, "") }
func (s *Service) Resume(id string) (Task, error) { return s.Update(id, Running, -1, "") }
func (s *Service) Cancel(id string) (Task, error) { return s.Update(id, Cancelled, -1, "") }
func (s *Service) Fail(id string) (Task, error)   { return s.Update(id, Failed, -1, "") }
func (s *Service) Finalize(id, checksum string) (Task, error) {
	t, err := s.Get(context.Background(), id)
	if err != nil {
		return Task{}, err
	}
	if t.Size > 0 && t.Transferred != t.Size {
		return Task{}, errors.New("transfer is incomplete")
	}
	return s.Update(id, Success, t.Transferred, checksum)
}
