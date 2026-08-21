// Package logcenter provides a secret-free, searchable system log stream.
package logcenter

import "time"

type Entry struct {
	ID        string    `json:"id"`
	Source    string    `json:"source"`
	Level     string    `json:"level"`
	UserID    string    `json:"userId,omitempty"`
	HostID    string    `json:"hostId,omitempty"`
	TaskID    string    `json:"taskId,omitempty"`
	Message   string    `json:"message"`
	CreatedAt time.Time `json:"createdAt"`
}

type Filter struct {
	UserID, HostID, Source, Level, Query string
	HostIDs                              []string
	From, To                             time.Time
	Limit, Offset                        int
}
