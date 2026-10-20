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
