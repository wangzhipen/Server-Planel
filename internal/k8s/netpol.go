package k8s

import (
	"context"
	"fmt"
	"net/url"
	"sort"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Visual NetworkPolicy builder (design KB3): turns high-level project isolation
// presets (default-deny-ingress, allow-same-namespace, allow-ingress-controller,
// allow-namespaces) into standard networking.k8s.io/v1 NetworkPolicy manifests,
// previews which Pods are matched, and applies via the standard Plan -> Apply
// pipeline.

const (
	NetPolDefaultDenyIngress     = "default-deny-ingress"
	NetPolAllowSameNamespace     = "allow-same-namespace"
	NetPolAllowIngressController = "allow-ingress-controller"
	NetPolAllowNamespaces        = "allow-namespaces"
)

type NetPolPreset struct {
	ID       string `json:"id"`
	TitleZh  string `json:"titleZh"`
	TitleEn  string `json:"titleEn"`
	DetailZh string `json:"detailZh"`
	DetailEn string `json:"detailEn"`
}

type NetPolSummary struct {
	Name        string            `json:"name"`
	Namespace   string            `json:"namespace"`
	PolicyTypes []string          `json:"policyTypes"`
	PodSelector map[string]string `json:"podSelector,omitempty"`
	MatchedPods int               `json:"matchedPods"`
	Managed     bool              `json:"managed"`
}

type NetPolOverview struct {
	ClusterID     string          `json:"clusterId"`
	Namespace     string          `json:"namespace"`
	Policies      []NetPolSummary `json:"policies"`
	TotalPods     int             `json:"totalPods"`
	ProtectedPods int             `json:"protectedPods"`
	Presets       []NetPolPreset  `json:"presets"`
}

type NetPolInput struct {
	Namespace         string            `json:"namespace"`
	Name              string            `json:"name,omitempty"`
	Preset            string            `json:"preset"` // default-deny-ingress | allow-same-namespace | allow-ingress-controller | allow-namespaces
	PodSelector       map[string]string `json:"podSelector,omitempty"`
	AllowedNamespaces []string          `json:"allowedNamespaces,omitempty"`
	Ports             []int             `json:"ports,omitempty"`
	Digest            string            `json:"digest,omitempty"`
	Confirmed         []string          `json:"confirmed,omitempty"`
	TakeOver          bool              `json:"takeOver,omitempty"`
}

type NetPolPlanResult struct {
	Plan         Plan             `json:"plan"`
	Objects      []map[string]any `json:"objects"`
	AffectedPods []string         `json:"affectedPods"`
}

func netPolPresets() []NetPolPreset {
	return []NetPolPreset{
		{
			ID:       NetPolDefaultDenyIngress,
			TitleZh:  "默认拒绝所有入站流量",
			TitleEn:  "Default deny all ingress",
			DetailZh: "阻断命名空间内所有未显式放行的入站连接（保留 DNS 与出站流量）。",
			DetailEn: "Blocks all ingress traffic unless explicitly allowed by another policy (egress unaffected).",
		},
		{
			ID:       NetPolAllowSameNamespace,
			TitleZh:  "仅允许同项目（命名空间）内互访",
			TitleEn:  "Allow same-namespace traffic",
			DetailZh: "放行来自同一命名空间内 Pod 的入站流量，阻断跨项目访问。",
			DetailEn: "Allows ingress only from Pods in the same namespace.",
		},
		{
			ID:       NetPolAllowIngressController,
			TitleZh:  "放行来自入口控制器的流量",
			TitleEn:  "Allow from Ingress controllers",
			DetailZh: "放行 kube-system、traefik 与 ingress-nginx 命名空间的入站访问，确保公网域名正常访问。",
			DetailEn: "Allows ingress from kube-system, traefik, and ingress-nginx namespaces.",
		},
		{
			ID:       NetPolAllowNamespaces,
			TitleZh:  "放行指定项目的入站访问",
			TitleEn:  "Allow from selected namespaces",
			DetailZh: "按需放行一个或多个指定命名空间的 Pod 访问（可选限定端口）。",
			DetailEn: "Allows ingress from Pods in one or more chosen namespaces (with optional port restrictions).",
		},
	}
}

// NetworkPolicyOverview lists existing NetworkPolicies and Pod coverage in a namespace.
func (s *Service) NetworkPolicyOverview(ctx context.Context, user hosts.User, clusterID, namespace string) (NetPolOverview, error) {
	namespace = strings.TrimSpace(namespace)
	if namespace == "" {
		namespace = "default"
	}
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return NetPolOverview{}, err
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return NetPolOverview{}, err
	}
	as := s.Identity(ctx, user)
	var policies, pods list
	var polErr error
	q := url.Values{"limit": {"500"}}
	concurrently(
		func() {
			polErr = client.Do(ctx, Request{Path: "/apis/networking.k8s.io/v1/namespaces/" + url.PathEscape(namespace) + "/networkpolicies", Query: q, As: as}, &policies)
		},
		func() {
			_ = client.Do(ctx, Request{Path: "/api/v1/namespaces/" + url.PathEscape(namespace) + "/pods", Query: q, As: as}, &pods)
		},
	)
	if polErr != nil {
		return NetPolOverview{}, polErr
	}

	overview := NetPolOverview{
		ClusterID: cluster.ID,
		Namespace: namespace,
		Policies:  []NetPolSummary{},
		TotalPods: len(pods.Items),
		Presets:   netPolPresets(),
	}
	protected := map[string]bool{}
	for _, item := range policies.Items {
		meta := mapOf(item["metadata"])
		name := str(meta, "name")
		sel := stringMap(dig(item, "spec", "podSelector", "matchLabels"))
		var types []string
		for _, t := range anyList(dig(item, "spec", "policyTypes")) {
			if st, ok := t.(string); ok {
				types = append(types, st)
			}
		}
		if len(types) == 0 {
			types = []string{"Ingress"}
		}
		matched := matchPodsByLabels(pods.Items, sel)
		for _, pName := range matched {
			protected[pName] = true
		}
		labels := stringMap(meta["labels"])
		overview.Policies = append(overview.Policies, NetPolSummary{
			Name:        name,
			Namespace:   namespace,
			PolicyTypes: types,
			PodSelector: sel,
			MatchedPods: len(matched),
			Managed:     labels["app.kubernetes.io/managed-by"] == "server-panel",
		})
	}
	overview.ProtectedPods = len(protected)
	sort.Slice(overview.Policies, func(i, j int) bool { return overview.Policies[i].Name < overview.Policies[j].Name })
	return overview, nil
}

