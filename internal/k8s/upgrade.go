package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// K3s version upgrade for clusters the panel reaches through a host's
// Agent: the server first, then the worker nodes the administrator mapped
// to panel hosts. The binary is replaced in place (the K3s "manual
// upgrade"), so the service's own flags and config stay as they are; the
// download is checked against the release's sha256 list, the datastore is
// backed up first, and a server that does not come back is rolled back to
// the previous binary.

// UpgradeAgent maps a worker node to the panel host it runs on.
type UpgradeAgent struct {
	Node   string `json:"node"`
	HostID string `json:"hostId"`
}

// UpgradeParams are an upgrade task's inputs.
type UpgradeParams struct {
	Version string         `json:"version"`
	Agents  []UpgradeAgent `json:"agents,omitempty"`
}

// UpgradeNode is one node with its kubelet version.
type UpgradeNode struct {
	ClusterNode
	Version string `json:"version"`
}

// UpgradeChannel is a release line and its newest version.
type UpgradeChannel struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// Allowed is false (with Reason) for a downgrade or a jump of more than
	// one minor version, which Kubernetes does not support.
	Allowed bool   `json:"allowed"`
	Reason  string `json:"reason,omitempty"`
}

// UpgradeInfo is what the upgrade dialog needs.
type UpgradeInfo struct {
	Current      string           `json:"current"`
	ServerHostID string           `json:"serverHostId"`
	ServerNode   string           `json:"serverNode"`  // the first server's node
	ServerHosts  []string         `json:"serverHosts"` // hosts of the servers (HA)
	Datastore    string           `json:"datastore"`   // sqlite | etcd | external
	Nodes        []UpgradeNode    `json:"nodes"`
	Channels     []UpgradeChannel `json:"channels"`
}

func init() {
	runners["cluster-upgrade"] = func(raw json.RawMessage) (taskRunner, error) {
		var params UpgradeParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return &clusterUpgrade{params: params}, nil
	}
}

// k3sMinor returns the minor version of v1.31.4+k3s1 (31), or -1.
func k3sMinor(version string) int {
	parts := strings.SplitN(strings.TrimPrefix(version, "v"), ".", 3)
	if len(parts) < 2 {
		return -1
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return -1
	}
	return minor
}

// compareK3s orders two K3s versions (-1, 0, 1); the +k3sN build counts.
func compareK3s(a, b string) int {
	parse := func(version string) []int {
		version = strings.TrimPrefix(version, "v")
		main, build, _ := strings.Cut(version, "+k3s")
		out := []int{}
		for _, part := range strings.Split(main, ".") {
			n, _ := strconv.Atoi(part)
			out = append(out, n)
		}
		n, _ := strconv.Atoi(build)
		return append(out, n)
	}
	x, y := parse(a), parse(b)
	for i := 0; i < len(x) && i < len(y); i++ {
		if x[i] != y[i] {
			if x[i] < y[i] {
				return -1
			}
			return 1
		}
	}
	return 0
}

// upgradeCheck says why a target version may not be installed over current.
func upgradeCheck(current, target string) string {
	switch {
	case !k3sVersion.MatchString(target):
		return "版本号格式应为 v1.31.4+k3s1"
	case compareK3s(target, current) == 0:
		return "已经是这个版本"
	case compareK3s(target, current) < 0:
		return "不支持降级"
	case k3sMinor(target)-k3sMinor(current) > 1:
		return fmt.Sprintf("一次只能升级一个小版本（先升级到 v1.%d）", k3sMinor(current)+1)
	}
	return ""
}

// Kubernetes 1.35 kubelets refuse to start on a cgroup v1 host (failCgroupV1
// defaults to true), which RHEL/Rocky 8 and CentOS 7 still use: the new K3s
// would never come up, so this is checked before anything is replaced.
const cgroupProbe = `echo "@@CGROUP $(stat -fc %T /sys/fs/cgroup 2>/dev/null)"`

func cgroupV1(output string) bool {
	value := outputValue(output, "@@CGROUP")
	return value != "" && value != "cgroup2fs"
}

func needsCgroupV2(version string) bool { return k3sMinor(version) >= 35 }

