package k8s

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func objectOfKind(objects []map[string]any, kind string) map[string]any {
	for _, object := range objects {
		if str(object, "kind") == kind {
			return object
		}
	}
	return nil
}

func TestLogRetentionSettingsStayInBounds(t *testing.T) {
	for _, c := range []struct{ days, gib, wantDays, wantGiB int }{
		{0, 0, logRetentionDefaultDays, logRetentionDefaultGiB},
		{400, 1, logRetentionMaxDays, logRetentionMinGiB},
		{30, 9000, 30, logRetentionMaxGiB},
	} {
		got := normalizeLogRetentionInput(LogRetentionInstallInput{RetentionDays: c.days, DiskLimitGiB: c.gib})
		if got.RetentionDays != c.wantDays || got.DiskLimitGiB != c.wantGiB {
			t.Errorf("%d days %d GiB → %+v", c.days, c.gib, got)
		}
	}
	objects := buildLogRetentionObjects(LogRetentionInstallInput{RetentionDays: 14, DiskLimitGiB: 20, StorageClass: "fast"})
	sts := objectOfKind(objects, "StatefulSet")
	if !strings.Contains(fmt.Sprint(dig(sts, "spec", "template")), "-retentionPeriod=14d") ||
		str(sts, "metadata", "annotations", "server-panel.io/disk-limit-gib") != "20" {
		t.Fatalf("statefulset=%v", sts)
	}
	claim := anyList(dig(sts, "spec", "volumeClaimTemplates"))[0].(map[string]any)
	if str(claim, "spec", "storageClassName") != "fast" || str(claim, "spec", "resources", "requests", "storage") != "20Gi" {
		t.Fatalf("claim=%v", claim)
	}
}

// Fluent Bit tags each line with its namespace and pod by asking the API
// server, so its pods run as an account that may read pods and namespaces.
func TestFluentBitMayReadPodsAndNamespaces(t *testing.T) {
	objects := buildLogRetentionObjects(LogRetentionInstallInput{})
	daemonSet := objectOfKind(objects, "DaemonSet")
	account := str(daemonSet, "spec", "template", "spec", "serviceAccountName")
	if account == "" || account == "default" {
		t.Fatal("Fluent Bit needs its own service account")
	}
	binding := objectOfKind(objects, "ClusterRoleBinding")
	subjects := anyList(binding["subjects"])
	if len(subjects) != 1 || str(subjects[0].(map[string]any), "name") != account || str(subjects[0].(map[string]any), "namespace") != logRetentionNS {
		t.Fatalf("binding=%v", binding)
	}
	role := objectOfKind(objects, "ClusterRole")
	if str(binding, "roleRef", "name") != str(role, "metadata", "name") {
		t.Fatal("the binding must name the role")
	}
	rules := fmt.Sprint(role["rules"])
	if !strings.Contains(rules, "pods") || !strings.Contains(rules, "namespaces") || strings.ContainsAny(rules, "*") ||
		strings.Contains(rules, "create") || strings.Contains(rules, "delete") || strings.Contains(rules, "secrets") {
		t.Fatalf("read pods and namespaces, nothing more: %s", rules)
	}
	if objectOfKind(objects, "ServiceAccount") == nil {
		t.Fatal("the account itself must be created")
	}
	config := str(objectOfKind(objects, "ConfigMap"), "data", "fluent-bit.conf")
	if !strings.Contains(config, "Name                kubernetes") || !strings.Contains(config, "_stream_fields=kubernetes.namespace_name") {
		t.Fatal("lines are tagged with the namespace and stored by it")
	}
}

