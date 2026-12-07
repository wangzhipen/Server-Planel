// Health checks of installed applications, at install and while they run.

package appcenter

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	coreapp "github.com/dapenginfo/server-panel-v4/internal/appcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// VerifyHealth performs the same loopback-only health probe used by the
// application lifecycle. It is exposed as a narrow restore boundary so a
// backup restore cannot report success from file transfer alone.
func (s *Service) VerifyHealth(ctx context.Context, actor hosts.User, id string) error {
	item, err := s.GetInstance(ctx, actor, id)
	if err != nil {
		return err
	}
	if item.Status == coreapp.InstanceRunning && item.Health.Status == "healthy" && item.Health.CheckedAt != "" {
		return nil
	}
	_, err = s.verifyHealthForInstance(ctx, actor, item)
	return err
}

// healthFailuresBeforeDegraded rides out one missed check, such as a restart.
const healthFailuresBeforeDegraded = 2

const runningHealthFailed = "运行中健康检查失败"

// RunHealthChecks re-checks running applications until ctx ends, so that a
// container stopped or crashed after deployment no longer shows as healthy.
func (s *Service) RunHealthChecks(ctx context.Context, interval time.Duration) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	failures := map[string]int{}
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.checkRunningHealth(ctx, failures)
		}
	}
}

func (s *Service) checkRunningHealth(ctx context.Context, failures map[string]int) {
	if s.Instances == nil {
		return
	}
	items, err := s.Instances.List(ctx, "", "", "")
	if err != nil {
		return
	}
	actor := hosts.User{ID: "panel-health", Role: "admin"}
	for _, item := range items {
		item, recoveryErr := s.reconcileConfiguration(ctx, actor, item)
		if recoveryErr != nil {
			continue
		}
		recovering := item.Status == coreapp.InstanceDegraded && strings.HasPrefix(item.Health.Reason, runningHealthFailed)
		if item.Status != coreapp.InstanceRunning && !recovering {
			delete(failures, item.ID)
			continue
		}
		probe := item
		probe.Status = coreapp.InstanceRunning
		_, verifyErr := s.verifyHealthForInstance(ctx, actor, probe)
		if verifyErr == nil {
			delete(failures, item.ID)
			continue
		}
		// An unreachable Agent says nothing about the application.
		if !strings.HasPrefix(verifyErr.Error(), "application health check failed") {
			continue
		}
		failures[item.ID]++
		if recovering || failures[item.ID] < healthFailuresBeforeDegraded {
			continue
		}
		item.Status = coreapp.InstanceDegraded
		item.Health = coreapp.AppHealth{Status: "unhealthy", Reason: runningHealthFailed + "：" + redact(verifyErr.Error()), CheckedAt: s.now().UTC().Format(time.RFC3339Nano)}
		item.UpdatedAt = item.Health.CheckedAt
		_, _ = s.Instances.Update(ctx, item)
	}
}

func (s *Service) verifyHealthForInstance(ctx context.Context, actor hosts.User, item coreapp.AppInstance) (coreapp.AppInstance, error) {
	if item.Status != coreapp.InstanceRunning {
		return item, coreapp.ErrConflict
	}
	template, err := s.GetTemplate(ctx, item.TemplateID)
	if err != nil {
		return item, err
	}
	if s.Docker == nil {
		return item, coreapp.ErrUnsupported
	}
	hostPort := 0
	for _, binding := range item.Ports {
		if binding.ContainerPort == template.HealthCheck.Port {
			hostPort = binding.HostPort
			break
		}
	}
	if hostPort < 1 || hostPort > 65535 {
		return item, coreapp.ErrInvalidConfiguration
	}
	request := protocol.DockerRequest{HealthMethod: "GET", ExpectedStatus: 200, HealthTimeout: 10}
	switch template.HealthCheck.Type {
	case "http":
		request.Action = "health_http"
		request.HealthURL = fmt.Sprintf("http://127.0.0.1:%d%s", hostPort, template.HealthCheck.Path)
	case "tcp":
		request.Action = "health_tcp"
		request.HealthURL = fmt.Sprintf("tcp://127.0.0.1:%d", hostPort)
	default:
		return item, coreapp.ErrUnsupported
	}
	response, err := s.Docker.Action(ctx, actor, item.HostID, request)
	if err != nil {
		return item, err
	}
	if !response.Success {
		detail := redact(strings.TrimSpace(response.Error))
		if detail == "" {
			detail = "remote probe returned unsuccessful status"
		}
		return item, fmt.Errorf("application health check failed: %s", detail)
	}
	item.Health = coreapp.AppHealth{Status: "healthy", CheckedAt: s.now().UTC().Format(time.RFC3339Nano)}
	item.UpdatedAt = s.now().UTC().Format(time.RFC3339Nano)
	updated, err := s.Instances.Update(ctx, item)
	return updated, err
}
