package k8s

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"sort"
	"strconv"
	"strings"
)

// The objects of a release (design KA4). No extra controller: the new
// version runs as a second Deployment with its own Service, and the
// cluster's ingress controller splits the traffic — ingress-nginx through a
// canary Ingress with a weight annotation, Traefik through a weighted
// TraefikService behind an IngressRoute. Blue-green needs no controller at
// all: the workload's Service selector is switched to the new pods.

// Labels the panel puts on a release's own objects.
const (
	ReleaseLabel   = "server-panel/release"
	releaseTrack   = "server-panel/track"
	releaseOf      = "server-panel/release-of"
	releaseSuffix  = "-sp-next"
	nginxCanary    = "nginx.ingress.kubernetes.io/canary"
	nginxWeight    = "nginx.ingress.kubernetes.io/canary-weight"
	traefikRoutePr = 100000 // above any rule-length priority Traefik derives
)

// Ingress controllers a canary can be written for.
const (
	ControllerNginx   = "nginx"
	ControllerTraefik = "traefik"
)

// releaseTarget is what a release found around the workload.
type releaseTarget struct {
	Deployment map[string]any
	Service    map[string]any
	Ingress    map[string]any // nil when none routes to the Service
	Controller string         // nginx | traefik | "" (blue-green only)
	// TraefikGroup is the API group of Traefik's resources.
	TraefikGroup string
	// Middlewares are the Traefik middlewares the Ingress uses, as
	// IngressRoute references.
	Middlewares []any
	EntryPoints []string
	// Why is why only blue-green is offered ("" when canary works).
	Why, WhyEN string
}

// ReleaseOptions tell the release dialog what this workload can do.
type ReleaseOptions struct {
	Containers []ReleaseContainer `json:"containers"`
	Service    string             `json:"service,omitempty"`
	Ingress    string             `json:"ingress,omitempty"`
	Hosts      []string           `json:"hosts,omitempty"`
	Controller string             `json:"controller,omitempty"`
	Canary     bool               `json:"canary"`
	BlueGreen  bool               `json:"blueGreen"`
	// Why is why a strategy is not offered.
	Why      string `json:"why,omitempty"`
	WhyEN    string `json:"whyEn,omitempty"`
	Replicas int    `json:"replicas"`
	// Active is the release in progress for this workload, if any.
	Active *Release `json:"active,omitempty"`
}

// ReleaseContainer is a container and its image.
type ReleaseContainer struct {
	Name  string `json:"name"`
	Image string `json:"image"`
}

// selectorMatches reports whether every key of selector is set to the same
// value in labels.
func selectorMatches(selector map[string]any, labels map[string]any) bool {
	if len(selector) == 0 {
		return false
	}
	for key, value := range selector {
		if fmt.Sprint(labels[key]) != fmt.Sprint(value) {
			return false
		}
	}
	return true
}

func mapOf(value any) map[string]any {
	out, _ := value.(map[string]any)
	return out
}

