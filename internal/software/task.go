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
	ID              string    `json:"id"`
	UserID          string    `json:"userId"`
	HostID          string    `json:"hostId"`
	HostName        string    `json:"hostName"`
	HostAddress     string    `json:"hostAddress"`
	Operation       string    `json:"operation"`
	Software        string    `json:"softwareId"`
	Version         string    `json:"version"`
	TargetDir       string    `json:"targetDir"`
	Status          Status    `json:"status"`
	Phase           string    `json:"phase"`
	Progress        int       `json:"progress"`
	Attempt         int       `json:"attempt"`
	CancelRequested bool      `json:"cancelRequested"`
	ExitCode        *int      `json:"exitCode,omitempty"`
	ErrorCode       string    `json:"errorCode,omitempty"`
	ErrorMessage    string    `json:"errorMessage,omitempty"`
	Message         string    `json:"message,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
	StartedAt       time.Time `json:"startedAt"`
	FinishedAt      time.Time `json:"finishedAt"`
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
