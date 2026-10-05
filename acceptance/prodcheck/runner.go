// Package prodcheck defines an adapter-driven production acceptance contract.
// It contains no HTTP, WebSocket, SSH, browser, or credential transport. A run
// without an explicitly supplied Driver is an offline plan and cannot connect
// to any environment.
package prodcheck

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"regexp"
	"strings"
	"time"
	"unicode"
)

type Module string

const (
	ModuleAuth             Module = "auth-session"
	ModuleHostsCredentials Module = "hosts-credentials"
	ModuleTerminal         Module = "terminal"
	ModuleFiles            Module = "files"
	ModuleDocker           Module = "docker"
	ModuleTunnel           Module = "tunnel"
	ModuleMonitoring       Module = "monitoring"
	ModuleTasks            Module = "tasks"
	ModuleTransfers        Module = "transfers"
	ModuleSoftware         Module = "software"
	ModuleAI               Module = "ai"
)

type Assertion string

const (
	AssertionSessionLifecycle  Assertion = "session-lifecycle"
	AssertionHostOwnership     Assertion = "host-and-credential-owner"
	AssertionForbidden         Assertion = "non-disclosing-forbidden"
	AssertionTerminalRoundTrip Assertion = "terminal-round-trip"
	AssertionFileIntegrity     Assertion = "file-content-and-hash"
	AssertionDockerLifecycle   Assertion = "owned-container-lifecycle"
	AssertionTunnelIdentity    Assertion = "tunnel-route-and-target"
	AssertionMonitoringSample  Assertion = "current-sample-time-and-units"
	AssertionTaskOwnership     Assertion = "task-owner-and-terminal"
	AssertionTransferHash      Assertion = "transfer-terminal-and-hash"
	AssertionSoftwareVersion   Assertion = "requested-version-health"
	AssertionAIToolIdentity    Assertion = "readonly-tool-host-fact"
)

type Case struct {
	ID               string    `json:"id"`
	Module           Module    `json:"module"`
	Operation        string    `json:"operation"`
	Assertion        Assertion `json:"assertion"`
	RequiresHost     bool      `json:"requiresHost"`
	RequiresTask     bool      `json:"requiresTask"`
	ResourceName     string    `json:"resourceName,omitempty"`
	RequestedVersion string    `json:"requestedVersion,omitempty"`
}

var moduleCases = map[Module][]Case{
	ModuleAuth: {{ID: "auth.session.lifecycle", Module: ModuleAuth, Operation: "login-logout-relogin", Assertion: AssertionSessionLifecycle}},
	ModuleHostsCredentials: {
		{ID: "hosts.credentials.owned-host", Module: ModuleHostsCredentials, Operation: "read-host-and-credential-metadata", Assertion: AssertionHostOwnership, RequiresHost: true},
		{ID: "hosts.credentials.forbidden-other-user", Module: ModuleHostsCredentials, Operation: "read-unshared-host-as-second-user", Assertion: AssertionForbidden, RequiresHost: true},
	},
	ModuleTerminal:   {{ID: "terminal.input-output-resize-reconnect", Module: ModuleTerminal, Operation: "fixed-identity-echo-and-reconnect", Assertion: AssertionTerminalRoundTrip, RequiresHost: true}},
	ModuleFiles:      {{ID: "files.upload-edit-download", Module: ModuleFiles, Operation: "owned-directory-content-hash-roundtrip", Assertion: AssertionFileIntegrity, RequiresHost: true, ResourceName: "sp-accept-file"}},
	ModuleDocker:     {{ID: "docker.isolated-lifecycle", Module: ModuleDocker, Operation: "owned-container-create-logs-stop-start-restart-remove", Assertion: AssertionDockerLifecycle, RequiresHost: true, RequiresTask: true, ResourceName: "sp-accept-container"}},
	ModuleTunnel:     {{ID: "tunnel.route-target-reconnect", Module: ModuleTunnel, Operation: "open-through-configured-tunnel-and-reconnect", Assertion: AssertionTunnelIdentity, RequiresHost: true}},
	ModuleMonitoring: {{ID: "monitoring.current-and-history", Module: ModuleMonitoring, Operation: "read-current-and-history-samples", Assertion: AssertionMonitoringSample, RequiresHost: true}},
	ModuleTasks:      {{ID: "tasks.progress-terminal-owner", Module: ModuleTasks, Operation: "observe-owned-task-through-terminal-state", Assertion: AssertionTaskOwnership, RequiresTask: true}},
	ModuleTransfers:  {{ID: "transfers.content-and-terminal", Module: ModuleTransfers, Operation: "transfer-owned-file-and-verify-sha256", Assertion: AssertionTransferHash, RequiresHost: true, RequiresTask: true, ResourceName: "sp-accept-transfer"}},
	ModuleSoftware:   {{ID: "software.requested-version-install-health", Module: ModuleSoftware, Operation: "install-exact-version-and-health-check", Assertion: AssertionSoftwareVersion, RequiresHost: true, RequiresTask: true, ResourceName: "sp-accept-software"}},
	ModuleAI:         {{ID: "ai.readonly-tool-host-context", Module: ModuleAI, Operation: "readonly-tool-query-with-current-host-context", Assertion: AssertionAIToolIdentity, RequiresHost: true}},
}

