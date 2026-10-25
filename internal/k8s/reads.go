package k8s

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/url"
	"sort"
	"strings"
	"sync"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/goccy/go-yaml"
)

// ListOptions narrows a list.
type ListOptions struct {
	Namespace     string
	LabelSelector string
	FieldSelector string
	Limit         int
	Continue      string
}

// ListResult is one page of a list, redacted.
type ListResult struct {
	Resource        Resource         `json:"resource"`
	Items           []map[string]any `json:"items"`
	Continue        string           `json:"continue,omitempty"`
	ResourceVersion string           `json:"resourceVersion,omitempty"`
}

var nameOrSelector = func(value string) bool {
	return len(value) <= 512 && !strings.ContainsAny(value, "\n\r\x00")
}

func (s *Service) resolve(ctx context.Context, user hosts.User, clusterID, resourceName string) (Cluster, Resource, *Client, error) {
	cluster, err := s.Cluster(ctx, user, clusterID)
	if err != nil {
		return Cluster{}, Resource{}, nil, err
	}
	resource, ok := LookupResource(resourceName)
	if !ok {
		return Cluster{}, Resource{}, nil, fmt.Errorf("%w: unknown resource %q", ErrInvalid, resourceName)
	}
	client, err := s.client(ctx, cluster)
	if err != nil {
		return Cluster{}, Resource{}, nil, err
	}
	return cluster, resource, client, nil
}

// List reads one page as the user; the cluster's RBAC decides.
func (s *Service) List(ctx context.Context, user hosts.User, clusterID, resourceName string, options ListOptions) (ListResult, error) {
	cluster, resource, client, err := s.resolve(ctx, user, clusterID, resourceName)
	if err != nil {
		return ListResult{}, err
	}
	if !nameOrSelector(options.LabelSelector) || !nameOrSelector(options.FieldSelector) || !nameOrSelector(options.Continue) {
		return ListResult{}, ErrInvalid
	}
	query := url.Values{}
	limit := options.Limit
	if limit <= 0 || limit > 1000 {
		limit = 500
	}
	query.Set("limit", fmt.Sprint(limit))
	for key, value := range map[string]string{"labelSelector": options.LabelSelector, "fieldSelector": options.FieldSelector, "continue": options.Continue} {
		if value != "" {
			query.Set(key, value)
		}
	}
	var list struct {
		Metadata struct {
			ResourceVersion string `json:"resourceVersion"`
			Continue        string `json:"continue"`
		} `json:"metadata"`
		Items []map[string]any `json:"items"`
	}
	namespace := ""
	if resource.Namespaced {
		namespace = options.Namespace
	}
	if err := client.Do(ctx, Request{Path: resource.Path(namespace, ""), Query: query, As: s.Identity(ctx, user)}, &list); err != nil {
		return ListResult{}, translate(err)
	}
	out := ListResult{Resource: resource, Items: make([]map[string]any, 0, len(list.Items)), Continue: list.Metadata.Continue, ResourceVersion: list.Metadata.ResourceVersion}
	// A member's namespace list holds its own projects only.
	onlyProjects := user.Role == RoleMember && resource.Name == "namespaces"
	var visible []string
	if onlyProjects {
		visible = s.memberNamespaces(ctx, cluster, s.username(ctx, user))
	}
	for _, item := range list.Items {
		if onlyProjects && !contains(visible, str(item, "metadata", "name")) {
			continue
		}
		item["kind"], item["apiVersion"] = resource.Kind, resource.APIVersion()
		out.Items = append(out.Items, Redact(item))
	}
	return out, nil
}

// Detail is one object with what explains it.
type Detail struct {
	Resource Resource         `json:"resource"`
	Object   map[string]any   `json:"object"`
	YAML     string           `json:"yaml"`
	Events   []map[string]any `json:"events"`
	// Pods selected by a workload or service.
	Pods []map[string]any `json:"pods,omitempty"`
	// ManagedBy names Helm, Argo CD or Flux when they own the object.
	ManagedBy string `json:"managedBy,omitempty"`
	// Diagnoses explain failures found in the object, its pods and events.
	Diagnoses []Diagnosis `json:"diagnoses"`
	// Usage is a node's live CPU and memory use (metrics-server), when known.
	Usage *NodeUsage `json:"usage,omitempty"`
}

