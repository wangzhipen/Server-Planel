// Package docker contains the V8 Docker business seam. It keeps Host access
// and the existing agent/SSH controller behind a small interface so the V4
// handler can remain unchanged during migration.
package docker

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	core "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/dockerbroker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
	"github.com/goccy/go-yaml"
)

type Controller interface {
	ValidateRequest(protocol.DockerRequest) error
	Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
	Refresh(context.Context, hosts.User, string) (core.Snapshot, error)
	ExecuteWithMode(context.Context, hosts.User, string, string, protocol.DockerRequest) (protocol.DockerResponse, error)
	RefreshWithMode(context.Context, hosts.User, string, string) (core.Snapshot, error)
}

type HostAccess interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

type Service struct {
	controller Controller
	access     HostAccess
	tasks      *taskcenter.Service
	audit      audit.Recorder
	// recovery keeps a recovery point before a container or project is
	// deleted (log-audit design LA7).
	recovery RecoveryHook
}

// RecoveryHook is told before a delete; done is told its outcome. An error
// refuses the delete.
type RecoveryHook func(ctx context.Context, actor hosts.User, hostID string, request protocol.DockerRequest) (done func(error), err error)

// SetRecovery sets the deletion protection hook.
func (s *Service) SetRecovery(hook RecoveryHook) {
	if s != nil {
		s.recovery = hook
	}
}

// ProtectedDelete reports the Docker requests that delete something the
// recycle bin can give back.
func ProtectedDelete(request protocol.DockerRequest) bool {
	switch strings.ToLower(strings.TrimSpace(request.Action)) {
	case "remove", "project_delete":
		return true
	case "project_uninstall":
		return request.DeleteData
	}
	return false
}

func NewService(controller Controller, access HostAccess, tasks *taskcenter.Service, recorder audit.Recorder) *Service {
	return &Service{controller: controller, access: access, tasks: tasks, audit: recorder}
}

func (s *Service) authorize(actor hosts.User, hostID string) (hosts.Host, error) {
	if s == nil || s.controller == nil || s.access == nil {
		return hosts.Host{}, core.ErrUnavailable
	}
	if strings.TrimSpace(hostID) == "" {
		return hosts.Host{}, core.ErrInvalid
	}
	host, err := s.access.AuthorizeHost(actor, hostID)
	if err != nil {
		return hosts.Host{}, err
	}
	return host, nil
}

func (s *Service) Snapshot(ctx context.Context, actor hosts.User, hostID string) (core.Snapshot, error) {
	if _, err := s.authorize(actor, hostID); err != nil {
		return core.Snapshot{}, err
	}
	return s.controller.Refresh(ctx, actor, hostID)
}

func (s *Service) Logs(ctx context.Context, actor hosts.User, hostID string, containerID string, tail int) ([]string, error) {
	if tail <= 0 {
		tail = 200
	}
	response, err := s.Action(ctx, actor, hostID, protocol.DockerRequest{Action: "logs", ContainerID: strings.TrimSpace(containerID), Tail: tail})
	if err != nil {
		return nil, err
	}
	if response.Logs == nil {
		return []string{}, nil
	}
	return response.Logs, nil
}

// actionLevel is the host permission a Docker action needs: reads view,
// changes operate, deletes and teardown manage.
func actionLevel(action string) hosts.Level {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "remove", core.RecoveryInspectAction, "image_remove", "network_remove", "project_delete", "project_uninstall", "project_down", "compose_uninstall", "compose_down", "registry_mirrors_set":
		return hosts.LevelManage
	}
	if IsTrackedMutation(action) {
		return hosts.LevelOperate
	}
	return hosts.LevelView
}

