package k8s

import (
	"regexp"
	"strings"
)

// Hidden replaces every secret value the redactor removes.
const Hidden = "[REDACTED]"

var sensitiveKey = regexp.MustCompile(`(?i)(password|passwd|pwd|secret|token|credential|api[_-]?key|access[_-]?key|private[_-]?key|\.key$|\.pem$|auth|cert)`)

// SensitiveKey reports a ConfigMap key or env var name that looks like it
// holds a credential.
func SensitiveKey(name string) bool { return sensitiveKey.MatchString(name) }

// Redact returns a copy of a Kubernetes object that is safe to hand to the
// browser, the AI, MCP or the audit log:
//   - Secret data/stringData values are replaced (keys are kept);
//   - ConfigMap values under credential-like keys are replaced;
//   - literal env values with credential-like names are replaced;
//   - managedFields and the last-applied annotation are dropped (the latter
//     carries the full original object, Secret values included).
func Redact(object map[string]any) map[string]any {
	if object == nil {
		return nil
	}
	out := deepCopy(object).(map[string]any)
	kind, _ := out["kind"].(string)
	if metadata, ok := out["metadata"].(map[string]any); ok {
		delete(metadata, "managedFields")
		if annotations, ok := metadata["annotations"].(map[string]any); ok {
			delete(annotations, "kubectl.kubernetes.io/last-applied-configuration")
			for key := range annotations {
				if SensitiveKey(key) && !strings.Contains(key, "kubernetes.io/") {
					annotations[key] = Hidden
				}
			}
		}
	}
	switch kind {
	case "Secret":
		for _, field := range []string{"data", "stringData"} {
			if values, ok := out[field].(map[string]any); ok {
				for key := range values {
					values[key] = Hidden
				}
			}
		}
	case "ConfigMap":
		for _, field := range []string{"data", "binaryData"} {
			if values, ok := out[field].(map[string]any); ok {
				for key := range values {
					if SensitiveKey(key) {
						values[key] = Hidden
					}
				}
			}
		}
	}
	redactPodSpecs(out)
	return out
}

// redactPodSpecs walks to every pod spec (Pod, workload templates, CronJob
// job templates) and hides credential-like literal env values.
func redactPodSpecs(node any) {
	switch value := node.(type) {
	case map[string]any:
		for key, child := range value {
			if key == "containers" || key == "initContainers" || key == "ephemeralContainers" {
				if list, ok := child.([]any); ok {
					for _, item := range list {
						if container, ok := item.(map[string]any); ok {
							redactEnv(container)
						}
					}
				}
				continue
			}
			redactPodSpecs(child)
		}
	case []any:
		for _, child := range value {
			redactPodSpecs(child)
		}
	}
}

func redactEnv(container map[string]any) {
	env, _ := container["env"].([]any)
	for _, item := range env {
		variable, ok := item.(map[string]any)
		if !ok {
			continue
		}
		name, _ := variable["name"].(string)
		if _, literal := variable["value"]; literal && SensitiveKey(name) {
			variable["value"] = Hidden
		}
	}
	// A container command line can carry a password too (--password=x).
	for _, field := range []string{"command", "args"} {
		list, _ := container[field].([]any)
		for i, item := range list {
			if text, ok := item.(string); ok {
				list[i] = redactArg(text)
			}
		}
	}
}

var argSecret = regexp.MustCompile(`(?i)^(--?[a-z0-9_.-]*(?:password|passwd|secret|token|api[_-]?key)[a-z0-9_.-]*=).+$`)

func redactArg(text string) string {
	return argSecret.ReplaceAllString(text, "${1}"+Hidden)
}

func deepCopy(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		out := make(map[string]any, len(typed))
		for key, child := range typed {
			out[key] = deepCopy(child)
		}
		return out
	case []any:
		out := make([]any, len(typed))
		for i, child := range typed {
			out[i] = deepCopy(child)
		}
		return out
	default:
		return typed
	}
}
