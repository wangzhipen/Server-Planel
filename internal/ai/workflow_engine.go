package ai

import (
	"context"
	"encoding/json"
	"errors"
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
}

func init() { extensionTables = append(extensionTables, workflowTables...) }

// WorkflowContract defines the bounded autonomy granted by an operator for a
// multi-step Agent workflow run.
type WorkflowContract struct {
	Approved        bool      `json:"approved"`
	MaxRisk         string    `json:"maxRisk"` // L1 | L2 (L3 always requires explicit per-action confirmation)
	AllowedHosts    []string  `json:"allowedHosts,omitempty"`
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
	Index          int        `json:"index"`
	ID             string     `json:"id"`
	Title          string     `json:"title"`
	Tool           string     `json:"tool,omitempty"`
	Risk           string     `json:"risk"` // read | L1 | L2 | L3
	Status         string     `json:"status"`
	IdempotencyKey string     `json:"idempotencyKey,omitempty"`
	Evidence       string     `json:"evidence,omitempty"`
	VerifyStatus   string     `json:"verifyStatus,omitempty"` // "" | passed | failed
	VerifyNote     string     `json:"verifyNote,omitempty"`
	Error          string     `json:"error,omitempty"`
	StartedAt      *time.Time `json:"startedAt,omitempty"`
	FinishedAt     *time.Time `json:"finishedAt,omitempty"`
}

// AgentWorkflow is a durable, owner-scoped multi-step Agent execution record.
type AgentWorkflow struct {
	ID             string           `json:"id"`
	UserID         string           `json:"-"`
	ConversationID string           `json:"conversationId,omitempty"`
	Goal           string           `json:"goal"`
	Scenario       string           `json:"scenario,omitempty"`
	Status         string           `json:"status"`
	CurrentStep    int              `json:"currentStep"`
	Contract       WorkflowContract `json:"contract"`
	Steps          []WorkflowStep   `json:"steps"`
	RollbackReason string           `json:"rollbackReason,omitempty"`
	CreatedAt      time.Time        `json:"createdAt"`
	UpdatedAt      time.Time        `json:"updatedAt"`
}

type WorkflowCreateInput struct {
	ConversationID string             `json:"conversationId,omitempty"`
	Goal           string             `json:"goal"`
	Scenario       string             `json:"scenario,omitempty"`
	Steps          []WorkflowStepSpec `json:"steps"`
	AutoRollback   bool               `json:"autoRollback,omitempty"`
}

type WorkflowStepSpec struct {
	Title string `json:"title"`
	Tool  string `json:"tool,omitempty"`
	Risk  string `json:"risk,omitempty"` // read | L1 | L2 | L3
}

type WorkflowApproveInput struct {
	MaxRisk         string   `json:"maxRisk,omitempty"` // L1 | L2
	AllowedHosts    []string `json:"allowedHosts,omitempty"`
	AllowedClusters []string `json:"allowedClusters,omitempty"`
	TimeoutSeconds  int      `json:"timeoutSeconds,omitempty"`
	AutoRollback    bool     `json:"autoRollback"`
	SandboxFirst    bool     `json:"sandboxFirst,omitempty"`
}

type WorkflowStepUpdateInput struct {
	StepIndex      int    `json:"stepIndex"`
	Status         string `json:"status"`
	IdempotencyKey string `json:"idempotencyKey,omitempty"`
	Evidence       string `json:"evidence,omitempty"`
	VerifyStatus   string `json:"verifyStatus,omitempty"` // passed | failed
	VerifyNote     string `json:"verifyNote,omitempty"`
	Error          string `json:"error,omitempty"`
}

