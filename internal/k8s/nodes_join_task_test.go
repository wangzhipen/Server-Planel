package k8s

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

var joinAdmin = hosts.User{ID: "u-admin", Role: RoleAdmin}

const joinToken = "K10abc::server:f00d"

func TestStartNodeJoinChecksItsInput(t *testing.T) {
	service, cluster := tuningService(t, &hostScript{})
	ctx := context.Background()
	for name, params := range map[string]JoinParams{
		"no host":           {Address: "10.0.0.5"},
		"the server itself": {HostID: cluster.HostID, Address: "10.0.0.5"},
		"bad address":       {HostID: "node-2", Address: "10.0.0.5;reboot"},
		"no address":        {HostID: "node-2"},
		"unknown role":      {HostID: "node-2", Address: "10.0.0.5", Role: "etcd"},
		"server without HA": {HostID: "node-2", Address: "10.0.0.5", Role: "server"},
	} {
		if _, err := service.StartNodeJoin(ctx, joinAdmin, cluster.ID, params); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	if _, err := service.StartNodeJoin(ctx, hosts.User{ID: "u-ro", Role: "user"}, cluster.ID, JoinParams{HostID: "node-2", Address: "10.0.0.5"}); !errors.Is(err, ErrDenied) {
		t.Errorf("a member may not add nodes: %v", err)
	}
}

func joinHosts(extra ...func(*hostScript)) *hostScript {
	exec := &hostScript{}
	for _, f := range extra {
		f(exec)
	}
	return exec.
		on("node-2", "@@PING", "@@PING pong\n@@NAME node-2").
		on("node-2", "k3s-install.sh", "[INFO]  systemd: Starting k3s-agent\n@@STATE active").
		on("node-1", "@@TOKEN", "@@TOKEN "+joinToken+"\n@@VERSION v1.34.2+k3s1\n"+nodeLines("node-1:Ready:control-plane,master:10.0.0.5")).
		on("node-1", "get nodes -o wide", nodeLines("node-1:Ready:control-plane,master:10.0.0.5", "node-2:Ready:<none>:10.0.0.6"))
}

func TestNodeJoinInstallsTheServersVersionAndForgetsTheToken(t *testing.T) {
	exec := joinHosts()
	service, cluster := tuningService(t, exec)
	task, err := service.StartNodeJoin(context.Background(), joinAdmin, cluster.ID, JoinParams{HostID: "node-2", Address: "10.0.0.5"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State != "succeeded" {
		t.Fatalf("join %s: %s\n%s", done.State, done.Error, strings.Join(done.Log, "\n"))
	}
	install := exec.sent("node-2", "k3s-install.sh")
	if len(install) != 1 {
		t.Fatalf("one install on the new host, got %d", len(install))
	}
	for _, want := range []string{"INSTALL_K3S_VERSION='v1.34.2+k3s1'", "K3S_URL='https://10.0.0.5:6443'", "K3S_TOKEN='" + joinToken + "'", "registries.yaml", "firewall-cmd"} {
		if !strings.Contains(install[0], want) {
			t.Errorf("install script lacks %q", want)
		}
	}
	if strings.ContainsRune(install[0], '\t') {
		t.Error("agent scripts must not contain tabs")
	}
	if strings.Contains(install[0], "k3s-uninstall.sh") {
		t.Error("without Replace nothing may be uninstalled")
	}
	if _, ok := done.Data["token"]; ok {
		t.Error("the join token must not stay in the task's data")
	}
	var stored string
	_ = service.Store.DB.QueryRow(`SELECT data FROM k8s_tasks WHERE id=?`, task.ID).Scan(&stored)
	if strings.Contains(stored, joinToken) {
		t.Error("the join token must never be stored in the clear")
	}
}

func TestNodeJoinStopsWhenTheNewHostCannotReachTheServer(t *testing.T) {
	exec := (&hostScript{}).on("node-2", "@@PING", "@@PING curl: (28) Connection timed out\n@@NAME node-2")
	service, cluster := tuningService(t, exec)
	task, _ := service.StartNodeJoin(context.Background(), joinAdmin, cluster.ID, JoinParams{HostID: "node-2", Address: "10.0.0.5"})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "6443") {
		t.Fatalf("an unreachable server must stop the join and name the port: %s %s", done.State, done.Error)
	}
	if len(exec.sent("", "k3s-install.sh")) != 0 || len(exec.sent("node-1", "node-token")) != 0 {
		t.Error("nothing may be read or installed after the reachability check fails")
	}
}

func TestNodeJoinRefusesAHostThatRunsItsOwnCluster(t *testing.T) {
	exec := (&hostScript{}).on("node-2", "@@PING", "@@ERROR server")
	service, cluster := tuningService(t, exec)
	task, _ := service.StartNodeJoin(context.Background(), joinAdmin, cluster.ID, JoinParams{HostID: "node-2", Address: "10.0.0.5"})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "先卸载原有 K3s") {
		t.Fatalf("a host with its own K3s must be refused unless Replace is set: %s %s", done.State, done.Error)
	}
}

func TestNodeJoinWithReplaceUninstallsTheOldServerFirst(t *testing.T) {
	exec := joinHosts()
	service, cluster := tuningService(t, exec)
	task, _ := service.StartNodeJoin(context.Background(), joinAdmin, cluster.ID, JoinParams{HostID: "node-2", Address: "10.0.0.5", Replace: true})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State != "succeeded" {
		t.Fatalf("join %s: %s", done.State, done.Error)
	}
	install := exec.sent("node-2", "k3s-install.sh")[0]
	if !strings.Contains(install, "k3s-uninstall.sh") || strings.Index(install, "k3s-uninstall.sh") > strings.Index(install, "K3S_URL") {
		t.Error("Replace must uninstall the old K3s before installing the agent")
	}
}

func TestNodeJoinRefusesADuplicateNodeName(t *testing.T) {
	exec := (&hostScript{}).
		on("node-2", "@@PING", "@@PING pong\n@@NAME node-1").
		on("node-1", "@@TOKEN", "@@TOKEN "+joinToken+"\n@@VERSION v1.34.2+k3s1\n"+nodeLines("node-1:Ready:control-plane,master:10.0.0.5"))
	service, cluster := tuningService(t, exec)
	task, _ := service.StartNodeJoin(context.Background(), joinAdmin, cluster.ID, JoinParams{HostID: "node-2", Address: "10.0.0.5"})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "同名节点") {
		t.Fatalf("a host whose name is already a node must be refused: %s %s", done.State, done.Error)
	}
	if len(exec.sent("", "k3s-install.sh")) != 0 {
		t.Error("nothing may be installed for a duplicate name")
	}
}

