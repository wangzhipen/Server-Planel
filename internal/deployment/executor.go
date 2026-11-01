package deployment

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	coreDocker "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/operations"
	"github.com/dapenginfo/server-panel-v4/internal/software"
)

var ErrExecutorUnavailable = errors.New("deployment executor is unavailable")

type Executor interface {
	Install(context.Context, hosts.User, hosts.Host, Manifest, string, func(string, string) error) error
	Health(context.Context, hosts.User, hosts.Host, Manifest, string, func(string, string) error) error
	Rollback(context.Context, hosts.User, hosts.Host, Manifest, string, func(string, string) error) error
}

// ComposeExecutor owns the structured Compose lifecycle. It has no shell or
// arbitrary file API: all operations are validated Docker actions and all
// files come from the embedded deployment manifest.
type ComposeExecutor struct {
	Docker interface {
		ValidateRequest(protocol.DockerRequest) error
		Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
	}
	Files           FileWorkspace
	ComposeRoots    []string
	ComposeProvider ComposePayloadProvider
}

// ComposePayloadProvider supplies a validated, declarative Compose document
// at execution time. The provider is intentionally called only by the
// Compose executor, so rendered secrets never enter task persistence or logs.
type ComposePayloadProvider interface {
	ComposePayload(context.Context, hosts.User, hosts.Host, Manifest, string) ([]byte, error)
}

// ManagedComposeProject is a closed project payload for the root-owned Docker
// broker. It replaces path-based Compose only for providers that can prove the
// stable project identity and render the trusted document in memory.
type ManagedComposeProject struct {
	Name             string
	Content          []byte
	Files            map[string]string
	ExpectedExisting bool
}

// ManagedComposeProjectProvider exposes a structured broker project payload.
// The provider owns the application/task lookup; callers cannot supply a
// project name, Compose document, or host path through the browser.
type ManagedComposeProjectProvider interface {
	ManagedComposeProject(context.Context, hosts.User, hosts.Host, Manifest, string) (ManagedComposeProject, bool, error)
}

// ComposeHealthProbeProvider derives bounded health probes from the same
// validated instance configuration used to render port bindings.
type ComposeHealthProbeProvider interface {
	ComposeHealthProbes(context.Context, hosts.User, hosts.Host, Manifest, string) ([]HealthProbe, error)
}

// AgentExecutor adapts catalog-derived package, operation, Docker and file
// seams. Every seam routes from the authorized Host connection mode; direct
// writes remain limited to server-owned manifests and paths.
type AgentExecutor struct {
	Native     software.Executor
	Operations *operations.Service
	Docker     interface {
		ValidateRequest(protocol.DockerRequest) error
		Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
	}
	Files           FileWorkspace
	ComposeRoots    []string
	Compose         *ComposeExecutor
	ComposeProvider ComposePayloadProvider
}

func (e *AgentExecutor) Install(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error) error {
	return e.InstallWithSteps(ctx, user, host, manifest, taskID, log, nil)
}

func (e *AgentExecutor) InstallWithSteps(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error, report func(AppliedStep) error) error {
	if err := supportedHost(host); err != nil {
		return err
	}
	ctx = withDeploymentConnectionMode(ctx, host.ConnectionMode)
	switch manifest.Install.Mode {
	case "native-package":
		if e == nil || e.Native == nil {
			return ErrExecutorUnavailable
		}
		task := software.Task{Operation: "install", Software: manifest.Install.Software, Version: manifest.Install.Version, TargetDir: software.DefaultTargetDir}
		if err := e.Native.Execute(ctx, user, host, task, log); err != nil {
			return err
		}
		if report != nil {
			if err := report(AppliedStep{ID: "package-installed", Type: "package_installed", Executor: "native-package", Target: strings.TrimSpace(manifest.Install.Software), Action: "install", Payload: map[string]string{"version": strings.TrimSpace(manifest.Install.Version)}}); err != nil {
				return err
			}
		}
		if err := e.reportServiceState(ctx, user, host, manifest, report); err != nil {
			return err
		}
		return nil
	case "docker-compose":
		return e.composeExecutor().InstallWithSteps(ctx, user, host, manifest, taskID, log, report)
	default:
		return ErrUnsupportedMode
	}
}

