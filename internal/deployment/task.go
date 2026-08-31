package deployment

import "time"

type Status string

const (
	Pending     Status = "pending"
	Checking    Status = "checking"
	Installing  Status = "installing"
	Deploying   Status = "deploying"
	HealthCheck Status = "health_check"
	Completed   Status = "completed"
	Failed      Status = "failed"
	Rollback    Status = "rollback"
	Cancelled   Status = "cancelled"
)

const (
	RecoveryRecoverable      = "recoverable"
	RecoveryRollbackRequired = "rollback_required"
	RecoveryFailed           = "failed"
)

type Task struct {
	ID                    string         `json:"id"`
	UserID                string         `json:"userId"`
	DeploymentID          string         `json:"deploymentId"`
	DeploymentName        string         `json:"deploymentName"`
	ApplicationInstanceID string         `json:"applicationInstanceId,omitempty"`
	HostID                string         `json:"hostId"`
	Manifest              Manifest       `json:"-"`
	Status                Status         `json:"status"`
	Phase                 string         `json:"phase"`
	Progress              int            `json:"progress"`
	Error                 string         `json:"error,omitempty"`
	RollbackAvailable     bool           `json:"rollbackAvailable"`
	RecoveryState         string         `json:"recoveryState"`
	RetryOf               string         `json:"retryOf,omitempty"`
	Attempt               int            `json:"attempt"`
	PreState              PreState       `json:"preState"`
	AppliedSteps          []AppliedStep  `json:"appliedSteps"`
	RollbackSteps         []RollbackStep `json:"rollbackSteps"`
	CreatedAt             time.Time      `json:"createdAt"`
	UpdatedAt             time.Time      `json:"updatedAt"`
}

type Log struct {
	ID        string    `json:"id"`
	Phase     string    `json:"phase"`
	Message   string    `json:"message"`
	Level     string    `json:"level"`
	CreatedAt time.Time `json:"createdAt"`
}
