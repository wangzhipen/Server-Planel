package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Cluster mode for K3s clusters connected through the Agent: another panel
// host joins as a node (k3s agent) of the cluster's server, or leaves it.
// Every command runs as root through the hosts' Agents; the join token is
// read on the server host, kept sealed in the task and never shown.

var (
	nodeAddress = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9.-]{0,252}$`)
	k3sVersion  = regexp.MustCompile(`^v\d+\.\d+\.\d+\+k3s\d+$`)
)

// JoinParams are a node-join task's inputs.
type JoinParams struct {
	HostID  string `json:"hostId"`
	Address string `json:"address"` // the server address the new node dials
	// Replace uninstalls a K3s server already on the host first (its own
	// single-node cluster and data are deleted).
	Replace bool `json:"replace,omitempty"`
	// Role "server" adds a control-plane server to an HA cluster; empty
	// (or "agent") a worker.
	Role string `json:"role,omitempty"`
}

// RemoveParams are a node-remove task's inputs.
type RemoveParams struct {
	Node   string `json:"node"`
	HostID string `json:"hostId,omitempty"` // uninstall the agent there too
}

// ClusterNode is one node as the server sees it.
type ClusterNode struct {
	Name         string `json:"name"`
	Status       string `json:"status"`
	Roles        string `json:"roles"`
	InternalIP   string `json:"internalIp"`
	ControlPlane bool   `json:"controlPlane"`
}

// JoinInfo is what the "add node" dialog needs.
type JoinInfo struct {
	ServerHostID string        `json:"serverHostId"`
	Addresses    []string      `json:"addresses"`
	Version      string        `json:"version"`
	Nodes        []ClusterNode `json:"nodes"`
	// HA clusters: nodes join through VIP; ServerHosts run the servers.
	HA          bool     `json:"ha"`
	VIP         string   `json:"vip"`
	ServerHosts []string `json:"serverHosts"`
}

func init() {
	runners["node-join"] = func(raw json.RawMessage) (taskRunner, error) {
		var params JoinParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return &nodeJoin{params: params}, nil
	}
	runners["node-remove"] = func(raw json.RawMessage) (taskRunner, error) {
		var params RemoveParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return &nodeRemove{params: params}, nil
	}
}

// k3sServer is the cluster's server host, for clusters the panel can grow.
func (s *Service) k3sServer(ctx context.Context, user hosts.User, clusterID string) (Cluster, error) {
	if user.Role != RoleAdmin {
		return Cluster{}, ErrDenied
	}
	if s.Exec == nil {
		return Cluster{}, ErrUnavailable
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Cluster{}, err
	}
	if cluster.Mode != "agent" || cluster.HostID == "" || !strings.EqualFold(cluster.Platform, "K3s") {
		return Cluster{}, fmt.Errorf("%w: nodes can be added to K3s clusters connected through the Agent", ErrInvalid)
	}
	return s.liveFirst(ctx, user, cluster), nil
}

func scriptLines(lines ...string) string { return strings.Join(lines, "\n") }

func outputValue(output, key string) string {
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		if value, ok := strings.CutPrefix(strings.TrimSpace(line), key+" "); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func parseNodes(output string) []ClusterNode {
	nodes := []ClusterNode{}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 6 || fields[0] == "@@NODE" && len(fields) < 7 {
			continue
		}
		if fields[0] != "@@NODE" {
			continue
		}
		fields = fields[1:]
		roles := fields[2]
		nodes = append(nodes, ClusterNode{Name: fields[0], Status: fields[1], Roles: roles, InternalIP: fields[5], ControlPlane: strings.Contains(roles, "control-plane") || strings.Contains(roles, "master")})
	}
	return nodes
}

const listNodes = `/usr/local/bin/k3s kubectl get nodes -o wide --no-headers 2>/dev/null | sed 's/^/@@NODE /'`

// NodeJoinInfo lists the server's addresses, its K3s version and the nodes.
func (s *Service) NodeJoinInfo(ctx context.Context, user hosts.User, clusterID string) (JoinInfo, error) {
	cluster, err := s.k3sServer(ctx, user, clusterID)
	if err != nil {
		return JoinInfo{}, err
	}
	result, err := s.Exec.Run(ctx, user, cluster.HostID, scriptLines(
		// Addresses with their interfaces: bridges of Docker, CNI and
		// libvirt (docker0, br-…, cni0, flannel…) are not reachable from
		// another host. Without ip, hostname -I has no names to go by.
		`if command -v ip >/dev/null 2>&1; then ip -o -4 addr show scope global 2>/dev/null | awk '{split($4,a,"/"); print "@@ADDR "$2" "a[1]}'; else for A in $(hostname -I 2>/dev/null); do echo "@@ADDR - $A"; done; fi`,
		`echo "@@VERSION $(/usr/local/bin/k3s --version 2>/dev/null | head -n1 | awk '{print $3}')"`,
		listNodes,
	), time.Minute)
	if err != nil {
		return JoinInfo{}, fmt.Errorf("无法读取集群节点：%w", err)
	}
	info := JoinInfo{ServerHostID: cluster.HostID, HA: cluster.HA, VIP: cluster.VIP, ServerHosts: serverHosts(cluster), Version: outputValue(result.Output, "@@VERSION"), Nodes: parseNodes(result.Output)}
	seen := map[string]bool{}
	add := func(value string) {
		value = strings.TrimSpace(value)
		if value != "" && !seen[value] && nodeAddress.MatchString(value) {
			seen[value] = true
			info.Addresses = append(info.Addresses, value)
		}
	}
	// An HA cluster's nodes join through its virtual IP.
	if cluster.HA && cluster.VIP != "" {
		add(cluster.VIP)
	}
	// The address the panel itself reaches the server by comes first.
	if host, err := s.Hosts.AuthorizeHost(user, cluster.HostID); err == nil {
		if address, err := netip.ParseAddr(host.Address); err == nil && address.Is4() && !address.IsLoopback() {
			add(host.Address)
		}
	}
	for _, line := range strings.Split(strings.ReplaceAll(result.Output, "\r", ""), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[0] != "@@ADDR" || bridgeInterface(fields[1]) {
			continue
		}
		// Pod and service networks of the cluster itself are not reachable
		// from another host either.
		if address, err := netip.ParseAddr(fields[2]); err == nil && address.Is4() && !address.IsLoopback() && !strings.HasPrefix(fields[2], "10.42.") && !strings.HasPrefix(fields[2], "10.43.") {
			add(fields[2])
		}
	}
	return info, nil
}

// bridgeInterface is a host-local bridge or tunnel interface (containers,
// CNI, VMs), whose address other machines cannot reach.
func bridgeInterface(name string) bool {
	for _, prefix := range []string{"docker", "br-", "cni", "flannel", "veth", "cali", "vxlan", "kube-", "virbr", "tun", "tailscale", "wg", "lxc", "podman"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

// StartNodeJoin installs a K3s agent on another host and joins it.
func (s *Service) StartNodeJoin(ctx context.Context, user hosts.User, clusterID string, params JoinParams) (Task, error) {
	cluster, err := s.k3sServer(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	params.Address = strings.TrimSpace(params.Address)
	if params.Role == "agent" {
		params.Role = ""
	}
	// Nodes of an HA cluster join through its virtual IP.
	if cluster.HA && params.Address == "" {
		params.Address = cluster.VIP
	}
	if params.HostID == "" || params.HostID == cluster.HostID || !nodeAddress.MatchString(params.Address) || (params.Role != "" && params.Role != "server") {
		return Task{}, ErrInvalid
	}
	if params.Role == "server" && !cluster.HA {
		return Task{}, fmt.Errorf("%w: enable high availability before adding control-plane servers", ErrInvalid)
	}
	for _, id := range cluster.ServerHosts {
		if id == params.HostID {
			return Task{}, fmt.Errorf("%w: the host is already a server of this cluster", ErrInvalid)
		}
	}
	host, err := s.Hosts.AuthorizeHost(user, params.HostID)
	if err != nil {
		return Task{}, ErrDenied
	}
	title := "加入节点 " + nonEmpty(host.Name, host.Address)
	if params.Role == "server" {
		title = "加入控制节点 " + nonEmpty(host.Name, host.Address)
	}
	return s.startTask(ctx, user, cluster, "node-join", title, params, false, "node:"+params.HostID)
}

// StartNodeRemove drains and deletes a worker node and, when its host is
// given, uninstalls the K3s agent there.
func (s *Service) StartNodeRemove(ctx context.Context, user hosts.User, clusterID string, params RemoveParams) (Task, error) {
	cluster, err := s.k3sServer(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	if !nodeName.MatchString(params.Node) || params.HostID == cluster.HostID {
		return Task{}, ErrInvalid
	}
	if params.HostID != "" {
		if _, err := s.Hosts.AuthorizeHost(user, params.HostID); err != nil {
			return Task{}, ErrDenied
		}
	}
	return s.startTask(ctx, user, cluster, "node-remove", "移出节点 "+params.Node, params, false, "node:"+params.Node)
}

// firewalldK3s lets K3s traffic through firewalld (on by default on
// RHEL/Rocky), which otherwise drops pods reaching the node (metrics-server
// to the kubelet on 10250) and flannel's VXLAN between nodes: K3s asks for
// the pod and service networks to be trusted.
const firewalldK3s = `if systemctl is-active -q firewalld 2>/dev/null; then firewall-cmd -q --permanent --zone=trusted --add-source=10.42.0.0/16 --add-source=10.43.0.0/16; firewall-cmd -q --permanent --add-port=6443/tcp --add-port=10250/tcp --add-port=8472/udp; firewall-cmd -q --reload; echo "firewalld: trusted the K3s pod and service networks"; fi`

type nodeJoin struct{ params JoinParams }

func (j *nodeJoin) steps() []string {
	return []string{"检查新主机与集群服务器的连通性", "读取集群加入令牌和版本", "在新主机安装 K3s 节点并加入集群", "等待节点就绪"}
}

func (j *nodeJoin) pointOfNoReturn() int { return 2 }

func (j *nodeJoin) rollback(context.Context, *taskContext) error { return nil }

func (j *nodeJoin) run(ctx context.Context, t *taskContext, step int) error {
	p := j.params
	exec := t.service.Exec
	switch step {
	case 0:
		replace := "0"
		if p.Replace {
			replace = "1"
		}
		result, err := exec.Run(ctx, t.user, p.HostID, scriptLines(
			`unset HISTFILE`,
			`[ "$(id -u)" = 0 ] || { echo "@@ERROR root"; exit 3; }`,
			`if systemctl is-active -q k3s 2>/dev/null && [ "`+replace+`" != 1 ]; then echo "@@ERROR server"; exit 3; fi`,
			`if systemctl is-active -q k3s-agent 2>/dev/null; then echo "@@ERROR agent"; exit 3; fi`,
			`command -v curl >/dev/null 2>&1 || { echo "@@ERROR curl"; exit 3; }`,
			// The panel's own time: a node whose clock is far off cannot pull
			// images (every certificate looks invalid) and is refused.
			`S=$(( $(date -u +%s) - `+strconv.FormatInt(time.Now().Unix(), 10)+` )); [ "$S" -lt 0 ] && S=$((-S)); [ "$S" -gt 600 ] && { echo "@@CLOCK $S $(date)"; echo "@@ERROR clock"; exit 3; }`,
			`echo "@@PING $(curl -sk -m 10 https://`+p.Address+`:6443/ping 2>&1 | head -c 200)"`,
			`echo "@@NAME $(hostname | tr 'A-Z' 'a-z')"`,
			cgroupProbe,
		), 2*time.Minute)
		if err != nil {
			return fmt.Errorf("无法在新主机上执行：%w", err)
		}
		switch outputValue(result.Output, "@@ERROR") {
		case "root":
			return fmt.Errorf("新主机需要 root 权限（Agent 需安装 root 代理）")
		case "server":
			return fmt.Errorf("新主机上已经运行着独立的 K3s 集群；勾选「先卸载原有 K3s」后重试（原集群的工作负载和数据会被删除）")
		case "agent":
			return fmt.Errorf("新主机已经是某个 K3s 集群的节点；先把它从原集群移出")
		case "curl":
			return fmt.Errorf("新主机缺少 curl，请先安装")
		case "clock":
			seconds, hostTime, _ := strings.Cut(outputValue(result.Output, "@@CLOCK"), " ")
			return fmt.Errorf("新主机的系统时间与面板相差 %s 秒（主机时间：%s），镜像会因证书校验失败拉不下来。请先在新主机上开启时间同步：timedatectl set-ntp true && systemctl enable --now chronyd && chronyc makestep", seconds, hostTime)
		}
		if ping := outputValue(result.Output, "@@PING"); ping != "pong" {
			return fmt.Errorf("新主机连不上 https://%s:6443（结果：%q）。请在服务器的防火墙/云安全组放行 6443/tcp（以及节点间的 8472/udp、10250/tcp），或换一个新主机能访问到的地址", p.Address, ping)
		}
		name := outputValue(result.Output, "@@NAME")
		if !nodeName.MatchString(name) {
			return fmt.Errorf("新主机的主机名 %q 不能作为节点名", name)
		}
		t.task.Data["node"] = name
		if cgroupV1(result.Output) {
			t.task.Data["cgroupV1"] = "1"
		}
		t.logf("新主机 %s 能访问集群服务器 %s:6443", name, p.Address)
	case 1:
		result, err := exec.Run(ctx, t.user, t.cluster.HostID, scriptLines(
			`unset HISTFILE`,
			`T=$(cat /var/lib/rancher/k3s/server/node-token 2>/dev/null)`,
			`[ -n "$T" ] || { echo "@@ERROR token"; exit 3; }`,
			`echo "@@TOKEN $T"`,
			`echo "@@VERSION $(/usr/local/bin/k3s --version | head -n1 | awk '{print $3}')"`,
			listNodes,
		), time.Minute)
		if err != nil {
			return fmt.Errorf("无法在集群服务器上执行：%w", err)
		}
		token := outputValue(result.Output, "@@TOKEN")
		if token == "" {
			return fmt.Errorf("集群服务器上没有找到加入令牌（/var/lib/rancher/k3s/server/node-token）")
		}
		for _, node := range parseNodes(result.Output) {
			if node.Name == t.task.Data["node"] {
				return fmt.Errorf("集群里已有同名节点 %s；主机名需要唯一", node.Name)
			}
		}
		sealed, err := t.service.seal(token)
		if err != nil {
			return err
		}
		t.task.Data["token"] = sealed
		if version := outputValue(result.Output, "@@VERSION"); k3sVersion.MatchString(version) {
			t.task.Data["version"] = version
		}
		if t.task.Data["cgroupV1"] == "1" && needsCgroupV2(t.task.Data["version"]) {
			return cgroupV1Error("新主机", t.task.Data["version"])
		}
		t.logf("已读取加入令牌，服务器版本 %s", nonEmpty(t.task.Data["version"], "未知"))
	case 2:
		token, err := t.service.open(t.task.Data["token"])
		if err != nil {
			return err
		}
		if strings.ContainsAny(token, "'\n") {
			return fmt.Errorf("unexpected join token")
		}
		version := ""
		if v := t.task.Data["version"]; v != "" {
			version = "INSTALL_K3S_VERSION='" + v + "' "
		}
		uninstall := `true`
		if p.Replace {
			uninstall = `[ -x /usr/local/bin/k3s-uninstall.sh ] && { echo "removing the old single-node K3s"; /usr/local/bin/k3s-uninstall.sh >/dev/null 2>&1; }`
		}
		t.logf("正在新主机上安装 K3s 节点（国内镜像，需要几分钟）")
		script := scriptLines(
			`unset HISTFILE`,
			`W=$(mktemp -d); trap 'rm -rf "$W"' EXIT`,
			uninstall,
			`mkdir -p /etc/rancher/k3s`,
			`[ -f /etc/rancher/k3s/registries.yaml ] || cat > /etc/rancher/k3s/registries.yaml <<'SPEOF'`,
			`mirrors:`,
			`  docker.io:`,
			`    endpoint: ["https://docker.m.daocloud.io", "https://dockerproxy.net"]`,
			`  ghcr.io:`,
			`    endpoint: ["https://ghcr.m.daocloud.io"]`,
			`  registry.k8s.io:`,
			`    endpoint: ["https://k8s.m.daocloud.io"]`,
			`  quay.io:`,
			`    endpoint: ["https://quay.m.daocloud.io"]`,
			`SPEOF`,
			firewalldK3s,
			`curl -sfL -m 120 -o "$W/i.sh" https://rancher-mirror.rancher.cn/k3s/k3s-install.sh || curl -sfL -m 120 -o "$W/i.sh" https://get.k3s.io || { echo "@@ERROR download"; exit 4; }`,
			`export INSTALL_K3S_SKIP_SELINUX_RPM=true INSTALL_K3S_SELINUX_WARN=true`,
			k3sSources,
			version+`K3S_URL='https://`+p.Address+`:6443' K3S_TOKEN='`+token+`' sh "$W/i.sh" agent > "$W/log" 2>&1 || { tail -n 25 "$W/log"; echo "@@ERROR install"; exit 4; }`,
			`tail -n 4 "$W/log"`,
			`echo "@@STATE $(systemctl is-active k3s-agent 2>/dev/null)"`,
		)
		// In an HA cluster the node finds its address on the nodes'
		// network itself (lab machines all have the same NAT address).
		switch {
		case p.Role == "server":
			t.logf("作为控制节点加入（内置 etcd），经虚拟 IP %s", p.Address)
			script = scriptLines(uninstall, HAJoinServerScript(t.cluster.VIP, p.Address, token, t.task.Data["version"]))
		case t.cluster.HA:
			script = scriptLines(uninstall, HAAgentScript(p.Address, token, t.task.Data["version"]))
		}
		result, err := exec.Run(ctx, t.user, p.HostID, script, 20*time.Minute)
		if err != nil {
			return fmt.Errorf("安装失败：%w", err)
		}
		switch outputValue(result.Output, "@@ERROR") {
		case "download":
			return fmt.Errorf("新主机无法下载 K3s 安装脚本（rancher-mirror.rancher.cn / get.k3s.io）")
		case "install":
			return fmt.Errorf("K3s 安装脚本失败：\n%s", tailLines(result.Output, 25))
		}
		t.logf("K3s 节点服务：%s", nonEmpty(outputValue(result.Output, "@@STATE"), "unknown"))
		delete(t.task.Data, "token")
	case 3:
		name := t.task.Data["node"]
		deadline := time.Now().Add(6 * time.Minute)
		for {
			result, err := exec.Run(ctx, t.user, t.cluster.HostID, listNodes, time.Minute)
			if err == nil {
				for _, node := range parseNodes(result.Output) {
					if node.Name == name && node.Status == "Ready" {
						t.logf("节点 %s 已就绪（%s）", name, node.InternalIP)
						if j.params.Role == "server" {
							return t.service.addServerHost(ctx, t, j.params.HostID)
						}
						return nil
					}
				}
			}
			if time.Now().After(deadline) || t.cancelled() {
				break
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * time.Second):
			}
		}
		logs, _ := exec.Run(ctx, t.user, j.params.HostID, `journalctl -u k3s-agent -n 15 --no-pager 2>/dev/null | cut -c1-240`, time.Minute)
		return fmt.Errorf("节点 %s 6 分钟内没有就绪。常见原因：节点之间的 8472/udp（flannel）或 10250/tcp 不通、镜像拉取慢。节点日志：\n%s", name, logs.Output)
	}
	return nil
}

