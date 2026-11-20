package web

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/hostexec"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/recovery"
	v8server "github.com/dapenginfo/server-panel-v4/internal/server"
)

// routeGuard says what a delete route removes; ok is false when the request
// keeps nothing (the route checks the rest).
type routeGuard func(c *gin.Context, user hosts.User) (recovery.Capture, bool)

// panelObjects are panel records whose delete routes keep a row snapshot.
var panelObjects = map[string]struct {
	param  string
	object recovery.PanelObject
}{
	"hosts.delete": {"hostId", recovery.PanelObject{Type: "host", Label: "name", Rows: []recovery.RowSet{
		{Table: "hosts", Column: "id"}, {Table: "agents", Column: "host_id"}, {Table: "user_host_access", Column: "host_id"}, {Table: "user_host_permissions", Column: "host_id"},
		{Table: "host_group_bindings", Column: "host_id"}, {Table: "host_tag_bindings", Column: "host_id"}, {Table: "alert_rules", Column: "host_id"}}}},
	"hostgroups.delete": {"groupId", recovery.PanelObject{Type: "host_group", Label: "name", Rows: []recovery.RowSet{
		{Table: "host_groups", Column: "id"}, {Table: "host_group_bindings", Column: "group_id"}, {Table: "user_host_group_permissions", Column: "group_id"}}}},
	"hosttags.delete":           {"tagId", recovery.PanelObject{Type: "host_tag", Label: "name", Rows: []recovery.RowSet{{Table: "host_tags", Column: "id"}, {Table: "host_tag_bindings", Column: "tag_id"}}}},
	"credentials.delete":        {"credentialId", recovery.PanelObject{Type: "credential", Label: "name", Rows: []recovery.RowSet{{Table: "credentials", Column: "id"}}}},
	"alerts.center.rule.delete": {"ruleId", recovery.PanelObject{Type: "alert_rule", Label: "name", Rows: []recovery.RowSet{{Table: "alert_rules", Column: "id"}}}},
	"backups.policy.delete":     {"policyId", recovery.PanelObject{Type: "backup_policy", Label: "name", Rows: []recovery.RowSet{{Table: "v88_backup_policies", Column: "id"}}}},
	"terminal.script.delete":    {"scriptId", recovery.PanelObject{Type: "batch_script", Label: "name", Rows: []recovery.RowSet{{Table: "batch_scripts", Column: "id"}}}},
	"probe.checkDelete":         {"checkId", recovery.PanelObject{Type: "probe_check", Rows: []recovery.RowSet{{Table: "probe_checks", Column: "id"}}}},
	"probe.statusPageDelete":    {"pageId", recovery.PanelObject{Type: "status_page", Rows: []recovery.RowSet{{Table: "probe_status_pages", Column: "id"}}}},
	// B8-06 (2026-11 inspection): these kept nothing when deleted.
	"backups.offsite.target.delete": {"targetId", recovery.PanelObject{Type: "offsite_target", Label: "name", Rows: []recovery.RowSet{{Table: "v88_backup_offsite_targets", Column: "id"}}}},
	"ai.knowledge.delete":           {"knowledgeId", recovery.PanelObject{Type: "ai_knowledge", Label: "problem", Rows: []recovery.RowSet{{Table: "ai_knowledge", Column: "id"}}}},
	"k8s.builds.source.delete":      {"sourceId", recovery.PanelObject{Type: "k8s_build_source", Rows: []recovery.RowSet{{Table: "k8s_build_sources", Column: "id"}}}},
}

func routeKey(name string) string {
	for _, route := range generated.Routes() {
		if route.Name == name {
			return route.Method + " /api/v8" + generated.GinPath(name)
		}
	}
	return ""
}