func (s *Service) Action(ctx context.Context, actor hosts.User, hostID string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if request.Action == "project_policy_set" && actor.Role != "admin" {
		return protocol.DockerResponse{}, core.ErrDenied
	}
	request.ProjectOwner = actor.ID

	if _, err := s.authorize(actor, hostID); err != nil {
		return protocol.DockerResponse{}, err
	}
	if err := hosts.RequireLevel(s.access, actor, hostID, actionLevel(request.Action)); err != nil {
		return protocol.DockerResponse{}, core.ErrDenied
	}
	if err := validateRequestForHost(ctx, s.controller, actor, hostID, request); err != nil {
		return protocol.DockerResponse{}, core.ErrInvalid
	}
	if s.recovery != nil && ProtectedDelete(request) {
		done, err := s.recovery(ctx, actor, hostID, request)
		if err != nil {
			return protocol.DockerResponse{}, err
		}
		response, err := s.controller.Execute(ctx, actor, hostID, request)
		if err == nil && !response.Success {
			done(errors.New(response.Error))
		} else {
			done(err)
		}
		return response, err
	}
	return s.controller.Execute(ctx, actor, hostID, request)
}

// hostRequestValidator lets controllers apply the same host-specific
// allowlist during service preflight and execution. Direct SSH paths can be
// derived from the authenticated SFTP home instead of relying on a root-owned
// host path that the SSH account cannot create.
type hostRequestValidator interface {
	ValidateRequestForHost(context.Context, hosts.User, string, protocol.DockerRequest) error
}

func validateRequestForHost(ctx context.Context, controller Controller, actor hosts.User, hostID string, request protocol.DockerRequest) error {
	if validator, ok := controller.(hostRequestValidator); ok {
		return validator.ValidateRequestForHost(ctx, actor, hostID, request)
	}
	return controller.ValidateRequest(request)
}

// IsTrackedMutation identifies operations that change Docker state and must
// be represented by one durable Task Center record. Read-only requests keep
// the direct V8 response shape while writes are accepted asynchronously so an
// HTTP disconnect cannot erase their lifecycle or verification result.
func IsTrackedMutation(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "project_save", "project_policy_set", "project_up", "project_stop", "project_restart", "project_down", "project_delete", "project_uninstall", "create", "start", "stop", "restart", "remove", "image_remove", "image_pull", "container_update", "registry_mirrors_set", "network_create", "network_remove", "compose_install", "compose_uninstall", "compose_up", "compose_down", "compose_pull", "compose_start", "compose_stop", "compose_restart":
		return true
	default:
		return false
	}
}

// SubmitMutation creates exactly one Task Center lifecycle record and runs
// the closed Docker request under the process lifecycle context. The Task is
// authoritative for queued/running/success/failed state; callers must not
// infer completion merely from this accepted response.
func (s *Service) SubmitMutation(ctx context.Context, actor hosts.User, hostID string, request protocol.DockerRequest) (taskcenter.Task, error) {
	return s.SubmitMutationWithAccepted(ctx, actor, hostID, request, nil)
}

