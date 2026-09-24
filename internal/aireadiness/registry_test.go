package aireadiness

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/mcp"
)

type testSource struct {
	tools []mcp.ToolDefinition
}

func (s testSource) Tools(context.Context) []mcp.ToolDefinition { return s.tools }
func (s testSource) ToolStatus(string) string                   { return "AVAILABLE" }

func sourceFromBuiltins() testSource {
	var tools []mcp.ToolDefinition
	for _, manifest := range mcp.BuiltinManifests() {
		tools = append(tools, manifest.Tools...)
	}
	return testSource{tools: tools}
}

func TestGlobalSoftwareReadinessDoesNotRequireHost(t *testing.T) {
	registry := NewRegistry(sourceFromBuiltins(), Options{Services: map[string]bool{"software": true, "ai_mcp": true}, Runtime: true, Audit: true})
	item := registry.GetForUser(context.Background(), "software", "u1", "member", "")
	if item.Status != Ready || !item.ExecutionReady {
		t.Fatalf("software readiness = %s (%s), want READY", item.Status, item.Reason)
	}
	var install mcp.ToolDefinition
	for _, tool := range sourceFromBuiltins().tools {
		if tool.Name == "software.install" {
			install = tool
		}
	}
	if registry.ToolAvailable(context.Background(), "u1", "member", "", install) {
		t.Fatal("member must not receive software.install")
	}
}

func TestHostReadinessChangesWhenProbeReportsOffline(t *testing.T) {
	registry := NewRegistry(sourceFromBuiltins(), Options{
		Services: map[string]bool{"host": true, "ai_mcp": true}, Runtime: true, Audit: true,
		Probe: func(context.Context, string, string, string) (HostSnapshot, error) {
			return HostSnapshot{Present: true, Online: false, Reason: "HOST_OFFLINE"}, nil
		},
	})
	item := registry.GetForUser(context.Background(), "host", "u1", "admin", "host-1")
	if item.Status != Degraded || item.ExecutionReady || item.Reason != "HOST_OFFLINE" {
		t.Fatalf("offline host readiness = %s (%s), want DEGRADED/HOST_OFFLINE", item.Status, item.Reason)
	}
}

func TestMissingRequiredToolIsUnavailable(t *testing.T) {
	source := sourceFromBuiltins()
	filtered := make([]mcp.ToolDefinition, 0, len(source.tools))
	for _, tool := range source.tools {
		if tool.Name != "docker.container.logs" {
			filtered = append(filtered, tool)
		}
	}
	registry := NewRegistry(testSource{tools: filtered}, Options{Services: map[string]bool{"docker": true, "ai_mcp": true}, Runtime: true, Audit: true})
	item := registry.GetForUser(context.Background(), "docker", "u1", "admin", "host-1")
	if item.Status != Unavailable || item.ExecutionReady || len(item.MissingTools) != 1 || item.MissingTools[0] != "docker.container.logs" {
		t.Fatalf("missing docker tool readiness = %#v, want unavailable with one missing tool", item)
	}
}

func TestDockerMutationToolRequiresLiveBrokerWriteReadiness(t *testing.T) {
	var mutation, readOnly mcp.ToolDefinition
	for _, tool := range sourceFromBuiltins().tools {
		if tool.Name == "docker.container.create" {
			mutation = tool
		}
		if tool.Name == "docker.container.list" {
			readOnly = tool
		}
	}
	for name, writeReady := range map[string]bool{"broker unavailable": false, "broker ready": true} {
		t.Run(name, func(t *testing.T) {
			registry := NewRegistry(sourceFromBuiltins(), Options{Services: map[string]bool{"docker": true, "ai_mcp": true}, Runtime: true, Audit: true, Probe: func(context.Context, string, string, string) (HostSnapshot, error) {
				caps := map[string]bool{"docker": true}
				if writeReady {
					caps["docker.write"] = true
				}
				return HostSnapshot{Present: true, Online: true, Capabilities: caps}, nil
			}})
			if !registry.ToolAvailable(context.Background(), "admin-1", "admin", "host-1", readOnly) {
				t.Fatal("read-only Docker tool unexpectedly hidden")
			}
			if actual := registry.ToolAvailable(context.Background(), "admin-1", "admin", "host-1", mutation); actual != writeReady {
				t.Fatalf("mutation availability=%v want %v", actual, writeReady)
			}
		})
	}
}
