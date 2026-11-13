package aitools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/aiops"
	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/probe"
	"github.com/dapenginfo/server-panel-v4/internal/security"
)

// opsTools reach the security center, synthetic monitoring, backups, Agent
// upgrades and the knowledge base. Security, probing and upgrades are
// administrator features, so only administrators get those tools.
func (d *Deps) opsTools(admin bool) []ai.LocalTool {
	tools := []ai.LocalTool{}
	if d.Knowledge != nil || d.definitions {
		tools = append(tools,
			ai.LocalTool{Name: "knowledge_search", ReadOnly: true, Description: "检索运维知识库：以往故障的现象、原因与解决办法（来自已处理的告警分析和用户确认的结论）。排查故障时先查一次，有相似案例就参考。", Parameters: object(map[string]any{"query": str("问题描述，例如：nginx 502、磁盘写满、MySQL 连接数过多")}, "query"), Run: d.knowledgeSearch},
			ai.LocalTool{Name: "knowledge_save", ReadOnly: true, Description: "把一次已确认解决的故障沉淀到知识库（现象、原因分析、解决办法），以后遇到相似问题可以检索到。只在问题确实解决、原因明确时保存；不要保存密码或密钥。", Parameters: object(map[string]any{"problem": str("故障现象，一两句话"), "analysis": str("原因分析"), "solution": str("解决办法与验证方式")}, "problem", "solution"), Run: d.knowledgeSave},
		)
	}
	if d.Backups != nil || d.definitions {
		tools = append(tools,
			ai.LocalTool{Name: "backup_status", ReadOnly: true, Description: "查看备份中心：最近的备份（来源、主机、大小、状态、是否已校验）、失败的备份、备份策略及其启用状态。回答“备份是否正常/最近一次备份是什么时候”时使用。", Parameters: object(map[string]any{"hostId": str("可选，按主机过滤"), "limit": integer("数量，默认 20")}), Run: d.backupStatus},
		)
		if admin {
			tools = append(tools, ai.LocalTool{Name: "backup_run_policy", ReadOnly: false, Risk: "L2", Description: "按已有的备份策略立即执行一次备份（不改动策略本身）。需要用户确认。", Parameters: object(map[string]any{"policyId": str("备份策略 ID（backup_status 返回）")}, "policyId"), Summary: func(arguments map[string]any) string {
				return "立即执行备份策略：" + arg(arguments, "policyId")
			}, Run: d.backupRunPolicy})
		}
	}
	if !admin {
		return tools
	}
	if d.Security != nil || d.definitions {
		tools = append(tools,
			ai.LocalTool{Name: "security_overview", ReadOnly: true, Description: "安全中心概览：总体安全评分、各主机的安全状态与评分、未处理的安全事件数量（按严重程度）、最近 24 小时事件、攻击来源 IP 排行。", Parameters: object(map[string]any{}), Run: d.securityOverview},
			ai.LocalTool{Name: "security_events", ReadOnly: true, Description: "列出安全事件（登录爆破、可疑进程、文件篡改、漏洞等），默认只看未处理的。", Parameters: object(map[string]any{"hostId": str("可选，按主机过滤"), "severity": enum("严重程度", "critical", "high", "medium", "low", "all"), "status": enum("状态", "open", "resolved", "ignored", "all"), "limit": integer("数量，默认 30")}), Run: d.securityEvents},
			ai.LocalTool{Name: "security_report", ReadOnly: true, Description: "读取一台主机最近一次安全扫描的结果：lynis=系统加固审计，clamav=病毒扫描，vuln=漏洞检查，patch=待更新补丁。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "tool": enum("扫描类型", "lynis", "clamav", "vuln", "patch")}, "tool"), Run: d.securityReport},
			ai.LocalTool{Name: "security_scan", ReadOnly: false, Risk: "L2", Description: "在主机上启动一次安全扫描（lynis 加固审计 / clamav 病毒扫描 / vuln 漏洞检查 / patch 补丁检查），扫描在后台运行，完成后用 security_report 读取结果。需要用户确认。", Parameters: object(map[string]any{"hostId": str(hostIDHelp), "tool": enum("扫描类型", "lynis", "clamav", "vuln", "patch"), "scope": enum("clamav 扫描范围", "quick", "full")}, "tool"), Summary: func(arguments map[string]any) string {
				return "启动安全扫描：" + arg(arguments, "tool") + " " + arg(arguments, "scope")
			}, Run: d.securityScan},
			ai.LocalTool{Name: "agent_versions", ReadOnly: true, Description: "列出各主机 Agent 的版本、在线状态、是否可升级到面板自带版本以及原因，还有正在进行的升级任务。", Parameters: object(map[string]any{}), Run: d.agentVersions},
			ai.LocalTool{Name: "agent_upgrade", ReadOnly: false, Risk: "L2", Description: "把一台或多台主机的 Agent 升级到面板自带的版本（失败会自动回滚到原版本）。升级期间主机会短暂离线约一分钟。需要用户确认。", Parameters: object(map[string]any{"hostIds": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "要升级的主机 ID 列表；省略时为当前主机"}}), Summary: func(arguments map[string]any) string {
				return "升级 Agent：" + strings.Join(stringList(arguments["hostIds"]), "、")
			}, Run: d.agentUpgrade},
		)
	}
	if d.Probe != nil || d.definitions {
		tools = append(tools,
			ai.LocalTool{Name: "probe_checks", ReadOnly: true, Description: "列出定时拨测（网站/端口/Ping/DNS/证书监控）：当前状态（正常/故障/缓慢）、24 小时与 7 天可用率、平均延迟、最近一次结果，以及正在发生的故障。", Parameters: object(map[string]any{"state": enum("按状态过滤", "down", "slow", "up", "all")}), Run: d.probeChecks},
			ai.LocalTool{Name: "probe_test", ReadOnly: true, Description: "立即从面板服务器（以及可选的受管主机/公共节点）发起一次拨测：http、tcp、ping、dns、ssl、trace（路由追踪）、pollution（DNS 污染）、icp（备案）、ip（归属地）。用于判断网站/端口从外部是否可达、慢在哪一跳。", Parameters: object(map[string]any{"kind": enum("检测类型", "http", "tcp", "ping", "dns", "ssl", "trace", "pollution", "icp", "ip"), "target": str("目标：URL、域名、IP 或 host:port"), "nodes": map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "检测节点：panel（默认）、主机 ID、public:cn / public:asia 等公共节点组"}}, "kind", "target"), Run: d.probeTest},
			ai.LocalTool{Name: "probe_block_check", ReadOnly: true, Description: "域名拦截检测：DNS 是否被污染、境内与境外能否打开，给出是否疑似被拦截的结论。", Parameters: object(map[string]any{"domain": str("域名")}, "domain"), Run: d.probeBlock},
		)
	}
	return tools
}

