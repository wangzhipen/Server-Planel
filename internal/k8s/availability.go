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

// Availability audit & one-click hardening (design KB2): inspects each
// workload for single-point-of-failure risks (single replica, missing probes,
// missing PodDisruptionBudget, all replicas on the same node, local storage on
// multi-replica Deployments) and generates Plan -> Apply fixes.

const (
	AvailSingleReplica = "SINGLE_REPLICA"
	AvailNoProbes      = "NO_PROBES"
	AvailNoPDB         = "NO_PDB"
	AvailSameNode      = "SAME_NODE"
	AvailLocalStorage  = "LOCAL_STORAGE_MULTI_REPLICA"
)

type AvailabilityReport struct {
	ClusterID   string                `json:"clusterId"`
	Namespace   string                `json:"namespace,omitempty"`
	NodeCount   int                   `json:"nodeCount"`
	Score       int                   `json:"score"` // 0..100
	TotalChecks int                   `json:"totalChecks"`
	IssueCount  int                   `json:"issueCount"`
	CheckedAt   time.Time             `json:"checkedAt"`
	Items       []AvailabilityFinding `json:"items"`
}

type AvailabilityFinding struct {
	Code      string `json:"code"`     // SINGLE_REPLICA | NO_PROBES | NO_PDB | SAME_NODE | LOCAL_STORAGE_MULTI_REPLICA
	Severity  string `json:"severity"` // high | medium | low
	Kind      string `json:"kind"`     // Deployment | StatefulSet
	Namespace string `json:"namespace"`
	Name      string `json:"name"`
	Replicas  int    `json:"replicas"`
	TitleZh   string `json:"titleZh"`
	TitleEn   string `json:"titleEn"`
	DetailZh  string `json:"detailZh"`
	DetailEn  string `json:"detailEn"`
	Fixable   bool   `json:"fixable"`
	FixAction string `json:"fixAction,omitempty"` // scale_two | add_probes | create_pdb | spread_nodes
	FixZh     string `json:"fixZh,omitempty"`
	FixEn     string `json:"fixEn,omitempty"`
}

type AvailabilityFixInput struct {
	Kind      string   `json:"kind"`
	Namespace string   `json:"namespace"`
	Name      string   `json:"name"`
	FixAction string   `json:"fixAction"` // scale_two | add_probes | create_pdb | spread_nodes
	ProbePort int      `json:"probePort,omitempty"`
	ProbePath string   `json:"probePath,omitempty"`
	Digest    string   `json:"digest,omitempty"`
	Confirmed []string `json:"confirmed,omitempty"`
	TakeOver  bool     `json:"takeOver,omitempty"`
}

// AvailabilityAudit inspects Deployments and StatefulSets in a cluster (or
// single namespace) for high-availability gaps.
func (s *Service) AvailabilityAudit(ctx context.Context, user hosts.User, clusterID, namespace string) (AvailabilityReport, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return AvailabilityReport{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return AvailabilityReport{}, err
	}
	as := s.Identity(ctx, user)
	namespace = strings.TrimSpace(namespace)

	q := url.Values{"limit": {"500"}}
	pathFor := func(base, resource string) string {
		if namespace != "" {
			return base + "/namespaces/" + url.PathEscape(namespace) + "/" + resource
		}
		return base + "/" + resource
	}
	var deployments, statefulSets, pods, pdbs, pvcs, nodes list
	var depErr, stsErr error
	concurrently(
		func() {
			depErr = client.Do(ctx, Request{Path: pathFor("/apis/apps/v1", "deployments"), Query: q, As: as}, &deployments)
		},
		func() {
			stsErr = client.Do(ctx, Request{Path: pathFor("/apis/apps/v1", "statefulsets"), Query: q, As: as}, &statefulSets)
		},
		func() { _ = client.Do(ctx, Request{Path: pathFor("/api/v1", "pods"), Query: q, As: as}, &pods) },
		func() {
			_ = client.Do(ctx, Request{Path: pathFor("/apis/policy/v1", "poddisruptionbudgets"), Query: q, As: as}, &pdbs)
		},
		func() {
			_ = client.Do(ctx, Request{Path: pathFor("/api/v1", "persistentvolumeclaims"), Query: q, As: as}, &pvcs)
		},
		func() { _ = client.Do(ctx, Request{Path: "/api/v1/nodes", Query: q, As: as}, &nodes) },
	)
	if depErr != nil && stsErr != nil {
		return AvailabilityReport{}, depErr
	}

	var workloads []map[string]any
	for _, item := range deployments.Items {
		item["_kind"] = "Deployment"
		workloads = append(workloads, item)
	}
	for _, item := range statefulSets.Items {
		item["_kind"] = "StatefulSet"
		workloads = append(workloads, item)
	}

	return evaluateAvailability(cluster.ID, namespace, len(nodes.Items), workloads, pods.Items, pdbs.Items, pvcs.Items, s.now()), nil
}