// SubmitMutationWithAccepted lets a domain service persist its projection of
// the durable task before the worker can begin. If the callback fails, the
// operation is marked failed and is never executed.
func (s *Service) SubmitMutationWithAccepted(ctx context.Context, actor hosts.User, hostID string, request protocol.DockerRequest, accepted func(taskcenter.Task) error) (taskcenter.Task, error) {
	if !IsTrackedMutation(request.Action) {
		return taskcenter.Task{}, core.ErrInvalid
	}
	// Ownership comes from authentication before validating owner-bound profiles.
	request.ProjectOwner = actor.ID
	host, err := s.authorize(actor, hostID)
	if err != nil {
		return taskcenter.Task{}, err
	}
	if err = validateRequestForHost(ctx, s.controller, actor, hostID, request); err != nil {
		return taskcenter.Task{}, core.ErrInvalid
	}
	if s.tasks == nil {
		return taskcenter.Task{}, core.ErrUnavailable
	}
	if request.Action == "project_policy_set" && actor.Role != "admin" {
		return taskcenter.Task{}, core.ErrDenied
	}
	if err := hosts.RequireLevel(s.access, actor, hostID, actionLevel(request.Action)); err != nil {
		return taskcenter.Task{}, core.ErrDenied
	}
	request.ProjectOwner = actor.ID
	mode := dockerAccessMode(host)
	if mode == "" {
		return taskcenter.Task{}, core.ErrUnavailable
	}
	var done func(error)
	if s.recovery != nil && ProtectedDelete(request) {
		if done, err = s.recovery(ctx, actor, hostID, request); err != nil {
			return taskcenter.Task{}, err
		}
	}
	var once sync.Once
	finish := func(outcome error) {
		if done != nil {
			once.Do(func() { done(outcome) })
		}
	}
	task, err := s.tasks.Create(ctx, taskcenter.Task{
		UserID:   actor.ID,
		Source:   taskcenter.SourceDocker,
		SourceID: taskcenter.EncodeDockerSourceWithMode(hostID, mode, request),
		HostID:   hostID,
		Name:     dockerTaskName(request),
		Message:  "Docker operation accepted",
	})
	if err != nil {
		finish(err)
		return taskcenter.Task{}, err
	}
	if accepted != nil {
		if err = accepted(task); err != nil {
			finish(err)
			persistCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			_, _ = s.tasks.Transition(persistCtx, task.UserID, "admin", task.ID, taskcenter.Failed, "Docker task linkage could not be persisted")
			return task, err
		}
	}
	if err = s.tasks.Run(ctx, task, func(workCtx context.Context) error {
		runErr := s.executeAndVerify(workCtx, actor, task, mode, request)
		finish(runErr)
		return runErr
	}); err != nil {
		finish(err)
		persistCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = s.tasks.Transition(persistCtx, task.UserID, "admin", task.ID, taskcenter.Failed, "Docker task could not start")
		return taskcenter.Task{}, err
	}
	return task, nil
}

func (s *Service) GetTask(ctx context.Context, actor hosts.User, id string) (taskcenter.Task, error) {
	if s == nil || s.tasks == nil {
		return taskcenter.Task{}, core.ErrUnavailable
	}
	return s.tasks.Get(ctx, actor.ID, actor.Role, id)
}

// RunRetry starts an already reserved Docker retry Task through the exact same
// executor and live-state verification path as the original mutation. This
// prevents retries of project operations from succeeding after only a generic
// host refresh.
func (s *Service) RunRetry(ctx context.Context, actor hosts.User, task taskcenter.Task) (taskcenter.Task, error) {
	if s == nil || s.tasks == nil || s.controller == nil || task.ID == "" || task.Source != taskcenter.SourceDocker || task.UserID != actor.ID || task.Status != taskcenter.Queued {
		return taskcenter.Task{}, core.ErrInvalid
	}
	source, err := taskcenter.DecodeDockerSource(task.SourceID)
	if err != nil || source.HostID != task.HostID || source.HostID == "" {
		return taskcenter.Task{}, core.ErrInvalid
	}
	host, err := s.authorize(actor, task.HostID)
	if err != nil {
		return taskcenter.Task{}, err
	}
	request := source.Request
	request.ProjectOwner = actor.ID
	if !IsTrackedMutation(request.Action) || validateRequestForHost(ctx, s.controller, actor, task.HostID, request) != nil {
		return taskcenter.Task{}, core.ErrInvalid
	}
	mode := source.AccessMode
	if mode == "" {
		mode = dockerAccessMode(host)
	}
	if mode != "ssh" && mode != "agent" {
		return taskcenter.Task{}, core.ErrInvalid
	}
	if err = s.tasks.Run(ctx, task, func(workCtx context.Context) error {
		return s.executeAndVerify(workCtx, actor, task, mode, request)
	}); err != nil {
		return taskcenter.Task{}, err
	}
	return s.GetTask(ctx, actor, task.ID)
}

