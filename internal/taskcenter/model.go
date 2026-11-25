// Package taskcenter provides the durable, permission-aware task lifecycle
// shared by transfers, software deployments, host operations, and batches.
package taskcenter

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

type Status string

const (
	Queued      Status = "queued"
	Running     Status = "running"
	Paused      Status = "paused"
	Cancelling  Status = "cancelling"
	Success     Status = "success"
	Failed      Status = "failed"
	Cancelled   Status = "cancelled"
	Interrupted Status = "interrupted"
)

type Source string

const (
	SourceTransfer   Source = "transfer"
	SourceSoftware   Source = "software"
	SourceOperations Source = "operations"
	SourceDocker     Source = "docker"
	SourceBatch      Source = "batch"
	SourceDatabase   Source = "database"
	SourceBackup     Source = "backup"
	SourceDeployment Source = "deployment"
	SourceVMLab      Source = "vmlab"
	SourceSecurity   Source = "security"
	SourceK8s        Source = "k8s"
	SourceRunbook    Source = "runbook"
	SourceFiles      Source = "files"
	SourceBlueprint  Source = "blueprint"
	SourceDrill      Source = "drill"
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
	Priority        int       `json:"priority"`
	DependsOn       string    `json:"dependsOn,omitempty"`
	TimeoutSeconds  int       `json:"timeoutSeconds,omitempty"`
	CancelRequested bool      `json:"cancelRequested"`
	LeaseOwner      string    `json:"-"`
	LeaseExpiresAt  time.Time `json:"-"`
	RunAfter        time.Time `json:"runAfter,omitempty"`
	CreatedAt       time.Time `json:"createdAt"`
	StartedAt       time.Time `json:"startedAt,omitempty"`
	FinishedAt      time.Time `json:"finishedAt,omitempty"`
	UpdatedAt       time.Time `json:"updatedAt"`
}

type ConcurrencyPolicy struct {
	MaxGlobal    int            `json:"maxGlobal"`
	MaxPerHost   int            `json:"maxPerHost"`
	MaxPerSource map[string]int `json:"maxPerSource"`
}

type ConcurrencyStats struct {
	Policy         ConcurrencyPolicy `json:"policy"`
	ActiveGlobal   int               `json:"activeGlobal"`
	WaitingCount   int               `json:"waitingCount"`
	ActiveByHost   map[string]int    `json:"activeByHost"`
	ActiveBySource map[string]int    `json:"activeBySource"`
}

type ScheduleUpdate struct {
	Priority       *int       `json:"priority,omitempty"`
	RunAfter       *time.Time `json:"runAfter,omitempty"`
	DependsOn      *string    `json:"dependsOn,omitempty"`
	TimeoutSeconds *int       `json:"timeoutSeconds,omitempty"`
}

type Stage struct {
	TaskID     string    `json:"taskId"`
	Sequence   int       `json:"sequence"`
	Name       string    `json:"name"`
	Status     string    `json:"status"`
	Progress   int       `json:"progress"`
	Message    string    `json:"message,omitempty"`
	StartedAt  time.Time `json:"startedAt,omitempty"`
	FinishedAt time.Time `json:"finishedAt,omitempty"`
}

// LifecycleEvent is the small, secret-free task notification sent to the
// process event bus. Consumers fetch the authoritative task through the V8
// API instead of receiving a duplicated full record over SSE.
type LifecycleEvent struct {
	UserID   string
	TaskID   string
	HostID   string
	Source   Source
	Status   Status
	Progress int
	Created  bool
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
	BackupJobID    string `json:"backupJobId,omitempty"`
	SourceID       string `json:"sourceId,omitempty"`
	ArtifactID     string `json:"artifactId,omitempty"`
	HostID         string `json:"hostId,omitempty"`
	StorageID      string `json:"storageId,omitempty"`
	RestoreJobID   string `json:"restoreJobId,omitempty"`
	TargetPath     string `json:"targetPath,omitempty"`
	TargetDatabase string `json:"targetDatabase,omitempty"`
}