func evaluateAvailability(clusterID, namespace string, nodeCount int, workloads, pods, pdbs, pvcs []map[string]any, now time.Time) AvailabilityReport {
	report := AvailabilityReport{
		ClusterID: clusterID,
		Namespace: namespace,
		NodeCount: nodeCount,
		CheckedAt: now,
		Items:     []AvailabilityFinding{},
	}
	// Index PVC access modes: "ns/name" -> RWO?
	rwoPVCs := map[string]bool{}
	for _, pvc := range pvcs {
		meta := mapOf(pvc["metadata"])
		ns, name := str(meta, "namespace"), str(meta, "name")
		for _, mode := range anyList(dig(pvc, "spec", "accessModes")) {
			if m, _ := mode.(string); m == "ReadWriteOnce" || m == "ReadWriteOncePod" {
				rwoPVCs[ns+"/"+name] = true
			}
		}
	}

	// Index pod nodes per workload owner.
	podOwner := mapPodOwners(pods)
	nodesByWorkload := map[string]map[string]int{}
	for _, pod := range pods {
		meta := mapOf(pod["metadata"])
		ns, name := str(meta, "namespace"), str(meta, "name")
		phase := str(mapOf(pod["status"]), "phase")
		if phase != "Running" {
			continue
		}
		nodeName := str(mapOf(pod["spec"]), "nodeName")
		owner := podOwner[ns+"/"+name]
		if owner == "" || nodeName == "" {
			continue
		}
		if nodesByWorkload[owner] == nil {
			nodesByWorkload[owner] = map[string]int{}
		}
		nodesByWorkload[owner][nodeName]++
	}

	// Index PDB selectors per namespace.
	pdbsByNS := map[string][]map[string]string{}
	for _, pdb := range pdbs {
		ns := str(mapOf(pdb["metadata"]), "namespace")
		rawMatch := mapOf(dig(pdb, "spec", "selector", "matchLabels"))
		if len(rawMatch) == 0 {
			continue
		}
		m := make(map[string]string, len(rawMatch))
		for k, v := range rawMatch {
			if sv, ok := v.(string); ok {
				m[k] = sv
			}
		}
		pdbsByNS[ns] = append(pdbsByNS[ns], m)
	}

	for _, wl := range workloads {
		kind := str(wl, "_kind")
		if kind == "" {
			kind = str(wl, "kind")
		}
		meta := mapOf(wl["metadata"])
		ns, name := str(meta, "namespace"), str(meta, "name")
		if ns == "" || name == "" {
			continue
		}
		if namespace == "" && isSystemNamespace(ns) {
			continue
		}
		replicas := workloadReplicas(wl, kind)
		if replicas == 0 {
			continue
		}
		report.TotalChecks += 5

		// 1. Single replica check.
		if replicas == 1 {
			report.Items = append(report.Items, AvailabilityFinding{
				Code: AvailSingleReplica, Severity: "high", Kind: kind, Namespace: ns, Name: name, Replicas: replicas,
				TitleZh: "单副本运行", TitleEn: "Single replica",
				DetailZh: fmt.Sprintf("%s/%s 只有 1 个副本，节点维护或进程崩溃会导致服务中断。", ns, name),
				DetailEn: fmt.Sprintf("%s/%s runs with 1 replica; node maintenance or a crash causes downtime.", ns, name),
				Fixable:  true, FixAction: "scale_two", FixZh: "扩容至 2 副本", FixEn: "Scale to 2 replicas",
			})
		}

		// 2. Missing probes check.
		containers := anyList(dig(wl, "spec", "template", "spec", "containers"))
		missingProbes := []string{}
		for _, rawC := range containers {
			c := mapOf(rawC)
			cName := str(c, "name")
			if c["readinessProbe"] == nil || c["livenessProbe"] == nil {
				missingProbes = append(missingProbes, cName)
			}
		}
		if len(missingProbes) > 0 {
			report.Items = append(report.Items, AvailabilityFinding{
				Code: AvailNoProbes, Severity: "medium", Kind: kind, Namespace: ns, Name: name, Replicas: replicas,
				TitleZh: "缺少健康探针", TitleEn: "Missing health probes",
				DetailZh: fmt.Sprintf("容器 %s 未同时配置 readinessProbe 和 livenessProbe，异常实例不会被自动摘流或重启。", strings.Join(missingProbes, ", ")),
				DetailEn: fmt.Sprintf("Containers %s lack readinessProbe and/or livenessProbe.", strings.Join(missingProbes, ", ")),
				Fixable:  true, FixAction: "add_probes", FixZh: "添加探针模板", FixEn: "Add probe template",
			})
		}

		// 3. Missing PodDisruptionBudget (for multi-replica workloads).
		podLabels := stringMap(dig(wl, "spec", "template", "metadata", "labels"))
		if replicas >= 2 && !hasMatchingPDB(pdbsByNS[ns], podLabels) {
			report.Items = append(report.Items, AvailabilityFinding{
				Code: AvailNoPDB, Severity: "medium", Kind: kind, Namespace: ns, Name: name, Replicas: replicas,
				TitleZh: "缺少中断预算（PDB）", TitleEn: "Missing PodDisruptionBudget",
				DetailZh: "节点驱逐或集群升级时没有 PodDisruptionBudget 保护，可能导致所有副本同时被驱逐。",
				DetailEn: "Without a PodDisruptionBudget, node drains or upgrades may evict all replicas simultaneously.",
				Fixable:  true, FixAction: "create_pdb", FixZh: "创建 PDB（至少保留 1 副本）", FixEn: "Create PDB (minAvailable: 1)",
			})
		}

		// 4. All replicas scheduled on the same node (in multi-node clusters).
		ownerKey := kind + "/" + ns + "/" + name
		nodeDist := nodesByWorkload[ownerKey]
		totalRunning := 0
		for _, count := range nodeDist {
			totalRunning += count
		}
		if nodeCount >= 2 && totalRunning >= 2 && len(nodeDist) == 1 {
			var onlyNode string
			for n := range nodeDist {
				onlyNode = n
			}
			report.Items = append(report.Items, AvailabilityFinding{
				Code: AvailSameNode, Severity: "high", Kind: kind, Namespace: ns, Name: name, Replicas: replicas,
				TitleZh: "所有副本集中在同一节点", TitleEn: "All replicas on one node",
				DetailZh: fmt.Sprintf("全部 %d 个运行副本都在节点 %s 上，单节点故障仍会导致服务不可用。", totalRunning, onlyNode),
				DetailEn: fmt.Sprintf("All %d running pods sit on node %s; a single node outage brings the service down.", totalRunning, onlyNode),
				Fixable:  true, FixAction: "spread_nodes", FixZh: "添加跨节点拓扑分布", FixEn: "Add node topology spread",
			})
		}

		// 5. Local / RWO storage on multi-replica Deployment.
		if kind == "Deployment" && replicas >= 2 {
			volumes := anyList(dig(wl, "spec", "template", "spec", "volumes"))
			var badVols []string
			for _, rawV := range volumes {
				v := mapOf(rawV)
				if v["hostPath"] != nil {
					badVols = append(badVols, str(v, "name")+" (hostPath)")
				}
				if claim := str(mapOf(v["persistentVolumeClaim"]), "claimName"); claim != "" && rwoPVCs[ns+"/"+claim] {
					badVols = append(badVols, claim+" (ReadWriteOnce)")
				}
			}
			if len(badVols) > 0 {
				report.Items = append(report.Items, AvailabilityFinding{
					Code: AvailLocalStorage, Severity: "high", Kind: kind, Namespace: ns, Name: name, Replicas: replicas,
					TitleZh: "多副本 Deployment 挂载单节点存储", TitleEn: "Multi-replica Deployment with local/RWO volume",
					DetailZh: fmt.Sprintf("挂载了 %s，副本无法跨节点调度且滚动更新可能卡死；建议改为 StatefulSet 或使用 ReadWriteMany 存储。", strings.Join(badVols, ", ")),
					DetailEn: fmt.Sprintf("Mounts %s; replicas cannot spread across nodes and rollouts may deadlock. Prefer StatefulSet or ReadWriteMany.", strings.Join(badVols, ", ")),
					Fixable:  false,
				})
			}
		}
	}

	report.IssueCount = len(report.Items)
	if report.TotalChecks == 0 {
		report.Score = 100
	} else {
		penalty := 0
		for _, item := range report.Items {
			switch item.Severity {
			case "high":
				penalty += 15
			case "medium":
				penalty += 8
			default:
				penalty += 4
			}
		}
		score := 100 - penalty
		if score < 0 {
			score = 0
		}
		report.Score = score
	}

	sevRank := map[string]int{"high": 0, "medium": 1, "low": 2}
	sort.Slice(report.Items, func(i, j int) bool {
		si, sj := sevRank[report.Items[i].Severity], sevRank[report.Items[j].Severity]
		if si != sj {
			return si < sj
		}
		if report.Items[i].Namespace != report.Items[j].Namespace {
			return report.Items[i].Namespace < report.Items[j].Namespace
		}
		return report.Items[i].Name < report.Items[j].Name
	})
	return report
}