// CapturePreState runs only read-only operations before installation. A
// production FileWorkspace provides the file existence probe required to
// distinguish a newly-created Compose workspace from an existing one.
func (e *AgentExecutor) CapturePreState(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string) (PreState, error) {
	if err := supportedHost(host); err != nil {
		return PreState{}, err
	}
	ctx = withDeploymentConnectionMode(ctx, host.ConnectionMode)
	state := initialPreState(manifest)
	state.Configuration = deploymentConfiguration(manifest)
	state.Ports = deploymentPorts(manifest)
	if e.Operations != nil {
		ports, err := e.captureListeningPorts(ctx, user, host)
		if err != nil {
			return PreState{}, ErrRollbackStateUnknown
		}
		state.Ports = ports
	}
	switch strings.ToLower(strings.TrimSpace(manifest.Install.Mode)) {
	case "native-package":
		if e == nil || e.Native == nil {
			return PreState{}, ErrExecutorUnavailable
		}
		inventory, ok := e.Native.(software.InventoryExecutor)
		if !ok {
			return PreState{}, ErrRollbackStateUnknown
		}
		items, err := inventory.Inventory(ctx, user, host)
		if err != nil {
			return PreState{}, err
		}
		state.Package.Known = true
		for _, item := range items {
			if item.ID == manifest.Install.Software {
				state.Package.Existed = item.Installed
				state.Package.Version = item.Version
				break
			}
		}
		if strings.TrimSpace(manifest.Health.Service) != "" {
			if e.Operations == nil {
				return PreState{}, ErrRollbackStateUnknown
			}
			state.Service = e.captureServiceState(ctx, user, host, manifest.Health.Service)
			if !state.Service.Known {
				return PreState{}, ErrRollbackStateUnknown
			}
		}
		return sanitizePreState(state), nil
	case "docker-compose":
		compose := e.composeExecutor()
		managedProject, useManagedProject, projectErr := compose.managedProject(ctx, user, host, manifest, taskID)
		if projectErr != nil {
			return PreState{}, projectErr
		}
		if useManagedProject {
			state.Compose.Project = managedProject.Name
			if compose.Docker == nil {
				return PreState{}, ErrRollbackStateUnknown
			}
			statusRequest := protocol.DockerRequest{Action: "status"}
			if err := compose.Docker.ValidateRequest(statusRequest); err != nil {
				return PreState{}, err
			}
			status, err := executeDockerForHost(ctx, compose.Docker, user, host, statusRequest)
			if err != nil || !status.Success {
				return PreState{}, ErrRollbackStateUnknown
			}
			state.Compose.Installed = strings.TrimSpace(status.Status.ComposeVersion) != ""
			state.Compose.Version = strings.TrimSpace(status.Status.ComposeVersion)
			state.Compose.Known = true
			if managedProject.ExpectedExisting {
				request := protocol.DockerRequest{Action: "project_read", ProjectName: managedProject.Name}
				response, err := compose.managedProjectAction(ctx, user, host, request)
				if err != nil || !response.Success {
					return PreState{}, ErrRollbackStateUnknown
				}
				state.Compose.Existed = true
				state.Compose.WorkspaceExisted = true
			}
			return sanitizePreState(state), nil
		}
		workspace, composeFile, err := compose.workspaceForHost(ctx, user, host, manifest, taskID)
		if err != nil {
			return PreState{}, err
		}
		state.Compose.Project = strings.TrimSpace(taskID)
		state.Compose.File = composeFile
		if compose.Docker == nil {
			return PreState{}, ErrRollbackStateUnknown
		}
		statusRequest := protocol.DockerRequest{Action: "status"}
		if err := compose.Docker.ValidateRequest(statusRequest); err != nil {
			return PreState{}, err
		}
		status, err := executeDockerForHost(ctx, compose.Docker, user, host, statusRequest)
		if err != nil || !status.Success {
			return PreState{}, ErrRollbackStateUnknown
		}
		state.Compose.Installed = strings.TrimSpace(status.Status.ComposeVersion) != ""
		state.Compose.Version = strings.TrimSpace(status.Status.ComposeVersion)
		reader, ok := compose.Files.(FileStateReader)
		if !ok {
			return PreState{}, ErrRollbackStateUnknown
		}
		workspaceExists, err := reader.Exists(ctx, user, host.ID, workspace)
		if err != nil {
			return PreState{}, err
		}
		fileExists, err := reader.Exists(ctx, user, host.ID, composeFile)
		if err != nil {
			return PreState{}, err
		}
		state.Compose.Known, state.Compose.Existed, state.Compose.WorkspaceExisted = true, fileExists, workspaceExists
		if workspaceExists || fileExists {
			// The current file protocol can remove a task-created file, but it
			// cannot restore arbitrary pre-existing Compose contents. Refuse the
			// target before any write so the original host workload is untouched.
			return PreState{}, ErrDeploymentTargetExists
		}
		return sanitizePreState(state), nil
	default:
		return PreState{}, ErrUnsupportedMode
	}
}

