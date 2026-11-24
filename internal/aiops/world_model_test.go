package aiops

import (
	"strings"
	"testing"
	"time"
)

func TestWorldModelImpactAndPromptContext(t *testing.T) {
	g := WorldGraph{
		GeneratedAt: time.Now().UTC(),
		Nodes: []WorldNode{
			{ID: "host:h1", Kind: "host", Name: "prod-1", Status: "online"},
			{ID: "site:app.example.com", Kind: "site", Name: "app.example.com", Status: "active"},
			{ID: "db:orders", Kind: "database", Name: "orders-pg", Status: "running"},
			{ID: "backup:daily", Kind: "backup_policy", Name: "daily-pg", Status: "enabled"},
		},
		Edges: []WorldEdge{
			{From: "site:app.example.com", To: "host:h1", Relation: "runs_on"},
			{From: "db:orders", To: "host:h1", Relation: "runs_on"},
			{From: "db:orders", To: "backup:daily", Relation: "protected_by"},
		},
	}

	impact := ComputeImpact(g, "host:h1")
	if len(impact.ImpactedNodes) != 3 {
		t.Fatalf("expected 3 impacted nodes, got %d", len(impact.ImpactedNodes))
	}
	if !impact.HasBackupCoverage {
		t.Fatal("expected backup coverage via connected backup_policy")
	}

	prompt := RenderWorldPromptContext(g, 500)
	if !strings.Contains(prompt, "prod-1") || !strings.Contains(prompt, "orders-pg") {
		t.Fatalf("unexpected world prompt context: %s", prompt)
	}
}