func hasMatchingPDB(selectors []map[string]string, podLabels map[string]string) bool {
	if len(podLabels) == 0 {
		return false
	}
	for _, sel := range selectors {
		if len(sel) == 0 {
			continue
		}
		matched := true
		for k, v := range sel {
			if podLabels[k] != v {
				matched = false
				break
			}
		}
		if matched {
			return true
		}
	}
	return false
}

func stringMap(raw any) map[string]string {
	m := mapOf(raw)
	out := make(map[string]string, len(m))
	for k, v := range m {
		if sv, ok := v.(string); ok {
			out[k] = sv
		}
	}
	return out
}

func (s *Service) buildAvailabilityFixObjects(ctx context.Context, user hosts.User, clusterID string, input AvailabilityFixInput) ([]map[string]any, bool, error) {
	kind := strings.TrimSpace(input.Kind)
	if kind != "Deployment" && kind != "StatefulSet" {
		return nil, false, fmt.Errorf("%w: unsupported kind %q", ErrInvalid, kind)
	}
	ns, name := strings.TrimSpace(input.Namespace), strings.TrimSpace(input.Name)
	if ns == "" || name == "" {
		return nil, false, fmt.Errorf("%w: namespace and name are required", ErrInvalid)
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return nil, false, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return nil, false, err
	}
	as := s.Identity(ctx, user)
	resource := "deployments"
	if kind == "StatefulSet" {
		resource = "statefulsets"
	}
	var current map[string]any
	if err := client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + url.PathEscape(ns) + "/" + resource + "/" + url.PathEscape(name), As: as}, &current); err != nil {
		return nil, false, err
	}
	return availabilityFixObjectsForWorkload(current, kind, ns, name, input)
}

