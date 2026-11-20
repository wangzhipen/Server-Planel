// Package transfer owns server-controlled, resumable Agent transfer lifecycle state.
package transfer

import "time"

type Status string

const (
	Queued      Status = "queued"
	Running     Status = "running"
	Paused      Status = "paused"
	Interrupted Status = "interrupted"
	Success     Status = "success"
	Failed      Status = "failed"
	Cancelled   Status = "cancelled"
)

// Task is returned to the browser as-is, so every field carries the
// camelCase name the transfers page reads.
type Task struct {
	ID                string `json:"id"`
	UserID            string `json:"userId"`
	SourceType        string `json:"sourceType"`
	SourceHostID      string `json:"sourceHostId"`
	SourcePath        string `json:"sourcePath"`
	DestinationType   string `json:"destinationType"`
	DestinationHostID string `json:"destinationHostId"`
	DestinationPath   string `json:"destinationPath"`
	Checksum          string `json:"checksum"`
	Size              int64  `json:"size"`
	Transferred       int64  `json:"transferred"`
	Status            Status `json:"status"`
	// Error is why the transfer last stopped, in the Agent's words.
	Error     string    `json:"error,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

func (t Task) Terminal() bool {
	return t.Status == Success || t.Status == Failed || t.Status == Cancelled
}