func (e *AgentExecutor) captureServiceState(ctx context.Context, user hosts.User, host hosts.Host, service string) ServiceState {
	result, err := e.Operations.Run(ctx, user, host.ID, operationsRequest("status", strings.TrimSpace(service)))
	state := parseServiceState(result.Output)
	if err != nil && strings.TrimSpace(result.Output) == "" {
		state.Known = false
	}
	return state
}

func (e *AgentExecutor) reportServiceState(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, report func(AppliedStep) error) error {
	if report == nil || e == nil || e.Operations == nil || strings.TrimSpace(manifest.Health.Service) == "" {
		return nil
	}
	state := e.captureServiceState(ctx, user, host, manifest.Health.Service)
	if !state.Known {
		return ErrRollbackStateUnknown
	}
	return report(AppliedStep{ID: "service-state", Type: "service_state", Executor: "service", Target: strings.TrimSpace(manifest.Health.Service), Action: "state_observed"})
}

func (e *AgentExecutor) captureListeningPorts(ctx context.Context, user hosts.User, host hosts.Host) ([]int, error) {
	result, err := e.Operations.Run(ctx, user, host.ID, protocol.OperationRequest{Area: "ports", Action: "list"})
	if err != nil {
		return nil, err
	}
	return parseListeningPorts(result.Output), nil
}

func parseListeningPorts(output string) []int {
	ports := make([]int, 0)
	seen := make(map[int]bool)
	for _, field := range strings.Fields(output) {
		field = strings.Trim(field, "[](),")
		separator := strings.LastIndexByte(field, ':')
		if separator < 0 || separator+1 >= len(field) {
			continue
		}
		port, err := strconv.Atoi(strings.Trim(field[separator+1:], "[](),"))
		if err != nil || port < 1 || port > 65535 || seen[port] {
			continue
		}
		seen[port] = true
		ports = append(ports, port)
	}
	return ports
}

func deploymentConfiguration(manifest Manifest) []string {
	return []string{
		"manifest:" + strings.TrimSpace(manifest.ID),
		"version:" + strings.TrimSpace(manifest.Version),
		"mode:" + strings.ToLower(strings.TrimSpace(manifest.Install.Mode)),
	}
}

func deploymentPorts(manifest Manifest) []int {
	ports := make([]int, 0, len(manifest.Health.Probes))
	seen := make(map[int]bool, len(manifest.Health.Probes))
	for _, probe := range manifest.Health.Probes {
		parsed, err := url.Parse(strings.TrimSpace(probe.URL))
		if err != nil {
			continue
		}
		port := 0
		if parsed.Port() != "" {
			port, _ = strconv.Atoi(parsed.Port())
		} else if strings.EqualFold(parsed.Scheme, "https") {
			port = 443
		} else if strings.EqualFold(parsed.Scheme, "http") {
			port = 80
		}
		if port > 0 && port <= 65535 && !seen[port] {
			seen[port] = true
			ports = append(ports, port)
		}
	}
	return ports
}

func parseServiceState(output string) ServiceState {
	lower := strings.ToLower(output)
	if strings.TrimSpace(output) == "" {
		return ServiceState{}
	}
	missing := strings.Contains(lower, "could not be found") || strings.Contains(lower, "not-found") || strings.Contains(lower, "not found")
	return ServiceState{Known: true, Existed: !missing, Running: strings.Contains(lower, "active: active (running)") || strings.Contains(lower, "active (running)"), Enabled: strings.Contains(lower, "enabled")}
}

// RollbackSteps dispatches typed steps to independent rollback executors and
// processes the applied steps in reverse order. No native step is converted
// into a Docker request.
func (e *AgentExecutor) RollbackSteps(ctx context.Context, user hosts.User, host hosts.Host, task Task, log func(string, string) error, report func(RollbackStep) error) error {
	if err := supportedHost(host); err != nil {
		return err
	}
	ctx = withDeploymentConnectionMode(ctx, host.ConnectionMode)
	planned := sanitizeRollbackSteps(task.RollbackSteps)
	if len(planned) == 0 {
		planned = rollbackPlan(task.Manifest, task.ID)
	}
	used := make(map[int]bool, len(planned))
	var rollbackErrs []error
	for index := len(task.AppliedSteps) - 1; index >= 0; index-- {
		applied := task.AppliedSteps[index]
		planIndex, ok := rollbackStepFor(applied, planned)
		if !ok {
			rollbackErrs = append(rollbackErrs, fmt.Errorf("no rollback step for applied step %s", applied.Type))
			continue
		}
		used[planIndex] = true
		step := planned[planIndex]
		if step.Status == StepSucceeded || step.Status == StepSkipped {
			continue
		}
		err := e.executeRollbackStep(ctx, user, host, task, step, log)
		step = rollbackStepResult(step, err)
		if report != nil {
			if reportErr := report(step); reportErr != nil {
				rollbackErrs = append(rollbackErrs, reportErr)
			}
		}
		if err != nil {
			rollbackErrs = append(rollbackErrs, err)
		}
	}
	for index, step := range planned {
		if used[index] || step.Status != StepPending {
			continue
		}
		step = skippedRollbackStep(step)
		if report != nil {
			if err := report(step); err != nil {
				rollbackErrs = append(rollbackErrs, err)
			}
		}
	}
	return errors.Join(rollbackErrs...)
}