func (s *Service) executeAndVerify(ctx context.Context, actor hosts.User, task taskcenter.Task, mode string, request protocol.DockerRequest) error {
	_, _ = s.tasks.SetStage(ctx, actor.ID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: 10, Name: "execute", Status: "running", Progress: 25, Message: "Docker operation executing"})
	_ = s.tasks.AddLog(ctx, actor.ID, actor.Role, task.ID, "info", "Docker operation executing (mode="+mode+")")
	if _, err := s.controller.ExecuteWithMode(ctx, actor, task.HostID, mode, request); err != nil {
		failure := safeDockerExecutionFailure(err)
		_, _ = s.tasks.SetStage(ctx, actor.ID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: 10, Name: "execute", Status: "failed", Progress: 100, Message: failure})
		_ = s.tasks.AddLog(ctx, actor.ID, actor.Role, task.ID, "error", failure)
		s.recordAudit(ctx, actor, task, request, "failed", failure)
		return errors.New(failure)
	}
	_, _ = s.tasks.SetStage(ctx, actor.ID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: 10, Name: "execute", Status: "success", Progress: 60, Message: "Docker operation completed"})
	_, _ = s.tasks.SetStage(ctx, actor.ID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: 20, Name: "verify", Status: "running", Progress: 75, Message: "Refreshing Docker state"})
	snapshot, err := s.controller.RefreshWithMode(ctx, actor, task.HostID, mode)
	if err == nil {
		err = VerifyMutation(snapshot, request)
	}
	if err == nil && isComposeStateMutation(request.Action) {
		var observed protocol.DockerResponse
		observed, err = s.controller.ExecuteWithMode(ctx, actor, task.HostID, mode, protocol.DockerRequest{Action: "compose_ps", ComposeFile: request.ComposeFile})
		if err == nil {
			if !observed.Success {
				err = errors.New("Compose state refresh failed")
			} else {
				err = VerifyComposeMutation(request, observed.Output)
			}
		}
	}
	if err == nil && strings.HasPrefix(request.Action, "project_") {
		verifyRequest := request
		switch request.Action {
		case "project_save":
			verifyRequest.Action = "project_read"
		case "project_delete":
			verifyRequest.Action = "project_exists"
		case "project_uninstall":
			verifyRequest.DeleteData = false
			if request.DeleteData {
				verifyRequest.Action = "project_exists"
			} else {
				verifyRequest.Action = "project_ps"
			}
		case "project_policy_set":
			verifyRequest.Action = "project_policy_get"
		default:
			verifyRequest.Action = "project_ps"
		}
		var observed protocol.DockerResponse
		observed, err = s.controller.ExecuteWithMode(ctx, actor, task.HostID, mode, verifyRequest)
		if err == nil && !observed.Success {
			err = errors.New("Project state refresh failed")
		}
		if err == nil && (request.Action == "project_up" || request.Action == "project_stop" || request.Action == "project_restart") {
			read := request
			read.Action = "project_read"
			var configuration protocol.DockerResponse
			configuration, err = s.controller.ExecuteWithMode(ctx, actor, task.HostID, mode, read)
			var saved struct {
				ComposeContent string `json:"composeContent"`
			}
			if err == nil && (!configuration.Success || json.Unmarshal([]byte(configuration.Output), &saved) != nil || saved.ComposeContent == "") {
				err = errors.New("Project configuration refresh failed")
			}
			request.ComposeContent = saved.ComposeContent
		}
		if err == nil {
			err = VerifyProjectMutation(request, observed.Output)
		}
		if err == nil && request.Action == "project_uninstall" && !request.DeleteData {
			read := request
			read.Action = "project_read"
			read.DeleteData = false
			var configuration protocol.DockerResponse
			configuration, err = s.controller.ExecuteWithMode(ctx, actor, task.HostID, mode, read)
			var saved struct {
				ComposeContent string `json:"composeContent"`
				DataRetained   bool   `json:"dataRetained"`
			}
			if err == nil && (!configuration.Success || json.Unmarshal([]byte(configuration.Output), &saved) != nil || saved.ComposeContent == "" || !saved.DataRetained) {
				err = errors.New("Project data retention could not be verified")
			}
		}
	}
	if err != nil {
		const failure = "Docker state verification failed"
		_, _ = s.tasks.SetStage(ctx, actor.ID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: 20, Name: "verify", Status: "failed", Progress: 100, Message: failure})
		_ = s.tasks.AddLog(ctx, actor.ID, actor.Role, task.ID, "error", failure)
		s.recordAudit(ctx, actor, task, request, "failed", failure)
		return errors.New(strings.ToLower(failure))
	}
	_, _ = s.tasks.SetStage(ctx, actor.ID, actor.Role, taskcenter.Stage{TaskID: task.ID, Sequence: 20, Name: "verify", Status: "success", Progress: 100, Message: "Docker state verified"})
	s.recordAudit(ctx, actor, task, request, "success", "Docker state verified")
	return nil
}

