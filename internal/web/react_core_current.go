package web

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// registerReactCoreRoutes exposes the remaining React Core surface through a
// protected V8 namespace. The compatibility adapter is deliberately private
// to the V8 gateway: browsers never address the legacy mux or its V4/V7 URLs.
// The delegated handlers still own their established validation, audit and
// service orchestration until each capability is replaced by a native V8
// handler.
func registerReactCoreRoutes(group *gin.RouterGroup, server *Server) {
	if group == nil || server == nil {
		return
	}
	handler := func(c *gin.Context) {
		server.serveReactCoreCurrent(c)
	}
	group.Any("/core", handler)
	group.Any("/core/*path", handler)
}

func (s *Server) serveReactCoreCurrent(c *gin.Context) {
	if c.Request.URL.Path == "/api/v8/core/session/host" {
		s.setReactSelectedHost(c)
		return
	}
	legacyPath, ok := currentCorePath(c.Request.URL.Path)
	if !ok {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Core route not found"})
		return
	}

	// Clone the request and URL rather than mutating the request owned by Gin.
	// This keeps gateway auditing, rate limiting and request IDs tied to the
	// public V8 path while the established service adapter sees its historical
	// route shape.
	request := c.Request.Clone(c.Request.Context())
	request.URL = cloneURLWithPath(c.Request.URL, legacyPath)
	request.RequestURI = request.URL.RequestURI()

	switch {
	case legacyPath == "/api/v4/dashboard":
		s.dashboardAPI(c.Writer, request)
	case strings.HasPrefix(legacyPath, "/api/v4/hosts"):
		s.hostAPI(c.Writer, request)
	case strings.HasPrefix(legacyPath, "/api/v7/hosts/"):
		s.hostCapabilitiesAPI(c.Writer, request)
	case strings.HasPrefix(legacyPath, "/api/v4/tasks"):
		s.taskCenterAPI(c.Writer, request)
	case strings.HasPrefix(legacyPath, "/api/v4/transfers"):
		s.transferAPI(c.Writer, request)
	case strings.HasPrefix(legacyPath, "/api/v4/software/"):
		s.softwareAPI(c.Writer, request)
	case legacyPath == "/api/v4/audit":
		s.auditAPI(c.Writer, request)
	case strings.HasPrefix(legacyPath, "/api/v4/users"):
		s.usersAPI(c.Writer, request)
	case legacyPath == "/api/v4/settings/panel":
		s.settingsAPI(c.Writer, request)
	case strings.HasPrefix(legacyPath, "/api/v4/backups"):
		s.backupsAPI(c.Writer, request)
	case strings.HasPrefix(legacyPath, "/api/v4/apps/catalog"):
		s.appCatalogAPI(c.Writer, request)
	case strings.HasPrefix(legacyPath, "/api/v7/features"):
		s.featuresAPI(c.Writer, request)
	default:
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "Core route not found"})
	}
}

func (s *Server) setReactSelectedHost(c *gin.Context) {
	if s == nil || s.services.Auth == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "authentication is unavailable"})
		return
	}
	cookie, err := c.Request.Cookie(sessionCookie)
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	user, err := s.services.Auth.CurrentUser(c.Request.Context(), cookie.Value)
	if err != nil {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	var input struct {
		HostID string `json:"hostId"`
	}
	if err := decodeCorePermissionBody(c.Request, &input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "hostId is required"})
		return
	}
	hostID := strings.TrimSpace(input.HostID)
	if hostID != "" {
		if s.services.Hosts == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "host access is unavailable"})
			return
		}
		if _, err := s.services.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID); err != nil {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
			return
		}
	}
	if err := s.services.Auth.SetSelectedHost(c.Request.Context(), cookie.Value, hostID); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": "unable to save the selected host"})
		return
	}
	s.recordAudit(c.Request.Context(), user, "host.selection.set", hostID, "session", "success", "selected host changed")
	c.JSON(http.StatusOK, gin.H{"success": true, "hostId": hostID})
}

