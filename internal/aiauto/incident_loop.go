package aiauto

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Event-driven Incident Agent loop (Stage 2): correlates incoming signals
// (alerts, K8s node NotReady, external drift, probe failures, backup failures)
// with live evidence, forms a root-cause hypothesis, decides whether L2
// trust-ladder auto-remediation is permitted or operator approval is needed,
// persists investigations to the panel DB, and optionally sinks postmortems to
// the knowledge base.

type IncidentSignal struct {
	Source    string `json:"source"`   // alert | k8s_node_not_ready | k8s_external_drift | probe_down | backup_failed
	Severity  string `json:"severity"` // critical | warning | info
	HostID    string `json:"hostId,omitempty"`
	ClusterID string `json:"clusterId,omitempty"`
	Target    string `json:"target,omitempty"`
	Title     string `json:"title"`
	Detail    string `json:"detail,omitempty"`
}

type IncidentEvidence struct {
	Source  string `json:"source"`
	Summary string `json:"summary"`
}

type IncidentInvestigation struct {
	ID                 string             `json:"id"`
	Signal             IncidentSignal     `json:"signal"`
	Status             string             `json:"status"` // investigated | auto_remediated | awaiting_decision
	AutoEligible       bool               `json:"autoEligible"`
	RiskLevel          string             `json:"riskLevel"` // L1 | L2 | L3
	HypothesisZh       string             `json:"hypothesisZh"`
	HypothesisEn       string             `json:"hypothesisEn"`
	RecommendedAction  string             `json:"recommendedAction"`
	Evidence           []IncidentEvidence `json:"evidence"`
	PostmortemMarkdown string             `json:"postmortemMarkdown"`
	CreatedAt          time.Time          `json:"createdAt"`
}

type IncidentEvidenceProviders struct {
	HostSummary    func(ctx context.Context, hostID string) string
	RecentChanges  func(ctx context.Context, hostID string) string
	K8sSummary     func(ctx context.Context, clusterID string) string
	KnowledgeMatch func(ctx context.Context, query string) string
	OnPostmortem   func(ctx context.Context, inv IncidentInvestigation)
}

var (
	incidentMu      sync.RWMutex
	incidentDB      *sql.DB
	incidentReady   bool
	postmortemSink  func(ctx context.Context, inv IncidentInvestigation)
	recentIncidents []IncidentInvestigation
)

const maxStoredIncidents = 50

// SetIncidentDB configures durable SQLite/PostgreSQL storage for Incident Agent
// investigations so records survive panel restarts.
func SetIncidentDB(db *sql.DB) {
	incidentMu.Lock()
	defer incidentMu.Unlock()
	incidentDB = db
	incidentReady = false
}

// SetPostmortemSink registers a global callback (e.g., aiops.KnowledgeStore)
// invoked whenever an incident investigation generates a postmortem draft.
func SetPostmortemSink(fn func(ctx context.Context, inv IncidentInvestigation)) {
	incidentMu.Lock()
	defer incidentMu.Unlock()
	postmortemSink = fn
}

func ensureIncidentTable(ctx context.Context) *sql.DB {
	incidentMu.Lock()
	defer incidentMu.Unlock()
	if incidentDB == nil {
		return nil
	}
	if !incidentReady {
		_, _ = incidentDB.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ai_incident_investigations (
			id TEXT PRIMARY KEY,
			source TEXT NOT NULL,
			severity TEXT NOT NULL,
			title TEXT NOT NULL,
			data TEXT NOT NULL,
			created_at TEXT NOT NULL
		)`)
		_, _ = incidentDB.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS ai_incident_investigations_at ON ai_incident_investigations (created_at DESC)`)
		incidentReady = true
	}
	return incidentDB
}

