package k8s

import (
	"fmt"
	"strconv"
	"strings"
)

// The panel's monitoring stack in server-panel-system: Prometheus,
// kube-state-metrics and node-exporter. node-exporter listens on 9910, not
// 9100, so it never collides with an exporter already on the node.

const (
	PrometheusService = "prometheus-server"
	PrometheusPort    = 9090
	nodeExporterPort  = 9910
	monitorLabel      = "app.kubernetes.io/part-of"
	monitorPart       = "server-panel-monitoring"
	tierAnnotation    = "server-panel.io/monitoring-tier"
)

// Tier sizes the stack.
type Tier struct {
	ID        string `json:"id"`
	Retention string `json:"retention"` // Prometheus retention time
	Storage   string `json:"storage"`   // volume size
	SizeLimit string `json:"sizeLimit"` // retention.size, below the volume
	MemoryMB  int    `json:"memoryMb"`  // Prometheus memory limit
	TotalMB   int    `json:"totalMb"`   // whole stack, for the preflight
	DiskMB    int    `json:"diskMb"`    // volume, for the preflight
	Zh        string `json:"zh"`
	En        string `json:"en"`
}

var Tiers = []Tier{
	{ID: "mini", Retention: "3d", Storage: "2Gi", SizeLimit: "1500MB", MemoryMB: 400, TotalMB: 600, DiskMB: 2048, Zh: "迷你：保留 3 天，约 600 MB 内存、2 GB 存储", En: "Mini: 3 days, about 600 MB memory, 2 GB storage"},
	{ID: "standard", Retention: "15d", Storage: "10Gi", SizeLimit: "8GB", MemoryMB: 800, TotalMB: 1100, DiskMB: 10240, Zh: "标准：保留 15 天，约 1.1 GB 内存、10 GB 存储", En: "Standard: 15 days, about 1.1 GB memory, 10 GB storage"},
}

func TierByID(id string) (Tier, bool) {
	for _, tier := range Tiers {
		if tier.ID == id {
			return tier, true
		}
	}
	return customTier(id)
}

// customTier reads "custom:<days>:<memory MB>:<storage GB>": retention 1–90
// days, Prometheus memory 256–8192 MB, a 1–500 GB volume (the stored
// configuration keeps the whole ID, so a redeploy sizes it the same way).
func customTier(id string) (Tier, bool) {
	parts := strings.Split(id, ":")
	if len(parts) != 4 || parts[0] != "custom" {
		return Tier{}, false
	}
	days, err1 := strconv.Atoi(parts[1])
	memory, err2 := strconv.Atoi(parts[2])
	storage, err3 := strconv.Atoi(parts[3])
	if err1 != nil || err2 != nil || err3 != nil || days < 1 || days > 90 || memory < 256 || memory > 8192 || storage < 1 || storage > 500 {
		return Tier{}, false
	}
	return Tier{
		ID: id, Retention: fmt.Sprintf("%dd", days), Storage: fmt.Sprintf("%dGi", storage),
		// Prometheus keeps below the volume: 80% of it.
		SizeLimit: fmt.Sprintf("%dMB", storage*1024*8/10), MemoryMB: memory,
		TotalMB: memory + 300, DiskMB: storage * 1024,
		Zh: fmt.Sprintf("自定义：保留 %d 天，约 %d MB 内存、%d GB 存储", days, memory+300, storage),
		En: fmt.Sprintf("Custom: %d days, about %d MB memory, %d GB storage", days, memory+300, storage),
	}, true
}

// Mirrors tried in order for each upstream registry; pulls from China
// usually fail against the originals.
var imageMirrors = map[string][]string{
	// NJU first: DaoCloud's quay mirror refused the Prometheus images
	// ("failed to auth") in the K8s acceptance; NJU served them at once.
	"quay.io":         {"quay.nju.edu.cn", "quay.m.daocloud.io", "quay.io"},
	"registry.k8s.io": {"k8s.m.daocloud.io", "registry.k8s.io"},
	"docker.io":       {"docker.m.daocloud.io", "docker.io"},
}

type monitorImage struct{ registry, path string }

var (
	imagePrometheus   = monitorImage{"quay.io", "prometheus/prometheus:v2.55.1"}
	imageNodeExporter = monitorImage{"quay.io", "prometheus/node-exporter:v1.8.2"}
	imageStateMetrics = monitorImage{"registry.k8s.io", "kube-state-metrics/kube-state-metrics:v2.13.0"}
)