func EncodeBackupSource(source BackupSource) string {
	payload, _ := json.Marshal(source)
	return string(payload)
}

func DecodeBackupSource(value string) (BackupSource, error) {
	var payload BackupSource
	if err := json.Unmarshal([]byte(value), &payload); err != nil || (payload.Operation != "backup" && payload.Operation != "restore" && payload.Operation != "verify" && payload.Operation != "rollback") {
		return BackupSource{}, ErrInvalidTask
	}
	if payload.Operation == "backup" && payload.SourceID == "" || (payload.Operation == "restore" || payload.Operation == "verify") && payload.ArtifactID == "" || payload.Operation == "rollback" && payload.RestoreJobID == "" {
		return BackupSource{}, ErrInvalidTask
	}
	return payload, nil
}

func EncodeDockerSource(hostID string, request protocol.DockerRequest) string {
	return EncodeDockerSourceWithMode(hostID, "", request)
}

func EncodeDockerSourceWithMode(hostID, accessMode string, request protocol.DockerRequest) string {
	// Container environment values often hold passwords. Only the names are
	// kept; the NUL marker makes a retry fail validation instead of starting
	// a container with placeholder values.
	if len(request.Env) > 0 {
		redacted := make([]string, 0, len(request.Env))
		for _, item := range request.Env {
			key, _, _ := strings.Cut(item, "=")
			redacted = append(redacted, key+"=\x00redacted")
		}
		request.Env = redacted
	}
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
	Query          string
	Since          time.Time
	Until          time.Time
	ActiveOnly     bool
	RetryOf        string
	Limit, Offset  int
}

type SummaryBucket struct {
	Key   string `json:"key"`
	Count int    `json:"count"`
}

type Summary struct {
	Total             int             `json:"total"`
	Active            int             `json:"active"`
	Queued            int             `json:"queued"`
	Running           int             `json:"running"`
	Paused            int             `json:"paused"`
	Cancelling        int             `json:"cancelling"`
	Success           int             `json:"success"`
	Failed            int             `json:"failed"`
	Cancelled         int             `json:"cancelled"`
	Interrupted       int             `json:"interrupted"`
	Failed24h         int             `json:"failed24h"`
	Completed24h      int             `json:"completed24h"`
	SuccessRate       float64         `json:"successRate"`
	AvgDurationMs     int64           `json:"avgDurationMs"`
	P95DurationMs     int64           `json:"p95DurationMs"`
	TopFailingSources []SummaryBucket `json:"topFailingSources"`
	TopFailingHosts   []SummaryBucket `json:"topFailingHosts"`
}

// RetentionPolicy is explicit and opt-in. A zero KeepFor is rejected by the
// service so completed work is never silently deleted by a default worker.
type RetentionPolicy struct {
	KeepFor   time.Duration
	BatchSize int
	DryRun    bool
}

type RetentionReport struct {
	Cutoff     time.Time `json:"cutoff"`
	Candidates int       `json:"candidates"`
	Deleted    int       `json:"deleted"`
}

func (t Task) Terminal() bool {
	return t.Status == Success || t.Status == Failed || t.Status == Cancelled || t.Status == Interrupted
}

func validStatus(status Status) bool {
	switch status {
	case Queued, Running, Paused, Cancelling, Success, Failed, Cancelled, Interrupted:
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
		return to == Running || to == Failed || to == Cancelled || to == Interrupted
	case Running:
		return to == Paused || to == Success || to == Failed || to == Cancelling || to == Interrupted
	case Paused:
		return to == Running || to == Failed || to == Cancelling || to == Cancelled || to == Interrupted
	case Cancelling:
		return to == Success || to == Cancelled || to == Failed || to == Interrupted
	case Failed, Cancelled, Interrupted:
		return false
	default:
		return false
	}
}

// CanTransition is the public task state-machine guard. Callers must use it
// before asking the store to persist a lifecycle change; stores repeat the
// check to protect against stale concurrent writers.
func CanTransition(from, to Status) bool {
	return validStatus(from) && validStatus(to) && validTransition(from, to)
}
