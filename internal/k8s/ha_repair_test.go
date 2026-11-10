package k8s

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

// repairHosts plays three servers: s1 down (the target), s2 down too, s3 healthy.
type repairHosts struct {
	calls  []string // host: first line of the script
	joined bool
}

func (r *repairHosts) Run(_ context.Context, _ hosts.User, host, script string, _ time.Duration) (hostexec.Result, error) {
	first := strings.SplitN(script, "\n", 2)[0]
	r.calls = append(r.calls, host+": "+first)
	switch {
	case strings.HasPrefix(script, serverUp):
		if host == "s3" {
			return hostexec.Result{Output: "@@UP"}, nil
		}
		return hostexec.Result{}, nil
	case strings.HasPrefix(script, `echo "@@NODE`):
		return hostexec.Result{Output: "@@NODE node-" + host}, nil
	case strings.Contains(script, "node-ip"):
		return hostexec.Result{Output: "10.88.0.13\n"}, nil
	case strings.Contains(script, "45-server-panel-restore.yaml") && host == "s1":
		if !strings.Contains(script, `'10.88.0.13'`) || !strings.Contains(script, "rm -rf /var/lib/rancher/k3s/server/db") {
			return hostexec.Result{Output: "wrong script"}, nil
		}
		r.joined = true
		return hostexec.Result{Output: "@@READY"}, nil
	case script == listNodes:
		status := "NotReady"
		if r.joined {
			status = "Ready"
		}
		return hostexec.Result{Output: "@@NODE node-s1   " + status + "   control-plane,etcd   1d   v1.34   10.88.0.11   <none>\n@@NODE node-s3   Ready   control-plane,etcd   1d   v1.34   10.88.0.13   <none>\n"}, nil
	}
	return hostexec.Result{}, nil
}

func TestServerRepairSteps(t *testing.T) {
	db, err := migration.Open(filepath.Join(t.TempDir(), "k8s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := EnsureSchema(context.Background(), db.Database()); err != nil {
		t.Fatal(err)
	}
	fake := &repairHosts{}
	service := &Service{Store: Store{DB: db.Database()}, Exec: fake}
	cluster := Cluster{ID: "c", HostID: "s1", HA: true, ServerHosts: []string{"s1", "s2", "s3"}}
	task := &Task{ID: "t-repair", Data: map[string]string{}}
	context_ := &taskContext{service: service, task: task, cluster: cluster}
	runner := &serverRepair{params: ServerRepairParams{Host: "s1"}}
	for step := range runner.steps() {
		if err := runner.run(context.Background(), context_, step); err != nil {
			t.Fatalf("step %d: %v\ncalls: %s", step, err, strings.Join(fake.calls, "\n"))
		}
	}
	if task.Data["helper"] != "s3" || task.Data["node"] != "node-s1" || !fake.joined {
		t.Fatalf("data %v joined %v", task.Data, fake.joined)
	}
	deleted := false
	for _, call := range fake.calls {
		if strings.HasPrefix(call, "s3: ") && strings.Contains(call, "delete node 'node-s1'") {
			deleted = true
		}
		if strings.HasPrefix(call, "s2: ") && !strings.Contains(call, "is-active") {
			t.Fatalf("the other broken server was touched: %s", call)
		}
	}
	if !deleted {
		t.Fatalf("the old record was not removed through the healthy server:\n%s", strings.Join(fake.calls, "\n"))
	}

	// A healthy server is not repaired.
	fake.joined = true
	healthy := &serverRepair{params: ServerRepairParams{Host: "s3"}}
	fake3 := &taskContext{service: service, task: &Task{ID: "t2", Data: map[string]string{}}, cluster: Cluster{ID: "c", HostID: "s1", HA: true, ServerHosts: []string{"s1", "s3"}}}
	fakeUp := &repairUp{repairHosts: fake}
	service.Exec = fakeUp
	if err := healthy.run(context.Background(), fake3, 0); err == nil || !strings.Contains(err.Error(), "不需要修复") {
		t.Fatalf("a healthy server: %v", err)
	}
}

// repairUp answers every server as up.
type repairUp struct{ *repairHosts }

func (r *repairUp) Run(ctx context.Context, user hosts.User, host, script string, timeout time.Duration) (hostexec.Result, error) {
	if strings.HasPrefix(script, serverUp) {
		return hostexec.Result{Output: "@@UP"}, nil
	}
	if strings.HasPrefix(script, `echo "@@NODE`) {
		return hostexec.Result{Output: "@@NODE node-" + host + "\n@@UP"}, nil
	}
	return r.repairHosts.Run(ctx, user, host, script, timeout)
}
