// Package alerts owns server-side alert rules, lifecycle state, and history.
package alerts

import "time"

type State string

const (
	Pending  State = "pending"
	Firing   State = "firing"
	Resolved State = "resolved"
)

type Rule struct {
	ID, Name, HostID, Metric, Operator string
	Threshold                          float64
	Severity                           string
	DurationSeconds                    int
	RecoveryDurationSeconds            int
	CooldownSeconds                    int
	ChannelID                          string
	Enabled                            bool
	CreatedAt, UpdatedAt               time.Time
}

type Instance struct {
	ID, RuleID, HostID, MountPoint string
	State                          State
	HostName, HostAddress          string
	RuleName, Metric, Operator     string
	Threshold, CurrentValue        float64
	PeakValue                      float64
	Severity                       string
	FirstObservedAt, FiredAt       time.Time
	LastObservedAt                 time.Time
	NormalObservedAt               time.Time
	ResolvedAt                     time.Time
	ResolvedReason                 string
	CreatedAt, UpdatedAt           time.Time
}

type Event struct {
	ID         int64
	InstanceID string
	Type       State
	Message    string
	OccurredAt time.Time
	CreatedAt  time.Time
}

type Filter struct {
	HostID, State, Severity string
	Limit, Offset           int
}

type RuleInput struct {
	Name, HostID, Metric, Operator string
	Threshold                      float64
	Severity                       string
	DurationSeconds                int
	RecoveryDurationSeconds        int
	CooldownSeconds                int
	ChannelID                      string
	Enabled                        bool
}