func cgroupV1Error(host, version string) error {
	return fmt.Errorf("%s 使用 cgroup v1，Kubernetes 1.35 起不再在 cgroup v1 上运行，%s 装上后无法启动。请先把主机切换到 cgroup v2：在内核启动参数加 systemd.unified_cgroup_hierarchy=1 后重启（RHEL/Rocky 8：grubby --update-kernel=ALL --args=systemd.unified_cgroup_hierarchy=1），或者继续使用 1.34", host, version)
}

// normalizeK3s turns the mirror's v1.31.4-k3s1 into v1.31.4+k3s1.
func normalizeK3s(version string) string {
	version = strings.TrimSpace(version)
	if index := strings.LastIndex(version, "-k3s"); index > 0 {
		version = version[:index] + "+" + version[index+1:]
	}
	return version
}

func parseUpgradeNodes(output string) []UpgradeNode {
	nodes := []UpgradeNode{}
	base := parseNodes(output)
	index := 0
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 7 || fields[0] != "@@NODE" || index >= len(base) {
			continue
		}
		nodes = append(nodes, UpgradeNode{ClusterNode: base[index], Version: fields[5]})
		index++
	}
	return nodes
}

// UpgradeInfo reads the cluster's versions and the release lines it can
// move to, resolved on the server host (which has to reach the mirror).
func (s *Service) UpgradeInfo(ctx context.Context, user hosts.User, clusterID string) (UpgradeInfo, error) {
	cluster, err := s.k3sServer(ctx, user, clusterID)
	if err != nil {
		return UpgradeInfo{}, err
	}
	result, err := s.Exec.Run(ctx, user, cluster.HostID, scriptLines(
		`V=$(/usr/local/bin/k3s --version 2>/dev/null | head -n1 | awk '{print $3}')`,
		`echo "@@VERSION $V"`,
		`echo "@@SELF $(hostname | tr 'A-Z' 'a-z')"`,
		cgroupProbe,
		`D=/var/lib/rancher/k3s/server/db`,
		`if [ -d "$D/etcd" ]; then echo "@@DATASTORE etcd"; elif [ -f "$D/state.db" ]; then echo "@@DATASTORE sqlite"; else echo "@@DATASTORE external"; fi`,
		listNodes,
		`M=$(echo "$V" | cut -d. -f2)`,
		// The four channel lookups run side by side: one after another, a
		// slow mirror kept the dialog waiting up to a minute.
		`W=$(mktemp -d); for C in stable latest "v1.$M" "v1.$((M+1))"; do (R=$(curl -sf -m 8 "https://rancher-mirror.rancher.cn/k3s/channels/$C" 2>/dev/null | head -c 40); [ -n "$R" ] || R=$(curl -s -m 8 -o /dev/null -w "%{redirect_url}" "https://update.k3s.io/v1-release/channels/$C" 2>/dev/null | sed "s|.*/||"); echo "@@CHANNEL $C $R" > "$W/$C") & done; wait; cat "$W"/* 2>/dev/null; rm -rf "$W"`,
	), 2*time.Minute)
	if err != nil {
		return UpgradeInfo{}, fmt.Errorf("无法读取集群版本：%w", err)
	}
	info := UpgradeInfo{Current: outputValue(result.Output, "@@VERSION"), ServerHostID: cluster.HostID, ServerNode: outputValue(result.Output, "@@SELF"), ServerHosts: serverHosts(cluster), Datastore: outputValue(result.Output, "@@DATASTORE"), Nodes: parseUpgradeNodes(result.Output), Channels: []UpgradeChannel{}}
	seen := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(result.Output, "\r", ""), "\n") {
		fields := strings.Fields(line)
		if len(fields) != 3 || fields[0] != "@@CHANNEL" {
			continue
		}
		version := normalizeK3s(fields[2])
		if !k3sVersion.MatchString(version) || seen[fields[1]] {
			continue
		}
		seen[fields[1]] = true
		reason := upgradeCheck(info.Current, version)
		if reason == "" && needsCgroupV2(version) && cgroupV1(result.Output) {
			reason = "控制节点使用 cgroup v1，1.35 起不再支持（需先切换到 cgroup v2）"
		}
		info.Channels = append(info.Channels, UpgradeChannel{Name: fields[1], Version: version, Allowed: reason == "", Reason: reason})
	}
	return info, nil
}

