package taskcenter

import (
	"context"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"
)

type scheduleStore interface {
	UpdateSchedule(context.Context, string, ScheduleUpdate, time.Time) (Task, error)
}

type taskWaiter struct {
	taskID    string
	hostID    string
	source    Source
	priority  int
	createdAt time.Time
	ch        chan struct{}
}

type taskScheduler struct {
	mu             sync.Mutex
	policy         ConcurrencyPolicy
	activeGlobal   int
	activeByHost   map[string]int
	activeBySource map[string]int
	waiters        []*taskWaiter
}

func newTaskScheduler() *taskScheduler {
	return &taskScheduler{
		policy: ConcurrencyPolicy{
			MaxGlobal:    32,
			MaxPerHost:   4,
			MaxPerSource: map[string]int{},
		},
		activeByHost:   map[string]int{},
		activeBySource: map[string]int{},
	}
}

func (ts *taskScheduler) canRunLocked(hostID string, source Source) bool {
	if ts.policy.MaxGlobal > 0 && ts.activeGlobal >= ts.policy.MaxGlobal {
		return false
	}
	if hostID != "" && ts.policy.MaxPerHost > 0 && ts.activeByHost[hostID] >= ts.policy.MaxPerHost {
		return false
	}
	if limit := ts.policy.MaxPerSource[string(source)]; limit > 0 && ts.activeBySource[string(source)] >= limit {
		return false
	}
	return true
}

func (ts *taskScheduler) occupyLocked(hostID string, source Source) {
	ts.activeGlobal++
	if hostID != "" {
		ts.activeByHost[hostID]++
	}
	if source != "" {
		ts.activeBySource[string(source)]++
	}
}

func (ts *taskScheduler) releaseLocked(hostID string, source Source) {
	if ts.activeGlobal > 0 {
		ts.activeGlobal--
	}
	if hostID != "" {
		if ts.activeByHost[hostID] <= 1 {
			delete(ts.activeByHost, hostID)
		} else {
			ts.activeByHost[hostID]--
		}
	}
	if source != "" {
		key := string(source)
		if ts.activeBySource[key] <= 1 {
			delete(ts.activeBySource, key)
		} else {
			ts.activeBySource[key]--
		}
	}
}

func (ts *taskScheduler) wakeEligibleLocked() {
	if len(ts.waiters) == 0 {
		return
	}
	sort.SliceStable(ts.waiters, func(i, j int) bool {
		if ts.waiters[i].priority != ts.waiters[j].priority {
			return ts.waiters[i].priority > ts.waiters[j].priority
		}
		return ts.waiters[i].createdAt.Before(ts.waiters[j].createdAt)
	})
	remaining := ts.waiters[:0]
	for _, w := range ts.waiters {
		if ts.canRunLocked(w.hostID, w.source) {
			ts.occupyLocked(w.hostID, w.source)
			close(w.ch)
		} else {
			remaining = append(remaining, w)
		}
	}
	ts.waiters = remaining
}

func (ts *taskScheduler) acquire(ctx context.Context, task Task) error {
	ts.mu.Lock()
	if ts.canRunLocked(task.HostID, task.Source) {
		ts.occupyLocked(task.HostID, task.Source)
		ts.mu.Unlock()
		return nil
	}
	waiter := &taskWaiter{
		taskID:    task.ID,
		hostID:    task.HostID,
		source:    task.Source,
		priority:  task.Priority,
		createdAt: task.CreatedAt,
		ch:        make(chan struct{}),
	}
	ts.waiters = append(ts.waiters, waiter)
	ts.mu.Unlock()

	select {
	case <-waiter.ch:
		return nil
	case <-ctx.Done():
		ts.mu.Lock()
		for i, w := range ts.waiters {
			if w == waiter {
				ts.waiters = append(ts.waiters[:i], ts.waiters[i+1:]...)
				break
			}
		}
		select {
		case <-waiter.ch:
			// Already granted concurrently right as ctx cancelled; release it back.
			ts.releaseLocked(task.HostID, task.Source)
			ts.wakeEligibleLocked()
		default:
		}
		ts.mu.Unlock()
		return ctx.Err()
	}
}

func (ts *taskScheduler) release(task Task) {
	ts.mu.Lock()
	ts.releaseLocked(task.HostID, task.Source)
	ts.wakeEligibleLocked()
	ts.mu.Unlock()
}

func (ts *taskScheduler) setPolicy(policy ConcurrencyPolicy) ConcurrencyPolicy {
	if policy.MaxGlobal < 0 {
		policy.MaxGlobal = 0
	}
	if policy.MaxGlobal > 512 {
		policy.MaxGlobal = 512
	}
	if policy.MaxPerHost < 0 {
		policy.MaxPerHost = 0
	}
	if policy.MaxPerHost > 128 {
		policy.MaxPerHost = 128
	}
	cleaned := map[string]int{}
	for k, v := range policy.MaxPerSource {
		key := strings.TrimSpace(k)
		if key != "" && v > 0 {
			if v > 128 {
				v = 128
			}
			cleaned[key] = v
		}
	}
	policy.MaxPerSource = cleaned
	ts.mu.Lock()
	ts.policy = policy
	ts.wakeEligibleLocked()
	ts.mu.Unlock()
	return policy
}