func buildNetworkPolicyObject(input NetPolInput) (map[string]any, error) {
	ns := strings.TrimSpace(input.Namespace)
	if !segment.MatchString(ns) {
		return nil, fmt.Errorf("%w: invalid namespace", ErrInvalid)
	}
	preset := strings.TrimSpace(input.Preset)
	name := strings.TrimSpace(input.Name)
	if name == "" {
		name = "sp-" + preset
	}
	if !segment.MatchString(name) {
		return nil, fmt.Errorf("%w: invalid policy name", ErrInvalid)
	}

	podSelector := map[string]any{}
	if len(input.PodSelector) > 0 {
		ml := map[string]any{}
		for k, v := range input.PodSelector {
			k, v = strings.TrimSpace(k), strings.TrimSpace(v)
			if k != "" && v != "" {
				ml[k] = v
			}
		}
		if len(ml) > 0 {
			podSelector["matchLabels"] = ml
		}
	}

	var portRules []any
	for _, p := range input.Ports {
		if p < 1 || p > 65535 {
			return nil, fmt.Errorf("%w: invalid port %d", ErrInvalid, p)
		}
		portRules = append(portRules, map[string]any{"protocol": "TCP", "port": p})
	}

	spec := map[string]any{
		"podSelector": podSelector,
		"policyTypes": []any{"Ingress"},
	}

	switch preset {
	case NetPolDefaultDenyIngress:
		spec["ingress"] = []any{}
	case NetPolAllowSameNamespace:
		rule := map[string]any{"from": []any{map[string]any{"podSelector": map[string]any{}}}}
		if len(portRules) > 0 {
			rule["ports"] = portRules
		}
		spec["ingress"] = []any{rule}
	case NetPolAllowIngressController:
		from := []any{
			map[string]any{"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": "kube-system"}}},
			map[string]any{"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": "ingress-nginx"}}},
			map[string]any{"namespaceSelector": map[string]any{"matchLabels": map[string]any{"kubernetes.io/metadata.name": "traefik"}}},
		}
		rule := map[string]any{"from": from}
		if len(portRules) > 0 {
			rule["ports"] = portRules
		}
		spec["ingress"] = []any{rule}
	case NetPolAllowNamespaces:
		var from []any
		for _, allowed := range input.AllowedNamespaces {
			allowed = strings.TrimSpace(allowed)
			if !segment.MatchString(allowed) {
				return nil, fmt.Errorf("%w: invalid allowed namespace %q", ErrInvalid, allowed)
			}
			from = append(from, map[string]any{
				"namespaceSelector": map[string]any{
					"matchLabels": map[string]any{"kubernetes.io/metadata.name": allowed},
				},
			})
		}
		if len(from) == 0 {
			return nil, fmt.Errorf("%w: select at least one allowed namespace", ErrInvalid)
		}
		rule := map[string]any{"from": from}
		if len(portRules) > 0 {
			rule["ports"] = portRules
		}
		spec["ingress"] = []any{rule}
	default:
		return nil, fmt.Errorf("%w: unknown network policy preset %q", ErrInvalid, preset)
	}

	return map[string]any{
		"apiVersion": "networking.k8s.io/v1",
		"kind":       "NetworkPolicy",
		"metadata": map[string]any{
			"name":      name,
			"namespace": ns,
			"labels":    map[string]any{"app.kubernetes.io/managed-by": "server-panel", "server-panel/preset": preset},
		},
		"spec": spec,
	}, nil
}