var moduleOrder = []Module{ModuleAuth, ModuleHostsCredentials, ModuleTerminal, ModuleFiles, ModuleDocker, ModuleTunnel, ModuleMonitoring, ModuleTasks, ModuleTransfers, ModuleSoftware, ModuleAI}

// BuildPlan returns only cases for explicitly selected modules. An empty list
// is rejected to prevent a typo or omitted flag from silently selecting all.
func BuildPlan(selected []Module) ([]Case, error) {
	if len(selected) == 0 {
		return nil, errors.New("select at least one acceptance module")
	}
	chosen := make(map[Module]bool, len(selected))
	for _, module := range selected {
		if _, ok := moduleCases[module]; !ok {
			return nil, fmt.Errorf("unknown acceptance module %q", module)
		}
		chosen[module] = true
	}
	var plan []Case
	for _, module := range moduleOrder {
		if chosen[module] {
			plan = append(plan, moduleCases[module]...)
		}
	}
	return plan, nil
}

// ParseModules parses a comma-separated explicit module list.
func ParseModules(value string) ([]Module, error) {
	var modules []Module
	for _, item := range strings.Split(value, ",") {
		item = strings.TrimSpace(item)
		if item == "" {
			continue
		}
		modules = append(modules, Module(item))
	}
	if len(modules) == 0 {
		return nil, errors.New("select modules with a non-empty comma-separated list")
	}
	return modules, nil
}

type Status string

const (
	StatusPass       Status = "PASS"
	StatusFail       Status = "FAIL"
	StatusTimeout    Status = "TIMEOUT"
	StatusBlocked    Status = "BLOCKED"
	StatusUnverified Status = "UNVERIFIED"
)

type RunOptions struct {
	RunID                   string    `json:"runId"`
	SourceCommit            string    `json:"sourceCommit,omitempty"`
	RuntimeCommit           string    `json:"runtimeCommit,omitempty"`
	RuntimeVersion          string    `json:"runtimeVersion,omitempty"`
	ActorUserID             string    `json:"actorUserId,omitempty"`
	HostID                  string    `json:"hostId,omitempty"`
	OtherUserID             string    `json:"otherUserId,omitempty"`
	TunnelRouteID           string    `json:"tunnelRouteId,omitempty"`
	ExpectedTerminalMarker  string    `json:"expectedTerminalMarker,omitempty"`
	ExpectedSoftwareVersion string    `json:"expectedSoftwareVersion,omitempty"`
	Modules                 []Module  `json:"modules"`
	StartedAt               time.Time `json:"startedAt"`
}

