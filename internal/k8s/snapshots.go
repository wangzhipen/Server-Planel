package k8s

import (
	"context"
	"fmt"
	"time"
)

// Volume snapshots: when the backup asks for them and the claim's storage
// driver has a VolumeSnapshotClass, the backup also takes a CSI snapshot.
// The snapshot lives in the cluster next to the data (it is not a copy
// elsewhere, the exported files remain the backup); a restore into the same
// namespace of the same cluster creates the claim from it, which is much
// faster than unpacking the files.

const snapshotAPI = "/apis/snapshot.storage.k8s.io/v1"

// snapshotClassFor is the snapshot class for a storage class's driver
// (the default one when several match), or "".
func snapshotClassFor(ctx context.Context, client *Client, as *Identity, storageClass string) string {
	if storageClass == "" {
		return ""
	}
	var class map[string]any
	if client.Do(ctx, Request{Path: "/apis/storage.k8s.io/v1/storageclasses/" + storageClass, As: as}, &class) != nil {
		return ""
	}
	var classes list
	if client.Do(ctx, Request{Path: snapshotAPI + "/volumesnapshotclasses", As: as}, &classes) != nil {
		return ""
	}
	chosen := ""
	for _, item := range classes.Items {
		if str(item, "driver") != str(class, "provisioner") {
			continue
		}
		if chosen == "" || str(item, "metadata", "annotations", "snapshot.storage.kubernetes.io/is-default-class") == "true" {
			chosen = str(item, "metadata", "name")
		}
	}
	return chosen
}

func snapshotPath(namespace, name string) string {
	return snapshotAPI + "/namespaces/" + namespace + "/volumesnapshots/" + name
}

// takeSnapshot snapshots one claim and waits until it is ready to use; a
// failure is logged and the backup carries on with the files.
func (b *backupRun) takeSnapshot(ctx context.Context, t *taskContext, backup Backup, volume *VolumeBackup) {
	if volume.Snapshot != "" {
		return
	}
	class := snapshotClassFor(ctx, t.client, t.as, volume.StorageClass)
	if class == "" {
		t.logf("%s 的存储驱动没有快照类型，只做文件备份", volume.Claim)
		return
	}
	name := trimName("sp-"+backup.ID[:8]+"-"+volume.Claim, 63)
	snapshot := map[string]any{"apiVersion": "snapshot.storage.k8s.io/v1", "kind": "VolumeSnapshot",
		"metadata": map[string]any{"name": name, "namespace": backup.Namespace, "labels": map[string]any{"app.kubernetes.io/managed-by": "server-panel", "server-panel.io/backup": backup.ID[:8]}},
		"spec":     map[string]any{"volumeSnapshotClassName": class, "source": map[string]any{"persistentVolumeClaimName": volume.Claim}}}
	if _, err := applyObject(ctx, t.client, t.as, snapshot, false, true); err != nil {
		t.logf("快照 %s 失败（继续文件备份）：%v", volume.Claim, translate(err))
		return
	}
	err := waitFor(ctx, 10*time.Minute, func() (bool, error) {
		var current map[string]any
		if err := t.client.Do(ctx, Request{Path: snapshotPath(backup.Namespace, name), As: t.as}, &current); err != nil {
			return false, translate(err)
		}
		if message := str(current, "status", "error", "message"); message != "" {
			return false, fmt.Errorf("%s", message)
		}
		ready, _ := dig(current, "status", "readyToUse").(bool)
		return ready, nil
	}, "the snapshot was not ready within 10 minutes")
	if err != nil {
		t.logf("快照 %s 未完成（继续文件备份）：%v", volume.Claim, err)
		_ = t.client.Do(context.Background(), Request{Method: "DELETE", Path: snapshotPath(backup.Namespace, name), As: t.as}, nil)
		return
	}
	volume.Snapshot = name
	t.logf("已为 %s 创建存储快照 %s", volume.Claim, name)
}

// snapshotSource is the dataSource for restoring a claim from its
// snapshot, when the restore goes back to the same place and the snapshot
// is still there.
func (r *restoreRun) snapshotSource(ctx context.Context, t *taskContext, backup Backup, claim string) map[string]any {
	if backup.ClusterID != t.cluster.ID || r.params.Namespace != backup.Namespace {
		return nil
	}
	for _, volume := range backup.Volumes {
		if volume.Claim != claim || volume.Snapshot == "" {
			continue
		}
		var current map[string]any
		if t.client.Do(ctx, Request{Path: snapshotPath(backup.Namespace, volume.Snapshot), As: t.as}, &current) != nil {
			return nil
		}
		if ready, _ := dig(current, "status", "readyToUse").(bool); !ready {
			return nil
		}
		return map[string]any{"apiGroup": "snapshot.storage.k8s.io", "kind": "VolumeSnapshot", "name": volume.Snapshot}
	}
	return nil
}

// deleteSnapshots removes a backup's snapshots (best effort, as the panel).
func (s *Service) deleteSnapshots(ctx context.Context, backup Backup) {
	var names []string
	for _, volume := range backup.Volumes {
		if volume.Snapshot != "" {
			names = append(names, volume.Snapshot)
		}
	}
	if len(names) == 0 {
		return
	}
	cluster, _, err := s.Store.Get(ctx, backup.ClusterID)
	if err != nil {
		return
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return
	}
	for _, name := range names {
		_ = client.Do(ctx, Request{Method: "DELETE", Path: snapshotPath(backup.Namespace, name), As: panelIdentity}, nil)
	}
}
