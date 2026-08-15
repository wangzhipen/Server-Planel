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

type Task struct {
	ID, UserID, SourceType, SourceHostID, SourcePath, DestinationType, DestinationHostID, DestinationPath, Checksum string
	Size, Transferred                                                                                               int64
	Status                                                                                                          Status
	CreatedAt, UpdatedAt                                                                                            time.Time
}

func (t Task) Terminal() bool {
	return t.Status == Success || t.Status == Failed || t.Status == Cancelled
}
