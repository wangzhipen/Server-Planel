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
)

type Task struct {
	ID                string    `json:"id"`
	UserID            string    `json:"userId"`
	DeploymentID      string    `json:"deploymentId"`
	DeploymentName    string    `json:"deploymentName"`
	HostID            string    `json:"hostId"`
	Manifest          Manifest  `json:"-"`
	Status            Status    `json:"status"`
	Phase             string    `json:"phase"`
	Progress          int       `json:"progress"`
	Error             string    `json:"error,omitempty"`
	RollbackAvailable bool      `json:"rollbackAvailable"`
	CreatedAt         time.Time `json:"createdAt"`
	UpdatedAt         time.Time `json:"updatedAt"`
}

type Log struct {
	ID        string    `json:"id"`
	Phase     string    `json:"phase"`
	Message   string    `json:"message"`
	Level     string    `json:"level"`
	CreatedAt time.Time `json:"createdAt"`
}
