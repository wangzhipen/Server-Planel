package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Node tuning and cluster teardown for K3s clusters on panel hosts.
//
// A tuning profile is a K3s config drop-in with kubelet settings (pods per
// node, resources kept for the system, eviction thresholds, image garbage
// collection) and a sysctl file; it is written on one node at a time, which
// is drained first when other nodes can take its pods, restarted, waited for
// and opened again.
//
// Teardown uninstalls K3s from every node the panel knows, workers first and
// the first server last, then forgets the cluster.

const (
	tuningConfig = "/etc/rancher/k3s/config.yaml.d/50-server-panel-tuning.yaml"
	tuningSysctl = "/etc/sysctl.d/90-server-panel-k8s.conf"
)

// TuningProfile is one set of node settings.
type TuningProfile struct {
	Name    string   `json:"name"`
	Kubelet []string `json:"kubelet"`
	Sysctl  []string `json:"sysctl"`
}

// TuningProfiles are the profiles offered, "default" removing the panel's
// settings.
var TuningProfiles = []TuningProfile{
	{Name: "general", Kubelet: []string{
		"max-pods=110",
		"system-reserved=cpu=200m,memory=384Mi",
		"kube-reserved=cpu=200m,memory=256Mi",
		"eviction-hard=memory.available<256Mi,nodefs.available<10%,imagefs.available<10%",
		"image-gc-high-threshold=80",
		"image-gc-low-threshold=65",
	}, Sysctl: []string{
		"fs.inotify.max_user_watches=524288",
		"fs.inotify.max_user_instances=1024",
		"vm.max_map_count=262144",
	}},
	{Name: "dense", Kubelet: []string{
		"max-pods=250",
		"system-reserved=cpu=500m,memory=768Mi",
		"kube-reserved=cpu=500m,memory=512Mi",
		"eviction-hard=memory.available<512Mi,nodefs.available<10%,imagefs.available<10%",
		"eviction-soft=memory.available<1Gi",
		"eviction-soft-grace-period=memory.available=1m",
		"image-gc-high-threshold=75",
		"image-gc-low-threshold=60",
		"serialize-image-pulls=false",
	}, Sysctl: []string{
		"fs.inotify.max_user_watches=1048576",
		"fs.inotify.max_user_instances=8192",
		"fs.file-max=2097152",
		"vm.max_map_count=262144",
		"net.core.somaxconn=32768",
		"net.ipv4.ip_local_port_range=1024 65000",
		"net.ipv4.neigh.default.gc_thresh1=4096",
		"net.ipv4.neigh.default.gc_thresh2=8192",
		"net.ipv4.neigh.default.gc_thresh3=16384",
	}},
	{Name: "small", Kubelet: []string{
		"max-pods=60",
		"system-reserved=cpu=100m,memory=192Mi",
		"kube-reserved=cpu=100m,memory=128Mi",
		"eviction-hard=memory.available<100Mi,nodefs.available<8%,imagefs.available<8%",
		"image-gc-high-threshold=70",
		"image-gc-low-threshold=50",
	}, Sysctl: []string{
		"fs.inotify.max_user_watches=262144",
		"fs.inotify.max_user_instances=512",
		"vm.swappiness=10",
	}},
	{Name: "default"},
}

func tuningProfile(name string) (TuningProfile, bool) {
	for _, profile := range TuningProfiles {
		if profile.Name == name {
			return profile, true
		}
	}
	return TuningProfile{}, false
}

// TuningTarget is a node and the panel host it runs on.
type TuningTarget = UpgradeAgent

type TuningParams struct {
	Profile string         `json:"profile"`
	Targets []TuningTarget `json:"targets"`
}

type TeardownParams struct {
	Confirm string         `json:"confirm"`
	Agents  []UpgradeAgent `json:"agents,omitempty"`
}

// TuningInfo is what the tuning dialog shows: each node's profile now.
type TuningInfo struct {
	Profiles []TuningProfile `json:"profiles"`
	Nodes    []TuningNode    `json:"nodes"`
}

type TuningNode struct {
	ClusterNode
	MaxPods string `json:"maxPods"`
}

func init() {
	runners["node-tuning"] = func(raw json.RawMessage) (taskRunner, error) {
		var params TuningParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return &nodeTuning{params: params}, nil
	}
	runners["cluster-teardown"] = func(raw json.RawMessage) (taskRunner, error) {
		var params TeardownParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return &clusterTeardown{params: params}, nil
	}
}