func (e *AgentExecutor) executeRollbackStep(ctx context.Context, user hosts.User, host hosts.Host, task Task, step RollbackStep, log func(string, string) error) error {
	if err := validateRollbackStep(step); err != nil {
		return err
	}
	switch step.Executor {
	case "native-package":
		return (&NativePackageRollbackExecutor{Native: e.Native}).Execute(ctx, user, host, task.Manifest, task.PreState.Package, log)
	case "service":
		return (&ServiceRollbackExecutor{Operations: e.Operations}).Execute(ctx, user, host, step, task.PreState.Service, log)
	case "compose":
		return (&ComposeRollbackExecutor{Compose: e.composeExecutor()}).Execute(ctx, user, host, task.Manifest, task.ID, task.PreState.Compose, step, log)
	case "file":
		return (&FileRollbackExecutor{Files: e.composeExecutor().Files, ComposeRoots: e.ComposeRoots}).Execute(ctx, user, host, task.Manifest, task.ID, task.PreState.Compose, step)
	default:
		return ErrInvalidManifest
	}
}

func (e *AgentExecutor) Health(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error) error {
	if err := supportedHost(host); err != nil {
		return err
	}
	ctx = withDeploymentConnectionMode(ctx, host.ConnectionMode)
	switch manifest.Install.Mode {
	case "docker-compose":
		return e.composeExecutor().Health(ctx, user, host, manifest, taskID, log)
	case "native-package":
		// Inventory is optional on injected test executors, but the production
		// software executor implements this inventory read path.
		if inventory, ok := e.Native.(software.InventoryExecutor); ok {
			items, err := inventory.Inventory(ctx, user, host)
			if err != nil {
				return err
			}
			for _, item := range items {
				if item.ID == manifest.Install.Software && !item.Installed {
					return fmt.Errorf("deployment health check failed: %s 未安装", item.Name)
				}
			}
			for _, check := range manifest.Health.Checks {
				switch strings.ToLower(strings.TrimSpace(check)) {
				case "service.status", "service":
					if strings.TrimSpace(manifest.Health.Service) == "" || e.Operations == nil {
						return ErrExecutorUnavailable
					}
					result, err := e.Operations.Run(ctx, user, host.ID, operationsRequest("status", manifest.Health.Service))
					state := parseServiceState(result.Output)
					if err != nil || !state.Known || !state.Existed || !state.Running {
						return fmt.Errorf("deployment health check failed: 服务 %s 未处于运行状态", strings.TrimSpace(manifest.Health.Service))
					}
				case "container", "docker.status":
					if e.Docker == nil {
						return ErrExecutorUnavailable
					}
					request := protocol.DockerRequest{Action: "status"}
					if err := e.Docker.ValidateRequest(request); err != nil {
						return err
					}
					response, err := executeDockerForHost(ctx, e.Docker, user, host, request)
					if err != nil || !response.Success || !response.Status.Installed || !response.Status.Running {
						return fmt.Errorf("deployment health check failed: Docker 不可用")
					}
				}
			}
		}
		for _, probe := range manifest.Health.Probes {
			if err := e.composeExecutor().healthProbe(ctx, user, host, probe); err != nil {
				return err
			}
		}
	default:
		return ErrUnsupportedMode
	}
	if log != nil {
		_ = log("deployment", "已完成声明式健康检查："+strings.Join(manifest.Health.Checks, ", "))
	}
	return nil
}

func (e *AgentExecutor) Rollback(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error) error {
	if err := supportedHost(host); err != nil {
		return err
	}
	ctx = withDeploymentConnectionMode(ctx, host.ConnectionMode)
	switch manifest.Rollback.Mode {
	case "none":
		return nil
	case "uninstall":
		// The legacy method has no persisted PreState. Refuse rather than
		// risk uninstalling a package that predates this deployment.
		return ErrRollbackStateUnknown
	case "compose-down":
		return e.composeExecutor().Rollback(ctx, user, host, manifest, taskID, log)
	default:
		return ErrInvalidManifest
	}
}

