package agent

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Audit 2026-12-05: ports and compose worked on Linux hosts but the matrix
// said NOT_SUPPORTED, because the Linux Agent advertises "network" and
// "docker_compose".
func TestCapabilityMatrixReadsLinuxAgentNames(t *testing.T) {
	agent := AgentStatus{Status: "online", Capabilities: []string{"inventory", "monitoring", "processes", "network", "docker", "docker_compose", "systemd", "website", "database_management"}}
	matrix := buildCapabilityMatrix(hosts.Host{Enabled: true, ConnectionMode: "agent"}, agent, nil)
	status := map[string]string{}
	for _, capability := range matrix {
		status[capability.Name] = capability.Status
	}
	for _, name := range []string{"ports", "compose", "software", "services", "websites", "databases"} {
		if status[name] != "SUPPORTED" {
			t.Fatalf("%s: %s", name, status[name])
		}
	}
}
