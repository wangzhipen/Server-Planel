package deployment

import (
	"strings"
)

// PackageState is the bounded, read-only snapshot captured immediately before
// a native package deployment changes the host.
type PackageState struct {
	Known   bool   `json:"known"`
	Existed bool   `json:"existed"`
	Version string `json:"version,omitempty"`
}

// ServiceState contains only the state needed to restore a service. The
// Known bit is important: an unknown state must never be treated as stopped
// or disabled during rollback.
type ServiceState struct {
	Known   bool `json:"known"`
	Existed bool `json:"existed"`
	Running bool `json:"running"`
	Enabled bool `json:"enabled"`
}

type ComposeState struct {
	Known            bool   `json:"known"`
	Existed          bool   `json:"existed"`
	WorkspaceExisted bool   `json:"workspaceExisted"`
	Installed        bool   `json:"installed"`
	Version          string `json:"version,omitempty"`
	Project          string `json:"project,omitempty"`
	File             string `json:"file,omitempty"`
}

type ContainerState struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Status string `json:"status,omitempty"`
}

// PreState is persisted before the first mutating Agent operation. Paths,
// ports and configuration entries are identifiers only; values and secrets
// are deliberately not part of this model.
type PreState struct {
	DeploymentType     string           `json:"deploymentType"`
	ConnectionMode     string           `json:"connectionMode,omitempty"`
	Package            PackageState     `json:"package"`
	Service            ServiceState     `json:"service"`
	Compose            ComposeState     `json:"compose"`
	Containers         []ContainerState `json:"containers,omitempty"`
	FilesCreated       []string         `json:"filesCreated,omitempty"`
	DirectoriesCreated []string         `json:"directoriesCreated,omitempty"`
	Ports              []int            `json:"ports,omitempty"`
	Configuration      []string         `json:"configuration,omitempty"`
}

// AppliedStep is appended and persisted directly after an Agent operation
// changes host state. Payload is restricted to safe identifiers and paths.
type AppliedStep struct {
	ID       string            `json:"id"`
	Type     string            `json:"type"`
	Executor string            `json:"executor"`
	Target   string            `json:"target"`
	Action   string            `json:"action"`
	Payload  map[string]string `json:"payload,omitempty"`
	Order    int               `json:"order"`
	Status   string            `json:"status"`
	Result   string            `json:"result,omitempty"`
}

// RollbackStep is a typed rollback instruction. Executor is a dispatch key,
// not a Docker action alias; native package, service, compose and file
// rollback implementations remain separate.
type RollbackStep struct {
	ID       string            `json:"id"`
	Type     string            `json:"type"`
	Executor string            `json:"executor"`
	Target   string            `json:"target"`
	Action   string            `json:"action"`
	Payload  map[string]string `json:"payload,omitempty"`
	Order    int               `json:"order"`
	Status   string            `json:"status"`
	Result   string            `json:"result,omitempty"`
}

const (
	StepPending   = "pending"
	StepApplied   = "applied"
	StepSkipped   = "skipped"
	StepSucceeded = "succeeded"
	StepFailed    = "failed"
)

func initialPreState(manifest Manifest) PreState {
	mode := strings.ToLower(strings.TrimSpace(manifest.Install.Mode))
	return PreState{
		DeploymentType:     mode,
		Containers:         []ContainerState{},
		FilesCreated:       []string{},
		DirectoriesCreated: []string{},
		Ports:              []int{},
		Configuration:      []string{},
	}
}

// rollbackPlan is derived from the declarative manifest and contains no
// caller-provided command, script or arbitrary Docker request.
func rollbackPlan(manifest Manifest, taskID string) []RollbackStep {
	steps := make([]RollbackStep, 0, 4)
	switch strings.ToLower(strings.TrimSpace(manifest.Install.Mode)) {
	case "native-package":
		if strings.TrimSpace(manifest.Health.Service) != "" {
			steps = append(steps, RollbackStep{
				ID: "service-restore", Type: "service_state", Executor: "service", Target: strings.TrimSpace(manifest.Health.Service), Action: "restore_state", Order: 1, Status: StepPending,
			})
		}
		steps = append(steps, RollbackStep{
			ID: "package-remove", Type: "package_installed", Executor: "native-package", Target: strings.TrimSpace(manifest.Install.Software), Action: "remove_if_new", Order: 2, Status: StepPending,
		})
	case "docker-compose":
		steps = append(steps,
			RollbackStep{ID: "compose-down", Type: "compose_started", Executor: "compose", Target: strings.TrimSpace(manifest.Install.ComposeFile), Action: "compose_down", Order: 1, Status: StepPending},
			RollbackStep{ID: "managed-project-down", Type: "managed_project_saved", Executor: "compose", Target: strings.TrimSpace(taskID), Action: "managed_project_down", Order: 2, Status: StepPending},
			RollbackStep{ID: "compose-file", Type: "compose_created", Executor: "file", Target: strings.TrimSpace(taskID), Action: "remove_file", Order: 3, Status: StepPending},
			RollbackStep{ID: "compose-directory", Type: "directory_created", Executor: "file", Target: strings.TrimSpace(taskID), Action: "remove_workspace", Order: 4, Status: StepPending},
			RollbackStep{ID: "compose-prerequisite", Type: "compose_installed", Executor: "compose", Target: "docker-compose", Action: "compose_uninstall_if_new", Order: 5, Status: StepPending},
		)
	}
	return steps
}