// NodeUsage is what a node uses now, as Kubernetes quantities.
type NodeUsage struct {
	CPU    string `json:"cpu"`
	Memory string `json:"memory"`
}

// Get reads one object as the user.
func (s *Service) Get(ctx context.Context, user hosts.User, clusterID, resourceName, namespace, name string) (Detail, error) {
	_, resource, client, err := s.resolve(ctx, user, clusterID, resourceName)
	if err != nil {
		return Detail{}, err
	}
	if !segment.MatchString(name) || (namespace != "" && !segment.MatchString(namespace)) || (resource.Namespaced && namespace == "") {
		return Detail{}, ErrInvalid
	}
	if !resource.Namespaced {
		namespace = ""
	}
	as := s.Identity(ctx, user)
	var object map[string]any
	if err := client.Do(ctx, Request{Path: resource.Path(namespace, name), As: as}, &object); err != nil {
		return Detail{}, translate(err)
	}
	object["kind"], object["apiVersion"] = resource.Kind, resource.APIVersion()
	detail := Detail{Resource: resource, Object: Redact(object), ManagedBy: ManagedBy(object), Events: []map[string]any{}}
	detail.YAML = ToYAML(detail.Object)
	// The object's events, its pods and (for a node) its usage are read side
	// by side: one after another they took a round trip each.
	pods, _ := LookupResource("pods")
	var podList list
	podsOK := false
	fetches := []func(){}
	if resource.Name != "events" {
		fetches = append(fetches, func() { detail.Events = s.eventsFor(ctx, client, as, resource.Kind, namespace, name) })
	}
	switch selector := podSelector(object); {
	case selector != "":
		fetches = append(fetches, func() {
			podsOK = client.Do(ctx, Request{Path: pods.Path(namespace, ""), Query: url.Values{"labelSelector": {selector}, "limit": {"200"}}, As: as}, &podList) == nil
		})
	case resource.Kind == "PersistentVolumeClaim":
		// A claim shows the pods that mount it (they hold it while it is
		// being deleted).
		fetches = append(fetches, func() {
			var all list
			if client.Do(ctx, Request{Path: pods.Path(namespace, ""), Query: url.Values{"limit": {"500"}}, As: as}, &all) != nil {
				return
			}
			podsOK = true
			for _, pod := range all.Items {
				if contains(claimNames(map[string]any{"kind": "Pod", "spec": pod["spec"]}), name) {
					podList.Items = append(podList.Items, pod)
				}
			}
		})
	case resource.Kind == "Node":
		// A node shows every pod scheduled on it and its live usage.
		fetches = append(fetches, func() {
			podsOK = client.Do(ctx, Request{Path: pods.Path("", ""), Query: url.Values{"fieldSelector": {"spec.nodeName=" + name}, "limit": {"500"}}, As: as}, &podList) == nil
		}, func() {
			var metrics map[string]any
			if client.Do(ctx, Request{Path: "/apis/metrics.k8s.io/v1beta1/nodes/" + name, As: as}, &metrics) == nil {
				detail.Usage = &NodeUsage{CPU: str(metrics, "usage", "cpu"), Memory: str(metrics, "usage", "memory")}
			}
		})
	}
	concurrently(fetches...)
	if podsOK {
		detail.Pods = []map[string]any{}
		for _, pod := range podList.Items {
			pod["kind"], pod["apiVersion"] = "Pod", "v1"
			detail.Pods = append(detail.Pods, Redact(pod))
		}
	}
	events := detail.Events
	if len(detail.Pods) > 0 && resource.Kind != "Node" {
		// Scheduling and mount failures are reported on the pods.
		names := map[string]bool{}
		for _, pod := range detail.Pods {
			names[str(pod, "metadata", "name")] = true
		}
		eventsResource, _ := LookupResource("events")
		var all list
		if client.Do(ctx, Request{Path: eventsResource.Path(namespace, ""), Query: url.Values{"fieldSelector": {"type=Warning"}, "limit": {"300"}}, As: as}, &all) == nil {
			for _, event := range all.Items {
				if names[str(event, "involvedObject", "name")] || strings.HasPrefix(str(event, "involvedObject", "name"), name+"-") {
					events = append(events, event)
				}
			}
		}
	}
	detail.Diagnoses = Diagnose(detail.Object, detail.Pods, events)
	if detail.Diagnoses == nil {
		detail.Diagnoses = []Diagnosis{}
	}
	return detail, nil
}