func labelSelector(labels map[string]any) string {
	keys := make([]string, 0, len(labels))
	for key := range labels {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, key := range keys {
		parts = append(parts, key+"="+fmt.Sprint(labels[key]))
	}
	return strings.Join(parts, ",")
}

// findReleaseTarget reads the Deployment, the Service that routes to it and
// the Ingress that routes to the Service, and works out which strategies
// apply.
func (s *Service) findReleaseTarget(ctx context.Context, client *Client, as *Identity, namespace, name string) (releaseTarget, error) {
	var target releaseTarget
	if err := client.Do(ctx, Request{Path: "/apis/apps/v1/namespaces/" + namespace + "/deployments/" + name, As: as}, &target.Deployment); err != nil {
		return target, translate(err)
	}
	labels := mapOf(dig(target.Deployment, "spec", "template", "metadata", "labels"))
	var services, ingresses list
	if err := client.Do(ctx, Request{Path: "/api/v1/namespaces/" + namespace + "/services", As: as}, &services); err != nil {
		return target, translate(err)
	}
	matched := []map[string]any{}
	for _, item := range services.Items {
		if selectorMatches(mapOf(dig(item, "spec", "selector")), labels) {
			matched = append(matched, item)
		}
	}
	switch len(matched) {
	case 0:
		return target, fmt.Errorf("%w: no Service routes to %s; a release needs one to switch traffic", ErrInvalid, name)
	case 1:
		target.Service = matched[0]
	default:
		names := []string{}
		for _, item := range matched {
			names = append(names, str(item, "metadata", "name"))
		}
		return target, fmt.Errorf("%w: several Services route to %s (%s); a release needs exactly one", ErrInvalid, name, strings.Join(names, ", "))
	}
	service := str(target.Service, "metadata", "name")
	_ = client.Do(ctx, Request{Path: "/apis/networking.k8s.io/v1/namespaces/" + namespace + "/ingresses", As: as}, &ingresses)
	routed := []map[string]any{}
	for _, item := range ingresses.Items {
		if ingressRoutesTo(item, service) {
			routed = append(routed, item)
		}
	}
	switch len(routed) {
	case 0:
		target.Why, target.WhyEN = "没有 Ingress 指向这个服务，只能蓝绿切换", "No Ingress routes to this Service, so only blue-green is possible"
		return target, nil
	case 1:
		target.Ingress = routed[0]
	default:
		target.Why, target.WhyEN = "有多个 Ingress 指向这个服务，按比例灰度只支持一个，可以用蓝绿切换", "Several Ingresses route to this Service; a weighted canary supports one, blue-green works"
		return target, nil
	}
	target.Controller = s.ingressController(ctx, client, target.Ingress)
	switch target.Controller {
	case ControllerNginx:
	case ControllerTraefik:
		target.TraefikGroup = traefikGroup(ctx, client)
		if target.TraefikGroup == "" {
			target.Controller = ""
			target.Why, target.WhyEN = "集群里没有 Traefik 的 CRD，无法按比例分流，可以用蓝绿切换", "Traefik's CRDs are not installed, so traffic cannot be weighted; blue-green works"
			return target, nil
		}
		middlewares, why, whyEN := traefikMiddlewares(ctx, client, as, target.TraefikGroup, target.Ingress)
		if why != "" {
			target.Controller, target.Why, target.WhyEN = "", why, whyEN
			return target, nil
		}
		target.Middlewares = middlewares
		if entry := str(target.Ingress, "metadata", "annotations", "traefik.ingress.kubernetes.io/router.entrypoints"); entry != "" {
			for _, part := range strings.Split(entry, ",") {
				if part = strings.TrimSpace(part); part != "" {
					target.EntryPoints = append(target.EntryPoints, part)
				}
			}
		}
	default:
		target.Controller = ""
		target.Why, target.WhyEN = "识别不到这个 Ingress 的入口控制器（面板只会写 Traefik 和 ingress-nginx 的分流规则），可以用蓝绿切换", "The Ingress's controller is not Traefik or ingress-nginx (the two the panel can weight), so only blue-green is possible"
	}
	return target, nil
}

func ingressRoutesTo(ingress map[string]any, service string) bool {
	if str(ingress, "spec", "defaultBackend", "service", "name") == service {
		return true
	}
	for _, rule := range anyList(dig(ingress, "spec", "rules")) {
		for _, path := range anyList(dig(mapOf(rule), "http", "paths")) {
			if str(mapOf(path), "backend", "service", "name") == service {
				return true
			}
		}
	}
	return false
}

// ingressController names the controller behind an Ingress: its class's
// controller field, the class name itself, or the default class.
func (s *Service) ingressController(ctx context.Context, client *Client, ingress map[string]any) string {
	class := nonEmpty(str(ingress, "spec", "ingressClassName"), str(ingress, "metadata", "annotations", "kubernetes.io/ingress.class"))
	var classes list
	_ = client.Do(ctx, Request{Path: "/apis/networking.k8s.io/v1/ingressclasses"}, &classes)
	controller := ""
	for _, item := range classes.Items {
		name := str(item, "metadata", "name")
		isDefault := str(item, "metadata", "annotations", "ingressclass.kubernetes.io/is-default-class") == "true"
		if name == class || class == "" && isDefault {
			controller = str(item, "spec", "controller")
			if class == "" {
				class = name
			}
		}
	}
	text := strings.ToLower(controller + " " + class)
	switch {
	case strings.Contains(text, "ingress-nginx") || strings.Contains(controller, "k8s.io/ingress-nginx") || class == "nginx":
		return ControllerNginx
	case strings.Contains(text, "traefik"):
		return ControllerTraefik
	}
	return ""
}

// traefikGroup is the API group Traefik's CRDs are served under ("" when
// not installed).
func traefikGroup(ctx context.Context, client *Client) string {
	for _, group := range []string{"traefik.io", "traefik.containo.us"} {
		var resources map[string]any
		if client.Do(ctx, Request{Path: "/apis/" + group + "/v1alpha1"}, &resources) != nil {
			continue
		}
		for _, entry := range anyList(resources["resources"]) {
			if str(mapOf(entry), "name") == "traefikservices" {
				return group
			}
		}
	}
	return ""
}

// traefikMiddlewares turns the Ingress's router.middlewares annotation
// ("<namespace>-<name>@kubernetescrd") into IngressRoute references, so the
// route the release puts in front keeps redirects and auth.
func traefikMiddlewares(ctx context.Context, client *Client, as *Identity, group string, ingress map[string]any) ([]any, string, string) {
	value := str(ingress, "metadata", "annotations", "traefik.ingress.kubernetes.io/router.middlewares")
	if strings.TrimSpace(value) == "" {
		return nil, "", ""
	}
	var all list
	if err := client.Do(ctx, Request{Path: "/apis/" + group + "/v1alpha1/middlewares", As: as}, &all); err != nil {
		return nil, "读不到 Ingress 用到的 Traefik 中间件，无法保证灰度路由与原路由一致，可以用蓝绿切换", "The Traefik middlewares the Ingress uses cannot be read, so the canary route could differ from the original; blue-green works"
	}
	out := []any{}
	for _, ref := range strings.Split(value, ",") {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		if !strings.HasSuffix(ref, "@kubernetescrd") {
			return nil, "Ingress 用了文件或其他来源的中间件（" + ref + "），灰度路由无法引用，可以用蓝绿切换", "The Ingress uses a middleware from another provider (" + ref + ") the canary route cannot reference; blue-green works"
		}
		key := strings.TrimSuffix(ref, "@kubernetescrd")
		found := false
		for _, item := range all.Items {
			namespace, name := str(item, "metadata", "namespace"), str(item, "metadata", "name")
			if namespace+"-"+name == key {
				out = append(out, map[string]any{"name": name, "namespace": namespace})
				found = true
				break
			}
		}
		if !found {
			return nil, "找不到 Ingress 用到的中间件 " + ref + "，可以用蓝绿切换", "The middleware " + ref + " the Ingress uses was not found; blue-green works"
		}
	}
	return out, "", ""
}

// nextDeployment is the new version: a copy of the workload with the new
// image, its own selector and none of the labels the Service or the old
// Deployment select by, so the old Service and ReplicaSets never pick its
// pods up.
func nextDeployment(release Release, live map[string]any, service map[string]any, replicas int) map[string]any {
	spec, _ := deepCopy(mapOf(live["spec"])).(map[string]any)
	if spec == nil {
		spec = map[string]any{}
	}
	template := mapOf(spec["template"])
	metadata := mapOf(template["metadata"])
	if metadata == nil {
		metadata = map[string]any{}
		template["metadata"] = metadata
	}
	labels := map[string]any{}
	drop := map[string]bool{}
	for key := range mapOf(dig(service, "spec", "selector")) {
		drop[key] = true
	}
	for key := range mapOf(dig(live, "spec", "selector", "matchLabels")) {
		drop[key] = true
	}
	for key, value := range mapOf(metadata["labels"]) {
		if !drop[key] {
			labels[key] = value
		}
	}
	labels[ReleaseLabel], labels[releaseTrack] = release.ID, "next"
	metadata["labels"] = labels
	for _, entry := range anyList(dig(template, "spec", "containers")) {
		container := mapOf(entry)
		if str(container, "name") == release.Container {
			container["image"] = release.Image
		}
	}
	spec["selector"] = map[string]any{"matchLabels": map[string]any{ReleaseLabel: release.ID}}
	spec["replicas"] = replicas
	delete(spec, "paused")
	return map[string]any{
		"apiVersion": "apps/v1", "kind": "Deployment",
		"metadata": map[string]any{"name": release.NextName(), "namespace": release.Namespace, "labels": map[string]any{ReleaseLabel: release.ID, releaseOf: release.Workload}},
		"spec":     spec,
	}
}

// nextService routes to the new pods only, on the workload Service's ports.
func nextService(release Release, service map[string]any) map[string]any {
	ports := []any{}
	for _, entry := range anyList(dig(service, "spec", "ports")) {
		port := mapOf(entry)
		item := map[string]any{"port": port["port"]}
		for _, key := range []string{"name", "protocol", "targetPort", "appProtocol"} {
			if value, ok := port[key]; ok {
				item[key] = value
			}
		}
		ports = append(ports, item)
	}
	return map[string]any{
		"apiVersion": "v1", "kind": "Service",
		"metadata": map[string]any{"name": release.NextService(), "namespace": release.Namespace, "labels": map[string]any{ReleaseLabel: release.ID, releaseOf: release.Workload}},
		"spec":     map[string]any{"type": "ClusterIP", "selector": map[string]any{ReleaseLabel: release.ID}, "ports": ports},
	}
}

// nginxCanaryIngress mirrors the Ingress's paths to the Service, pointed at
// the new Service, as an ingress-nginx canary at the given weight.
func nginxCanaryIngress(release Release, ingress map[string]any, weight int) map[string]any {
	annotations := map[string]any{nginxCanary: "true", nginxWeight: strconv.Itoa(weight)}
	for key, value := range mapOf(dig(ingress, "metadata", "annotations")) {
		if strings.HasPrefix(key, "nginx.ingress.kubernetes.io/") && !strings.HasPrefix(key, "nginx.ingress.kubernetes.io/canary") {
			annotations[key] = value
		}
	}
	spec := map[string]any{"rules": canaryRules(ingress, release.Service, release.NextService())}
	if class := str(ingress, "spec", "ingressClassName"); class != "" {
		spec["ingressClassName"] = class
	} else if class := str(ingress, "metadata", "annotations", "kubernetes.io/ingress.class"); class != "" {
		annotations["kubernetes.io/ingress.class"] = class
	}
	// TLS stays with the main Ingress: the canary shares its host, and
	// copying cert-manager's annotations would order a second certificate.
	return map[string]any{
		"apiVersion": "networking.k8s.io/v1", "kind": "Ingress",
		"metadata": map[string]any{"name": release.RouteName(), "namespace": release.Namespace, "labels": map[string]any{ReleaseLabel: release.ID, releaseOf: release.Workload}, "annotations": annotations},
		"spec":     spec,
	}
}

func canaryRules(ingress map[string]any, service, next string) []any {
	rules := []any{}
	for _, entry := range anyList(dig(ingress, "spec", "rules")) {
		rule := mapOf(entry)
		paths := []any{}
		for _, item := range anyList(dig(rule, "http", "paths")) {
			path := mapOf(item)
			if str(path, "backend", "service", "name") != service {
				continue
			}
			copied, _ := deepCopy(path).(map[string]any)
			backend := mapOf(dig(copied, "backend", "service"))
			backend["name"] = next
			paths = append(paths, copied)
		}
		if len(paths) == 0 {
			continue
		}
		out := map[string]any{"http": map[string]any{"paths": paths}}
		if host := str(rule, "host"); host != "" {
			out["host"] = host
		}
		rules = append(rules, out)
	}
	return rules
}

// servicePort is the Service port an Ingress path names (number or name).
func servicePort(service map[string]any, ref map[string]any) any {
	if number := intOf(ref["number"], 0); number > 0 {
		return number
	}
	name := str(ref, "name")
	for _, entry := range anyList(dig(service, "spec", "ports")) {
		port := mapOf(entry)
		if name == "" || str(port, "name") == name {
			return intOf(port["port"], 80)
		}
	}
	return 80
}

// traefikObjects are the weighted TraefikService and the IngressRoutes
// (plain and TLS) that send the Ingress's traffic through it.
func traefikObjects(release Release, target releaseTarget, weight int) []map[string]any {
	group := target.TraefikGroup + "/v1alpha1"
	labels := map[string]any{ReleaseLabel: release.ID, releaseOf: release.Workload}
	var port any = 80
	routes := []any{}
	for _, entry := range anyList(dig(target.Ingress, "spec", "rules")) {
		rule := mapOf(entry)
		for _, item := range anyList(dig(rule, "http", "paths")) {
			path := mapOf(item)
			if str(path, "backend", "service", "name") != release.Service {
				continue
			}
			port = servicePort(target.Service, mapOf(dig(path, "backend", "service", "port")))
			match := []string{}
			if host := str(rule, "host"); host != "" {
				match = append(match, "Host(`"+host+"`)")
			}
			value := nonEmpty(str(path, "path"), "/")
			if str(path, "pathType") == "Exact" {
				match = append(match, "Path(`"+value+"`)")
			} else if value != "/" || len(match) == 0 {
				match = append(match, "PathPrefix(`"+value+"`)")
			}
			route := map[string]any{"kind": "Rule", "match": strings.Join(match, " && "), "priority": traefikRoutePr, "services": []any{map[string]any{"name": release.RouteName(), "kind": "TraefikService"}}}
			if len(target.Middlewares) > 0 {
				route["middlewares"] = target.Middlewares
			}
			routes = append(routes, route)
		}
	}
	weighted := map[string]any{
		"apiVersion": group, "kind": "TraefikService",
		"metadata": map[string]any{"name": release.RouteName(), "namespace": release.Namespace, "labels": labels},
		"spec":     map[string]any{"weighted": map[string]any{"services": traefikWeights(release, port, weight)}},
	}
	objects := []map[string]any{weighted}
	plain := target.EntryPoints
	if len(plain) == 0 {
		plain = []string{"web"}
	}
	tls := anyList(dig(target.Ingress, "spec", "tls"))
	if len(target.EntryPoints) == 0 || len(tls) == 0 {
		objects = append(objects, map[string]any{
			"apiVersion": group, "kind": "IngressRoute",
			"metadata": map[string]any{"name": release.RouteName(), "namespace": release.Namespace, "labels": labels},
			"spec":     map[string]any{"entryPoints": stringsToAny(plain), "routes": routes},
		})
	}
	if len(tls) > 0 {
		secret := str(mapOf(tls[0]), "secretName")
		secure := target.EntryPoints
		if len(secure) == 0 {
			secure = []string{"websecure"}
		}
		spec := map[string]any{"entryPoints": stringsToAny(secure), "routes": routes, "tls": map[string]any{}}
		if secret != "" {
			spec["tls"] = map[string]any{"secretName": secret}
		}
		objects = append(objects, map[string]any{
			"apiVersion": group, "kind": "IngressRoute",
			"metadata": map[string]any{"name": release.RouteName() + "-tls", "namespace": release.Namespace, "labels": labels},
			"spec":     spec,
		})
	}
	return objects
}

func traefikWeights(release Release, port any, weight int) []any {
	return []any{
		map[string]any{"name": release.Service, "port": port, "weight": 100 - weight},
		map[string]any{"name": release.NextService(), "port": port, "weight": weight},
	}
}

func stringsToAny(values []string) []any {
	out := make([]any, 0, len(values))
	for _, value := range values {
		out = append(out, value)
	}
	return out
}

// releasePaths are the API paths of a release's own objects, for cleanup.
func releasePaths(release Release) []string {
	ns := release.Namespace
	paths := []string{}
	switch release.Controller {
	case ControllerNginx:
		paths = append(paths, "/apis/networking.k8s.io/v1/namespaces/"+ns+"/ingresses/"+release.RouteName())
	case ControllerTraefik:
		base := "/apis/" + nonEmpty(release.TraefikGroup, "traefik.io") + "/v1alpha1/namespaces/" + ns
		paths = append(paths, base+"/ingressroutes/"+release.RouteName(), base+"/ingressroutes/"+release.RouteName()+"-tls", base+"/traefikservices/"+release.RouteName())
	}
	return paths
}

func nextPaths(release Release) []string {
	ns := release.Namespace
	return []string{"/apis/apps/v1/namespaces/" + ns + "/deployments/" + release.NextName(), "/api/v1/namespaces/" + ns + "/services/" + release.NextService()}
}

func deleteQuiet(ctx context.Context, client *Client, as *Identity, path string) error {
	err := client.Do(ctx, Request{Method: "DELETE", Path: path, Query: url.Values{"propagationPolicy": {"Background"}}, As: as}, nil)
	if err != nil && isNotFound(err) {
		return nil
	}
	return err
}

func isNotFound(err error) bool {
	var status *StatusError
	return errors.As(err, &status) && status.Code == 404
}