func sanitizePayload(payload map[string]string) map[string]string {
	if len(payload) == 0 {
		return nil
	}
	result := make(map[string]string, len(payload))
	for key, value := range payload {
		key = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if !safeStateText(key) || !safeStateText(value) || sensitiveStateText(key) || sensitiveStateText(value) {
			continue
		}
		result[key] = value
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

func sanitizePreState(state PreState) PreState {
	state.DeploymentType = strings.TrimSpace(state.DeploymentType)
	state.ConnectionMode = strings.ToLower(strings.TrimSpace(state.ConnectionMode))
	state.Package.Version = safeStateValue(state.Package.Version)
	state.Compose.Version = safeStateValue(state.Compose.Version)
	state.Compose.Project = safeStateValue(state.Compose.Project)
	state.Compose.File = safeStateValue(state.Compose.File)
	state.Containers = append([]ContainerState(nil), state.Containers...)
	for i := range state.Containers {
		state.Containers[i].ID = safeStateValue(state.Containers[i].ID)
		state.Containers[i].Name = safeStateValue(state.Containers[i].Name)
		state.Containers[i].Status = safeStateValue(state.Containers[i].Status)
	}
	state.FilesCreated = safeStateList(state.FilesCreated)
	state.DirectoriesCreated = safeStateList(state.DirectoriesCreated)
	state.Configuration = safeStateList(state.Configuration)
	state.Ports = append([]int(nil), state.Ports...)
	if state.Containers == nil {
		state.Containers = []ContainerState{}
	}
	if state.FilesCreated == nil {
		state.FilesCreated = []string{}
	}
	if state.DirectoriesCreated == nil {
		state.DirectoriesCreated = []string{}
	}
	if state.Ports == nil {
		state.Ports = []int{}
	}
	if state.Configuration == nil {
		state.Configuration = []string{}
	}
	return state
}

func sanitizeAppliedSteps(steps []AppliedStep) []AppliedStep {
	result := make([]AppliedStep, 0, len(steps))
	for _, step := range steps {
		step.ID, step.Type, step.Executor, step.Target, step.Action = safeStateValue(step.ID), safeStateValue(step.Type), safeStateValue(step.Executor), safeStateValue(step.Target), safeStateValue(step.Action)
		step.Payload = sanitizePayload(step.Payload)
		step.Result = safeStateValue(step.Result)
		result = append(result, step)
	}
	return result
}

func sanitizeRollbackSteps(steps []RollbackStep) []RollbackStep {
	result := make([]RollbackStep, 0, len(steps))
	for _, step := range steps {
		step.ID, step.Type, step.Executor, step.Target, step.Action = safeStateValue(step.ID), safeStateValue(step.Type), safeStateValue(step.Executor), safeStateValue(step.Target), safeStateValue(step.Action)
		step.Payload = sanitizePayload(step.Payload)
		step.Result = safeStateValue(step.Result)
		result = append(result, step)
	}
	return result
}

func safeStateList(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		if value = safeStateValue(value); value != "" {
			result = append(result, value)
		}
	}
	return result
}

func safeStateValue(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || sensitiveStateText(value) || len(value) > 512 {
		return ""
	}
	return value
}

func safeStateText(value string) bool {
	return len(value) <= 512 && !strings.ContainsAny(value, "\r\n")
}

func sensitiveStateText(value string) bool {
	lower := strings.ToLower(value)
	for _, marker := range []string{"password", "token", "secret", "credential", "api_key", "private_key", "authorization"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