func (e *AgentExecutor) composeExecutor() *ComposeExecutor {
	if e != nil && e.Compose != nil {
		return e.Compose
	}
	if e == nil {
		return &ComposeExecutor{}
	}
	return &ComposeExecutor{Docker: e.Docker, Files: e.Files, ComposeRoots: e.ComposeRoots, ComposeProvider: e.ComposeProvider}
}

func (e *ComposeExecutor) Install(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error) error {
	return e.InstallWithSteps(ctx, user, host, manifest, taskID, log, nil)
}

func (e *ComposeExecutor) InstallWithSteps(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error, report func(AppliedStep) error) error {
	if err := e.ensureCompose(ctx, user, host, log, report); err != nil {
		return err
	}
	project, managed, err := e.managedProject(ctx, user, host, manifest, taskID)
	if err != nil {
		return err
	}
	if managed {
		if _, err = e.managedProjectAction(ctx, user, host, protocol.DockerRequest{
			Action: "project_save", ProjectName: project.Name, ComposeContent: string(project.Content),
			ProjectFiles: project.Files, Confirm: true,
		}); err != nil {
			return err
		}
		if report != nil {
			if err = report(AppliedStep{ID: "managed-project-saved", Type: "managed_project_saved", Executor: "compose", Target: project.Name, Action: "project_save"}); err != nil {
				return err
			}
		}
		if _, err = e.managedProjectAction(ctx, user, host, protocol.DockerRequest{Action: "project_validate", ProjectName: project.Name}); err == nil {
			_, err = e.managedProjectAction(ctx, user, host, protocol.DockerRequest{Action: "project_up", ProjectName: project.Name, Confirm: true})
		}
		if err == nil && report != nil {
			err = report(AppliedStep{ID: "managed-project-started", Type: "compose_started", Executor: "compose", Target: project.Name, Action: "project_up"})
		}
		if err == nil && log != nil {
			_ = log("deployment", "Docker managed project 已通过受限代理启动")
		}
		return err
	}
	composeFile, err := e.prepareComposeWithReport(ctx, user, host, manifest, taskID, report)
	if err != nil {
		return err
	}
	if _, err = e.compose(ctx, user, host, composeFile, "compose_validate", false); err == nil {
		_, err = e.compose(ctx, user, host, composeFile, "compose_up", true)
		if err == nil && report != nil {
			err = report(AppliedStep{ID: "compose-started", Type: "compose_started", Executor: "compose", Target: composeFile, Action: "compose_up"})
		}
	}
	if err == nil && log != nil {
		_ = log("deployment", "Docker Compose 已通过授权主机连接启动")
	}
	return err
}

func (e *ComposeExecutor) Health(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error) error {
	// Health is read-only with respect to the deployment workspace. The file
	// was created during InstallWithSteps; probing must not recreate or
	// overwrite it without an AppliedStep.
	project, managed, err := e.managedProject(ctx, user, host, manifest, taskID)
	if err != nil {
		return err
	}
	var response protocol.DockerResponse
	if managed {
		response, err = e.managedProjectAction(ctx, user, host, protocol.DockerRequest{Action: "project_ps", ProjectName: project.Name})
	} else {
		var composeFile string
		composeFile, err = e.composeFileForHost(ctx, user, host, manifest, taskID)
		if err == nil {
			response, err = e.compose(ctx, user, host, composeFile, "compose_ps", false)
		}
	}
	if err != nil {
		return err
	}
	if !response.Success {
		return fmt.Errorf("deployment health check failed: %s", sanitizeMessage(response.Error))
	}
	if !composeOutputHealthy(response, manifest.Health.Service) {
		return fmt.Errorf("deployment health check failed: 服务 %s 未处于运行状态", strings.TrimSpace(manifest.Health.Service))
	}
	probes := manifest.Health.Probes
	if provider, ok := e.ComposeProvider.(ComposeHealthProbeProvider); ok {
		probes, err = provider.ComposeHealthProbes(ctx, user, host, manifest, taskID)
		if err != nil {
			return err
		}
	}
	for _, probe := range probes {
		if err := e.healthProbe(ctx, user, host, probe); err != nil {
			return err
		}
	}
	// A crash-looping container is up for a moment and Docker's proxy still
	// answers on its port, so it has to stay up across several looks.
	for look := 0; look < composeSettleLooks; look++ {
		timer := time.NewTimer(composeSettleInterval)
		select {
		case <-ctx.Done():
			timer.Stop()
			return ctx.Err()
		case <-timer.C:
		}
		if managed {
			response, err = e.managedProjectAction(ctx, user, host, protocol.DockerRequest{Action: "project_ps", ProjectName: project.Name})
		} else {
			var composeFile string
			composeFile, err = e.composeFileForHost(ctx, user, host, manifest, taskID)
			if err == nil {
				response, err = e.compose(ctx, user, host, composeFile, "compose_ps", false)
			}
		}
		if err != nil {
			return err
		}
		if !response.Success || !composeOutputHealthy(response, manifest.Health.Service) {
			return fmt.Errorf("deployment health check failed: 服务 %s 启动后没有保持运行%s", strings.TrimSpace(manifest.Health.Service), e.projectLogTail(ctx, user, host, project, managed))
		}
	}
	if log != nil {
		_ = log("deployment", "已完成 Docker Compose 服务与健康检查")
	}
	return nil
}

