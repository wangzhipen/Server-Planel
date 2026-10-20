package k8s

import (
	"context"
	"strings"
	"sync"
)

// Resource is one kind the panel knows how to read (and, from step 2 on,
// write). Only these are reachable through the typed API.
type Resource struct {
	Name       string `json:"name"` // plural, as in the API path
	Kind       string `json:"kind"`
	Group      string `json:"group"`
	Version    string `json:"version"`
	Namespaced bool   `json:"namespaced"`
	Category   string `json:"category"`
	Zh         string `json:"zh"`
	En         string `json:"en"`
}

// Resources lists the readable kinds in display order.
var Resources = []Resource{
	{"deployments", "Deployment", "apps", "v1", true, "workloads", "无状态负载", "Deployments"},
	{"statefulsets", "StatefulSet", "apps", "v1", true, "workloads", "有状态负载", "StatefulSets"},
	{"daemonsets", "DaemonSet", "apps", "v1", true, "workloads", "守护进程集", "DaemonSets"},
	{"jobs", "Job", "batch", "v1", true, "workloads", "任务", "Jobs"},
	{"cronjobs", "CronJob", "batch", "v1", true, "workloads", "定时任务", "CronJobs"},
	{"pods", "Pod", "", "v1", true, "workloads", "Pod", "Pods"},
	{"replicasets", "ReplicaSet", "apps", "v1", true, "workloads", "副本集", "ReplicaSets"},
	{"horizontalpodautoscalers", "HorizontalPodAutoscaler", "autoscaling", "v2", true, "workloads", "自动伸缩", "Autoscalers"},
	{"services", "Service", "", "v1", true, "network", "服务", "Services"},
	{"ingresses", "Ingress", "networking.k8s.io", "v1", true, "network", "Ingress", "Ingresses"},
	{"ingressclasses", "IngressClass", "networking.k8s.io", "v1", false, "network", "Ingress 类型", "Ingress classes"},
	{"networkpolicies", "NetworkPolicy", "networking.k8s.io", "v1", true, "network", "网络策略", "Network policies"},
	{"endpointslices", "EndpointSlice", "discovery.k8s.io", "v1", true, "network", "端点", "Endpoint slices"},
	{"configmaps", "ConfigMap", "", "v1", true, "config", "配置", "ConfigMaps"},
	{"secrets", "Secret", "", "v1", true, "config", "密钥", "Secrets"},
	{"resourcequotas", "ResourceQuota", "", "v1", true, "config", "资源配额", "Resource quotas"},
	{"limitranges", "LimitRange", "", "v1", true, "config", "默认限制", "Limit ranges"},
	{"serviceaccounts", "ServiceAccount", "", "v1", true, "config", "服务账号", "Service accounts"},
	{"persistentvolumeclaims", "PersistentVolumeClaim", "", "v1", true, "storage", "存储申请", "Volume claims"},
	{"persistentvolumes", "PersistentVolume", "", "v1", false, "storage", "存储卷", "Volumes"},
	{"storageclasses", "StorageClass", "storage.k8s.io", "v1", false, "storage", "存储类型", "Storage classes"},
	{"csidrivers", "CSIDriver", "storage.k8s.io", "v1", false, "storage", "存储驱动", "CSI drivers"},
	{"nodes", "Node", "", "v1", false, "cluster", "节点", "Nodes"},
	{"namespaces", "Namespace", "", "v1", false, "cluster", "命名空间", "Namespaces"},
	{"events", "Event", "", "v1", true, "cluster", "事件", "Events"},
	{"roles", "Role", "rbac.authorization.k8s.io", "v1", true, "access", "角色", "Roles"},
	{"rolebindings", "RoleBinding", "rbac.authorization.k8s.io", "v1", true, "access", "角色绑定", "Role bindings"},
	{"clusterroles", "ClusterRole", "rbac.authorization.k8s.io", "v1", false, "access", "集群角色", "Cluster roles"},
	{"clusterrolebindings", "ClusterRoleBinding", "rbac.authorization.k8s.io", "v1", false, "access", "集群角色绑定", "Cluster role bindings"},
	{"customresourcedefinitions", "CustomResourceDefinition", "apiextensions.k8s.io", "v1", false, "cluster", "自定义资源", "Custom resources"},
}

