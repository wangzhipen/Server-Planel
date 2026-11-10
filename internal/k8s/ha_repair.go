package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"net/netip"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// ServerRepairParams names the server of an HA cluster to repair: one whose
// K3s cannot start because its etcd data is lost or damaged (after a hard
// power-off, a full disk) while the cluster still lists it as a member.
type ServerRepairParams struct {
	Host string `json:"host"`
}

func init() {
	runners["server-repair"] = func(raw json.RawMessage) (taskRunner, error) {
		var params ServerRepairParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return &serverRepair{params: params}, nil
	}
}

func (s *Service) StartServerRepair(ctx context.Context, user hosts.User, clusterID string, params ServerRepairParams) (Task, error) {
	cluster, err := s.haCluster(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	if !containsString(serverHosts(cluster), params.Host) {
		return Task{}, fmt.Errorf("%w: the host is not one of the cluster's servers", ErrInvalid)
	}
	if len(serverHosts(cluster)) < 2 {
		return Task{}, fmt.Errorf("%w: a single server has no other to rejoin", ErrInvalid)
	}
	return s.startTask(ctx, user, cluster, "server-repair", "修复控制节点", params, false, "ha", "node:"+params.Host)
}

// serverRepair takes the server out of etcd from a healthy one, drops its
// local etcd data and lets it join again through that healthy server.
type serverRepair struct{ params ServerRepairParams }

func (r *serverRepair) steps() []string {
	return []string{"检查服务器", "从集群中移除这台服务器的旧记录", "清除本机 etcd 数据并重新加入", "等待节点就绪"}
}

func (r *serverRepair) pointOfNoReturn() int { return 1 }

func (r *serverRepair) rollback(context.Context, *taskContext) error { return nil }

const serverUp = `systemctl is-active -q k3s && /usr/local/bin/k3s kubectl get --raw /readyz >/dev/null 2>&1 && echo "@@UP"`

func (r *serverRepair) run(ctx context.Context, t *taskContext, step int) error {
	exec := t.service.Exec
	target := r.params.Host
	switch step {
	case 0:
		helper := ""
		for _, hostID := range serverHosts(t.cluster) {
			if hostID == target {
				continue
			}
			if result, err := exec.Run(ctx, t.user, hostID, serverUp, time.Minute); err == nil && strings.Contains(result.Output, "@@UP") {
				helper = hostID
				break
			}
		}
		if helper == "" {
			return fmt.Errorf("没有其他正常运行的服务器，无法修复；先让其他服务器恢复，或从 etcd 快照恢复整个集群")
		}
		name, err := exec.Run(ctx, t.user, target, `echo "@@NODE $(hostname)"; `+serverUp, time.Minute)
		if err != nil {
			return fmt.Errorf("连不上要修复的服务器：%w", err)
		}
		node := outputValue(name.Output, "@@NODE")
		if node == "" {
			return fmt.Errorf("读不到要修复的服务器的主机名")
		}
		if strings.Contains(name.Output, "@@UP") {
			listed, err := exec.Run(ctx, t.user, helper, listNodes, time.Minute)
			if err == nil {
				for _, item := range parseNodes(listed.Output) {
					if item.Name == node && item.Status == "Ready" {
						return fmt.Errorf("%s 运行正常，不需要修复", node)
					}
				}
			}
		}
		address, err := exec.Run(ctx, t.user, helper, `sed -n 's/^node-ip: *"\{0,1\}\([^"]*\)"\{0,1\} *$/\1/p' `+haConfigFile+` | head -n 1`, time.Minute)
		if err != nil {
			return fmt.Errorf("读取正常服务器的地址失败：%w", err)
		}
		helperIP := strings.TrimSpace(address.Output)
		if _, err := netip.ParseAddr(helperIP); err != nil {
			return fmt.Errorf("读取正常服务器的地址失败：%q", helperIP)
		}
		t.task.Data["helper"], t.task.Data["helperIp"], t.task.Data["node"] = helper, helperIP, node
		t.logf("修复 %s，经由 %s 重新加入", node, helperIP)
	case 1:
		node := t.task.Data["node"]
		if _, err := exec.Run(ctx, t.user, target, `systemctl stop k3s; /usr/local/bin/k3s-killall.sh >/dev/null 2>&1; true`, 3*time.Minute); err != nil {
			return fmt.Errorf("停止 K3s 失败：%w", err)
		}
		// Deleting the node also takes it out of etcd's members.
		result, err := exec.Run(ctx, t.user, t.task.Data["helper"], scriptLines(
			`/usr/local/bin/k3s kubectl delete node '`+node+`' --ignore-not-found --wait=true 2>&1 | tail -n 2`,
			`sleep 20`,
		), 3*time.Minute)
		if err != nil {
			return fmt.Errorf("移除旧记录失败：%w", err)
		}
		t.logf("已移除 %s 的旧记录 %s", node, strings.TrimSpace(result.Output))
	case 2:
		override := "/etc/rancher/k3s/config.yaml.d/45-server-panel-restore.yaml"
		result, err := exec.Run(ctx, t.user, target, scriptLines(
			`rm -rf /var/lib/rancher/k3s/server/db`,
			`printf 'server: "https://%s:6443"\n' '`+t.task.Data["helperIp"]+`' > `+override,
			`systemctl reset-failed k3s >/dev/null 2>&1; systemctl start k3s >/dev/null 2>&1 || true`,
			`for i in $(seq 1 120); do /usr/local/bin/k3s kubectl get --raw /readyz >/dev/null 2>&1 && { echo "@@READY"; break; }; sleep 5; done`,
			`rm -f `+override,
			`/usr/local/bin/k3s kubectl get --raw /readyz >/dev/null 2>&1 || journalctl -u k3s -n 8 --no-pager -o cat | cut -c1-240`,
		), 12*time.Minute)
		if err != nil {
			return fmt.Errorf("重新加入失败：%w", err)
		}
		if !strings.Contains(result.Output, "@@READY") {
			return fmt.Errorf("%s 没有重新加入：\n%s", t.task.Data["node"], tailLines(result.Output, 10))
		}
		t.logf("%s 已重新加入", t.task.Data["node"])
	case 3:
		node := t.task.Data["node"]
		deadline := time.Now().Add(6 * time.Minute)
		for {
			if result, err := exec.Run(ctx, t.user, t.task.Data["helper"], listNodes, time.Minute); err == nil {
				for _, item := range parseNodes(result.Output) {
					if item.Name == node && item.Status == "Ready" {
						t.logf("%s 已就绪", node)
						return nil
					}
				}
			}
			if time.Now().After(deadline) || t.cancelled() {
				return fmt.Errorf("%s 重新加入后 6 分钟内没有就绪", node)
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * time.Second):
			}
		}
	}
	return nil
}