type Observation struct {
	RuntimeCommit          string                `json:"runtimeCommit,omitempty"`
	RuntimeVersion         string                `json:"runtimeVersion,omitempty"`
	HostID                 string                `json:"hostId,omitempty"`
	TargetHostID           string                `json:"targetHostId,omitempty"`
	OwnerUserID            string                `json:"ownerUserId,omitempty"`
	CredentialOwnerUserID  string                `json:"credentialOwnerUserId,omitempty"`
	HostAccessAllowed      bool                  `json:"hostAccessAllowed,omitempty"`
	CredentialMetadataOnly bool                  `json:"credentialMetadataOnly,omitempty"`
	TaskOwnerUserID        string                `json:"taskOwnerUserId,omitempty"`
	TaskID                 string                `json:"taskId,omitempty"`
	TaskStatus             string                `json:"taskStatus,omitempty"`
	ForbiddenHTTPStatus    int                   `json:"forbiddenHttpStatus,omitempty"`
	NoProtectedData        bool                  `json:"noProtectedData,omitempty"`
	Authenticated          bool                  `json:"authenticated,omitempty"`
	LogoutRevoked          bool                  `json:"logoutRevoked,omitempty"`
	ReloginSucceeded       bool                  `json:"reloginSucceeded,omitempty"`
	TerminalInput          string                `json:"terminalInput,omitempty"`
	TerminalOutput         string                `json:"terminalOutput,omitempty"`
	ExitCode               int                   `json:"exitCode,omitempty"`
	ExitCodeObserved       bool                  `json:"exitCodeObserved,omitempty"`
	Resized                bool                  `json:"resized,omitempty"`
	Reconnected            bool                  `json:"reconnected,omitempty"`
	ExpectedFileSHA256     string                `json:"expectedFileSha256,omitempty"`
	DownloadedFileSHA256   string                `json:"downloadedFileSha256,omitempty"`
	FileContentMatches     bool                  `json:"fileContentMatches,omitempty"`
	FileEditPersisted      bool                  `json:"fileEditPersisted,omitempty"`
	Lifecycle              []string              `json:"lifecycle,omitempty"`
	ContainerStateChecks   []ContainerStateCheck `json:"containerStateChecks,omitempty"`
	ContainerRemoved       bool                  `json:"containerRemoved,omitempty"`
	TunnelID               string                `json:"tunnelId,omitempty"`
	TunnelRouteID          string                `json:"tunnelRouteId,omitempty"`
	UsedTunnel             bool                  `json:"usedTunnel,omitempty"`
	DirectFallback         bool                  `json:"directFallback,omitempty"`
	SampleTime             time.Time             `json:"sampleTime,omitempty"`
	MetricUnits            map[string]string     `json:"metricUnits,omitempty"`
	MetricComparisonHostID string                `json:"metricComparisonHostId,omitempty"`
	MetricComparisonPassed bool                  `json:"metricComparisonPassed,omitempty"`
	ExpectedVersion        string                `json:"expectedVersion,omitempty"`
	ActualVersion          string                `json:"actualVersion,omitempty"`
	HealthCheckPassed      bool                  `json:"healthCheckPassed,omitempty"`
	ToolExecuted           bool                  `json:"toolExecuted,omitempty"`
	ToolName               string                `json:"toolName,omitempty"`
	ToolReadOnly           bool                  `json:"toolReadOnly,omitempty"`
	ToolHostID             string                `json:"toolHostId,omitempty"`
	ToolResultHostID       string                `json:"toolResultHostId,omitempty"`
	ToolFactMatched        bool                  `json:"toolFactMatched,omitempty"`
	ToolEvidenceSHA256     string                `json:"toolEvidenceSha256,omitempty"`
	TransferSHA256         string                `json:"transferSha256,omitempty"`
	ExpectedTransferSHA256 string                `json:"expectedTransferSha256,omitempty"`
	Progress               int                   `json:"progress,omitempty"`
	Details                map[string]any        `json:"details,omitempty"`
	Resources              []ResourceRef         `json:"resources,omitempty"`
}

type ContainerStateCheck struct {
	Action        string `json:"action"`
	ObservedState string `json:"observedState"`
}

type TaskObservation struct {
	ID          string `json:"id"`
	Status      string `json:"status"`
	OwnerUserID string `json:"ownerUserId,omitempty"`
	HostID      string `json:"hostId,omitempty"`
	Progress    int    `json:"progress,omitempty"`
}

// Driver is an explicit execution adapter seam. Implementations must use ctx
// for every I/O operation and return promptly after cancellation; Go cannot
// safely terminate an arbitrary non-cooperative adapter call. This package
// intentionally provides no production implementation.
type Driver interface {
	Execute(context.Context, Case, AcceptanceContext) (Observation, error)
	Task(context.Context, string) (TaskObservation, error)
}

// AcceptanceContext binds an operation to the identities selected for one run.
// It contains no passwords, cookies, provider keys, or raw transport address.
type AcceptanceContext struct {
	RunID                   string `json:"runId"`
	ExpectedRuntimeCommit   string `json:"expectedRuntimeCommit"`
	ExpectedRuntimeVersion  string `json:"expectedRuntimeVersion,omitempty"`
	ActorUserID             string `json:"actorUserId,omitempty"`
	OtherUserID             string `json:"otherUserId,omitempty"`
	HostID                  string `json:"hostId,omitempty"`
	ExpectedTunnelRouteID   string `json:"expectedTunnelRouteId,omitempty"`
	ExpectedTerminalMarker  string `json:"expectedTerminalMarker,omitempty"`
	ExpectedSoftwareVersion string `json:"expectedSoftwareVersion,omitempty"`
	ResourceName            string `json:"resourceName,omitempty"`
}

type Cleaner interface {
	Cleanup(context.Context, ResourceRef) error
	Exists(context.Context, ResourceRef) (bool, error)
}

type ResourceRef struct {
	RunID        string `json:"runId"`
	OwnerUserID  string `json:"ownerUserId"`
	Kind         string `json:"kind"`
	ID           string `json:"id"`
	CreatedByRun bool   `json:"createdByRun"`
}

type CaseResult struct {
	CaseID      string        `json:"caseId"`
	Module      Module        `json:"module"`
	Operation   string        `json:"operation"`
	Assertion   Assertion     `json:"assertion"`
	Status      Status        `json:"status"`
	StartedAt   time.Time     `json:"startedAt"`
	FinishedAt  time.Time     `json:"finishedAt"`
	TaskID      string        `json:"taskId,omitempty"`
	TaskStatus  string        `json:"taskStatus,omitempty"`
	Error       string        `json:"error,omitempty"`
	Observation any           `json:"observation,omitempty"`
	Resources   []ResourceRef `json:"resources,omitempty"`
}

