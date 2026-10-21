package k8s

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// A member reads only the projects it was added to: cluster-wide lists are
// answered namespace by namespace as the member, the namespace list and the
// projects page hold its projects, and a cluster-wide watch is filtered.
func TestMembersSeeOnlyTheirProjects(t *testing.T) {
	service, api, cluster := newTestService(t)
	api.memory = newMemoryStore()
	service.UserName = func(_ context.Context, id string) string { return map[string]string{"u-m": "carol"}[id] }
	put := func(path string, object map[string]any) { api.memory.objects[path] = object }
	for _, namespace := range []string{"dev", "prod"} {
		put("/api/v1/namespaces/"+namespace, map[string]any{"metadata": map[string]any{"name": namespace}})
		put("/api/v1/namespaces/"+namespace+"/configmaps/app", map[string]any{"metadata": map[string]any{"name": "app", "namespace": namespace, "uid": namespace}})
	}
	put("/apis/rbac.authorization.k8s.io/v1/namespaces/dev/rolebindings/sp-member-carol", map[string]any{
		"metadata": map[string]any{"name": "sp-member-carol", "namespace": "dev", "labels": map[string]any{memberLabel: "true"}},
		"roleRef":  map[string]any{"name": "edit"},
		"subjects": []any{map[string]any{"kind": "User", "name": "sp:carol"}}})
	ctx := context.Background()
	member := hosts.User{ID: "u-m", Role: RoleMember}

	list, err := service.List(ctx, member, cluster.ID, "configmaps", ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Items) != 1 || str(list.Items[0], "metadata", "namespace") != "dev" {
		t.Fatalf("a member's cluster-wide list holds its projects only: %+v", list.Items)
	}
	admin, _ := service.List(ctx, hosts.User{ID: "u-admin", Role: RoleAdmin}, cluster.ID, "configmaps", ListOptions{})
	if len(admin.Items) != 2 {
		t.Fatalf("administrators read the whole cluster: %d", len(admin.Items))
	}
	namespaces, _ := service.List(ctx, member, cluster.ID, "namespaces", ListOptions{})
	if len(namespaces.Items) != 1 || str(namespaces.Items[0], "metadata", "name") != "dev" {
		t.Fatalf("namespace list: %+v", namespaces.Items)
	}
	projects, err := service.Projects(ctx, member, cluster.ID)
	if err != nil || len(projects) != 1 || projects[0].Name != "dev" || len(projects[0].Members) != 1 {
		t.Fatalf("projects page: %+v %v", projects, err)
	}

	in := make(chan Event, 4)
	out, stop := filterEvents(in, []string{"dev"}, "namespace")
	in <- Event{Type: "RESET", Items: []map[string]any{{"metadata": map[string]any{"namespace": "dev"}}, {"metadata": map[string]any{"namespace": "prod"}}}}
	in <- Event{Type: "ADDED", Object: map[string]any{"metadata": map[string]any{"namespace": "prod"}}}
	in <- Event{Type: "ADDED", Object: map[string]any{"metadata": map[string]any{"namespace": "dev"}}}
	if reset := <-out; len(reset.Items) != 1 {
		t.Fatalf("filtered reset: %+v", reset)
	}
	if added := <-out; str(added.Object, "metadata", "namespace") != "dev" {
		t.Fatalf("events of other projects are dropped: %+v", added)
	}
	stop()
	select {
	case _, open := <-out:
		if open {
			t.Fatal("nothing more after stop")
		}
	case <-time.After(time.Second):
		t.Fatal("the filter ends after stop")
	}
}

func TestBootstrapKeepsMembersOutOfClusterWideReads(t *testing.T) {
	for _, object := range BootstrapObjects() {
		if object["kind"] != "ClusterRoleBinding" {
			continue
		}
		role := str(object, "roleRef", "name")
		for _, entry := range anyList(object["subjects"]) {
			if str(entry.(map[string]any), "name") == GroupOperator && role != memberReader {
				t.Fatalf("members are bound to %s cluster-wide", role)
			}
		}
	}
}

