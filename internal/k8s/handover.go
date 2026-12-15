package k8s

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Cluster handover documentation (design KC6 / O4): generates a complete,
// self-contained Markdown handover & emergency escape guide for a cluster
// covering projects, workloads, domains, storage, backups, and rollback steps.

type HandoverDocument struct {
	ClusterID      string    `json:"clusterId"`
	ClusterName    string    `json:"clusterName"`
	GeneratedAt    time.Time `json:"generatedAt"`
	NodeCount      int       `json:"nodeCount"`
	NamespaceCount int       `json:"namespaceCount"`
	WorkloadCount  int       `json:"workloadCount"`
	DomainCount    int       `json:"domainCount"`
	VolumeCount    int       `json:"volumeCount"`
	Markdown       string    `json:"markdown"`
}

// GenerateHandoverDocument builds a structured handover & escape guide for a cluster.
func (s *Service) GenerateHandoverDocument(ctx context.Context, user hosts.User, clusterID string) (HandoverDocument, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return HandoverDocument{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return HandoverDocument{}, err
	}
	as := s.Identity(ctx, user)
	q := url.Values{"limit": {"500"}}

	type itemList struct {
		Items []map[string]any `json:"items"`
	}
	var nodes, namespaces, deployments, statefulsets, ingresses, pvcs itemList
	concurrently(
		func() { _ = client.Do(ctx, Request{Path: "/api/v1/nodes", Query: q, As: as}, &nodes) },
		func() { _ = client.Do(ctx, Request{Path: "/api/v1/namespaces", Query: q, As: as}, &namespaces) },
		func() { _ = client.Do(ctx, Request{Path: "/apis/apps/v1/deployments", Query: q, As: as}, &deployments) },
		func() {
			_ = client.Do(ctx, Request{Path: "/apis/apps/v1/statefulsets", Query: q, As: as}, &statefulsets)
		},
		func() {
			_ = client.Do(ctx, Request{Path: "/apis/networking.k8s.io/v1/ingresses", Query: q, As: as}, &ingresses)
		},
		func() { _ = client.Do(ctx, Request{Path: "/api/v1/persistentvolumeclaims", Query: q, As: as}, &pvcs) },
	)

	isUserWorkload := func(w map[string]any) bool {
		ns := stringAt(w, "metadata", "namespace")
		return ns != "kube-system" && ns != "kube-public"
	}
	workloadCount := 0
	for _, w := range deployments.Items {
		if isUserWorkload(w) {
			workloadCount++
		}
	}
	for _, w := range statefulsets.Items {
		if isUserWorkload(w) {
			workloadCount++
		}
	}

	now := time.Now().UTC()
	var b strings.Builder
	fmt.Fprintf(&b, "# Kubernetes 集群交接与应急手册：%s\n\n", cluster.Name)
	fmt.Fprintf(&b, "- **集群 ID**：`%s`\n", cluster.ID)
	fmt.Fprintf(&b, "- **生成时间**：`%s`\n", now.Format(time.RFC3339))
	fmt.Fprintf(&b, "- **节点数**：%d | **命名空间数**：%d | **应用工作负载数**：%d | **持久卷数**：%d\n\n",
		len(nodes.Items), len(namespaces.Items), workloadCount, len(pvcs.Items))

	b.WriteString("## 1. 节点清单\n\n| 节点名 | 状态 | 内网 IP |\n| --- | --- | --- |\n")
	for _, n := range nodes.Items {
		ready, reason, _ := nodeReadyCondition(n)
		st := "Ready"
		if !ready {
			st = "NotReady (" + reason + ")"
		}
		fmt.Fprintf(&b, "| `%s` | %s | `%s` |\n", stringAt(n, "metadata", "name"), st, nodeInternalIP(n))
	}

	b.WriteString("\n## 2. 应用与工作负载\n\n| 类型 | 命名空间 | 名称 | 副本 | 镜像 |\n| --- | --- | --- | --- | --- |\n")
	writeWorkloads := func(kind string, list []map[string]any) {
		for _, w := range list {
			ns := stringAt(w, "metadata", "namespace")
			if ns == "kube-system" || ns == "kube-public" {
				continue
			}
			var imgs []string
			for _, raw := range sliceAt(w, "spec", "template", "spec", "containers") {
				if c, ok := raw.(map[string]any); ok {
					if img, _ := c["image"].(string); img != "" {
						imgs = append(imgs, img)
					}
				}
			}
			fmt.Fprintf(&b, "| %s | `%s` | `%s` | %d/%d | `%s` |\n",
				kind, ns, stringAt(w, "metadata", "name"),
				intAt(w, "status", "readyReplicas"), intAt(w, "spec", "replicas"),
				strings.Join(imgs, ", "))
		}
	}
	writeWorkloads("Deployment", deployments.Items)
	writeWorkloads("StatefulSet", statefulsets.Items)

	domains := []string{}
	b.WriteString("\n## 3. 对外域名与入口（Ingress）\n\n| 域名 | 命名空间 | Ingress |\n| --- | --- | --- |\n")
	for _, ing := range ingresses.Items {
		ns := stringAt(ing, "metadata", "namespace")
		name := stringAt(ing, "metadata", "name")
		for _, raw := range sliceAt(ing, "spec", "rules") {
			if rule, ok := raw.(map[string]any); ok {
				if host, _ := rule["host"].(string); host != "" {
					domains = append(domains, host)
					fmt.Fprintf(&b, "| `%s` | `%s` | `%s` |\n", host, ns, name)
				}
			}
		}
	}
	sort.Strings(domains)

	b.WriteString("\n## 4. 持久化存储（PVC）\n\n| 命名空间 | 名称 | StorageClass | 容量 |\n| --- | --- | --- | --- |\n")
	for _, pvc := range pvcs.Items {
		fmt.Fprintf(&b, "| `%s` | `%s` | `%s` | `%s` |\n",
			stringAt(pvc, "metadata", "namespace"),
			stringAt(pvc, "metadata", "name"),
			stringAt(pvc, "spec", "storageClassName"),
			stringAt(pvc, "spec", "resources", "requests", "storage"))
	}

	b.WriteString("\n## 5. 紧急回滚与脱离面板应急命令\n\n")
	b.WriteString("```bash\n")
	b.WriteString("# 查看最近发布历史并回滚单个 Deployment\n")
	b.WriteString("kubectl -n <namespace> rollout history deployment/<name>\n")
	b.WriteString("kubectl -n <namespace> rollout undo deployment/<name>\n\n")
	b.WriteString("# 查看异常 Pod 事件与上次崩溃日志\n")
	b.WriteString("kubectl -n <namespace> get pods\n")
	b.WriteString("kubectl -n <namespace> logs <pod> --previous --tail=200\n")
	b.WriteString("```\n")

	return HandoverDocument{
		ClusterID:      cluster.ID,
		ClusterName:    cluster.Name,
		GeneratedAt:    now,
		NodeCount:      len(nodes.Items),
		NamespaceCount: len(namespaces.Items),
		WorkloadCount:  workloadCount,
		DomainCount:    len(domains),
		VolumeCount:    len(pvcs.Items),
		Markdown:       b.String(),
	}, nil
}