func availabilityFixObjectsForWorkload(current map[string]any, kind, ns, name string, input AvailabilityFixInput) ([]map[string]any, bool, error) {
	selector := mapOf(dig(current, "spec", "selector", "matchLabels"))
	if len(selector) == 0 {
		selector = mapOf(dig(current, "spec", "template", "metadata", "labels"))
	}
	switch strings.TrimSpace(input.FixAction) {
	case "scale_two":
		return []map[string]any{{
			"apiVersion": "apps/v1",
			"kind":       kind,
			"metadata":   map[string]any{"name": name, "namespace": ns},
			"spec":       map[string]any{"replicas": 2},
		}}, true, nil

	case "create_pdb":
		if len(selector) == 0 {
			return nil, false, fmt.Errorf("%w: workload has no matchLabels selector for PDB", ErrInvalid)
		}
		return []map[string]any{{
			"apiVersion": "policy/v1",
			"kind":       "PodDisruptionBudget",
			"metadata":   map[string]any{"name": name + "-pdb", "namespace": ns},
			"spec": map[string]any{
				"minAvailable": 1,
				"selector":     map[string]any{"matchLabels": selector},
			},
		}}, false, nil

	case "spread_nodes":
		if len(selector) == 0 {
			return nil, false, fmt.Errorf("%w: workload has no matchLabels selector for topology spread", ErrInvalid)
		}
		return []map[string]any{{
			"apiVersion": "apps/v1",
			"kind":       kind,
			"metadata":   map[string]any{"name": name, "namespace": ns},
			"spec": map[string]any{
				"template": map[string]any{
					"spec": map[string]any{
						"topologySpreadConstraints": []any{
							map[string]any{
								"maxSkew":           1,
								"topologyKey":       "kubernetes.io/hostname",
								"whenUnsatisfiable": "ScheduleAnyway",
								"labelSelector":     map[string]any{"matchLabels": selector},
							},
						},
					},
				},
			},
		}}, true, nil

	case "add_probes":
		containers := anyList(dig(current, "spec", "template", "spec", "containers"))
		if len(containers) == 0 {
			return nil, false, fmt.Errorf("%w: workload has no containers", ErrInvalid)
		}
		var patches []any
		for _, rawC := range containers {
			c := mapOf(rawC)
			cName := str(c, "name")
			if cName == "" || (c["readinessProbe"] != nil && c["livenessProbe"] != nil) {
				continue
			}
			port := input.ProbePort
			if port <= 0 {
				for _, rawP := range anyList(c["ports"]) {
					if p := int(num(mapOf(rawP)["containerPort"])); p > 0 {
						port = p
						break
					}
				}
			}
			if port <= 0 {
				port = 80
			}
			var action map[string]any
			if path := strings.TrimSpace(input.ProbePath); path != "" {
				if !strings.HasPrefix(path, "/") {
					path = "/" + path
				}
				action = map[string]any{"httpGet": map[string]any{"path": path, "port": port}}
			} else {
				action = map[string]any{"tcpSocket": map[string]any{"port": port}}
			}
			patchC := map[string]any{"name": cName}
			if c["readinessProbe"] == nil {
				rp := copyShallow(action)
				rp["initialDelaySeconds"] = 5
				rp["periodSeconds"] = 10
				patchC["readinessProbe"] = rp
			}
			if c["livenessProbe"] == nil {
				lp := copyShallow(action)
				lp["initialDelaySeconds"] = 15
				lp["periodSeconds"] = 20
				patchC["livenessProbe"] = lp
			}
			patches = append(patches, patchC)
		}
		if len(patches) == 0 {
			return nil, false, fmt.Errorf("%w: all containers already have probes", ErrInvalid)
		}
		return []map[string]any{{
			"apiVersion": "apps/v1",
			"kind":       kind,
			"metadata":   map[string]any{"name": name, "namespace": ns},
			"spec": map[string]any{
				"template": map[string]any{
					"spec": map[string]any{"containers": patches},
				},
			},
		}}, true, nil

	default:
		return nil, false, fmt.Errorf("%w: unknown availability fix %q", ErrInvalid, input.FixAction)
	}
}

