package api

import (
	"context"
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
	"github.com/gin-gonic/gin"
)

// High availability (embedded etcd and a virtual IP), etcd snapshots, node
// tuning and teardown for K3s clusters on panel hosts.

func RegisterK8sHARoutes(group *gin.RouterGroup, handler *K8sHandler) {
	group.GET(generated.GinPath("k8s.ha.info"), handler.HAInfo)
	group.POST(generated.GinPath("k8s.ha.enable"), handler.HAEnable)
	group.POST(generated.GinPath("k8s.etcd.snapshot"), handler.EtcdSnapshot)
	group.POST(generated.GinPath("k8s.etcd.schedule"), handler.EtcdSchedule)
	group.POST(generated.GinPath("k8s.etcd.restore"), handler.EtcdRestore)
	group.POST(generated.GinPath("k8s.ha.repair"), handler.ServerRepair)
	group.GET(generated.GinPath("k8s.tuning.info"), handler.TuningInfo)
	group.POST(generated.GinPath("k8s.tuning.apply"), handler.TuningApply)
	group.POST(generated.GinPath("k8s.teardown"), handler.Teardown)
	group.GET(generated.GinPath("k8s.apiaudit.info"), handler.APIAuditInfo)
	group.POST(generated.GinPath("k8s.apiaudit.apply"), handler.APIAuditApply)
}

func nodeHosts(items []map[string]any) []k8s.UpgradeAgent {
	out := []k8s.UpgradeAgent{}
	for _, item := range items {
		node, _ := item["node"].(string)
		hostID, _ := item["hostId"].(string)
		out = append(out, k8s.UpgradeAgent{Node: node, HostID: hostID})
	}
	return out
}

// startK8sTask answers a task start the same way for every route.
func (h *K8sHandler) startK8sTask(c *gin.Context, input any, start func(context.Context, hosts.User, string) (k8s.Task, error)) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if input != nil {
		if err := c.ShouldBindJSON(input); err != nil {
			badRequest(c, "invalid request")
			return
		}
	}
	task, err := start(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusAccepted, gin.H{"success": true, "task": task})
}

func (h *K8sHandler) HAInfo(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	info, err := h.service.HAInfo(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "info": info})
}

func (h *K8sHandler) HAEnable(c *gin.Context) {
	var input generated.V8K8sHAEnableInput
	h.startK8sTask(c, &input, func(ctx context.Context, user hosts.User, id string) (k8s.Task, error) {
		return h.service.StartHAEnable(ctx, user, id, k8s.HAParams{VIP: input.Vip, Interface: input.Interface, Servers: input.Servers, Workers: input.Workers})
	})
}

func (h *K8sHandler) EtcdSnapshot(c *gin.Context) {
	h.startK8sTask(c, nil, h.service.StartEtcdSnapshot)
}

func (h *K8sHandler) EtcdSchedule(c *gin.Context) {
	var input generated.V8K8sEtcdScheduleInput
	h.startK8sTask(c, &input, func(ctx context.Context, user hosts.User, id string) (k8s.Task, error) {
		return h.service.StartEtcdSchedule(ctx, user, id, k8s.EtcdScheduleParams{Cron: input.Cron, Retention: input.Retention})
	})
}

func (h *K8sHandler) EtcdRestore(c *gin.Context) {
	var input generated.V8K8sEtcdRestoreInput
	h.startK8sTask(c, &input, func(ctx context.Context, user hosts.User, id string) (k8s.Task, error) {
		return h.service.StartEtcdRestore(ctx, user, id, k8s.EtcdRestoreParams{Snapshot: input.Snapshot})
	})
}

func (h *K8sHandler) ServerRepair(c *gin.Context) {
	var input generated.V8K8sServerRepairInput
	h.startK8sTask(c, &input, func(ctx context.Context, user hosts.User, id string) (k8s.Task, error) {
		return h.service.StartServerRepair(ctx, user, id, k8s.ServerRepairParams{Host: input.Host})
	})
}

func (h *K8sHandler) TuningInfo(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	info, err := h.service.TuningInfo(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "info": info})
}

func (h *K8sHandler) TuningApply(c *gin.Context) {
	var input generated.V8K8sTuningInput
	h.startK8sTask(c, &input, func(ctx context.Context, user hosts.User, id string) (k8s.Task, error) {
		return h.service.StartNodeTuning(ctx, user, id, k8s.TuningParams{Profile: input.Profile, Targets: nodeHosts(input.Targets)})
	})
}

func (h *K8sHandler) Teardown(c *gin.Context) {
	var input generated.V8K8sTeardownInput
	h.startK8sTask(c, &input, func(ctx context.Context, user hosts.User, id string) (k8s.Task, error) {
		return h.service.StartTeardown(ctx, user, id, k8s.TeardownParams{Confirm: input.Confirm, Agents: nodeHosts(input.Agents)})
	})
}

// APIAuditInfo reads whether each server writes the API audit log (LA6).
func (h *K8sHandler) APIAuditInfo(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	info, err := h.service.AuditInfo(c.Request.Context(), actor, c.Param("clusterId"))
	if err != nil {
		writeK8sError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "info": info})
}

func (h *K8sHandler) APIAuditApply(c *gin.Context) {
	var input generated.V8K8sAPIAuditInput
	h.startK8sTask(c, &input, func(ctx context.Context, user hosts.User, id string) (k8s.Task, error) {
		return h.service.StartAudit(ctx, user, id, input.Enable)
	})
}