func (ts *taskScheduler) stats() ConcurrencyStats {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	byHost := make(map[string]int, len(ts.activeByHost))
	for k, v := range ts.activeByHost {
		byHost[k] = v
	}
	bySource := make(map[string]int, len(ts.activeBySource))
	for k, v := range ts.activeBySource {
		bySource[k] = v
	}
	maxBySource := make(map[string]int, len(ts.policy.MaxPerSource))
	for k, v := range ts.policy.MaxPerSource {
		maxBySource[k] = v
	}
	return ConcurrencyStats{
		Policy: ConcurrencyPolicy{
			MaxGlobal:    ts.policy.MaxGlobal,
			MaxPerHost:   ts.policy.MaxPerHost,
			MaxPerSource: maxBySource,
		},
		ActiveGlobal:   ts.activeGlobal,
		WaitingCount:   len(ts.waiters),
		ActiveByHost:   byHost,
		ActiveBySource: bySource,
	}
}

func (s *Service) scheduler() *taskScheduler {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sched == nil {
		s.sched = newTaskScheduler()
	}
	return s.sched
}

// GetConcurrencyStats returns the active concurrency policy and live slot usage.
func (s *Service) GetConcurrencyStats() ConcurrencyStats {
	if s == nil {
		return ConcurrencyStats{}
	}
	return s.scheduler().stats()
}

// SetConcurrencyPolicy updates per-host, per-source and global concurrency limits.
func (s *Service) SetConcurrencyPolicy(policy ConcurrencyPolicy) ConcurrencyPolicy {
	if s == nil {
		return policy
	}
	return s.scheduler().setPolicy(policy)
}

// UpdateSchedule updates priority, delayed runAfter, dependsOn, or timeoutSeconds
// on a queued task.
func (s *Service) UpdateSchedule(ctx context.Context, userID, role, id string, patch ScheduleUpdate) (Task, error) {
	if s == nil || s.Store == nil {
		return Task{}, ErrUnavailable
	}
	current, err := s.Get(ctx, userID, role, id)
	if err != nil {
		return Task{}, err
	}
	if current.Status != Queued {
		return Task{}, ErrInvalidTransition
	}
	if patch.Priority != nil && (*patch.Priority < -100 || *patch.Priority > 100) {
		return Task{}, ErrInvalidTask
	}
	if patch.TimeoutSeconds != nil && (*patch.TimeoutSeconds < 0 || *patch.TimeoutSeconds > 86400) {
		return Task{}, ErrInvalidTask
	}
	if patch.DependsOn != nil {
		depID := strings.TrimSpace(*patch.DependsOn)
		if depID == id {
			return Task{}, ErrInvalidTask
		}
		if depID != "" {
			dep, depErr := s.Get(ctx, userID, role, depID)
			if depErr != nil {
				return Task{}, depErr
			}
			// Guard against 2-node dependency cycle.
			if dep.DependsOn == id {
				return Task{}, ErrInvalidTask
			}
		}
	}
	store, ok := s.Store.(scheduleStore)
	if !ok {
		return Task{}, ErrUnavailable
	}
	updated, err := store.UpdateSchedule(ctx, id, patch, s.now())
	if err == nil {
		s.emit(ctx, LifecycleEvent{UserID: updated.UserID, TaskID: updated.ID, HostID: updated.HostID, Source: updated.Source, Status: updated.Status, Progress: updated.Progress})
	}
	return updated, err
}

// waitForSchedule blocks until any delayed RunAfter timestamp has passed and
// any DependsOn prerequisite task has reached Success.
func (s *Service) waitForSchedule(ctx context.Context, task Task) (Task, error) {
	if !task.RunAfter.IsZero() {
		delay := task.RunAfter.Sub(s.now())
		if delay > 0 {
			timer := time.NewTimer(delay)
			select {
			case <-timer.C:
			case <-ctx.Done():
				timer.Stop()
				return task, ctx.Err()
			}
		}
	}
	if task.DependsOn != "" {
		ticker := time.NewTicker(150 * time.Millisecond)
		defer ticker.Stop()
		for {
			dep, err := s.Store.Get(context.Background(), task.DependsOn)
			if err != nil {
				if errors.Is(err, ErrNotFound) {
					_, _ = s.Transition(context.Background(), task.UserID, "admin", task.ID, Failed, "前置依赖任务不存在")
					return task, ErrNotFound
				}
				return task, err
			}
			if dep.Status == Success {
				break
			}
			if dep.Status == Failed || dep.Status == Cancelled || dep.Status == Interrupted {
				_, _ = s.Transition(context.Background(), task.UserID, "admin", task.ID, Cancelled, "前置依赖任务未成功，已自动取消")
				return task, ErrInvalidTransition
			}
			select {
			case <-ticker.C:
			case <-ctx.Done():
				return task, ctx.Err()
			}
		}
	}
	if latest, err := s.Store.Get(context.Background(), task.ID); err == nil {
		return latest, nil
	}
	return task, nil
}