// StartUpgrade checks the plan and starts the upgrade task.
func (s *Service) StartUpgrade(ctx context.Context, user hosts.User, clusterID string, params UpgradeParams) (Task, error) {
	cluster, err := s.k3sServer(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	params.Version = normalizeK3s(params.Version)
	if !k3sVersion.MatchString(params.Version) {
		return Task{}, fmt.Errorf("%w: invalid K3s version", ErrInvalid)
	}
	seen := map[string]bool{}
	for _, agent := range params.Agents {
		if !nodeName.MatchString(agent.Node) || agent.HostID == "" || agent.HostID == cluster.HostID || seen[agent.Node] || seen["host:"+agent.HostID] {
			return Task{}, fmt.Errorf("%w: each worker node needs its own host", ErrInvalid)
		}
		seen[agent.Node], seen["host:"+agent.HostID] = true, true
		if _, err := s.Hosts.AuthorizeHost(user, agent.HostID); err != nil {
			return Task{}, ErrDenied
		}
	}
	// Servers first, one at a time; the workers after them.
	sort.SliceStable(params.Agents, func(a, b int) bool {
		return containsString(cluster.ServerHosts, params.Agents[a].HostID) && !containsString(cluster.ServerHosts, params.Agents[b].HostID)
	})
	return s.startTask(ctx, user, cluster, "cluster-upgrade", "升级 K3s 到 "+params.Version, params, false, "cluster-upgrade")
}

type clusterUpgrade struct{ params UpgradeParams }

func (u *clusterUpgrade) steps() []string {
	steps := []string{"检查版本和节点", "备份集群数据并升级控制节点", "等待控制节点就绪"}
	for _, agent := range u.params.Agents {
		steps = append(steps, "升级节点 "+agent.Node)
	}
	return append(steps, "确认各节点版本")
}

func (u *clusterUpgrade) pointOfNoReturn() int { return 1 }

func (u *clusterUpgrade) rollback(context.Context, *taskContext) error { return nil }

// upgradeScript downloads the release binary for this machine, checks it
// and swaps it in for service (k3s or k3s-agent). The server backs up its
// datastore first: an etcd snapshot, or a copy of the SQLite files taken
// while the service is stopped for the swap.
func upgradeScript(service, version string) string {
	backup := `true`
	if service == "k3s" {
		backup = scriptLines(
			`D=/var/lib/rancher/k3s/server/db`,
			`if [ -d "$D/etcd" ]; then`,
			`  /usr/local/bin/k3s etcd-snapshot save --name sp-pre-upgrade >/dev/null 2>&1 || { echo "@@ERROR snapshot"; exit 4; }`,
			`  echo "@@BACKUP etcd snapshot sp-pre-upgrade (k3s etcd-snapshot ls)"`,
			`elif [ -f "$D/state.db" ]; then`,
			`  NEED=$(du -sk "$D" | cut -f1); FREE=$(df -Pk "$D" | awk 'NR==2{print $4}')`,
			`  [ "$FREE" -gt $((NEED * 2 + 204800)) ] || { echo "@@ERROR disk"; exit 4; }`,
			`  systemctl stop k3s`,
			`  B="$D.sp-backup-$(date +%Y%m%d%H%M%S)"`,
			`  cp -a "$D" "$B" || { systemctl start k3s; echo "@@ERROR backup"; exit 4; }`,
			`  ls -d "$D".sp-backup-* 2>/dev/null | sort | head -n -2 | xargs -r rm -rf`,
			`  echo "@@BACKUP $B"`,
			`fi`,
		)
	}
	return scriptLines(
		`unset HISTFILE`,
		`V='`+version+`'; M=$(echo "$V" | sed 's/+/-/'); SVC=`+service,
		`case $(uname -m) in x86_64|amd64) A=amd64; S=;; aarch64|arm64) A=arm64; S=-arm64;; armv7l|armhf) A=arm; S=-armhf;; *) echo "@@ERROR arch"; exit 3;; esac`,
		`systemctl cat "$SVC" >/dev/null 2>&1 || { echo "@@ERROR service"; exit 3; }`,
		`[ "$(/usr/local/bin/k3s --version 2>/dev/null | head -n1 | awk '{print $3}')" = "$V" ] && { echo "@@SAME"; exit 0; }`,
		`W=$(mktemp -d); trap 'rm -rf "$W"' EXIT`,
		`get() { curl -sfL -m 900 -o "$W/$2" "https://rancher-mirror.rancher.cn/k3s/$M/$1" || curl -sfL -m 900 -o "$W/$2" "https://github.com/k3s-io/k3s/releases/download/$V/$1"; }`,
		`get "sha256sum-$A.txt" sums && get "k3s$S" k3s || { echo "@@ERROR download"; exit 4; }`,
		`WANT=$(awk -v f="k3s$S" '$2==f{print $1}' "$W/sums"); GOT=$(sha256sum "$W/k3s" | awk '{print $1}')`,
		`[ -n "$WANT" ] && [ "$WANT" = "$GOT" ] || { echo "@@ERROR checksum"; exit 4; }`,
		`chmod 755 "$W/k3s"; "$W/k3s" --version >/dev/null 2>&1 || { echo "@@ERROR binary"; exit 4; }`,
		backup,
		firewalldK3s,
		`cp -p /usr/local/bin/k3s /usr/local/bin/k3s.sp-previous`,
		`cp "$W/k3s" /usr/local/bin/k3s.sp-new && mv -f /usr/local/bin/k3s.sp-new /usr/local/bin/k3s`,
		`systemctl restart "$SVC"; sleep 5`,
		`echo "@@STATE $(systemctl is-active "$SVC")"`,
	)
}

// restoreScript puts the previous binary back after a failed start.
func restoreScript(service string) string {
	return scriptLines(
		`[ -f /usr/local/bin/k3s.sp-previous ] || { echo "@@ERROR none"; exit 4; }`,
		`cp -p /usr/local/bin/k3s.sp-previous /usr/local/bin/k3s.sp-new && mv -f /usr/local/bin/k3s.sp-new /usr/local/bin/k3s`,
		`systemctl restart `+service+`; sleep 5`,
		`echo "@@STATE $(systemctl is-active `+service+`)"`,
	)
}

// failedStartLogs reads why the new version did not come up — taken before
// the old binary is restored, whose own start would push it out of view:
// the errors since the swap, or the last lines when there are none.
func failedStartLogs(service string) string {
	return `L=$(journalctl -u ` + service + ` --since "-8 min" --no-pager -o cat 2>/dev/null | grep -E 'level=(error|fatal)|^E[0-9]{4} ' | grep -v 'context canceled' | tail -n 8); [ -n "$L" ] || L=$(journalctl -u ` + service + ` -n 8 --no-pager -o cat 2>/dev/null); printf '%s\n' "$L" | cut -c1-300`
}

func upgradeError(output string) error {
	switch outputValue(output, "@@ERROR") {
	case "":
		return nil
	case "arch":
		return fmt.Errorf("不支持这台主机的 CPU 架构")
	case "service":
		return fmt.Errorf("这台主机上没有 K3s 服务")
	case "download":
		return fmt.Errorf("无法下载 K3s（rancher-mirror.rancher.cn 和 github.com 都不可用）")
	case "checksum":
		return fmt.Errorf("下载的 K3s 校验和不匹配，已放弃（可能是网络问题，重试即可）")
	case "binary":
		return fmt.Errorf("下载的 K3s 无法在这台主机上运行")
	case "snapshot":
		return fmt.Errorf("etcd 快照失败，未做任何修改")
	case "disk":
		return fmt.Errorf("磁盘空间不足以备份集群数据，未做任何修改")
	case "backup":
		return fmt.Errorf("备份集群数据失败，已恢复原服务，未做任何修改")
	}
	return fmt.Errorf("升级脚本失败：%s", tailLines(output, 10))
}

// upgradeWaits are how often and how long an upgraded node is waited for
// (shorter in tests).
var upgradeWaits = struct{ poll, server, agent time.Duration }{10 * time.Second, 6 * time.Minute, 5 * time.Minute}

// waitNode waits until the node is Ready on the target version.
func (u *clusterUpgrade) waitNode(ctx context.Context, t *taskContext, node string, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	last := ""
	for {
		result, err := t.service.Exec.Run(ctx, t.user, t.cluster.HostID, listNodes, time.Minute)
		if err == nil {
			for _, item := range parseUpgradeNodes(result.Output) {
				if item.Name == node {
					last = item.Status + " " + item.Version
					if item.Status == "Ready" && item.Version == u.params.Version {
						return nil
					}
				}
			}
		}
		if time.Now().After(deadline) {
			return fmt.Errorf("节点 %s %s 内没有以 %s 就绪（最后状态：%s）", node, limit, u.params.Version, nonEmpty(last, "读取不到"))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(upgradeWaits.poll):
		}
	}
}

func (u *clusterUpgrade) run(ctx context.Context, t *taskContext, step int) error {
	exec := t.service.Exec
	agents := u.params.Agents
	switch {
	case step == 0:
		result, err := exec.Run(ctx, t.user, t.cluster.HostID, scriptLines(
			`echo "@@VERSION $(/usr/local/bin/k3s --version 2>/dev/null | head -n1 | awk '{print $3}')"`,
			`echo "@@SELF $(hostname | tr 'A-Z' 'a-z')"`,
			listNodes,
			cgroupProbe,
		), time.Minute)
		if err != nil {
			return fmt.Errorf("无法读取集群：%w", err)
		}
		current := outputValue(result.Output, "@@VERSION")
		if reason := upgradeCheck(current, u.params.Version); reason != "" {
			return fmt.Errorf("不能从 %s 升级到 %s：%s", current, u.params.Version, reason)
		}
		if needsCgroupV2(u.params.Version) && cgroupV1(result.Output) {
			return cgroupV1Error("控制节点", u.params.Version)
		}
		nodes := parseUpgradeNodes(result.Output)
		servers := 0
		known := map[string]UpgradeNode{}
		for _, node := range nodes {
			known[node.Name] = node
			if node.ControlPlane {
				servers++
				if !t.cluster.HA || node.Name == outputValue(result.Output, "@@SELF") {
					t.task.Data["server"] = node.Name
				}
			}
			if node.Status != "Ready" {
				return fmt.Errorf("节点 %s 当前不是就绪状态（%s），先处理好再升级", node.Name, node.Status)
			}
		}
		if servers != 1 && !t.cluster.HA {
			return fmt.Errorf("集群有 %d 个控制节点；面板只升级单控制节点或面板启用了高可用的 K3s 集群", servers)
		}
		if t.task.Data["server"] == "" {
			return fmt.Errorf("没有找到第一台控制节点")
		}
		upgraded := 1
		for _, agent := range agents {
			node, ok := known[agent.Node]
			if !ok || node.ControlPlane && !containsString(t.cluster.ServerHosts, agent.HostID) {
				return fmt.Errorf("集群里没有工作节点 %s", agent.Node)
			}
			if node.ControlPlane {
				upgraded++
			}
		}
		// Servers of one cluster run one version (a worker may lag).
		if upgraded != servers {
			return fmt.Errorf("集群有 %d 台控制节点，要一起升级；请为每台控制节点选择它的主机", servers)
		}
		if needsCgroupV2(u.params.Version) {
			for _, agent := range agents {
				probe, err := exec.Run(ctx, t.user, agent.HostID, cgroupProbe, time.Minute)
				if err != nil {
					return fmt.Errorf("无法检查节点 %s：%w", agent.Node, err)
				}
				if cgroupV1(probe.Output) {
					return cgroupV1Error("节点 "+agent.Node, u.params.Version)
				}
			}
		}
		skipped := []string{}
		for _, node := range nodes {
			mapped := node.ControlPlane
			for _, agent := range agents {
				mapped = mapped || agent.Node == node.Name
			}
			if !mapped {
				skipped = append(skipped, node.Name)
			}
		}
		t.logf("当前版本 %s → %s，%d 个节点", current, u.params.Version, len(nodes))
		if len(skipped) > 0 {
			t.logf("这些工作节点没有对应的面板主机，不会升级（K3s 允许工作节点暂时落后控制节点）：%s", strings.Join(skipped, "、"))
		}
	case step == 1:
		t.logf("在控制节点下载 K3s %s 并校验，然后备份集群数据、替换并重启（期间集群接口会中断约 1 分钟，运行中的容器不受影响）", u.params.Version)
		result, err := exec.Run(ctx, t.user, t.cluster.HostID, upgradeScript("k3s", u.params.Version), 20*time.Minute)
		if err != nil {
			return fmt.Errorf("升级控制节点失败：%w", err)
		}
		if err := upgradeError(result.Output); err != nil {
			return err
		}
		if strings.Contains(result.Output, "@@SAME") {
			t.logf("控制节点已经是 %s", u.params.Version)
			return nil
		}
		if backup := outputValue(result.Output, "@@BACKUP"); backup != "" {
			t.logf("集群数据已备份：%s", backup)
		}
		t.logf("K3s 服务：%s", nonEmpty(outputValue(result.Output, "@@STATE"), "已重启（状态在下一步确认）"))
	case step == 2:
		server := t.task.Data["server"]
		if err := u.waitNode(ctx, t, server, upgradeWaits.server); err != nil {
			t.logf("%v；正在恢复旧版本", err)
			logs, _ := exec.Run(ctx, t.user, t.cluster.HostID, failedStartLogs("k3s"), time.Minute)
			result, rerr := exec.Run(ctx, t.user, t.cluster.HostID, restoreScript("k3s"), 5*time.Minute)
			if rerr != nil || outputValue(result.Output, "@@ERROR") != "" {
				return fmt.Errorf("%v；恢复旧版本也失败了，请登录服务器查看 journalctl -u k3s（旧程序在 /usr/local/bin/k3s.sp-previous）", err)
			}
			return fmt.Errorf("%v；已恢复到旧版本（服务 %s）。新版本的启动日志：\n%s", err, outputValue(result.Output, "@@STATE"), logs.Output)
		}
		t.logf("控制节点 %s 已以 %s 就绪", server, u.params.Version)
	case step >= 3 && step < 3+len(agents):
		agent := agents[step-3]
		service := "k3s-agent"
		if containsString(t.cluster.ServerHosts, agent.HostID) {
			service = "k3s"
		}
		t.logf("升级节点 %s", agent.Node)
		result, err := exec.Run(ctx, t.user, agent.HostID, upgradeScript(service, u.params.Version), 20*time.Minute)
		if err != nil {
			return fmt.Errorf("升级节点 %s 失败：%w", agent.Node, err)
		}
		if err := upgradeError(result.Output); err != nil {
			return fmt.Errorf("节点 %s：%w", agent.Node, err)
		}
		if err := u.waitNode(ctx, t, agent.Node, upgradeWaits.agent); err != nil {
			logs, _ := exec.Run(ctx, t.user, agent.HostID, failedStartLogs(service), time.Minute)
			result, _ := exec.Run(ctx, t.user, agent.HostID, restoreScript(service), 5*time.Minute)
			return fmt.Errorf("%v；已在该节点恢复旧版本（服务 %s），其他节点不受影响。新版本的启动日志：\n%s", err, nonEmpty(outputValue(result.Output, "@@STATE"), "unknown"), logs.Output)
		}
		t.logf("节点 %s 已以 %s 就绪", agent.Node, u.params.Version)
	default:
		result, err := exec.Run(ctx, t.user, t.cluster.HostID, listNodes, time.Minute)
		if err != nil {
			return fmt.Errorf("无法读取节点：%w", err)
		}
		for _, node := range parseUpgradeNodes(result.Output) {
			t.logf("%s：%s %s", node.Name, node.Status, node.Version)
		}
		t.logf("集群列表里的版本号会在下一次健康检查（约 1 分钟）后更新")
	}
	return nil
}