// projectLogTail is what a failed service last said, for the failure message.
func (e *ComposeExecutor) projectLogTail(ctx context.Context, user hosts.User, host hosts.Host, project ManagedComposeProject, managed bool) string {
	if !managed {
		return ""
	}
	response, err := e.managedProjectAction(ctx, user, host, protocol.DockerRequest{Action: "project_logs", ProjectName: project.Name, Tail: 5})
	if err != nil || !response.Success || strings.TrimSpace(response.Output) == "" {
		return ""
	}
	return ": " + sanitizeMessage(response.Output)
}

func (e *ComposeExecutor) healthProbe(ctx context.Context, user hosts.User, host hosts.Host, probe HealthProbe) error {
	if e == nil || e.Docker == nil {
		return ErrExecutorUnavailable
	}
	if ctx == nil {
		ctx = context.Background()
	}
	action := "health_http"
	if strings.EqualFold(strings.TrimSpace(probe.Type), "tcp") {
		action = "health_tcp"
	}
	attempts := probe.Retries + 1
	if attempts < 1 {
		attempts = 1
	}
	var lastErr error
	for attempt := 0; attempt < attempts; attempt++ {
		request := protocol.DockerRequest{Action: action, HealthURL: probe.URL, HealthMethod: probe.Method, ExpectedStatus: probe.ExpectedStatus, HealthTimeout: probe.Timeout}
		if err := e.Docker.ValidateRequest(request); err != nil {
			return err
		}
		response, err := executeDockerForHost(ctx, e.Docker, user, host, request)
		if err == nil && response.Success {
			return nil
		}
		if err != nil {
			lastErr = err
		} else {
			lastErr = errors.New("health probe returned unexpected result")
		}
		if attempt+1 < attempts && probe.Interval > 0 {
			timer := time.NewTimer(time.Duration(probe.Interval) * time.Second)
			select {
			case <-ctx.Done():
				timer.Stop()
				return ctx.Err()
			case <-timer.C:
			}
		}
	}
	return fmt.Errorf("deployment health check failed: %s", sanitizeMessage(lastErr.Error()))
}

func (e *ComposeExecutor) Rollback(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, log func(string, string) error) error {
	project, managed, err := e.managedProject(ctx, user, host, manifest, taskID)
	if err != nil {
		return err
	}
	if managed {
		response, downErr := e.managedProjectAction(ctx, user, host, protocol.DockerRequest{Action: "project_down", ProjectName: project.Name, Confirm: true})
		if downErr == nil && !response.Success {
			downErr = errors.New(sanitizeMessage(response.Error))
		}
		if log != nil && downErr == nil {
			_ = log("rollback", "受限 Docker managed project 已停止，持久数据保留")
		}
		return downErr
	}
	composeFile, err := e.composeFileForHost(ctx, user, host, manifest, taskID)
	if err != nil {
		return err
	}
	_, downErr := e.compose(ctx, user, host, composeFile, "compose_down", true)
	var removeErr error
	if e.Files != nil {
		workspace, _, pathErr := e.workspaceForHost(ctx, user, host, manifest, taskID)
		if pathErr != nil {
			return pathErr
		}
		removeErr = e.Files.Remove(ctx, user, host.ID, workspace, composeFile)
	}
	if log != nil {
		_ = log("deployment", "Compose 工作区已清理")
	}
	return errors.Join(downErr, removeErr)
}

func (e *ComposeExecutor) managedProject(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string) (ManagedComposeProject, bool, error) {
	provider, ok := e.ComposeProvider.(ManagedComposeProjectProvider)
	if !ok || supportedHost(host) != nil {
		return ManagedComposeProject{}, false, nil
	}
	project, enabled, err := provider.ManagedComposeProject(ctx, user, host, manifest, taskID)
	if err != nil || !enabled {
		return project, enabled, err
	}
	if !regexp.MustCompile(`^[a-z][a-z0-9-]{0,31}$`).MatchString(project.Name) || len(project.Content) == 0 || len(project.Content) > 32768 || len(project.Files) > 16 {
		return ManagedComposeProject{}, false, ErrInvalidManifest
	}
	return project, true, nil
}

