// Package automation stores small, auditable Trigger -> Action recipes.
// Recipes contain only typed actions; they never persist or execute shell text.
package automation

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

type Status string

const (
	Queued    Status = "queued"
	Running   Status = "running"
	Success   Status = "success"
	Failed    Status = "failed"
	Cancelled Status = "cancelled"
)

var (
	ErrInvalid = errors.New("automation recipe is invalid")
	ErrMissing = errors.New("automation recipe not found")
)

type Action struct {
	Type   string `json:"type"`
	HostID string `json:"hostId,omitempty"`
	Target string `json:"target,omitempty"`
}

type Workflow struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Trigger   string    `json:"trigger"`
	Schedule  string    `json:"schedule,omitempty"`
	Actions   []Action  `json:"actions"`
	Enabled   bool      `json:"enabled"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// Due reports whether a scheduled workflow should be considered for the
// current scheduler tick. Schedules are intentionally small and explicit:
// daily and weekly are accepted in addition to the existing validated cron
// expression seam, keeping the Task Center auditable and predictable.
func (w Workflow) Due(now time.Time) bool {
	if !w.Enabled || strings.ToLower(strings.TrimSpace(w.Trigger)) != "schedule" {
		return false
	}
	schedule := strings.ToLower(strings.TrimSpace(w.Schedule))
	switch schedule {
	case "daily":
		return now.UTC().Hour() == 0
	case "weekly":
		return now.UTC().Hour() == 0 && now.UTC().Weekday() == time.Monday
	default:
		return false
	}
}

type Run struct {
	ID         string     `json:"id"`
	WorkflowID string     `json:"workflowId"`
	UserID     string     `json:"userId"`
	Status     Status     `json:"status"`
	Message    string     `json:"message,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
}

type Store interface {
	CreateWorkflow(context.Context, Workflow) error
	GetWorkflow(context.Context, string) (Workflow, error)
	ListWorkflows(context.Context) ([]Workflow, error)
	UpdateWorkflow(context.Context, Workflow) error
	DeleteWorkflow(context.Context, string) error
	CreateRun(context.Context, Run) error
	UpdateRun(context.Context, Run) error
	HasRunSince(context.Context, string, time.Time) (bool, error)
}

type Service struct {
	Store Store
	Now   func() time.Time
}

func NewService(store Store) *Service { return &Service{Store: store, Now: time.Now} }

func (s *Service) Create(ctx context.Context, workflow Workflow) (Workflow, error) {
	if s == nil || s.Store == nil || !valid(workflow) {
		return Workflow{}, ErrInvalid
	}
	stamp := s.now()
	workflow.ID = uuid.NewString()
	workflow.Name = strings.TrimSpace(workflow.Name)
	workflow.Trigger = strings.ToLower(strings.TrimSpace(workflow.Trigger))
	workflow.Schedule = strings.TrimSpace(workflow.Schedule)
	workflow.Actions = append([]Action(nil), workflow.Actions...)
	workflow.CreatedAt, workflow.UpdatedAt = stamp, stamp
	if err := s.Store.CreateWorkflow(ctx, workflow); err != nil {
		return Workflow{}, err
	}
	return workflow, nil
}

func (s *Service) Get(ctx context.Context, id string) (Workflow, error) {
	if s == nil || s.Store == nil || !safeID(id) {
		return Workflow{}, ErrInvalid
	}
	return s.Store.GetWorkflow(ctx, strings.TrimSpace(id))
}

func (s *Service) List(ctx context.Context) ([]Workflow, error) {
	if s == nil || s.Store == nil {
		return nil, ErrInvalid
	}
	return s.Store.ListWorkflows(ctx)
}

func (s *Service) SetEnabled(ctx context.Context, id string, enabled bool) (Workflow, error) {
	workflow, err := s.Get(ctx, id)
	if err != nil {
		return Workflow{}, err
	}
	workflow.Enabled = enabled
	workflow.UpdatedAt = s.now()
	if err := s.Store.UpdateWorkflow(ctx, workflow); err != nil {
		return Workflow{}, err
	}
	return workflow, nil
}

func (s *Service) Delete(ctx context.Context, id string) error {
	if s == nil || s.Store == nil || !safeID(id) {
		return ErrInvalid
	}
	return s.Store.DeleteWorkflow(ctx, strings.TrimSpace(id))
}