type Report struct {
	SchemaVersion string        `json:"schemaVersion"`
	ExecutionMode string        `json:"executionMode"`
	Status        Status        `json:"status"`
	Run           RunOptions    `json:"run"`
	Cases         []CaseResult  `json:"cases"`
	Resources     []ResourceRef `json:"cleanupInventory,omitempty"`
}

type Runner struct {
	StepTimeout  time.Duration
	PollInterval time.Duration
	MaxSampleAge time.Duration
	Now          func() time.Time
}

const (
	defaultStepTimeout  = 3 * time.Minute
	maxStepTimeout      = 15 * time.Minute
	defaultPoll         = 2 * time.Second
	maxPoll             = 30 * time.Second
	defaultSampleAge    = 5 * time.Minute
	maxAllowedSampleAge = 30 * time.Minute
)

func (r Runner) Run(ctx context.Context, options RunOptions, driver Driver) Report {
	started := options.StartedAt
	if started.IsZero() {
		started = r.now()
	}
	options.StartedAt = started
	report := Report{SchemaVersion: "1", ExecutionMode: "offline", Status: StatusUnverified, Run: options}
	plan, err := BuildPlan(options.Modules)
	if err != nil {
		report.Status = StatusFail
		report.Cases = []CaseResult{{CaseID: "plan", Status: StatusFail, Error: err.Error(), StartedAt: started, FinishedAt: r.now()}}
		return report
	}
	if driver == nil {
		for _, c := range plan {
			report.Cases = append(report.Cases, CaseResult{CaseID: c.ID, Module: c.Module, Operation: c.Operation, Assertion: c.Assertion, Status: StatusUnverified, StartedAt: started, FinishedAt: r.now(), Error: "offline plan only; no execution adapter configured"})
		}
		return report
	}
	report.ExecutionMode = "injected-driver"
	report.Status = StatusPass
	if strings.TrimSpace(options.RuntimeCommit) == "" {
		for _, c := range plan {
			report.Cases = append(report.Cases, CaseResult{CaseID: c.ID, Module: c.Module, Operation: c.Operation, Assertion: c.Assertion, Status: StatusBlocked, StartedAt: started, FinishedAt: r.now(), Error: "expected runtime commit is required before an execution adapter can run"})
		}
		report.Status = StatusBlocked
		return report
	}
	for _, c := range plan {
		result := r.runCase(ctx, options, c, driver)
		report.Cases = append(report.Cases, result)
		for _, resource := range result.Resources {
			report.Resources = append(report.Resources, resource)
		}
		if result.Status != StatusPass {
			report.Status = aggregate(report.Status, result.Status)
		}
	}
	return report
}

