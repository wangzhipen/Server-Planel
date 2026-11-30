package web

import (
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
)

// v8RoutePermission is the single Gateway policy table. A route in the API
// contract takes its permission from the contract (generated); the
// hand-written rules below cover only routes outside the contract, and
// TestEveryRegisteredV8RouteHasPolicy keeps every registered route covered.
func v8RoutePermission(path, method string) (string, bool) {
	if permission, ok := contractRoutePermission(path, method); ok {
		return permission, true
	}
	return handWrittenRoutePermission(path, method)
}

type contractPattern struct {
	segments   []string
	literals   int
	permission string
}

var contractPatterns = func() map[string][]contractPattern {
	out := map[string][]contractPattern{}
	for _, route := range generated.Routes() {
		segments := strings.Split(strings.Trim(route.Path, "/"), "/")
		literals := 0
		for _, segment := range segments {
			if !strings.HasPrefix(segment, "{") {
				literals++
			}
		}
		out[route.Method] = append(out[route.Method], contractPattern{segments: segments, literals: literals, permission: route.Permission})
	}
	return out
}()

// contractRoutePermission finds the contract route for a request; when
// several patterns match, the one with the most literal segments wins
// (/hosts/{hostId}/database/connection over /hosts/{hostId}/{kind}/{name}).
func contractRoutePermission(path, method string) (string, bool) {
	segments := strings.Split(strings.Trim(path, "/"), "/")
	best, found := -1, ""
	for _, pattern := range contractPatterns[method] {
		if len(pattern.segments) != len(segments) || pattern.literals <= best {
			continue
		}
		matched := true
		for index, segment := range pattern.segments {
			if strings.HasPrefix(segment, "{") {
				if segments[index] == "" {
					matched = false
					break
				}
				continue
			}
			if segment != segments[index] {
				matched = false
				break
			}
		}
		if matched {
			best, found = pattern.literals, pattern.permission
		}
	}
	return found, best >= 0
}

func requiresHostPermission(permission string) bool {
	permission = strings.ToLower(strings.TrimSpace(permission))
	return permission == "host.read" || permission == "host.write" || strings.HasPrefix(permission, "host.")
}