func stringList(value any) []string {
	items, _ := value.([]any)
	out := []string{}
	for _, item := range items {
		if text, ok := item.(string); ok && strings.TrimSpace(text) != "" {
			out = append(out, strings.TrimSpace(text))
		}
	}
	return out
}

func (d *Deps) authorize(call ai.LocalCall, hostID string) error {
	if d.Hosts == nil {
		return errors.New("host inventory is unavailable")
	}
	_, err := d.Hosts.AuthorizeHost(d.user(call), hostID)
	return err
}

func (d *Deps) knowledgeSearch(_ context.Context, call ai.LocalCall) (any, error) {
	query := arg(call.Arguments, "query")
	if query == "" {
		return nil, errors.New("query is required")
	}
	hits := d.Knowledge.Search(query, 5)
	// Case write-ups run long; each match is trimmed on its own so the best
	// one is never the part cut off by the overall result limit.
	matches := make([]map[string]any, 0, len(hits))
	for _, hit := range hits {
		matches = append(matches, map[string]any{"id": hit.ID, "score": hit.Score, "problem": truncateText(hit.Problem, 300), "analysis": truncateText(hit.Analysis, 1200), "solution": truncateText(hit.Solution, 2000), "confirmed": hit.Confirmed, "createdAt": hit.CreatedAt})
	}
	return map[string]any{"matches": matches, "count": len(matches), "note": "confirmed=false 的条目由 AI 总结、尚未经人工确认，引用前要结合当前现象核实"}, nil
}

func (d *Deps) knowledgeSave(_ context.Context, call ai.LocalCall) (any, error) {
	item, err := d.Knowledge.Add(arg(call.Arguments, "problem"), arg(call.Arguments, "solution"), arg(call.Arguments, "analysis"))
	if errors.Is(err, aiops.ErrKnowledgeInvalid) {
		return nil, errors.New("内容为空、过长或包含敏感信息，未保存")
	}
	if err != nil {
		return nil, err
	}
	return map[string]any{"saved": true, "id": item.ID}, nil
}