func (s *Service) Start(ctx context.Context, userID, id string, execute func(context.Context, Action) error) (Run, error) {
	if execute == nil {
		return Run{}, ErrInvalid
	}
	workflow, err := s.Get(ctx, id)
	if err != nil {
		return Run{}, err
	}
	if !workflow.Enabled {
		return Run{}, ErrInvalid
	}
	run := Run{ID: uuid.NewString(), WorkflowID: workflow.ID, UserID: userID, Status: Queued, CreatedAt: s.now()}
	if err := s.Store.CreateRun(ctx, run); err != nil {
		return Run{}, err
	}
	run.Status = Running
	if err := s.Store.UpdateRun(ctx, run); err != nil {
		return Run{}, err
	}
	for _, action := range workflow.Actions {
		if err := execute(ctx, action); err != nil {
			run.Status, run.Message = Failed, err.Error()
			stamp := s.now()
			run.FinishedAt = &stamp
			_ = s.Store.UpdateRun(ctx, run)
			return run, err
		}
	}
	run.Status = Success
	stamp := s.now()
	run.FinishedAt = &stamp
	if err := s.Store.UpdateRun(ctx, run); err != nil {
		return Run{}, err
	}
	return run, nil
}

// RunDue executes enabled daily/weekly workflows through the same Start seam
// used by the HTTP Task Center. Callers own the scheduler lifecycle and audit
// sink; this method only selects due workflows and never executes shell text.
func (s *Service) RunDue(ctx context.Context, userID string, now time.Time, execute func(context.Context, Action) error) ([]Run, error) {
	items, err := s.List(ctx)
	if err != nil {
		return nil, err
	}
	runs := make([]Run, 0)
	for _, item := range items {
		if !item.Due(now) {
			continue
		}
		alreadyRun, runCheckErr := s.HasRunSince(ctx, item.ID, now.UTC().Truncate(24*time.Hour))
		if runCheckErr != nil {
			return runs, runCheckErr
		}
		if alreadyRun {
			continue
		}
		run, runErr := s.Start(ctx, userID, item.ID, execute)
		if runErr != nil {
			return runs, runErr
		}
		runs = append(runs, run)
	}
	return runs, nil
}

func (s *Service) HasRunSince(ctx context.Context, workflowID string, since time.Time) (bool, error) {
	if s == nil || s.Store == nil || !safeID(workflowID) {
		return false, ErrInvalid
	}
	return s.Store.HasRunSince(ctx, workflowID, since.UTC())
}

func valid(workflow Workflow) bool {
	if strings.TrimSpace(workflow.Name) == "" || len(workflow.Name) > 128 || len(workflow.Actions) == 0 || len(workflow.Actions) > 16 {
		return false
	}
	trigger := strings.ToLower(strings.TrimSpace(workflow.Trigger))
	if trigger != "manual" && trigger != "schedule" {
		return false
	}
	if trigger == "schedule" && !safeSchedule(workflow.Schedule) {
		return false
	}
	for _, action := range workflow.Actions {
		if action.Type != "health_check" && action.Type != "backup" && action.Type != "log_cleanup" {
			return false
		}
		if action.Type == "log_cleanup" && !safeID(action.Target) {
			return false
		}
		if action.Type != "backup" && !safeID(action.HostID) {
			return false
		}
		if action.Type == "backup" && action.Target != "database" && action.Target != "configuration" && action.Target != "agent_config" {
			return false
		}
	}
	return true
}

func safeSchedule(value string) bool {
	value = strings.TrimSpace(value)
	if len(value) == 0 || len(value) > 128 || strings.ContainsAny(value, ";&|`$\r\n") {
		return false
	}
	if strings.EqualFold(value, "daily") || strings.EqualFold(value, "weekly") {
		return true
	}
	parts := strings.Fields(value)
	return len(parts) == 5
}

func safeID(value string) bool {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 128 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

type MemoryStore struct {
	mu        sync.RWMutex
	workflows map[string]Workflow
	runs      map[string]Run
}

func NewMemoryStore() *MemoryStore {
	return &MemoryStore{workflows: map[string]Workflow{}, runs: map[string]Run{}}
}
func (s *MemoryStore) CreateWorkflow(_ context.Context, item Workflow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.workflows[item.ID]; ok {
		return ErrInvalid
	}
	s.workflows[item.ID] = item
	return nil
}
func (s *MemoryStore) GetWorkflow(_ context.Context, id string) (Workflow, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	item, ok := s.workflows[id]
	if !ok {
		return Workflow{}, ErrMissing
	}
	item.Actions = append([]Action(nil), item.Actions...)
	return item, nil
}
func (s *MemoryStore) ListWorkflows(_ context.Context) ([]Workflow, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	result := make([]Workflow, 0, len(s.workflows))
	for _, item := range s.workflows {
		item.Actions = append([]Action(nil), item.Actions...)
		result = append(result, item)
	}
	return result, nil
}
func (s *MemoryStore) UpdateWorkflow(_ context.Context, item Workflow) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.workflows[item.ID]; !ok {
		return ErrMissing
	}
	s.workflows[item.ID] = item
	return nil
}
func (s *MemoryStore) DeleteWorkflow(_ context.Context, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.workflows[id]; !ok {
		return ErrMissing
	}
	delete(s.workflows, id)
	return nil
}
func (s *MemoryStore) CreateRun(_ context.Context, item Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs[item.ID] = item
	return nil
}
func (s *MemoryStore) UpdateRun(_ context.Context, item Run) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.runs[item.ID] = item
	return nil
}
func (s *MemoryStore) HasRunSince(_ context.Context, workflowID string, since time.Time) (bool, error) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, item := range s.runs {
		if item.WorkflowID == workflowID && !item.CreatedAt.Before(since.UTC()) {
			return true, nil
		}
	}
	return false, nil
}

