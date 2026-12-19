package k8s

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// SystemNamespace holds what the panel deploys into a cluster (monitoring,
// temporary jobs) and its own service account.
const SystemNamespace = "server-panel-system"

// allowedSubresources are the only subresources the panel may reach.
// nodes/proxy, pods/proxy, serviceaccounts/token and CSR approval are never
// reachable: each of them hands out more power than the caller's own RBAC
// shows at a glance.
var allowedSubresources = map[string]bool{
	"log": true, "exec": true, "attach": true, "scale": true, "status": true,
	"eviction": true, "ephemeralcontainers": true, "binding": false,
}

var segment = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,253}$`)

// AllowPath is the transport-level allowlist every request passes. The
// typed API only builds allowed paths; this check makes sure a bug or a
// crafted name cannot turn the client into a general API proxy.
func AllowPath(method, path string, query url.Values) error {
	if path == "" || !strings.HasPrefix(path, "/") || strings.Contains(path, "//") || strings.ContainsAny(path, "?#%\\") {
		return ErrPathDenied
	}
	parts := strings.Split(strings.Trim(path, "/"), "/")
	for _, part := range parts {
		if part == "." || part == ".." || !segment.MatchString(part) {
			return ErrPathDenied
		}
	}
	read := method == http.MethodGet
	switch path {
	case "/version", "/api", "/apis", "/healthz", "/readyz", "/livez":
		if read {
			return nil
		}
		return ErrPathDenied
	}
	var rest []string
	switch {
	case len(parts) >= 2 && parts[0] == "api" && parts[1] == "v1":
		rest = parts[2:]
	case len(parts) >= 3 && parts[0] == "apis":
		rest = parts[3:]
	case len(parts) == 2 && parts[0] == "apis" && read:
		return nil // group discovery
	default:
		return ErrPathDenied
	}
	if len(rest) == 0 {
		if read {
			return nil // version discovery
		}
		return ErrPathDenied
	}
	namespace := ""
	// namespaces/{ns}/status and /finalize are subresources of a namespace,
	// not a resource inside it.
	if rest[0] == "namespaces" && len(rest) >= 3 && !(len(rest) == 3 && (rest[2] == "status" || rest[2] == "finalize")) {
		namespace, rest = rest[1], rest[2:]
	}
	// The Prometheus HTTP API through the service proxy: a few read-only
	// endpoints of the panel's own Prometheus. An imported one is allowed by
	// the client that registered it (Client.allowProxy).
	if rest[0] == "services" && len(rest) > 3 && rest[2] == "proxy" {
		if namespace == SystemNamespace && strings.HasPrefix(rest[1], "prometheus") && read && prometheusAPI[strings.Join(rest[3:], "/")] {
			return nil
		}
		// The log store's query endpoint (log retention).
		if namespace == logRetentionNS && rest[1] == logRetentionService+":9428" && read && strings.Join(rest[3:], "/") == "select/logsql/query" {
			return nil
		}
		return ErrPathDenied
	}
	resource, name, sub := rest[0], "", ""
	if len(rest) >= 2 {
		name = rest[1]
	}
	if len(rest) >= 3 {
		sub = rest[2]
	}
	if len(rest) > 3 {
		return ErrPathDenied
	}
	switch resource {
	case "tokenreviews", "subjectaccessreviews", "localsubjectaccessreviews":
		return ErrPathDenied
	}
	if resource == "serviceaccounts" && sub == "token" {
		return ErrPathDenied
	}
	if sub == "" {
		return nil
	}
	if sub == "proxy" {
		// Only the panel's own Prometheus, for monitoring queries.
		if resource == "services" && namespace == SystemNamespace && strings.HasPrefix(name, "prometheus") {
			return nil
		}
		return ErrPathDenied
	}
	if resource == "namespaces" && sub == "finalize" {
		return ErrPathDenied
	}
	if resource == "certificatesigningrequests" {
		return ErrPathDenied
	}
	if !allowedSubresources[sub] {
		return ErrPathDenied
	}
	return nil
}

// prometheusAPI are the Prometheus endpoints the panel reads.
var prometheusAPI = map[string]bool{
	"api/v1/query": true, "api/v1/query_range": true, "api/v1/status/buildinfo": true, "api/v1/targets": true, "-/ready": true,
}

// proxyAllowed checks a path against an extra allowed Prometheus service
// ("namespace/name:port"), registered when an existing Prometheus is used.
func proxyAllowed(path, allowed string) bool {
	if allowed == "" {
		return false
	}
	namespace, service, _ := strings.Cut(allowed, "/")
	prefix := "/api/v1/namespaces/" + namespace + "/services/" + service + "/proxy/"
	rest, ok := strings.CutPrefix(path, prefix)
	return ok && prometheusAPI[rest]
}
