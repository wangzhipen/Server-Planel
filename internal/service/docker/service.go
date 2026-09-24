// Package docker contains the V8 Docker business seam. It keeps Host access
// and the existing agent/SSH controller behind a small interface so the V4
// handler can remain unchanged during migration.
package docker

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	core "github.com/dapenginfo/server-panel-v4/internal/docker"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/taskcenter"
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
	return response.Logs, nil
}

func (s *Service) Action(ctx context.Context, actor hosts.User, hostID string, request protocol.DockerRequest) (protocol.DockerResponse, error) {
	if _, err := s.authorize(actor, hostID); err != nil {
		return protocol.DockerResponse{}, err
	}
	if err := s.controller.ValidateRequest(request); err != nil {
		return protocol.DockerResponse{}, core.ErrInvalid
	}
	return s.controller.Execute(ctx, actor, hostID, request)
}

// IsTrackedMutation identifies operations that change Docker state and must
// be represented by one durable Task Center record. Read-only requests keep
// the direct V8 response shape while writes are accepted asynchronously so an
// HTTP disconnect cannot erase their lifecycle or verification result.
func IsTrackedMutation(action string) bool {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "create", "start", "stop", "restart", "remove", "image_remove", "network_create", "network_remove", "compose_install", "compose_uninstall", "compose_up", "compose_down", "compose_pull", "compose_start", "compose_stop", "compose_restart":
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
	if !IsTrackedMutation(request.Action) {
		return taskcenter.Task{}, core.ErrInvalid
	}
	host, err := s.authorize(actor, hostID)
	if err != nil {
		return taskcenter.Task{}, err
	}
	if err = s.controller.ValidateRequest(request); err != nil {
		return taskcenter.Task{}, core.ErrInvalid
	}
	if s.tasks == nil {
		return taskcenter.Task{}, core.ErrUnavailable
	}
	mode := dockerAccessMode(host)
	if mode == "" {
		return taskcenter.Task{}, core.ErrUnavailable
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
		return taskcenter.Task{}, err
	}
	if err = s.tasks.Run(ctx, task, func(workCtx context.Context) error {
		return s.executeAndVerify(workCtx, actor, task, mode, request)
	}); err != nil {
		persistCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer cancel()
		_, _ = s.tasks.Transition(persistCtx, task.UserID, "admin", task.ID, taskcenter.Failed, "Docker task could not start")
		return taskcenter.Task{}, err
	}
	return task, nil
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

// safeDockerExecutionFailure preserves only closed, non-sensitive diagnostics
// from the executor. Provider output and host error strings can contain paths,
// registry URLs, or credentials, so unknown values remain a fixed summary.
func safeDockerExecutionFailure(err error) string {
	if err == nil {
		return "Docker operation failed"
	}
	switch strings.ToLower(strings.TrimSpace(err.Error())) {
	case "docker host access denied":
		return "Docker host access was denied"
	case "docker host denied the operation":
		return "Docker host denied the operation"
	case "docker agent is unavailable":
		return "Docker Agent is unavailable"
	case "docker access mode changed":
		return "Host access mode changed; refresh Docker state"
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
	case "docker host storage is full":
		return "Docker host storage is full"
	case "docker engine does not support a required container option":
		return "Docker engine does not support a required container option"
	case "docker runtime could not start the container":
		return "Docker runtime could not start the container"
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
	if strings.EqualFold(request.Action, "create") {
		target = strings.TrimSpace(request.ContainerName)
	}
	if target == "" {
		target = strings.TrimSpace(request.NetworkName)
	}
	if target == "" {
		target = strings.TrimSpace(request.ImageID)
	}
	if target == "" {
		return "Docker " + strings.ToLower(strings.TrimSpace(request.Action))
	}
	return "Docker " + strings.ToLower(strings.TrimSpace(request.Action)) + " " + target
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