func (i monitorImage) at(mirror int) string {
	mirrors := imageMirrors[i.registry]
	if mirror >= len(mirrors) {
		mirror = len(mirrors) - 1
	}
	return mirrors[mirror] + "/" + i.path
}

// nextMirror returns the same image on the next mirror ("" when none left).
func nextMirror(image string) string {
	for _, mirrors := range imageMirrors {
		for index, mirror := range mirrors {
			if path, ok := strings.CutPrefix(image, mirror+"/"); ok {
				if index+1 < len(mirrors) {
					return mirrors[index+1] + "/" + path
				}
				return ""
			}
		}
	}
	return ""
}

func monitorMeta(name string) map[string]any {
	return map[string]any{"name": name, "namespace": SystemNamespace, "labels": map[string]any{"app.kubernetes.io/managed-by": "server-panel", monitorLabel: monitorPart, "app": name}}
}

func prometheusConfig() string {
	return `global:
  scrape_interval: 30s
  evaluation_interval: 30s
scrape_configs:
  - job_name: prometheus
    static_configs:
      - targets: ["localhost:9090"]
  - job_name: kube-state-metrics
    static_configs:
      - targets: ["sp-kube-state-metrics.` + SystemNamespace + `.svc:8080"]
  # Node metrics are read through the API server proxy rather than from the
  # node ports: host firewalls often drop pod traffic to the kubelet and to
  # host ports, which left these charts empty.
  - job_name: node-exporter
    scheme: https
    tls_config:
      insecure_skip_verify: true
    authorization:
      credentials_file: /var/run/secrets/kubernetes.io/serviceaccount/token
    kubernetes_sd_configs:
      - role: pod
        namespaces:
          names: ["` + SystemNamespace + `"]
    relabel_configs:
      - source_labels: [__meta_kubernetes_pod_label_app]
        regex: sp-node-exporter
        action: keep
      - source_labels: [__meta_kubernetes_pod_name]
        regex: (.+)
        replacement: /api/v1/namespaces/` + SystemNamespace + `/pods/${1}:` + fmt.Sprint(nodeExporterPort) + `/proxy/metrics
        target_label: __metrics_path__
      - target_label: __address__
        replacement: kubernetes.default.svc:443
      - source_labels: [__meta_kubernetes_pod_node_name]
        target_label: node
      - source_labels: [__meta_kubernetes_pod_node_name]
        target_label: instance
  - job_name: kubelet
    scheme: https
    tls_config:
      insecure_skip_verify: true
    authorization:
      credentials_file: /var/run/secrets/kubernetes.io/serviceaccount/token
    kubernetes_sd_configs:
      - role: node
    relabel_configs:
      - source_labels: [__meta_kubernetes_node_name]
        regex: (.+)
        replacement: /api/v1/nodes/${1}/proxy/metrics
        target_label: __metrics_path__
      - target_label: __address__
        replacement: kubernetes.default.svc:443
      - source_labels: [__meta_kubernetes_node_name]
        target_label: node
      - source_labels: [__meta_kubernetes_node_name]
        target_label: instance
  - job_name: cadvisor
    scheme: https
    tls_config:
      insecure_skip_verify: true
    authorization:
      credentials_file: /var/run/secrets/kubernetes.io/serviceaccount/token
    kubernetes_sd_configs:
      - role: node
    relabel_configs:
      - source_labels: [__meta_kubernetes_node_name]
        regex: (.+)
        replacement: /api/v1/nodes/${1}/proxy/metrics/cadvisor
        target_label: __metrics_path__
      - target_label: __address__
        replacement: kubernetes.default.svc:443
      - source_labels: [__meta_kubernetes_node_name]
        target_label: node
      - source_labels: [__meta_kubernetes_node_name]
        target_label: instance
    metric_relabel_configs:
      - source_labels: [__name__]
        regex: container_(cpu_usage_seconds_total|memory_working_set_bytes|network_receive_bytes_total|network_transmit_bytes_total|fs_usage_bytes|spec_memory_limit_bytes|cpu_cfs_throttled_periods_total)
        action: keep
`
}