// extraResources are kinds the panel writes or reads for add-ons (webhooks
// of an ingress controller, cert-manager objects) without listing them as
// browsable kinds: they exist only once the add-on is installed.
var extraResources = []Resource{
	{"validatingwebhookconfigurations", "ValidatingWebhookConfiguration", "admissionregistration.k8s.io", "v1", false, "cluster", "校验钩子", "Validating webhooks"},
	{"mutatingwebhookconfigurations", "MutatingWebhookConfiguration", "admissionregistration.k8s.io", "v1", false, "cluster", "修改钩子", "Mutating webhooks"},
	{"clusterissuers", "ClusterIssuer", "cert-manager.io", "v1", false, "network", "证书签发方", "Cluster issuers"},
	{"issuers", "Issuer", "cert-manager.io", "v1", true, "network", "证书签发方", "Issuers"},
	{"certificates", "Certificate", "cert-manager.io", "v1", true, "network", "证书", "Certificates"},
}

// LookupResource finds a kind by its plural name.
func LookupResource(name string) (Resource, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	for _, resource := range append(Resources[:len(Resources):len(Resources)], extraResources...) {
		if resource.Name == name {
			return resource, true
		}
	}
	return Resource{}, false
}

// ResourceForKind finds a kind by Kind (and apiVersion when given).
func ResourceForKind(apiVersion, kind string) (Resource, bool) {
	group, version := splitAPIVersion(apiVersion)
	for _, resource := range append(Resources[:len(Resources):len(Resources)], extraResources...) {
		if resource.Kind == kind && (apiVersion == "" || resource.Group == group && resource.Version == version) {
			return resource, true
		}
	}
	if apiVersion != "" {
		if resource, ok := discovered.Load(apiVersion + "|" + kind); ok {
			return resource.(Resource), true
		}
	}
	return Resource{}, false
}

// discovered holds kinds learned from a cluster's API discovery (custom
// resources of charts and add-ons), keyed "apiVersion|kind".
var discovered sync.Map

// discoverKinds looks up kinds the panel does not know in the cluster's
// API discovery, so their objects can be planned and applied.
func discoverKinds(ctx context.Context, client *Client, objects []map[string]any) {
	asked := map[string]bool{}
	for _, object := range objects {
		apiVersion, _ := object["apiVersion"].(string)
		kind, _ := object["kind"].(string)
		if apiVersion == "" || kind == "" || asked[apiVersion] {
			continue
		}
		if _, ok := ResourceForKind(apiVersion, kind); ok {
			continue
		}
		asked[apiVersion] = true
		group, version := splitAPIVersion(apiVersion)
		path := "/apis/" + apiVersion
		if group == "" {
			path = "/api/" + version
		}
		var list struct {
			Resources []struct {
				Name       string `json:"name"`
				Kind       string `json:"kind"`
				Namespaced bool   `json:"namespaced"`
			} `json:"resources"`
		}
		if client.Do(ctx, Request{Path: path}, &list) != nil {
			continue
		}
		for _, item := range list.Resources {
			if strings.Contains(item.Name, "/") || !segment.MatchString(item.Name) {
				continue
			}
			discovered.Store(apiVersion+"|"+item.Kind, Resource{Name: item.Name, Kind: item.Kind, Group: group, Version: version, Namespaced: item.Namespaced, Category: "custom", Zh: item.Kind, En: item.Kind})
		}
	}
}

func splitAPIVersion(apiVersion string) (string, string) {
	if group, version, ok := strings.Cut(apiVersion, "/"); ok {
		return group, version
	}
	return "", apiVersion
}

// APIVersion is "group/version" or "v1" for the core group.
func (r Resource) APIVersion() string {
	if r.Group == "" {
		return r.Version
	}
	return r.Group + "/" + r.Version
}

// Path is the collection path, or one object's path when name is set.
func (r Resource) Path(namespace, name string) string {
	base := "/api/" + r.Version
	if r.Group != "" {
		base = "/apis/" + r.Group + "/" + r.Version
	}
	if r.Namespaced && namespace != "" {
		base += "/namespaces/" + namespace
	}
	base += "/" + r.Name
	if name != "" {
		base += "/" + name
	}
	return base
}
