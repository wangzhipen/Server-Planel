package k8s

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Node is one node as the overview shows it.
type Node struct {
	Name           string   `json:"name"`
	Ready          bool     `json:"ready"`
	Unschedulable  bool     `json:"unschedulable"`
	Roles          []string `json:"roles"`
	InternalIP     string   `json:"internalIp,omitempty"`
	KubeletVersion string   `json:"kubeletVersion"`
	OSImage        string   `json:"osImage"`
	Runtime        string   `json:"runtime"`
	CPU            string   `json:"cpu"`    // allocatable
	Memory         string   `json:"memory"` // allocatable
	Pods           string   `json:"pods"`   // allocatable pod slots
	CPUUsage       string   `json:"cpuUsage,omitempty"`
	MemoryUsage    string   `json:"memoryUsage,omitempty"`
	Pressure       []string `json:"pressure,omitempty"`
}

// StorageClass is a storage type and what it can do.
type StorageClass struct {
	Name          string `json:"name"`
	Provisioner   string `json:"provisioner"`
	Default       bool   `json:"default"`
	Expandable    bool   `json:"expandable"`
	ReclaimPolicy string `json:"reclaimPolicy"`
	BindingMode   string `json:"bindingMode"`
}

// Capabilities decide which features the UI offers for a cluster.
type Capabilities struct {
	Metrics         bool           `json:"metrics"`
	CertManager     bool           `json:"certManager"`
	Prometheus      string         `json:"prometheus,omitempty"` // namespace/name of a running Prometheus
	IngressClasses  []string       `json:"ingressClasses"`
	StorageClasses  []StorageClass `json:"storageClasses"`
	DefaultStorage  string         `json:"defaultStorage,omitempty"`
	PodSecurity     []string       `json:"podSecurity,omitempty"` // namespaces with an enforce level
	GatewayAPI      bool           `json:"gatewayApi"`
	EphemeralDebug  bool           `json:"ephemeralDebug"`
	ServerSideApply bool           `json:"serverSideApply"`
}

// Counts summarise workloads.
type Counts struct {
	Namespaces  int            `json:"namespaces"`
	Pods        map[string]int `json:"pods"` // by phase, plus "notReady" and "restarting"
	Deployments [2]int         `json:"deployments"`
	StatefulSet [2]int         `json:"statefulSets"`
	DaemonSets  [2]int         `json:"daemonSets"`
	Services    int            `json:"services"`
	Claims      map[string]int `json:"claims"` // PVCs by phase
	Volumes     int            `json:"volumes"`
}

// Overview is the cluster home page.
type Overview struct {
	Cluster      Cluster          `json:"cluster"`
	Nodes        []Node           `json:"nodes"`
	Counts       Counts           `json:"counts"`
	Capabilities Capabilities     `json:"capabilities"`
	Warnings     []map[string]any `json:"warnings"`
	// Problems are the pods that are not running as they should, each with
	// the diagnosed cause, so an unavailable workload explains itself.
	Problems []Problem `json:"problems"`
	Errors   []string  `json:"errors,omitempty"`
}

// Problem is one unhealthy pod and why.
type Problem struct {
	Namespace string      `json:"namespace"`
	Pod       string      `json:"pod"`
	Owner     string      `json:"owner,omitempty"` // Kind/name of the workload
	Phase     string      `json:"phase"`
	Reason    string      `json:"reason,omitempty"`
	Message   string      `json:"message,omitempty"`
	Diagnoses []Diagnosis `json:"diagnoses"`
}

const maxProblems = 30

