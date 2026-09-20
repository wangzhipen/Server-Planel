package software

import (
	"strings"
	"time"
)

type Status string

const (
	Pending   Status = "pending"
	Running   Status = "running"
	Success   Status = "success"
	Failed    Status = "failed"
	Cancelled Status = "cancelled"
)

// Workflow stages are persisted in Task.Phase and are shared by UI, AI and
// Task Center. A stage is descriptive; terminal Status remains authoritative.
type Stage string

const (
	StageQueued                Stage = "queued"
	StagePreflight             Stage = "preflight"
	StageResolvingDependencies Stage = "resolving_dependencies"
	StageDownloading           Stage = "downloading"
	StageVerifyingArtifact     Stage = "verifying_artifact"
	StageTransferring          Stage = "transferring"
	StageVerifyingTransfer     Stage = "verifying_transfer"
	StageInstalling            Stage = "installing"
	StageConfiguring           Stage = "configuring"
	StageStarting              Stage = "starting"
	StageHealthCheck           Stage = "health_check"
	StageVerifyingRuntime      Stage = "verifying_runtime"
	StageSuccess               Stage = "success"
	StageFailed                Stage = "failed"
	StageCanceled              Stage = "canceled"
	StageCancelPending         Stage = "cancel_pending"
)

var workflowOrder = []Stage{StageQueued, StagePreflight, StageResolvingDependencies, StageDownloading, StageVerifyingArtifact, StageTransferring, StageVerifyingTransfer, StageInstalling, StageConfiguring, StageStarting, StageHealthCheck, StageVerifyingRuntime, StageSuccess}

func ValidStage(value string) bool {
	for _, stage := range workflowOrder {
		if string(stage) == strings.ToLower(strings.TrimSpace(value)) {
			return true
		}
	}
	return strings.EqualFold(value, string(StageFailed)) || strings.EqualFold(value, string(StageCanceled)) || strings.EqualFold(value, string(StageCancelPending))
}

func StageTransitionAllowed(from, to string) bool {
	from, to = strings.ToLower(strings.TrimSpace(from)), strings.ToLower(strings.TrimSpace(to))
	if from == to {
		return true
	}
	if to == string(StageFailed) || to == string(StageCancelPending) || to == string(StageCanceled) {
		return true
	}
	for index, stage := range workflowOrder {
		if string(stage) == from {
			if index+1 < len(workflowOrder) && string(workflowOrder[index+1]) == to {
				return true
			}
			return false
		}
	}
	return from == "running" && to == string(StagePreflight)
}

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
