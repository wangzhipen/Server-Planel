package main

import (
	"net/http"
	"strings"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
)

// The role rules, written out on their own (not imported from the gateway)
// so a change to the gateway that loosens a rule shows up here:
//
//   - admin routes: admins only;
//   - host routes: the caller's grant on that host must reach the level the
//     route needs: reads view, changes operate, deletes manage;
//   - a read-only account reads, and changes only its own account, its
//     assistant chats and notification read marks;
//   - an auditor reads audit records, logs, recordings and reports, and
//     nothing else;
//   - other routes ("authenticated") are open to every signed-in account at
//     the gateway; the service checks ownership, which the canary and
//     ownership checks cover.
const (
	expectRefused = "refused"
	expectPassed  = "passed"
	expectService = "service"
)

func expectation(s scenario, route generated.Route) string {
	path, method := route.Path, route.Method
	read := method == http.MethodGet || method == http.MethodHead
	switch s.name {
	case "auditor":
		if auditorMay(path, method) {
			return expectService
		}
		return expectRefused
	case "readonly":
		if !read && !readOnlyMayChange(path, method) {
			return expectRefused
		}
	}
	switch route.Permission {
	case "admin":
		return expectRefused
	case "host-access":
		if rank(s.level) >= neededLevel(path, method) {
			return expectPassed
		}
		return expectRefused
	}
	return expectService
}

func rank(level string) int {
	switch level {
	case "view":
		return 1
	case "operate":
		return 2
	case "manage":
		return 3
	}
	return 0
}

// neededLevel is the grant a host route needs.
func neededLevel(path, method string) int {
	switch {
	case method == http.MethodGet || method == http.MethodHead:
		return 1
	case method == http.MethodDelete && strings.Contains(path, "/files/downloads/"):
		return 2
	case method == http.MethodDelete:
		return 3
	case strings.HasSuffix(path, "/market/uninstall"):
		return 3
	}
	// One POST carries both reads and changes; the service checks each
	// action against the grant.
	if segment := hostSegment(path); segment == "operations" || segment == "docker" || segment == "redis" {
		return 1
	}
	if strings.HasSuffix(path, "/database/data/tables") || strings.HasSuffix(path, "/database/data/columns") || strings.HasSuffix(path, "/database/data/query") {
		return 1
	}
	if readOnlyMayChange(path, method) {
		return 1
	}
	return 2
}

// hostSegment is the part after /api/v8/hosts/{hostId}/.
func hostSegment(path string) string {
	rest, ok := strings.CutPrefix(path, "/api/v8/hosts/")
	if !ok {
		return ""
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return ""
	}
	return parts[1]
}

func underAny(path string, prefixes ...string) bool {
	for _, prefix := range prefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// readOnlyMayChange lists the writes a read-only account may send.
func readOnlyMayChange(path, method string) bool {
	if method == http.MethodPost && strings.HasPrefix(path, "/api/v8/blueprints/") && strings.HasSuffix(path, "/plan") {
		return true
	}
	if method == http.MethodPost && (hostSegment(path) == "redis" || strings.HasSuffix(path, "/database/data/tables") || strings.HasSuffix(path, "/database/data/columns") || strings.HasSuffix(path, "/database/data/query")) {
		return true
	}
	if underAny(path, "/api/v8/account", "/api/v8/ai/chat", "/api/v8/ai/conversations", "/api/v8/ai/memory", "/api/v8/ai/diagnostics") {
		return true
	}
	return strings.HasPrefix(path, "/api/v8/notifications/read") || strings.HasPrefix(path, "/api/v8/notifications/unread")
}

// auditorMay lists what an auditor may call.
func auditorMay(path, method string) bool {
	if underAny(path, "/api/v8/account") || path == "/api/v8/session" || path == "/api/v8/runtime/modules" || path == "/api/v8/features" {
		return true
	}
	if strings.HasPrefix(path, "/api/v8/notifications/read") || strings.HasPrefix(path, "/api/v8/notifications/unread") {
		return true
	}
	if method == http.MethodPost {
		switch path {
		case "/api/v8/audit/evidence/verify", "/api/v8/audit/seals/verify", "/api/v8/audit/health":
			return true
		}
		return strings.HasPrefix(path, "/api/v8/hosts/") && strings.HasSuffix(path, "/log-audit/verify")
	}
	if method != http.MethodGet && method != http.MethodHead {
		return false
	}
	if underAny(path, "/api/v8/audit", "/api/v8/log-audit", "/api/v8/log-search", "/api/v8/terminal/recordings", "/api/v8/desktop/recordings", "/api/v8/notifications", "/api/v8/runtime") {
		return true
	}
	switch path {
	case "/api/v8/hosts", "/api/v8/terminal/recording-settings", "/api/v8/desktop/recording-settings":
		return true
	}
	segment := hostSegment(path)
	return segment == "log-audit" || segment == "log-sources"
}
