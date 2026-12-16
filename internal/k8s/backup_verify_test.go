package k8s

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

func TestBackupVerificationDryRunsEveryObjectInASandboxAndRemovesIt(t *testing.T) {
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	objects := []map[string]any{
		{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "settings", "namespace": "shop", "uid": "u1"}, "data": map[string]any{"mode": "prod"}},
		{"apiVersion": "v1", "kind": "Service", "metadata": map[string]any{"name": "web", "namespace": "shop"}, "spec": map[string]any{"type": "NodePort", "clusterIP": "10.43.0.9", "ports": []any{map[string]any{"port": 80, "nodePort": 30080}}}},
		{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "web", "namespace": "shop"}, "spec": map[string]any{"replicas": 1}},
		{"apiVersion": "example.com/v1", "kind": "Widget", "metadata": map[string]any{"name": "w", "namespace": "shop"}},
		{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"namespace": "shop"}},
	}
	payload, _ := json.Marshal(objects)
	if _, err := service.Store.DB.ExecContext(ctx, `INSERT INTO k8s_exports (id, cluster_id, namespace, at, objects, size, hash, payload) VALUES (?,?,?,?,?,?,?,?)`,
		"exp-1", "c1", "shop", time.Now().UTC().Format(time.RFC3339), len(objects), len(payload), "", "sealed:"+string(payload)); err != nil {
		t.Fatal(err)
	}

	report, err := service.VerifyClusterBackup(ctx, admin, "c1", BackupVerifyInput{ExportID: "exp-1"})
	if err != nil {
		t.Fatal(err)
	}
	if report.Status != "failed" || report.CheckedObjects != 5 || report.FailedObjects != 2 || report.Namespace != "shop" || !report.CleanedUp {
		t.Fatalf("report=%+v", report)
	}
	problems := []string{}
	for _, issue := range report.Issues {
		problems = append(problems, issue.Kind+"/"+issue.Name)
	}
	if strings.Join(problems, ",") != "ConfigMap/(unnamed),Widget/w" {
		t.Fatalf("issues=%v", report.Issues)
	}
	// Three objects reached the API server as dry runs in the sandbox.
	sandbox := "/namespaces/" + report.SandboxNS + "/"
	tried := 0
	for _, path := range api.memory.dryRuns {
		if !strings.Contains(path, sandbox) {
			t.Errorf("a dry run outside the sandbox: %s", path)
		}
		tried++
	}
	if tried != 3 {
		t.Fatalf("dry runs=%v", api.memory.dryRuns)
	}
	for path := range api.memory.objects {
		if strings.Contains(path, report.SandboxNS) {
			t.Errorf("%s was left behind", path)
		}
	}
	deleted := false
	for _, path := range api.memory.deletes {
		deleted = deleted || path == "/api/v1/namespaces/"+report.SandboxNS
	}
	if !deleted {
		t.Error("the sandbox namespace must be deleted")
	}

	list, _ := service.ListBackupVerifications(ctx, admin, "c1")
	if len(list) != 1 || list[0].ID != report.ID {
		t.Fatalf("the report must be kept: %+v", list)
	}
}

func TestBackupVerificationOfALiveNamespace(t *testing.T) {
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	api.memory.objects["/api/v1/namespaces/shop/configmaps/settings"] = map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "settings", "namespace": "shop"}}
	ctx := context.Background()
	if _, err := service.VerifyClusterBackup(ctx, hosts.User{ID: "u-ro", Role: RoleReadOnly}, "c1", BackupVerifyInput{Namespace: "shop"}); !errors.Is(err, ErrDenied) {
		t.Errorf("read-only users cannot run a drill: %v", err)
	}
	if _, err := service.VerifyClusterBackup(ctx, hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", BackupVerifyInput{Namespace: "shop/../kube-system"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a bad namespace must be refused: %v", err)
	}
	if _, err := service.VerifyClusterBackup(ctx, hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", BackupVerifyInput{ExportID: "missing"}); err == nil {
		t.Error("an unknown export must be refused")
	}
	report, err := service.VerifyClusterBackup(ctx, hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", BackupVerifyInput{Namespace: "shop"})
	if err != nil || report.Status != "passed" || report.CheckedObjects != 1 || len(api.memory.dryRuns) != 1 || !report.CleanedUp {
		t.Fatalf("report=%+v err=%v dryRuns=%v", report, err, api.memory.dryRuns)
	}
}
