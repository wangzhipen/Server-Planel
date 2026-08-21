// Package taskcenter provides the durable, permission-aware task lifecycle
// shared by transfers, software deployments, host operations, and batches.
package taskcenter

import "time"

type Status string

const (
	Queued    Status = "queued"
	Running   Status = "running"
	Paused    Status = "paused"
	Success   Status = "success"
	Failed    Status = "failed"
	Cancelled Status = "cancelled"
)

type Source string

const (
	SourceTransfer   Source = "transfer"
	SourceSoftware   Source = "software"
	SourceOperations Source = "operations"
	SourceBatch      Source = "batch"
)

type Task struct {
	ID              string    `json:"id"`
	UserID          string    `json:"userId"`
	SourceID        string    `json:"sourceId,omitempty"`
	HostID          string    `json:"hostId,omitempty"`
	Name            string    `json:"name"`
	Message         string    `json:"message,omitempty"`
	ErrorMessage    string    `json:"errorMessage,omitempty"`
	RetryOf         string    `json:"retryOf,omitempty"`
	Source          Source    `json:"source"`
	Status          Status    `json:"status"`
	Progress        int       `json:"progress"`
	Attempt         int       `json:"attempt"`
	CancelRequested bool      `json:"cancelRequested"`
	CreatedAt       time.Time `json:"createdAt"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	FinishedAt      time.Time `json:"finishedAt,omitempty"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

type Log struct {
	Sequence  int       `json:"sequence"`
	Stream    string    `json:"stream"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"createdAt"`
}

type Filter struct {
	UserID, HostID string
	HostIDs        []string
	Source         Source
	Status         Status
	Limit, Offset  int
}

func (t Task) Terminal() bool {
	return t.Status == Success || t.Status == Failed || t.Status == Cancelled
}

func validStatus(status Status) bool {
	switch status {
	case Queued, Running, Paused, Success, Failed, Cancelled:
		return true
	default:
		return false
	}
}

func validTransition(from, to Status) bool {
	if from == to {
		return true
	}
	switch from {
	case Queued:
		return to == Running || to == Failed || to == Cancelled
	case Running:
		return to == Paused || to == Success || to == Failed || to == Cancelled
	case Paused:
		return to == Running || to == Failed || to == Cancelled
	case Failed, Cancelled:
		return false
	default:
		return false
	}
}
