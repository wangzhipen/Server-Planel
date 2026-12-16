package k8s

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

const upgradeTarget = "v1.35.1+k3s1"

// versionedNodes is listNodes' output for name:status:roles:version nodes.
func versionedNodes(nodes ...string) string {
	lines := []string{}
	for _, node := range nodes {
		parts := strings.Split(node, ":")
		lines = append(lines, "@@NODE "+parts[0]+" "+parts[1]+" "+parts[2]+" 5d "+parts[3]+" 10.0.0.5 <none> Ubuntu 6.8.0 containerd://1.7")
	}
	return strings.Join(lines, "\n")
}

func fastUpgradeWaits(t *testing.T) {
	saved := upgradeWaits
	upgradeWaits.poll, upgradeWaits.server, upgradeWaits.agent = 10*time.Millisecond, 200*time.Millisecond, 200*time.Millisecond
	t.Cleanup(func() { upgradeWaits = saved })
}

// upgradeHosts is node-1 (the server) and node-2 (a worker) on v1.34;
// after the swap the API server reports after.
func upgradeHosts(before, after string) *hostScript {
	return (&hostScript{}).
		on("node-1", "@@SELF", "@@VERSION v1.34.2+k3s1\n@@SELF node-1\n@@CGROUP cgroup2fs\n"+before).
		on("", "sha256sum-", "@@BACKUP etcd snapshot sp-pre-upgrade\n@@STATE active").
		on("", "k3s.sp-previous ] ||", "@@STATE active").
		on("node-2", "@@CGROUP", "@@CGROUP cgroup2fs").
		on("node-1", "get nodes -o wide", after)
}

func TestStartUpgradeChecksItsInput(t *testing.T) {
	service, cluster := tuningService(t, &hostScript{})
	ctx := context.Background()
	for name, params := range map[string]UpgradeParams{
		"bad version":           {Version: "1.35"},
		"worker on the server":  {Version: upgradeTarget, Agents: []UpgradeAgent{{Node: "node-1", HostID: cluster.HostID}}},
		"two workers, one host": {Version: upgradeTarget, Agents: []UpgradeAgent{{Node: "node-2", HostID: "h2"}, {Node: "node-3", HostID: "h2"}}},
		"bad node name":         {Version: upgradeTarget, Agents: []UpgradeAgent{{Node: "Node 2", HostID: "h2"}}},
	} {
		if _, err := service.StartUpgrade(ctx, joinAdmin, cluster.ID, params); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestUpgradeDoesTheServerFirstThenTheWorkers(t *testing.T) {
	fastUpgradeWaits(t)
	exec := upgradeHosts(
		versionedNodes("node-1:Ready:control-plane,master:v1.34.2+k3s1", "node-2:Ready:<none>:v1.34.2+k3s1"),
		versionedNodes("node-1:Ready:control-plane,master:"+upgradeTarget, "node-2:Ready:<none>:"+upgradeTarget))
	service, cluster := tuningService(t, exec)
	task, err := service.StartUpgrade(context.Background(), joinAdmin, cluster.ID, UpgradeParams{Version: upgradeTarget, Agents: []UpgradeAgent{{Node: "node-2", HostID: "node-2"}}})
	if err != nil {
		t.Fatal(err)
	}
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State != "succeeded" {
		t.Fatalf("upgrade %s: %s\n%s", done.State, done.Error, strings.Join(done.Log, "\n"))
	}
	order := []string{}
	for _, call := range exec.calls {
		if strings.Contains(call.script, "sha256sum-") {
			order = append(order, call.host)
		}
	}
	if strings.Join(order, ",") != "node-1,node-2" {
		t.Fatalf("the server first, then the worker: %v", order)
	}
	server, worker := exec.sent("node-1", "sha256sum-")[0], exec.sent("node-2", "sha256sum-")[0]
	if !strings.Contains(server, "V='"+upgradeTarget+"'") || !strings.Contains(server, "SVC=k3s\n") || !strings.Contains(server, "etcd-snapshot save") {
		t.Error("the server is backed up and its k3s service upgraded")
	}
	if !strings.Contains(worker, "SVC=k3s-agent") || strings.Contains(worker, "etcd-snapshot") {
		t.Error("a worker upgrades k3s-agent and keeps no datastore backup")
	}
	for _, script := range []string{server, worker} {
		if strings.ContainsRune(script, '\t') || !strings.Contains(script, `[ "$WANT" = "$GOT" ]`) {
			t.Error("upgrade scripts have no tabs and check the download's checksum")
		}
	}
	if len(exec.sent("", "k3s.sp-previous ] ||")) != 0 {
		t.Error("nothing may be rolled back after a good upgrade")
	}
}

func TestUpgradeRefusesUnsupportedJumps(t *testing.T) {
	fastUpgradeWaits(t)
	for target, want := range map[string]string{
		"v1.36.1+k3s1": "一次只能升级一个小版本",
		"v1.33.9+k3s1": "不支持降级",
		"v1.34.2+k3s1": "已经是这个版本",
	} {
		exec := upgradeHosts(versionedNodes("node-1:Ready:control-plane,master:v1.34.2+k3s1"), "")
		service, cluster := tuningService(t, exec)
		task, _ := service.StartUpgrade(context.Background(), joinAdmin, cluster.ID, UpgradeParams{Version: target})
		done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
		if done.State == "succeeded" || !strings.Contains(done.Error, want) {
			t.Errorf("%s: %s %s", target, done.State, done.Error)
		}
		if len(exec.sent("", "sha256sum-")) != 0 {
			t.Errorf("%s: nothing may be downloaded", target)
		}
	}
}

func TestUpgradeTo135StopsOnACgroupV1Worker(t *testing.T) {
	fastUpgradeWaits(t)
	exec := (&hostScript{}).on("node-2", "@@CGROUP", "@@CGROUP tmpfs")
	exec.rules = append(exec.rules, upgradeHosts(versionedNodes("node-1:Ready:control-plane,master:v1.34.2+k3s1", "node-2:Ready:<none>:v1.34.2+k3s1"), "").rules...)
	service, cluster := tuningService(t, exec)
	task, _ := service.StartUpgrade(context.Background(), joinAdmin, cluster.ID, UpgradeParams{Version: upgradeTarget, Agents: []UpgradeAgent{{Node: "node-2", HostID: "node-2"}}})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "cgroup v1") || !strings.Contains(done.Error, "node-2") {
		t.Fatalf("a cgroup v1 worker must stop a 1.35 upgrade before anything changes: %s %s", done.State, done.Error)
	}
	if len(exec.sent("", "sha256sum-")) != 0 {
		t.Error("nothing may be downloaded")
	}
}

func TestUpgradeRefusesANotReadyNode(t *testing.T) {
	fastUpgradeWaits(t)
	exec := upgradeHosts(versionedNodes("node-1:Ready:control-plane,master:v1.34.2+k3s1", "node-2:NotReady:<none>:v1.34.2+k3s1"), "")
	service, cluster := tuningService(t, exec)
	task, _ := service.StartUpgrade(context.Background(), joinAdmin, cluster.ID, UpgradeParams{Version: upgradeTarget})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "node-2") {
		t.Fatalf("a NotReady node must stop the upgrade: %s %s", done.State, done.Error)
	}
}