// handWrittenRoutePermission covers the few routes outside the API contract
// (WebSocket streams, panel release and HTTPS settings, probes, runtime
// metadata, Agent enrollment). A route added to the contract takes its
// permission from there; do not add contract routes here.
func handWrittenRoutePermission(path, method string) (string, bool) {
	if strings.HasPrefix(path, "/ws/v8/k8s/clusters/") && strings.HasSuffix(path, "/terminal") && method == http.MethodGet {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/ws/v8/") && method == http.MethodGet {
		return "host-access", true
	}
	if (path == "/api/v8/settings/panel-backups/copies" || path == "/api/v8/settings/panel-backups/copies/enroll" || path == "/api/v8/settings/panel-backups/copies/download") && method == http.MethodPost || strings.HasPrefix(path, "/api/v8/settings/panel-backups/copies/") && method == http.MethodDelete {
		return "admin", true
	}
	if path == "/api/v8/settings/panel-backups" && (method == http.MethodGet || method == http.MethodPost) || path == "/api/v8/settings/panel-backups/download" && method == http.MethodPost || path == "/api/v8/settings/upgrade-check" && method == http.MethodGet || path == "/api/v8/settings/panel-release" && method == http.MethodGet || path == "/api/v8/settings/panel-release/rollback" && method == http.MethodPost {
		return "admin", true
	}
	if path == "/api/v8/settings/panel-update" && (method == http.MethodGet || method == http.MethodPut) || (path == "/api/v8/settings/panel-update/check" || path == "/api/v8/settings/panel-update/upgrade") && method == http.MethodPost {
		return "admin", true
	}
	if path == "/api/v8/settings/https" && (method == http.MethodGet || method == http.MethodPut) || (path == "/api/v8/settings/https/certificate" || path == "/api/v8/settings/https/acme") && (method == http.MethodPost || method == http.MethodDelete) {
		return "admin", true
	}
	// The probe map is outside the contract; the rest of probes is in it.
	if path == "/api/v8/probe/map" && method == http.MethodGet {
		return "admin", true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/probe/map/locations/"); ok && rest != "" && !strings.Contains(rest, "/") && method == http.MethodPut {
		return "admin", true
	}
	if (path == "/api/v8/runtime" || path == "/api/v8/runtime/events") && method == http.MethodGet {
		return "authenticated", true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/hosts/"); ok {
		if _, after, found := strings.Cut(rest, "/"); found {
			if (after == "blackbox" && method == http.MethodGet) ||
				(strings.HasPrefix(after, "blackbox/") && after != "blackbox/seal" && !strings.Contains(strings.TrimPrefix(after, "blackbox/"), "/") && method == http.MethodGet) ||
				(after == "blackbox/seal" && method == http.MethodPost) {
				return "host-access", true
			}
		}
	}
	if path == "/api/v8/agent/enrollment-token" && method == http.MethodPost {
		return "admin", true
	}
	if path == "/api/v8/agent/windows/bootstrap.ps1" && method == http.MethodGet {
		return "admin", true
	}
	if path == "/api/v8/alert-center/policies" && (method == http.MethodGet || method == http.MethodPut) {
		return "admin", true
	}
	if path == "/api/v8/alert-center/policies/rotate-token" && method == http.MethodPost {
		return "admin", true
	}
	if path == "/api/v8/account/logins" && method == http.MethodGet {
		return "authenticated", true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/users/"); ok && rest != "" {
		parts := strings.Split(rest, "/")
		if len(parts) == 2 && parts[0] != "" && parts[1] == "clone-access" && method == http.MethodPost {
			return "admin", true
		}
		if len(parts) == 3 && parts[0] == "invites" && parts[1] != "" && parts[2] == "resend" && method == http.MethodPost {
			return "admin", true
		}
	}
	if path == "/api/v8/tasks/bulk" && method == http.MethodPost {
		return "authenticated", true
	}
	if path == "/api/v8/tasks/retention/prune" && method == http.MethodPost {
		return "admin", true
	}
	if path == "/api/v8/tasks/concurrency" && method == http.MethodPut {
		return "admin", true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/tasks/"); ok && rest != "" {
		parts := strings.Split(rest, "/")
		if len(parts) == 1 && parts[0] != "" && method == http.MethodDelete {
			return "authenticated", true
		}
		if len(parts) == 2 && parts[0] != "" && (parts[1] == "pause" || parts[1] == "resume") && method == http.MethodPost {
			return "authenticated", true
		}
		if len(parts) == 2 && parts[0] != "" && parts[1] == "schedule" && method == http.MethodPatch {
			return "authenticated", true
		}
	}
	if path == "/api/v8/vmlab/quota" {
		if method == http.MethodGet {
			return "authenticated", true
		}
		if method == http.MethodPut {
			return "admin", true
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/vmlab/instances/"); ok && rest != "" {
		parts := strings.Split(rest, "/")
		if len(parts) == 2 && parts[0] != "" {
			switch parts[1] {
			case "force-stop", "autostart", "resize", "media", "egress", "ttl":
				if method == http.MethodPost {
					return "authenticated", true
				}
			case "stats", "vnc":
				if method == http.MethodGet {
					return "authenticated", true
				}
			case "snapshots", "backups":
				if method == http.MethodGet || method == http.MethodPost {
					return "authenticated", true
				}
			}
		}
		if len(parts) == 3 && parts[0] != "" && (parts[1] == "snapshots" || parts[1] == "backups") && parts[2] != "" && method == http.MethodDelete {
			return "authenticated", true
		}
		if len(parts) == 4 && parts[0] != "" && parts[1] == "snapshots" && parts[2] != "" && parts[3] == "revert" && method == http.MethodPost {
			return "authenticated", true
		}
	}
	return "", false
}

// restrictedAccountAllowed lists what an account that must change its
// password (or enable MFA) may still reach.
func restrictedAccountAllowed(path string) bool {
	return path == "/api/v8/session" || path == "/api/v8/account" || strings.HasPrefix(path, "/api/v8/account/") || path == "/api/v8/runtime/modules" || path == "/api/v8/features"
}

func readOnlyAllowed(path, method string) bool {
	// A read-only account may see a blueprint plan (design B), not run it.
	if method == http.MethodPost && strings.HasPrefix(path, "/api/v8/blueprints/") && strings.HasSuffix(path, "/plan") && strings.Count(path, "/") == 5 {
		return true
	}
	if method == http.MethodPost && strings.HasPrefix(path, "/api/v8/hosts/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/hosts/"), "/")
		if len(parts) == 4 && parts[0] != "" && parts[1] == "database" && parts[2] == "data" && (parts[3] == "tables" || parts[3] == "columns" || parts[3] == "query") {
			return true
		}
		// The Redis manager carries reads and changes in one POST; its
		// handler refuses changes from read-only accounts and view-level
		// members.
		if len(parts) == 2 && parts[0] != "" && parts[1] == "redis" {
			return true
		}
	}
	if strings.HasPrefix(path, "/ws/") {
		return false
	}
	if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
		return true
	}
	for _, prefix := range []string{"/api/v8/account", "/api/v8/ai/chat", "/api/v8/ai/conversations", "/api/v8/ai/memory", "/api/v8/ai/diagnostics"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	// Marking notifications read/unread only changes the caller's own state.
	return strings.HasPrefix(path, "/api/v8/notifications/read") || strings.HasPrefix(path, "/api/v8/notifications/unread")
}

// auditorAllowed is everything an auditor account (审计员, LA5) may call:
// reading audit records, host events, operational logs, recordings, reports
// and the audit health, checking evidence and seal files, and its own
// session and account. Nothing that changes anything.
func auditorAllowed(path, method string) bool {
	if restrictedAccountAllowed(path) || strings.HasPrefix(path, "/api/v8/notifications/read") || strings.HasPrefix(path, "/api/v8/notifications/unread") {
		return true
	}
	if path == "/api/v8/account" || strings.HasPrefix(path, "/api/v8/account/") {
		return true
	}
	if method == http.MethodPost {
		switch path {
		case "/api/v8/audit/evidence/verify", "/api/v8/audit/seals/verify", "/api/v8/audit/health":
			return true
		}
		if strings.HasPrefix(path, "/api/v8/hosts/") && strings.HasSuffix(path, "/log-audit/verify") {
			return true
		}
		return false
	}
	if method != http.MethodGet && method != http.MethodHead {
		return false
	}
	for _, prefix := range []string{"/api/v8/audit", "/api/v8/log-audit", "/api/v8/log-search", "/api/v8/terminal/recordings", "/api/v8/desktop/recordings", "/api/v8/notifications", "/api/v8/runtime"} {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	switch path {
	case "/api/v8/hosts", "/api/v8/terminal/recording-settings", "/api/v8/desktop/recording-settings":
		return true
	}
	if strings.HasPrefix(path, "/api/v8/hosts/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/hosts/"), "/")
		if len(parts) >= 2 && parts[0] != "" && (parts[1] == "log-audit" || parts[1] == "log-sources") {
			return true
		}
	}
	return false
}
