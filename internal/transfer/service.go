package transfer

import (
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/google/uuid"
	"log"
	"sync"
	"time"
)

var ErrNotFound = errors.New("transfer task not found")
var ErrInvalidTransition = errors.New("invalid transfer state transition")

type Authorizer interface {
	AuthorizeTransfer(context.Context, string, string, string) error
}

type AuthorizerFunc func(context.Context, string, string, string) error

func (f AuthorizerFunc) AuthorizeTransfer(ctx context.Context, user, source, destination string) error {
	return f(ctx, user, source, destination)
}

func (s *Service) Authorize(ctx context.Context, task Task) error {
	if s.auth == nil {
		return nil
	}
	return s.auth.AuthorizeTransfer(ctx, task.UserID, task.SourceHostID, task.DestinationHostID)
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
type lifecycleStore interface {
	ListAll(context.Context) ([]Task, error)
}
type Service struct {
	mu    sync.Mutex
	tasks map[string]Task
	now   func() time.Time
	auth  Authorizer
	store Store
	// TaskCenter is the authoritative durable lifecycle. transfer_tasks stores
	// resumable offsets/checksums only and cannot independently claim success.
	TaskCenter *taskcenter.Service
}

func New(auth Authorizer) *Service {
	return &Service{tasks: map[string]Task{}, now: time.Now, auth: auth}
}
func NewWithStore(auth Authorizer, store Store) *Service { s := New(auth); s.store = store; return s }
func (s *Service) Create(ctx context.Context, t Task) (Task, error) {
	if err := s.Authorize(ctx, t); err != nil {
		return Task{}, err
	}
	if t.ID == "" {
		t.ID = uuid.NewString()
	}
	t.Status = Queued
	t.CreatedAt = s.now().UTC()
	t.UpdatedAt = t.CreatedAt
	if err := s.createLifecycle(ctx, t); err != nil {
		return Task{}, err
	}
	if s.store != nil {
		created, err := s.store.Create(ctx, t)
		if err != nil {
			s.failLifecycle(context.Background(), t, "传输任务记录创建失败")
		}
		return created, err
	}
	s.mu.Lock()
	s.tasks[t.ID] = t
	s.mu.Unlock()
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

// ReconcileLifecycle imports existing transfer checkpoints into Task Center
// during an upgrade.  It never changes transfer offsets or resumes work.
func (s *Service) ReconcileLifecycle(ctx context.Context) error {
	if s == nil || s.TaskCenter == nil {
		return nil
	}
	items := []Task{}
	if store, ok := s.store.(lifecycleStore); ok {
		loaded, err := store.ListAll(ctx)
		if err != nil {
			return err
		}
		items = loaded
	} else {
		s.mu.Lock()
		for _, item := range s.tasks {
			items = append(items, item)
		}
		s.mu.Unlock()
	}
	for _, item := range items {
		if err := s.createLifecycle(ctx, item); err != nil {
			return err
		}
		progress := 0
		if item.Size > 0 {
			progress = int(item.Transferred * 100 / item.Size)
		}
		if _, err := s.TaskCenter.SyncMirror(ctx, taskcenter.Task{ID: item.ID, UserID: item.UserID, Source: taskcenter.SourceTransfer, SourceID: item.ID, HostID: item.SourceHostID, Name: "文件传输 " + item.SourcePath, Status: transferLifecycleStatus(item.Status), Progress: progress, Message: "transfer status: " + string(item.Status)}); err != nil {
			return err
		}
	}
	return nil
}
func (s *Service) Update(id string, n Status, bytes int64, checksum string) (Task, error) {
	return s.update(id, n, bytes, checksum, nil)
}

// Stop moves a transfer to status and records why it stopped.
func (s *Service) Stop(id string, n Status, reason string) (Task, error) {
	return s.update(id, n, -1, "", &reason)
}

func (s *Service) update(id string, n Status, bytes int64, checksum string, reason *string) (Task, error) {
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
	switch {
	case reason != nil:
		t.Error = *reason
	case n == Running || n == Success:
		t.Error = ""
	}
	t.UpdatedAt = s.now().UTC()
	if s.store != nil {
		if err := s.store.Update(context.Background(), t); err != nil {
			return Task{}, err
		}
	} else {
		s.tasks[id] = t
	}
	// The transfer record is the source of truth. The task-center entry is a
	// mirror whose state machine treats "interrupted" as final, while a
	// transfer resumes from it; a mirror that cannot follow must not block
	// the transfer itself (it made every resume after a panel restart fail).
	if err := s.syncLifecycle(context.Background(), t); err != nil {
		log.Printf("transfer %s: task center not updated to %s: %v", t.ID, t.Status, err)
	}
	return t, nil
}

func transferLifecycleStatus(status Status) taskcenter.Status {
	switch status {
	case Running:
		return taskcenter.Running
	case Paused:
		return taskcenter.Paused
	case Success:
		return taskcenter.Success
	case Failed:
		return taskcenter.Failed
	case Cancelled:
		return taskcenter.Cancelled
	case Interrupted:
		// The task center treats "interrupted" as final, but a transfer
		// continues from it; mirror it as paused so a resume can follow.
		return taskcenter.Paused
	default:
		return taskcenter.Queued
	}
}

func (s *Service) createLifecycle(ctx context.Context, task Task) error {
	if s == nil || s.TaskCenter == nil {
		return nil
	}
	_, err := s.TaskCenter.Create(ctx, taskcenter.Task{ID: task.ID, UserID: task.UserID, Source: taskcenter.SourceTransfer, SourceID: task.ID, HostID: task.SourceHostID, Name: "文件传输 " + task.SourcePath})
	return err
}

func (s *Service) syncLifecycle(ctx context.Context, task Task) error {
	if s == nil || s.TaskCenter == nil {
		return nil
	}
	progress := 0
	if task.Size > 0 {
		progress = int(task.Transferred * 100 / task.Size)
	}
	status := transferLifecycleStatus(task.Status)
	_, err := s.TaskCenter.UpdateFields(ctx, task.UserID, "admin", task.ID, status, progress, "transfer status: "+string(task.Status), task.Error)
	if errors.Is(err, taskcenter.ErrInvalidTransition) && status == taskcenter.Cancelled {
		// The task center goes running → cancelling → cancelled; a direct
		// jump was refused and left the task "running" for good (B4-11).
		if _, err = s.TaskCenter.UpdateFields(ctx, task.UserID, "admin", task.ID, taskcenter.Cancelling, progress, "transfer status: cancelling", ""); err == nil {
			_, err = s.TaskCenter.UpdateFields(ctx, task.UserID, "admin", task.ID, status, progress, "transfer status: "+string(task.Status), task.Error)
		}
	}
	return err
}

func (s *Service) failLifecycle(ctx context.Context, task Task, message string) {
	if s == nil || s.TaskCenter == nil || task.ID == "" {
		return
	}
	progress := 0
	if task.Size > 0 {
		progress = int(task.Transferred * 100 / task.Size)
	}
	_, _ = s.TaskCenter.UpdateFields(ctx, task.UserID, "admin", task.ID, taskcenter.Failed, progress, message, message)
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

func (s *Service) Start(id string) (Task, error) {
	task, err := s.Get(context.Background(), id)
	if err != nil {
		return Task{}, err
	}
	if err := s.Authorize(context.Background(), task); err != nil {
		return Task{}, err
	}
	return s.Update(id, Running, -1, "")
}
func (s *Service) Progress(id string, bytes int64) (Task, error) {
	return s.Update(id, Running, bytes, "")
}
func (s *Service) Pause(id string) (Task, error)  { return s.Update(id, Paused, -1, "") }
func (s *Service) Resume(id string) (Task, error) { return s.Start(id) }
func (s *Service) Cancel(id string) (Task, error) { return s.Update(id, Cancelled, -1, "") }
func (s *Service) Fail(id string) (Task, error)   { return s.Update(id, Failed, -1, "") }

// FinalizeCopied completes a task with the byte count and checksum the
// destination reported, which matters when the size was not known up front.
func (s *Service) FinalizeCopied(id string, copied int64, checksum string) (Task, error) {
	t, err := s.Get(context.Background(), id)
	if err != nil {
		return Task{}, err
	}
	if t.Size > 0 && copied != t.Size {
		return Task{}, errors.New("transfer is incomplete")
	}
	return s.Update(id, Success, copied, checksum)
}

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