func (r Runner) runCase(parent context.Context, options RunOptions, c Case, driver Driver) CaseResult {
	started := r.now()
	result := CaseResult{CaseID: c.ID, Module: c.Module, Operation: c.Operation, Assertion: c.Assertion, StartedAt: started, Status: StatusFail}
	if prerequisiteErr := validatePrerequisites(options, c); prerequisiteErr != nil {
		result.Status, result.Error, result.FinishedAt = StatusBlocked, prerequisiteErr.Error(), r.now()
		return result
	}
	if err := parent.Err(); err != nil {
		result.Status, result.Error, result.FinishedAt = executionFailure(parent, err), err.Error(), r.now()
		return result
	}
	timeout := r.StepTimeout
	if timeout <= 0 {
		timeout = defaultStepTimeout
	}
	if timeout > maxStepTimeout {
		timeout = maxStepTimeout
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	execution := AcceptanceContext{RunID: options.RunID, ExpectedRuntimeCommit: options.RuntimeCommit, ExpectedRuntimeVersion: options.RuntimeVersion, ActorUserID: options.ActorUserID, OtherUserID: options.OtherUserID, HostID: options.HostID, ExpectedTunnelRouteID: options.TunnelRouteID, ExpectedTerminalMarker: options.ExpectedTerminalMarker, ExpectedSoftwareVersion: options.ExpectedSoftwareVersion, ResourceName: acceptanceResourceName(c.ResourceName, options.RunID)}
	observation, err := driver.Execute(ctx, c, execution)
	result.Observation = observation
	owned, resourceErr := ownedResources(options.RunID, options.ActorUserID, observation.Resources)
	result.Resources = owned
	if ctx.Err() != nil {
		result.Status, result.Error, result.FinishedAt = executionFailure(ctx, ctx.Err()), ctx.Err().Error(), r.now()
		return result
	}
	if err != nil {
		result.Status, result.Error = executionFailure(ctx, err), err.Error()
		if resourceErr != nil {
			result.Error += "; " + resourceErr.Error()
		}
		result.FinishedAt = r.now()
		return result
	}
	if resourceErr != nil {
		result.Status, result.Error, result.FinishedAt = StatusFail, resourceErr.Error(), r.now()
		return result
	}
	if observation.RuntimeCommit != options.RuntimeCommit || (options.RuntimeVersion != "" && observation.RuntimeVersion != options.RuntimeVersion) {
		result.Error = "observed runtime identity does not match the selected candidate"
	} else if c.RequiresHost && (options.HostID == "" || observation.HostID != options.HostID) {
		result.Error = "observed host identity does not match the selected test host"
	} else if observation.OwnerUserID != "" && options.ActorUserID != "" && observation.OwnerUserID != options.ActorUserID {
		result.Error = "observed resource owner does not match the test actor"
	}
	if result.Error != "" {
		result.Status, result.FinishedAt = StatusFail, r.now()
		return result
	}
	if c.RequiresTask {
		if observation.TaskID == "" {
			result.Status, result.Error, result.FinishedAt = StatusFail, "operation did not return a task id", r.now()
			return result
		}
		result.TaskID = observation.TaskID
		task, status, pollErr := r.waitTask(ctx, driver, observation.TaskID)
		result.TaskStatus = task.Status
		if pollErr != nil {
			result.Status, result.Error, result.FinishedAt = status, pollErr.Error(), r.now()
			return result
		}
		if options.ActorUserID != "" && task.OwnerUserID != options.ActorUserID {
			result.Status, result.Error, result.FinishedAt = StatusFail, "task owner does not match the acceptance actor", r.now()
			return result
		}
		if task.HostID != "" && options.HostID != "" && task.HostID != options.HostID {
			result.Status, result.Error, result.FinishedAt = StatusFail, "task host does not match the selected test host", r.now()
			return result
		}
		if c.RequiresHost && task.HostID != options.HostID {
			result.Status, result.Error, result.FinishedAt = StatusFail, "host-bound task does not identify the selected host", r.now()
			return result
		}
		if task.Status != "success" {
			result.Status, result.Error, result.FinishedAt = StatusFail, "task finished without success", r.now()
			return result
		}
		observation.TaskStatus, observation.TaskOwnerUserID = task.Status, task.OwnerUserID
		result.Observation = observation
	}
	maxSampleAge := r.MaxSampleAge
	if maxSampleAge <= 0 {
		maxSampleAge = defaultSampleAge
	}
	if maxSampleAge > maxAllowedSampleAge {
		maxSampleAge = maxAllowedSampleAge
	}
	if err = validateObservation(c, options, observation, r.now(), maxSampleAge); err != nil {
		result.Status, result.Error = StatusFail, err.Error()
	} else {
		result.Status = StatusPass
	}
	result.FinishedAt = r.now()
	return result
}

func (r Runner) waitTask(ctx context.Context, driver Driver, id string) (TaskObservation, Status, error) {
	interval := r.PollInterval
	if interval <= 0 {
		interval = defaultPoll
	}
	if interval > maxPoll {
		interval = maxPoll
	}
	for {
		task, err := driver.Task(ctx, id)
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return task, StatusTimeout, errors.New("task polling timed out")
			}
			return task, StatusBlocked, ctx.Err()
		}
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return task, StatusTimeout, errors.New("task polling timed out")
			}
			return task, StatusFail, fmt.Errorf("task polling failed: %w", err)
		}
		if task.ID != id {
			return task, StatusFail, errors.New("task response id does not match the submitted task")
		}
		switch task.Status {
		case "success", "failed", "cancelled", "interrupted":
			return task, StatusPass, nil
		case "queued", "running", "paused", "cancelling":
		default:
			return task, StatusFail, fmt.Errorf("unknown task status %q", task.Status)
		}
		timer := time.NewTimer(interval)
		select {
		case <-ctx.Done():
			timer.Stop()
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				return task, StatusTimeout, errors.New("task polling timed out")
			}
			return task, StatusBlocked, ctx.Err()
		case <-timer.C:
		}
	}
}

func ownedResources(runID, actorUserID string, resources []ResourceRef) ([]ResourceRef, error) {
	owned := make([]ResourceRef, 0, len(resources))
	for _, resource := range resources {
		if resource.RunID != runID || !resource.CreatedByRun || resource.ID == "" {
			return owned, errors.New("resource is not proven to belong to this acceptance run")
		}
		if actorUserID == "" || resource.OwnerUserID != actorUserID {
			return owned, errors.New("resource owner does not match the acceptance actor")
		}
		owned = append(owned, resource)
	}
	return owned, nil
}