func (s *Service) CreateWorkflow(ctx context.Context, userID string, in WorkflowCreateInput) (AgentWorkflow, error) {
	if s == nil || !s.extensions() {
		return AgentWorkflow{}, errors.New("ai workflow store unavailable")
	}
	goal := strings.TrimSpace(in.Goal)
	if goal == "" || len(in.Steps) == 0 {
		return AgentWorkflow{}, ErrWorkflowInvalid
	}
	now := time.Now().UTC()
	steps := make([]WorkflowStep, 0, len(in.Steps))
	needsApproval := false
	for i, spec := range in.Steps {
		title := strings.TrimSpace(spec.Title)
		if title == "" {
			continue
		}
		risk := strings.TrimSpace(spec.Risk)
		if risk == "" {
			risk = "read"
		}
		if risk == "L2" || risk == "L3" {
			needsApproval = true
		}
		steps = append(steps, WorkflowStep{
			Index:  i,
			ID:     uuid.NewString(),
			Title:  title,
			Tool:   strings.TrimSpace(spec.Tool),
			Risk:   risk,
			Status: StepPending,
		})
	}
	if len(steps) == 0 {
		return AgentWorkflow{}, ErrWorkflowInvalid
	}
	status := WorkflowRunning
	if needsApproval {
		status = WorkflowWaitingApproval
	}
	wf := AgentWorkflow{
		ID:             uuid.NewString(),
		UserID:         userID,
		ConversationID: strings.TrimSpace(in.ConversationID),
		Goal:           goal,
		Scenario:       strings.TrimSpace(in.Scenario),
		Status:         status,
		CurrentStep:    0,
		Contract: WorkflowContract{
			MaxRisk:        "L2",
			TimeoutSeconds: 900,
			AutoRollback:   in.AutoRollback,
		},
		Steps:     steps,
		CreatedAt: now,
		UpdatedAt: now,
	}
	if err := s.saveWorkflow(ctx, wf); err != nil {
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
		query += ` AND conversation_id = ?`
		args = append(args, cid)
	}
	query += ` ORDER BY updated_at DESC LIMIT ?`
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
			continue
		}
		var wf AgentWorkflow
		if json.Unmarshal([]byte(raw), &wf) == nil {
			wf.UserID = userID
			out = append(out, wf)
		}
	}
	return out, nil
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
	if err != nil {
		return AgentWorkflow{}, ErrWorkflowNotFound
	}
	var wf AgentWorkflow
	if err := json.Unmarshal([]byte(raw), &wf); err != nil {
		return AgentWorkflow{}, err
	}
	wf.UserID = userID
	return wf, nil
}