func (e *ComposeExecutor) managedProjectAction(ctx context.Context, user hosts.User, host hosts.Host, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if e == nil || e.Docker == nil {
		return protocol.DockerResponse{}, ErrExecutorUnavailable
	}
	if err := validateDockerRequestForHost(ctx, e.Docker, user, host, request); err != nil {
		return protocol.DockerResponse{}, err
	}
	response, err := executeDockerForHost(ctx, e.Docker, user, host, request)
	if err != nil {
		return response, err
	}
	if !response.Success {
		if response.Error != "" {
			return response, errors.New(sanitizeMessage(response.Error))
		}
		return response, errors.New("managed Docker project operation failed")
	}
	return response, nil
}

func (e *ComposeExecutor) compose(ctx context.Context, user hosts.User, host hosts.Host, composeFile, action string, confirm bool) (protocol.DockerResponse, error) {
	if e == nil || e.Docker == nil {
		return protocol.DockerResponse{}, ErrExecutorUnavailable
	}
	request := protocol.DockerRequest{Action: action, ComposeFile: composeFile, Confirm: confirm}
	if err := validateDockerRequestForHost(ctx, e.Docker, user, host, request); err != nil {
		return protocol.DockerResponse{}, err
	}
	return executeDockerForHost(ctx, e.Docker, user, host, request)
}

func (e *ComposeExecutor) ensureCompose(ctx context.Context, user hosts.User, host hosts.Host, log func(string, string) error, report func(AppliedStep) error) error {
	if e == nil || e.Docker == nil {
		return ErrExecutorUnavailable
	}
	statusRequest := protocol.DockerRequest{Action: "status"}
	if err := e.Docker.ValidateRequest(statusRequest); err != nil {
		return err
	}
	status, err := executeDockerForHost(ctx, e.Docker, user, host, statusRequest)
	if err != nil {
		return err
	}
	if !status.Status.Installed || !status.Status.Running {
		return errors.New("Docker 服务不可用")
	}
	if strings.TrimSpace(status.Status.ComposeVersion) != "" {
		return nil
	}
	install := protocol.DockerRequest{Action: "compose_install", Confirm: true}
	if err := e.Docker.ValidateRequest(install); err != nil {
		return err
	}
	response, err := executeDockerForHost(ctx, e.Docker, user, host, install)
	if err != nil {
		return err
	}
	if !response.Success {
		if response.Error != "" {
			return errors.New(response.Error)
		}
		return errors.New("Docker Compose 安装失败")
	}
	if log != nil {
		_ = log("prerequisite", "未检测到 Docker Compose，已通过授权主机连接执行受控安装并完成验证")
	}
	if report != nil {
		if err := report(AppliedStep{ID: "compose-installed", Type: "compose_installed", Executor: "compose", Target: "docker-compose", Action: "install"}); err != nil {
			return err
		}
	}
	return nil
}

func (e *ComposeExecutor) prepareCompose(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string) (string, error) {
	return e.prepareComposeWithReport(ctx, user, host, manifest, taskID, nil)
}

func (e *ComposeExecutor) prepareComposeWithReport(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string, report func(AppliedStep) error) (string, error) {
	if e == nil || e.Files == nil {
		return "", ErrExecutorUnavailable
	}
	data, err := ComposeFile(manifest.ID)
	if e.ComposeProvider != nil {
		data, err = e.ComposeProvider.ComposePayload(ctx, user, host, manifest, taskID)
	}
	if err != nil {
		return "", err
	}
	workspace, composeFile, err := e.workspaceForHost(ctx, user, host, manifest, taskID)
	if err != nil {
		return "", err
	}
	if err := e.Files.Mkdir(ctx, user, host.ID, workspace); err != nil {
		return "", fmt.Errorf("compose workspace mkdir failed: %w", err)
	}
	if report != nil {
		if err := report(AppliedStep{ID: "directory-created", Type: "directory_created", Executor: "file", Target: workspace, Action: "mkdir"}); err != nil {
			return "", err
		}
	}
	if err := e.Files.Upload(ctx, user, host.ID, composeFile, data); err != nil {
		return "", fmt.Errorf("compose file upload failed: %w", err)
	}
	if report != nil {
		if err := report(AppliedStep{ID: "compose-created", Type: "compose_created", Executor: "file", Target: composeFile, Action: "create", Payload: map[string]string{"workspace": workspace}}); err != nil {
			return "", err
		}
	}
	return composeFile, nil
}

