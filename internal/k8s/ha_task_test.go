package k8s

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// makeHA records the test cluster as highly available with these servers
// (node-1 first).
func makeHA(t *testing.T, service *Service, servers ...string) {
	t.Helper()
	ctx := context.Background()
	cluster, _, err := service.Store.Get(ctx, "c1")
	if err != nil {
		t.Fatal(err)
	}
	cluster.HA, cluster.VIP, cluster.ServerHosts = true, "10.0.0.100", append([]string{"node-1"}, servers...)
	if err := service.saveCluster(ctx, cluster); err != nil {
		t.Fatal(err)
	}
}

func TestStartHAEnableChecksItsInput(t *testing.T) {
	service, cluster := tuningService(t, &hostScript{})
	ctx := context.Background()
	for name, params := range map[string]HAParams{
		"public address":     {VIP: "8.8.8.8"},
		"not an address":     {VIP: "10.0.0"},
		"IPv6":               {VIP: "fd00::100"},
		"bad interface":      {VIP: "10.0.0.100", Interface: "eth0; reboot"},
		"one more server":    {VIP: "10.0.0.100", Servers: []string{"node-2"}},
		"three more servers": {VIP: "10.0.0.100", Servers: []string{"node-2", "node-3", "node-4"}},
		"the server again":   {VIP: "10.0.0.100", Workers: []string{cluster.HostID}},
		"a host twice":       {VIP: "10.0.0.100", Servers: []string{"node-2", "node-3"}, Workers: []string{"node-3"}},
	} {
		if _, err := service.StartHAEnable(ctx, joinAdmin, cluster.ID, params); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	makeHA(t, service)
	service.Exec = (&hostScript{}).on("node-1", "@@UP", "@@UP")
	if _, err := service.StartHAEnable(ctx, joinAdmin, cluster.ID, HAParams{VIP: "10.0.0.101"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("an HA cluster cannot be made HA again: %v", err)
	}
}

func haEnableHosts() *hostScript {
	exec := &hostScript{}
	for _, host := range []string{"node-2", "node-3"} {
		exec.on(host, "@@PING", "@@PING pong\n@@NAME "+host).
			on(host, "k3s-install.sh", "@@STATE active")
	}
	return exec.
		on("node-1", "@@SERVERS", "@@NIF eth0\n@@NIP 10.0.0.5\n@@VERSION v1.34.2+k3s1\n@@SERVERS 1").
		on("node-1", "cluster-init", "@@NIF eth0\n@@NIP 10.0.0.5\n@@READY").
		on("node-1", "@@VIP", "@@VIP pong\n@@POD Running").
		on("node-1", "@@TOKEN", "@@TOKEN "+joinToken+"\n@@VERSION v1.34.2+k3s1").
		on("node-1", "@@UP", "@@UP").
		on("node-1", "get nodes -o wide", nodeLines("node-1:Ready:control-plane,etcd,master:10.0.0.5", "node-2:Ready:control-plane,etcd,master:10.0.0.6", "node-3:Ready:control-plane,etcd,master:10.0.0.7"))
}

func TestHAEnableMovesToEtcdAndJoinsTheServersThroughTheVIP(t *testing.T) {
	exec := haEnableHosts()
	service, cluster := tuningService(t, exec)
	task, err := service.StartHAEnable(context.Background(), joinAdmin, cluster.ID, HAParams{VIP: "10.0.0.100", Servers: []string{"node-2", "node-3"}})
	if err != nil {
		t.Fatal(err)
	}
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State != "succeeded" {
		t.Fatalf("HA %s: %s\n%s", done.State, done.Error, strings.Join(done.Log, "\n"))
	}
	stored, _, _ := service.Store.Get(context.Background(), cluster.ID)
	if !stored.HA || stored.VIP != "10.0.0.100" || strings.Join(stored.ServerHosts, ",") != "node-1,node-2,node-3" {
		t.Fatalf("stored=%+v", stored)
	}
	enable := exec.sent("node-1", "cluster-init")
	if len(enable) != 1 || !strings.Contains(enable[0], kubeVIPImage) || !strings.Contains(enable[0], `- "10.0.0.100"`) {
		t.Fatal("the first server moves to etcd with kube-vip serving the VIP")
	}
	for _, host := range []string{"node-2", "node-3"} {
		install := exec.sent(host, "k3s-install.sh")
		if len(install) != 1 || !strings.Contains(install[0], `server: "https://10.0.0.100:6443"`) || strings.Contains(install[0], "cluster-init") {
			t.Errorf("%s must join as a server through the VIP: %q", host, install)
		}
		if strings.ContainsRune(install[0], '\t') {
			t.Errorf("%s: agent scripts must not contain tabs", host)
		}
	}
	if order := exec.sent("", "k3s-install.sh"); len(order) != 2 {
		t.Fatalf("two servers join, got %d installs", len(order))
	}
}

func TestHAEnableRefusesAVIPInUse(t *testing.T) {
	exec := (&hostScript{}).on("node-1", "@@SERVERS", "@@ERROR answers")
	service, cluster := tuningService(t, exec)
	task, _ := service.StartHAEnable(context.Background(), joinAdmin, cluster.ID, HAParams{VIP: "10.0.0.100"})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "已被占用") {
		t.Fatalf("a VIP that answers must be refused: %s %s", done.State, done.Error)
	}
	if len(exec.sent("", "cluster-init")) != 0 {
		t.Error("nothing may be changed")
	}
	if stored, _, _ := service.Store.Get(context.Background(), cluster.ID); stored.HA {
		t.Error("the cluster must stay as it was")
	}
}

func TestHAEnableLeavesTheClusterAsItWasWhenEtcdDoesNotStart(t *testing.T) {
	exec := (&hostScript{}).
		on("node-1", "@@SERVERS", "@@NIF eth0\n@@NIP 10.0.0.5\n@@VERSION v1.34.2+k3s1\n@@SERVERS 1").
		on("node-1", "cluster-init", "Job for k3s.service failed\n@@ERROR restart")
	service, cluster := tuningService(t, exec)
	task, _ := service.StartHAEnable(context.Background(), joinAdmin, cluster.ID, HAParams{VIP: "10.0.0.100"})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "K3s 重启失败") {
		t.Fatalf("%s %s", done.State, done.Error)
	}
	if stored, _, _ := service.Store.Get(context.Background(), cluster.ID); stored.HA {
		t.Error("a cluster whose restart failed must not be recorded as HA")
	}
}