func validateObservation(c Case, options RunOptions, got Observation, now time.Time, maxSampleAge time.Duration) error {
	switch c.Assertion {
	case AssertionSessionLifecycle:
		if !got.Authenticated || !got.LogoutRevoked || !got.ReloginSucceeded {
			return errors.New("login, logout revocation, and relogin were not all observed")
		}
	case AssertionHostOwnership:
		if options.ActorUserID == "" || !got.HostAccessAllowed || got.CredentialOwnerUserID != options.ActorUserID || !got.CredentialMetadataOnly {
			return errors.New("host authorization, credential owner, or secret-free metadata was not verified")
		}
	case AssertionForbidden:
		if got.ForbiddenHTTPStatus != 403 && got.ForbiddenHTTPStatus != 404 {
			return errors.New("unshared resource did not return a non-disclosing 403 or 404")
		}
		if !got.NoProtectedData {
			return errors.New("protected resource data was returned to the unshared user")
		}
	case AssertionTerminalRoundTrip:
		if got.TerminalInput == "" || got.TerminalOutput == "" || (options.ExpectedTerminalMarker != "" && !strings.Contains(got.TerminalOutput, options.ExpectedTerminalMarker)) || !got.ExitCodeObserved || got.ExitCode != 0 || !got.Resized || !got.Reconnected {
			return errors.New("terminal input/output, exit code, resize, or reconnect evidence is incomplete")
		}
	case AssertionFileIntegrity:
		if !isSHA256(got.ExpectedFileSHA256) || !isSHA256(got.DownloadedFileSHA256) || got.DownloadedFileSHA256 != got.ExpectedFileSHA256 || !got.FileContentMatches || !got.FileEditPersisted {
			return errors.New("file upload/edit/download content or SHA-256 verification failed")
		}
	case AssertionDockerLifecycle:
		if !orderedContains(got.Lifecycle, []string{"created", "logs-read", "stopped", "started", "restarted", "removed"}) || !matchesContainerStateChecks(got.ContainerStateChecks) || !got.ContainerRemoved {
			return errors.New("isolated container lifecycle is incomplete or container remains")
		}
	case AssertionTunnelIdentity:
		if got.TunnelID == "" || got.TunnelRouteID == "" || !got.UsedTunnel || got.DirectFallback || got.TargetHostID != options.HostID || !got.Reconnected {
			return errors.New("operation did not prove the configured tunnel and target host identity")
		}
		if options.TunnelRouteID != "" && got.TunnelRouteID != options.TunnelRouteID {
			return errors.New("observed tunnel route does not match the selected route")
		}
	case AssertionMonitoringSample:
		if got.SampleTime.IsZero() || got.SampleTime.After(now.Add(time.Minute)) || now.Sub(got.SampleTime) > maxSampleAge || len(got.MetricUnits) < 4 {
			return errors.New("monitoring sample time or CPU/memory/disk/network units are missing or invalid")
		}
		if got.MetricComparisonHostID != options.HostID || !got.MetricComparisonPassed {
			return errors.New("monitoring values were not verified against contemporaneous data for the selected host")
		}
		for _, key := range []string{"cpu", "memory", "disk", "network"} {
			if strings.TrimSpace(got.MetricUnits[key]) == "" {
				return fmt.Errorf("monitoring unit for %s is missing", key)
			}
		}
	case AssertionTaskOwnership:
		if c.RequiresTask && got.TaskStatus != "success" {
			return errors.New("task did not reach success")
		}
		if options.ActorUserID != "" && got.TaskOwnerUserID != "" && got.TaskOwnerUserID != options.ActorUserID {
			return errors.New("observed task belongs to another user")
		}
	case AssertionTransferHash:
		if got.TaskStatus != "success" || !isSHA256(got.ExpectedTransferSHA256) || !isSHA256(got.TransferSHA256) || got.TransferSHA256 != got.ExpectedTransferSHA256 || got.Progress != 100 {
			return errors.New("transfer task, progress, or SHA-256 verification failed")
		}
	case AssertionSoftwareVersion:
		want := c.RequestedVersion
		if want == "" {
			want = options.ExpectedSoftwareVersion
		}
		if want == "" || got.ActualVersion != want || !got.HealthCheckPassed || got.TaskStatus != "success" {
			return errors.New("software task, requested version, or health verification did not match")
		}
	case AssertionAIToolIdentity:
		if !got.ToolExecuted || !got.ToolReadOnly || got.ToolName == "" || got.ToolHostID != options.HostID || got.ToolResultHostID != options.HostID || !got.ToolFactMatched || !isSHA256(got.ToolEvidenceSHA256) {
			return errors.New("read-only tool result is missing or belongs to a different host")
		}
	default:
		return fmt.Errorf("unsupported assertion %q", c.Assertion)
	}
	return nil
}

func matchesContainerStateChecks(actual []ContainerStateCheck) bool {
	expected := []ContainerStateCheck{
		{Action: "create", ObservedState: "created"},
		{Action: "stop", ObservedState: "exited"},
		{Action: "start", ObservedState: "running"},
		{Action: "restart", ObservedState: "running"},
		{Action: "remove", ObservedState: "absent"},
	}
	if len(actual) != len(expected) {
		return false
	}
	for i := range expected {
		if actual[i] != expected[i] {
			return false
		}
	}
	return true
}