// podProblems diagnoses every pod that is pending, failed, waiting or not
// ready, using the warning events about it.
func podProblems(pods, events []map[string]any) []Problem {
	byPod := map[string][]map[string]any{}
	for _, event := range events {
		key := str(event, "involvedObject", "namespace") + "/" + str(event, "involvedObject", "name")
		byPod[key] = append(byPod[key], event)
	}
	out := []Problem{}
	for _, pod := range pods {
		phase := str(pod, "status", "phase")
		if phase == "Succeeded" {
			continue
		}
		reason, message := str(pod, "status", "reason"), str(pod, "status", "message")
		healthy := phase == "Running"
		statuses, _ := dig(pod, "status", "containerStatuses").([]any)
		if len(statuses) == 0 && phase == "Running" {
			healthy = false
		}
		for _, item := range statuses {
			status, _ := item.(map[string]any)
			if on, _ := status["ready"].(bool); !on {
				healthy = false
			}
			if waiting := str(status, "state", "waiting", "reason"); waiting != "" && reason == "" {
				reason, message = waiting, str(status, "state", "waiting", "message")
			}
		}
		if healthy {
			continue
		}
		namespace, name := str(pod, "metadata", "namespace"), str(pod, "metadata", "name")
		if reason == "" {
			conditions, _ := dig(pod, "status", "conditions").([]any)
			for _, entry := range conditions {
				condition, _ := entry.(map[string]any)
				if str(condition, "status") == "False" && str(condition, "reason") != "" {
					reason, message = str(condition, "reason"), str(condition, "message")
					break
				}
			}
		}
		problem := Problem{Namespace: namespace, Pod: name, Phase: phase, Reason: reason, Message: clipText(message, 300), Diagnoses: Diagnose(map[string]any{}, []map[string]any{pod}, byPod[namespace+"/"+name])}
		if owners, _ := dig(pod, "metadata", "ownerReferences").([]any); len(owners) > 0 {
			owner, _ := owners[0].(map[string]any)
			problem.Owner = str(owner, "kind") + "/" + str(owner, "name")
		}
		if len(problem.Diagnoses) > 2 {
			problem.Diagnoses = problem.Diagnoses[:2]
		}
		out = append(out, problem)
	}
	// Errors first, then by namespace so system components group together.
	sort.SliceStable(out, func(i, j int) bool {
		ei, ej := len(out[i].Diagnoses) > 0 && out[i].Diagnoses[0].Severity == "error", len(out[j].Diagnoses) > 0 && out[j].Diagnoses[0].Severity == "error"
		if ei != ej {
			return ei
		}
		return out[i].Namespace+"/"+out[i].Pod < out[j].Namespace+"/"+out[j].Pod
	})
	out = append(addonProblems(events), out...)
	if len(out) > maxProblems {
		out = out[:maxProblems]
	}
	return out
}

// addonProblems reports K3s packaged components (metrics-server, coredns,
// traefik...) whose manifest K3s cannot apply any more: the running copy
// stays on the old version and the warning repeats every few seconds.
func addonProblems(events []map[string]any) []Problem {
	out := []Problem{}
	seen := map[string]bool{}
	for _, event := range events {
		if str(event, "reason") != "ApplyManifestFailed" || str(event, "involvedObject", "kind") != "Addon" {
			continue
		}
		// K3s retries every few seconds while it fails; an event that stopped
		// repeating means the component was fixed (events linger an hour).
		if last, err := time.Parse(time.RFC3339, firstText(str(event, "lastTimestamp"), str(event, "series", "lastObservedTime"), str(event, "eventTime"))); err == nil && time.Since(last) > 10*time.Minute {
			continue
		}
		name := strings.TrimSuffix(str(event, "involvedObject", "name"), "-deployment")
		if seen[name] {
			continue
		}
		seen[name] = true
		message := str(event, "message")
		d := Diagnosis{Code: "ADDON_APPLY", Severity: "warning", Subject: name, Detail: clipText(message, 400),
			Zh: "K3s 无法更新内置组件 " + name + "（通常在升级 K3s 后出现），旧版本仍在运行", En: "K3s cannot update its packaged component " + name + " (usually after a K3s upgrade); the old version keeps running",
			FixZh: "到「负载 › kube-system」打开 " + name + " 并删除（kube-system 默认只读，管理员按提示临时解锁），K3s 会在一分钟内按新版本重建（期间该组件短暂不可用）", FixEn: "delete the " + name + " deployment in kube-system (an administrator unlocks the read-only namespace first); K3s recreates it from the new manifest within a minute"}
		if strings.Contains(message, "Duplicate value") {
			d.Zh = "K3s 升级后无法更新内置组件 " + name + "：新旧版本的端口定义冲突（重复的端口名）"
			d.En = "after a K3s upgrade, " + name + " cannot be updated: old and new port definitions clash (duplicate port name)"
		}
		out = append(out, Problem{Namespace: "kube-system", Pod: name, Owner: "Addon/" + str(event, "involvedObject", "name"), Phase: "Running", Reason: "ApplyManifestFailed", Diagnoses: []Diagnosis{d}})
	}
	return out
}

