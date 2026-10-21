package k8s

import (
	"context"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Node-local volumes the Agent cannot reach are measured, on an
// administrator's request, by a read-only pod on their node; the result is
// kept and shown to everyone who may see the claim.
func TestNodeMeasurement(t *testing.T) {
	service, api, cluster := newTestService(t)
	api.memory = newMemoryStore()
	put := func(path string, object map[string]any) { api.memory.objects[path] = object }
	put("/api/v1/persistentvolumes/pv-1", map[string]any{"metadata": map[string]any{"name": "pv-1"},
		"spec": map[string]any{"capacity": map[string]any{"storage": "1Gi"}, "hostPath": map[string]any{"path": "/var/lib/rancher/k3s/storage/pvc-1_shop_data"},
			"claimRef": map[string]any{"namespace": "shop", "name": "data"},
			"nodeAffinity": map[string]any{"required": map[string]any{"nodeSelectorTerms": []any{map[string]any{"matchExpressions": []any{
				map[string]any{"key": "kubernetes.io/hostname", "values": []any{"node-2"}}}}}}}}})
	put("/api/v1/namespaces/shop/persistentvolumeclaims/data", map[string]any{"metadata": map[string]any{"name": "data", "namespace": "shop"},
		"spec": map[string]any{"volumeName": "pv-1", "resources": map[string]any{"requests": map[string]any{"storage": "1Gi"}}}, "status": map[string]any{"phase": "Bound", "capacity": map[string]any{"storage": "1Gi"}}})
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	before, err := service.Storage(ctx, admin, cluster.ID, false, false)
	if err != nil || before.Unmeasured != 1 || !before.CanMeasure || len(api.memory.created) != 0 {
		t.Fatalf("nothing is measured without asking: %+v %v", before, err)
	}
	reader, _ := service.Storage(ctx, hosts.User{ID: "u-ro", Role: RoleReadOnly}, cluster.ID, false, true)
	if reader.CanMeasure || len(api.memory.created) != 0 {
		t.Fatal("only administrators start measuring pods")
	}
	// The pod's output, keyed by the pod path the panel reads.
	api.memory.logs["/api/v1/namespaces/"+SystemNamespace+"/pods/"+measurePodName("node-2")] = "@@USE 536870912 /var/lib/rancher/k3s/storage/pvc-1_shop_data\n@@DISK 10737418240 5368709120 node-2:/var/lib/rancher/k3s/storage\n@@END\n"
	after, err := service.Storage(ctx, admin, cluster.ID, false, true)
	if err != nil || len(after.Claims) != 1 || after.Claims[0].UsageSource != "node" || after.Claims[0].UsagePercent != 50 {
		t.Fatalf("measured: %+v %v", after, err)
	}
	pod := api.memory.created[0]
	if str(pod, "spec", "nodeName") != "node-2" || str(pod, "metadata", "namespace") != SystemNamespace {
		t.Fatalf("pod placement: %+v", pod)
	}
	mounts := anyList(dig(anyList(dig(pod, "spec", "containers"))[0].(map[string]any), "volumeMounts"))
	if len(mounts) != 1 || mounts[0].(map[string]any)["readOnly"] != true {
		t.Fatalf("read-only mounts: %+v", mounts)
	}
	for path := range api.memory.objects {
		if strings.Contains(path, "/pods/sp-usage-") {
			t.Fatal("the measuring pod is removed")
		}
	}
	again, _ := service.Storage(ctx, hosts.User{ID: "u-ro", Role: RoleReadOnly}, cluster.ID, false, false)
	if again.Claims[0].UsageSource != "node" {
		t.Fatal("the measurement is kept for a while")
	}
}
