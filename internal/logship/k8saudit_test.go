package logship

import (
	"strings"
	"testing"
	"time"
)

func TestK8sAuditLine(t *testing.T) {
	now := time.Date(2026, 11, 18, 8, 0, 0, 0, time.UTC)
	cases := []struct {
		line, kind, actor, via, target, outcome string
	}{
		{`{"stage":"ResponseComplete","verb":"patch","user":{"username":"system:serviceaccount:server-panel-system:server-panel"},"impersonatedUser":{"username":"sp:alice"},"sourceIPs":["10.0.0.5"],"objectRef":{"resource":"deployments","namespace":"default","name":"web","apiGroup":"apps"},"responseStatus":{"code":200},"stageTimestamp":"2026-11-18T07:59:00.123456Z"}`, KindK8sWrite, "alice", "panel", "default/deployments/web", success},
		{`{"stage":"ResponseComplete","verb":"delete","user":{"username":"kubernetes-admin"},"userAgent":"kubectl/v1.34.1","objectRef":{"resource":"configmaps","namespace":"prod","name":"app"},"responseStatus":{"code":200}}`, KindK8sDelete, "kubernetes-admin", "outside", "prod/configmaps/app", success},
		{`{"stage":"ResponseComplete","verb":"get","user":{"username":"ci-bot"},"objectRef":{"resource":"secrets","namespace":"prod","name":"db"},"responseStatus":{"code":403}}`, KindK8sSecretRead, "ci-bot", "outside", "prod/secrets/db", failure},
		{`{"stage":"ResponseComplete","verb":"create","user":{"username":"kubernetes-admin"},"objectRef":{"resource":"clusterrolebindings","name":"x","apiGroup":"rbac.authorization.k8s.io"},"responseStatus":{"code":201}}`, KindK8sRBAC, "kubernetes-admin", "outside", "clusterrolebindings/x", success},
		{`{"stage":"ResponseComplete","verb":"create","user":{"username":"bob"},"objectRef":{"resource":"pods","subresource":"exec","namespace":"default","name":"web-1"},"responseStatus":{"code":101}}`, KindK8sExec, "bob", "outside", "default/pods/exec/web-1", success},
	}
	for _, item := range cases {
		event, ok := K8sAuditLine(item.line, now)
		if !ok || event.Kind != item.kind || event.Actor != item.actor || event.Fields["via"] != item.via || event.Target != item.target || event.Outcome != item.outcome {
			t.Fatalf("%s: %+v", item.line, event)
		}
	}
	event, _ := K8sAuditLine(cases[0].line, now)
	if event.Time != "2026-11-18T07:59:00.123456Z" || event.Origin != "10.0.0.5" {
		t.Fatalf("time/origin: %+v", event)
	}
	for _, line := range []string{
		`{"stage":"ResponseComplete","verb":"update","user":{"username":"system:node:n1"},"objectRef":{"resource":"nodes","name":"n1"}}`,
		`{"stage":"ResponseComplete","verb":"update","user":{"username":"system:serviceaccount:kube-system:replicaset-controller"},"objectRef":{"resource":"pods","namespace":"a","name":"b"}}`,
		`{"stage":"ResponseComplete","verb":"list","user":{"username":"alice"},"objectRef":{"resource":"pods","namespace":"a"}}`,
		`{"stage":"RequestReceived","verb":"create","user":{"username":"alice"},"objectRef":{"resource":"pods","namespace":"a"}}`,
		`not json`,
	} {
		if event, ok := K8sAuditLine(line, now); ok {
			t.Fatalf("should skip %s: %+v", line, event)
		}
	}
}

func TestK8sAuditScript(t *testing.T) {
	script := K8sAuditEnableScript()
	if strings.Contains(script, "\t") {
		t.Fatal("agent scripts must not contain tabs")
	}
	for _, want := range []string{K8sAuditPolicyPath, K8sAuditDropIn, "audit-log-path=" + K8sAuditLogPath, "kube-apiserver-arg+:", "level: Metadata"} {
		if !strings.Contains(script, want) {
			t.Fatalf("script lacks %q", want)
		}
	}
	if strings.Contains(K8sAuditPolicy, "RequestResponse") || strings.Contains(K8sAuditPolicy, "level: Request\n") {
		t.Fatal("the policy must never record request bodies")
	}
}
