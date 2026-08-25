package agent

import (
	"context"
	"testing"

	agentmodel "github.com/dapenginfo/server-panel-v4/internal/agent"
	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/inventory"
)

type fakeAccess struct{}

func (fakeAccess) AuthorizeHost(_ hosts.User, hostID string) (hosts.Host, error) {
	if hostID == "denied" {
		return hosts.Host{}, hosts.ErrDenied
	}
	return hosts.Host{ID: hostID}, nil
}

type fakeAgents struct{}

func (fakeAgents) ByHost(context.Context, string) (agentmodel.Record, error) {
	return agentmodel.Record{AgentID: "agent-1", HostID: "host-1", Version: "8.1.0", Status: "online", Identity: protocol.Identity{OS: "Linux", OSVersion: "24.04", Kernel: "6.8", Architecture: "amd64", Capabilities: []string{"inventory"}}}, nil
}

type fakeInventory struct{}

func (fakeInventory) List(context.Context, string) ([]inventory.Item, error) {
	return []inventory.Item{
		{Category: "software", Key: "docker", Value: `{"installed":true,"status":"active"}`},
		{Category: "software", Key: "nginx", Value: `{"installed":false,"status":"unavailable"}`},
		{Category: "service", Key: "nginx", Value: "inactive"},
		{Category: "cpu", Key: "model", Value: "Intel"},
		{Category: "memory", Key: "total_bytes", Value: "100"},
		{Category: "disk", Key: "/", Value: `{"mount":"/","usage":50}`},
		{Category: "network", Key: "interface:eth0", Value: `{"addresses":["192.0.2.5"]}`},
	}, nil
}

func TestCapabilitiesUsesAgentIdentityInventoryAndHostPermission(t *testing.T) {
	service := NewService(fakeAccess{}, fakeAgents{}, fakeInventory{})
	result, err := service.Capabilities(context.Background(), hosts.User{ID: "member", Role: "member"}, "host-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.HostID != "host-1" || result.Agent.Status != "online" || result.System.Kernel != "6.8" || result.System.CPUModel != "Intel" || result.System.Memory["total_bytes"] != "100" || len(result.System.Disks) != 1 || len(result.System.Network) != 1 || len(result.Software) != 2 || len(result.Services) != 1 {
		t.Fatalf("capability result = %#v", result)
	}
	if result.Software[0].Name != "docker" || !result.Software[0].Installed || result.Services[0].Name != "nginx" {
		t.Fatalf("capability details = %#v %#v", result.Software, result.Services)
	}
	if _, err := service.Capabilities(context.Background(), hosts.User{ID: "member", Role: "member"}, "denied"); err != hosts.ErrDenied {
		t.Fatalf("denied capability error = %v", err)
	}
}