// The impersonator role lists exactly the panel's accounts: RBAC has no
// prefix match, and an empty list would allow any user.
func TestImpersonationIsLimitedToPanelAccounts(t *testing.T) {
	service, api, cluster := newTestService(t)
	api.memory = newMemoryStore()
	path := "/apis/rbac.authorization.k8s.io/v1/clusterroles/" + impersonator
	api.memory.objects[path] = impersonatorRole(nil)
	service.UserNames = func(context.Context) []string { return []string{"bob", "alice", ""} }
	client, _ := service.client(context.Background(), cluster)
	if !service.syncImpersonation(context.Background(), cluster, client, true) {
		t.Fatal("the role is narrowed")
	}
	rules := anyList(api.memory.objects[path]["rules"])
	names := stringList(rules[0].(map[string]any)["resourceNames"])
	want := []string{"sp:alice", "sp:bob", "sp:bootstrap-check", "sp:server-panel"}
	if strings.Join(names, ",") != strings.Join(want, ",") {
		t.Fatalf("impersonable users: %v", names)
	}
	if service.syncImpersonation(context.Background(), cluster, client, false) {
		t.Fatal("an unchanged list is not written again")
	}
}

// Operators reveal Secret values only where their project grants it.
func TestMemberRevealNeedsTheProjectGrant(t *testing.T) {
	service, api, cluster := newTestService(t)
	api.memory = newMemoryStore()
	service.UserName = func(_ context.Context, id string) string { return map[string]string{"u-m": "carol"}[id] }
	put := func(path string, object map[string]any) { api.memory.objects[path] = object }
	binding := map[string]any{
		"metadata": map[string]any{"name": "sp-member-carol", "namespace": "dev", "labels": map[string]any{memberLabel: "true"}},
		"roleRef":  map[string]any{"name": "edit"},
		"subjects": []any{map[string]any{"kind": "User", "name": "sp:carol"}}}
	put("/apis/rbac.authorization.k8s.io/v1/namespaces/dev/rolebindings/sp-member-carol", binding)
	put("/api/v1/namespaces/dev/secrets/db", map[string]any{"metadata": map[string]any{"name": "db", "namespace": "dev"}, "data": map[string]any{"password": "czNjcjN0"}})
	ctx := context.Background()
	member := hosts.User{ID: "u-m", Role: RoleMember}
	if _, err := service.RevealSecret(ctx, member, cluster.ID, "dev", "db", "password"); err == nil {
		t.Fatal("an operator without the grant cannot reveal")
	}
	binding["metadata"].(map[string]any)["annotations"] = map[string]any{revealSecrets: "true"}
	value, err := service.RevealSecret(ctx, member, cluster.ID, "dev", "db", "password")
	if err != nil || value != "s3cr3t" {
		t.Fatalf("granted reveal: %q %v", value, err)
	}
	if _, err := service.RevealSecret(ctx, hosts.User{ID: "u-ro", Role: RoleReadOnly}, cluster.ID, "dev", "db", "password"); err == nil {
		t.Fatal("read-only users never reveal")
	}
	objects, _, err := service.ProjectObjects(ctx, hosts.User{ID: "u-admin", Role: RoleAdmin}, cluster.ID, ProjectInput{Name: "dev", Members: []Member{{Username: "carol", Role: "operator", Secrets: true}, {Username: "dave", Role: "viewer", Secrets: true}}})
	if err != nil {
		t.Fatal(err)
	}
	granted := 0
	for _, object := range objects {
		if str(object, "kind") == "RoleBinding" && str(object, "metadata", "annotations", revealSecrets) == "true" {
			granted++
		}
	}
	if granted != 1 {
		t.Fatalf("only operators carry the grant: %d", granted)
	}
}