// recoveryRouteGuards are the delete routes guarded here rather than in a
// service: panel records, service units, system accounts, Docker volumes.
func recoveryRouteGuards(services *Services) map[string]routeGuard {
	guards := map[string]routeGuard{}
	for name, entry := range panelObjects {
		param, object := entry.param, entry.object
		guards[routeKey(name)] = func(c *gin.Context, _ hosts.User) (recovery.Capture, bool) {
			key := strings.TrimSpace(c.Param(param))
			if key == "" || services.Database == nil {
				return recovery.Capture{}, false
			}
			return recovery.Capture{Kind: recovery.KindPanel, Object: key, Storage: recovery.StoragePanel, Take: func(ctx context.Context) (recovery.Taken, error) {
				taken, label, err := recovery.SnapshotRows(ctx, services.Database, object, key)
				if errors.Is(err, recovery.ErrNotFound) {
					return taken, recovery.ErrNothing
				}
				if err != nil {
					return taken, err
				}
				taken.Meta["tables"] = recovery.TablesMeta(object)
				if label != "" {
					taken.Meta["label"] = label
				}
				return taken, nil
			}}, true
		}
	}
	for name, entry := range listItems {
		guards[routeKey(name)] = listItemGuard(services, entry)
	}
	guards[routeKey("portmap.delete")] = portMapGuard(services)
	guards[routeKey("users.delete")] = func(c *gin.Context, _ hosts.User) (recovery.Capture, bool) {
		id := strings.TrimSpace(c.Param("userId"))
		if id == "" || services.Database == nil {
			return recovery.Capture{}, false
		}
		return recovery.Capture{Kind: recovery.KindPanel, Object: id, Storage: recovery.StoragePanel, Take: func(ctx context.Context) (recovery.Taken, error) {
			var username string
			var enabled bool
			if err := services.Database.QueryRowContext(ctx, `SELECT username, enabled FROM users WHERE id=?`, id).Scan(&username, &enabled); err != nil {
				return recovery.Taken{}, recovery.ErrNothing
			}
			data, _ := json.Marshal(map[string]string{"username": username})
			meta := map[string]string{"type": "account", "label": username, "enabled": "false"}
			if enabled {
				meta["enabled"] = "true"
			}
			return recovery.Taken{Payload: data, Size: int64(len(data)), Manifest: recovery.Manifest{Items: 1}, Meta: meta}, nil
		}}, true
	}
	guards[routeKey("services.unit.delete")] = func(c *gin.Context, user hosts.User) (recovery.Capture, bool) {
		name := strings.TrimSpace(c.Param("serviceName"))
		if name == "" || strings.ContainsAny(name, "/ ") || strings.Contains(name, "..") {
			return recovery.Capture{}, false
		}
		if !strings.Contains(name, ".") || strings.HasSuffix(name, "@") {
			name += ".service"
		}
		hostID := c.Param("hostId")
		svc := services.Recovery
		return recovery.Capture{HostID: hostID, Kind: recovery.KindUnit, Object: name, Storage: recovery.StoragePanel, Take: func(ctx context.Context) (recovery.Taken, error) {
			taken, err := svc.SnapshotPaths(ctx, user, hostID, []string{"/etc/systemd/system/" + name, "/etc/systemd/system/" + name + ".d"})
			if err == nil {
				taken.Meta["after"] = "systemd"
			}
			return taken, err
		}}, true
	}
	guards[routeKey("desktop.accountDelete")] = func(c *gin.Context, user hosts.User) (recovery.Capture, bool) {
		body, err := io.ReadAll(io.LimitReader(c.Request.Body, 1<<20))
		c.Request.Body = io.NopCloser(bytes.NewReader(body))
		if err != nil {
			return recovery.Capture{}, false
		}
		var input generated.V8DesktopAccountInput
		if json.Unmarshal(body, &input) != nil || strings.TrimSpace(input.HostID) == "" || strings.TrimSpace(input.Name) == "" {
			return recovery.Capture{}, false
		}
		host, err := services.Hosts.AuthorizeHost(user, input.HostID)
		if err != nil || hostexec.IsWindows(host.OS) {
			// Windows accounts are not kept (their profile lives in the
			// registry and C:\Users); the route asks as before.
			return recovery.Capture{}, false
		}
		svc, hostID, name := services.Recovery, input.HostID, strings.TrimSpace(input.Name)
		return recovery.Capture{HostID: hostID, Kind: recovery.KindSysUser, Object: name, Storage: recovery.StorageHost, Take: func(ctx context.Context) (recovery.Taken, error) {
			return svc.SnapshotSystemUser(ctx, user, hostID, name)
		}}, true
	}
	guards[routeKey("docker.volume.remove")] = func(c *gin.Context, user hosts.User) (recovery.Capture, bool) {
		hostID, name := c.Param("hostId"), strings.TrimSpace(c.Param("volumeName"))
		if name == "" {
			return recovery.Capture{}, false
		}
		svc := services.Recovery
		estimate := svc.VolumeSize(c.Request.Context(), user, hostID, name)
		return recovery.Capture{HostID: hostID, Kind: recovery.KindVolume, Object: name, Storage: recovery.StorageHost, Estimate: estimate, Take: func(ctx context.Context) (recovery.Taken, error) {
			taken, err := svc.ArchiveVolume(ctx, user, hostID, name)
			if err != nil && strings.Contains(strings.ToLower(err.Error()), "no such volume") {
				return taken, recovery.ErrNothing
			}
			return taken, err
		}}, true
	}
	return guards
}