func copyShallow(in map[string]any) map[string]any {
	out := make(map[string]any, len(in)+2)
	for k, v := range in {
		out[k] = v
	}
	return out
}

// PlanAvailabilityFix previews one availability hardening fix.
func (s *Service) PlanAvailabilityFix(ctx context.Context, user hosts.User, clusterID string, input AvailabilityFixInput) (Plan, []map[string]any, error) {
	objects, _, err := s.buildAvailabilityFixObjects(ctx, user, clusterID, input)
	if err != nil {
		return Plan{}, nil, err
	}
	plan, err := s.Plan(ctx, user, clusterID, objects)
	return plan, objects, err
}

// ApplyAvailabilityFix applies a confirmed availability hardening fix.
func (s *Service) ApplyAvailabilityFix(ctx context.Context, user hosts.User, clusterID string, input AvailabilityFixInput) ([]Result, error) {
	objects, merge, err := s.buildAvailabilityFixObjects(ctx, user, clusterID, input)
	if err != nil {
		return nil, err
	}
	return s.Apply(ctx, user, clusterID, ApplyInput{
		Objects:   objects,
		Digest:    input.Digest,
		Confirmed: input.Confirmed,
		TakeOver:  input.TakeOver,
		Action:    "k8s.availability.fix." + strings.TrimSpace(input.FixAction),
		Merge:     merge,
	})
}
