package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
)

// Durable Agent Workflow Engine (Stage 1): persists multi-step cross-module
// execution plans with step-level state, idempotency keys, mandatory
// post-action verification results, and bounded Execution Contracts so long
// tasks survive panel restarts, pauses, and approvals cleanly.

const (
	WorkflowPlanned         = "planned"
	WorkflowWaitingApproval = "waiting_approval"
	WorkflowRunning         = "running"
	WorkflowVerifying       = "verifying"
	WorkflowPaused          = "paused"
	WorkflowSucceeded       = "succeeded"
	WorkflowFailed          = "failed"
	WorkflowRolledBack      = "rolled_back"
)

const (
	StepPending         = "pending"
	StepRunning         = "running"
	StepWaitingApproval = "waiting_approval"
	StepVerifying       = "verifying"
	StepSucceeded       = "succeeded"
	StepFailed          = "failed"
	StepSkipped         = "skipped"
	StepRolledBack      = "rolled_back"
)

var (
	ErrWorkflowNotFound = errors.New("workflow not found")
	ErrWorkflowInvalid  = errors.New("invalid workflow input")
	ErrWorkflowConflict = errors.New("workflow changed, reload before continuing")
)

var workflowTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_agent_workflows (
		id TEXT PRIMARY KEY,
		user_id TEXT NOT NULL,
		conversation_id TEXT NOT NULL DEFAULT '',
		status TEXT NOT NULL,
		data TEXT NOT NULL,
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`,
	`CREATE INDEX IF NOT EXISTS ai_agent_workflows_user ON ai_agent_workflows (user_id, updated_at DESC)`,
	`CREATE INDEX IF NOT EXISTS ai_agent_workflows_latest ON ai_agent_workflows (user_id, conversation_id, created_at DESC, id DESC)`,
}

func init() { extensionTables = append(extensionTables, workflowTables...) }

// WorkflowContract defines the bounded autonomy granted by an operator for a
// multi-step Agent workflow run.
type WorkflowContract struct {
	Approved        bool      `json:"approved"`
	MaxRisk         string    `json:"maxRisk"` // L1 | L2 (L3 always requires explicit per-action confirmation)
	AllowedHosts    []string  `json:"allowedHosts,omitempty"`
	AutoStepIDs     []string  `json:"autoStepIds,omitempty"`
	AllowedClusters []string  `json:"allowedClusters,omitempty"`
	TimeoutSeconds  int       `json:"timeoutSeconds"`
	AutoRollback    bool      `json:"autoRollback"`
	SandboxFirst    bool      `json:"sandboxFirst,omitempty"`
	SandboxStatus   string    `json:"sandboxStatus,omitempty"` // "" | pending | passed | failed
	SandboxNote     string    `json:"sandboxNote,omitempty"`
	ApprovedBy      string    `json:"approvedBy,omitempty"`
	ApprovedAt      time.Time `json:"approvedAt,omitempty"`
}

// WorkflowStep is one durable step inside an AgentWorkflow.
type WorkflowStep struct {
	Index          int               `json:"index"`
	ID             string            `json:"id"`
	Title          string            `json:"title"`
	Tool           string            `json:"tool,omitempty"`
	Arguments      map[string]string `json:"arguments,omitempty"`
	Risk           string            `json:"risk"` // read | L1 | L2 | L3
	Status         string            `json:"status"`
	IdempotencyKey string            `json:"idempotencyKey,omitempty"`
	Evidence       string            `json:"evidence,omitempty"`
	VerifyStatus   string            `json:"verifyStatus,omitempty"` // "" | passed | failed
	VerifyNote     string            `json:"verifyNote,omitempty"`
	VerifySource   string            `json:"verifySource,omitempty"` // tool | probe | reported
	ClaimedAt      *time.Time        `json:"claimedAt,omitempty"`
	Error          string            `json:"error,omitempty"`
	StartedAt      *time.Time        `json:"startedAt,omitempty"`
	FinishedAt     *time.Time        `json:"finishedAt,omitempty"`
}

// AgentWorkflow is a durable, owner-scoped multi-step Agent execution record.
type AgentWorkflow struct {
	ID                string           `json:"id"`
	UserID            string           `json:"-"`
	ConversationID    string           `json:"conversationId,omitempty"`
	Goal              string           `json:"goal"`
	Scenario          string           `json:"scenario,omitempty"`
	Status            string           `json:"status"`
	CurrentStep       int              `json:"currentStep"`
	Contract          WorkflowContract `json:"contract"`
	Steps             []WorkflowStep   `json:"steps"`
	RollbackReason    string           `json:"rollbackReason,omitempty"`
	RollbackScope     string           `json:"rollbackScope,omitempty"`
	ResourcesRestored bool             `json:"resourcesRestored"`
	CreatedAt         time.Time        `json:"createdAt"`
	UpdatedAt         time.Time        `json:"updatedAt"`
}

type WorkflowCreateInput struct {
	ConversationID string             `json:"conversationId,omitempty"`
	Goal           string             `json:"goal"`
	Scenario       string             `json:"scenario,omitempty"`
	Steps          []WorkflowStepSpec `json:"steps"`
	AutoRollback   bool               `json:"autoRollback,omitempty"`
}

type WorkflowStepSpec struct {
	Title     string            `json:"title"`
	Tool      string            `json:"tool,omitempty"`
	Arguments map[string]string `json:"arguments,omitempty"`
	Risk      string            `json:"risk,omitempty"` // read | L1 | L2 | L3
}

type WorkflowApproveInput struct {
	ExpectedUpdatedAt *time.Time `json:"expectedUpdatedAt,omitempty"`
	AutoStepIDs       []string   `json:"autoStepIds,omitempty"`
	MaxRisk           string     `json:"maxRisk,omitempty"` // L1 | L2
	AllowedHosts      []string   `json:"allowedHosts,omitempty"`
	AllowedClusters   []string   `json:"allowedClusters,omitempty"`
	TimeoutSeconds    int        `json:"timeoutSeconds,omitempty"`
	AutoRollback      bool       `json:"autoRollback"`
	SandboxFirst      bool       `json:"sandboxFirst,omitempty"`
}

type WorkflowStepUpdateInput struct {
	StepIndex      int    `json:"stepIndex"`
	Status         string `json:"status"`
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
	Evidence       string `json:"evidence,omitempty"`
	VerifyStatus   string `json:"verifyStatus,omitempty"` // passed | failed
	VerifyNote     string `json:"verifyNote,omitempty"`
	VerifySource   string `json:"-"`
	Error          string `json:"error,omitempty"`
}

func (s *Service) CreateWorkflow(ctx context.Context, userID string, in WorkflowCreateInput) (AgentWorkflow, error) {
	if s == nil || !s.extensions() {
		return AgentWorkflow{}, errors.New("ai workflow store unavailable")
	}
	goal := strings.TrimSpace(in.Goal)
	if strings.TrimSpace(userID) == "" || goal == "" || len(in.Steps) == 0 || len(in.Steps) > 100 {
		return AgentWorkflow{}, ErrWorkflowInvalid
	}
	now := time.Now().UTC()
	steps := make([]WorkflowStep, 0, len(in.Steps))
	needsApproval := false
	for _, spec := range in.Steps {
		title := strings.TrimSpace(spec.Title)
		if title == "" {
			continue
		}
		risk := strings.ToUpper(strings.TrimSpace(spec.Risk))
		switch risk {
		case "", "READ":
			risk = "read"
		case "L1":
		case "L2", "L3":
			needsApproval = true
		default:
			return AgentWorkflow{}, ErrWorkflowInvalid
		}
		tool := strings.TrimSpace(spec.Tool)
		if len(spec.Arguments) > 0 && !validWorkflowArguments(tool, spec.Arguments) {
			return AgentWorkflow{}, ErrWorkflowInvalid
		}
		steps = append(steps, WorkflowStep{
			Index:     len(steps),
			ID:        uuid.NewString(),
			Title:     title,
			Tool:      tool,
			Arguments: maps.Clone(spec.Arguments),
			Risk:      risk,
			Status:    StepPending,
		})
	}
	if len(steps) == 0 {
		return AgentWorkflow{}, ErrWorkflowInvalid
	}
	status := WorkflowRunning
	if needsApproval {
		status = WorkflowWaitingApproval
	}
	// A coarse host clock can give successive plans the same timestamp.
	// V7 preserves creation order in the index's secondary sort key.
	id, err := uuid.NewV7()
	if err != nil {
		return AgentWorkflow{}, err
	}
	wf := AgentWorkflow{
		ID:             id.String(),
		UserID:         userID,
		ConversationID: strings.TrimSpace(in.ConversationID),
		Goal:           goal,
		Scenario:       strings.TrimSpace(in.Scenario),
		Status:         status,
		CurrentStep:    0,
		Contract: WorkflowContract{
			MaxRisk:        "L1",
			TimeoutSeconds: 900,
		},
		Steps:     steps,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.insertWorkflow(ctx, wf); err != nil {
		return AgentWorkflow{}, err
	}
	return wf, nil
}

func (s *Service) ListWorkflows(ctx context.Context, userID, conversationID string, limit int) ([]AgentWorkflow, error) {
	if s == nil || !s.extensions() {
		return []AgentWorkflow{}, nil
	}
	if limit <= 0 || limit > 50 {
		limit = 20
	}
	query := `SELECT data FROM ai_agent_workflows WHERE user_id = ?`
	args := []any{userID}
	if cid := strings.TrimSpace(conversationID); cid != "" {
		// A late receipt on an older run must never resurrect its grant.
		query += ` AND conversation_id = ? ORDER BY created_at DESC, id DESC`
		args = append(args, cid)
	} else {
		query += ` ORDER BY updated_at DESC`
	}
	query += ` LIMIT ?`
	args = append(args, limit)
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentWorkflow{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		wf, err := decodeWorkflow(raw, userID)
		if err != nil {
			return nil, err
		}
		out = append(out, wf)
	}
	return out, rows.Err()
}

func (s *Service) GetWorkflow(ctx context.Context, userID, id string) (AgentWorkflow, error) {
	if s == nil || !s.extensions() {
		return AgentWorkflow{}, ErrWorkflowNotFound
	}
	var raw string
	err := s.db.QueryRowContext(ctx,
		`SELECT data FROM ai_agent_workflows WHERE id = ? AND user_id = ?`,
		strings.TrimSpace(id), userID,
	).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return AgentWorkflow{}, ErrWorkflowNotFound
	}
	if err != nil {
		return AgentWorkflow{}, err
	}
	return decodeWorkflow(raw, userID)
}

func decodeWorkflow(raw, userID string) (AgentWorkflow, error) {
	var wf AgentWorkflow
	if err := json.Unmarshal([]byte(raw), &wf); err != nil {
		return AgentWorkflow{}, err
	}
	wf.UserID = userID
	// Legacy records contain a requested preference, never evidence that a
	// resource was restored. The old endpoint closes the workflow only.
	wf.Contract.AutoRollback = false
	if wf.Status == WorkflowRolledBack {
		wf.RollbackScope = "workflow_only"
	}
	for i := range wf.Steps {
		wf.Steps[i].Index = i
	}
	wf.CurrentStep = nextWorkflowStep(wf.Steps)
	return wf, nil
}

func (s *Service) ApproveWorkflow(ctx context.Context, userID, id string, in WorkflowApproveInput) (AgentWorkflow, error) {
	wf, err := s.GetWorkflow(ctx, userID, id)
	if err != nil {
		return AgentWorkflow{}, err
	}
	if in.ExpectedUpdatedAt != nil && !in.ExpectedUpdatedAt.Equal(wf.UpdatedAt) {
		return AgentWorkflow{}, ErrWorkflowConflict
	}
	maxRisk := strings.ToUpper(strings.TrimSpace(in.MaxRisk))
	if maxRisk == "" {
		maxRisk = "L1"
	}
	if (maxRisk != "L1" && maxRisk != "L2") || (wf.Status != WorkflowWaitingApproval && wf.Status != WorkflowPlanned && wf.Status != WorkflowPaused && wf.Status != WorkflowRunning) {
		return AgentWorkflow{}, ErrWorkflowInvalid
	}
	timeout := in.TimeoutSeconds
	if timeout <= 0 {
		timeout = 900
	}
	if timeout > 3600 {
		timeout = 3600
	}
	if len(in.AutoStepIDs) != 0 {
		if maxRisk != "L2" || in.ExpectedUpdatedAt == nil || !validWorkflowGrant(wf, in) {
			return AgentWorkflow{}, ErrWorkflowInvalid
		}
		timeout = min(timeout, 900)
	}
	now := time.Now().UTC()
	sandboxStatus := ""
	if in.SandboxFirst {
		sandboxStatus = "pending"
	}
	wf.Contract = WorkflowContract{
		Approved:        true,
		MaxRisk:         maxRisk,
		AllowedHosts:    in.AllowedHosts,
		AutoStepIDs:     in.AutoStepIDs,
		AllowedClusters: in.AllowedClusters,
		TimeoutSeconds:  timeout,
		SandboxFirst:    in.SandboxFirst,
		SandboxStatus:   sandboxStatus,
		ApprovedBy:      userID,
		ApprovedAt:      now,
	}
	if len(wf.Steps) > 0 && wf.Steps[wf.CurrentStep].Status == StepWaitingApproval {
		wf.Steps[wf.CurrentStep].Status = StepPending
	}
	wf.Status = recomputeWorkflowStatus(wf.Steps)
	if len(in.AutoStepIDs) != 0 {
		return s.saveWorkflow(ctx, wf, true)
	}
	return s.updateWorkflow(ctx, wf)
}

func (s *Service) UpdateWorkflowStep(ctx context.Context, userID, id string, in WorkflowStepUpdateInput) (AgentWorkflow, error) {
	wf, err := s.GetWorkflow(ctx, userID, id)
	if err != nil {
		return AgentWorkflow{}, err
	}
	if in.StepIndex < 0 || in.StepIndex >= len(wf.Steps) {
		return AgentWorkflow{}, ErrWorkflowInvalid
	}
	now := time.Now().UTC()
	step := &wf.Steps[in.StepIndex]
	// Idempotency guard: do not re-execute a step that already succeeded with the same key.
	if step.Status == StepSucceeded && in.IdempotencyKey != "" && step.IdempotencyKey == in.IdempotencyKey && in.VerifyStatus != "failed" {
		return wf, nil
	}
	if (wf.Status != WorkflowRunning && wf.Status != WorkflowVerifying) || wf.CurrentStep != in.StepIndex || (step.ClaimedAt != nil && step.Status == StepRunning) {
		return AgentWorkflow{}, ErrWorkflowInvalid
	}
	// A model report or unrelated probe cannot replace a claimed tool receipt.
	// It may still report a failure or request another operator decision.
	if slices.Contains(wf.Contract.AutoStepIDs, step.ID) &&
		(in.Status == StepSucceeded || in.Status == StepSkipped || in.Status == StepVerifying ||
			in.VerifyStatus != "" || in.VerifySource != "") {
		return AgentWorkflow{}, ErrWorkflowInvalid
	}
	switch in.Status {
	case StepRunning, StepVerifying, StepSucceeded, StepFailed, StepSkipped, StepWaitingApproval:
	default:
		return AgentWorkflow{}, ErrWorkflowInvalid
	}
	if in.VerifyStatus != "" && in.VerifyStatus != "passed" && in.VerifyStatus != "failed" {
		return AgentWorkflow{}, ErrWorkflowInvalid
	}
	if in.VerifyStatus == "failed" {
		in.Status = StepFailed
	}
	if in.Status == StepFailed && in.VerifyStatus == "passed" {
		return AgentWorkflow{}, ErrWorkflowInvalid
	}
	if step.Status == StepVerifying && (in.Status == StepRunning || in.Status == StepWaitingApproval) {
		return AgentWorkflow{}, ErrWorkflowInvalid
	}
	if in.IdempotencyKey != "" {
		step.IdempotencyKey = in.IdempotencyKey
	}
	if in.Status != "" {
		step.Status = in.Status
	}
	if in.Evidence != "" {
		step.Evidence = in.Evidence
	}
	if in.VerifyStatus != "" {
		step.VerifyStatus = in.VerifyStatus
		step.VerifySource = firstNonEmpty(in.VerifySource, "reported")
	}
	if in.VerifyNote != "" {
		step.VerifyNote = in.VerifyNote
	}
	if in.Error != "" {
		step.Error = in.Error
	}
	if step.StartedAt == nil && (step.Status == StepRunning || step.Status == StepVerifying || step.Status == StepSucceeded || step.Status == StepFailed) {
		step.StartedAt = &now
	}
	if step.Status == StepSucceeded || step.Status == StepFailed || step.Status == StepSkipped || step.Status == StepRolledBack {
		step.FinishedAt = &now
	}

	wf.CurrentStep = nextWorkflowStep(wf.Steps)
	wf.Status = recomputeWorkflowStatus(wf.Steps)
	return s.updateWorkflow(ctx, wf)
}

func (s *Service) PauseWorkflow(ctx context.Context, userID, id string) (AgentWorkflow, error) {
	wf, err := s.GetWorkflow(ctx, userID, id)
	if err != nil {
		return AgentWorkflow{}, err
	}
	if wf.Status == WorkflowSucceeded || wf.Status == WorkflowRolledBack || wf.Status == WorkflowFailed || wf.Status == WorkflowPaused {
		return wf, nil
	}
	wf.Status = WorkflowPaused
	return s.updateWorkflow(ctx, wf)
}

func (s *Service) ResumeWorkflow(ctx context.Context, userID, id string) (AgentWorkflow, error) {
	wf, err := s.GetWorkflow(ctx, userID, id)
	if err != nil {
		return AgentWorkflow{}, err
	}
	if wf.Status == WorkflowPaused {
		wf.Status = recomputeWorkflowStatus(wf.Steps)
		if !wf.Contract.Approved {
			for _, step := range wf.Steps {
				if step.Risk == "L2" || step.Risk == "L3" {
					wf.Status = WorkflowWaitingApproval
					break
				}
			}
		}
		return s.updateWorkflow(ctx, wf)
	}
	return wf, nil
}

func (s *Service) RollbackWorkflow(ctx context.Context, userID, id, reason string) (AgentWorkflow, error) {
	wf, err := s.GetWorkflow(ctx, userID, id)
	if err != nil {
		return AgentWorkflow{}, err
	}
	if wf.Status == WorkflowRolledBack {
		return wf, nil
	}
	// Keep the original success/failure evidence. Restoring resources
	// requires the change-specific undo operation and its authorization.
	wf.Status = WorkflowRolledBack
	wf.RollbackScope = "workflow_only"
	wf.Contract.Approved = false
	wf.RollbackReason = strings.TrimSpace(reason)
	return s.updateWorkflow(ctx, wf)
}

// nextWorkflowStep returns the first unfinished step. Older records used
// currentStep to identify the last step touched, including completed ones.
func nextWorkflowStep(steps []WorkflowStep) int {
	for i, st := range steps {
		if st.Status != StepSucceeded && st.Status != StepSkipped {
			return i
		}
	}
	if len(steps) > 0 {
		return len(steps) - 1
	}
	return 0
}

func recomputeWorkflowStatus(steps []WorkflowStep) string {
	allDone := true
	for _, st := range steps {
		switch st.Status {
		case StepFailed:
			return WorkflowFailed
		case StepRolledBack:
			return WorkflowRolledBack
		case StepWaitingApproval:
			return WorkflowWaitingApproval
		case StepVerifying:
			return WorkflowVerifying
		case StepSucceeded, StepSkipped:
		default:
			allDone = false
		}
	}
	if allDone {
		return WorkflowSucceeded
	}
	return WorkflowRunning
}

func (s *Service) insertWorkflow(ctx context.Context, wf AgentWorkflow) error {
	raw, err := json.Marshal(wf)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO ai_agent_workflows (id, user_id, conversation_id, status, data, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		wf.ID, wf.UserID, wf.ConversationID, wf.Status, string(raw),
		// created_at is ordered as TEXT. RFC3339Nano drops trailing zeroes,
		// which can put an older grant ahead of a newer plan in the same second.
		wf.CreatedAt.UTC().Format("2006-01-02T15:04:05.000000000Z"), wf.UpdatedAt.UTC().Format(time.RFC3339Nano))
	return err
}

// Compare the version read by this writer. A concurrent pause, closure or
// tool claim must survive slower updates, including from another process.
func (s *Service) updateWorkflow(ctx context.Context, wf AgentWorkflow) (AgentWorkflow, error) {
	return s.saveWorkflow(ctx, wf, false)
}

func (s *Service) saveWorkflow(ctx context.Context, wf AgentWorkflow, requireLatest bool) (AgentWorkflow, error) {
	previous := wf.UpdatedAt
	wf.UpdatedAt = time.Now().UTC()
	if !wf.UpdatedAt.After(previous) {
		wf.UpdatedAt = previous.Add(time.Nanosecond)
	}
	raw, err := json.Marshal(wf)
	if err != nil {
		return AgentWorkflow{}, err
	}
	query := `UPDATE ai_agent_workflows SET status=?,data=?,updated_at=? WHERE id=? AND user_id=? AND updated_at=?`
	args := []any{wf.Status, string(raw), wf.UpdatedAt.Format(time.RFC3339Nano), wf.ID, wf.UserID, previous.UTC().Format(time.RFC3339Nano)}
	// Check freshness in the granting / claiming statement itself. A new
	// plan may have arrived between the earlier read and this write.
	if requireLatest {
		query += ` AND id=(SELECT id FROM ai_agent_workflows WHERE user_id=? AND conversation_id=? ORDER BY created_at DESC, id DESC LIMIT 1)`
		args = append(args, wf.UserID, wf.ConversationID)
	}
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return AgentWorkflow{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return AgentWorkflow{}, err
	}
	if n != 1 {
		return AgentWorkflow{}, ErrWorkflowConflict
	}
	return wf, nil
}
