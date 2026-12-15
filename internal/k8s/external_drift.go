package k8s

import (
	"context"
	"net/url"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// External drift tracking (design KC3): inspects Kubernetes metadata.managedFields
// across cluster objects to detect changes made outside the panel (e.g., direct
// kubectl edits/applies) without requiring cluster audit logging. Sensitive
// resources (RBAC, Secrets, Ingresses, NetworkPolicies) are flagged as high
// severity so operators can review them immediately.

type ExternalDriftItem struct {
	Kind       string   `json:"kind"`
	Namespace  string   `json:"namespace,omitempty"`
	Name       string   `json:"name"`
	Severity   string   `json:"severity"` // high | medium
	Managers   []string `json:"managers"`
	LastChange string   `json:"lastChange,omitempty"`
	Sensitive  bool     `json:"sensitive"`
	DetailZh   string   `json:"detailZh"`
	DetailEn   string   `json:"detailEn"`
}

type ExternalDriftReport struct {
	ClusterID      string              `json:"clusterId"`
	Namespace      string              `json:"namespace,omitempty"`
	ScannedObjects int                 `json:"scannedObjects"`
	DriftCount     int                 `json:"driftCount"`
	HighCount      int                 `json:"highCount"`
	CheckedAt      time.Time           `json:"checkedAt"`
	Items          []ExternalDriftItem `json:"items"`
}

var ignoredDriftManagers = map[string]bool{
	"server-panel":             true,
	"kube-controller-manager":  true,
	"kube-scheduler":           true,
	"kubelet":                  true,
	"kube-apiserver":           true,
	"k3s":                      true,
	"k3s-supervisor":           true,
	"agent":                    true,
	"cert-manager-controller":  true,
	"nginx-ingress-controller": true,
	"traefik":                  true,
}

var sensitiveDriftKinds = map[string]bool{
	"Secret":             true,
	"Ingress":            true,
	"NetworkPolicy":      true,
	"RoleBinding":        true,
	"ClusterRoleBinding": true,
}

func isIgnoredDriftManager(manager string) bool {
	m := strings.TrimSpace(manager)
	if m == "" || ignoredDriftManagers[m] {
		return true
	}
	lower := strings.ToLower(m)
	return strings.HasPrefix(lower, "kube-") || strings.HasPrefix(lower, "server-panel")
}

func isIgnoredDriftObject(kind, ns, name string, meta map[string]any) bool {
	if ns == "kube-system" || ns == "kube-public" || ns == "kube-node-lease" || ns == "server-panel-system" || ns == "server-panel-build" {
		return true
	}
	if labels, _ := meta["labels"].(map[string]any); labels != nil {
		if managedBy, _ := labels["app.kubernetes.io/managed-by"].(string); managedBy == "server-panel" {
			return true
		}
	}
	lower := strings.ToLower(strings.TrimSpace(name))
	if strings.HasPrefix(lower, "server-panel:") || strings.HasPrefix(lower, "server-panel-") || strings.HasPrefix(lower, "sp:") {
		return true
	}
	if kind == "ClusterRoleBinding" || kind == "RoleBinding" {
		if strings.HasPrefix(lower, "system:") ||
			strings.HasPrefix(lower, "k3s-") ||
			strings.HasPrefix(lower, "local-path-provisioner") ||
			strings.HasPrefix(lower, "traefik") ||
			strings.HasPrefix(lower, "metrics-server") ||
			lower == "cluster-admin" {
			return true
		}
	}
	return false
}

// inspectObjectDrift analyzes metadata.managedFields of a single K8s object and
// returns an ExternalDriftItem if a non-panel external manager modified spec/data.
func inspectObjectDrift(kind string, obj map[string]any) (ExternalDriftItem, bool) {
	meta, _ := obj["metadata"].(map[string]any)
	if meta == nil {
		return ExternalDriftItem{}, false
	}
	name, _ := meta["name"].(string)
	ns, _ := meta["namespace"].(string)
	if isIgnoredDriftObject(kind, ns, name, meta) {
		return ExternalDriftItem{}, false
	}
	rawFields, _ := meta["managedFields"].([]any)
	if len(rawFields) == 0 {
		return ExternalDriftItem{}, false
	}

	var extManagers []string
	seen := map[string]bool{}
	latest := ""
	for _, entry := range rawFields {
		m, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		if sub, _ := m["subresource"].(string); sub == "status" {
			continue
		}
		manager, _ := m["manager"].(string)
		if isIgnoredDriftManager(manager) {
			continue
		}
		if !seen[manager] {
			seen[manager] = true
			extManagers = append(extManagers, manager)
		}
		if ts, _ := m["time"].(string); ts > latest {
			latest = ts
		}
	}
	if len(extManagers) == 0 {
		return ExternalDriftItem{}, false
	}
	sort.Strings(extManagers)
	sensitive := sensitiveDriftKinds[kind]
	sev := "medium"
	if sensitive {
		sev = "high"
	}
	joined := strings.Join(extManagers, ", ")
	return ExternalDriftItem{
		Kind:       kind,
		Namespace:  ns,
		Name:       name,
		Severity:   sev,
		Managers:   extManagers,
		LastChange: latest,
		Sensitive:  sensitive,
		DetailZh:   "检测到面板外管理者（" + joined + "）修改过该资源字段。",
		DetailEn:   "Modified outside the panel by manager(s): " + joined + ".",
	}, true
}

// ExternalChanges scans key workload, config, network, and RBAC resources for
// out-of-band changes recorded in metadata.managedFields.
func (s *Service) ExternalChanges(ctx context.Context, user hosts.User, clusterID, namespace string) (ExternalDriftReport, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return ExternalDriftReport{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return ExternalDriftReport{}, err
	}
	as := s.Identity(ctx, user)
	ns := strings.TrimSpace(namespace)
	q := url.Values{"limit": {"500"}}

	type target struct {
		kind string
		path string
	}
	pathFor := func(base, resource string) string {
		if ns != "" {
			return base + "/namespaces/" + url.PathEscape(ns) + "/" + resource
		}
		return base + "/" + resource
	}
	targets := []target{
		{"Deployment", pathFor("/apis/apps/v1", "deployments")},
		{"StatefulSet", pathFor("/apis/apps/v1", "statefulsets")},
		{"Ingress", pathFor("/apis/networking.k8s.io/v1", "ingresses")},
		{"NetworkPolicy", pathFor("/apis/networking.k8s.io/v1", "networkpolicies")},
		{"Secret", pathFor("/api/v1", "secrets")},
		{"RoleBinding", pathFor("/apis/rbac.authorization.k8s.io/v1", "rolebindings")},
	}
	if ns == "" {
		targets = append(targets, target{"ClusterRoleBinding", "/apis/rbac.authorization.k8s.io/v1/clusterrolebindings"})
	}

	results := make([][]map[string]any, len(targets))
	fns := make([]func(), len(targets))
	for i, tgt := range targets {
		idx, t := i, tgt
		fns[idx] = func() {
			var list struct {
				Items []map[string]any `json:"items"`
			}
			if err := client.Do(ctx, Request{Path: t.path, Query: q, As: as}, &list); err == nil {
				results[idx] = list.Items
			}
		}
	}
	concurrently(fns...)

	report := ExternalDriftReport{
		ClusterID: cluster.ID,
		Namespace: ns,
		CheckedAt: time.Now().UTC(),
		Items:     []ExternalDriftItem{},
	}
	for i, items := range results {
		kind := targets[i].kind
		for _, obj := range items {
			meta, _ := obj["metadata"].(map[string]any)
			objNS := stringAt(obj, "metadata", "namespace")
			objName := stringAt(obj, "metadata", "name")
			if isIgnoredDriftObject(kind, objNS, objName, meta) {
				continue
			}
			report.ScannedObjects++
			if drift, ok := inspectObjectDrift(kind, obj); ok {
				report.Items = append(report.Items, drift)
				if drift.Severity == "high" {
					report.HighCount++
				}
			}
		}
	}
	sort.Slice(report.Items, func(i, j int) bool {
		if report.Items[i].Sensitive != report.Items[j].Sensitive {
			return report.Items[i].Sensitive
		}
		return report.Items[i].LastChange > report.Items[j].LastChange
	})
	report.DriftCount = len(report.Items)
	return report, nil
}
