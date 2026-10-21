package k8s

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type auditLog struct {
	mu     sync.Mutex
	events []audit.Event
}

func (a *auditLog) Record(_ context.Context, event audit.Event) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, event)
	return nil
}

// Secret values never leave through any exit: lists, details, the live
// stream, plans, the change log, Secret revealing to the wrong people, and
// the audit log. "s3cr3t" (base64 czNjcjN0) and "n3wv4lue" stand for
// values that must not appear.
func TestNoExitLeaksSecretValues(t *testing.T) {
	service, api, cluster := newTestService(t)
	api.memory = newMemoryStore()
	log := &auditLog{}
	service.Audit = log
	put := func(path string, object map[string]any) { api.memory.objects[path] = object }
	put("/api/v1/namespaces/shop/secrets/db", map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "db", "namespace": "shop",
		"annotations": map[string]any{"kubectl.kubernetes.io/last-applied-configuration": `{"data":{"password":"czNjcjN0"}}`}}, "data": map[string]any{"password": "czNjcjN0"}})
	put("/api/v1/namespaces/shop/configmaps/app", map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "app", "namespace": "shop"}, "data": map[string]any{"DB_PASSWORD": "s3cr3t", "mode": "prod"}})
	put("/apis/apps/v1/namespaces/shop/deployments/db", map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": map[string]any{"name": "db", "namespace": "shop"},
		"spec": map[string]any{"template": map[string]any{"spec": map[string]any{"containers": []any{map[string]any{"name": "db", "image": "mysql:8",
			"env": []any{map[string]any{"name": "MYSQL_ROOT_PASSWORD", "value": "s3cr3t"}}, "args": []any{"--password=s3cr3t"}}}}}}})
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	leaks := func(where string, value any) {
		t.Helper()
		data, _ := json.Marshal(value)
		for _, secret := range []string{"s3cr3t", "czNjcjN0", "n3wv4lue", "bjN3djRsdWU="} {
			if strings.Contains(string(data), secret) {
				t.Fatalf("%s leaks %s: %s", where, secret, data)
			}
		}
	}

	for _, resource := range []string{"secrets", "configmaps", "deployments"} {
		list, err := service.List(ctx, admin, cluster.ID, resource, ListOptions{Namespace: "shop"})
		if err != nil || len(list.Items) == 0 {
			t.Fatalf("list %s: %+v %v", resource, list, err)
		}
		leaks("list "+resource, list)
		for _, item := range list.Items {
			detail, err := service.Get(ctx, admin, cluster.ID, resource, "shop", str(item, "metadata", "name"))
			if err != nil {
				t.Fatal(err)
			}
			leaks("detail "+resource, detail)
		}
	}

	// Changing a Secret: the plan and the change log name the key only.
	changed := map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "db", "namespace": "shop"}, "data": map[string]any{"password": "bjN3djRsdWU="}}
	plan, err := service.Plan(ctx, admin, cluster.ID, []map[string]any{changed})
	if err != nil {
		t.Fatal(err)
	}
	leaks("plan", plan)
	if len(plan.Objects) != 1 || len(plan.Objects[0].ChangedSecretKeys) != 1 {
		t.Fatalf("the plan names the changed key: %+v", plan.Objects)
	}
	if _, err := service.Apply(ctx, admin, cluster.ID, ApplyInput{Objects: []map[string]any{changed}, Digest: plan.Digest}); err != nil {
		t.Fatal(err)
	}
	changes, _ := service.Changes(ctx, admin, cluster.ID, Target{Resource: "secrets", Namespace: "shop", Name: "db"})
	if len(changes) != 1 || !strings.Contains(changes[0].Summary, "password") {
		t.Fatalf("change log: %+v", changes)
	}
	leaks("change log", changes)

	// Revealing: read-only users and operators without the grant get nothing.
	for _, user := range []hosts.User{{ID: "u-ro", Role: RoleReadOnly}, {ID: "u-m", Role: RoleMember}} {
		if value, err := service.RevealSecret(ctx, user, cluster.ID, "shop", "db", "password"); err == nil || value != "" {
			t.Fatalf("%s revealed %q", user.Role, value)
		}
	}
	if value, err := service.RevealSecret(ctx, admin, cluster.ID, "shop", "db", "password"); err != nil || value != "n3wv4lue" {
		t.Fatalf("an administrator reveals on purpose: %q %v", value, err)
	}

	log.mu.Lock()
	defer log.mu.Unlock()
	if len(log.events) == 0 {
		t.Fatal("changes and reveals are audited")
	}
	leaks("audit log", log.events)
}