// MonitorObjects are the stack's objects. persistent=false uses an
// emptyDir (no default storage class): history is lost when the pod moves.
func MonitorObjects(tier Tier, persistent bool, mirror int) []map[string]any {
	read := []any{"get", "list", "watch"}
	stateResources := "certificatesigningrequests,cronjobs,daemonsets,deployments,endpoints,horizontalpodautoscalers,ingresses,jobs,limitranges,namespaces,nodes,persistentvolumeclaims,persistentvolumes,pods,replicasets,resourcequotas,services,statefulsets,storageclasses"
	limit := func(memory string) map[string]any {
		return map[string]any{"limits": map[string]any{"memory": memory}, "requests": map[string]any{"memory": memory, "cpu": "20m"}}
	}
	stateMemory := "200Mi"
	if tier.ID == "mini" {
		stateMemory = "128Mi"
	}
	storage := map[string]any{"name": "data", "emptyDir": map[string]any{}}
	objects := []map[string]any{}
	if persistent {
		objects = append(objects, map[string]any{"apiVersion": "v1", "kind": "PersistentVolumeClaim", "metadata": monitorMeta("sp-prometheus-data"),
			"spec": map[string]any{"accessModes": []any{"ReadWriteOnce"}, "resources": map[string]any{"requests": map[string]any{"storage": tier.Storage}}}})
		storage = map[string]any{"name": "data", "persistentVolumeClaim": map[string]any{"claimName": "sp-prometheus-data"}}
	}
	prometheusMeta := monitorMeta("sp-prometheus")
	prometheusMeta["annotations"] = map[string]any{tierAnnotation: tier.ID}
	objects = append(objects,
		map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": monitorMeta("sp-prometheus")},
		map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole", "metadata": map[string]any{"name": "sp-prometheus", "labels": panelLabels}, "rules": []any{
			map[string]any{"apiGroups": []any{""}, "resources": []any{"nodes", "nodes/metrics", "services", "endpoints", "pods"}, "verbs": read},
			map[string]any{"apiGroups": []any{""}, "resources": []any{"nodes/proxy", "pods/proxy"}, "verbs": []any{"get"}},
			map[string]any{"nonResourceURLs": []any{"/metrics", "/metrics/cadvisor"}, "verbs": []any{"get"}},
		}},
		clusterRoleBinding("sp-prometheus", "sp-prometheus", map[string]any{"kind": "ServiceAccount", "name": "sp-prometheus", "namespace": SystemNamespace}),
		map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": monitorMeta("sp-prometheus-config"), "data": map[string]any{"prometheus.yml": prometheusConfig()}},
		map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": prometheusMeta, "spec": map[string]any{
			"replicas": 1, "strategy": map[string]any{"type": "Recreate"},
			"selector": map[string]any{"matchLabels": map[string]any{"app": "sp-prometheus"}},
			// The configuration digest restarts Prometheus when the scrape
			// configuration changes.
			"template": map[string]any{"metadata": map[string]any{"labels": map[string]any{"app": "sp-prometheus", monitorLabel: monitorPart}, "annotations": map[string]any{configAnnotation: configDigest()}}, "spec": map[string]any{
				"serviceAccountName": "sp-prometheus",
				"securityContext":    map[string]any{"runAsUser": 65534, "runAsNonRoot": true, "fsGroup": 65534},
				"initContainers": []any{map[string]any{
					// local-path volumes are created root-owned on some nodes.
					"name": "data-permissions", "image": imagePrometheus.at(mirror), "command": []any{"sh", "-c", "touch /prometheus/.probe && rm -f /prometheus/.probe || true"},
					"volumeMounts": []any{map[string]any{"name": "data", "mountPath": "/prometheus"}}, "resources": limit("32Mi"),
				}},
				"containers": []any{map[string]any{
					"name": "prometheus", "image": imagePrometheus.at(mirror),
					"args":           []any{"--config.file=/etc/prometheus/prometheus.yml", "--storage.tsdb.path=/prometheus", "--storage.tsdb.retention.time=" + tier.Retention, "--storage.tsdb.retention.size=" + tier.SizeLimit, "--web.enable-lifecycle", "--storage.tsdb.wal-compression"},
					"ports":          []any{map[string]any{"name": "web", "containerPort": PrometheusPort}},
					"readinessProbe": map[string]any{"httpGet": map[string]any{"path": "/-/ready", "port": PrometheusPort}, "initialDelaySeconds": 10, "periodSeconds": 10},
					"resources":      map[string]any{"limits": map[string]any{"memory": fmt.Sprintf("%dMi", tier.MemoryMB)}, "requests": map[string]any{"memory": fmt.Sprintf("%dMi", tier.MemoryMB/2), "cpu": "50m"}},
					"volumeMounts": []any{
						map[string]any{"name": "config", "mountPath": "/etc/prometheus"},
						map[string]any{"name": "data", "mountPath": "/prometheus"},
					},
				}},
				"volumes": []any{map[string]any{"name": "config", "configMap": map[string]any{"name": "sp-prometheus-config"}}, storage},
			}},
		}},
		map[string]any{"apiVersion": "v1", "kind": "Service", "metadata": monitorMeta(PrometheusService), "spec": map[string]any{
			"selector": map[string]any{"app": "sp-prometheus"}, "ports": []any{map[string]any{"name": "web", "port": PrometheusPort, "targetPort": PrometheusPort}}}},
		map[string]any{"apiVersion": "v1", "kind": "ServiceAccount", "metadata": monitorMeta("sp-kube-state-metrics")},
		map[string]any{"apiVersion": "rbac.authorization.k8s.io/v1", "kind": "ClusterRole", "metadata": map[string]any{"name": "sp-kube-state-metrics", "labels": panelLabels}, "rules": []any{
			map[string]any{"apiGroups": []any{"", "apps", "batch", "autoscaling", "networking.k8s.io", "storage.k8s.io", "certificates.k8s.io", "discovery.k8s.io"}, "resources": stateResourceList(stateResources), "verbs": []any{"list", "watch"}},
		}},
		clusterRoleBinding("sp-kube-state-metrics", "sp-kube-state-metrics", map[string]any{"kind": "ServiceAccount", "name": "sp-kube-state-metrics", "namespace": SystemNamespace}),
		map[string]any{"apiVersion": "apps/v1", "kind": "Deployment", "metadata": monitorMeta("sp-kube-state-metrics"), "spec": map[string]any{
			"replicas": 1, "selector": map[string]any{"matchLabels": map[string]any{"app": "sp-kube-state-metrics"}},
			"template": map[string]any{"metadata": map[string]any{"labels": map[string]any{"app": "sp-kube-state-metrics", monitorLabel: monitorPart}}, "spec": map[string]any{
				"serviceAccountName": "sp-kube-state-metrics",
				"securityContext":    map[string]any{"runAsUser": 65534, "runAsNonRoot": true},
				"containers": []any{map[string]any{
					"name": "kube-state-metrics", "image": imageStateMetrics.at(mirror),
					"args":      []any{"--resources=" + stateResources, "--port=8080", "--telemetry-port=8081"},
					"ports":     []any{map[string]any{"name": "http", "containerPort": 8080}},
					"resources": limit(stateMemory),
				}},
			}},
		}},
		map[string]any{"apiVersion": "v1", "kind": "Service", "metadata": monitorMeta("sp-kube-state-metrics"), "spec": map[string]any{
			"selector": map[string]any{"app": "sp-kube-state-metrics"}, "ports": []any{map[string]any{"name": "http", "port": 8080, "targetPort": 8080}}}},
		map[string]any{"apiVersion": "apps/v1", "kind": "DaemonSet", "metadata": monitorMeta("sp-node-exporter"), "spec": map[string]any{
			"selector": map[string]any{"matchLabels": map[string]any{"app": "sp-node-exporter"}},
			"template": map[string]any{"metadata": map[string]any{"labels": map[string]any{"app": "sp-node-exporter", monitorLabel: monitorPart}}, "spec": map[string]any{
				// Host network and PID are what node metrics are; the host
				// filesystem is mounted read-only.
				"hostNetwork": true, "hostPID": true,
				"tolerations":     []any{map[string]any{"operator": "Exists"}},
				"securityContext": map[string]any{"runAsUser": 65534, "runAsNonRoot": true},
				"containers": []any{map[string]any{
					"name": "node-exporter", "image": imageNodeExporter.at(mirror),
					"args":         []any{"--path.rootfs=/host/root", fmt.Sprintf("--web.listen-address=:%d", nodeExporterPort), "--collector.filesystem.mount-points-exclude=^/(dev|proc|sys|run|var/lib/(docker|containerd|kubelet|rancher/k3s/agent))($|/)"},
					"ports":        []any{map[string]any{"name": "metrics", "containerPort": nodeExporterPort, "hostPort": nodeExporterPort}},
					"resources":    limit("64Mi"),
					"volumeMounts": []any{map[string]any{"name": "root", "mountPath": "/host/root", "readOnly": true, "mountPropagation": "HostToContainer"}},
				}},
				"volumes": []any{map[string]any{"name": "root", "hostPath": map[string]any{"path": "/"}}},
			}},
		}},
	)
	return objects
}

func stateResourceList(csv string) []any {
	var out []any
	for _, name := range strings.Split(csv, ",") {
		out = append(out, name)
	}
	return out
}
