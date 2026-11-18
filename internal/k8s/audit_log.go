package k8s

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/logship"
)

// Kubernetes API audit (log audit LA6). On K3s clusters the panel installed,
// every server writes the API Server audit log under a built-in policy and
// the node Agent ships it as source "k8s-audit". Imported clusters only get
// a hint: their control plane is not the panel's to reconfigure.

// AuditEnableScript writes the policy and the k3s drop-in. It runs before a
// k3s install (new clusters) or before a restart (existing ones).
func AuditEnableScript() string { return logship.K8sAuditEnableScript() }

// auditDisableScript takes the drop-in out; the policy and the logs stay
// (the logs are evidence).
func auditDisableScript() string { return `rm -f ` + logship.K8sAuditDropIn }

// apiReadyScript waits up to five minutes for this server's API.
const apiReadyScript = `i=0; while [ $i -lt 60 ]; do if /usr/local/bin/k3s kubectl get --raw /readyz >/dev/null 2>&1; then echo "@@READY"; break; fi; i=$((i+1)); sleep 5; done; true`

// AuditInfo is the API audit state of a cluster.
type AuditInfo struct {
	// Supported is false for imported clusters (Reason "imported") and
	// clusters the panel can't reach through an Agent.
	Supported bool          `json:"supported"`
	Reason    string        `json:"reason,omitempty"`
	Servers   []AuditServer `json:"servers"`
	// Enabled is true when every server has the drop-in.
	Enabled bool `json:"enabled"`
}

type AuditServer struct {
	HostID  string `json:"hostId"`
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
	// LogBytes is the current audit log's size (0 when there is none).
	LogBytes int64  `json:"logBytes"`
	Error    string `json:"error,omitempty"`
}

type AuditParams struct {
	Enable bool     `json:"enable"`
	Hosts  []string `json:"hosts"`
}

func init() {
	runners["cluster-audit"] = func(raw json.RawMessage) (taskRunner, error) {
		var params AuditParams
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return &clusterAudit{params: params}, nil
	}
}

const auditProbe = `[ -f ` + logship.K8sAuditDropIn + ` ] && echo "@@ON"; [ -f ` + logship.K8sAuditLogPath + ` ] && echo "@@LOG $(wc -c < ` + logship.K8sAuditLogPath + `)"; systemctl is-active -q k3s && echo "@@SVC k3s"; true`

func (s *Service) hostName(user hosts.User, hostID string) string {
	if s.Hosts != nil {
		if host, err := s.Hosts.AuthorizeHost(user, hostID); err == nil && host.Name != "" {
			return host.Name
		}
	}
	return hostID
}

// AuditInfo reads each server's audit state.
func (s *Service) AuditInfo(ctx context.Context, user hosts.User, clusterID string) (AuditInfo, error) {
	if user.Role != RoleAdmin {
		return AuditInfo{}, ErrDenied
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return AuditInfo{}, err
	}
	info := AuditInfo{Servers: []AuditServer{}}
	if cluster.Mode != "agent" || cluster.HostID == "" || !strings.EqualFold(cluster.Platform, "K3s") || s.Exec == nil {
		info.Reason = "imported"
		return info, nil
	}
	cluster = s.liveFirst(ctx, user, cluster)
	info.Supported, info.Enabled = true, true
	for _, hostID := range serverHosts(cluster) {
		server := AuditServer{HostID: hostID, Name: s.hostName(user, hostID)}
		result, err := s.Exec.Run(ctx, user, hostID, auditProbe, time.Minute)
		switch {
		case err != nil:
			server.Error = err.Error()
		case outputValue(result.Output, "@@SVC") == "":
			server.Error = "k3s server is not running on this host"
		default:
			server.Enabled = strings.Contains(result.Output, "@@ON")
			server.LogBytes, _ = strconv.ParseInt(outputValue(result.Output, "@@LOG"), 10, 64)
		}
		info.Enabled = info.Enabled && server.Enabled
		info.Servers = append(info.Servers, server)
	}
	return info, nil
}

// StartAudit turns the API audit log on or off on every server, restarting
// them one at a time.
func (s *Service) StartAudit(ctx context.Context, user hosts.User, clusterID string, enable bool) (Task, error) {
	cluster, err := s.k3sServer(ctx, user, clusterID)
	if err != nil {
		return Task{}, err
	}
	params := AuditParams{Enable: enable, Hosts: serverHosts(cluster)}
	for _, hostID := range params.Hosts {
		if _, err := s.Hosts.AuthorizeHost(user, hostID); err != nil {
			return Task{}, ErrDenied
		}
	}
	title := "开启 API 审计日志"
	if !enable {
		title = "关闭 API 审计日志"
	}
	return s.startTask(ctx, user, cluster, "cluster-audit", title, params, false, "cluster-audit", "cluster-upgrade", "node-tuning", "ha", "etcd")
}

type clusterAudit struct{ params AuditParams }

func (a *clusterAudit) steps() []string {
	steps := []string{"检查服务器"}
	for index := range a.params.Hosts {
		steps = append(steps, fmt.Sprintf("配置并重启服务器 %d", index+1))
	}
	return steps
}

func (a *clusterAudit) pointOfNoReturn() int { return 1 }

func (a *clusterAudit) rollback(context.Context, *taskContext) error { return nil }

func (a *clusterAudit) run(ctx context.Context, t *taskContext, step int) error {
	exec := t.service.Exec
	if step == 0 {
		for _, hostID := range a.params.Hosts {
			result, err := exec.Run(ctx, t.user, hostID, auditProbe, time.Minute)
			if err != nil {
				return fmt.Errorf("连不上服务器 %s：%w", t.service.hostName(t.user, hostID), err)
			}
			if outputValue(result.Output, "@@SVC") == "" {
				return fmt.Errorf("服务器 %s 上没有运行 K3s server", t.service.hostName(t.user, hostID))
			}
		}
		t.logf("%d 台服务器逐台配置并重启（运行中的 Pod 不受影响）", len(a.params.Hosts))
		return nil
	}
	hostID := a.params.Hosts[step-1]
	name := t.service.hostName(t.user, hostID)
	script := auditDisableScript()
	if a.params.Enable {
		script = AuditEnableScript()
	}
	result, err := exec.Run(ctx, t.user, hostID, scriptLines(script, `systemctl restart k3s && echo "@@RESTARTED"`), 5*time.Minute)
	if err == nil && strings.Contains(result.Output, "@@RESTARTED") {
		result, err = exec.Run(ctx, t.user, hostID, apiReadyScript, 6*time.Minute)
		if err == nil && strings.Contains(result.Output, "@@READY") {
			if a.params.Enable {
				t.logf("服务器 %s 已开启 API 审计日志", name)
			} else {
				t.logf("服务器 %s 已关闭 API 审计日志（已有日志保留）", name)
			}
			return nil
		}
	}
	// Back to how it was: the server must come up, audited or not.
	logs, _ := exec.Run(ctx, t.user, hostID, failedStartLogs("k3s"), time.Minute)
	undo := AuditEnableScript()
	if a.params.Enable {
		undo = auditDisableScript()
	}
	_, _ = exec.Run(ctx, t.user, hostID, scriptLines(undo, `systemctl restart k3s`), 5*time.Minute)
	if err != nil {
		return fmt.Errorf("服务器 %s 配置失败，已恢复原配置：%w", name, err)
	}
	return fmt.Errorf("服务器 %s 重启后 API 没有就绪，已恢复原配置。启动日志：\n%s", name, logs.Output)
}
