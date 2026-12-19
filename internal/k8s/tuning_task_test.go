package k8s

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

const probeNode1 = "@@NAME node-1\n@@SVC k3s"

func tuningService(t *testing.T, exec *hostScript) (*Service, Cluster) {
	t.Helper()
	service, _, cluster := newTestService(t)
	service.Exec = exec
	return service, cluster
}

func TestStartNodeTuningChecksItsInput(t *testing.T) {
	service, cluster := tuningService(t, &hostScript{})
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	ctx := context.Background()
	for name, params := range map[string]TuningParams{
		"unknown profile":     {Profile: "turbo", Targets: []TuningTarget{{Node: "node-1", HostID: "h1"}}},
		"no node":             {Profile: "general"},
		"bad node name":       {Profile: "general", Targets: []TuningTarget{{Node: "Node 1;rm", HostID: "h1"}}},
		"no host":             {Profile: "general", Targets: []TuningTarget{{Node: "node-1"}}},
		"same node twice":     {Profile: "general", Targets: []TuningTarget{{Node: "node-1", HostID: "h1"}, {Node: "node-1", HostID: "h2"}}},
		"two nodes, one host": {Profile: "general", Targets: []TuningTarget{{Node: "node-1", HostID: "h1"}, {Node: "node-2", HostID: "h1"}}},
	} {
		if _, err := service.StartNodeTuning(ctx, admin, cluster.ID, params); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
	member := hosts.User{ID: "u-ro", Role: "user"}
	if _, err := service.StartNodeTuning(ctx, member, cluster.ID, TuningParams{Profile: "general", Targets: []TuningTarget{{Node: "node-1", HostID: "node-1"}}}); !errors.Is(err, ErrDenied) {
		t.Errorf("a member may not tune nodes: %v", err)
	}
}

func TestNodeTuningOnASingleNodeRestartsWithoutDraining(t *testing.T) {
	exec := (&hostScript{}).
		on("node-1", "@@NAME", probeNode1).
		on("node-1", "@@RESTARTED", "@@RESTARTED").
		on("node-1", "get nodes -o wide", nodeLines("node-1:Ready:control-plane,master:10.0.0.5"))
	service, cluster := tuningService(t, exec)
	task, err := service.StartNodeTuning(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, cluster.ID, TuningParams{Profile: "small", Targets: []TuningTarget{{Node: "node-1", HostID: "node-1"}}})
	if err != nil {
		t.Fatal(err)
	}
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State != "succeeded" {
		t.Fatalf("task %s: %s\n%s", done.State, done.Error, strings.Join(done.Log, "\n"))
	}
	if len(exec.sent("", "kubectl drain")) != 0 {
		t.Error("a single node keeps its pods: it must not be drained")
	}
	written := exec.sent("node-1", tuningConfig)
	if len(written) == 0 || !strings.Contains(written[0], `"max-pods=60"`) || !strings.Contains(written[0], "systemctl restart k3s") {
		t.Fatalf("the small profile was not written and K3s restarted: %q", written)
	}
}

func TestNodeTuningDrainsAndReopensWhenOthersCanTakeThePods(t *testing.T) {
	exec := (&hostScript{}).
		on("node-2", "@@NAME", "@@NAME node-2\n@@SVC k3s-agent").
		on("node-2", "@@RESTARTED", "@@RESTARTED").
		on("node-1", "get nodes -o wide", nodeLines("node-1:Ready:control-plane,master:10.0.0.5", "node-2:Ready:<none>:10.0.0.6"))
	service, cluster := tuningService(t, exec)
	task, err := service.StartNodeTuning(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, cluster.ID, TuningParams{Profile: "general", Targets: []TuningTarget{{Node: "node-2", HostID: "node-2"}}})
	if err != nil {
		t.Fatal(err)
	}
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State != "succeeded" {
		t.Fatalf("task %s: %s", done.State, done.Error)
	}
	if len(exec.sent("node-1", "kubectl drain 'node-2'")) != 1 || len(exec.sent("node-1", "kubectl uncordon 'node-2'")) != 1 {
		t.Fatalf("node-2 must be drained before and opened after: %v", exec.calls)
	}
	if len(exec.sent("node-2", "systemctl restart k3s-agent")) == 0 {
		t.Error("a worker restarts k3s-agent, not k3s")
	}
}

func TestNodeTuningTakesTheSettingsOutWhenTheRestartFails(t *testing.T) {
	exec := (&hostScript{}).
		on("node-2", "@@NAME", "@@NAME node-2\n@@SVC k3s-agent").
		on("node-2", "@@RESTARTED", "Job for k3s-agent.service failed").
		on("node-1", "get nodes -o wide", nodeLines("node-1:Ready:control-plane,master:10.0.0.5", "node-2:Ready:<none>:10.0.0.6"))
	service, cluster := tuningService(t, exec)
	task, _ := service.StartNodeTuning(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, cluster.ID, TuningParams{Profile: "dense", Targets: []TuningTarget{{Node: "node-2", HostID: "node-2"}}})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "已去掉调优配置") {
		t.Fatalf("a failed restart must fail the task and say the settings were removed: %s %s", done.State, done.Error)
	}
	if len(exec.sent("node-2", "rm -f "+tuningConfig)) == 0 {
		t.Error("the tuning drop-in must be removed again")
	}
	if len(exec.sent("node-1", "kubectl uncordon 'node-2'")) == 0 {
		t.Error("the drained node must be opened again")
	}
}