func TestEtcdTasksNeedAnHACluster(t *testing.T) {
	service, cluster := tuningService(t, &hostScript{})
	ctx := context.Background()
	if _, err := service.StartEtcdSnapshot(ctx, joinAdmin, cluster.ID); !errors.Is(err, ErrInvalid) {
		t.Errorf("snapshot: %v", err)
	}
	if _, err := service.StartEtcdRestore(ctx, joinAdmin, cluster.ID, EtcdRestoreParams{Snapshot: "snap-1"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("restore: %v", err)
	}
}

func TestEtcdScheduleIsWrittenOnEveryServer(t *testing.T) {
	exec := (&hostScript{}).
		on("", "@@UP", "@@UP").
		on("node-1", "etcd-snapshot-retention", "@@READY\n@@NODE node-1").
		on("node-2", "etcd-snapshot-retention", "@@READY\n@@NODE node-2").
		on("node-3", "etcd-snapshot-retention", "@@READY\n@@NODE node-3")
	service, cluster := tuningService(t, exec)
	makeHA(t, service, "node-2", "node-3")
	ctx := context.Background()
	for name, params := range map[string]EtcdScheduleParams{
		"four fields":   {Cron: "0 */6 * *", Retention: 12},
		"shell":         {Cron: "0 */6 * * $(reboot)", Retention: 12},
		"none kept":     {Cron: "0 */6 * * *", Retention: 0},
		"too many kept": {Cron: "0 */6 * * *", Retention: 101},
	} {
		if _, err := service.StartEtcdSchedule(ctx, joinAdmin, cluster.ID, params); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: %v", name, err)
		}
	}
	task, err := service.StartEtcdSchedule(ctx, joinAdmin, cluster.ID, EtcdScheduleParams{Cron: "30  2 * * *", Retention: 7})
	if err != nil {
		t.Fatal(err)
	}
	if done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack"); done.State != "succeeded" {
		t.Fatalf("%s %s", done.State, done.Error)
	}
	written := exec.sent("", "etcd-snapshot-retention")
	order := []string{}
	for _, call := range exec.calls {
		if strings.Contains(call.script, "etcd-snapshot-retention") {
			order = append(order, call.host)
		}
	}
	if strings.Join(order, ",") != "node-1,node-2,node-3" || !strings.Contains(written[0], `'30 2 * * *' 7`) {
		t.Fatalf("every server, one at a time, with the tidied schedule: %v %q", order, written[0])
	}
}