func (s *Service) eventsFor(ctx context.Context, client *Client, as *Identity, kind, namespace, name string) []map[string]any {
	events, _ := LookupResource("events")
	selector := "involvedObject.kind=" + kind + ",involvedObject.name=" + name
	var list struct {
		Items []map[string]any `json:"items"`
	}
	if err := client.Do(ctx, Request{Path: events.Path(namespace, ""), Query: url.Values{"fieldSelector": {selector}, "limit": {"100"}}, As: as}, &list); err != nil {
		return []map[string]any{}
	}
	sort.Slice(list.Items, func(i, j int) bool { return eventTime(list.Items[i]) > eventTime(list.Items[j]) })
	out := make([]map[string]any, 0, len(list.Items))
	for _, item := range list.Items {
		out = append(out, Redact(item))
	}
	return out
}

func eventTime(event map[string]any) string {
	for _, key := range []string{"lastTimestamp", "eventTime", "firstTimestamp"} {
		if value, _ := event[key].(string); value != "" {
			return value
		}
	}
	metadata, _ := event["metadata"].(map[string]any)
	value, _ := metadata["creationTimestamp"].(string)
	return value
}

// podSelector turns a workload's or service's selector into a label selector.
func podSelector(object map[string]any) string {
	kind, _ := object["kind"].(string)
	spec, _ := object["spec"].(map[string]any)
	var labels map[string]any
	switch kind {
	case "Service":
		labels, _ = spec["selector"].(map[string]any)
	case "Deployment", "StatefulSet", "DaemonSet", "ReplicaSet", "Job":
		selector, _ := spec["selector"].(map[string]any)
		labels, _ = selector["matchLabels"].(map[string]any)
	}
	if len(labels) == 0 {
		return ""
	}
	parts := make([]string, 0, len(labels))
	for key, value := range labels {
		parts = append(parts, fmt.Sprintf("%s=%v", key, value))
	}
	sort.Strings(parts)
	return strings.Join(parts, ",")
}

// ToYAML renders an object for display, with the usual top-level order.
func ToYAML(object map[string]any) string {
	var out strings.Builder
	order := []string{"apiVersion", "kind", "metadata", "type", "spec", "data", "stringData", "binaryData", "status"}
	seen := map[string]bool{}
	write := func(key string) {
		value, ok := object[key]
		if !ok || seen[key] {
			return
		}
		seen[key] = true
		data, err := yaml.MarshalWithOptions(map[string]any{key: wholeNumbers(value)}, yaml.IndentSequence(true))
		if err == nil {
			out.Write(data)
		}
	}
	for _, key := range order {
		write(key)
	}
	rest := make([]string, 0)
	for key := range object {
		if !seen[key] {
			rest = append(rest, key)
		}
	}
	sort.Strings(rest)
	for _, key := range rest {
		write(key)
	}
	return out.String()
}