func isSHA256(value string) bool {
	if len(value) != 64 {
		return false
	}
	for _, r := range value {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

func validatePrerequisites(options RunOptions, c Case) error {
	if options.RunID == "" {
		return errors.New("run id is required")
	}
	if c.RequiresHost && options.HostID == "" {
		return errors.New("selected host id is required before host operations")
	}
	if c.RequiresHost && options.ActorUserID == "" {
		return errors.New("acceptance actor id is required before host operations")
	}
	switch c.Assertion {
	case AssertionForbidden:
		if options.OtherUserID == "" {
			return errors.New("second user id is required before testing host isolation")
		}
	case AssertionTerminalRoundTrip:
		if options.ExpectedTerminalMarker == "" {
			return errors.New("fixed terminal marker is required for output verification")
		}
	case AssertionTunnelIdentity:
		if options.TunnelRouteID == "" {
			return errors.New("configured tunnel route id is required before tunnel verification")
		}
	case AssertionSoftwareVersion:
		if c.RequestedVersion == "" && options.ExpectedSoftwareVersion == "" {
			return errors.New("requested software version is required; latest-version fallback is not accepted")
		}
	case AssertionTaskOwnership, AssertionTransferHash:
		if options.ActorUserID == "" {
			return errors.New("acceptance actor id is required for task ownership verification")
		}
	}
	return nil
}

func orderedContains(actual, expected []string) bool {
	index := 0
	for _, value := range actual {
		if index < len(expected) && value == expected[index] {
			index++
		}
	}
	return index == len(expected)
}

func acceptanceResourceName(base, runID string) string {
	if base == "" || runID == "" {
		return ""
	}
	var suffix strings.Builder
	lastDash := false
	for _, r := range strings.ToLower(runID) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			suffix.WriteRune(r)
			lastDash = false
		} else if !lastDash && suffix.Len() > 0 {
			suffix.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(base+"-"+strings.Trim(suffix.String(), "-"), "-")
}

func (r Runner) now() time.Time {
	if r.Now != nil {
		return r.Now().UTC()
	}
	return time.Now().UTC()
}

func executionFailure(ctx context.Context, err error) Status {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return StatusTimeout
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return StatusBlocked
	}
	return StatusFail
}

func aggregate(current, next Status) Status {
	rank := map[Status]int{StatusPass: 0, StatusUnverified: 1, StatusBlocked: 2, StatusFail: 3, StatusTimeout: 4}
	if rank[next] > rank[current] {
		return next
	}
	return current
}

type CleanupResult struct {
	Resource ResourceRef `json:"resource"`
	Status   Status      `json:"status"`
	Error    string      `json:"error,omitempty"`
}

const cleanupTimeout = 30 * time.Second

// CleanupRun is opt-in and accepts only resources explicitly proven to have
// been created by the named run and owned by the selected test actor. It never
// discovers or cleans unrelated assets.
func CleanupRun(ctx context.Context, driver Cleaner, runID, ownerUserID string, resources []ResourceRef, explicitlyApproved bool) []CleanupResult {
	results := make([]CleanupResult, 0, len(resources))
	for _, resource := range resources {
		result := CleanupResult{Resource: resource, Status: StatusBlocked}
		if !explicitlyApproved {
			result.Status, result.Error = StatusUnverified, "cleanup was not explicitly enabled for this run"
		} else if driver == nil {
			result.Status, result.Error = StatusBlocked, "no cleanup adapter configured"
		} else if runID == "" || ownerUserID == "" || resource.RunID != runID || resource.OwnerUserID != ownerUserID || !resource.CreatedByRun || resource.ID == "" {
			result.Status, result.Error = StatusBlocked, "resource ownership does not match this acceptance run"
		} else {
			cleanupCtx, cancel := context.WithTimeout(ctx, cleanupTimeout)
			cleanupErr := driver.Cleanup(cleanupCtx, resource)
			if ctxErr := cleanupCtx.Err(); ctxErr != nil {
				cancel()
				result.Status = executionFailure(cleanupCtx, ctxErr)
				if result.Status == StatusTimeout {
					result.Error = "resource cleanup timed out"
				} else {
					result.Error = ctxErr.Error()
				}
			} else {
				stillExists, verifyErr := driver.Exists(cleanupCtx, resource)
				ctxErr := cleanupCtx.Err()
				cancel()
				if ctxErr != nil {
					result.Status = executionFailure(cleanupCtx, ctxErr)
					if result.Status == StatusTimeout {
						result.Error = "resource cleanup verification timed out"
					} else {
						result.Error = ctxErr.Error()
					}
				} else if verifyErr != nil {
					result.Status, result.Error = StatusFail, fmt.Sprintf("resource cleanup verification failed: %v", verifyErr)
				} else if stillExists {
					result.Status, result.Error = StatusFail, "resource still exists after cleanup"
				} else if cleanupErr != nil {
					result.Status, result.Error = StatusFail, cleanupErr.Error()
				} else {
					result.Status = StatusPass
				}
			}
		}
		results = append(results, result)
	}
	return results
}

const maxEvidenceString = 2048

var (
	secretKeyPattern    = regexp.MustCompile(`(?i)(password|passwd|api.?key|token|authorization|cookie|secret|private.?key|client.?secret|access.?key|refresh.?key)`)
	bearerPattern       = regexp.MustCompile(`(?i)(bearer\s+)[A-Za-z0-9._~+/-]+=*`)
	secretValuePattern  = regexp.MustCompile(`(?i)(password|passwd|api[_-]?key|token|secret|private[_-]?key|authorization|cookie)\s*[:=]\s*["']?[^\s,;"']+`)
	opaqueKeyPattern    = regexp.MustCompile(`(?i)\b(sk-[A-Za-z0-9_-]{16,}|gh[pousr]_[A-Za-z0-9_]{20,}|AKIA[A-Z0-9]{16})\b`)
	jwtPattern          = regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\b`)
	privateKeyPattern   = regexp.MustCompile(`(?s)-----BEGIN (RSA |EC |OPENSSH )?PRIVATE KEY-----.*?-----END (RSA |EC |OPENSSH )?PRIVATE KEY-----`)
	cookieHeaderPattern = regexp.MustCompile(`(?i)\b(set-cookie|cookie)\s*:\s*[^;\r\n]+`)
	embeddedURLPattern  = regexp.MustCompile(`(?i)\b(https?|wss?)://[^\s<>"']+`)
	contentKeyPattern   = regexp.MustCompile(`(?i)^(details|terminal(input|output)|logs|response(body)?|report|content|data)$`)
)

// WriteEvidence writes a bounded, recursively redacted JSON evidence document.
// It deliberately returns encoding and writer errors to avoid silent evidence loss.
func WriteEvidence(w io.Writer, report Report) error {
	raw, err := json.Marshal(report)
	if err != nil {
		return err
	}
	var value any
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	if err = decoder.Decode(&value); err != nil {
		return err
	}
	safe := sanitize(value, "", 0)
	encoded, err := json.MarshalIndent(safe, "", "  ")
	if err != nil {
		return err
	}
	encoded = append(encoded, '\n')
	n, err := w.Write(encoded)
	if err != nil {
		return err
	}
	if n != len(encoded) {
		return io.ErrShortWrite
	}
	return nil
}

func sanitize(value any, key string, depth int) any {
	if depth > 12 {
		return "[truncated]"
	}
	if secretKeyPattern.MatchString(key) {
		return "[redacted]"
	}
	if contentKeyPattern.MatchString(key) {
		return "[omitted-content]"
	}
	switch typed := value.(type) {
	case map[string]any:
		clean := make(map[string]any, len(typed))
		count := 0
		for childKey, child := range typed {
			if count >= 128 {
				clean["_truncated"] = true
				break
			}
			clean[childKey] = sanitize(child, childKey, depth+1)
			count++
		}
		return clean
	case []any:
		limit := len(typed)
		if limit > 128 {
			limit = 128
		}
		clean := make([]any, 0, limit)
		for _, child := range typed[:limit] {
			clean = append(clean, sanitize(child, key, depth+1))
		}
		return clean
	case string:
		return sanitizeString(typed)
	default:
		return value
	}
}

func sanitizeString(value string) string {
	value = bearerPattern.ReplaceAllString(value, "$1[redacted]")
	value = secretValuePattern.ReplaceAllString(value, "$1=[redacted]")
	value = opaqueKeyPattern.ReplaceAllString(value, "[redacted-key]")
	value = jwtPattern.ReplaceAllString(value, "[redacted-token]")
	value = privateKeyPattern.ReplaceAllString(value, "[redacted-private-key]")
	value = cookieHeaderPattern.ReplaceAllString(value, "Cookie: [redacted]")
	value = embeddedURLPattern.ReplaceAllStringFunc(value, redactURL)
	if len(value) > maxEvidenceString {
		value = value[:maxEvidenceString] + "[truncated]"
	}
	return value
}

func redactURL(value string) string {
	parsed, err := url.Parse(value)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return "[redacted-url]"
	}
	if parsed.User != nil {
		parsed.User = url.User("[redacted]")
	}
	if parsed.RawQuery != "" {
		query := parsed.Query()
		for key := range query {
			query[key] = []string{"[redacted]"}
		}
		parsed.RawQuery = query.Encode()
	}
	return parsed.String()
}