// TuningScript writes (or, for "default", removes) the profile's files.
func TuningScript(profile TuningProfile) string {
	if profile.Name == "default" {
		return scriptLines(`rm -f `+tuningConfig+` `+tuningSysctl, `sysctl --system >/dev/null 2>&1; true`)
	}
	config := []string{`# server-panel node profile: ` + profile.Name, `kubelet-arg+:`}
	for _, arg := range profile.Kubelet {
		config = append(config, `  - "`+arg+`"`)
	}
	sysctl := []string{`# server-panel node profile: ` + profile.Name}
	sysctl = append(sysctl, profile.Sysctl...)
	return scriptLines(
		`mkdir -p /etc/rancher/k3s/config.yaml.d /etc/sysctl.d`,
		`cat > `+tuningConfig+` <<'SPEOF'`,
		scriptLines(config...),
		`SPEOF`,
		`cat > `+tuningSysctl+` <<'SPEOF'`,
		scriptLines(sysctl...),
		`SPEOF`,
		`sysctl -p `+tuningSysctl+` >/dev/null 2>&1 || true`,
	)
}

// TuningInfo reads each node's pod capacity, which tells the profile.
func (s *Service) TuningInfo(ctx context.Context, user hosts.User, clusterID string) (TuningInfo, error) {
	cluster, err := s.k3sServer(ctx, user, clusterID)
	if err != nil {
		return TuningInfo{}, err
	}
	result, err := s.Exec.Run(ctx, user, cluster.HostID, scriptLines(
		listNodes,
		`/usr/local/bin/k3s kubectl get nodes -o jsonpath='{range .items[*]}@@PODS {.metadata.name} {.status.capacity.pods}{"\n"}{end}' 2>/dev/null`,
	), time.Minute)
	if err != nil {
		return TuningInfo{}, fmt.Errorf("无法读取节点：%w", err)
	}
	pods := map[string]string{}
	for _, line := range strings.Split(strings.ReplaceAll(result.Output, "\r", ""), "\n") {
		if fields := strings.Fields(line); len(fields) == 3 && fields[0] == "@@PODS" {
			pods[fields[1]] = fields[2]
		}
	}
	info := TuningInfo{Profiles: TuningProfiles, Nodes: []TuningNode{}}
	for _, node := range parseNodes(result.Output) {
		info.Nodes = append(info.Nodes, TuningNode{ClusterNode: node, MaxPods: pods[node.Name]})
	}
	return info, nil
}

