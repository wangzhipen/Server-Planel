package k8s

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/migration"
)

// TestHAEndToEnd is the acceptance of K3s high availability on three lab
// machines (desktop TestLabHAMachines makes them and writes the file
// SP_HA_E2E names): one server becomes three behind a virtual IP, a
// workload runs, the first server is powered off and the API and the
// workload keep answering; then snapshots and a restore, node tuning and
// teardown. The panel's real tasks run; only the Agent is stood in for by
// SSH.
func TestHAEndToEnd(t *testing.T) {
	file := os.Getenv("SP_HA_E2E")
	if file == "" {
		t.Skip("set SP_HA_E2E to the lab's ha-machines.json")
	}
	data, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var machines []sshMachine
	if err := json.Unmarshal(data, &machines); err != nil || len(machines) != 3 {
		t.Fatalf("machines: %v %d", err, len(machines))
	}
	labDir := filepath.Dir(file)
	vip := "10.88.0.100"
	runner := &sshExec{machines: map[string]sshMachine{}}
	for _, machine := range machines {
		runner.machines[machine.Name] = machine
	}
	h1, h2, h3 := machines[0].Name, machines[1].Name, machines[2].Name
	ctx := context.Background()
	admin := hosts.User{ID: "u-admin", Role: RoleAdmin}
	run := func(host, script string, timeout time.Duration) string {
		t.Helper()
		result, err := runner.Run(ctx, admin, host, script, timeout)
		if err != nil {
			t.Fatalf("%s: %v\n%s", host, err, result.Output)
		}
		return result.Output
	}
	db, err := migration.Open(filepath.Join(t.TempDir(), "k8s.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := EnsureSchema(ctx, db.Database()); err != nil {
		t.Fatal(err)
	}
	service := &Service{
		Store: Store{DB: db.Database()},
		Hosts: allowAll{},
		Exec:  runner,
		// The panel's own API reads are not part of this test.
		DialAgent: func(context.Context, string, string, bool) (net.Conn, error) {
			return nil, errors.New("no API connection in this test")
		},
		Seal: func(v string) (string, error) { return "sealed:" + v, nil },
		Open: func(v string) (string, error) { return strings.TrimPrefix(v, "sealed:"), nil },
	}
	waitTask := func(task Task, limit time.Duration) Task {
		t.Helper()
		deadline := time.Now().Add(limit)
		shown := 0
		for {
			current, err := service.Store.task(ctx, task.ID)
			if err != nil {
				t.Fatal(err)
			}
			for ; shown < len(current.Log); shown++ {
				t.Logf("  [%s] %s", task.Kind, current.Log[shown])
			}
			if current.State != "running" {
				if current.State != "done" && current.State != "succeeded" && current.State != "success" {
					t.Fatalf("%s ended %s: %s", task.Title, current.State, current.Error)
				}
				return current
			}
			if time.Now().After(deadline) {
				t.Fatalf("%s still running after %s", task.Title, limit)
			}
			time.Sleep(5 * time.Second)
		}
	}
	nodes := func() []ClusterNode {
		return parseNodes(run(h2, listNodes, time.Minute))
	}

	// SP_HA_E2E_EXISTING: the three already make an HA cluster (an earlier
	// run built it); carry on from there.
	existing := os.Getenv("SP_HA_E2E_EXISTING") != ""
	var task Task
	cluster := Cluster{ID: "ha", Name: "ha-lab", Mode: "agent", HostID: h1, Server: "https://127.0.0.1:6443", Platform: "K3s", Status: StatusOnline, CreatedBy: admin.ID, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if existing {
		cluster.HA, cluster.VIP, cluster.ServerHosts = true, vip, []string{h1, h2, h3}
		if err := service.Store.Save(ctx, cluster, "sealed:token"); err != nil {
			t.Fatal(err)
		}
	}
	if !existing {
		// A clean start: no K3s anywhere.
		if os.Getenv("SP_HA_E2E_KEEP_K3S") == "" {
			for _, host := range []string{h3, h2, h1} {
				run(host, uninstallK3s+"\nrm -rf /etc/rancher/k3s", 10*time.Minute)
			}
		}

		// 1. One server, installed the way the software market does it.
		t.Log("installing single-server K3s on " + h1)
		install := run(h1, scriptLines(
			scriptLines(registryMirrors...),
			`W=$(mktemp -d)`,
			`curl -sfL -m 120 -o "$W/i.sh" https://rancher-mirror.rancher.cn/k3s/k3s-install.sh || curl -sfL -m 120 -o "$W/i.sh" https://get.k3s.io || { echo "@@ERROR download"; exit 4; }`,
			k3sSources,
			`export INSTALL_K3S_CHANNEL=v1.34 INSTALL_K3S_SKIP_SELINUX_RPM=true INSTALL_K3S_SELINUX_WARN=true INSTALL_K3S_EXEC="server --write-kubeconfig-mode 600 --disable traefik $REG"`,
			`sh "$W/i.sh" > "$W/log" 2>&1 || { tail -n 20 "$W/log"; echo "@@ERROR install"; exit 4; }`,
			`for i in $(seq 1 60); do /usr/local/bin/k3s kubectl get nodes 2>/dev/null | grep -q ' Ready' && { echo "@@READY"; break; }; sleep 5; done`,
			`echo "@@VERSION $(/usr/local/bin/k3s --version | head -n1 | awk '{print $3}')"`,
		), 20*time.Minute)
		if !strings.Contains(install, "@@READY") {
			t.Fatalf("single server did not come up:\n%s", install)
		}
		cluster.Version = outputValue(install, "@@VERSION")
		if err := service.Store.Save(ctx, cluster, "sealed:token"); err != nil {
			t.Fatal(err)
		}

		// 2. High availability with two more servers, in one task.
		task, err = service.StartHAEnable(ctx, admin, cluster.ID, HAParams{VIP: vip, Servers: []string{h2, h3}})
		if err != nil {
			t.Fatal(err)
		}
		waitTask(task, 75*time.Minute)
	}
	servers := 0
	for deadline := time.Now().Add(5 * time.Minute); ; time.Sleep(10 * time.Second) {
		servers = 0
		for _, node := range nodes() {
			if node.ControlPlane && strings.HasPrefix(node.Status, "Ready") && strings.HasPrefix(node.InternalIP, "10.88.0.") {
				servers++
			}
		}
		if servers == 3 || time.Now().After(deadline) {
			break
		}
	}
	if servers != 3 {
		t.Fatalf("want 3 ready servers on the lab network, got %+v", nodes())
	}
	info, err := service.HAInfo(ctx, admin, cluster.ID)
	if err != nil {
		t.Fatal(err)
	}
	leaders := 0
	for _, server := range info.Servers {
		if !server.Online || server.K3s != "active" {
			t.Fatalf("server %+v", server)
		}
		if server.Leader {
			leaders++
		}
	}
	if !info.HA || !info.VIPUp || info.Datastore != "etcd" || len(info.Servers) != 3 || leaders != 1 {
		t.Fatalf("HA info %+v", info)
	}

	// 3. A workload on all three nodes behind a NodePort.
	run(h1, `cat <<'SPEOF' | /usr/local/bin/k3s kubectl apply -f - >/dev/null
apiVersion: apps/v1
kind: Deployment
metadata: {name: web, namespace: default}
spec:
  replicas: 3
  selector: {matchLabels: {app: web}}
  template:
    metadata: {labels: {app: web}}
    spec:
      topologySpreadConstraints:
        - {maxSkew: 1, topologyKey: kubernetes.io/hostname, whenUnsatisfiable: DoNotSchedule, labelSelector: {matchLabels: {app: web}}}
      containers:
        - name: web
          image: docker.io/library/nginx:1.27-alpine
          ports: [{containerPort: 80}]
          readinessProbe: {httpGet: {path: /, port: 80}, periodSeconds: 2}
---
apiVersion: v1
kind: Service
metadata: {name: web, namespace: default}
spec:
  type: NodePort
  selector: {app: web}
  ports: [{port: 80, targetPort: 80, nodePort: 30080}]
SPEOF
/usr/local/bin/k3s kubectl rollout status deploy/web --timeout=1800s`, 32*time.Minute)

	// 4. A snapshot before anything breaks.
	task, err = service.StartEtcdSnapshot(ctx, admin, cluster.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitTask(task, 10*time.Minute)

	// 5. The first server goes off; the third keeps asking the API (by the
	// VIP) and the workload (by the second's NodePort) every second.
	h2IP := runner.machines[h2].LabIP
	run(h3, `nohup sh -c 'for i in $(seq 1 150); do A=$(curl -sk -m 2 https://`+vip+`:6443/ping); W=$(curl -s -m 2 -o /dev/null -w "%{http_code}" http://`+h2IP+`:30080/); echo "$i $A $W"; sleep 1; done' > /tmp/sp-probe.log 2>&1 &`, time.Minute)
	time.Sleep(10 * time.Second)
	t.Logf("powering off %s", h1)
	_, _ = runner.Run(ctx, admin, h1, `systemctl poweroff`, 30*time.Second)
	time.Sleep(150 * time.Second)
	probe := run(h3, `cat /tmp/sp-probe.log`, time.Minute)
	apiDown, worstAPI, webFailed, tailFailed := 0, 0, 0, 0
	lines := strings.Split(strings.TrimSpace(probe), "\n")
	for index, line := range lines {
		fields := strings.Fields(line)
		api := len(fields) >= 2 && fields[1] == "pong"
		web := len(fields) >= 3 && fields[len(fields)-1] == "200"
		if api {
			apiDown = 0
		} else {
			apiDown++
			worstAPI = max(worstAPI, apiDown)
		}
		if !web {
			webFailed++
			if index >= len(lines)-30 {
				tailFailed++
			}
		}
	}
	t.Logf("API by the VIP: at most %d s without an answer; workload: %d of %d requests failed, %d in the last 30", worstAPI, webFailed, len(lines), tailFailed)
	if len(lines) < 100 || worstAPI > 20 || tailFailed > 0 || webFailed > len(lines)/3 {
		t.Fatalf("the cluster did not ride through the failure:\n%s", probe)
	}
	// The panel still manages the cluster through the servers left.
	info, err = service.HAInfo(ctx, admin, cluster.ID)
	if err != nil {
		t.Fatal(err)
	}
	online := 0
	for _, server := range info.Servers {
		if server.Online {
			online++
		}
	}
	if online != 2 || !info.VIPUp {
		t.Fatalf("with one server off: %+v", info)
	}
	run(h2, `/usr/local/bin/k3s kubectl --server https://`+vip+`:6443 get nodes >/dev/null`, time.Minute)

	// 6. The first server comes back and rejoins.
	if err := os.WriteFile(filepath.Join(labDir, "ha-start-"+h1), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	haWaitFor(t, 10*time.Minute, h1+" back and ready", func() bool {
		if _, err := runner.Run(ctx, admin, h1, `true`, 20*time.Second); err != nil {
			return false
		}
		ready := 0
		for _, node := range nodes() {
			if strings.HasPrefix(node.Status, "Ready") {
				ready++
			}
		}
		return ready == 3
	})

	// 7. Restore: what was created after the snapshot goes away.
	run(h1, `/usr/local/bin/k3s kubectl create configmap after-snapshot -n default --from-literal=a=b >/dev/null`, time.Minute)
	info, err = service.HAInfo(ctx, admin, cluster.ID)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := ""
	for _, item := range info.Snapshots {
		if strings.HasPrefix(item.Name, "server-panel") && strings.Contains(item.Name, h1) {
			snapshot = item.Name
		}
	}
	if snapshot == "" {
		t.Fatalf("no panel snapshot of %s in %+v", h1, info.Snapshots)
	}
	task, err = service.StartEtcdRestore(ctx, admin, cluster.ID, EtcdRestoreParams{Snapshot: snapshot})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(task, 40*time.Minute)
	if out := run(h1, `/usr/local/bin/k3s kubectl get configmap after-snapshot -n default 2>&1; /usr/local/bin/k3s kubectl get deploy web -n default -o name 2>&1`, time.Minute); !strings.Contains(out, "NotFound") || !strings.Contains(out, "deployment.apps/web") {
		t.Fatalf("after the restore:\n%s", out)
	}

	// 8. Tuning for small machines, every node.
	targets := []TuningTarget{}
	for _, node := range nodes() {
		for _, machine := range machines {
			if machine.LabIP == node.InternalIP {
				targets = append(targets, TuningTarget{Node: node.Name, HostID: machine.Name})
			}
		}
	}
	task, err = service.StartNodeTuning(ctx, admin, cluster.ID, TuningParams{Profile: "small", Targets: targets})
	if err != nil {
		t.Fatal(err)
	}
	waitTask(task, 40*time.Minute)
	tuning, err := service.TuningInfo(ctx, admin, cluster.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, node := range tuning.Nodes {
		if node.MaxPods != "60" {
			t.Fatalf("node %s allows %s pods after tuning", node.Name, node.MaxPods)
		}
	}

	// 9. Teardown.
	if os.Getenv("SP_HA_E2E_KEEP") != "" {
		t.Log("keeping the cluster")
		return
	}
	task, err = service.StartTeardown(ctx, admin, cluster.ID, TeardownParams{Confirm: cluster.Name})
	if err != nil {
		t.Fatal(err)
	}
	waitTaskGone := task
	deadline := time.Now().Add(30 * time.Minute)
	for time.Now().Before(deadline) {
		if _, _, err := service.Store.Get(ctx, cluster.ID); err != nil {
			break
		}
		current, err := service.Store.task(ctx, waitTaskGone.ID)
		if err == nil && current.State != "running" && current.State != "done" && current.State != "succeeded" && current.State != "success" {
			t.Fatalf("teardown %s: %s", current.State, current.Error)
		}
		time.Sleep(5 * time.Second)
	}
	if _, _, err := service.Store.Get(ctx, cluster.ID); err == nil {
		t.Fatal("the torn-down cluster is still registered")
	}
	for _, machine := range machines {
		if out := run(machine.Name, `command -v k3s || echo "@@NONE"`, time.Minute); !strings.Contains(out, "@@NONE") {
			t.Fatalf("K3s left on %s", machine.Name)
		}
	}
	_ = os.WriteFile(filepath.Join(labDir, "ha-done"), nil, 0o600)
}

func haWaitFor(t *testing.T, limit time.Duration, what string, done func() bool) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !done() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Second)
	}
}

type sshMachine struct {
	Name       string `json:"name"`
	ID         string `json:"id"`
	SSHPort    int    `json:"sshPort"`
	User       string `json:"user"`
	Key        string `json:"key"`
	KnownHosts string `json:"knownHosts"`
	LabIP      string `json:"labIp"`
}

// sshExec stands in for the Agent: the script runs as root through sudo,
// a non-zero exit is a result, not an error, as with the Agent.
type sshExec struct{ machines map[string]sshMachine }

func (s *sshExec) Run(ctx context.Context, _ hosts.User, hostID, script string, timeout time.Duration) (hostexec.Result, error) {
	machine, ok := s.machines[hostID]
	if !ok {
		return hostexec.Result{}, fmt.Errorf("unknown host %s", hostID)
	}
	program := "ssh"
	if runtime.GOOS == "windows" {
		program = filepath.Join(os.Getenv("SystemRoot"), "System32", "OpenSSH", "ssh.exe")
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := exec.CommandContext(ctx, program, "-i", machine.Key, "-p", strconv.Itoa(machine.SSHPort),
		"-o", "StrictHostKeyChecking=accept-new", "-o", "UserKnownHostsFile="+machine.KnownHosts, "-o", "HostKeyAlias=sp-lab-"+machine.ID,
		"-o", "BatchMode=yes", "-o", "ConnectTimeout=10", "-o", "ServerAliveInterval=15", "-o", "ServerAliveCountMax=3",
		machine.User+"@127.0.0.1", "sudo sh -s")
	command.Stdin = strings.NewReader(script + "\n")
	var output bytes.Buffer
	command.Stdout, command.Stderr = &output, &output
	err := command.Run()
	result := hostexec.Result{HostID: hostID, Output: output.String()}
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit) && exit.ExitCode() != 255 && ctx.Err() == nil:
		result.ExitCode = exit.ExitCode()
	default:
		return result, fmt.Errorf("ssh %s: %w", hostID, err)
	}
	return result, nil
}