func clipText(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit]) + "…"
	}
	return text
}

type list struct {
	Items []map[string]any `json:"items"`
}

// Overview reads the cluster summary as the user. Parts the user may not
// read are reported in Errors instead of failing the whole page.
func (s *Service) Overview(ctx context.Context, user hosts.User, clusterID string) (Overview, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Overview{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return Overview{}, err
	}
	as := s.Identity(ctx, user)
	out := Overview{Cluster: cluster, Nodes: []Node{}, Warnings: []map[string]any{}, Counts: Counts{Pods: map[string]int{}, Claims: map[string]int{}}}
	var mu sync.Mutex
	var wg sync.WaitGroup
	results := map[string]list{}
	fetch := func(key, path string, query url.Values) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var l list
			err := client.Do(ctx, Request{Path: path, Query: query, As: as}, &l)
			mu.Lock()
			defer mu.Unlock()
			if err != nil {
				if key != "metrics" {
					out.Errors = append(out.Errors, key+": "+translate(err).Error())
				}
				return
			}
			results[key] = l
		}()
	}
	limit := url.Values{"limit": {"2000"}}
	path := func(name string) string { r, _ := LookupResource(name); return r.Path("", "") }
	fetch("nodes", path("nodes"), nil)
	fetch("namespaces", path("namespaces"), nil)
	fetch("pods", path("pods"), limit)
	fetch("deployments", path("deployments"), limit)
	fetch("statefulsets", path("statefulsets"), limit)
	fetch("daemonsets", path("daemonsets"), limit)
	fetch("services", path("services"), limit)
	fetch("persistentvolumeclaims", path("persistentvolumeclaims"), limit)
	fetch("persistentvolumes", path("persistentvolumes"), limit)
	fetch("storageclasses", path("storageclasses"), nil)
	fetch("ingressclasses", path("ingressclasses"), nil)
	fetch("warnings", path("events"), url.Values{"fieldSelector": {"type=Warning"}, "limit": {"200"}})
	fetch("metrics", "/apis/metrics.k8s.io/v1beta1/nodes", nil)
	var groups struct {
		Groups []struct {
			Name string `json:"name"`
		} `json:"groups"`
	}
	groupsErr := client.Do(ctx, Request{Path: "/apis"}, &groups)
	wg.Wait()

	usage := map[string][2]string{}
	for _, item := range results["metrics"].Items {
		usage[str(item, "metadata", "name")] = [2]string{str(item, "usage", "cpu"), str(item, "usage", "memory")}
	}
	for _, item := range results["nodes"].Items {
		out.Nodes = append(out.Nodes, nodeOf(item, usage))
	}
	out.Counts.Namespaces = len(results["namespaces"].Items)
	for _, item := range results["namespaces"].Items {
		if level := str(item, "metadata", "labels", "pod-security.kubernetes.io/enforce"); level != "" {
			out.Capabilities.PodSecurity = append(out.Capabilities.PodSecurity, str(item, "metadata", "name")+"="+level)
		}
	}
	for _, pod := range results["pods"].Items {
		phase := str(pod, "status", "phase")
		out.Counts.Pods[phase]++
		statuses, _ := dig(pod, "status", "containerStatuses").([]any)
		ready := len(statuses) > 0
		for _, item := range statuses {
			status, _ := item.(map[string]any)
			if on, _ := status["ready"].(bool); !on {
				ready = false
			}
			if reason := str(status, "state", "waiting", "reason"); reason == "CrashLoopBackOff" {
				out.Counts.Pods["restarting"]++
			}
		}
		if phase == "Running" && !ready {
			out.Counts.Pods["notReady"]++
		}
	}
	readiness := func(items []map[string]any, desired, ready []string) [2]int {
		var counts [2]int
		for _, item := range items {
			want, have := num(dig(item, desired...)), num(dig(item, ready...))
			counts[0]++
			if have >= want {
				counts[1]++
			}
		}
		return counts
	}
	out.Counts.Deployments = readiness(results["deployments"].Items, []string{"spec", "replicas"}, []string{"status", "readyReplicas"})
	out.Counts.StatefulSet = readiness(results["statefulsets"].Items, []string{"spec", "replicas"}, []string{"status", "readyReplicas"})
	out.Counts.DaemonSets = readiness(results["daemonsets"].Items, []string{"status", "desiredNumberScheduled"}, []string{"status", "numberReady"})
	out.Counts.Services = len(results["services"].Items)
	for _, service := range results["services"].Items {
		name, namespace := str(service, "metadata", "name"), str(service, "metadata", "namespace")
		label := str(service, "metadata", "labels", "app.kubernetes.io/name")
		if out.Capabilities.Prometheus == "" && (label == "prometheus" || strings.HasPrefix(name, "prometheus") && !strings.Contains(name, "operator") && !strings.Contains(name, "node-exporter")) {
			out.Capabilities.Prometheus = namespace + "/" + name
		}
	}
	for _, claim := range results["persistentvolumeclaims"].Items {
		out.Counts.Claims[str(claim, "status", "phase")]++
	}
	out.Counts.Volumes = len(results["persistentvolumes"].Items)
	for _, item := range results["storageclasses"].Items {
		class := StorageClass{Name: str(item, "metadata", "name"), Provisioner: str(item, "provisioner"), ReclaimPolicy: str(item, "reclaimPolicy"), BindingMode: str(item, "volumeBindingMode")}
		class.Default = str(item, "metadata", "annotations", "storageclass.kubernetes.io/is-default-class") == "true"
		class.Expandable, _ = item["allowVolumeExpansion"].(bool)
		if class.Default {
			out.Capabilities.DefaultStorage = class.Name
		}
		out.Capabilities.StorageClasses = append(out.Capabilities.StorageClasses, class)
	}
	for _, item := range results["ingressclasses"].Items {
		out.Capabilities.IngressClasses = append(out.Capabilities.IngressClasses, str(item, "metadata", "name"))
	}
	out.Capabilities.Metrics = len(results["metrics"].Items) > 0
	if groupsErr == nil {
		for _, group := range groups.Groups {
			switch group.Name {
			case "cert-manager.io":
				out.Capabilities.CertManager = true
			case "gateway.networking.k8s.io":
				out.Capabilities.GatewayAPI = true
			}
		}
	}
	minor := minorVersion(cluster.Version)
	out.Capabilities.EphemeralDebug = minor >= 25
	out.Capabilities.ServerSideApply = minor >= 22
	warnings := results["warnings"].Items
	out.Problems = podProblems(results["pods"].Items, warnings)
	sort.Slice(warnings, func(i, j int) bool { return eventTime(warnings[i]) > eventTime(warnings[j]) })
	for i, event := range warnings {
		if i == 20 {
			break
		}
		out.Warnings = append(out.Warnings, Redact(event))
	}
	sort.Strings(out.Errors)
	return out, nil
}