func (s *Service) StartNodeTuning(ctx context.Context, user hosts.User, clusterID string, params TuningParams) (Task, error) {
	cluster, err := s.k3sServer(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	if _, ok := tuningProfile(params.Profile); !ok || len(params.Targets) == 0 || len(params.Targets) > 50 {
		return Task{}, ErrInvalid
	}
	seen := map[string]bool{}
	for _, target := range params.Targets {
		if !nodeName.MatchString(target.Node) || target.HostID == "" || seen[target.Node] || seen["host:"+target.HostID] {
			return Task{}, fmt.Errorf("%w: each node needs its own host", ErrInvalid)
		}
		seen[target.Node], seen["host:"+target.HostID] = true, true
		if _, err := s.Hosts.AuthorizeHost(user, target.HostID); err != nil {
			return Task{}, ErrDenied
		}
	}
	return s.startTask(ctx, user, cluster, "node-tuning", "节点调优："+params.Profile, params, false, "node-tuning", "cluster-upgrade")
}

func (s *Service) StartTeardown(ctx context.Context, user hosts.User, clusterID string, params TeardownParams) (Task, error) {
	cluster, err := s.k3sServer(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	if strings.TrimSpace(params.Confirm) != cluster.Name {
		return Task{}, fmt.Errorf("%w: type the cluster's name to confirm", ErrInvalid)
	}
	for _, agent := range params.Agents {
		if !nodeName.MatchString(agent.Node) || agent.HostID == "" || containsString(serverHosts(cluster), agent.HostID) {
			return Task{}, ErrInvalid
		}
		if _, err := s.Hosts.AuthorizeHost(user, agent.HostID); err != nil {
			return Task{}, ErrDenied
		}
	}
	return s.startTask(ctx, user, cluster, "cluster-teardown", "拆除集群 "+cluster.Name, params, true, "cluster-teardown", "cluster-upgrade", "node-tuning", "ha", "etcd")
}

// waitReady waits for node to be Ready, asking the first server.
func waitReady(ctx context.Context, t *taskContext, node string, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for {
		result, err := t.service.Exec.Run(ctx, t.user, t.cluster.HostID, listNodes, time.Minute)
		if err == nil {
			for _, item := range parseNodes(result.Output) {
				if item.Name == node && strings.HasPrefix(item.Status, "Ready") {
					return nil
				}
			}
		}
		if time.Now().After(deadline) || t.cancelled() {
			return fmt.Errorf("节点 %s 在 %s 内没有就绪", node, limit)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Second):
		}
	}
}

type nodeTuning struct{ params TuningParams }

func (n *nodeTuning) steps() []string {
	steps := []string{"检查节点"}
	for _, target := range n.params.Targets {
		steps = append(steps, "调优并重启 "+target.Node)
	}
	return steps
}

func (n *nodeTuning) pointOfNoReturn() int { return 1 }

func (n *nodeTuning) rollback(context.Context, *taskContext) error { return nil }

func (n *nodeTuning) run(ctx context.Context, t *taskContext, step int) error {
	exec := t.service.Exec
	profile, _ := tuningProfile(n.params.Profile)
	if step == 0 {
		result, err := exec.Run(ctx, t.user, t.cluster.HostID, listNodes, time.Minute)
		if err != nil {
			return fmt.Errorf("无法读取节点：%w", err)
		}
		known := map[string]ClusterNode{}
		for _, node := range parseNodes(result.Output) {
			known[node.Name] = node
		}
		for _, target := range n.params.Targets {
			node, ok := known[target.Node]
			if !ok {
				return fmt.Errorf("集群里没有节点 %s", target.Node)
			}
			if !strings.HasPrefix(node.Status, "Ready") {
				return fmt.Errorf("节点 %s 当前不是就绪状态（%s），先处理好再调优", node.Name, node.Status)
			}
			probe, err := exec.Run(ctx, t.user, target.HostID, `echo "@@NAME $(hostname | tr 'A-Z' 'a-z')"; systemctl is-active -q k3s && echo "@@SVC k3s"; systemctl is-active -q k3s-agent && echo "@@SVC k3s-agent"; true`, time.Minute)
			if err != nil {
				return fmt.Errorf("连不上节点 %s 的主机：%w", target.Node, err)
			}
			if outputValue(probe.Output, "@@NAME") != target.Node {
				return fmt.Errorf("所选主机不是节点 %s（主机名 %s）", target.Node, outputValue(probe.Output, "@@NAME"))
			}
			if outputValue(probe.Output, "@@SVC") == "" {
				return fmt.Errorf("节点 %s 的主机上没有运行 K3s", target.Node)
			}
			t.task.Data["svc:"+target.Node] = outputValue(probe.Output, "@@SVC")
			t.task.Data["ready"] = fmt.Sprint(readyCount(known))
		}
		t.logf("配置「%s」，%d 个节点逐台调优", profile.Name, len(n.params.Targets))
		return nil
	}
	target := n.params.Targets[step-1]
	node, service := target.Node, t.task.Data["svc:"+target.Node]
	// Other nodes take the pods while this one restarts; a single node
	// keeps them (they come back with it).
	drain := t.task.Data["ready"] != "1"
	if drain {
		result, _ := exec.Run(ctx, t.user, t.cluster.HostID, `/usr/local/bin/k3s kubectl drain '`+node+`' --ignore-daemonsets --delete-emptydir-data --force --timeout=150s 2>&1 | tail -n 4`, 4*time.Minute)
		t.logf("腾空 %s：%s", node, tailLines(result.Output, 2))
	}
	result, err := exec.Run(ctx, t.user, target.HostID, scriptLines(TuningScript(profile), `systemctl restart `+service+` && echo "@@RESTARTED"`), 5*time.Minute)
	if err != nil || !strings.Contains(result.Output, "@@RESTARTED") {
		// Without the new settings the node runs as before: take them out.
		_, _ = exec.Run(ctx, t.user, target.HostID, scriptLines(`rm -f `+tuningConfig, `systemctl restart `+service), 5*time.Minute)
		if drain {
			_, _ = exec.Run(ctx, t.user, t.cluster.HostID, `/usr/local/bin/k3s kubectl uncordon '`+node+`'`, 2*time.Minute)
		}
		if err != nil {
			return fmt.Errorf("节点 %s 调优失败：%w", node, err)
		}
		return fmt.Errorf("节点 %s 重启失败，已去掉调优配置：\n%s", node, tailLines(result.Output, 10))
	}
	if err := waitReady(ctx, t, node, 6*time.Minute); err != nil {
		logs, _ := exec.Run(ctx, t.user, target.HostID, failedStartLogs(service), time.Minute)
		_, _ = exec.Run(ctx, t.user, target.HostID, scriptLines(`rm -f `+tuningConfig, `systemctl restart `+service), 5*time.Minute)
		return fmt.Errorf("%v；已去掉调优配置并重启。启动日志：\n%s", err, logs.Output)
	}
	if drain {
		_, _ = exec.Run(ctx, t.user, t.cluster.HostID, `/usr/local/bin/k3s kubectl uncordon '`+node+`'`, 2*time.Minute)
	}
	t.logf("节点 %s 已按「%s」调优并就绪", node, profile.Name)
	return nil
}

func readyCount(nodes map[string]ClusterNode) int {
	count := 0
	for _, node := range nodes {
		if strings.HasPrefix(node.Status, "Ready") {
			count++
		}
	}
	return count
}

type clusterTeardown struct{ params TeardownParams }

func (c *clusterTeardown) steps() []string {
	return []string{"检查集群", "卸载工作节点", "卸载其他控制节点", "卸载第一台服务器", "从面板移除集群"}
}

func (c *clusterTeardown) pointOfNoReturn() int { return 1 }

func (c *clusterTeardown) rollback(context.Context, *taskContext) error { return nil }

const uninstallK3s = `if [ -x /usr/local/bin/k3s-agent-uninstall.sh ]; then /usr/local/bin/k3s-agent-uninstall.sh >/dev/null 2>&1; fi
if [ -x /usr/local/bin/k3s-uninstall.sh ]; then /usr/local/bin/k3s-uninstall.sh >/dev/null 2>&1; fi
rm -f /etc/sysctl.d/90-server-panel-k8s.conf
command -v k3s >/dev/null 2>&1 && echo "@@LEFT" || echo "@@GONE"`

func (c *clusterTeardown) run(ctx context.Context, t *taskContext, step int) error {
	exec := t.service.Exec
	servers := serverHosts(t.cluster)
	uninstall := func(hostID, label string) error {
		result, err := exec.Run(ctx, t.user, hostID, uninstallK3s, 10*time.Minute)
		if err != nil {
			return fmt.Errorf("卸载 %s 失败：%w", label, err)
		}
		if strings.Contains(result.Output, "@@LEFT") {
			return fmt.Errorf("%s 上的 K3s 没有卸载干净", label)
		}
		t.logf("已卸载 %s", label)
		return nil
	}
	switch step {
	case 0:
		result, err := exec.Run(ctx, t.user, t.cluster.HostID, listNodes, time.Minute)
		if err != nil {
			return fmt.Errorf("连不上第一台服务器：%w", err)
		}
		nodes := parseNodes(result.Output)
		mapped := map[string]bool{}
		for _, agent := range c.params.Agents {
			mapped[agent.Node] = true
		}
		left := []string{}
		for _, node := range nodes {
			if !node.ControlPlane && !mapped[node.Name] {
				left = append(left, node.Name)
			}
		}
		if len(left) > 0 {
			t.logf("这些工作节点没有对应的面板主机，不会被卸载，需要自行在那些机器上运行 k3s-agent-uninstall.sh：%s", strings.Join(left, "、"))
		}
		t.logf("将卸载 %d 个工作节点和 %d 台服务器上的 K3s", len(c.params.Agents), len(servers))
	case 1:
		for _, agent := range c.params.Agents {
			if err := uninstall(agent.HostID, "工作节点 "+agent.Node); err != nil {
				return err
			}
		}
	case 2:
		for index := len(servers) - 1; index >= 1; index-- {
			if err := uninstall(servers[index], "控制节点"); err != nil {
				return err
			}
		}
	case 3:
		if err := uninstall(t.cluster.HostID, "第一台服务器"); err != nil {
			return err
		}
	case 4:
		// The record goes when this task has ended (removing the cluster
		// also removes its tasks).
		service, user, id, taskID := t.service, t.user, t.cluster.ID, t.task.ID
		go func() {
			for deadline := time.Now().Add(time.Minute); time.Now().Before(deadline); time.Sleep(200 * time.Millisecond) {
				if _, running := runningTasks.Load(taskID); !running {
					break
				}
			}
			if err := service.Remove(context.Background(), user, id, false); err != nil {
				log.Printf("k8s: forgetting the torn-down cluster %s: %v", id, err)
			}
		}()
		t.logf("K3s 已从所有节点卸载，集群记录随后从面板移除")
	}
	return nil
}