// RecentIncidents returns the most recent Incident Agent investigations, newest
// first, reading from durable DB storage when configured.
func RecentIncidents(limit int) []IncidentInvestigation {
	if limit <= 0 || limit > maxStoredIncidents {
		limit = 20
	}
	if db := ensureIncidentTable(context.Background()); db != nil {
		rows, err := db.QueryContext(context.Background(),
			`SELECT data FROM ai_incident_investigations ORDER BY created_at DESC LIMIT ?`, limit)
		if err == nil {
			defer rows.Close()
			out := []IncidentInvestigation{}
			for rows.Next() {
				var raw string
				if rows.Scan(&raw) == nil {
					var inv IncidentInvestigation
					if json.Unmarshal([]byte(raw), &inv) == nil {
						out = append(out, inv)
					}
				}
			}
			return out
		}
	}
	incidentMu.RLock()
	defer incidentMu.RUnlock()
	if len(recentIncidents) == 0 {
		return []IncidentInvestigation{}
	}
	n := len(recentIncidents)
	if n > limit {
		n = limit
	}
	out := make([]IncidentInvestigation, n)
	copy(out, recentIncidents[:n])
	return out
}

func recordIncident(ctx context.Context, inv IncidentInvestigation) {
	if db := ensureIncidentTable(ctx); db != nil {
		if raw, err := json.Marshal(inv); err == nil {
			_, _ = db.ExecContext(ctx,
				`INSERT INTO ai_incident_investigations (id, source, severity, title, data, created_at) VALUES (?, ?, ?, ?, ?, ?)
				 ON CONFLICT (id) DO UPDATE SET data=excluded.data`,
				inv.ID, inv.Signal.Source, inv.Signal.Severity, inv.Signal.Title, string(raw), inv.CreatedAt.UTC().Format(time.RFC3339Nano),
			)
		}
	}
	incidentMu.Lock()
	recentIncidents = append([]IncidentInvestigation{inv}, recentIncidents...)
	if len(recentIncidents) > maxStoredIncidents {
		recentIncidents = recentIncidents[:maxStoredIncidents]
	}
	incidentMu.Unlock()
}

// InvestigateIncident executes the structured Event -> Evidence -> Hypothesis ->
// Decision -> Postmortem loop for an incoming operational incident.
func InvestigateIncident(ctx context.Context, signal IncidentSignal, providers IncidentEvidenceProviders) IncidentInvestigation {
	signal.Source = strings.TrimSpace(signal.Source)
	if signal.Source == "" {
		signal.Source = "alert"
	}
	signal.Severity = strings.ToLower(strings.TrimSpace(signal.Severity))
	if signal.Severity == "" {
		signal.Severity = "warning"
	}

	evidence := []IncidentEvidence{}
	if signal.Detail != "" {
		evidence = append(evidence, IncidentEvidence{Source: "signal", Summary: signal.Detail})
	}
	if signal.HostID != "" && providers.HostSummary != nil {
		if s := strings.TrimSpace(providers.HostSummary(ctx, signal.HostID)); s != "" {
			evidence = append(evidence, IncidentEvidence{Source: "host_metrics", Summary: s})
		}
	}
	if signal.HostID != "" && providers.RecentChanges != nil {
		if s := strings.TrimSpace(providers.RecentChanges(ctx, signal.HostID)); s != "" {
			evidence = append(evidence, IncidentEvidence{Source: "recent_changes", Summary: s})
		}
	}
	if signal.ClusterID != "" && providers.K8sSummary != nil {
		if s := strings.TrimSpace(providers.K8sSummary(ctx, signal.ClusterID)); s != "" {
			evidence = append(evidence, IncidentEvidence{Source: "k8s_health", Summary: s})
		}
	}
	if providers.KnowledgeMatch != nil {
		if s := strings.TrimSpace(providers.KnowledgeMatch(ctx, signal.Title+" "+signal.Detail)); s != "" {
			evidence = append(evidence, IncidentEvidence{Source: "knowledge_base", Summary: s})
		}
	}

	hypZh, hypEn, action, risk, autoEligible := diagnoseIncidentSignal(signal)
	status := "awaiting_decision"
	if autoEligible {
		status = "investigated"
	}
	now := time.Now().UTC()

	var pm strings.Builder
	fmt.Fprintf(&pm, "# 事故自动调查简报：%s\n\n", signal.Title)
	fmt.Fprintf(&pm, "- **来源**：`%s` | **严重度**：`%s` | **风险分级**：`%s`\n", signal.Source, signal.Severity, risk)
	fmt.Fprintf(&pm, "- **调查时间**：`%s`\n\n", now.Format(time.RFC3339))
	fmt.Fprintf(&pm, "## 根因假设\n%s\n\n## 建议处置\n%s\n\n## 证据链\n", hypZh, action)
	for _, ev := range evidence {
		fmt.Fprintf(&pm, "- **%s**：%s\n", ev.Source, ev.Summary)
	}

	inv := IncidentInvestigation{
		ID:                 uuid.NewString(),
		Signal:             signal,
		Status:             status,
		AutoEligible:       autoEligible,
		RiskLevel:          risk,
		HypothesisZh:       hypZh,
		HypothesisEn:       hypEn,
		RecommendedAction:  action,
		Evidence:           evidence,
		PostmortemMarkdown: pm.String(),
		CreatedAt:          now,
	}
	recordIncident(ctx, inv)
	if providers.OnPostmortem != nil {
		providers.OnPostmortem(ctx, inv)
	} else {
		incidentMu.RLock()
		sink := postmortemSink
		incidentMu.RUnlock()
		if sink != nil {
			sink(ctx, inv)
		}
	}
	return inv
}