func nodeOf(item map[string]any, usage map[string][2]string) Node {
	node := Node{Name: str(item, "metadata", "name"), KubeletVersion: str(item, "status", "nodeInfo", "kubeletVersion"),
		OSImage: str(item, "status", "nodeInfo", "osImage"), Runtime: str(item, "status", "nodeInfo", "containerRuntimeVersion"),
		CPU: str(item, "status", "allocatable", "cpu"), Memory: str(item, "status", "allocatable", "memory"), Pods: str(item, "status", "allocatable", "pods"), Roles: []string{}}
	node.Unschedulable, _ = dig(item, "spec", "unschedulable").(bool)
	labels, _ := dig(item, "metadata", "labels").(map[string]any)
	for key := range labels {
		if role, ok := strings.CutPrefix(key, "node-role.kubernetes.io/"); ok && role != "" {
			node.Roles = append(node.Roles, role)
		}
	}
	sort.Strings(node.Roles)
	addresses, _ := dig(item, "status", "addresses").([]any)
	for _, entry := range addresses {
		address, _ := entry.(map[string]any)
		if address["type"] == "InternalIP" && node.InternalIP == "" {
			node.InternalIP, _ = address["address"].(string)
		}
	}
	conditions, _ := dig(item, "status", "conditions").([]any)
	for _, entry := range conditions {
		condition, _ := entry.(map[string]any)
		kind, status := condition["type"], condition["status"]
		if kind == "Ready" {
			node.Ready = status == "True"
		} else if status == "True" {
			node.Pressure = append(node.Pressure, kind.(string))
		}
	}
	if values, ok := usage[node.Name]; ok {
		node.CPUUsage, node.MemoryUsage = values[0], values[1]
	}
	return node
}