func etcdRestoreHosts(snapshot string) *hostScript {
	return (&hostScript{}).
		on("", "@@UP", "@@UP").
		on("node-1", "etcd-snapshot ls", snapshot).
		on("node-2", "@@HERE", "@@HERE").
		on("node-2", "cluster-reset", "@@CODE 0\n@@READY").
		on("node-2", "node-ip", "10.0.0.6").
		on("node-1", "45-server-panel-restore", "@@READY\n@@NODE node-1").
		on("node-3", "45-server-panel-restore", "@@READY\n@@NODE node-3").
		on("node-2", "get nodes -o wide", nodeLines("node-1:Ready:control-plane,etcd,master:10.0.0.5", "node-2:Ready:control-plane,etcd,master:10.0.0.6", "node-3:Ready:control-plane,etcd,master:10.0.0.7"))
}

func TestEtcdRestoreStartsFromTheServerHoldingTheSnapshot(t *testing.T) {
	exec := etcdRestoreHosts("@@SNAP snap-1 file:///var/lib/rancher/k3s/server/db/snapshots/snap-1 1048576 2026-12-16T10:00:00Z")
	service, cluster := tuningService(t, exec)
	makeHA(t, service, "node-2", "node-3")
	ctx := context.Background()
	if _, err := service.StartEtcdRestore(ctx, joinAdmin, cluster.ID, EtcdRestoreParams{Snapshot: "../etc/passwd"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a bad snapshot name must be refused: %v", err)
	}
	task, err := service.StartEtcdRestore(ctx, joinAdmin, cluster.ID, EtcdRestoreParams{Snapshot: "snap-1"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State != "succeeded" {
		t.Fatalf("restore %s: %s\n%s", done.State, done.Error, strings.Join(done.Log, "\n"))
	}
	stops := []string{}
	for _, call := range exec.calls {
		if strings.HasPrefix(call.script, "systemctl stop k3s") {
			stops = append(stops, call.host)
		}
	}
	if strings.Join(stops, ",") != "node-3,node-2,node-1" {
		t.Fatalf("every server stops, the last first: %v", stops)
	}
	reset := exec.sent("", "cluster-reset")
	if len(reset) != 1 || exec.sent("node-2", "cluster-reset")[0] != reset[0] || !strings.Contains(reset[0], "--cluster-reset-restore-path='/var/lib/rancher/k3s/server/db/snapshots/snap-1'") {
		t.Fatalf("node-2 holds the snapshot and restores it: %q", reset)
	}
	for _, host := range []string{"node-1", "node-3"} {
		rejoin := exec.sent(host, "45-server-panel-restore")
		if len(rejoin) != 1 || !strings.Contains(rejoin[0], "'10.0.0.6'") || !strings.Contains(rejoin[0], "rm -rf /var/lib/rancher/k3s/server/db") {
			t.Errorf("%s drops its etcd data and joins node-2: %q", host, rejoin)
		}
	}
}

func TestEtcdRestoreRefusesSnapshotsItCannotReach(t *testing.T) {
	for name, listing := range map[string]string{
		"on S3":           "@@SNAP snap-1 s3://bucket/snap-1 1048576 2026-12-16T10:00:00Z",
		"on no server":    "@@SNAP snap-1 file:///var/lib/rancher/k3s/server/db/snapshots/gone 1048576 2026-12-16T10:00:00Z",
		"not in the list": "@@SNAP snap-2 file:///var/lib/rancher/k3s/server/db/snapshots/snap-2 1048576 2026-12-16T10:00:00Z",
	} {
		exec := etcdRestoreHosts(listing)
		exec.rules = append([]hostRule{{host: "node-2", contains: "/gone'"}}, exec.rules...)
		service, cluster := tuningService(t, exec)
		makeHA(t, service, "node-2", "node-3")
		task, _ := service.StartEtcdRestore(context.Background(), joinAdmin, cluster.ID, EtcdRestoreParams{Snapshot: "snap-1"})
		done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
		if done.State == "succeeded" {
			t.Errorf("%s: the restore must be refused", name)
		}
		if len(exec.sent("", "systemctl stop k3s")) != 0 {
			t.Errorf("%s: no server may be stopped", name)
		}
	}
}

func TestEtcdSnapshotNowSaysWhenNothingWasSaved(t *testing.T) {
	exec := (&hostScript{}).on("", "@@UP", "@@UP").on("node-1", "etcd-snapshot save", "level=fatal msg=\"etcd datastore is not running\"\n@@CODE 1")
	service, cluster := tuningService(t, exec)
	makeHA(t, service, "node-2", "node-3")
	task, err := service.StartEtcdSnapshot(context.Background(), joinAdmin, cluster.ID)
	if err != nil {
		t.Fatal(err)
	}
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "快照没有保存") {
		t.Fatalf("%s %s", done.State, done.Error)
	}
}