func isComposeStateMutation(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "compose_up", "compose_down", "compose_start", "compose_stop", "compose_restart":
		return true
	default:
		return false
	}
}

// VerifyComposeMutation checks the project state after the Docker inventory
// refresh. A zero exit from Compose is not enough: the task is successful only
// when every returned container belongs to the requested project and matches
// the requested lifecycle state.
func VerifyComposeMutation(request protocol.DockerRequest, output string) error {
	project := core.ComposeProjectName(request.ComposeFile)
	if project == "" {
		return errors.New("Compose project identity is invalid")
	}
	entries, err := parseComposePS(output)
	if err != nil {
		return errors.New("Compose state verification failed")
	}
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if action == "compose_down" {
		if len(entries) != 0 {
			return errors.New("Compose containers remain after down")
		}
		return nil
	}
	if len(entries) == 0 {
		return errors.New("Compose project has no containers after operation")
	}
	want := "running"
	if action == "compose_stop" {
		want = "exited"
	}
	if action != "compose_up" && action != "compose_start" && action != "compose_restart" && action != "compose_stop" {
		return errors.New("Compose action cannot be state-verified")
	}
	for _, entry := range entries {
		if entry.Project != project || entry.Name == "" || strings.ToLower(strings.TrimSpace(entry.State)) != want {
			return errors.New("Compose project state does not match the requested operation")
		}
	}
	return nil
}

type composePSContainer struct {
	Name    string `json:"Name"`
	Project string `json:"Project"`
	State   string `json:"State"`
	Service string `json:"Service"`
}

