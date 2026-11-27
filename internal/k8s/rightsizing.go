package k8s

import (
	"context"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Resource right-sizing (design KB1): compares each workload container's
// configured CPU/memory requests & limits against its actual 7-day P95 usage
// (from Prometheus, or live metrics-server when Prometheus is not installed)
// and generates a safe Strategic Merge Patch through Plan -> Apply.

type RightSizingReport struct {
	ClusterID           string                      `json:"clusterId"`
	Namespace           string                      `json:"namespace,omitempty"`
	Source              string                      `json:"source"` // prometheus-7d | metrics-api | none
	GeneratedAt         time.Time                   `json:"generatedAt"`
	Items               []RightSizingRecommendation `json:"items"`
	Overprovisioned     int                         `json:"overprovisioned"`
	Underprovisioned    int                         `json:"underprovisioned"`
	Idle                int                         `json:"idle"`
	Optimal             int                         `json:"optimal"`
	SavingsCPUMilli     int64                       `json:"savingsCpuMilli"`
	SavingsMemoryBytes  int64                       `json:"savingsMemoryBytes"`
	NoteZh              string                      `json:"noteZh,omitempty"`
	NoteEn              string                      `json:"noteEn,omitempty"`
}

type RightSizingRecommendation struct {
	Kind                   string `json:"kind"` // Deployment | StatefulSet | DaemonSet
	Namespace              string `json:"namespace"`
	Name                   string `json:"name"`
	Container              string `json:"container"`
	Replicas               int    `json:"replicas"`
	Status                 string `json:"status"` // overprovisioned | underprovisioned | idle | optimal
	CurrentCPURequest      string `json:"currentCpuRequest,omitempty"`
	CurrentCPULimit        string `json:"currentCpuLimit,omitempty"`
	CurrentMemoryRequest   string `json:"currentMemoryRequest,omitempty"`
	CurrentMemoryLimit     string `json:"currentMemoryLimit,omitempty"`
	P95CPUMilli            int64  `json:"p95CpuMilli"`
	P95MemoryBytes         int64  `json:"p95MemoryBytes"`
	RecommendedCPURequest  string `json:"recommendedCpuRequest"`
	RecommendedCPULimit    string `json:"recommendedCpuLimit"`
	RecommendedMemRequest  string `json:"recommendedMemoryRequest"`
	RecommendedMemLimit    string `json:"recommendedMemoryLimit"`
	SavingsCPUMilli        int64  `json:"savingsCpuMilli"`
	SavingsMemoryBytes     int64  `json:"savingsMemoryBytes"`
	ReasonZh               string `json:"reasonZh"`
	ReasonEn               string `json:"reasonEn"`
}

type RightSizingApplyInput struct {
	Kind          string   `json:"kind"`
	Namespace     string   `json:"namespace"`
	Name          string   `json:"name"`
	Container     string   `json:"container"`
	CPURequest    string   `json:"cpuRequest"`
	CPULimit      string   `json:"cpuLimit"`
	MemoryRequest string   `json:"memoryRequest"`
	MemoryLimit   string   `json:"memoryLimit"`
	Digest        string   `json:"digest,omitempty"`
	Confirmed     []string `json:"confirmed,omitempty"`
	TakeOver      bool     `json:"takeOver,omitempty"`
}

type containerUsageSample struct {
	cpuMilli    int64
	memoryBytes int64
	hasCPU      bool
	hasMemory   bool
}

// ResourceRecommendations analyzes workload resource utilization in a cluster.
func (s *Service) ResourceRecommendations(ctx context.Context, user hosts.User, clusterID, namespace string) (RightSizingReport, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return RightSizingReport{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return RightSizingReport{}, err
	}
	as := s.Identity(ctx, user)
	namespace = strings.TrimSpace(namespace)

	// 1. Gather workloads (Deployments, StatefulSets, DaemonSets) and Pods.
	var deployments, statefulSets, daemonSets, pods list
	var depErr, stsErr, dsErr error
	q := url.Values{"limit": {"500"}}
	pathFor := func(base, resource string) string {
		if namespace != "" {
			return base + "/namespaces/" + url.PathEscape(namespace) + "/" + resource
		}
		return base + "/" + resource
	}
	concurrently(
		func() { depErr = client.Do(ctx, Request{Path: pathFor("/apis/apps/v1", "deployments"), Query: q, As: as}, &deployments) },
		func() { stsErr = client.Do(ctx, Request{Path: pathFor("/apis/apps/v1", "statefulsets"), Query: q, As: as}, &statefulSets) },
		func() { dsErr = client.Do(ctx, Request{Path: pathFor("/apis/apps/v1", "daemonsets"), Query: q, As: as}, &daemonSets) },
		func() { _ = client.Do(ctx, Request{Path: pathFor("/api/v1", "pods"), Query: q, As: as}, &pods) },
	)
	if depErr != nil && stsErr != nil && dsErr != nil {
		return RightSizingReport{}, depErr
	}

	// Map pod name -> workload key ("Kind/namespace/name")
	podOwner := mapPodOwners(pods.Items)

	// 2. Collect usage metrics: prefer Prometheus 7-day P95, fallback to metrics.k8s.io.
	usage, source := s.collectRightSizingUsage(ctx, client, cluster, as, namespace, podOwner)

	// 3. Build recommendations.
	var workloads []map[string]any
	for _, item := range deployments.Items {
		item["_kind"] = "Deployment"
		workloads = append(workloads, item)
	}
	for _, item := range statefulSets.Items {
		item["_kind"] = "StatefulSet"
		workloads = append(workloads, item)
	}
	for _, item := range daemonSets.Items {
		item["_kind"] = "DaemonSet"
		workloads = append(workloads, item)
	}

	report := buildRightSizingReport(cluster.ID, namespace, source, workloads, usage, s.now())
	return report, nil
}

func (s *Service) collectRightSizingUsage(ctx context.Context, client *Client, cluster Cluster, as *Identity, namespace string, podOwner map[string]string) (map[string]containerUsageSample, string) {
	out := map[string]containerUsageSample{}
	config, err := s.Store.monitorConfig(ctx, cluster.ID)
	if err == nil && config.Mode != "" {
		queryCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
		defer cancel()
		nsFilter := `container!="",container!="POD"`
		if namespace != "" {
			nsFilter = fmt.Sprintf(`namespace=%q,%s`, namespace, nsFilter)
		}
		cpuExpr := fmt.Sprintf(`quantile_over_time(0.95, sum by (namespace, pod, container) (rate(container_cpu_usage_seconds_total{%s}[5m]))[7d:30m])`, nsFilter)
		memExpr := fmt.Sprintf(`quantile_over_time(0.95, container_memory_working_set_bytes{%s}[7d:30m])`, nsFilter)
		var cpuSamples, memSamples []Sample
		var cpuErr, memErr error
		concurrently(
			func() { cpuSamples, cpuErr = s.promQuery(queryCtx, client, config, cpuExpr, time.Time{}) },
			func() { memSamples, memErr = s.promQuery(queryCtx, client, config, memExpr, time.Time{}) },
		)
		if (cpuErr == nil && len(cpuSamples) > 0) || (memErr == nil && len(memSamples) > 0) {
			for _, sample := range cpuSamples {
				ns := sample.Labels["namespace"]
				pod := sample.Labels["pod"]
				container := sample.Labels["container"]
				owner := podOwner[ns+"/"+pod]
				if owner == "" || container == "" {
					continue
				}
				key := owner + "/" + container
				cur := out[key]
				milli := int64(math.Round(sample.Value * 1000))
				if sample.Value > 0 && milli == 0 {
					milli = 1
				}
				if milli > cur.cpuMilli {
					cur.cpuMilli = milli
				}
				cur.hasCPU = true
				out[key] = cur
			}
			for _, sample := range memSamples {
				ns := sample.Labels["namespace"]
				pod := sample.Labels["pod"]
				container := sample.Labels["container"]
				owner := podOwner[ns+"/"+pod]
				if owner == "" || container == "" {
					continue
				}
				key := owner + "/" + container
				cur := out[key]
				bytes := int64(math.Round(sample.Value))
				if bytes > cur.memoryBytes {
					cur.memoryBytes = bytes
				}
				cur.hasMemory = true
				out[key] = cur
			}
			if cpuErr == nil && len(cpuSamples) > 0 {
				return out, "prometheus-7d"
			}
			// Prometheus returned memory but no CPU samples; fall through to
			// metrics-server so CPU P95 is not silently left at 0m.
		}
	}

	// Fallback: live metrics-server API.
	metricsPath := "/apis/metrics.k8s.io/v1beta1/pods"
	if namespace != "" {
		metricsPath = "/apis/metrics.k8s.io/v1beta1/namespaces/" + url.PathEscape(namespace) + "/pods"
	}
	var podMetrics list
	if err := client.Do(ctx, Request{Path: metricsPath, As: as}, &podMetrics); err == nil && len(podMetrics.Items) > 0 {
		for _, item := range podMetrics.Items {
			ns := str(mapOf(item["metadata"]), "namespace")
			pod := str(mapOf(item["metadata"]), "name")
			owner := podOwner[ns+"/"+pod]
			if owner == "" {
				continue
			}
			for _, rawC := range anyList(item["containers"]) {
				c := mapOf(rawC)
				name := str(c, "name")
				u := mapOf(c["usage"])
				if name == "" {
					continue
				}
				key := owner + "/" + name
				cur := out[key]
				if cpu := parseCPUMilli(str(u, "cpu")); cpu >= 0 {
					if cpu > cur.cpuMilli {
						cur.cpuMilli = cpu
					}
					cur.hasCPU = true
				}
				if !cur.hasMemory {
					if mem := parseMemoryBytes(str(u, "memory")); mem >= 0 {
						if mem > cur.memoryBytes {
							cur.memoryBytes = mem
						}
						cur.hasMemory = true
					}
				}
				out[key] = cur
			}
		}
		return out, "metrics-api"
	}
	if len(out) > 0 {
		return out, "prometheus-7d"
	}
	return out, "none"
}

func mapPodOwners(pods []map[string]any) map[string]string {
	out := map[string]string{}
	for _, pod := range pods {
		meta := mapOf(pod["metadata"])
		ns, name := str(meta, "namespace"), str(meta, "name")
		if ns == "" || name == "" {
			continue
		}
		kind, ownerName, _ := controllerOf(pod)
		if kind == "ReplicaSet" {
			// Standard Deployment ReplicaSet names end with "-<pod-template-hash>".
			if idx := strings.LastIndex(ownerName, "-"); idx > 0 {
				kind = "Deployment"
				ownerName = ownerName[:idx]
			}
		}
		if kind == "Deployment" || kind == "StatefulSet" || kind == "DaemonSet" {
			out[ns+"/"+name] = kind + "/" + ns + "/" + ownerName
		}
	}
	return out
}

func buildRightSizingReport(clusterID, namespace, source string, workloads []map[string]any, usage map[string]containerUsageSample, now time.Time) RightSizingReport {
	report := RightSizingReport{
		ClusterID:   clusterID,
		Namespace:   namespace,
		Source:      source,
		GeneratedAt: now,
		Items:       []RightSizingRecommendation{},
	}
	if source == "none" {
		report.NoteZh = "集群尚未安装 Prometheus 或 Metrics Server，当前仅根据配置检查缺失的资源请求；安装监控后可按 7 天 P95 实际用量生成精准建议。"
		report.NoteEn = "Neither Prometheus nor Metrics Server is available; showing missing-request checks only. Install monitoring for 7-day P95 recommendations."
	} else if source == "metrics-api" {
		report.NoteZh = "当前使用实时 Metrics Server 快照生成建议；部署集群监控（Prometheus）后将自动切换为 7 天 P95 统计。"
		report.NoteEn = "Using live Metrics Server snapshots; deploy cluster monitoring (Prometheus) for 7-day P95 recommendations."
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
		containers := anyList(dig(wl, "spec", "template", "spec", "containers"))
		for _, rawC := range containers {
			c := mapOf(rawC)
			cName := str(c, "name")
			if cName == "" {
				continue
			}
			res := mapOf(c["resources"])
			req := mapOf(res["requests"])
			lim := mapOf(res["limits"])
			curCPUReqStr, curCPULimStr := str(req, "cpu"), str(lim, "cpu")
			curMemReqStr, curMemLimStr := str(req, "memory"), str(lim, "memory")
			curCPUReq := parseCPUMilli(curCPUReqStr)
			curMemReq := parseMemoryBytes(curMemReqStr)

			sample := usage[kind+"/"+ns+"/"+name+"/"+cName]
			rec := computeContainerRecommendation(kind, ns, name, cName, replicas, curCPUReqStr, curCPULimStr, curMemReqStr, curMemLimStr, curCPUReq, curMemReq, sample)
			report.Items = append(report.Items, rec)
			switch rec.Status {
			case "overprovisioned":
				report.Overprovisioned++
			case "underprovisioned":
				report.Underprovisioned++
			case "idle":
				report.Idle++
			default:
				report.Optimal++
			}
			if rec.SavingsCPUMilli > 0 {
				report.SavingsCPUMilli += rec.SavingsCPUMilli
			}
			if rec.SavingsMemoryBytes > 0 {
				report.SavingsMemoryBytes += rec.SavingsMemoryBytes
			}
		}
	}

	statusRank := map[string]int{"underprovisioned": 0, "idle": 1, "overprovisioned": 2, "optimal": 3}
	sort.Slice(report.Items, func(i, j int) bool {
		ri, rj := statusRank[report.Items[i].Status], statusRank[report.Items[j].Status]
		if ri != rj {
			return ri < rj
		}
		if report.Items[i].Namespace != report.Items[j].Namespace {
			return report.Items[i].Namespace < report.Items[j].Namespace
		}
		return report.Items[i].Name < report.Items[j].Name
	})
	return report
}

func computeContainerRecommendation(
	kind, ns, name, container string,
	replicas int,
	curCPUReqStr, curCPULimStr, curMemReqStr, curMemLimStr string,
	curCPUReq, curMemReq int64,
	sample containerUsageSample,
) RightSizingRecommendation {
	rec := RightSizingRecommendation{
		Kind:                 kind,
		Namespace:            ns,
		Name:                 name,
		Container:            container,
		Replicas:             replicas,
		CurrentCPURequest:    curCPUReqStr,
		CurrentCPULimit:      curCPULimStr,
		CurrentMemoryRequest: curMemReqStr,
		CurrentMemoryLimit:   curMemLimStr,
		P95CPUMilli:          sample.cpuMilli,
		P95MemoryBytes:       sample.memoryBytes,
	}

	// Calculate recommended CPU and Memory based on P95 + headroom (CPU x1.3, Mem x1.2).
	recCPUReq := int64(50)
	recCPULim := int64(200)
	if sample.hasCPU {
		recCPUReq = max64(20, ceilStep(int64(math.Ceil(float64(sample.cpuMilli)*1.3)), 10))
		recCPULim = max64(recCPUReq*2, ceilStep(int64(math.Ceil(float64(sample.cpuMilli)*2.5)), 50))
		if recCPULim < 100 {
			recCPULim = 100
		}
	} else if curCPUReq > 0 {
		recCPUReq = curCPUReq
		recCPULim = max64(curCPUReq*2, 100)
	}

	const mib = int64(1 << 20)
	recMemReq := 64 * mib
	recMemLim := 128 * mib
	if sample.hasMemory {
		recMemReq = max64(32*mib, ceilStep(int64(math.Ceil(float64(sample.memoryBytes)*1.2)), 16*mib))
		recMemLim = max64(recMemReq+32*mib, ceilStep(int64(math.Ceil(float64(sample.memoryBytes)*1.8)), 32*mib))
	} else if curMemReq > 0 {
		recMemReq = curMemReq
		recMemLim = max64(curMemReq*2, 64*mib)
	}

	rec.RecommendedCPURequest = formatCPUMilli(recCPUReq)
	rec.RecommendedCPULimit = formatCPUMilli(recCPULim)
	rec.RecommendedMemRequest = formatMemoryMi(recMemReq)
	rec.RecommendedMemLimit = formatMemoryMi(recMemLim)

	effReplicas := int64(max(1, replicas))
	if curCPUReq > recCPUReq {
		rec.SavingsCPUMilli = (curCPUReq - recCPUReq) * effReplicas
	}
	if curMemReq > recMemReq {
		rec.SavingsMemoryBytes = (curMemReq - recMemReq) * effReplicas
	}

	switch {
	case curCPUReq <= 0 || curMemReq <= 0:
		rec.Status = "underprovisioned"
		rec.ReasonZh = "未设置完整的 CPU 或内存 Request，调度器无法准确评估容量"
		rec.ReasonEn = "Missing CPU or memory request; scheduler cannot size capacity accurately"
	case sample.hasCPU && sample.cpuMilli < 5 && curCPUReq >= 100 && (!sample.hasMemory || sample.memoryBytes < 64*mib):
		rec.Status = "idle"
		rec.ReasonZh = fmt.Sprintf("长期近乎闲置（P95 CPU %dm，当前请求 %s）", sample.cpuMilli, curCPUReqStr)
		rec.ReasonEn = fmt.Sprintf("Nearly idle (P95 CPU %dm vs requested %s)", sample.cpuMilli, curCPUReqStr)
	case (sample.hasCPU && float64(sample.cpuMilli) > float64(curCPUReq)*0.85) || (sample.hasMemory && float64(sample.memoryBytes) > float64(curMemReq)*0.85):
		rec.Status = "underprovisioned"
		rec.ReasonZh = "实际 P95 用量接近或超过当前 Request，存在限流或 OOM 风险"
		rec.ReasonEn = "P95 usage is close to or above current request; risk of throttling or OOM"
	case (sample.hasCPU && curCPUReq >= 100 && curCPUReq > recCPUReq*2) || (sample.hasMemory && curMemReq >= 128*mib && curMemReq > recMemReq*2):
		rec.Status = "overprovisioned"
		rec.ReasonZh = fmt.Sprintf("明显超配（请求远高于 P95 用量，可回收 %dm CPU / %s 内存）", rec.SavingsCPUMilli, formatMemoryMi(rec.SavingsMemoryBytes))
		rec.ReasonEn = fmt.Sprintf("Significantly overprovisioned (can reclaim %dm CPU / %s memory)", rec.SavingsCPUMilli, formatMemoryMi(rec.SavingsMemoryBytes))
	default:
		rec.Status = "optimal"
		rec.ReasonZh = "当前资源配置与实际用量基本匹配"
		rec.ReasonEn = "Current resource requests match observed usage"
	}
	return rec
}

func rightSizingPatchObject(input RightSizingApplyInput) (map[string]any, error) {
	kind := strings.TrimSpace(input.Kind)
	if kind != "Deployment" && kind != "StatefulSet" && kind != "DaemonSet" {
		return nil, fmt.Errorf("%w: unsupported workload kind %q", ErrInvalid, kind)
	}
	ns, name, container := strings.TrimSpace(input.Namespace), strings.TrimSpace(input.Name), strings.TrimSpace(input.Container)
	if ns == "" || name == "" || container == "" {
		return nil, fmt.Errorf("%w: namespace, name and container are required", ErrInvalid)
	}
	requests := map[string]any{}
	limits := map[string]any{}
	if v := strings.TrimSpace(input.CPURequest); v != "" {
		if parseCPUMilli(v) <= 0 {
			return nil, fmt.Errorf("%w: invalid cpuRequest %q", ErrInvalid, v)
		}
		requests["cpu"] = v
	}
	if v := strings.TrimSpace(input.MemoryRequest); v != "" {
		if parseMemoryBytes(v) <= 0 {
			return nil, fmt.Errorf("%w: invalid memoryRequest %q", ErrInvalid, v)
		}
		requests["memory"] = v
	}
	if v := strings.TrimSpace(input.CPULimit); v != "" {
		if parseCPUMilli(v) <= 0 {
			return nil, fmt.Errorf("%w: invalid cpuLimit %q", ErrInvalid, v)
		}
		limits["cpu"] = v
	}
	if v := strings.TrimSpace(input.MemoryLimit); v != "" {
		if parseMemoryBytes(v) <= 0 {
			return nil, fmt.Errorf("%w: invalid memoryLimit %q", ErrInvalid, v)
		}
		limits["memory"] = v
	}
	if len(requests) == 0 && len(limits) == 0 {
		return nil, fmt.Errorf("%w: at least one resource value is required", ErrInvalid)
	}
	resources := map[string]any{}
	if len(requests) > 0 {
		resources["requests"] = requests
	}
	if len(limits) > 0 {
		resources["limits"] = limits
	}
	return map[string]any{
		"apiVersion": "apps/v1",
		"kind":       kind,
		"metadata":   map[string]any{"name": name, "namespace": ns},
		"spec": map[string]any{
			"template": map[string]any{
				"spec": map[string]any{
					"containers": []any{
						map[string]any{"name": container, "resources": resources},
					},
				},
			},
		},
	}, nil
}

// PlanRightSizing previews applying a resource recommendation through the
// standard Plan -> Apply pipeline.
func (s *Service) PlanRightSizing(ctx context.Context, user hosts.User, clusterID string, input RightSizingApplyInput) (Plan, []map[string]any, error) {
	obj, err := rightSizingPatchObject(input)
	if err != nil {
		return Plan{}, nil, err
	}
	objects := []map[string]any{obj}
	plan, err := s.Plan(ctx, user, clusterID, objects)
	return plan, objects, err
}

// ApplyRightSizing applies a confirmed resource recommendation via Strategic Merge Patch.
func (s *Service) ApplyRightSizing(ctx context.Context, user hosts.User, clusterID string, input RightSizingApplyInput) ([]Result, error) {
	obj, err := rightSizingPatchObject(input)
	if err != nil {
		return nil, err
	}
	return s.Apply(ctx, user, clusterID, ApplyInput{
		Objects:   []map[string]any{obj},
		Digest:    input.Digest,
		Confirmed: input.Confirmed,
		TakeOver:  input.TakeOver,
		Action:    "k8s.rightsizing.apply",
		Merge:     true,
	})
}

func workloadReplicas(wl map[string]any, kind string) int {
	if kind == "DaemonSet" {
		if n := int(num(dig(wl, "status", "desiredNumberScheduled"))); n > 0 {
			return n
		}
		return 1
	}
	if raw := dig(wl, "spec", "replicas"); raw != nil {
		return int(num(raw))
	}
	return 1
}

func isSystemNamespace(ns string) bool {
	return ns == "kube-system" || ns == "kube-public" || ns == "kube-node-lease" || ns == "server-panel-system" || ns == "server-panel-build"
}

func parseCPUMilli(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	switch {
	case strings.HasSuffix(raw, "n"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(raw, "n"), 64)
		if err != nil {
			return -1
		}
		return int64(math.Round(v / 1e6))
	case strings.HasSuffix(raw, "u"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(raw, "u"), 64)
		if err != nil {
			return -1
		}
		return int64(math.Round(v / 1e3))
	case strings.HasSuffix(raw, "m"):
		v, err := strconv.ParseFloat(strings.TrimSuffix(raw, "m"), 64)
		if err != nil {
			return -1
		}
		return int64(math.Round(v))
	default:
		v, err := strconv.ParseFloat(raw, 64)
		if err != nil {
			return -1
		}
		return int64(math.Round(v * 1000))
	}
}

func parseMemoryBytes(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}
	suffixes := []struct {
		suffix string
		mult   float64
	}{
		{"Ki", 1024}, {"Mi", 1024 * 1024}, {"Gi", 1024 * 1024 * 1024}, {"Ti", 1024 * 1024 * 1024 * 1024},
		{"K", 1e3}, {"M", 1e6}, {"G", 1e9}, {"T", 1e12},
		{"k", 1e3},
	}
	for _, s := range suffixes {
		if strings.HasSuffix(raw, s.suffix) {
			v, err := strconv.ParseFloat(strings.TrimSuffix(raw, s.suffix), 64)
			if err != nil {
				return -1
			}
			return int64(math.Round(v * s.mult))
		}
	}
	v, err := strconv.ParseFloat(raw, 64)
	if err != nil {
		return -1
	}
	return int64(math.Round(v))
}

func formatCPUMilli(m int64) string {
	if m <= 0 {
		return "0m"
	}
	if m%1000 == 0 {
		return strconv.FormatInt(m/1000, 10)
	}
	return strconv.FormatInt(m, 10) + "m"
}

func formatMemoryMi(bytes int64) string {
	const mib = int64(1 << 20)
	if bytes <= 0 {
		return "0Mi"
	}
	mi := (bytes + mib - 1) / mib
	if mi >= 1024 && mi%1024 == 0 {
		return strconv.FormatInt(mi/1024, 10) + "Gi"
	}
	return strconv.FormatInt(mi, 10) + "Mi"
}

func ceilStep(v, step int64) int64 {
	if step <= 0 {
		return v
	}
	return ((v + step - 1) / step) * step
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
