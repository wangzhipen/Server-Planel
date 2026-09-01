package monitoring

import (
	"context"
	"strings"

	coredeployment "github.com/dapenginfo/server-panel-v4/internal/deployment"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// EnvironmentSnapshot is the small, non-secret subset of target facts needed
// to decide whether monitoring deployment may proceed.
type EnvironmentSnapshot struct {
	OS              string
	Architecture    string
	Systemd         bool
	SystemdKnown    bool
	DockerInstalled bool
	DockerRunning   bool
	Online          bool
	OnlineKnown     bool
	DiskBytes       int64
	MemoryBytes     int64
	Ports           []int
}

type EnvironmentInspector interface {
	Inspect(context.Context, hosts.User, hosts.Host) (EnvironmentSnapshot, error)
}

// DeploymentEnvironmentInspector adapts the existing Deployment Engine
// detector, keeping monitoring preflight on the same host/Agent capability
// source instead of creating a second remote probing implementation.
type DeploymentEnvironmentInspector struct {
	Detector coredeployment.EnvironmentDetector
}

func NewDeploymentEnvironmentInspector(detector coredeployment.EnvironmentDetector) *DeploymentEnvironmentInspector {
	return &DeploymentEnvironmentInspector{Detector: detector}
}

func (i *DeploymentEnvironmentInspector) Inspect(ctx context.Context, user hosts.User, host hosts.Host) (EnvironmentSnapshot, error) {
	if i == nil || i.Detector == nil {
		return EnvironmentSnapshot{}, nil
	}
	environment, err := i.Detector.Detect(ctx, user, host)
	if err != nil {
		return EnvironmentSnapshot{}, err
	}
	snapshot := EnvironmentSnapshot{
		OS:              environment.OS,
		Architecture:    strings.TrimSpace(environment.Architecture),
		Systemd:         environment.Systemd,
		SystemdKnown:    containsCapability(environment.Capabilities, "systemd"),
		DockerInstalled: environment.DockerInstalled,
		DockerRunning:   environment.DockerRunning,
		Online:          environment.Online,
		OnlineKnown:     environment.OnlineKnown,
		DiskBytes:       environment.DiskBytes,
		MemoryBytes:     environment.MemoryBytes,
		Ports:           append([]int(nil), environment.Ports...),
	}
	return snapshot, nil
}

func containsCapability(values []string, wanted string) bool {
	for _, value := range values {
		if strings.EqualFold(strings.TrimSpace(value), wanted) {
			return true
		}
	}
	return false
}
