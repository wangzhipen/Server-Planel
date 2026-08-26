package deployment

import (
	"context"
	"errors"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var ErrAgentOnly = errors.New("deployment requires an Agent-connected host")

type Environment struct {
	OS              string `json:"os"`
	OSVersion       string `json:"osVersion"`
	PackageManager  string `json:"packageManager"`
	DockerInstalled bool   `json:"dockerInstalled"`
	DockerVersion   string `json:"dockerVersion"`
}

type EnvironmentDetector interface {
	Detect(context.Context, hosts.User, hosts.Host) (Environment, error)
}

type AgentEnvironmentDetector struct {
	Agents interface {
		ByHost(context.Context, string) (agent.Record, error)
	}
	Docker interface {
		ValidateRequest(protocol.DockerRequest) error
		Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
	}
}

func (d AgentEnvironmentDetector) Detect(ctx context.Context, user hosts.User, host hosts.Host) (Environment, error) {
	if strings.ToLower(strings.TrimSpace(host.ConnectionMode)) != "agent" {
		return Environment{}, ErrAgentOnly
	}
	result := Environment{OS: normalizeOS(host.OS), OSVersion: "unknown", PackageManager: packageManagerFor(host.OS)}
	if d.Agents == nil {
		return result, nil
	}
	record, err := d.Agents.ByHost(ctx, host.ID)
	if err != nil {
		return Environment{}, err
	}
	if record.Identity.OS != "" {
		result.OS = normalizeOS(record.Identity.OS)
	}
	if record.Identity.OSVersion != "" {
		result.OSVersion = record.Identity.OSVersion
	}
	result.PackageManager = packageManagerFor(result.OS)
	for _, capability := range record.Identity.Capabilities {
		capability = strings.TrimSpace(capability)
		if strings.EqualFold(capability, "docker") || strings.EqualFold(capability, "docker_management") {
			result.DockerInstalled = true
		}
	}
	if d.Docker != nil {
		request := protocol.DockerRequest{Action: "status"}
		if err := d.Docker.ValidateRequest(request); err == nil {
			if response, err := d.Docker.Execute(ctx, user, host.ID, request); err == nil && response.Success && response.Status.Installed {
				result.DockerInstalled = true
				result.DockerVersion = response.Status.Version
			}
		}
	}
	return result, nil
}

type StaticEnvironmentDetector Environment

func (d StaticEnvironmentDetector) Detect(context.Context, hosts.User, hosts.Host) (Environment, error) {
	return Environment(d), nil
}

func normalizeOS(value string) string {
	lower := strings.ToLower(strings.TrimSpace(value))
	switch {
	case strings.Contains(lower, "ubuntu"):
		return "ubuntu"
	case strings.Contains(lower, "debian"):
		return "debian"
	case strings.Contains(lower, "centos"), strings.Contains(lower, "rocky"), strings.Contains(lower, "rhel"):
		return "centos"
	default:
		return lower
	}
}

func packageManagerFor(osName string) string {
	switch normalizeOS(osName) {
	case "ubuntu", "debian":
		return "apt"
	case "centos":
		return "yum"
	default:
		return "unknown"
	}
}

func compatible(manifest Manifest, env Environment) bool {
	if len(manifest.Requirements.OS) > 0 && !containsFold(manifest.Requirements.OS, env.OS) {
		return false
	}
	if len(manifest.Requirements.PackageManagers) > 0 && !containsFold(manifest.Requirements.PackageManagers, env.PackageManager) {
		return false
	}
	return strings.EqualFold(manifest.Requirements.Docker, "required") == env.DockerInstalled || !strings.EqualFold(manifest.Requirements.Docker, "required")
}

func containsFold(values []string, wanted string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), strings.TrimSpace(wanted)) {
			return true
		}
	}
	return false
}
