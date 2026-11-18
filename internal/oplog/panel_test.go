package oplog

import (
	"context"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestPanelSourceAppendsOnceAndStaysPanelOnly(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	at := h.clock.Add(-10 * time.Minute)
	lines := []PanelLine{
		{At: at.Add(time.Minute), Level: "warning", Message: "BackOff Pod default/web-1: restarting failed container"},
		{At: at, Level: "warning", Message: "FailedMount Pod default/db-0: volume not found"},
		{At: at, Level: "warning", Message: "Unhealthy Pod default/db-0: readiness probe failed"},
	}
	if count, err := h.store.AppendPanel(ctx, "host-1", KindK8sEvents, "c1", lines); err != nil || count != 3 {
		t.Fatalf("first append: %d %v", count, err)
	}
	// The same window again stores only what is newer.
	more := append(lines, PanelLine{At: at.Add(2 * time.Minute), Level: "warning", Message: "BackOff again"})
	if count, err := h.store.AppendPanel(ctx, "host-1", KindK8sEvents, "c1", more); err != nil || count != 1 {
		t.Fatalf("second append: %d %v", count, err)
	}
	result, err := h.store.Search(ctx, Query{Sources: []string{"k8s-events:c1"}})
	if err != nil || len(result.Lines) != 4 {
		t.Fatalf("search: %+v %v", result, err)
	}
	// A sources update keeps the panel's source; Agents neither collect
	// nor ship into it.
	h.sources(t, "host-1", Source{Kind: "service", Target: "nginx"})
	accepted, collect, err := h.store.Ingest(ctx, "host-1", nil, []protocol.LogEvent{{Source: "k8s-events:c1", Seq: 99, Message: "forged"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(collect) != 1 || collect[0].Source() != "service:nginx" || accepted["k8s-events:c1"] != 99 {
		t.Fatalf("collect %v accepted %v", collect, accepted)
	}
	result, _ = h.store.Search(ctx, Query{Text: "forged"})
	if len(result.Lines) != 0 {
		t.Fatalf("an Agent wrote into the panel source: %+v", result.Lines)
	}
	sources, _ := h.store.Sources(ctx, "host-1")
	if len(sources) != 2 {
		t.Fatalf("sources %+v", sources)
	}
}
