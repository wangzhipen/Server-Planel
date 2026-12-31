package aireadiness

import (
	"context"
	"slices"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/mcp"
)

type countedSource struct {
	testSource
	lists, statuses int
}

func (s *countedSource) Tools(context.Context) []mcp.ToolDefinition {
	s.lists++
	return s.tools
}

func (s *countedSource) ToolStatus(string) string {
	s.statuses++
	return "AVAILABLE"
}

func catalogueFixture(online, canWrite bool) (*Registry, *countedSource) {
	source := &countedSource{testSource: sourceFromBuiltins()}
	r := NewRegistry(source, Options{Services: map[string]bool{"host": true, "software": true, "docker": true, "system": true, "monitoring": true, "ai_mcp": true}, Runtime: true, Audit: true,
		Probe: func(context.Context, string, string, string) (HostSnapshot, error) {
			return HostSnapshot{Present: true, Online: online, Capabilities: map[string]bool{"host": true, "docker": true, "docker.write": canWrite, "monitoring": true, "tasks": true, "system": true}}, nil
		}})
	return r, source
}

func individualChecks(ctx context.Context, r *Registry, source ToolSource, role, host string) []mcp.ToolDefinition {
	var out []mcp.ToolDefinition
	for _, tool := range source.Tools(ctx) {
		if r.ToolAvailable(ctx, "user", role, host, tool) {
			out = append(out, tool)
		}
	}
	return out
}

func TestToolListingReadsTheRegistryOnce(t *testing.T) {
	for _, tc := range []struct {
		role, host    string
		online, write bool
	}{
		{"admin", "h", true, true}, {"admin", "h", true, false}, {"admin", "h", false, false},
		{"member", "h", true, true}, {"readonly", "h", true, true}, {"admin", "", false, false},
	} {
		r, source := catalogueFixture(tc.online, tc.write)
		ctx := context.Background()
		want := individualChecks(ctx, r, source, tc.role, tc.host)
		source.lists, source.statuses = 0, 0
		got := r.AvailableTools(ctx, "user", tc.role, tc.host)
		t.Logf("role=%s host=%s definitions=%d available=%d lists=%d statuses=%d", tc.role, tc.host, len(source.tools), len(got), source.lists, source.statuses)
		if !slices.EqualFunc(got, want, func(a, b mcp.ToolDefinition) bool { return a.Name == b.Name }) {
			t.Fatalf("eligibility changed for %+v", tc)
		}
		if source.lists != 1 || source.statuses != len(source.tools) {
			t.Fatalf("lists=%d statuses=%d for %d tools", source.lists, source.statuses, len(source.tools))
		}
	}
}

func BenchmarkToolListing(b *testing.B) {
	r, _ := catalogueFixture(true, true)
	ctx := context.Background()
	b.ReportAllocs()
	for b.Loop() {
		_ = r.AvailableTools(ctx, "user", "admin", "h")
	}
}