func (e *ComposeExecutor) workspace(manifest Manifest, taskID string) (string, string, error) {
	root := ""
	if e != nil && len(e.ComposeRoots) > 0 {
		root = e.ComposeRoots[0]
	}
	if root == "" {
		root = coreDocker.DefaultComposeRoots[0]
	}
	fileName := filepath.Base(filepath.ToSlash(strings.TrimSpace(manifest.Install.ComposeFile)))
	return composeWorkspacePath(root, taskID, fileName)
}

func (e *ComposeExecutor) workspaceForHost(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string) (string, string, error) {
	root := ""
	if e != nil && len(e.ComposeRoots) > 0 {
		root = e.ComposeRoots[0]
	}
	if strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "direct") && e != nil && e.Files != nil {
		if provider, ok := e.Files.(interface {
			ManagedRoots(context.Context, hosts.User, string) (HostManagedRoots, error)
		}); ok {
			managed, err := provider.ManagedRoots(ctx, user, host.ID)
			if err != nil {
				return "", "", fmt.Errorf("resolve direct host application workspace: %w", err)
			}
			if strings.TrimSpace(managed.Compose) != "" {
				root = managed.Compose
			}
		}
	}
	if root == "" {
		root = coreDocker.DefaultComposeRoots[0]
	}
	fileName := filepath.Base(filepath.ToSlash(strings.TrimSpace(manifest.Install.ComposeFile)))
	return composeWorkspacePath(root, taskID, fileName)
}

func (e *ComposeExecutor) composeFileForHost(ctx context.Context, user hosts.User, host hosts.Host, manifest Manifest, taskID string) (string, error) {
	_, composeFile, err := e.workspaceForHost(ctx, user, host, manifest, taskID)
	return composeFile, err
}

func validateDockerRequestForHost(ctx context.Context, docker interface {
	ValidateRequest(protocol.DockerRequest) error
}, user hosts.User, host hosts.Host, request protocol.DockerRequest) error {
	if validator, ok := docker.(interface {
		ValidateRequestForHost(context.Context, hosts.User, string, protocol.DockerRequest) error
	}); ok {
		return validator.ValidateRequestForHost(ctx, user, host.ID, request)
	}
	return docker.ValidateRequest(request)
}

func (e *ComposeExecutor) composeFile(manifest Manifest, taskID string) (string, error) {
	_, composeFile, err := e.workspace(manifest, taskID)
	return composeFile, err
}

func supportedHost(host hosts.Host) error {
	switch strings.ToLower(strings.TrimSpace(host.ConnectionMode)) {
	case "agent", "direct":
		return nil
	default:
		return ErrUnsupportedMode
	}
}

func executeDockerForHost(ctx context.Context, docker interface {
	ValidateRequest(protocol.DockerRequest) error
	Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
}, user hosts.User, host hosts.Host, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if docker == nil {
		return protocol.DockerResponse{}, ErrExecutorUnavailable
	}
	if modeExecutor, ok := docker.(interface {
		ExecuteWithMode(context.Context, hosts.User, string, string, protocol.DockerRequest) (protocol.DockerResponse, error)
	}); ok {
		mode := strings.ToLower(strings.TrimSpace(host.ConnectionMode))
		if mode == "direct" {
			// Host records use "direct" while the Docker Controller's durable
			// transport contract names that same channel "ssh".
			mode = "ssh"
		}
		return modeExecutor.ExecuteWithMode(ctx, user, host.ID, mode, request)
	}
	return docker.Execute(ctx, user, host.ID, request)
}

func sanitizeMessage(value string) string {
	value = strings.TrimSpace(value)
	if value == "" {
		return "远程执行器未返回错误详情"
	}
	return value
}

// How long a service has to stay up after its first health check.
const composeSettleLooks = 3

var composeSettleInterval = 5 * time.Second

func composeOutputHealthy(response protocol.DockerResponse, service string) bool {
	service = strings.ToLower(strings.TrimSpace(service))
	for _, container := range response.Containers {
		if service != "" && !strings.Contains(strings.ToLower(container.Name), service) {
			continue
		}
		status := strings.ToLower(strings.TrimSpace(container.Status))
		if strings.Contains(status, "paused") {
			continue
		}
		if strings.Contains(status, "up") || strings.Contains(status, "running") {
			return true
		}
	}
	for _, line := range strings.Split(strings.ToLower(response.Output), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "name ") || strings.HasPrefix(line, "---") {
			continue
		}
		if service != "" && !strings.Contains(line, service) {
			continue
		}
		if strings.Contains(line, " up ") || strings.HasSuffix(line, " up") || strings.Contains(line, "running") {
			return true
		}
	}
	return false
}