func parseComposePS(output string) ([]composePSContainer, error) {
	output = strings.TrimSpace(output)
	if output == "" {
		return []composePSContainer{}, nil
	}
	var entries []composePSContainer
	if err := json.Unmarshal([]byte(output), &entries); err == nil {
		return entries, nil
	}
	// Older Compose releases can emit one JSON object per line. Accept that
	// documented shape while rejecting partial or non-JSON output.
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		var entry composePSContainer
		if err := json.Unmarshal([]byte(line), &entry); err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// safeDockerExecutionFailure preserves only closed, non-sensitive diagnostics
// from the executor. Provider output and host error strings can contain paths,
// registry URLs, or credentials, so unknown values remain a fixed summary.
func safeDockerExecutionFailure(err error) string {
	if err == nil {
		return "Docker operation failed"
	}
	if message := strings.TrimSpace(err.Error()); strings.HasPrefix(message, core.PullFailurePrefix) {
		if len(message) > 900 {
			message = message[:900] + "…"
		}
		return message
	}
	switch strings.ToLower(strings.TrimSpace(err.Error())) {
	case "docker host access denied":
		return "Docker host access was denied"
	case "docker socket access denied for ssh account":
		return "Docker access denied for the host SSH account; configure a restricted Docker broker"
	case "docker host denied the operation":
		return "Docker host denied the operation"
	case "docker agent is unavailable":
		return "Docker Agent is unavailable"
	case "docker access mode changed":
		return "Host access mode changed; refresh Docker state"
	case "project resource budget is exhausted; remove unused managed containers or reduce cpu and memory":
		return "Project resource budget is exhausted; remove unused managed containers or reduce CPU and memory"
	case "docker request is invalid":
		return "Docker request is invalid"
	case "docker operation is not allowed by the restricted broker", "docker broker request denied":
		return "Docker broker rejected the requested action"
	case "restricted docker broker rejected the request":
		return "Restricted Docker broker rejected the request"
	case "restricted docker broker response is invalid":
		return "Restricted Docker broker returned an invalid response"
	case "docker container is no longer available", "container is no longer available":
		return "Docker container is no longer available"
	case "container is not panel-managed or is unavailable":
		return "Docker container is not managed by Server Panel or is unavailable"
	case "restricted docker broker connection failed", "restricted docker broker is unavailable":
		return "Restricted Docker broker is unavailable"
	case "docker operation timed out":
		return "Docker operation timed out"
	case "container image registry is unreachable; check dns and outbound https or select an approved reachable image":
		return "Container image registry is unreachable; check DNS and outbound HTTPS or select an approved reachable image"
	case "container image registry rate limit exceeded; retry manually later or select an approved image":
		return "Container image registry rate limit exceeded; retry manually later or select an approved image"
	case "stop the container before deleting it":
		return "Stop the container before deleting it"
	case "the cpu or memory limit is outside what this host allows":
		return "The CPU or memory limit is outside what this host allows"
	case "the image is in use by a container":
		return "The image is in use by a container"
	case "the network is in use by a container":
		return "The network is in use by a container"
	case "docker's built-in networks cannot be changed":
		return "Docker's built-in networks cannot be changed"
	case "a network or container with this name already exists":
		return "A network or container with this name already exists"
	case "project configuration exceeds the approved image, resource, port or mount policy":
		return "Project configuration exceeds the approved image, resource, port or mount policy"
	case "the image is not on this host's approved list":
		return "The image is not on this host's approved list"
	case "each service must set cpus and mem_limit within this host's limits":
		return "Each service must set cpus and mem_limit within this host's limits"
	case "published ports must name the address, like 127.0.0.1:18080:80, and stay within this host's allowed range":
		return "Published ports must name the address, like 127.0.0.1:18080:80, and stay within this host's allowed range"
	case "the compose file uses a field the panel does not allow":
		return "The Compose file uses a field the panel does not allow"
	case "project configuration is invalid":
		return "Project configuration is invalid"
	case "project no longer meets the administrator policy; review its configuration":
		return "Project no longer meets the administrator policy; review its configuration"
	case "project contains unmanaged containers":
		return "Project contains unmanaged containers"
	case "stop the managed project before changing its uploaded files":
		return "Stop the managed project before changing its uploaded files"
	case "another project operation is active":
		return "Another project operation is active"
	case "managed project data could not be removed":
		return "Managed project data could not be removed"
	case "docker host storage is full":
		return "Docker host storage is full"
	case "docker network could not attach the container; the bridge may be missing, restart docker on the host":
		return "Docker network could not attach the container; the bridge may be missing, restart Docker on the host"
	case "docker engine does not support a required container option":
		return "Docker engine does not support a required container option"
	case "docker runtime could not start the container":
		return "Docker runtime could not start the container"
	case "container start command was not found in the image; check the start command":
		return "Container start command was not found in the image; check the start command"
	case "container exceeds the approved image, resource, port or data directory policy":
		return "Container exceeds the approved image, resource, port or data directory policy"
	case "live memory or cumulative managed resource budget is insufficient":
		return "Live memory or cumulative managed resource budget is insufficient"
	case "container name is already used or could not be checked":
		return "Container name is already used or could not be checked"
	case "administrator image and resource policy is unavailable":
		return "Administrator image and resource policy is unavailable"
	case "another managed operation is active":
		return "Another managed operation is active"
	case "approved image is unavailable after pull":
		return "Approved image is unavailable after pull"
	default:
		return "Docker operation failed"
	}
}

func dockerAccessMode(host hosts.Host) string {
	if strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "direct") {
		return "ssh"
	}
	if strings.EqualFold(strings.TrimSpace(host.ConnectionMode), "agent") {
		return "agent"
	}
	return ""
}