type SQLiteStore struct{ DB *sql.DB }

func NewSQLiteStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{DB: db} }
func (s *SQLiteStore) CreateWorkflow(ctx context.Context, item Workflow) error {
	encoded, _ := json.Marshal(item.Actions)
	_, err := s.DB.ExecContext(ctx, `INSERT INTO automation_workflows(id,name,trigger,schedule,actions,enabled,created_at,updated_at) VALUES(?,?,?,?,?,?,?,?)`, item.ID, item.Name, item.Trigger, item.Schedule, string(encoded), boolValue(item.Enabled), item.CreatedAt.Format(time.RFC3339Nano), item.UpdatedAt.Format(time.RFC3339Nano))
	return err
}
func (s *SQLiteStore) GetWorkflow(ctx context.Context, id string) (Workflow, error) {
	var item Workflow
	var actions, created, updated string
	var enabled int
	err := s.DB.QueryRowContext(ctx, `SELECT id,name,trigger,schedule,actions,enabled,created_at,updated_at FROM automation_workflows WHERE id=?`, id).Scan(&item.ID, &item.Name, &item.Trigger, &item.Schedule, &actions, &enabled, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return Workflow{}, ErrMissing
	}
	if err != nil {
		return Workflow{}, err
	}
	if err := json.Unmarshal([]byte(actions), &item.Actions); err != nil {
		return Workflow{}, err
	}
	item.Enabled = enabled != 0
	item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
	item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return item, nil
}
func (s *SQLiteStore) ListWorkflows(ctx context.Context) ([]Workflow, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT id,name,trigger,schedule,actions,enabled,created_at,updated_at FROM automation_workflows ORDER BY name,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []Workflow{}
	for rows.Next() {
		var item Workflow
		var actions, created, updated string
		var enabled int
		if err := rows.Scan(&item.ID, &item.Name, &item.Trigger, &item.Schedule, &actions, &enabled, &created, &updated); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(actions), &item.Actions); err != nil {
			return nil, err
		}
		item.Enabled = enabled != 0
		item.CreatedAt, _ = time.Parse(time.RFC3339Nano, created)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		result = append(result, item)
	}
	return result, rows.Err()
}
func (s *SQLiteStore) UpdateWorkflow(ctx context.Context, item Workflow) error {
	encoded, _ := json.Marshal(item.Actions)
	result, err := s.DB.ExecContext(ctx, `UPDATE automation_workflows SET name=?,trigger=?,schedule=?,actions=?,enabled=?,updated_at=? WHERE id=?`, item.Name, item.Trigger, item.Schedule, string(encoded), boolValue(item.Enabled), item.UpdatedAt.Format(time.RFC3339Nano), item.ID)
	if err != nil {
		return err
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return ErrMissing
	}
	return nil
}
func (s *SQLiteStore) DeleteWorkflow(ctx context.Context, id string) error {
	result, err := s.DB.ExecContext(ctx, `DELETE FROM automation_workflows WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, _ := result.RowsAffected()
	if n != 1 {
		return ErrMissing
	}
	return nil
}
func (s *SQLiteStore) CreateRun(ctx context.Context, item Run) error {
	_, err := s.DB.ExecContext(ctx, `INSERT INTO automation_runs(id,workflow_id,user_id,status,message,created_at,finished_at) VALUES(?,?,?,?,?,?,?)`, item.ID, item.WorkflowID, item.UserID, item.Status, item.Message, item.CreatedAt.Format(time.RFC3339Nano), nil)
	return err
}
func (s *SQLiteStore) UpdateRun(ctx context.Context, item Run) error {
	var finished any
	if item.FinishedAt != nil {
		finished = item.FinishedAt.Format(time.RFC3339Nano)
	}
	_, err := s.DB.ExecContext(ctx, `UPDATE automation_runs SET status=?,message=?,finished_at=? WHERE id=?`, item.Status, item.Message, finished, item.ID)
	return err
}
func (s *SQLiteStore) HasRunSince(ctx context.Context, workflowID string, since time.Time) (bool, error) {
	var found int
	err := s.DB.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM automation_runs WHERE workflow_id=? AND created_at>=? AND created_at<?)`, workflowID, since.UTC().Format(time.RFC3339Nano), since.UTC().Add(24*time.Hour).Format(time.RFC3339Nano)).Scan(&found)
	return found == 1, err
}

func (s *Service) now() time.Time {
	if s.Now != nil {
		return s.Now().UTC()
	}
	return time.Now().UTC()
}
func boolValue(value bool) int {
	if value {
		return 1
	}
	return 0
}
