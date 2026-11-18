package logaudit

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestK8sKindsAcceptedAndRanked(t *testing.T) {
	if !agentSources[SourceK8sAudit] {
		t.Fatal("k8s-audit must be an Agent source")
	}
	event, ok := clean(protocol.LogEvent{Source: SourceK8sAudit, Kind: KindK8sRBAC, Actor: "kubernetes-admin", Outcome: "success", Fields: map[string]string{"via": "outside", "verb": "create"}})
	if !ok || event.Severity != SeverityWarning {
		t.Fatalf("outside RBAC change: %+v", event)
	}
	cases := []struct {
		kind, via, outcome, want string
	}{
		{KindK8sRBAC, "panel", "success", SeverityNotice},
		{KindK8sSecretRead, "outside", "success", SeverityWarning},
		{KindK8sSecretRead, "panel", "failure", SeverityWarning},
		{KindK8sDelete, "outside", "success", SeverityWarning},
		{KindK8sDelete, "panel", "success", SeverityNotice},
		{KindK8sWrite, "outside", "success", SeverityNotice},
		{KindK8sWrite, "panel", "success", SeverityInfo},
		{KindK8sWrite, "panel", "failure", SeverityNotice},
	}
	for _, item := range cases {
		if got := severityFor(item.kind, item.outcome, map[string]string{"via": item.via}); got != item.want {
			t.Fatalf("%s %s %s: %s, want %s", item.kind, item.via, item.outcome, got, item.want)
		}
	}
	if !K8sOutside(KindK8sExec, map[string]string{"via": "outside"}) || K8sOutside(KindLoginSuccess, map[string]string{"via": "outside"}) {
		t.Fatal("K8sOutside")
	}
}