func TestNodeTuningRefusesAHostThatIsNotTheNode(t *testing.T) {
	exec := (&hostScript{}).
		on("node-2", "@@NAME", "@@NAME web-7\n@@SVC k3s-agent").
		on("node-1", "get nodes -o wide", nodeLines("node-1:Ready:control-plane,master:10.0.0.5", "node-2:Ready:<none>:10.0.0.6"))
	service, cluster := tuningService(t, exec)
	task, _ := service.StartNodeTuning(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, cluster.ID, TuningParams{Profile: "general", Targets: []TuningTarget{{Node: "node-2", HostID: "node-2"}}})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "不是节点 node-2") {
		t.Fatalf("the wrong host must stop the task before anything is written: %s %s", done.State, done.Error)
	}
	if len(exec.sent("", tuningConfig)) != 0 {
		t.Error("nothing may be written to the wrong host")
	}
}

func TestNodeTuningRefusesANodeThatIsNotReady(t *testing.T) {
	exec := (&hostScript{}).
		on("node-1", "get nodes -o wide", nodeLines("node-1:Ready:control-plane,master:10.0.0.5", "node-2:NotReady:<none>:10.0.0.6"))
	service, cluster := tuningService(t, exec)
	task, _ := service.StartNodeTuning(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, cluster.ID, TuningParams{Profile: "general", Targets: []TuningTarget{{Node: "node-2", HostID: "node-2"}}})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "不是就绪状态") {
		t.Fatalf("a NotReady node must not be tuned: %s %s", done.State, done.Error)
	}
}

func TestTeardownNeedsTheClusterNameAndKeepsServersOutOfAgents(t *testing.T) {
	service, cluster := tuningService(t, &hostScript{})
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	ctx := context.Background()
	if _, err := service.StartTeardown(ctx, admin, cluster.ID, TeardownParams{Confirm: "wrong"}); !errors.Is(err, ErrInvalid) {
		t.Errorf("a wrong name must refuse: %v", err)
	}
	if _, err := service.StartTeardown(ctx, admin, cluster.ID, TeardownParams{Confirm: cluster.Name, Agents: []UpgradeAgent{{Node: "node-1", HostID: cluster.HostID}}}); !errors.Is(err, ErrInvalid) {
		t.Errorf("the server's host listed as a worker must refuse: %v", err)
	}
}

func TestTeardownUninstallsWorkersFirstAndForgetsTheCluster(t *testing.T) {
	exec := (&hostScript{}).
		on("node-1", "get nodes -o wide", nodeLines("node-1:Ready:control-plane,master:10.0.0.5", "node-2:Ready:<none>:10.0.0.6", "node-3:Ready:<none>:10.0.0.7")).
		on("", "k3s-uninstall.sh", "@@GONE")
	service, cluster := tuningService(t, exec)
	task, err := service.StartTeardown(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, cluster.ID, TeardownParams{Confirm: cluster.Name, Agents: []UpgradeAgent{{Node: "node-2", HostID: "node-2"}}})
	if err != nil {
		t.Fatal(err)
	}
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State != "succeeded" {
		t.Fatalf("teardown %s: %s", done.State, done.Error)
	}
	order := []string{}
	for _, call := range exec.calls {
		if strings.Contains(call.script, "k3s-uninstall.sh") {
			order = append(order, call.host)
		}
	}
	if strings.Join(order, ",") != "node-2,node-1" {
		t.Fatalf("workers first, the first server last: %v", order)
	}
	if !strings.Contains(strings.Join(done.Log, "\n"), "node-3") {
		t.Error("a worker without a panel host must be named for manual removal")
	}
	haWaitFor(t, 5e9, "the cluster record to go", func() bool {
		_, _, err := service.Store.Get(context.Background(), cluster.ID)
		return err != nil
	})
}

func TestTeardownStopsWhenK3sIsLeftBehind(t *testing.T) {
	exec := (&hostScript{}).
		on("node-1", "get nodes -o wide", nodeLines("node-1:Ready:control-plane,master:10.0.0.5")).
		on("", "k3s-uninstall.sh", "@@LEFT")
	service, cluster := tuningService(t, exec)
	task, _ := service.StartTeardown(context.Background(), hosts.User{ID: "u-admin", Role: RoleAdmin}, cluster.ID, TeardownParams{Confirm: cluster.Name})
	done := waitState(t, service, task.ID, "succeeded", "failed", "rolledBack")
	if done.State == "succeeded" || !strings.Contains(done.Error, "没有卸载干净") {
		t.Fatalf("K3s still on the host must fail the teardown: %s %s", done.State, done.Error)
	}
	if _, _, err := service.Store.Get(context.Background(), cluster.ID); err != nil {
		t.Error("a failed teardown must keep the cluster record")
	}
}
