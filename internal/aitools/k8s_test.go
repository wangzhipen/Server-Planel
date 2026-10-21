package aitools

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

func TestK8sPodProblem(t *testing.T) {
	var crashing map[string]any
	_ = json.Unmarshal([]byte(`{"metadata":{"name":"web-1","namespace":"shop"},"status":{"phase":"Running",
		"containerStatuses":[{"name":"web","ready":false,"restartCount":7,
			"state":{"waiting":{"reason":"CrashLoopBackOff","message":"back-off DB_PASSWORD=hunter2hunter2"}},
			"lastState":{"terminated":{"reason":"Error","exitCode":1}}}]}}`), &crashing)
	problem := podProblem(crashing)
	if problem == nil || problem["restarts"] != 7.0 {
		t.Fatalf("crashing pod: %+v", problem)
	}
	joined := strings.Join(problem["reasons"].([]string), "\n")
	if !strings.Contains(joined, "CrashLoopBackOff") || !strings.Contains(joined, "code 1") || strings.Contains(joined, "hunter2") {
		t.Fatalf("reasons: %s", joined)
	}
	var healthy map[string]any
	_ = json.Unmarshal([]byte(`{"status":{"phase":"Running","containerStatuses":[{"name":"web","ready":true,"restartCount":0}]}}`), &healthy)
	if podProblem(healthy) != nil {
		t.Fatal("a healthy pod is not a problem")
	}
	var done map[string]any
	_ = json.Unmarshal([]byte(`{"status":{"phase":"Succeeded"}}`), &done)
	if podProblem(done) != nil {
		t.Fatal("a finished job pod is not a problem")
	}
}

func TestK8sToolsScope(t *testing.T) {
	ctx := ai.WithK8sScope(context.Background(), ai.K8sScope{Clusters: []string{"c1"}, Projects: []string{"web"}, ReadOnly: true})
	if err := k8sAllows(ctx, "c1", "web", true); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][2]string{{"c2", "web"}, {"c1", "kube-system"}, {"c1", ""}} {
		if err := k8sAllows(ctx, bad[0], bad[1], true); !errors.Is(err, ai.ErrClusterNotAllowed) {
			t.Fatalf("%v: %v", bad, err)
		}
	}
	if err := k8sAllows(context.Background(), "any", "", true); err != nil {
		t.Fatal("the panel's own assistant has no token scope")
	}
	d := &Deps{}
	if user := d.k8sUser(ctx, ai.LocalCall{UserID: "u", Role: "admin"}); user.Role != "readonly" {
		t.Fatalf("a read-only token acts as readonly in the cluster, got %q", user.Role)
	}
	// YAML outside the token's projects is refused before any cluster call.
	_, _, err := d.k8sPlan(ctx, ai.LocalCall{Arguments: map[string]any{"clusterId": "c1", "yaml": "apiVersion: v1\nkind: ConfigMap\nmetadata:\n  name: x\n  namespace: other\n"}})
	if !errors.Is(err, ai.ErrClusterNotAllowed) {
		t.Fatalf("out-of-project YAML: %v", err)
	}
}

// Container logs given to the model hide the usual secret shapes.
func TestK8sLogRedaction(t *testing.T) {
	log := strings.Join([]string{
		"connecting to postgres://app:hunter2hunter2@db:5432/app",
		"DB_PASSWORD=hunter2hunter2 starting",
		"Authorization: Bearer hunter2hunter2token",
		"-----BEGIN RSA PRIVATE KEY-----\nMIIhunter2\n-----END RSA PRIVATE KEY-----",
		"listening on :8080",
	}, "\n")
	redacted := audit.Redact(log)
	if strings.Contains(redacted, "hunter2") {
		t.Fatalf("leaked: %s", redacted)
	}
	if !strings.Contains(redacted, "listening on :8080") {
		t.Fatalf("ordinary lines stay: %s", redacted)
	}
}