func (s *Service) ApproveWorkflow(ctx context.Context, userID, id string, in WorkflowApproveInput) (AgentWorkflow, error) {
	wf, err := s.GetWorkflow(ctx, userID, id)
	if err != nil {
		return AgentWorkflow{}, err
	}
	maxRisk := strings.ToUpper(strings.TrimSpace(in.MaxRisk))
	if maxRisk != "L1" && maxRisk != "L2" {
		maxRisk = "L2"
	}
	timeout := in.TimeoutSeconds
	if timeout <= 0 {
		timeout = 900
	}
	if timeout > 3600 {
		timeout = 3600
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
		AllowedClusters: in.AllowedClusters,
		TimeoutSeconds:  timeout,
		AutoRollback:    in.AutoRollback,
		SandboxFirst:    in.SandboxFirst,
		SandboxStatus:   sandboxStatus,
		ApprovedBy:      userID,
		ApprovedAt:      now,
	}
	if wf.Status == WorkflowPlanned || wf.Status == WorkflowWaitingApproval || wf.Status == WorkflowPaused {
		wf.Status = WorkflowRunning
	}
	wf.UpdatedAt = now
	if err := s.saveWorkflow(ctx, wf); err != nil {
		return AgentWorkflow{}, err
	}
	return wf, nil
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
	if step.Status == StepSucceeded && in.IdempotencyKey != "" && step.IdempotencyKey == in.IdempotencyKey {
		return wf, nil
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

	wf.CurrentStep = in.StepIndex
	wf.Status = recomputeWorkflowStatus(wf.Steps)
	wf.UpdatedAt = now
	if err := s.saveWorkflow(ctx, wf); err != nil {
		return AgentWorkflow{}, err
	}
	return wf, nil
}

func (s *Service) PauseWorkflow(ctx context.Context, userID, id string) (AgentWorkflow, error) {
	wf, err := s.GetWorkflow(ctx, userID, id)
	if err != nil {
		return AgentWorkflow{}, err
	}
	if wf.Status == WorkflowSucceeded || wf.Status == WorkflowRolledBack {
		return wf, nil
	}
	wf.Status = WorkflowPaused
	wf.UpdatedAt = time.Now().UTC()
	return wf, s.saveWorkflow(ctx, wf)
}

func (s *Service) ResumeWorkflow(ctx context.Context, userID, id string) (AgentWorkflow, error) {
	wf, err := s.GetWorkflow(ctx, userID, id)
	if err != nil {
		return AgentWorkflow{}, err
	}
	if wf.Status == WorkflowPaused {
		wf.Status = WorkflowRunning
		wf.UpdatedAt = time.Now().UTC()
		return wf, s.saveWorkflow(ctx, wf)
	}
	return wf, nil
}

func (s *Service) RollbackWorkflow(ctx context.Context, userID, id, reason string) (AgentWorkflow, error) {
	wf, err := s.GetWorkflow(ctx, userID, id)
	if err != nil {
		return AgentWorkflow{}, err
	}
	now := time.Now().UTC()
	for i := range wf.Steps {
		if wf.Steps[i].Status == StepRunning || wf.Steps[i].Status == StepVerifying || wf.Steps[i].Status == StepFailed {
			wf.Steps[i].Status = StepRolledBack
			wf.Steps[i].FinishedAt = &now
		}
	}
	wf.Status = WorkflowRolledBack
	wf.RollbackReason = strings.TrimSpace(reason)
	wf.UpdatedAt = now
	return wf, s.saveWorkflow(ctx, wf)
}

// WorkflowContractAllows checks whether userID has an active, approved,
// non-expired Execution Contract for conversationID that permits executing a
// tool with risk (L1/L2 only; L3 is never auto-approved) against hostID /
// clusterID. If SandboxFirst is required, SandboxStatus must be "passed".
func (s *Service) WorkflowContractAllows(ctx context.Context, userID, conversationID, risk, hostID, clusterID string) (bool, string) {
	risk = strings.ToUpper(strings.TrimSpace(risk))
	if risk == "" || risk == "READ" {
		return true, ""
	}
	if risk == "L3" || (risk != "L1" && risk != "L2") {
		return false, "L3 actions always require explicit per-action confirmation"
	}
	if s == nil || strings.TrimSpace(userID) == "" || strings.TrimSpace(conversationID) == "" {
		return false, ""
	}
	list, err := s.ListWorkflows(ctx, userID, conversationID, 5)
	if err != nil {
		return false, ""
	}
	now := time.Now().UTC()
	for _, wf := range list {
		if wf.Status != WorkflowRunning && wf.Status != WorkflowVerifying {
			continue
		}
		c := wf.Contract
		if !c.Approved {
			continue
		}
		if c.TimeoutSeconds > 0 && !c.ApprovedAt.IsZero() && now.After(c.ApprovedAt.Add(time.Duration(c.TimeoutSeconds)*time.Second)) {
			continue
		}
		if c.SandboxFirst && c.SandboxStatus != "passed" {
			continue
		}
		if risk == "L2" && strings.ToUpper(c.MaxRisk) != "L2" {
			continue
		}
		if hostID != "" && len(c.AllowedHosts) > 0 && !containsFold(c.AllowedHosts, hostID) {
			continue
		}
		if clusterID != "" && len(c.AllowedClusters) > 0 && !containsFold(c.AllowedClusters, clusterID) {
			continue
		}
		return true, wf.ID
	}
	return false, ""
}

func containsFold(items []string, target string) bool {
	for _, item := range items {
		if strings.EqualFold(strings.TrimSpace(item), strings.TrimSpace(target)) {
			return true
		}
	}
	return false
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

func (s *Service) saveWorkflow(ctx context.Context, wf AgentWorkflow) error {
	raw, err := json.Marshal(wf)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx,
		`INSERT INTO ai_agent_workflows (id, user_id, conversation_id, status, data, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)
		 ON CONFLICT (id) DO UPDATE SET status=excluded.status, data=excluded.data, updated_at=excluded.updated_at`,
		wf.ID, wf.UserID, wf.ConversationID, wf.Status, string(raw),
		wf.CreatedAt.UTC().Format(time.RFC3339Nano), wf.UpdatedAt.UTC().Format(time.RFC3339Nano),
	)
	return err
}