type nodeRemove struct{ params RemoveParams }

func (r *nodeRemove) steps() []string {
	steps := []string{"检查节点", "迁走节点上的 Pod 并删除节点"}
	if r.params.HostID != "" {
		steps = append(steps, "卸载该主机上的 K3s 节点")
	}
	return steps
}

func (r *nodeRemove) pointOfNoReturn() int { return 1 }

func (r *nodeRemove) rollback(context.Context, *taskContext) error { return nil }

func (r *nodeRemove) run(ctx context.Context, t *taskContext, step int) error {
	exec := t.service.Exec
	node := r.params.Node
	server := r.params.HostID != "" && containsString(t.cluster.ServerHosts, r.params.HostID)
	switch step {
	case 0:
		result, err := exec.Run(ctx, t.user, t.cluster.HostID, listNodes, time.Minute)
		if err != nil {
			return fmt.Errorf("无法读取集群节点：%w", err)
		}
		nodes := parseNodes(result.Output)
		for _, item := range nodes {
			if item.Name != node {
				continue
			}
			if item.ControlPlane {
				if !server {
					return fmt.Errorf("%s 是集群的控制节点，不能移出（高可用集群里后加入的控制节点可以连同主机一起移出）", node)
				}
				// The host must be this node, and the servers left keep a
				// majority among themselves.
				name, err := exec.Run(ctx, t.user, r.params.HostID, `echo "@@NAME $(hostname | tr 'A-Z' 'a-z')"`, time.Minute)
				if err != nil {
					return fmt.Errorf("连不上该控制节点的主机：%w", err)
				}
				if outputValue(name.Output, "@@NAME") != node {
					return fmt.Errorf("所选主机不是节点 %s", node)
				}
				ready := 0
				for _, other := range nodes {
					if other.ControlPlane && other.Name != node && other.Status == "Ready" {
						ready++
					}
				}
				if ready == 0 {
					return fmt.Errorf("移出后没有就绪的控制节点了")
				}
				t.logf("%s 是控制节点：移出后还剩 %d 台就绪的控制节点", node, ready)
			}
			return nil
		}
		if r.params.HostID == "" {
			return fmt.Errorf("集群里没有节点 %s", node)
		}
		t.logf("集群里已没有节点 %s，只卸载主机上的 K3s", node)
	case 1:
		lines := []string{
			`K=/usr/local/bin/k3s`,
			`$K kubectl get node '` + node + `' >/dev/null 2>&1 || { echo "@@GONE"; exit 0; }`,
			`$K kubectl drain '` + node + `' --ignore-daemonsets --delete-emptydir-data --force --timeout=180s 2>&1 | tail -n 8`,
		}
		if server {
			// A server stops before its node is deleted, which also takes
			// its member out of etcd; running, it would register again.
			result, err := exec.Run(ctx, t.user, t.cluster.HostID, scriptLines(lines...), 5*time.Minute)
			if err != nil {
				return fmt.Errorf("迁走 Pod 失败：%w", err)
			}
			t.logf("%s", tailLines(result.Output, 8))
			if _, err := exec.Run(ctx, t.user, r.params.HostID, `systemctl stop k3s; /usr/local/bin/k3s-killall.sh >/dev/null 2>&1; true`, 3*time.Minute); err != nil {
				return fmt.Errorf("停止该控制节点失败：%w", err)
			}
			lines = lines[:2]
		}
		lines = append(lines, `$K kubectl delete node '`+node+`' 2>&1 | tail -n 2`)
		result, err := exec.Run(ctx, t.user, t.cluster.HostID, scriptLines(lines...), 5*time.Minute)
		if err != nil {
			return fmt.Errorf("删除节点失败：%w", err)
		}
		t.logf("%s", tailLines(result.Output, 10))
	case 2:
		result, err := exec.Run(ctx, t.user, r.params.HostID, scriptLines(
			`if [ -x /usr/local/bin/k3s-agent-uninstall.sh ]; then /usr/local/bin/k3s-agent-uninstall.sh >/dev/null 2>&1 && echo "@@DONE"; elif [ -x /usr/local/bin/k3s-uninstall.sh ] && [ "`+strconv.FormatBool(server)+`" = true ]; then /usr/local/bin/k3s-uninstall.sh >/dev/null 2>&1 && echo "@@DONE"; else echo "@@NONE"; fi`,
		), 5*time.Minute)
		if err != nil {
			return fmt.Errorf("卸载失败：%w", err)
		}
		if strings.Contains(result.Output, "@@NONE") {
			t.logf("该主机上没有 K3s 节点程序")
		} else {
			t.logf("已卸载该主机上的 K3s 节点")
		}
		if server {
			return t.service.removeServerHost(ctx, t, r.params.HostID)
		}
	}
	return nil
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}

func tailLines(text string, count int) string {
	lines := strings.Split(strings.TrimRight(strings.ReplaceAll(text, "\r", ""), "\n"), "\n")
	if len(lines) > count {
		lines = lines[len(lines)-count:]
	}
	return strings.Join(lines, "\n")
}

// k3sSources picks where K3s comes from: the China mirrors when they
// answer (they are much faster there), the project's own sources (GitHub,
// docker.io…) when they do not, as abroad or behind some proxies. It sets
// INSTALL_K3S_MIRROR and REG, the server's system image registry flag.
const k3sSources = `if [ "$(curl -s -o /dev/null -m 10 -w '%{http_code}' https://rancher-mirror.rancher.cn/k3s/channels/stable 2>/dev/null)" = 200 ]; then export INSTALL_K3S_MIRROR=cn; else unset INSTALL_K3S_MIRROR; echo "the China mirror does not answer: using GitHub"; fi
REG=""; [ "$(curl -s -o /dev/null -m 10 -w '%{http_code}' https://registry.cn-hangzhou.aliyuncs.com/v2/ 2>/dev/null)" != 000 ] && REG="--system-default-registry=registry.cn-hangzhou.aliyuncs.com"`