func TestAServerThatDoesNotComeBackGetsItsOldBinary(t *testing.T) {
	fastUpgradeWaits(t)
	old := versionedNodes("node-1:Ready:control-plane,master:v1.34.2+k3s1")
	exec := upgradeHosts(old, old) // the new version never shows up
	service, cluster := tuningService(t, exec)
	task, _ := service.StartUpgrade(context.Background(), joinAdmin, cluster.ID, UpgradeParams{Version: upgradeTarget})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "已恢复到旧版本") {
		t.Fatalf("a server that does not come back must be restored: %s %s", done.State, done.Error)
	}
	restore := exec.sent("node-1", "k3s.sp-previous ] ||")
	if len(restore) != 1 || !strings.Contains(restore[0], "systemctl restart k3s") {
		t.Fatalf("the previous binary must be put back and k3s restarted: %q", restore)
	}
	logs := exec.sent("node-1", "journalctl -u k3s")
	if len(logs) == 0 {
		t.Error("the new version's start logs must be read before the old binary is restored")
	}
}

func TestUpgradeErrorsSayWhatHappened(t *testing.T) {
	for code, want := range map[string]string{
		"arch": "架构", "service": "没有 K3s 服务", "download": "无法下载", "checksum": "校验和不匹配",
		"binary": "无法在这台主机上运行", "snapshot": "未做任何修改", "disk": "磁盘空间不足", "backup": "已恢复原服务",
	} {
		if err := upgradeError("@@ERROR " + code); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", code, err)
		}
	}
	if upgradeError("@@STATE active") != nil {
		t.Error("no error marker is no error")
	}
	if err := upgradeError("@@ERROR weird\nline"); err == nil || !strings.Contains(err.Error(), "升级脚本失败") {
		t.Errorf("an unknown marker still fails: %v", err)
	}
}
