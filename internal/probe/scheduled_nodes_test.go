package probe

import (
	"context"
	"testing"
)

// A node deleted since the check was saved must not stop the others from probing.
func TestDeletedNodeDoesNotStopTheOthers(t *testing.T) {
	service := &Service{}
	nodes, missing := service.scheduledNodes(context.Background(), []string{PanelNode, "host:gone"})
	if len(nodes) != 1 || nodes[0].ID != PanelNode {
		t.Fatalf("nodes=%+v", nodes)
	}
	if len(missing) != 1 || missing[0] != "host:gone" {
		t.Fatalf("missing=%v", missing)
	}
}
