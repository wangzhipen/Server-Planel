// Package healthcheck evaluates a Host's read-only monitoring sample into a
// persisted health score. It never executes a mutating command.
package healthcheck

import "time"

type Status string

const (
	Normal   Status = "normal"
	Warning  Status = "warning"
	Critical Status = "critical"
)

type Item struct {
	Metric  string  `json:"metric"`
	Value   float64 `json:"value"`
	Status  Status  `json:"status"`
	Message string  `json:"message"`
}

type Check struct {
	ID, UserID, HostID string
	Score              int
	Status             Status
	CreatedAt          time.Time
	Items              []Item
}
