// Package aiops contains the server-owned AI operations planner and executor.
// Provider output is treated as an untrusted proposal; only validated V8 MCP
// tools can become executable plan steps.
package aiops

import "time"

type State string

const (
	Draft               State = "DRAFT"
	Inspecting          State = "INSPECTING"
	Ready               State = "READY"
	WaitingConfirmation State = "WAITING_CONFIRMATION"
	Executing           State = "EXECUTING"
	WaitingTask         State = "WAITING_TASK"
	Verifying           State = "VERIFYING"
	Success             State = "SUCCESS"
	PartialSuccess      State = "PARTIAL_SUCCESS"
	Failed              State = "FAILED"
	Canceled            State = "CANCELED"
	Expired             State = "EXPIRED"
)

type EvidenceClass string

const (
	Observed EvidenceClass = "OBSERVED"
	Inferred EvidenceClass = "INFERRED"
	Unknown  EvidenceClass = "UNKNOWN"
)

type RecoveryClass string

const (
	Retryable    RecoveryClass = "RETRYABLE"
	Rollbackable RecoveryClass = "ROLLBACKABLE"
	Manual       RecoveryClass = "MANUAL"
)

type Goal struct {
	GoalID         string         `json:"goalId"`
	UserID         string         `json:"userId"`
	ConversationID string         `json:"conversationId,omitempty"`
	Intent         string         `json:"intent"`
	TargetType     string         `json:"targetType"`
	HostIDs        []string       `json:"hostIds,omitempty"`
	Resource       string         `json:"resource,omitempty"`
	DesiredState   string         `json:"desiredState,omitempty"`
	Constraints    map[string]any `json:"constraints,omitempty"`
	Risk           string         `json:"risk,omitempty"`
	CreatedAt      time.Time      `json:"createdAt"`
}

type Step struct {
	StepID       string         `json:"stepId"`
	Module       string         `json:"module"`
	Tool         string         `json:"tool"`
	Action       string         `json:"action"`
	TargetHostID string         `json:"targetHostId,omitempty"`
	Arguments    map[string]any `json:"arguments,omitempty"`
	// VerificationArguments are sent only to the separately validated,
	// read-only verifier. A nil value preserves legacy persisted-plan behavior;
	// an explicit empty object remains distinct from nil.
	VerificationArguments map[string]any `json:"verificationArguments"`
	ReadOnly              bool           `json:"readOnly"`
	Destructive           bool           `json:"destructive"`
	Dependencies          []string       `json:"dependencies,omitempty"`
	Verification          string         `json:"verification,omitempty"`
	RollbackHint          string         `json:"rollbackHint,omitempty"`
	TaskBacked            bool           `json:"taskBacked"`
	Status                string         `json:"status"`
	Evidence              EvidenceClass  `json:"evidence"`
	TaskID                string         `json:"taskId,omitempty"`
	ErrorCode             string         `json:"errorCode,omitempty"`
	ErrorMessage          string         `json:"errorMessage,omitempty"`
	Recovery              RecoveryClass  `json:"recovery,omitempty"`
	Result                any            `json:"result,omitempty"`
	// The step token is persisted inside the server-owned plan payload so a
	// plan created by one HTTP request can be executed by a later request.
	// publicPlan clears it before returning a response; it must never cross the
	// API boundary.
	ConfirmationToken string `json:"confirmationToken,omitempty"`
}

type OpsReport struct {
	Observed []string `json:"observed,omitempty"`
	Inferred []string `json:"inferred,omitempty"`
	Unknown  []string `json:"unknown,omitempty"`
	Errors   []string `json:"errors,omitempty"`
}

type Plan struct {
	PlanID            string     `json:"planId"`
	Goal              Goal       `json:"goal"`
	Version           int        `json:"version"`
	Digest            string     `json:"digest"`
	State             State      `json:"state"`
	Steps             []Step     `json:"steps"`
	ConfirmationToken string     `json:"confirmationToken,omitempty"`
	ExpiresAt         time.Time  `json:"expiresAt"`
	ConfirmedAt       *time.Time `json:"confirmedAt,omitempty"`
	CreatedAt         time.Time  `json:"createdAt"`
	UpdatedAt         time.Time  `json:"updatedAt"`
	Report            OpsReport  `json:"report"`
}

func (p Plan) HasWrite() bool {
	for _, step := range p.Steps {
		if !step.ReadOnly {
			return true
		}
	}
	return false
}

func (p Plan) Terminal() bool {
	switch p.State {
	case Success, PartialSuccess, Failed, Canceled, Expired:
		return true
	default:
		return false
	}
}
