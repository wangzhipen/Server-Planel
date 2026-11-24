package aitools

import (
	"context"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/k8s"
)

// k8sOpsABTools exposes read-only inspection tools for K8s Group A & B:
// KB1 resource rightsizing, KB2 availability audit, KA6 image vulnerability scans,
// KB3 network policy overview, and KB5 cross-environment promotion comparison.
func (d *Deps) k8sOpsABTools(admin bool) []ai.LocalTool {
	_ = admin
	if d.K8s == nil {
		return nil
	}
	return []ai.LocalTool{
		{
			Name:     "k8s_ops_audit",
			ReadOnly: true,
			Description: "查看 K8s 集群的治理、安全与收口诊断报告：rightsizing 资源规格建议；availability 可用性巡检；" +
				"image_scans 镜像 CVE 漏洞扫描；netpol 网络策略概览；drift 面板外改动追踪（managedFields）；" +
				"log_retention 历史日志留存栈状态；node_health 节点就绪与黑匣子关联；cluster_dbs 集群托管数据库；" +
				"backup_verifications 备份还原演练报告；handover 集群交接与应急手册。",
			Parameters: object(map[string]any{
				"clusterId": clusterIDHelp(),
				"view":      map[string]any{"type": "string", "enum": []string{"rightsizing", "availability", "image_scans", "netpol", "drift", "log_retention", "node_health", "cluster_dbs", "backup_verifications", "handover"}},
				"namespace": str("可选：只查看指定命名空间（留空表示全部）"),
			}, "clusterId", "view"),
			Run: d.k8sOpsAuditView,
		},
		{
			Name:        "k8s_promote_compare",
			ReadOnly:    true,
			Description: "对比两个环境（如开发→预发、预发→生产）中同名工作负载的镜像版本与环境变量键差异（不泄露 Secret 值），用于评估跨环境晋升。",
			Parameters: object(map[string]any{
				"sourceClusterId": str("源集群 ID"),
				"sourceNamespace": str("源命名空间"),
				"kind":            map[string]any{"type": "string", "enum": []string{"Deployment", "StatefulSet", "DaemonSet"}},
				"sourceName":      str("源工作负载名称"),
				"targetClusterId": str("目标集群 ID"),
				"targetNamespace": str("目标命名空间"),
				"targetName":      str("目标工作负载名称"),
			}, "sourceClusterId", "sourceNamespace", "sourceName", "targetClusterId", "targetNamespace", "targetName"),
			Run: d.k8sPromoteCompareView,
		},
	}
}

func (d *Deps) k8sOpsAuditView(ctx context.Context, call ai.LocalCall) (any, error) {
	clusterID := arg(call.Arguments, "clusterId")
	namespace := arg(call.Arguments, "namespace")
	if err := k8sAllows(ctx, clusterID, namespace, namespace != ""); err != nil {
		return nil, err
	}
	user := d.k8sUser(ctx, call)
	switch arg(call.Arguments, "view") {
	case "rightsizing":
		return d.K8s.ResourceRecommendations(ctx, user, clusterID, namespace)
	case "availability":
		return d.K8s.AvailabilityAudit(ctx, user, clusterID, namespace)
	case "image_scans":
		return d.K8s.ListImageScans(ctx, user, clusterID)
	case "netpol":
		return d.K8s.NetworkPolicyOverview(ctx, user, clusterID, namespace)
	case "drift":
		return d.K8s.ExternalChanges(ctx, user, clusterID, namespace)
	case "log_retention":
		return d.K8s.LogRetentionStatus(ctx, user, clusterID)
	case "node_health":
		return d.K8s.NodeHealthLinks(ctx, user, clusterID)
	case "cluster_dbs":
		return d.K8s.ListClusterDatabases(ctx, user, clusterID, namespace)
	case "backup_verifications":
		return d.K8s.ListBackupVerifications(ctx, user, clusterID)
	case "handover":
		return d.K8s.GenerateHandoverDocument(ctx, user, clusterID)
	default:
		return nil, k8s.ErrInvalid
	}
}

func (d *Deps) k8sPromoteCompareView(ctx context.Context, call ai.LocalCall) (any, error) {
	srcCluster := arg(call.Arguments, "sourceClusterId")
	srcNS := arg(call.Arguments, "sourceNamespace")
	tgtCluster := arg(call.Arguments, "targetClusterId")
	tgtNS := arg(call.Arguments, "targetNamespace")
	if err := k8sAllows(ctx, srcCluster, srcNS, true); err != nil {
		return nil, err
	}
	if err := k8sAllows(ctx, tgtCluster, tgtNS, true); err != nil {
		return nil, err
	}
	user := d.k8sUser(ctx, call)
	return d.K8s.ComparePromotion(ctx, user, k8s.PromotionInput{
		SourceClusterID: srcCluster,
		SourceNamespace: srcNS,
		TargetClusterID: tgtCluster,
		TargetNamespace: tgtNS,
		Kind:            arg(call.Arguments, "kind"),
		SourceName:      arg(call.Arguments, "sourceName"),
		TargetName:      arg(call.Arguments, "targetName"),
	})
}