func (d *Deps) backupStatus(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID := arg(call.Arguments, "hostId")
	if hostID != "" {
		if err := d.authorize(call, hostID); err != nil {
			return nil, err
		}
	}
	limit := intArg(call.Arguments, "limit", 20, 1, 100)
	items, err := d.Backups.ListArtifactsForActor(ctx, d.user(call), backupcenter.ArtifactFilter{HostID: hostID, Limit: limit})
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(items))
	failed := 0
	for _, item := range items {
		if item.State == backupcenter.ArtifactFailed {
			failed++
		}
		rows = append(rows, map[string]any{"id": item.ID, "name": item.Name, "kind": item.Source.Kind, "hostId": item.HostID, "source": item.Source.Name, "sizeBytes": item.Size, "state": item.State, "verification": item.Verification, "createdAt": item.CreatedAt.Format(time.RFC3339), "policyId": item.PolicyID})
	}
	result := map[string]any{"backups": rows, "failed": failed}
	if policies, err := d.Backups.ListPoliciesForActor(ctx, d.user(call)); err == nil {
		list := make([]map[string]any, 0, len(policies))
		for _, policy := range policies {
			if hostID != "" && policy.Source.HostID != hostID {
				continue
			}
			encoded, _ := json.Marshal(policy)
			var view map[string]any
			_ = json.Unmarshal(encoded, &view)
			delete(view, "credentialId")
			list = append(list, view)
		}
		result["policies"] = list
	}
	return result, nil
}

func (d *Deps) backupRunPolicy(ctx context.Context, call ai.LocalCall) (any, error) {
	policyID := arg(call.Arguments, "policyId")
	if policyID == "" {
		return nil, errors.New("policyId is required")
	}
	policies, err := d.Backups.ListPoliciesForActor(ctx, d.user(call))
	if err != nil {
		return nil, err
	}
	for _, policy := range policies {
		if policy.ID != policyID {
			continue
		}
		item, task, err := d.Backups.CreateBackup(ctx, d.user(call), backupcenter.CreateRequest{Source: policy.Source, PolicyID: policy.ID, StorageID: policy.StorageID, Confirm: true, IdempotencyKey: fmt.Sprintf("ai-%s-%d", policy.ID, time.Now().Unix())})
		if err != nil {
			return nil, err
		}
		return map[string]any{"artifactId": item.ID, "taskId": task.ID, "pending": task.ID != "", "state": item.State}, nil
	}
	return nil, errors.New("backup policy not found")
}

func (d *Deps) securityOverview(ctx context.Context, _ ai.LocalCall) (any, error) {
	overview, err := d.Security.Overview(ctx)
	if err != nil {
		return nil, err
	}
	hosts := make([]map[string]any, 0, len(overview.Postures))
	for _, posture := range overview.Postures {
		row := map[string]any{"hostId": posture.HostID, "name": posture.Name, "state": posture.State, "open": posture.Open, "severity": posture.Severity, "lastChecks": posture.LastChecks}
		if posture.Score != nil {
			row["score"] = *posture.Score
		}
		if posture.StateReason != "" {
			row["reason"] = posture.StateReason
		}
		hosts = append(hosts, row)
	}
	return map[string]any{"score": overview.Score, "openEvents": overview.Open, "severity": overview.Severity, "categories": overview.Categories, "last24h": overview.Last24h, "topSources": overview.TopSources, "hosts": hosts}, nil
}

func (d *Deps) securityEvents(ctx context.Context, call ai.LocalCall) (any, error) {
	filter := security.Filter{HostID: arg(call.Arguments, "hostId"), Severity: arg(call.Arguments, "severity"), Status: arg(call.Arguments, "status"), Limit: intArg(call.Arguments, "limit", 30, 1, 100)}
	if filter.Status == "" {
		filter.Status = "open"
	}
	if filter.Status == "all" {
		filter.Status = ""
	}
	if filter.Severity == "all" {
		filter.Severity = ""
	}
	events, total, err := d.Security.List(ctx, filter)
	if err != nil {
		return nil, err
	}
	rows := make([]map[string]any, 0, len(events))
	for _, event := range events {
		rows = append(rows, map[string]any{"id": event.ID, "title": event.Title, "category": event.Category, "severity": event.Severity, "hostId": event.HostID, "sourceIp": event.SourceIP, "count": event.Count, "status": event.Status, "lastSeen": event.LastSeen.Format(time.RFC3339), "detail": truncateText(event.Detail, 400)})
	}
	return map[string]any{"events": rows, "total": total}, nil
}

