package software

import "time"

type Status string

const (
	Pending   Status = "pending"
	Running   Status = "running"
	Success   Status = "success"
	Failed    Status = "failed"
	Cancelled Status = "cancelled"
)

type Task struct {
	ID, UserID, HostID, HostName, HostAddress string
	Operation, Software, Version              string
	TargetDir                                 string
	Status                                    Status
	Phase                                     string
	Progress                                  int
	Attempt                                   int
	CancelRequested                           bool
	ExitCode                                  *int
	ErrorCode, ErrorMessage, Message          string
	CreatedAt, StartedAt, FinishedAt          time.Time
}

type Log struct {
	Sequence  int       `json:"sequence"`
	Stream    string    `json:"stream"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"createdAt"`
}

type Event struct {
	Type      string    `json:"eventType"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"createdAt"`
}

type Filter struct {
	UserID, HostID string
	Status         Status
	Limit, Offset  int
}

func (t Task) Terminal() bool {
	return t.Status == Success || t.Status == Failed || t.Status == Cancelled
}