// Subscribe checks that the user may watch the list (as the cluster decides)
// and subscribes it to the shared watch.
func (s *Service) Subscribe(ctx context.Context, user hosts.User, clusterID, resourceName, namespace string) (<-chan Event, func(), error) {
	cluster, resource, _, err := s.resolve(ctx, user, clusterID, resourceName)
	if err != nil {
		return nil, nil, err
	}
	if !Watchable(resource) {
		return nil, nil, fmt.Errorf("%w: %s cannot be watched", ErrInvalid, resource.Name)
	}
	if !resource.Namespaced {
		namespace = ""
	}
	if namespace != "" && !segment.MatchString(namespace) {
		return nil, nil, ErrInvalid
	}
	if user.Role == RoleMember && resource.Name == "namespaces" {
		// The namespace list holds a member's own projects only.
		events, cancel := s.watchHub().subscribe(cluster, resource, "")
		filtered, stop := filterEvents(events, s.memberNamespaces(ctx, cluster, s.username(ctx, user)), "name")
		return filtered, func() { stop(); cancel() }, nil
	}
	if user.Role == RoleMember && namespace == "" && resource.Namespaced {
		// Members have no cluster-wide read: they share the cluster-wide
		// watch, filtered to the projects they may watch (design §6).
		var allowed []string
		for _, project := range s.memberNamespaces(ctx, cluster, s.username(ctx, user)) {
			if ok, err := s.Can(ctx, user, cluster, "watch", resource, project); err == nil && ok {
				allowed = append(allowed, project)
			}
		}
		if len(allowed) == 0 {
			return nil, nil, ErrDenied
		}
		events, cancel := s.watchHub().subscribe(cluster, resource, "")
		filtered, stop := filterEvents(events, allowed, "namespace")
		return filtered, func() { stop(); cancel() }, nil
	}
	allowed, err := s.Can(ctx, user, cluster, "watch", resource, namespace)
	if err != nil {
		return nil, nil, translate(err)
	}
	if !allowed {
		return nil, nil, ErrDenied
	}
	events, cancel := s.watchHub().subscribe(cluster, resource, namespace)
	return events, cancel, nil
}

// filterEvents passes on only the objects whose metadata field ("namespace",
// or "name" for namespaces themselves) is one of the given namespaces. The
// output closes when the input does (a slow subscriber) or after stop.
func filterEvents(in <-chan Event, namespaces []string, field string) (<-chan Event, func()) {
	keep := func(object map[string]any) bool { return contains(namespaces, str(object, "metadata", field)) }
	out := make(chan Event, subscriberBuffer)
	done := make(chan struct{})
	var once sync.Once
	go func() {
		defer close(out)
		for {
			var event Event
			select {
			case next, open := <-in:
				if !open {
					return
				}
				event = next
			case <-done:
				return
			}
			switch {
			case event.Type == "RESET":
				items := make([]map[string]any, 0, len(event.Items))
				for _, item := range event.Items {
					if keep(item) {
						items = append(items, item)
					}
				}
				event.Items = items
			case event.Object != nil && !keep(event.Object):
				continue
			}
			select {
			case out <- event:
			case <-done:
				return
			}
		}
	}()
	return out, func() { once.Do(func() { close(done) }) }
}

// translate maps API answers to the module's errors.
func translate(err error) error {
	var status *StatusError
	if errors.As(err, &status) {
		switch status.Code {
		case 401:
			return fmt.Errorf("%w: 面板账号的令牌已失效，请在集群设置里重新接入 / the panel token was rejected", ErrNotReady)
		case 403:
			return fmt.Errorf("%w: %s", ErrDenied, status.Message)
		case 404:
			return notFoundf("%s", status.Message)
		}
	}
	return err
}

// wholeNumbers turns JSON numbers without a fraction back into integers, so
// YAML shows "replicas: 2" rather than "replicas: 2.0".
func wholeNumbers(value any) any {
	switch typed := value.(type) {
	case float64:
		if typed == math.Trunc(typed) && math.Abs(typed) < 1<<53 {
			return int64(typed)
		}
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[key] = wholeNumbers(item)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for index, item := range typed {
			out[index] = wholeNumbers(item)
		}
		return out
	}
	return value
}