func dockerTaskName(request protocol.DockerRequest) string {
	target := strings.TrimSpace(request.ContainerID)
	// The container's name, when the page sends it, reads better than its
	// id in the task title (found in acceptance, r390: "停止容器 106481e282fa").
	if name := strings.TrimSpace(request.ContainerName); name != "" && containerAction(request.Action) {
		target = name
	}
	if target == "" {
		target = strings.TrimSpace(request.NetworkName)
	}
	if target == "" {
		target = strings.TrimSpace(request.ImageID)
	}
	if target == "" {
		if strings.HasPrefix(request.Action, "project_") {
			target = strings.TrimSpace(request.ProjectName)
		}
	}
	if target == "" {
		return "Docker " + strings.ToLower(strings.TrimSpace(request.Action))
	}
	return "Docker " + strings.ToLower(strings.TrimSpace(request.Action)) + " " + target
}

func containerAction(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "create", "start", "stop", "restart", "remove":
		return true
	}
	return false
}

// VerifyMutation is shared by normal submission and durable retry handling.
// A refreshed snapshot alone is insufficient: the requested container/image
// transition must be visible in that authoritative state before success.
func VerifyMutation(snapshot core.Snapshot, request protocol.DockerRequest) error {
	action := strings.ToLower(strings.TrimSpace(request.Action))
	if action == "image_remove" {
		for _, image := range snapshot.Images {
			if image.ImageID == request.ImageID {
				return errors.New("image remains after removal")
			}
		}
		return nil
	}
	if action == "image_pull" {
		ref := strings.TrimSpace(request.ImageRef)
		if strings.Contains(ref, "@") {
			return nil
		}
		for _, image := range snapshot.Images {
			if normalizeImageName(image.Repository+":"+image.Tag) == normalizeImageName(ref) {
				return nil
			}
		}
		return errors.New("pulled image is not listed on the host")
	}
	if action != "create" && action != "start" && action != "stop" && action != "restart" && action != "remove" {
		// The mandatory refresh above is still required for every Docker write.
		// The closed container actions below add target-specific verification.
		return nil
	}
	target := strings.TrimSpace(request.ContainerID)
	if action == "create" {
		target = strings.TrimSpace(request.ContainerName)
	}
	var found *core.Container
	for i := range snapshot.Containers {
		item := &snapshot.Containers[i]
		if item.ContainerID == target || strings.TrimPrefix(item.Name, "/") == target {
			found = item
			break
		}
	}
	if action == "remove" {
		if found != nil {
			return errors.New("container remains after removal")
		}
		return nil
	}
	if found == nil {
		return errors.New("container missing after operation")
	}
	status := strings.ToLower(found.Status)
	switch action {
	case "create":
		if !strings.Contains(status, "created") && !strings.Contains(status, "up") && !strings.Contains(status, "running") {
			return errors.New("created container has an unexpected state")
		}
	case "start", "restart":
		if !strings.Contains(status, "up") && !strings.Contains(status, "running") {
			return errors.New("container is not running after operation")
		}
	case "stop":
		if !strings.Contains(status, "exited") && !strings.Contains(status, "created") {
			return errors.New("container is not stopped after operation")
		}
	}
	return nil
}