func matchPodsByLabels(pods []map[string]any, selector map[string]string) []string {
	var matched []string
	for _, pod := range pods {
		meta := mapOf(pod["metadata"])
		name := str(meta, "name")
		if name == "" {
			continue
		}
		if len(selector) == 0 {
			matched = append(matched, name)
			continue
		}
		labels := stringMap(meta["labels"])
		ok := true
		for k, v := range selector {
			if labels[k] != v {
				ok = false
				break
			}
		}
		if ok {
			matched = append(matched, name)
		}
	}
	sort.Strings(matched)
	return matched
}

// PlanNetworkPolicy previews a NetworkPolicy and reports all affected Pods.
func (s *Service) PlanNetworkPolicy(ctx context.Context, user hosts.User, clusterID string, input NetPolInput) (NetPolPlanResult, error) {
	obj, err := buildNetworkPolicyObject(input)
	if err != nil {
		return NetPolPlanResult{}, err
	}
	objects := []map[string]any{obj}
	plan, err := s.Plan(ctx, user, clusterID, objects)
	if err != nil {
		return NetPolPlanResult{}, err
	}
	var affected []string
	if cluster, cErr := s.Cluster(ctx, user, clusterID); cErr == nil {
		if client, clErr := s.client(ctx, cluster); clErr == nil {
			var pods list
			_ = client.Do(ctx, Request{
				Path:  "/api/v1/namespaces/" + url.PathEscape(strings.TrimSpace(input.Namespace)) + "/pods",
				Query: url.Values{"limit": {"500"}},
				As:    s.Identity(ctx, user),
			}, &pods)
			affected = matchPodsByLabels(pods.Items, input.PodSelector)
		}
	}
	if affected == nil {
		affected = []string{}
	}
	return NetPolPlanResult{Plan: plan, Objects: objects, AffectedPods: affected}, nil
}

// ApplyNetworkPolicy applies a confirmed NetworkPolicy through the pipeline.
func (s *Service) ApplyNetworkPolicy(ctx context.Context, user hosts.User, clusterID string, input NetPolInput) ([]Result, error) {
	obj, err := buildNetworkPolicyObject(input)
	if err != nil {
		return nil, err
	}
	return s.Apply(ctx, user, clusterID, ApplyInput{
		Objects:   []map[string]any{obj},
		Digest:    input.Digest,
		Confirmed: input.Confirmed,
		TakeOver:  input.TakeOver,
		Action:    "k8s.netpol.apply",
	})
}