func currentCorePath(path string) (string, bool) {
	const prefix = "/api/v8/core"
	if path != prefix && !strings.HasPrefix(path, prefix+"/") {
		return "", false
	}
	suffix := strings.TrimPrefix(path, prefix)
	if suffix == "" || suffix == "/" {
		return "", false
	}
	// Workspace is the only current-core endpoint whose established service
	// handler lives under the V7 workspace contract. It remains private to
	// this adapter and is not exposed as a V7 browser URL.
	if strings.HasSuffix(suffix, "/workspace") {
		return "/api/v7" + suffix, true
	}
	if suffix == "/features" {
		return "/api/v7/features", true
	}
	return "/api/v4" + suffix, true
}

func cloneURLWithPath(source *url.URL, path string) *url.URL {
	clone := *source
	clone.Path = path
	clone.RawPath = ""
	return &clone
}

// v8CoreRoutePermission mirrors frontend/contracts/core.yaml. It is kept
// fail-closed: a new adapter path must be added here before it can execute.
func v8CoreRoutePermission(path, method string) (string, bool) {
	const prefix = "/api/v8/core/"
	if !strings.HasPrefix(path, prefix) {
		return "", false
	}
	suffix := strings.Trim(strings.TrimPrefix(path, prefix), "/")
	parts := strings.Split(suffix, "/")
	if len(parts) == 0 || parts[0] == "" {
		return "", false
	}
	single := func(permission string, allowed ...string) (string, bool) {
		for _, candidate := range allowed {
			if method == candidate {
				return permission, true
			}
		}
		return "", false
	}

	switch parts[0] {
	case "session":
		if suffix == "session/host" {
			return single("authenticated", http.MethodPost)
		}
	case "dashboard":
		if suffix == "dashboard" {
			return single("authenticated", http.MethodGet)
		}
	case "hosts":
		if suffix == "hosts" {
			if method == http.MethodGet {
				return "authenticated", true
			}
			return single("admin", http.MethodPost)
		}
		if len(parts) < 2 || parts[1] == "" {
			return "", false
		}
		if len(parts) == 2 {
			if method == http.MethodGet {
				return "host-access", true
			}
			return single("admin", http.MethodPatch, http.MethodDelete)
		}
		if len(parts) == 3 {
			switch parts[2] {
			case "workspace", "monitor", "agent":
				return single("host-access", http.MethodGet)
			case "inventory":
				return single("host-access", http.MethodGet, http.MethodPost)
			case "backups":
				if method == http.MethodGet {
					return "host-access", true
				}
				return single("admin", http.MethodPost)
			case "database":
				return single("host-access", http.MethodGet, http.MethodPost)
			default:
				// /hosts/{hostId}/{area} is the closed host-operations
				// adapter. The operation service validates the area/action.
				return single("host-access", http.MethodPost)
			}
		}
		if len(parts) == 4 && parts[2] == "monitor" && (parts[3] == "current" || parts[3] == "history") {
			return single("host-access", http.MethodGet)
		}
		if len(parts) >= 4 && parts[2] == "backups" {
			switch {
			case len(parts) == 5 && parts[4] == "status":
				return single("host-access", http.MethodGet)
			case len(parts) == 5 && parts[4] == "download":
				return single("host-access", http.MethodGet)
			case len(parts) == 5 && parts[4] == "restore":
				return single("admin", http.MethodPost)
			case len(parts) == 4:
				return single("admin", http.MethodDelete)
			}
		}
		if len(parts) >= 4 && parts[2] == "database" {
			return v8CoreDatabasePermission(parts[3:], method)
		}
	case "tasks", "transfers", "software":
		// The service adapter performs the resource/host check. These paths
		// do not carry a host ID in every operation (for example task retry).
		return v8CoreCollectionPermission(parts, method)
	case "audit":
		if suffix == "audit" {
			return single("authenticated", http.MethodGet)
		}
	case "users", "settings":
		return "admin", v8CoreMethodCovered(parts, method)
	case "backups":
		return "admin", v8CoreMethodCovered(parts, method)
	case "apps", "features":
		return "authenticated", v8CoreMethodCovered(parts, method)
	}
	return "", false
}