func dig(object map[string]any, path ...string) any {
	var current any = object
	for _, key := range path {
		next, ok := current.(map[string]any)
		if !ok {
			return nil
		}
		current = next[key]
	}
	return current
}

func str(object map[string]any, path ...string) string {
	value, _ := dig(object, path...).(string)
	return value
}

func num(value any) float64 {
	number, _ := value.(float64)
	return number
}

func minorVersion(version string) int {
	version = strings.TrimPrefix(version, "v")
	parts := strings.SplitN(version, ".", 3)
	if len(parts) < 2 {
		return 0
	}
	minor := 0
	for _, r := range parts[1] {
		if r < '0' || r > '9' {
			break
		}
		minor = minor*10 + int(r-'0')
	}
	return minor
}

// RunHealth checks every cluster once a minute as the server-panel account,
// independent of anything running inside the cluster, so a lost cluster is
// noticed even when its own monitoring is down.
func (s *Service) RunHealth(ctx context.Context, interval time.Duration) {
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		s.checkAll(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (s *Service) checkAll(ctx context.Context) {
	clusters, err := s.Store.List(ctx)
	if err != nil {
		return
	}
	for _, cluster := range clusters {
		status, message, version := StatusOnline, "", cluster.Version
		client, err := s.client(ctx, cluster)
		if err == nil {
			checkCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
			var info struct {
				GitVersion string `json:"gitVersion"`
			}
			err = client.Do(checkCtx, Request{Path: "/version"}, &info)
			cancel()
			if info.GitVersion != "" {
				version = info.GitVersion
			}
		}
		if err == nil {
			s.upgradeRBAC(ctx, cluster, client)
			s.syncImpersonation(ctx, cluster, client, false)
		}
		if err != nil {
			status, message = StatusOffline, translate(err).Error()
			if IsStatus(err, 401) || IsStatus(err, 403) {
				status = StatusFailed
			}
		}
		credentialsChanged := false
		if err == nil {
			credentialsChanged = s.checkCredentials(ctx, &cluster, client)
		}
		if credentialsChanged || status != cluster.Status || message != cluster.Message || version != cluster.Version || time.Since(cluster.CheckedAt) > 10*time.Minute {
			cluster.Status, cluster.Message, cluster.Version, cluster.CheckedAt = status, message, version, s.now()
			cluster.Platform = platformOf(version)
			_ = s.Store.Save(ctx, cluster, "")
		}
	}
}

func firstText(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
