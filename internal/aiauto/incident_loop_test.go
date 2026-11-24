package aiauto

import (
	"context"
	"database/sql"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestInvestigateIncidentLoopAndDBPersistence(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	SetIncidentDB(db)
	defer SetIncidentDB(nil)

	postmortemCalled := false
	inv := InvestigateIncident(context.Background(), IncidentSignal{
		Source:    "k8s_node_not_ready",
		Severity:  "critical",
		HostID:    "host-1",
		ClusterID: "cluster-1",
		Title:     "Node worker-1 NotReady",
		Detail:    "Kubelet stopped posting node status",
	}, IncidentEvidenceProviders{
		HostSummary:   func(context.Context, string) string { return "CPU 96%, Mem 92%" },
		RecentChanges: func(context.Context, string) string { return "kernel sysctl edited 10m ago" },
		K8sSummary:    func(context.Context, string) string { return "1/3 nodes NotReady" },
		OnPostmortem:  func(context.Context, IncidentInvestigation) { postmortemCalled = true },
	})

	if inv.ID == "" || inv.RiskLevel != "L2" || inv.AutoEligible {
		t.Fatalf("unexpected investigation result: %+v", inv)
	}
	if !postmortemCalled {
		t.Fatal("expected OnPostmortem callback to be invoked")
	}
	if len(inv.Evidence) < 4 {
		t.Fatalf("expected >=4 evidence entries, got %d", len(inv.Evidence))
	}
	if !strings.Contains(inv.PostmortemMarkdown, "Node worker-1 NotReady") {
		t.Fatalf("postmortem missing title")
	}

	// Clear in-memory cache to verify DB persistence across restarts.
	incidentMu.Lock()
	recentIncidents = nil
	incidentMu.Unlock()

	recent := RecentIncidents(5)
	if len(recent) != 1 || recent[0].ID != inv.ID {
		t.Fatalf("expected investigation to be loaded from DB after memory reset, got %+v", recent)
	}
}
