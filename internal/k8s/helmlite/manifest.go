package helmlite

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
)

// Manifest is one rendered object.
type Manifest struct {
	Source string // template path
	Text   string
	Object map[string]any
	Kind   string
	Name   string
	// Hook events ("pre-install", ...); empty for ordinary objects.
	Hooks          []string
	Weight         int
	DeletePolicies []string
}

var separator = regexp.MustCompile(`(?m)^---[ \t]*(#.*)?$`)

// installOrder is Helm's kind order for installs (unknown kinds last).
var installOrder = []string{
	"PriorityClass", "Namespace", "NetworkPolicy", "ResourceQuota", "LimitRange", "PodSecurityPolicy", "PodDisruptionBudget",
	"ServiceAccount", "Secret", "SecretList", "ConfigMap", "StorageClass", "PersistentVolume", "PersistentVolumeClaim",
	"CustomResourceDefinition", "ClusterRole", "ClusterRoleList", "ClusterRoleBinding", "ClusterRoleBindingList",
	"Role", "RoleList", "RoleBinding", "RoleBindingList", "Service", "DaemonSet", "Pod", "ReplicationController",
	"ReplicaSet", "Deployment", "HorizontalPodAutoscaler", "StatefulSet", "Job", "CronJob", "IngressClass", "Ingress", "APIService",
}

func orderOf(kind string) int {
	for index, item := range installOrder {
		if item == kind {
			return index
		}
	}
	return len(installOrder)
}

// Split parses rendered templates into objects in install order; NOTES.txt
// is returned separately. Objects without a namespace get the release's
// when namespaced(apiVersion, kind) says so.
func Split(rendered map[string]string, namespace string, namespaced func(apiVersion, kind string) bool) ([]Manifest, string, error) {
	var notes string
	sources := make([]string, 0, len(rendered))
	for source := range rendered {
		sources = append(sources, source)
	}
	sort.Strings(sources)
	var out []Manifest
	for _, source := range sources {
		text := rendered[source]
		if strings.HasSuffix(source, "/NOTES.txt") || strings.HasSuffix(source, "/notes.txt") {
			notes = text
			continue
		}
		if !strings.HasSuffix(source, ".yaml") && !strings.HasSuffix(source, ".yml") && !strings.HasSuffix(source, ".tpl") && !strings.HasSuffix(source, ".json") {
			continue
		}
		for _, document := range separator.Split(text, -1) {
			if strings.TrimSpace(stripComments(document)) == "" {
				continue
			}
			var parsed any
			if err := yaml.Unmarshal([]byte(document), &parsed); err != nil {
				return nil, notes, fmt.Errorf("%s: invalid YAML: %v", source, err)
			}
			object, ok := normalizeObject(parsed).(map[string]any)
			if !ok || len(object) == 0 {
				continue
			}
			kind, _ := object["kind"].(string)
			apiVersion, _ := object["apiVersion"].(string)
			metadata, _ := object["metadata"].(map[string]any)
			if kind == "" || apiVersion == "" || metadata == nil {
				return nil, notes, fmt.Errorf("%s: an object without apiVersion, kind or metadata", source)
			}
			name, _ := metadata["name"].(string)
			if _, set := metadata["namespace"]; !set && namespaced != nil && namespaced(apiVersion, kind) {
				metadata["namespace"] = namespace
			}
			manifest := Manifest{Source: source, Text: strings.TrimSpace(document), Object: object, Kind: kind, Name: name}
			annotations, _ := metadata["annotations"].(map[string]any)
			if hooks, _ := annotations["helm.sh/hook"].(string); hooks != "" {
				for _, hook := range strings.Split(hooks, ",") {
					manifest.Hooks = append(manifest.Hooks, strings.TrimSpace(hook))
				}
				manifest.Weight, _ = strconv.Atoi(fmt.Sprint(annotations["helm.sh/hook-weight"]))
				if policies, _ := annotations["helm.sh/hook-delete-policy"].(string); policies != "" {
					for _, policy := range strings.Split(policies, ",") {
						manifest.DeletePolicies = append(manifest.DeletePolicies, strings.TrimSpace(policy))
					}
				} else {
					manifest.DeletePolicies = []string{"before-hook-creation"}
				}
			}
			out = append(out, manifest)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].Weight != out[j].Weight && len(out[i].Hooks) > 0 && len(out[j].Hooks) > 0 {
			return out[i].Weight < out[j].Weight
		}
		return orderOf(out[i].Kind) < orderOf(out[j].Kind)
	})
	return out, notes, nil
}

// normalizeObject is normalize without the number conversion: rendered
// objects keep their integers (replicas: 1, not 1.0).
func normalizeObject(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		for key, item := range typed {
			typed[key] = normalizeObject(item)
		}
		return typed
	case map[any]any:
		out := make(map[string]any, len(typed))
		for key, item := range typed {
			out[fmt.Sprint(key)] = normalizeObject(item)
		}
		return out
	case []any:
		for index, item := range typed {
			typed[index] = normalizeObject(item)
		}
		return typed
	case uint64:
		return int64(typed)
	default:
		return value
	}
}

func stripComments(text string) string {
	var lines []string
	for _, line := range strings.Split(text, "\n") {
		if !strings.HasPrefix(strings.TrimSpace(line), "#") {
			lines = append(lines, line)
		}
	}
	return strings.Join(lines, "\n")
}

// HasHook reports whether a manifest runs at an event.
func (m Manifest) HasHook(event string) bool {
	for _, hook := range m.Hooks {
		if hook == event {
			return true
		}
	}
	return false
}

// ManifestText joins ordinary objects as "helm get manifest" shows them.
func ManifestText(manifests []Manifest) string {
	var builder strings.Builder
	for _, manifest := range manifests {
		if len(manifest.Hooks) > 0 {
			continue
		}
		builder.WriteString("---\n# Source: " + manifest.Source + "\n" + manifest.Text + "\n")
	}
	return builder.String()
}

// ParseManifestText reads a release's manifest back into objects.
func ParseManifestText(text string) ([]map[string]any, error) {
	var out []map[string]any
	for _, document := range separator.Split(text, -1) {
		if strings.TrimSpace(stripComments(document)) == "" {
			continue
		}
		var parsed any
		if err := yaml.Unmarshal([]byte(document), &parsed); err != nil {
			return nil, err
		}
		if object, ok := normalizeObject(parsed).(map[string]any); ok && len(object) > 0 {
			out = append(out, object)
		}
	}
	return out, nil
}