func v8CoreCollectionPermission(parts []string, method string) (string, bool) {
	if len(parts) == 0 {
		return "", false
	}
	if parts[0] == "software" && len(parts) == 2 && parts[1] == "catalog" {
		if method == http.MethodGet {
			return "authenticated", true
		}
		return "", false
	}
	if parts[0] == "software" && len(parts) == 2 && parts[1] == "installed" {
		if method == http.MethodGet {
			return "host-access", true
		}
		return "", false
	}
	if len(parts) == 1 {
		if parts[0] == "transfers" && method == http.MethodPost {
			return "host-access", true
		}
		return "authenticated", method == http.MethodGet || (parts[0] == "software" && method == http.MethodGet)
	}
	if parts[0] == "tasks" {
		return "authenticated", (len(parts) == 2 && method == http.MethodGet) || (len(parts) == 3 && (parts[2] == "logs" && method == http.MethodGet || (parts[2] == "cancel" || parts[2] == "retry") && method == http.MethodPost))
	}
	if parts[0] == "transfers" {
		if len(parts) == 2 && method == http.MethodGet {
			return "authenticated", true
		}
		return "host-access", len(parts) == 3 && (parts[2] == "start" || parts[2] == "resume" || parts[2] == "cancel") && method == http.MethodPost
	}
	if parts[0] == "software" {
		if len(parts) == 2 && parts[1] == "tasks" && method == http.MethodPost {
			return "host-access", true
		}
		return "authenticated", (len(parts) == 2 && method == http.MethodGet) || (len(parts) == 3 && parts[1] == "tasks" && method == http.MethodGet) || (len(parts) == 4 && parts[1] == "tasks" && parts[3] == "logs" && method == http.MethodGet)
	}
	return "", false
}

func v8CoreDatabasePermission(parts []string, method string) (string, bool) {
	if len(parts) == 1 && (parts[0] == "databases" || parts[0] == "users") {
		if method == http.MethodGet {
			return "host-access", true
		}
		return "admin", method == http.MethodPost
	}
	if len(parts) == 1 && (parts[0] == "backup" || parts[0] == "restore") {
		return "admin", method == http.MethodPost
	}
	switch parts[0] {
	case "databases", "users":
		if len(parts) == 1 {
			if method == http.MethodGet {
				return "host-access", true
			}
			return "admin", method == http.MethodPost
		}
		if len(parts) == 2 {
			return "admin", method == http.MethodPost || method == http.MethodDelete
		}
	case "backup", "restore":
		return "admin", len(parts) == 1 && method == http.MethodPost
	}
	if parts[0] == "users" && len(parts) >= 3 {
		if parts[2] == "permissions" {
			if method == http.MethodGet {
				return "host-access", true
			}
			return "admin", method == http.MethodPost
		}
		if parts[2] == "password" {
			return "admin", method == http.MethodPut
		}
	}
	return "", false
}