func TestInstallingLogRetentionAndReadingItsStatus(t *testing.T) {
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	api.memory.applied = func(_ *memoryStore, _ string, object map[string]any) {
		switch str(object, "kind") {
		case "StatefulSet":
			object["status"] = map[string]any{"readyReplicas": 1}
		case "DaemonSet":
			object["status"] = map[string]any{"numberReady": 2, "desiredNumberScheduled": 2}
		}
	}
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	before, err := service.LogRetentionStatus(ctx, admin, "c1")
	if err != nil || before.Installed || before.NoteEn == "" {
		t.Fatalf("before=%+v err=%v", before, err)
	}
	operator := hosts.User{ID: "u-op", Role: "operator"}
	if _, _, err := service.PlanLogRetention(ctx, operator, "c1", LogRetentionInstallInput{}); !errors.Is(err, ErrDenied) {
		t.Errorf("only administrators install the log stack: %v", err)
	}
	if _, err := service.ApplyLogRetention(ctx, operator, "c1", LogRetentionInstallInput{}); !errors.Is(err, ErrDenied) {
		t.Errorf("only administrators install the log stack: %v", err)
	}
	input := LogRetentionInstallInput{RetentionDays: 30, DiskLimitGiB: 50}
	plan, _, err := service.PlanLogRetention(ctx, admin, "c1", input)
	if err != nil || plan.Blocked {
		t.Fatalf("plan=%+v err=%v", plan, err)
	}
	input.Digest = plan.Digest
	for _, need := range plan.Decision.Confirmations {
		input.Confirmed = append(input.Confirmed, fmt.Sprintf("%d:%s", need.Index, need.Code))
	}
	if _, err := service.ApplyLogRetention(ctx, admin, "c1", input); err != nil {
		t.Fatal(err)
	}
	status, err := service.LogRetentionStatus(ctx, admin, "c1")
	if err != nil || !status.Installed || !status.Ready || status.RetentionDays != 30 || status.DiskLimitGiB != 50 || status.CollectorReady != "2/2" {
		t.Fatalf("status=%+v err=%v", status, err)
	}
	if api.memory.get("/apis/rbac.authorization.k8s.io/v1/clusterrolebindings/server-panel-fluent-bit") == nil {
		t.Fatal("the collector's binding must be applied")
	}
}

func TestQueryingStoredLogs(t *testing.T) {
	query := buildLogsQL(LogRetentionQueryInput{Namespace: `shop" OR "x`, Pod: "web-1\n", Keyword: "timeout", SinceMinutes: 999999})
	if query != `_time:43200m kubernetes.namespace_name:="shop OR x" kubernetes.pod_name:"web-1" "timeout"` {
		t.Fatalf("query=%s", query)
	}
	if buildLogsQL(LogRetentionQueryInput{}) != "_time:60m" {
		t.Fatal("the last hour by default")
	}
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	api.memory.objects["/api/v1/namespaces/"+logRetentionNS+"/services/"+logRetentionService+":9428/proxy/select/logsql/query"] = map[string]any{
		"_msg": "GET /health 200", "_time": "2026-12-16T10:00:00Z", "kubernetes.namespace_name": "shop", "kubernetes.pod_name": "web-1", "kubernetes.container_name": "web",
	}
	result, err := service.QueryStoredLogs(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", LogRetentionQueryInput{Namespace: "shop"})
	if err != nil || len(result.Lines) != 1 {
		t.Fatalf("result=%+v err=%v", result, err)
	}
	line := result.Lines[0]
	if line.Namespace != "shop" || line.Pod != "web-1" || line.Container != "web" || line.Message != "GET /health 200" {
		t.Fatalf("line=%+v", line)
	}
	if lines := parseVictoriaLogsJSONLines([]byte("not json\n\n{\"_msg\":\"ok\"}\n")); len(lines) != 1 || lines[0].Message != "ok" || lines[0].Time == "" {
		t.Fatalf("lines=%+v", lines)
	}
}

// The guard lets the panel read the log store's query endpoint and nothing
// else of that service.
func TestTheGuardOpensOnlyTheLogQuery(t *testing.T) {
	base := "/api/v1/namespaces/" + logRetentionNS + "/services/" + logRetentionService + ":9428/proxy/"
	if err := AllowPath("GET", base+"select/logsql/query", nil); err != nil {
		t.Fatalf("the query must be allowed: %v", err)
	}
	for _, c := range []struct{ method, path string }{
		{"POST", base + "select/logsql/query"},
		{"GET", base + "insert/jsonline"},
		{"GET", base + "internal/force_merge"},
		{"GET", "/api/v1/namespaces/shop/services/" + logRetentionService + ":9428/proxy/select/logsql/query"},
		{"GET", "/api/v1/namespaces/" + logRetentionNS + "/services/other:9428/proxy/select/logsql/query"},
	} {
		if AllowPath(c.method, c.path, nil) == nil {
			t.Errorf("%s %s must stay closed", c.method, c.path)
		}
	}
}
