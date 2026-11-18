package auditrules

import (
	"context"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/logaudit"
)

func TestK8sOutsideRule(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC)
	engine, _ := testEngine(t, &now)
	outside := func(verb, resource string) map[string]string {
		return map[string]string{"via": "outside", "verb": verb, "resource": resource}
	}
	events := []logaudit.Event{
		{ID: "k1", Kind: logaudit.KindK8sRBAC, Actor: "kubernetes-admin", Target: "clusterrolebindings/evil", Fields: outside("create", "clusterrolebindings"), At: now},
		{ID: "k2", Kind: logaudit.KindK8sRBAC, Actor: "alice", Target: "clusterrolebindings/ok", Fields: map[string]string{"via": "panel", "verb": "create"}, At: now},
		{ID: "k3", Kind: logaudit.KindK8sWrite, Actor: "kubernetes-admin", Target: "default/deployments/web", Fields: outside("patch", "deployments"), At: now},
		{ID: "k4", Kind: logaudit.KindK8sWrite, Actor: "kubernetes-admin", Target: "default/ingresses/web", Fields: outside("update", "ingresses"), At: now},
		{ID: "k5", Kind: logaudit.KindK8sSecretRead, Actor: "ci", Target: "default/secrets/db", Outcome: "failure", Fields: outside("get", "secrets"), At: now},
		{ID: "k6", Kind: logaudit.KindK8sExec, Actor: "bob", Target: "default/pods/exec/web-1", Fields: outside("create", "pods/exec"), At: now},
	}
	engine.OnHostEvents(ctx, "h1", events, nil)
	list := findings(t, engine, RuleK8sOutside)
	got := map[string]bool{}
	for _, finding := range list {
		got[finding.Params["target"]] = true
	}
	if len(list) != 3 || !got["clusterrolebindings/evil"] || !got["default/ingresses/web"] || !got["default/pods/exec/web-1"] {
		t.Fatalf("k8s outside findings: %+v", list)
	}
}