// v8CoreRequestHostIDs resolves host-bound resources whose public route does
// not carry a host ID. It is used only by the gateway permission check; the
// downstream service repeats the same authorization after parsing the body.
func (s *Server) v8CoreRequestHostIDs(request *http.Request, principal v8server.Principal) ([]string, error) {
	path := request.URL.Path
	if strings.HasPrefix(path, "/api/v8/core/transfers/") {
		parts := strings.Split(strings.Trim(strings.TrimPrefix(path, "/api/v8/core/transfers/"), "/"), "/")
		if len(parts) == 0 || parts[0] == "" || s.services.Transfers == nil {
			return nil, errors.New("transfer host is unavailable")
		}
		task, err := s.services.Transfers.Get(request.Context(), parts[0])
		if err != nil || (principal.Role != "admin" && task.UserID != principal.ID) {
			return nil, errors.New("transfer access denied")
		}
		return compactHostIDs(task.SourceHostID, task.DestinationHostID), nil
	}
	if strings.HasPrefix(path, "/api/v8/core/transfers") && request.Method == http.MethodPost {
		var payload struct {
			SourceHostID      string `json:"sourceHostId"`
			DestinationHostID string `json:"destinationHostId"`
		}
		if err := decodeCorePermissionBody(request, &payload); err != nil {
			return nil, errors.New("transfer host is unavailable")
		}
		return compactHostIDs(payload.SourceHostID, payload.DestinationHostID), nil
	}
	if strings.HasPrefix(path, "/api/v8/core/software/installed") {
		return compactHostIDs(request.URL.Query().Get("hostId")), nil
	}
	if strings.HasPrefix(path, "/api/v8/core/software/tasks") && request.Method == http.MethodPost {
		var payload struct {
			HostID string `json:"hostId"`
		}
		if err := decodeCorePermissionBody(request, &payload); err != nil {
			return nil, errors.New("software host is unavailable")
		}
		return compactHostIDs(payload.HostID), nil
	}
	return nil, errors.New("host access is not available for this route")
}

func decodeCorePermissionBody(request *http.Request, target any) error {
	if request == nil || request.Body == nil {
		return errors.New("request body is missing")
	}
	data, err := io.ReadAll(io.LimitReader(request.Body, 64*1024+1))
	if err != nil || len(data) > 64*1024 {
		return errors.New("request body is invalid")
	}
	request.Body = io.NopCloser(bytes.NewReader(data))
	return json.Unmarshal(data, target)
}

func compactHostIDs(values ...string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func directCapabilityNames(services Services) []string {
	values := make([]string, 0, 16)
	add := func(enabled bool, names ...string) {
		if !enabled {
			return
		}
		values = append(values, names...)
	}
	add(services.Monitor != nil, "monitoring")
	add(services.Terminal != nil, "terminal")
	add(services.DirectFiles != nil, "files")
	add(services.Inventory != nil, "inventory")
	add(services.Transfers != nil, "transfers")
	add(services.Software != nil, "software")
	add(services.Operations != nil, "services", "processes", "ports", "network", "cron", "websites")
	add(services.DockerController != nil, "docker")
	add(services.DockerController != nil, "compose")
	add(services.DatabaseService != nil, "databases")
	add(services.Backups != nil || services.BackupCenter != nil, "backup", "restore")
	add(services.AppCenter != nil, "applications")
	add(services.MonitoringDeployment != nil && services.MonitoringDeployment.Runner != nil, "monitoring-deployment")
	return compactHostIDs(values...)
}

func v8CoreMethodCovered(parts []string, method string) bool {
	if len(parts) == 0 {
		return false
	}
	switch parts[0] {
	case "users":
		if len(parts) == 1 {
			return method == http.MethodGet || method == http.MethodPost
		}
		if len(parts) == 2 {
			return method == http.MethodPut || method == http.MethodDelete || method == http.MethodGet
		}
		if len(parts) == 3 && parts[2] == "password" {
			return method == http.MethodPut
		}
		if len(parts) == 3 && parts[2] == "hosts" {
			return method == http.MethodGet || method == http.MethodPost
		}
		if len(parts) == 4 && parts[2] == "hosts" {
			return method == http.MethodDelete
		}
	case "settings":
		return len(parts) == 2 && parts[1] == "panel" && (method == http.MethodGet || method == http.MethodPut)
	case "backups":
		if len(parts) == 1 {
			return method == http.MethodGet || method == http.MethodPost
		}
		return len(parts) == 3 && parts[2] == "restore" && method == http.MethodPost
	case "apps":
		return len(parts) == 2 && parts[1] == "catalog" && method == http.MethodGet
	case "features":
		return len(parts) == 1 && method == http.MethodGet
	}
	return false
}