// recoveryMiddleware gives every v8 request the recycle bin's context (who
// deletes, the typed name, AI or panel) and keeps points for the guarded
// delete routes. A delete refused for want of a point answers 409.
func (s *Server) recoveryMiddleware() gin.HandlerFunc {
	guards := recoveryRouteGuards(&s.services)
	return func(c *gin.Context) {
		svc := s.services.Recovery
		principal, ok := v8server.CurrentPrincipal(c)
		if svc == nil || !ok {
			c.Next()
			return
		}
		user := hosts.User{ID: principal.ID, Role: principal.Role}
		ctx := recovery.WithActor(c.Request.Context(), user, principal.Username)
		if confirm := strings.TrimSpace(c.GetHeader(recovery.ConfirmHeader)); confirm != "" {
			if decoded, err := url.PathUnescape(confirm); err == nil {
				confirm = decoded
			}
			ctx = recovery.WithConfirm(ctx, confirm)
		}
		if _, ai := aiCaller(c.Request); ai {
			ctx = recovery.WithSource(ctx, "ai")
		}
		ctx, refusal := recovery.WithRefusal(ctx)
		c.Request = c.Request.WithContext(ctx)
		if c.Request.Method == http.MethodGet || c.Request.Method == http.MethodHead {
			c.Next()
			return
		}
		var done func(error)
		if guard, ok := guards[c.Request.Method+" "+c.FullPath()]; ok && !drillDeletesItsMachine(c.Request) {
			if capture, ok := guard(c, user); ok {
				ticket, err := svc.Protect(ctx, user, principal.Username, capture)
				if err != nil {
					writeUnprotected(c, err)
					c.Abort()
					return
				}
				done = ticket.Done
			}
		}
		c.Writer = &refusalWriter{ResponseWriter: c.Writer, refusal: refusal}
		c.Next()
		if done != nil {
			if status := c.Writer.Status(); status >= 300 {
				done(errors.New(http.StatusText(status)))
			} else {
				done(nil)
			}
		}
	}
}

func unprotectedBody(err error) (int, gin.H) {
	if failure, ok := recovery.AsUnprotected(err); ok {
		return http.StatusConflict, gin.H{"success": false, "code": "recovery_unprotected", "message": failure.Error(), "unprotected": failure}
	}
	return http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()}
}

func writeUnprotected(c *gin.Context, err error) {
	status, body := unprotectedBody(err)
	c.JSON(status, body)
}

// refusalWriter answers 409 in place of whatever a handler writes after a
// service refused a delete for want of a recovery point.
type refusalWriter struct {
	gin.ResponseWriter
	refusal  *recovery.Refusal
	replaced bool
}

func (w *refusalWriter) take() bool {
	if w.replaced {
		return true
	}
	if w.refusal == nil || w.refusal.Err == nil || w.ResponseWriter.Written() {
		return false
	}
	w.replaced = true
	status, body := unprotectedBody(w.refusal.Err)
	data, _ := json.Marshal(body)
	w.ResponseWriter.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.ResponseWriter.WriteHeader(status)
	_, _ = w.ResponseWriter.Write(data)
	return true
}

func (w *refusalWriter) WriteHeader(code int) {
	if w.take() {
		return
	}
	w.ResponseWriter.WriteHeader(code)
}

func (w *refusalWriter) WriteHeaderNow() {
	if w.take() {
		return
	}
	w.ResponseWriter.WriteHeaderNow()
}

func (w *refusalWriter) Write(data []byte) (int, error) {
	if w.take() {
		return len(data), nil
	}
	return w.ResponseWriter.Write(data)
}

func (w *refusalWriter) WriteString(text string) (int, error) {
	if w.take() {
		return len(text), nil
	}
	return w.ResponseWriter.WriteString(text)
}
