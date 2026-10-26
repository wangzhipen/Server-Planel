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

// v8RoutePermission is the single Gateway policy table. It is intentionally
// independent from Gin route registration so the contract coverage test can
// verify every generated V8 route is fail-closed and authorized.
func handWrittenRoutePermission(path, method string) (string, bool) {
	if rest, ok := strings.CutPrefix(path, "/api/v8/hosts/"); ok && strings.HasSuffix(rest, "/redis") && strings.Count(rest, "/") == 1 && rest != "/redis" && method == http.MethodPost {
		return "host-access", true
	}
	if path == "/api/v8/vmlab/images" || path == "/api/v8/vmlab/capacity" || path == "/api/v8/vmlab/instances" || path == "/api/v8/vmlab/networks" {
		if method == http.MethodGet {
			return "authenticated", true
		}
		if method == http.MethodPost && path == "/api/v8/vmlab/networks" {
			return "admin", true
		}
		if method == http.MethodPost && path == "/api/v8/vmlab/instances" {
			return "authenticated", true
		}
		return "authenticated", false
	}
	if strings.HasPrefix(path, "/api/v8/vmlab/images/") && strings.HasSuffix(path, "/download") && method == http.MethodPost {
		return "authenticated", strings.TrimSuffix(strings.TrimPrefix(path, "/api/v8/vmlab/images/"), "/download") != ""
	}
	if strings.HasPrefix(path, "/api/v8/vmlab/instances/") && method == http.MethodPost {
		rest := strings.TrimPrefix(path, "/api/v8/vmlab/instances/")
		parts := strings.Split(rest, "/")
		if len(parts) == 2 && parts[0] != "" && (parts[1] == "start" || parts[1] == "stop" || parts[1] == "restart" || parts[1] == "reconcile" || parts[1] == "delete" || parts[1] == "workspace-host") {
			return "authenticated", true
		}
		return "authenticated", false
	}
	if path == "/api/v8/runtime/modules" && method == http.MethodGet {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/api/v8/monitoring/") && method == http.MethodGet {
		if strings.HasSuffix(path, "/current") || strings.HasSuffix(path, "/range") {
			return "host-access", true
		}
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/ws/v8/desktop/") && method == http.MethodGet {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/ws/v8/k8s/clusters/") && strings.HasSuffix(path, "/terminal") && method == http.MethodGet {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/ws/v8/vmlab/instances/") && method == http.MethodGet {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/ws/v8/") && method == http.MethodGet {
		return "host-access", true
	}
	if strings.HasPrefix(path, "/api/v8/hosts/") && strings.HasSuffix(path, "/desktop/provision") && method == http.MethodPost {
		return "admin", true
	}
	if strings.HasPrefix(path, "/api/v8/hosts/") && (strings.HasSuffix(path, "/desktop/capabilities") || strings.HasSuffix(path, "/desktop/status") || strings.HasSuffix(path, "/desktop/sessions")) {
		if method == http.MethodGet || method == http.MethodPost {
			return "host-access", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/desktop/sessions/") {
		if method == http.MethodGet || method == http.MethodDelete {
			return "authenticated", true
		}
	}
	if path == "/api/v8/tasks" && method == http.MethodGet || path == "/api/v8/audit" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/diagnostics/sqlite" && method == http.MethodGet {
		return "admin", true
	}
	if (path == "/api/v8/audit/retention" && method == http.MethodGet) || (path == "/api/v8/audit/retention/prune" && method == http.MethodPost) {
		return "admin", true
	}
	if path == "/api/v8/notifications/read-state" && method == http.MethodGet || path == "/api/v8/notifications/read" && method == http.MethodPost || path == "/api/v8/notifications/read-all" && method == http.MethodPost {
		return "authenticated", true
	}
	if (path == "/api/v8/notifications/webhook" && (method == http.MethodGet || method == http.MethodPut)) || (path == "/api/v8/notifications/webhook/test" && method == http.MethodPost) {
		return "admin", true
	}
	if strings.HasPrefix(path, "/api/v8/notifications/read/") && method == http.MethodDelete {
		return "authenticated", strings.TrimPrefix(path, "/api/v8/notifications/read/") != ""
	}
	if strings.HasPrefix(path, "/api/v8/tasks/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/tasks/"), "/")
		if len(parts) == 1 && method == http.MethodGet || len(parts) == 2 && parts[1] == "logs" && method == http.MethodGet || len(parts) == 2 && (parts[1] == "cancel" || parts[1] == "retry") && method == http.MethodPost {
			return "authenticated", parts[0] != ""
		}
	}
	if path == "/api/v8/transfers" && (method == http.MethodGet || method == http.MethodPost) {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/api/v8/transfers/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/transfers/"), "/")
		if len(parts) == 1 && method == http.MethodGet || len(parts) == 2 && (parts[1] == "start" || parts[1] == "resume" || parts[1] == "cancel") && method == http.MethodPost {
			return "authenticated", parts[0] != ""
		}
	}
	if path == "/api/v8/users" {
		if method == http.MethodGet || method == http.MethodPost {
			return "admin", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/users/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/users/"), "/")
		if len(parts) == 1 && (method == http.MethodPut || method == http.MethodDelete) || len(parts) == 2 && parts[1] == "password" && method == http.MethodPut || len(parts) == 2 && parts[1] == "hosts" && (method == http.MethodGet || method == http.MethodPost) || len(parts) == 3 && parts[1] == "hosts" && method == http.MethodDelete || len(parts) == 2 && parts[1] == "access" && method == http.MethodGet {
			return "admin", parts[0] != ""
		}
	}
	if path == "/api/v8/settings/panel" && (method == http.MethodGet || method == http.MethodPut) {
		return "admin", true
	}
	if path == "/api/v8/market/catalog" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/k8s/monitoring/grafana" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/k8s/yaml" && method == http.MethodPost {
		return "authenticated", true
	}
	if (path == "/api/v8/k8s/convert/apps" && method == http.MethodGet) || (path == "/api/v8/k8s/convert" && method == http.MethodPost) {
		return "authenticated", true
	}
	// Backups hold Secrets: administrators only.
	if (path == "/api/v8/k8s/backups" && method == http.MethodGet) || (method == http.MethodPost && (path == "/api/v8/k8s/backups/delete" || path == "/api/v8/k8s/backup-schedules/delete" || path == "/api/v8/k8s/backup-targets" || path == "/api/v8/k8s/backup-targets/delete")) {
		return "admin", true
	}
	if path == "/api/v8/k8s/clusters" {
		switch method {
		case http.MethodGet:
			return "authenticated", true
		case http.MethodPost:
			return "admin", true
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/k8s/clusters/"); ok {
		// Reads are checked per cluster by the K8s service and then by the
		// cluster's own RBAC; cluster management is administrator-only.
		parts := strings.Split(rest, "/")
		if parts[0] != "" {
			switch {
			case len(parts) == 1 && (method == http.MethodPatch || method == http.MethodDelete):
				return "admin", true
			case len(parts) == 2 && (parts[1] == "reconnect" || parts[1] == "unlock" || parts[1] == "renew-certificates") && method == http.MethodPost:
				return "admin", true
			case len(parts) == 3 && parts[1] == "migrate" && parts[2] == "check" && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 2 && parts[1] == "mirrors" && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "images" && (parts[2] == "search" || parts[2] == "tags") && method == http.MethodGet:
				return "authenticated", true
			// Writes are open to every signed-in user here: the K8s policy
			// layer and then the cluster's RBAC decide per object.
			case len(parts) == 2 && (parts[1] == "plan" || parts[1] == "apply" || parts[1] == "action" || parts[1] == "delete" || parts[1] == "expand" || parts[1] == "migrate") && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 2 && (parts[1] == "tasks" || parts[1] == "config-users" || parts[1] == "projects") && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 4 && parts[1] == "tasks" && parts[2] != "" && parts[3] != "" && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 2 && parts[1] == "secret-value" && method == http.MethodPost:
				return "authenticated", true
			// Container files: the K8s service and the cluster's RBAC (pods/exec) decide.
			case len(parts) == 2 && parts[1] == "files" && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "files" && (parts[2] == "download" && method == http.MethodGet || (parts[2] == "upload" || parts[2] == "delete") && method == http.MethodPost):
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "config" && (parts[2] == "plan" || parts[2] == "apply") && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "projects" && (parts[2] == "plan" || parts[2] == "apply" || parts[2] == "delete") && method == http.MethodPost:
				return "admin", true
			case len(parts) == 2 && (parts[1] == "network" || parts[1] == "registries") && method == http.MethodGet:
				return "authenticated", true
			// Helm: the K8s policy layer and the cluster's RBAC decide per object.
			case len(parts) == 3 && parts[1] == "helm" && (parts[2] == "releases" || parts[2] == "release") && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "helm" && (parts[2] == "chart" || parts[2] == "plan" || parts[2] == "apply" || parts[2] == "uninstall") && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 4 && parts[1] == "helm" && parts[2] == "rollback" && (parts[3] == "plan" || parts[3] == "apply") && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "registries" && (parts[2] == "plan" || parts[2] == "apply") && method == http.MethodPost:
				return "authenticated", true
			case len(parts) == 2 && (parts[1] == "backups" || parts[1] == "restore" || parts[1] == "backup-schedules") && method == http.MethodPost:
				return "admin", true
			// Add-ons write cluster-wide objects; routes change the panel's Nginx.
			case len(parts) == 2 && (parts[1] == "addons" || parts[1] == "routes") && method == http.MethodPost:
				return "admin", true
			case len(parts) == 2 && parts[1] == "upgrade" && (method == http.MethodGet || method == http.MethodPost):
				return "admin", true
			case len(parts) == 3 && parts[1] == "nodes" && (parts[2] == "join" && (method == http.MethodGet || method == http.MethodPost) || parts[2] == "remove" && method == http.MethodPost):
				return "admin", true
			case len(parts) == 3 && parts[1] == "routes" && parts[2] == "remove" && method == http.MethodPost:
				return "admin", true
			case len(parts) == 2 && parts[1] == "monitoring" && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 2 && parts[1] == "monitoring" && method == http.MethodDelete:
				return "admin", true
			case len(parts) == 3 && parts[1] == "monitoring" && (parts[2] == "query" && method == http.MethodGet):
				return "authenticated", true
			case len(parts) == 3 && parts[1] == "monitoring" && (parts[2] == "preflight" && method == http.MethodGet || (parts[2] == "plan" || parts[2] == "apply" || parts[2] == "connect" || parts[2] == "refresh") && method == http.MethodPost || parts[2] == "rules" && method == http.MethodPut):
				return "admin", true
			case len(parts) == 2 && (parts[1] == "history" || parts[1] == "storage" || parts[1] == "logs") && method == http.MethodGet:
				return "authenticated", true
			case method == http.MethodGet && len(parts) == 2 && (parts[1] == "overview" || parts[1] == "watch"):
				return "authenticated", true
			case method == http.MethodGet && (len(parts) == 3 || len(parts) == 4) && parts[1] == "resources" && parts[2] != "" && parts[len(parts)-1] != "":
				return "authenticated", true
			}
		}
	}
	if path == "/api/v8/port-mappings" {
		switch method {
		case http.MethodGet:
			return "authenticated", true
		case http.MethodPost:
			return "admin", true
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/port-mappings/"); ok && rest != "" {
		id, action, _ := strings.Cut(rest, "/")
		if id != "" && !strings.Contains(action, "/") && ((action == "" && (method == http.MethodPatch || method == http.MethodDelete)) || (action == "test" && method == http.MethodPost)) {
			return "admin", true
		}
	}
	if path == "/api/v8/settings/panel-backups" && (method == http.MethodGet || method == http.MethodPost) || path == "/api/v8/settings/panel-backups/download" && method == http.MethodPost || path == "/api/v8/settings/upgrade-check" && method == http.MethodGet || path == "/api/v8/settings/panel-release" && method == http.MethodGet || path == "/api/v8/settings/panel-release/rollback" && method == http.MethodPost || path == "/api/v8/settings/panel-logs" && method == http.MethodGet {
		return "admin", true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/alert-center/events/"); ok && strings.HasSuffix(rest, "/context") && strings.Count(rest, "/") == 1 && rest != "/context" && method == http.MethodGet {
		return "authenticated", true
	}
	if (path == "/api/v8/alert-center/insights" || path == "/api/v8/alert-center/log-clusters") && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/batch-exec" && method == http.MethodPost || strings.HasPrefix(path, "/api/v8/batch-exec/") && strings.Count(path, "/") == 4 && method == http.MethodGet {
		return "admin", true
	}
	if path == "/api/v8/terminal/recordings" && method == http.MethodGet || path == "/api/v8/terminal/recording-settings" && method == http.MethodPut {
		return "admin", true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/terminal/recordings/"); ok && rest != "" {
		id, tail, _ := strings.Cut(rest, "/")
		if id != "" && (tail == "" && method == http.MethodDelete || tail == "cast" && method == http.MethodGet) {
			return "admin", true
		}
	}
	if path == "/api/v8/account/api-tokens" && (method == http.MethodGet || method == http.MethodPost) || strings.HasPrefix(path, "/api/v8/account/api-tokens/") && strings.Count(path, "/") == 5 && method == http.MethodDelete {
		return "authenticated", true
	}
	if path == "/api/v8/settings/https" && (method == http.MethodGet || method == http.MethodPut) || path == "/api/v8/settings/https/certificate" && (method == http.MethodPost || method == http.MethodDelete) {
		return "admin", true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/probe/"); ok {
		parts := strings.Split(rest, "/")
		switch {
		case rest == "nodes" && method == http.MethodGet,
			rest == "test" && method == http.MethodPost,
			rest == "settings" && (method == http.MethodGet || method == http.MethodPut),
			rest == "quota" && method == http.MethodGet,
			rest == "alerts" && method == http.MethodGet,
			rest == "block" && method == http.MethodPost,
			rest == "checks" && (method == http.MethodGet || method == http.MethodPost),
			len(parts) == 2 && parts[0] == "checks" && parts[1] != "" && (method == http.MethodGet || method == http.MethodPut || method == http.MethodDelete),
			len(parts) == 3 && parts[0] == "checks" && parts[1] != "" && parts[2] == "run" && method == http.MethodPost,
			rest == "status-pages" && (method == http.MethodGet || method == http.MethodPost),
			len(parts) == 2 && parts[0] == "status-pages" && parts[1] != "" && (method == http.MethodPut || method == http.MethodDelete),
			rest == "map" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "map" && parts[1] == "locations" && parts[2] != "" && method == http.MethodPut:
			return "admin", true
		}
	}
	if (path == "/api/v8/desktop/rdp-enable" || path == "/api/v8/desktop/desktop-install" || path == "/api/v8/desktop/accounts" || strings.HasPrefix(path, "/api/v8/desktop/accounts/") && strings.Count(path, "/") == 5) && method == http.MethodPost {
		return "admin", true
	}
	if (path == "/api/v8/docker/stats" || path == "/api/v8/cron/status" || path == "/api/v8/cron/log" || path == "/api/v8/cron/log/clear") && method == http.MethodPost {
		return "admin", true
	}
	if rest, ok := strings.CutPrefix(path, "/api/v8/site-ssl/"); ok {
		switch {
		case rest == "certs" && method == http.MethodGet,
			(rest == "inspect" || rest == "request" || rest == "upload" || rest == "options" || rest == "renew" || rest == "remove" || rest == "settings" || rest == "settings/save") && method == http.MethodPost:
			return "admin", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/security/") {
		rest := strings.TrimPrefix(path, "/api/v8/security/")
		parts := strings.Split(rest, "/")
		switch {
		case (rest == "overview" || rest == "events" || rest == "whitelist" || rest == "jobs" || rest == "settings" || rest == "components" || rest == "report") && method == http.MethodGet,
			rest == "batches" && method == http.MethodPost,
			len(parts) == 2 && parts[0] == "policies" && (parts[1] == "ssh" || parts[1] == "firewall" || parts[1] == "hardening") && (method == http.MethodGet || method == http.MethodPost),
			len(parts) == 3 && parts[0] == "policies" && (parts[1] == "ssh" || parts[1] == "firewall" || parts[1] == "hardening") && parts[2] == "preview" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "resources" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "tamper" && (method == http.MethodGet || method == http.MethodPost),
			len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "guard" && (method == http.MethodGet || method == http.MethodPost),
			(rest == "speedtest" || rest == "sites/optimize") && method == http.MethodPost,
			rest == "agents" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "precheck" && method == http.MethodGet,
			rest == "whitelist" && method == http.MethodPost,
			rest == "settings" && method == http.MethodPut,
			len(parts) == 2 && parts[0] == "jobs" && parts[1] != "" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "events" && parts[1] != "" && parts[2] == "file" && method == http.MethodPost,
			len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "tools" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "scans" && method == http.MethodPost,
			len(parts) == 5 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "tools" && parts[3] != "" && parts[4] == "install" && method == http.MethodPost,
			len(parts) == 4 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "reports" && parts[3] != "" && method == http.MethodGet,
			len(parts) == 4 && parts[0] == "hosts" && parts[1] != "" && parts[2] == "fail2ban" && (parts[3] == "setup" || parts[3] == "refresh" || parts[3] == "ban") && method == http.MethodPost,
			len(parts) == 2 && parts[0] == "events" && parts[1] != "" && method == http.MethodGet,
			len(parts) == 3 && parts[0] == "events" && parts[1] != "" && parts[2] == "status" && method == http.MethodPost,
			len(parts) == 2 && parts[0] == "whitelist" && parts[1] != "" && method == http.MethodDelete:
			return "admin", true
		}
	}
	if path == "/api/v8/features" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/software/catalog" && method == http.MethodGet || path == "/api/v8/software/tasks" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/software/tasks" && method == http.MethodPost || path == "/api/v8/software/installed" && method == http.MethodGet || path == "/api/v8/software/preflight" && method == http.MethodPost || path == "/api/v8/software/compatibility" && method == http.MethodGet {
		return "host-access", true
	}
	if strings.HasPrefix(path, "/api/v8/software/tasks/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/software/tasks/"), "/")
		if len(parts) == 1 && method == http.MethodGet || len(parts) == 2 && parts[1] == "logs" && method == http.MethodGet || len(parts) == 2 && parts[1] == "events" && method == http.MethodGet || len(parts) == 2 && (parts[1] == "start" || parts[1] == "cancel") && method == http.MethodPost {
			return "authenticated", parts[0] != ""
		}
	}
	if permission, covered := v8DatabaseRoutePermission(path, method); covered {
		return permission, true
	}
	if path == "/api/v8/session" && method == http.MethodGet {
		return "authenticated", true
	}
	if (path == "/api/v8/runtime" || path == "/api/v8/runtime/events") && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/agent/enrollment-token" && method == http.MethodPost {
		return "admin", true
	}
	if path == "/api/v8/agent/windows/bootstrap.ps1" && method == http.MethodGet {
		return "admin", true
	}
	if path == "/api/v8/credentials" {
		switch method {
		case http.MethodGet:
			return "authenticated", true
		case http.MethodPost:
			return "authenticated", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/credentials/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/credentials/"), "/")
		if len(parts) == 1 && parts[0] != "" && method == http.MethodPatch {
			return "admin", true
		}
		if len(parts) == 1 && parts[0] != "" && method == http.MethodDelete {
			return "authenticated", true
		}
	}
	if path == "/api/v8/dashboard/operations" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/backups" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/backups/artifacts" && (method == http.MethodGet || method == http.MethodPost) {
		return "authenticated", true
	}
	if path == "/api/v8/backups/preflight" && method == http.MethodPost {
		return "authenticated", true
	}
	if path == "/api/v8/backups/plans" && method == http.MethodPost {
		return "authenticated", true
	}
	if path == "/api/v8/backups/restore-plans" && method == http.MethodPost {
		return "authenticated", true
	}
	if path == "/api/v8/backups/policies" && (method == http.MethodGet || method == http.MethodPost) {
		return "authenticated", true
	}
	if path == "/api/v8/backups/storage" && method == http.MethodGet {
		return "authenticated", true
	}
	if strings.HasPrefix(path, "/api/v8/backups/artifacts/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/backups/artifacts/"), "/")
		if len(parts) == 1 && (method == http.MethodGet || method == http.MethodDelete) {
			return "authenticated", true
		}
		if len(parts) == 2 && (parts[1] == "verify" || parts[1] == "restore") && method == http.MethodPost {
			return "authenticated", true
		}
		if len(parts) == 2 && parts[1] == "download" && method == http.MethodGet {
			return "authenticated", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/backups/restores/") && method == http.MethodGet {
		if strings.TrimPrefix(path, "/api/v8/backups/restores/") != "" && !strings.Contains(strings.TrimPrefix(path, "/api/v8/backups/restores/"), "/") {
			return "authenticated", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/backups/tasks/") && method == http.MethodPost {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/backups/tasks/"), "/")
		if len(parts) == 2 && (parts[1] == "cancel" || parts[1] == "retry") {
			return "authenticated", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/backups/restores/") && method == http.MethodPost {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/backups/restores/"), "/")
		if len(parts) == 2 && (parts[1] == "cancel" || parts[1] == "retry" || parts[1] == "rollback") {
			return "authenticated", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/backups/policies/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/backups/policies/"), "/")
		if len(parts) == 1 && (method == http.MethodPatch || method == http.MethodDelete) {
			return "authenticated", true
		}
		if len(parts) == 2 && (parts[1] == "enable" || parts[1] == "disable") && method == http.MethodPost {
			return "authenticated", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/apps") {
		switch {
		case path == "/api/v8/apps" && method == http.MethodGet:
			return "authenticated", true
		case strings.HasPrefix(path, "/api/v8/apps/templates/") && method == http.MethodGet:
			return "authenticated", true
		case path == "/api/v8/apps/preflight" && method == http.MethodPost:
			return "authenticated", true
		case path == "/api/v8/apps/install" && method == http.MethodPost:
			return "admin", true
		case path == "/api/v8/apps/instances" && method == http.MethodGet:
			return "authenticated", true
		case strings.HasPrefix(path, "/api/v8/apps/instances/"):
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/apps/instances/"), "/")
			if len(parts) == 1 && method == http.MethodGet {
				return "authenticated", true
			}
			if len(parts) == 2 && parts[1] == "logs" && method == http.MethodGet {
				return "authenticated", true
			}
			if len(parts) == 2 && (parts[1] == "actions" || parts[1] == "config" || parts[1] == "upgrade" || parts[1] == "rollback" || parts[1] == "uninstall") && (method == http.MethodPost || method == http.MethodPatch) {
				return "admin", true
			}
			if len(parts) == 2 && parts[1] == "deployments" && method == http.MethodGet {
				return "authenticated", true
			}
		}
	}
	if path == "/api/v8/hosts" {
		switch method {
		case http.MethodGet:
			return "authenticated", true
		case http.MethodPost:
			return "admin", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/hosts/") {
		suffix := strings.TrimPrefix(path, "/api/v8/hosts/")
		parts := strings.Split(suffix, "/")
		if len(parts) >= 2 {
			switch {
			case len(parts) == 3 && parts[1] == "agent" && parts[2] == "enrollment-token" && method == http.MethodPost:
				return "admin", true
			case len(parts) == 3 && parts[1] == "operations" && method == http.MethodPost:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "market" && (parts[2] == "check" || parts[2] == "installed") && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "market" && (parts[2] == "install" || parts[2] == "uninstall") && method == http.MethodPost:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "docker" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "docker" && method == http.MethodPost:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "docker" && parts[2] == "logs" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "files" && parts[2] == "download" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "capabilities" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "workspace" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "monitor" && parts[2] == "current" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 3 && parts[1] == "monitor" && parts[2] == "history" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 2 && parts[1] == "services" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 4 && parts[1] == "services" && parts[3] == "logs" && method == http.MethodGet:
				return "host-access", true
			case len(parts) == 4 && parts[1] == "services" && (parts[3] == "restart" || parts[3] == "action") && method == http.MethodPost:
				return "host-access", true
			}
		}
		if len(parts) == 1 {
			switch method {
			case http.MethodGet:
				return "authenticated", true
			case http.MethodPatch, http.MethodDelete:
				return "admin", true
			}
		}
	}
	if strings.HasPrefix(path, "/api/v8/ai/") {
		switch path {
		case "/api/v8/ai/diagnostics/stream":
			return "host-access", method == http.MethodPost
		case "/api/v8/ai/usage", "/api/v8/ai/reports", "/api/v8/ai/traces":
			return "admin", method == http.MethodGet
		case "/api/v8/ai/budget":
			return "admin", method == http.MethodPut
		case "/api/v8/ai/automation", "/api/v8/ai/host-policy", "/api/v8/ai/runbooks", "/api/v8/ai/fallback", "/api/v8/ai/tasks":
			return "admin", method == http.MethodGet || method == http.MethodPut
		case "/api/v8/ai/automation/inspection":
			return "admin", method == http.MethodPost
		case "/api/v8/ai/knowledge":
			if method == http.MethodGet {
				return "authenticated", true
			}
			return "admin", method == http.MethodPost
		case "/api/v8/ai/models":
			// Everyone picks from the configured models; admins edit them.
			if method == http.MethodGet {
				return "authenticated", true
			}
			return "admin", method == http.MethodPut
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/conversations/"); ok && strings.HasSuffix(rest, "/case") && strings.Count(rest, "/") == 1 && rest != "/case" {
			return "admin", method == http.MethodPost
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/reports/"); ok && strings.HasSuffix(rest, "/feedback") && strings.Count(rest, "/") == 1 && rest != "/feedback" {
			return "admin", method == http.MethodPost
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/reports/"); ok && rest != "" && !strings.Contains(rest, "/") {
			return "admin", method == http.MethodGet || method == http.MethodDelete
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/traces/"); ok && rest != "" && !strings.Contains(rest, "/") {
			return "admin", method == http.MethodGet
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/runbooks/"); ok && strings.HasSuffix(rest, "/run") && strings.Count(rest, "/") == 1 && rest != "/run" {
			return "admin", method == http.MethodPost
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/tasks/"); ok && strings.HasSuffix(rest, "/run") && strings.Count(rest, "/") == 1 {
			return "admin", method == http.MethodPost
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/knowledge/"); ok && rest != "" && !strings.Contains(rest, "/") {
			return "admin", method == http.MethodDelete
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/ai/knowledge/"); ok && strings.HasSuffix(rest, "/confirm") && strings.Count(rest, "/") == 1 {
			return "admin", method == http.MethodPost
		}
		switch path {
		case "/api/v8/ai/chat":
			return "authenticated", method == http.MethodPost
		case "/api/v8/ai/diagnostics":
			return "host-access", method == http.MethodPost
		case "/api/v8/ai/providers":
			if method == http.MethodGet {
				return "authenticated", true
			}
			if method == http.MethodPost {
				return "admin", true
			}
		case "/api/v8/ai/conversations":
			if method == http.MethodGet || method == http.MethodPost {
				return "authenticated", true
			}
		case "/api/v8/ai/memory":
			if method == http.MethodGet || method == http.MethodPost {
				return "authenticated", true
			}
		case "/api/v8/ai/ops/plans":
			if method == http.MethodPost {
				return "authenticated", true
			}
		}
		if strings.HasPrefix(path, "/api/v8/ai/ops/plans/") {
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/ai/ops/plans/"), "/")
			if len(parts) == 1 && parts[0] != "" && method == http.MethodGet {
				return "authenticated", true
			}
			if len(parts) == 2 && parts[0] != "" && (parts[1] == "execute" || parts[1] == "observe" || parts[1] == "cancel") && method == http.MethodPost {
				return "authenticated", true
			}
		}
		if strings.HasPrefix(path, "/api/v8/ai/conversations/") {
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/ai/conversations/"), "/")
			if len(parts) == 1 && (method == http.MethodGet || method == http.MethodPatch || method == http.MethodDelete) {
				return "authenticated", true
			}
			if len(parts) == 2 && parts[0] != "" && parts[1] == "compression" && (method == http.MethodGet || method == http.MethodPost) {
				return "authenticated", true
			}
		}
		if strings.HasPrefix(path, "/api/v8/ai/actions/") {
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/ai/actions/"), "/")
			if len(parts) == 2 && parts[0] != "" && (parts[1] == "confirm" || parts[1] == "reject") && method == http.MethodPost {
				return "authenticated", true
			}
		}
		if strings.HasPrefix(path, "/api/v8/ai/memory/") {
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/ai/memory/"), "/")
			if len(parts) == 1 && parts[0] != "" && method == http.MethodDelete {
				return "authenticated", true
			}
		}
		if strings.HasPrefix(path, "/api/v8/ai/providers/") {
			parts := strings.Split(strings.TrimPrefix(path, "/api/v8/ai/providers/"), "/")
			switch {
			case len(parts) == 1 && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 1 && (method == http.MethodPatch || method == http.MethodDelete):
				return "admin", true
			case len(parts) == 2 && parts[1] == "models" && method == http.MethodGet:
				return "authenticated", true
			case len(parts) == 2 && parts[1] == "capability" && (method == http.MethodGet || method == http.MethodPost):
				return "admin", true
			case len(parts) == 2 && parts[1] == "capability-override" && (method == http.MethodGet || method == http.MethodPost || method == http.MethodDelete):
				return "admin", true
			case len(parts) == 2 && parts[1] == "test" && method == http.MethodPost:
				return "admin", true
			}
		}
	}
	if strings.HasPrefix(path, "/api/v8/mcp/") {
		if path == "/api/v8/mcp/tokens" || path == "/api/v8/mcp/servers" {
			return "admin", method == http.MethodGet || method == http.MethodPost
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/mcp/tokens/"); ok && rest != "" && !strings.Contains(rest, "/") {
			return "admin", method == http.MethodDelete || method == http.MethodPatch
		}
		if path == "/api/v8/mcp/calls" || path == "/api/v8/mcp/approvals" {
			return "admin", method == http.MethodGet
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/mcp/approvals/"); ok && rest != "" && !strings.Contains(rest, "/") {
			return "admin", method == http.MethodPost
		}
		if rest, ok := strings.CutPrefix(path, "/api/v8/mcp/servers/"); ok && rest != "" {
			parts := strings.Split(rest, "/")
			if len(parts) == 1 {
				return "admin", method == http.MethodPut || method == http.MethodDelete
			}
			return "admin", len(parts) == 2 && parts[1] == "test" && method == http.MethodPost
		}
		if path == "/api/v8/mcp/invoke" && method == http.MethodPost {
			return "host-access", true
		}
		if (path == "/api/v8/mcp/contract" || path == "/api/v8/mcp/tools" || path == "/api/v8/mcp/connectors") && method == http.MethodGet {
			return "authenticated", true
		}
		if path == "/api/v8/mcp/connectors" && method == http.MethodPost {
			return "admin", true
		}
		if strings.HasPrefix(path, "/api/v8/mcp/connectors/") && (method == http.MethodPatch || method == http.MethodDelete) {
			return "admin", true
		}
	}
	if path == "/api/v8/plugins" {
		if method == http.MethodGet {
			return "authenticated", true
		}
		if method == http.MethodPost {
			return "admin", true
		}
	}
	if strings.HasPrefix(path, "/api/v8/plugins/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/plugins/"), "/")
		switch {
		case len(parts) == 1 && method == http.MethodGet:
			return "authenticated", true
		case len(parts) == 1 && method == http.MethodDelete:
			return "admin", true
		case len(parts) == 2 && parts[1] == "contract" && method == http.MethodGet:
			return "authenticated", true
		case len(parts) == 2 && parts[1] == "state" && method == http.MethodPatch:
			return "admin", true
		}
	}
	if path == "/api/v8/deployments/catalog" && method == http.MethodGet {
		return "authenticated", true
	}
	if path == "/api/v8/deployments" {
		if method == http.MethodGet {
			return "authenticated", true
		}
		if method == http.MethodPost {
			return "admin", true
		}
	}
	if path == "/api/v8/deployments/plan" && method == http.MethodPost {
		return "host-access", true
	}
	if strings.HasPrefix(path, "/api/v8/deployments/") {
		parts := strings.Split(strings.TrimPrefix(path, "/api/v8/deployments/"), "/")
		switch {
		case len(parts) == 1 && method == http.MethodGet:
			return "authenticated", true
		case len(parts) == 2 && parts[1] == "logs" && method == http.MethodGet:
			return "authenticated", true
		case len(parts) == 2 && (parts[1] == "start" || parts[1] == "rollback" || parts[1] == "cancel" || parts[1] == "retry") && method == http.MethodPost:
			return "admin", true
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

// v8DatabaseRoutePermission mirrors the generated database contract exactly.
// Keep unknown database paths fail-closed; a broad prefix check would allow a
// future typo or unsupported verb to bypass the gateway policy table.
func v8DatabaseRoutePermission(path, method string) (string, bool) {
	const prefix = "/api/v8/hosts/"
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	parts := strings.Split(strings.TrimPrefix(path, prefix), "/")
	if len(parts) < 3 || parts[0] == "" || parts[1] != "database" {
		return "", false
	}
	nonEmpty := func(value string) bool { return strings.TrimSpace(value) != "" }
	switch {
	case len(parts) == 3 && parts[2] == "connection" && (method == http.MethodGet || method == http.MethodPut):
		return "host-access", true
	case len(parts) == 4 && parts[2] == "data" && nonEmpty(parts[3]) && method == http.MethodPost:
		return "host-access", true
	case len(parts) == 3 && parts[2] == "test" && method == http.MethodPost:
		return "host-access", true
	case len(parts) == 3 && parts[2] == "databases" && (method == http.MethodGet || method == http.MethodPost):
		return "host-access", true
	case len(parts) == 4 && parts[2] == "databases" && method == http.MethodDelete && nonEmpty(parts[3]):
		return "host-access", true
	case len(parts) == 3 && parts[2] == "users" && (method == http.MethodGet || method == http.MethodPost):
		return "host-access", true
	case len(parts) == 4 && parts[2] == "users" && method == http.MethodDelete && nonEmpty(parts[3]):
		return "host-access", true
	case len(parts) == 5 && parts[2] == "users" && nonEmpty(parts[3]) && parts[4] == "password" && method == http.MethodPut:
		return "host-access", true
	case len(parts) == 5 && parts[2] == "users" && nonEmpty(parts[3]) && parts[4] == "permissions" && (method == http.MethodGet || method == http.MethodPost):
		return "host-access", true
	case len(parts) == 3 && parts[2] == "backup" && method == http.MethodPost:
		return "host-access", true
	case len(parts) == 3 && parts[2] == "restore" && method == http.MethodPost:
		return "host-access", true
	case len(parts) == 3 && parts[2] == "backups" && method == http.MethodGet:
		return "host-access", true
	case len(parts) == 4 && parts[2] == "ops" && nonEmpty(parts[3]) && (method == http.MethodGet || method == http.MethodPost):
		return "host-access", true
	case len(parts) == 5 && parts[2] == "backups" && nonEmpty(parts[3]) && parts[4] == "download" && method == http.MethodGet:
		return "host-access", true
	case len(parts) == 4 && parts[2] == "backups" && nonEmpty(parts[3]) && method == http.MethodDelete:
		return "host-access", true
	default:
		return "", false
	}
}
