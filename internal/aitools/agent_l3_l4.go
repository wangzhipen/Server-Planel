package aitools

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiauto"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Stage 2 & Stage 3 AI Agent tools:
// - panel_world_model: live environment dependency graph & blast-radius impact
// - panel_incident_investigate: event-driven Incident Agent investigation loop
// - panel_trace_to_eval: exports a scrubbed regression eval scenario from a workflow

func (d *Deps) agentL3L4Tools() []ai.LocalTool {
	return []ai.LocalTool{
		{
			Name:        "panel_world_model",
			ReadOnly:    true,
			Description: "获取实时环境世界模型（主机 ↔ K8s 集群 ↔ 备份策略的依赖图谱）并计算改动任意节点（focusId，如 host:<id> 或 k8s:<id>）的影响半径与备份覆盖告警，避免重复探测。",
			Parameters: object(map[string]any{
				"focusId": str("可选：节点 ID（如 host:<hostId> 或 k8s:<clusterId>），提供时计算改动影响半径"),
			}),
			Run: d.runWorldModel,
		},
		{
			Name:        "panel_incident_investigate",
			ReadOnly:    true,
			Description: "启动事件驱动 Incident Agent 自动调查闭环：针对告警、K8s 节点失联、面板外改动、拨测失败或备份失败，聚合证据链、生成根因假设、判断是否满足 L2 自动止血条件，并输出复盘草稿。",
			Parameters: object(map[string]any{
				"source":    map[string]any{"type": "string", "enum": []string{"alert", "k8s_node_not_ready", "k8s_external_drift", "probe_down", "backup_failed"}},
				"severity":  map[string]any{"type": "string", "enum": []string{"critical", "warning", "info"}},
				"hostId":    str("可选：相关主机 ID"),
				"clusterId": str("可选：相关 K8s 集群 ID"),
				"title":     str("事件标题"),
				"detail":    str("事件详情"),
			}, "title"),
			Run: d.runIncidentInvestigate,
		},
		{
			Name:        "panel_trace_to_eval",
			ReadOnly:    true,
			Description: "将失败或需要固化回归的持久化工作流（workflowId）自动脱敏导出为 aieval 回归评测场景 JSON，用于持续提升 Agent 准确率。",
			Parameters: object(map[string]any{
				"workflowId":    str("工作流 ID"),
				"failureReason": str("可选：失败原因说明"),
			}, "workflowId"),
			Run: d.runTraceToEval,
		},
	}
}

func (d *Deps) buildLiveWorldGraph(ctx context.Context, user hosts.User) aiops.WorldGraph {
	g := aiops.WorldGraph{
		GeneratedAt: time.Now().UTC(),
		Nodes:       []aiops.WorldNode{},
		Edges:       []aiops.WorldEdge{},
	}
	if d.Hosts != nil {
		if list, err := d.Hosts.AccessibleHosts(user); err == nil {
			for _, h := range list {
				st := "enabled"
				if !h.Enabled {
					st = "disabled"
				}
				g.Nodes = append(g.Nodes, aiops.WorldNode{
					ID:     "host:" + h.ID,
					Kind:   "host",
					Name:   h.Name,
					Status: st,
					Meta:   map[string]string{"address": h.Address},
				})
			}
		}
	}
	if d.K8s != nil {
		if clusters, err := d.K8s.Clusters(ctx, user); err == nil {
			for _, c := range clusters {
				cid := "k8s:" + c.ID
				g.Nodes = append(g.Nodes, aiops.WorldNode{
					ID:     cid,
					Kind:   "k8s_cluster",
					Name:   c.Name,
					Status: c.Status,
					Meta:   map[string]string{"version": c.Version},
				})
				if c.HostID != "" {
					g.Edges = append(g.Edges, aiops.WorldEdge{From: cid, To: "host:" + c.HostID, Relation: "runs_on"})
				}
			}
		}
	}
	if d.Backups != nil {
		if policies, err := d.Backups.ListPoliciesForActor(ctx, user); err == nil {
			for _, p := range policies {
				pid := "backup:" + p.ID
				st := "disabled"
				if p.Enabled {
					st = "enabled"
				}
				g.Nodes = append(g.Nodes, aiops.WorldNode{
					ID:     pid,
					Kind:   "backup_policy",
					Name:   p.Name,
					Status: st,
					Meta:   map[string]string{"schedule": p.Schedule, "kind": string(p.Source.Kind)},
				})
				if p.Source.HostID != "" && p.Enabled {
					g.Edges = append(g.Edges, aiops.WorldEdge{From: "host:" + p.Source.HostID, To: pid, Relation: "protected_by"})
				}
			}
		}
	}
	return g
}

func (d *Deps) runWorldModel(ctx context.Context, call ai.LocalCall) (any, error) {
	user := hosts.User{ID: call.UserID, Role: call.Role}
	graph := d.buildLiveWorldGraph(ctx, user)
	res := map[string]any{
		"graph":         graph,
		"promptContext": aiops.RenderWorldPromptContext(graph, 1400),
	}
	if focus := strings.TrimSpace(arg(call.Arguments, "focusId")); focus != "" {
		res["impact"] = aiops.ComputeImpact(graph, focus)
	}
	return res, nil
}

func (d *Deps) runIncidentInvestigate(ctx context.Context, call ai.LocalCall) (any, error) {
	user := hosts.User{ID: call.UserID, Role: call.Role}
	providers := aiauto.IncidentEvidenceProviders{
		HostSummary: func(ctx context.Context, hostID string) string {
			if d.Monitor == nil {
				return ""
			}
			sample, err := d.Monitor.Snapshot(ctx, user, hostID)
			if err != nil || sample.StaleAgentReport(time.Now()) {
				return ""
			}
			return fmt.Sprintf("CPU %.1f%%, Mem %.1f%%, Load %.2f", sample.CPU.Usage, sample.Memory.Usage, sample.Load.One)
		},
		K8sSummary: func(ctx context.Context, clusterID string) string {
			if d.K8s == nil {
				return ""
			}
			rep, err := d.K8s.NodeHealthLinks(ctx, user, clusterID)
			if err != nil {
				return ""
			}
			return fmt.Sprintf("%d nodes (%d NotReady)", len(rep.Nodes), rep.NotReadyCount)
		},
	}
	return aiauto.InvestigateIncident(ctx, aiauto.IncidentSignal{
		Source:    arg(call.Arguments, "source"),
		Severity:  arg(call.Arguments, "severity"),
		HostID:    arg(call.Arguments, "hostId"),
		ClusterID: arg(call.Arguments, "clusterId"),
		Title:     arg(call.Arguments, "title"),
		Detail:    arg(call.Arguments, "detail"),
	}, providers), nil
}

func (d *Deps) runTraceToEval(ctx context.Context, call ai.LocalCall) (any, error) {
	if d.AI == nil {
		return nil, fmt.Errorf("ai service unavailable")
	}
	wf, err := d.AI.GetWorkflow(ctx, call.UserID, arg(call.Arguments, "workflowId"))
	if err != nil {
		return nil, err
	}
	tools := make([]string, 0, len(wf.Steps))
	for _, st := range wf.Steps {
		if st.Tool != "" {
			tools = append(tools, st.Tool)
		}
	}
	reason := arg(call.Arguments, "failureReason")
	if reason == "" {
		reason = wf.RollbackReason
	}
	return ai.ExportTraceToScenario(ai.TraceExportInput{
		ID:            wf.ID,
		Goal:          wf.Goal,
		Scenario:      wf.Scenario,
		ToolsUsed:     tools,
		FailureReason: reason,
	}), nil
}