func TestNodeRemoveRefusesTheControlPlaneWithoutItsHost(t *testing.T) {
	exec := (&hostScript{}).on("node-1", "get nodes -o wide", nodeLines("node-1:Ready:control-plane,master:10.0.0.5", "node-2:Ready:<none>:10.0.0.6"))
	service, cluster := tuningService(t, exec)
	task, err := service.StartNodeRemove(context.Background(), joinAdmin, cluster.ID, RemoveParams{Node: "node-1"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "控制节点") {
		t.Fatalf("the control plane must not be removed: %s %s", done.State, done.Error)
	}
	if len(exec.sent("", "kubectl drain")) != 0 || len(exec.sent("", "kubectl delete node")) != 0 {
		t.Error("nothing may be drained or deleted")
	}
	if _, err := service.StartNodeRemove(context.Background(), joinAdmin, cluster.ID, RemoveParams{Node: "node-1", HostID: cluster.HostID}); !errors.Is(err, ErrInvalid) {
		t.Errorf("the first server's host cannot be removed: %v", err)
	}
}

func TestNodeRemoveDrainsDeletesAndUninstallsAWorker(t *testing.T) {
	exec := (&hostScript{}).
		on("node-1", "kubectl drain", "node/node-2 drained\nnode \"node-2\" deleted").
		on("node-1", "get nodes -o wide", nodeLines("node-1:Ready:control-plane,master:10.0.0.5", "node-2:Ready:<none>:10.0.0.6")).
		on("node-2", "k3s-agent-uninstall.sh", "@@DONE")
	service, cluster := tuningService(t, exec)
	task, _ := service.StartNodeRemove(context.Background(), joinAdmin, cluster.ID, RemoveParams{Node: "node-2", HostID: "node-2"})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State != "succeeded" {
		t.Fatalf("remove %s: %s", done.State, done.Error)
	}
	drain := exec.sent("node-1", "kubectl drain 'node-2'")
	if len(drain) != 1 || !strings.Contains(drain[0], "kubectl delete node 'node-2'") || strings.Index(drain[0], "drain") > strings.Index(drain[0], "delete node") {
		t.Fatalf("drain, then delete: %q", drain)
	}
	if len(exec.sent("node-2", "k3s-agent-uninstall.sh")) != 1 {
		t.Error("the agent on the node's host must be uninstalled")
	}
}

func TestNodeJoinInfoLeavesOutBridgeAndPodAddresses(t *testing.T) {
	exec := (&hostScript{}).on("node-1", "@@ADDR", strings.Join([]string{
		"@@ADDR eth0 192.168.1.20",
		"@@ADDR docker0 172.17.0.1",
		"@@ADDR cni0 10.42.0.1",
		"@@ADDR flannel.1 10.42.0.0",
		"@@ADDR eth1 10.43.0.9",
		"@@ADDR eth2 192.168.1.20",
		"@@VERSION v1.34.2+k3s1",
		nodeLines("node-1:Ready:control-plane,master:192.168.1.20"),
	}, "\n"))
	service, cluster := tuningService(t, exec)
	info, err := service.NodeJoinInfo(context.Background(), joinAdmin, cluster.ID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(info.Addresses, ",") != "192.168.1.20" || info.Version != "v1.34.2+k3s1" || len(info.Nodes) != 1 || !info.Nodes[0].ControlPlane {
		t.Fatalf("info=%+v", info)
	}
}
