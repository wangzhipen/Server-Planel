package k8s

import (
	"context"
	"testing"
)

// A snapshot class is found by the storage driver, and a restore to the
// same place uses a ready snapshot; elsewhere it falls back to the files.
func TestSnapshotsMatchTheDriver(t *testing.T) {
	service, api, cluster := newTestService(t)
	api.memory = newMemoryStore()
	put := func(path string, object map[string]any) { api.memory.objects[path] = object }
	put("/apis/storage.k8s.io/v1/storageclasses/longhorn", map[string]any{"metadata": map[string]any{"name": "longhorn"}, "provisioner": "driver.longhorn.io"})
	put("/apis/storage.k8s.io/v1/storageclasses/local-path", map[string]any{"metadata": map[string]any{"name": "local-path"}, "provisioner": "rancher.io/local-path"})
	put(snapshotAPI+"/volumesnapshotclasses/other", map[string]any{"metadata": map[string]any{"name": "other"}, "driver": "ebs.csi.aws.com"})
	put(snapshotAPI+"/volumesnapshotclasses/longhorn-snap", map[string]any{"metadata": map[string]any{"name": "longhorn-snap"}, "driver": "driver.longhorn.io"})
	ctx := context.Background()
	client, err := service.client(ctx, cluster)
	if err != nil {
		t.Fatal(err)
	}
	if class := snapshotClassFor(ctx, client, panelIdentity, "longhorn"); class != "longhorn-snap" {
		t.Fatalf("class: %q", class)
	}
	if class := snapshotClassFor(ctx, client, panelIdentity, "local-path"); class != "" {
		t.Fatalf("no snapshots for local-path: %q", class)
	}
	put(snapshotPath("shop", "sp-1"), map[string]any{"metadata": map[string]any{"name": "sp-1"}, "status": map[string]any{"readyToUse": true}})
	backup := Backup{ID: "b1", ClusterID: cluster.ID, Namespace: "shop", Volumes: []VolumeBackup{{Claim: "data", Snapshot: "sp-1"}}}
	task := &taskContext{service: service, task: &Task{Data: map[string]string{}}, cluster: cluster, client: client, as: panelIdentity}
	if source := (&restoreRun{params: RestoreParams{Namespace: "shop"}}).snapshotSource(ctx, task, backup, "data"); source == nil || source["name"] != "sp-1" {
		t.Fatalf("same place: %+v", source)
	}
	if source := (&restoreRun{params: RestoreParams{Namespace: "shop-copy"}}).snapshotSource(ctx, task, backup, "data"); source != nil {
		t.Fatal("another namespace restores from the files")
	}
	service.deleteSnapshots(ctx, backup)
	if _, ok := api.memory.objects[snapshotPath("shop", "sp-1")]; ok {
		t.Fatal("deleting the backup deletes its snapshots")
	}
}
