package k8s

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// recoveryCluster is a cluster holding namespace shop with a ConfigMap and
// a Secret, and a hook that records what deletes keep.
func recoveryCluster(t *testing.T) (*Service, *fakeAPI, *[]recoveryCall) {
	t.Helper()
	service, api, _ := newTestService(t)
	api.memory = newMemoryStore()
	api.memory.objects["/api/v1/namespaces/shop"] = map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": "shop", "uid": "ns-1", "resourceVersion": "7"}}
	api.memory.objects["/api/v1/namespaces/shop/configmaps/settings"] = map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": "settings", "namespace": "shop", "uid": "cm-1", "resourceVersion": "8"}, "data": map[string]any{"mode": "prod"}}
	api.memory.objects["/api/v1/namespaces/shop/secrets/db"] = map[string]any{"apiVersion": "v1", "kind": "Secret", "metadata": map[string]any{"name": "db", "namespace": "shop"}, "data": map[string]any{"password": "czNjcmV0"}}
	calls := &[]recoveryCall{}
	service.Recovery = func(_ context.Context, _ hosts.User, _ Cluster, label string, objects []map[string]any) (func(error), error) {
		call := recoveryCall{label: label, objects: objects}
		*calls = append(*calls, call)
		index := len(*calls) - 1
		return func(err error) { (*calls)[index].done, (*calls)[index].err = true, err }, nil
	}
	return service, api, calls
}

type recoveryCall struct {
	label   string
	objects []map[string]any
	done    bool
	err     error
}

func recoveryKeys(objects []map[string]any) string {
	keys := []string{}
	for _, object := range objects {
		keys = append(keys, RecoveryKey(object))
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

func TestDeletingANamespaceKeepsEverythingInIt(t *testing.T) {
	service, api, calls := recoveryCluster(t)
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	if err := service.Delete(context.Background(), admin, "c1", Target{Resource: "namespaces", Name: "shop"}, DeleteConfirm{Name: "shop", DataLoss: true}); err != nil {
		t.Fatal(err)
	}
	if len(*calls) != 1 {
		t.Fatalf("one recovery point per delete, got %d", len(*calls))
	}
	call := (*calls)[0]
	if call.label != "Namespace shop" || !call.done || call.err != nil {
		t.Fatalf("call=%+v", call)
	}
	if got := recoveryKeys(call.objects); got != "ConfigMap shop/settings,Namespace shop,Secret shop/db" {
		t.Fatalf("kept %s", got)
	}
	for _, object := range call.objects {
		if dig(object, "metadata", "uid") != nil || dig(object, "metadata", "resourceVersion") != nil {
			t.Errorf("%s keeps cluster-assigned fields: %v", RecoveryKey(object), object["metadata"])
		}
	}
	if api.memory.get("/api/v1/namespaces/shop") != nil {
		t.Error("the namespace must be deleted")
	}
}

func TestARefusingRecoveryHookStopsTheDelete(t *testing.T) {
	service, api, _ := recoveryCluster(t)
	service.Recovery = func(context.Context, hosts.User, Cluster, string, []map[string]any) (func(error), error) {
		return nil, errors.New("recovery store full")
	}
	err := service.Delete(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, "c1", Target{Resource: "configmaps", Namespace: "shop", Name: "settings"}, DeleteConfirm{})
	if err == nil || !strings.Contains(err.Error(), "recovery store full") {
		t.Fatalf("err=%v", err)
	}
	if api.memory.get("/api/v1/namespaces/shop/configmaps/settings") == nil {
		t.Fatal("nothing may be deleted when no recovery point could be kept")
	}
}

func TestRestoreBringsObjectsBackAndRemoveRestoredUndoesIt(t *testing.T) {
	service, api, calls := recoveryCluster(t)
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	ctx := context.Background()
	if err := service.Delete(ctx, admin, "c1", Target{Resource: "namespaces", Name: "shop"}, DeleteConfirm{Name: "shop", DataLoss: true}); err != nil {
		t.Fatal(err)
	}
	// The API server removes what was in the namespace.
	for path := range api.memory.objects {
		if strings.HasPrefix(path, "/api/v1/namespaces/shop/") {
			delete(api.memory.objects, path)
		}
	}
	kept := (*calls)[0].objects
	state, err := service.RecoveryState(ctx, admin, "c1", kept)
	if err != nil || state["Namespace shop"] != "missing" || state["Secret shop/db"] != "missing" {
		t.Fatalf("before restore: %v %v", state, err)
	}
	if _, err := service.RestoreObjects(ctx, admin, "c1", nil); !errors.Is(err, ErrInvalid) {
		t.Errorf("an empty restore must be refused: %v", err)
	}
	// The namespace goes first whatever order the export lists it in.
	reversed := append([]map[string]any{}, kept...)
	sort.Slice(reversed, func(i, j int) bool { return str(reversed[i], "kind") > str(reversed[j], "kind") })
	if _, err := service.RestoreObjects(ctx, admin, "c1", reversed); err != nil {
		t.Fatal(err)
	}
	if str(api.memory.get("/api/v1/namespaces/shop/secrets/db"), "data", "password") != "czNjcmV0" {
		t.Fatal("the Secret must come back with its data")
	}
	state, _ = service.RecoveryState(ctx, admin, "c1", kept)
	for key, value := range state {
		if value != "exists" {
			t.Errorf("after restore %s is %s", key, value)
		}
	}
	keys := []string{"ConfigMap shop/settings", "Secret shop/db", "Namespace shop"}
	if err := service.RemoveRestored(ctx, admin, "c1", keys, kept); err != nil {
		t.Fatal(err)
	}
	if api.memory.get("/api/v1/namespaces/shop") != nil || api.memory.get("/api/v1/namespaces/shop/configmaps/settings") != nil {
		t.Fatal("undoing a restore removes what it created")
	}
	if len(*calls) != 1 {
		t.Fatalf("undoing a restore keeps no new recovery points, got %d", len(*calls))
	}
}