func (s *Service) recordAudit(ctx context.Context, actor hosts.User, task taskcenter.Task, request protocol.DockerRequest, outcome, message string) {
	target := strings.TrimSpace(request.ContainerID)
	if strings.EqualFold(request.Action, "create") {
		target = strings.TrimSpace(request.ContainerName)
	}
	if target == "" {
		target = task.ID
	}
	audit.RecordBestEffort(ctx, s.audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "docker." + strings.ToLower(strings.TrimSpace(request.Action)), HostID: task.HostID, Target: target, Outcome: outcome, Message: message})
}

func VerifyProjectMutation(r protocol.DockerRequest, output string) error {
	switch r.Action {
	case "project_save":
		var stored struct {
			ComposeContent string            `json:"composeContent"`
			ProjectFiles   map[string]string `json:"projectFiles"`
		}
		if json.Unmarshal([]byte(output), &stored) != nil || stored.ComposeContent != r.ComposeContent {
			return errors.New("Project source verification failed")
		}
		if len(stored.ProjectFiles) != len(r.ProjectFiles) {
			return errors.New("Project files verification failed")
		}
		for file, expected := range r.ProjectFiles {
			actual, ok := stored.ProjectFiles[file]
			if !ok || actual != expected {
				return errors.New("Project files verification failed")
			}
		}
	case "project_policy_set":
		var before, after any
		if json.Unmarshal([]byte(r.BrokerPolicy), &before) != nil || json.Unmarshal([]byte(output), &after) != nil {
			return errors.New("Project policy verification failed")
		}
		x, _ := json.Marshal(before)
		y, _ := json.Marshal(after)
		if string(x) != string(y) {
			return errors.New("Project policy does not match")
		}
	case "project_delete":
		var state struct {
			Exists *bool `json:"exists"`
		}
		if json.Unmarshal([]byte(output), &state) != nil || state.Exists == nil || *state.Exists {
			return errors.New("Project data remains after removal")
		}
	case "project_uninstall":
		var state struct {
			Exists *bool `json:"exists"`
		}
		if r.DeleteData {
			if json.Unmarshal([]byte(output), &state) != nil || state.Exists == nil || *state.Exists {
				return errors.New("Project data remains after uninstall")
			}
		} else {
			legacy := r
			legacy.Action = "project_down"
			if err := VerifyProjectMutation(legacy, output); err != nil {
				return err
			}
		}
	case "project_up", "project_stop", "project_restart", "project_down":
		// Compose project names include the authenticated user's stable hash.
		runtimeName, err := dockerbroker.ProjectRuntimeName(r.ProjectOwner, r.ProjectName)
		if err != nil {
			return err
		}
		legacy := protocol.DockerRequest{Action: strings.Replace(r.Action, "project_", "compose_", 1), ComposeFile: "/managed/" + runtimeName + "/compose.yml"}
		if err := VerifyComposeMutation(legacy, output); err != nil {
			return err
		}
		if r.Action != "project_down" {
			var saved struct {
				Services map[string]any `yaml:"services"`
			}
			if yaml.Unmarshal([]byte(r.ComposeContent), &saved) != nil || len(saved.Services) == 0 {
				return errors.New("Expected project services are unavailable")
			}
			entries, err := parseComposePS(output)
			if err != nil {
				return err
			}
			seen := map[string]bool{}
			for _, entry := range entries {
				if _, ok := saved.Services[entry.Service]; !ok || seen[entry.Service] {
					return errors.New("Unexpected or duplicate project service")
				}
				seen[entry.Service] = true
			}
			if len(seen) != len(saved.Services) {
				return errors.New("Project services are missing")
			}
		}
		return nil
	}
	return nil
}

// normalizeImageName drops the implicit Docker Hub registry and library
// namespace so "busybox:1.36" matches "docker.io/library/busybox:1.36".
func normalizeImageName(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	for _, prefix := range []string{"docker.io/", "index.docker.io/", "registry-1.docker.io/"} {
		value = strings.TrimPrefix(value, prefix)
	}
	return strings.TrimPrefix(value, "library/")
}
