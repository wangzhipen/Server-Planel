package deployment

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var (
	ErrTaskNotFound = errors.New("deployment task not found")
	ErrInvalidTask  = errors.New("deployment task transition is invalid")
)

type Store interface {
	Create(context.Context, Task) (Task, error)
	Get(context.Context, string) (Task, error)
	List(context.Context, string, string) ([]Task, error)
	Update(context.Context, Task) (Task, error)
	AppendLog(context.Context, string, Log) error
	Logs(context.Context, string) ([]Log, error)
}

type MemoryStore struct {
	mu    sync.RWMutex
	tasks map[string]Task
	logs  map[string][]Log
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{tasks: map[string]Task{}, logs: map[string][]Log{}}
}

func (s *MemoryStore) Create(_ context.Context, task Task) (Task, error) {
	if s == nil {
		return Task{}, errors.New("deployment task store is unavailable")
	}
	if task.ID == "" {
		task.ID = uuid.NewString()
	}
	if task.CreatedAt.IsZero() {
		task.CreatedAt = time.Now().UTC()
	}
	if task.UpdatedAt.IsZero() {
		task.UpdatedAt = task.CreatedAt
	}
	if task.Status == "" {
		task.Status = Pending
	}
	if task.Attempt < 1 {
		task.Attempt = 1
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.tasks[task.ID]; exists {
		return Task{}, errors.New("deployment task already exists")
	}
	s.tasks[task.ID] = task
	s.logs[task.ID] = []Log{{ID: uuid.NewString(), Phase: "queued", Message: "任务已创建，等待用户确认后执行", Level: "info", CreatedAt: task.CreatedAt}}
	return task, nil
}

func (s *MemoryStore) Get(_ context.Context, id string) (Task, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	task, ok := s.tasks[strings.TrimSpace(id)]
	if !ok {
		return Task{}, ErrTaskNotFound
	}
	return task, nil
}

func (s *MemoryStore) List(_ context.Context, userID, hostID string) ([]Task, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]Task, 0, len(s.tasks))
	for _, task := range s.tasks {
		if userID != "" && task.UserID != userID {
			continue
		}
		if hostID != "" && task.HostID != hostID {
			continue
		}
		result = append(result, task)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].CreatedAt.After(result[j].CreatedAt) })
	return result, nil
}

func (s *MemoryStore) Update(_ context.Context, task Task) (Task, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tasks[task.ID]; !ok {
		return Task{}, ErrTaskNotFound
	}
	if task.UpdatedAt.IsZero() {
		task.UpdatedAt = time.Now().UTC()
	}
	s.tasks[task.ID] = task
	return task, nil
}

func (s *MemoryStore) AppendLog(_ context.Context, taskID string, entry Log) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.tasks[taskID]; !ok {
		return ErrTaskNotFound
	}
	if entry.ID == "" {
		entry.ID = uuid.NewString()
	}
	if entry.CreatedAt.IsZero() {
		entry.CreatedAt = time.Now().UTC()
	}
	s.logs[taskID] = append(s.logs[taskID], entry)
	return nil
}

func (s *MemoryStore) Logs(_ context.Context, taskID string) ([]Log, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if _, ok := s.tasks[taskID]; !ok {
		return nil, ErrTaskNotFound
	}
	return append([]Log(nil), s.logs[taskID]...), nil
}