func diagnoseIncidentSignal(sig IncidentSignal) (hypZh, hypEn, action, risk string, autoEligible bool) {
	lower := strings.ToLower(sig.Title + " " + sig.Detail)
	switch sig.Source {
	case "k8s_node_not_ready":
		return "K8s 节点失联或 kubelet 异常，可能由宿主机资源打满、磁盘压力或网络抖动引起。",
			"K8s node is NotReady, likely due to host resource exhaustion, disk pressure, or network disruption.",
			"立即封存底层主机黑匣子快照（KC5），检查节点磁盘与 kubelet 日志，必要时驱逐并排查宿主机。",
			"L2", false
	case "k8s_external_drift":
		return "检测到绕过面板的直接 kubectl 或第三方控制器修改，可能导致配置漂移或安全策略失效。",
			"Out-of-band modification detected via managedFields outside the panel.",
			"核对外部管理者变更内容；如为非预期改动，请通过面板重新应用受控配置并审计 RBAC 权限。",
			"L3", false
	case "backup_failed":
		return "定时备份或还原演练失败，可能因目标存储空间不足、凭据失效或数据库锁超时。",
			"Backup or restore verification failed, possibly due to storage exhaustion, expired credentials, or DB timeout.",
			"检查存储余量与目标连通性，修复后重新触发一次立即备份并执行还原校验。",
			"L2", true
	case "probe_down":
		return "站点外部拨测不可达，可能由反向代理异常、证书过期、上游服务崩溃或防火墙拦截导致。",
			"External probe unreachable due to reverse proxy failure, expired TLS cert, crashed upstream, or firewall block.",
			"依次检查上游服务状态、Nginx 配置与证书有效期；若为上游进程异常退出，可在信任阶梯内重启并复测。",
			"L2", true
	default:
		if strings.Contains(lower, "oom") || strings.Contains(lower, "memory") || strings.Contains(lower, "内存") {
			return "检测到内存压力或 OOM 风险，建议核查高内存进程并结合黑匣子与规格优化（KB1）调整上限。",
				"Memory pressure or OOM risk detected; inspect top memory processes and adjust resource limits.",
				"拉取黑匣子与 Top 进程证据，按需重启泄漏服务或上调容器内存 Limit。",
				"L2", true
		}
		if strings.Contains(lower, "disk") || strings.Contains(lower, "磁盘") || strings.Contains(lower, "space") {
			return "磁盘空间接近阈值，可能由日志未轮转或旧镜像/备份堆积引起。",
				"Disk space nearing threshold due to unrotated logs, stale images, or old backups.",
				"清理无用容器镜像与过期日志，或通过存储模块在线扩容。",
				"L2", true
		}
		return "已汇总告警与关联上下文，建议结合服务日志与近期改动进一步确认根因后执行修复。",
			"Alert and context collected; review service logs and recent changes before applying remediation.",
			"查看证据链中的近期改动与日志摘要，通过持久化工作流执行定向修复并强制后置验收。",
			"L2", false
	}
}
