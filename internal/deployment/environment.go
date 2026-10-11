package deployment

import (
	"context"
	"errors"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// ErrAgentOnly is retained to identify older persisted deployment failures.
// New deployment plans accept both Agent and Direct hosts.
var ErrAgentOnly = errors.New("deployment requires an Agent-connected host")

type Environment struct {
	OS               string   `json:"os"`
	OSVersion        string   `json:"osVersion"`
	Architecture     string   `json:"architecture"`
	PackageManager   string   `json:"packageManager"`
	DockerInstalled  bool     `json:"dockerInstalled"`
	DockerRunning    bool     `json:"dockerRunning"`
	DockerVersion    string   `json:"dockerVersion"`
	ComposeAvailable bool     `json:"composeAvailable"`
	ComposeCommand   string   `json:"composeCommand"`
	Systemd          bool     `json:"systemd"`
	Capabilities     []string `json:"capabilities"`
	Online           bool     `json:"online"`
	OnlineKnown      bool     `json:"onlineKnown"`
	DirectConnection bool     `json:"-"`
	DiskBytes        int64    `json:"diskBytes"`
	MemoryBytes      int64    `json:"memoryBytes"`
	Ports            []int    `json:"ports"`
}

type PrerequisiteResult struct {
	Available   bool     `json:"available"`
	Missing     []string `json:"missing"`
	Installable []string `json:"installable"`
	Unsupported []string `json:"unsupported"`
	Reason      string   `json:"reason"`
}

// DeploymentPrerequisiteResolver centralizes environment compatibility so
// catalog manifests do not each reimplement host checks.
type DeploymentPrerequisiteResolver struct{}

func (DeploymentPrerequisiteResolver) Resolve(manifest Manifest, env Environment) PrerequisiteResult {
	result := PrerequisiteResult{Available: true}
	if len(manifest.Requirements.OS) > 0 && !containsFold(manifest.Requirements.OS, env.OS) {
		result.Unsupported = append(result.Unsupported, "os")
	}
	if len(manifest.Requirements.PackageManagers) > 0 && !containsFold(manifest.Requirements.PackageManagers, env.PackageManager) {
		result.Unsupported = append(result.Unsupported, "package_manager")
	}
	if strings.EqualFold(strings.TrimSpace(manifest.Requirements.Docker), "required") && !env.DockerInstalled {
		result.Missing = append(result.Missing, "docker")
	}
	if manifest.Install.Mode == "docker-compose" {
		if !env.DockerRunning {
			result.Missing = append(result.Missing, "docker_service")
		}
		if !env.ComposeAvailable {
			result.Missing = append(result.Missing, "docker_compose")
			if env.DockerInstalled {
				result.Installable = append(result.Installable, "docker_compose")
			}
		}
	}
	if len(result.Unsupported) > 0 {
		result.Available = false
		result.Reason = "主机环境不支持该部署"
	} else if len(result.Missing) > 0 {
		result.Available = false
		result.Reason = "主机缺少部署前置依赖"
	}
	return result
}

type EnvironmentDetector interface {
	Detect(context.Context, hosts.User, hosts.Host) (Environment, error)
}

type AgentEnvironmentDetector struct {
	// Fresh authorized capacity at the actual managed data filesystem. Missing
	// or failed probes remain unknown; neither heartbeat nor swap is capacity.
	Resources func(context.Context, hosts.User, hosts.Host) (int64, int64, error)
	Agents    interface {
		ByHost(context.Context, string) (agent.Record, error)
	}
	Docker interface {
		ValidateRequest(protocol.DockerRequest) error
		Execute(context.Context, hosts.User, string, protocol.DockerRequest) (protocol.DockerResponse, error)
	}
}

func (d AgentEnvironmentDetector) Detect(ctx context.Context, user hosts.User, host hosts.Host) (Environment, error) {
	mode := strings.ToLower(strings.TrimSpace(host.ConnectionMode))
	if mode != "agent" && mode != "direct" {
		return Environment{}, ErrUnsupportedMode
	}
	result := Environment{OS: normalizeOS(host.OS), OSVersion: "unknown", PackageManager: packageManagerFor(host.OS), Ports: []int{}, Capabilities: []string{}, DirectConnection: mode == "direct"}
	if mode == "agent" {
		if d.Agents == nil {
			return result, nil
		}
		record, err := d.Agents.ByHost(ctx, host.ID)
		if err != nil {
			return Environment{}, err
		}
		result.OnlineKnown = true
		result.Online = strings.EqualFold(strings.TrimSpace(record.Status), "online")
		if record.Identity.OS != "" {
			result.OS = normalizeOS(record.Identity.OS)
		}
		if record.Identity.OSVersion != "" {
			result.OSVersion = record.Identity.OSVersion
		}
		result.Architecture = strings.TrimSpace(record.Identity.Architecture)
		result.PackageManager = packageManagerFor(result.OS)
		for _, capability := range record.Identity.Capabilities {
			capability = strings.TrimSpace(capability)
			if capability != "" {
				result.Capabilities = append(result.Capabilities, capability)
			}
			if strings.EqualFold(capability, "docker") || strings.EqualFold(capability, "docker_management") {
				result.DockerInstalled = true
			}
			if strings.EqualFold(capability, "docker_compose") {
				result.ComposeAvailable = true
			}
			if strings.EqualFold(capability, "systemd") {
				result.Systemd = true
			}
		}
	}
	if d.Docker != nil {
		request := protocol.DockerRequest{Action: "status"}
		if err := d.Docker.ValidateRequest(request); err == nil {
			response, probeErr := executeDockerForHost(ctx, d.Docker, user, host, request)
			if mode == "direct" {
				// A live structured Docker status probe is also the Direct SSH
				// connectivity check. This lets preflight distinguish an
				// unreachable host from a reachable host without Docker.
				result.OnlineKnown = true
				result.Online = probeErr == nil
			}
			if probeErr == nil && response.Success && response.Status.Installed {
				result.DockerInstalled = true
				result.Capabilities = appendCapability(result.Capabilities, "docker_management")
				result.DockerRunning = response.Status.Running
				result.DockerVersion = response.Status.Version
				result.ComposeAvailable = strings.TrimSpace(response.Status.ComposeVersion) != ""
				if result.ComposeAvailable {
					result.Capabilities = appendCapability(result.Capabilities, "docker_compose")
					result.ComposeCommand = "docker compose"
					if strings.Contains(strings.ToLower(response.Status.ComposeVersion), "docker-compose") {
						result.ComposeCommand = "docker-compose"
					}
				}
			}
		}
	}
	if d.Resources != nil {
		disk, memory, err := d.Resources(ctx, user, host)
		if err == nil && disk >= 0 && memory >= 0 {
			result.DiskBytes, result.MemoryBytes = disk, memory
		}
	}
	return result, nil
}

func appendCapability(values []string, value string) []string {
	for _, item := range values {
		if strings.EqualFold(item, value) {
			return values
		}
	}
	return append(values, value)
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
	case strings.Contains(lower, "centos"), strings.Contains(lower, "rocky"), strings.Contains(lower, "alma"), strings.Contains(lower, "rhel"), strings.Contains(lower, "alinux"), strings.Contains(lower, "anolis"):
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