func (d *Deps) securityReport(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	report, at, err := d.Security.Report(ctx, hostID, arg(call.Arguments, "tool"))
	if err != nil {
		return nil, err
	}
	return map[string]any{"tool": arg(call.Arguments, "tool"), "scannedAt": at.Format(time.RFC3339), "report": report}, nil
}

func (d *Deps) securityScan(ctx context.Context, call ai.LocalCall) (any, error) {
	hostID, err := hostArg(call)
	if err != nil {
		return nil, err
	}
	if err := d.authorize(call, hostID); err != nil {
		return nil, err
	}
	job, err := d.Security.StartScan(ctx, hostID, arg(call.Arguments, "tool"), arg(call.Arguments, "scope"), "ai:"+call.UserID)
	if err != nil {
		return nil, err
	}
	return map[string]any{"jobId": job.ID, "tool": job.Tool, "status": job.Status, "note": "扫描在后台运行，稍后用 security_report 读取结果"}, nil
}

func (d *Deps) agentVersions(ctx context.Context, _ ai.LocalCall) (any, error) {
	rows, release, err := d.Security.AgentVersions(ctx)
	if err != nil {
		return nil, err
	}
	return map[string]any{"hosts": rows, "panelAgentVersion": release.Version}, nil
}

func (d *Deps) agentUpgrade(ctx context.Context, call ai.LocalCall) (any, error) {
	hostIDs := stringList(call.Arguments["hostIds"])
	if len(hostIDs) == 0 && strings.TrimSpace(call.HostID) != "" {
		hostIDs = []string{strings.TrimSpace(call.HostID)}
	}
	if len(hostIDs) == 0 {
		return nil, errNoHost
	}
	for _, hostID := range hostIDs {
		if err := d.authorize(call, hostID); err != nil {
			return nil, err
		}
	}
	task, err := d.Security.StartBatch(ctx, d.user(call), "ai:"+call.UserID, "agent-upgrade", "", hostIDs)
	if err != nil {
		return nil, err
	}
	return map[string]any{"taskId": task.ID, "pending": true, "hosts": hostIDs, "note": "升级在后台进行，可用 list_tasks 或 agent_versions 查看进度"}, nil
}

func (d *Deps) probeChecks(ctx context.Context, call ai.LocalCall) (any, error) {
	views, err := d.Probe.List(ctx)
	if err != nil {
		return nil, err
	}
	state := arg(call.Arguments, "state")
	rows := make([]map[string]any, 0, len(views))
	for _, view := range views {
		if state != "" && state != "all" && view.State != state {
			continue
		}
		row := map[string]any{"id": view.ID, "name": view.Name, "kind": view.Spec.Kind, "target": view.Spec.Target, "enabled": view.Enabled, "state": view.State, "availability24h": view.Availability24h, "availability7d": view.Availability7d, "avgMs24h": view.AvgMs24h, "lastSummary": view.LastSummary, "nodes": view.Nodes}
		if view.StateSince != nil {
			row["stateSince"] = view.StateSince.Format(time.RFC3339)
		}
		if view.CertNotice != "" {
			row["certNotice"] = view.CertNotice
		}
		rows = append(rows, row)
	}
	return map[string]any{"checks": rows}, nil
}

func (d *Deps) probeTest(ctx context.Context, call ai.LocalCall) (any, error) {
	spec := probe.Spec{Kind: arg(call.Arguments, "kind"), Target: arg(call.Arguments, "target")}
	nodes := stringList(call.Arguments["nodes"])
	for _, node := range nodes {
		if node != probe.PanelNode && !strings.HasPrefix(node, "public:") {
			if err := d.authorize(call, node); err != nil {
				return nil, err
			}
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	results, summary, err := d.Probe.Test(runCtx, spec, nodes)
	if err != nil {
		return nil, err
	}
	return map[string]any{"summary": summary, "results": results}, nil
}

func (d *Deps) probeBlock(ctx context.Context, call ai.LocalCall) (any, error) {
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	return d.Probe.Block(runCtx, arg(call.Arguments, "domain"))
}

func truncateText(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}
