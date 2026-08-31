// Package taskcenter provides the durable, permission-aware task lifecycle
// shared by transfers, software deployments, host operations, and batches.
package taskcenter

import (
	"encoding/json"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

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
	SourceDocker     Source = "docker"
	SourceBatch      Source = "batch"
	SourceAutomation Source = "automation"
	SourceDatabase   Source = "database"
	SourceBackup     Source = "backup"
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

// OperationSource is the durable, closed request vocabulary used to replay a
// Host Operations task. It deliberately contains no shell command or secret.
type OperationSource struct {
	HostID  string                    `json:"hostId"`
	Request protocol.OperationRequest `json:"request"`
}

type DockerSource struct {
	HostID     string                 `json:"hostId"`
	AccessMode string                 `json:"accessMode,omitempty"`
	Request    protocol.DockerRequest `json:"request"`
}

// BackupSource is the closed, secret-free task payload used by V8.8 backup
// and restore work. Paths are validated by Backup Center before persistence;
// no command, credential or dump content is stored here.
type BackupSource struct {
	Operation      string `json:"operation"`
	SourceID       string `json:"sourceId,omitempty"`
	ArtifactID     string `json:"artifactId,omitempty"`
	HostID         string `json:"hostId,omitempty"`
	TargetPath     string `json:"targetPath,omitempty"`
	TargetDatabase string `json:"targetDatabase,omitempty"`
}

func EncodeBackupSource(source BackupSource) string {
	payload, _ := json.Marshal(source)
	return string(payload)
}

func DecodeBackupSource(value string) (BackupSource, error) {
	var payload BackupSource
	if err := json.Unmarshal([]byte(value), &payload); err != nil || (payload.Operation != "backup" && payload.Operation != "restore" && payload.Operation != "verify") {
		return BackupSource{}, ErrInvalidTask
	}
	if payload.Operation == "backup" && payload.SourceID == "" || (payload.Operation == "restore" || payload.Operation == "verify") && payload.ArtifactID == "" {
		return BackupSource{}, ErrInvalidTask
	}
	return payload, nil
}

func EncodeDockerSource(hostID string, request protocol.DockerRequest) string {
	return EncodeDockerSourceWithMode(hostID, "", request)
}

func EncodeDockerSourceWithMode(hostID, accessMode string, request protocol.DockerRequest) string {
	payload, _ := json.Marshal(DockerSource{HostID: hostID, AccessMode: accessMode, Request: request})
	return string(payload)
}

func DecodeDockerSource(value string) (DockerSource, error) {
	var payload DockerSource
	if err := json.Unmarshal([]byte(value), &payload); err != nil || payload.HostID == "" || payload.Request.Action == "" || payload.AccessMode != "" && payload.AccessMode != "agent" && payload.AccessMode != "ssh" {
		return DockerSource{}, ErrInvalidTask
	}
	return payload, nil
}

func EncodeOperationSource(hostID string, request protocol.OperationRequest) string {
	// Operation requests are also persisted as the task source. Keep the
	// durable copy useful for auditing/retry while applying the same secret
	// guard used for task logs to free-form-looking structured fields.
	request.Command = redact(request.Command)
	request.Proxy = redact(request.Proxy)
	payload, _ := json.Marshal(OperationSource{HostID: hostID, Request: request})
	return string(payload)
}

func DecodeOperationSource(value string) (OperationSource, error) {
	var payload OperationSource
	if err := json.Unmarshal([]byte(value), &payload); err != nil {
		return OperationSource{}, err
	}
	if payload.HostID == "" || payload.Request.Area == "" || payload.Request.Action == "" {
		return OperationSource{}, ErrInvalidTask
	}
	return payload, nil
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
