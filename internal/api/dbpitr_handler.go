package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/dbpitr"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
	"github.com/gin-gonic/gin"
)

// PITRHandler turns database point-in-time recovery on and off and starts
// restores (log audit LA8b). Like replication it logs in with the
// connection the host's database page saved.
type PITRHandler struct {
	Service     *dbpitr.Service
	Connections settings.Store
	Credentials *credentials.Resolver
	Hosts       *hosts.AccessResolver
	Audit       *audit.Service
}

func RegisterPITRRoutes(group *gin.RouterGroup, handler *PITRHandler) {
	group.GET(generated.GinPath("dbpitr.settings"), handler.Settings)
	group.POST(generated.GinPath("dbpitr.preview"), handler.Preview)
	group.POST(generated.GinPath("dbpitr.enable"), handler.Enable)
	group.POST(generated.GinPath("dbpitr.disable"), handler.Disable)
	group.POST(generated.GinPath("dbpitr.base"), handler.Base)
	group.POST(generated.GinPath("dbpitr.restore"), handler.Restore)
}

func (h *PITRHandler) ready(c *gin.Context) (server.Principal, hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, hosts.User{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, hosts.User{}, false
	}
	if h == nil || h.Service == nil || h.Connections == nil || h.Credentials == nil || h.Hosts == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "point-in-time recovery is unavailable"})
		return server.Principal{}, hosts.User{}, false
	}
	user := hosts.User{ID: principal.ID, Role: principal.Role}
	if _, err := h.Hosts.AuthorizeHost(user, c.Param("hostId")); err != nil {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
		return server.Principal{}, hosts.User{}, false
	}
	return principal, user, true
}

// conn is the saved connection of user for a host's database.
func (h *PITRHandler) conn(ctx context.Context, user hosts.User, hostID, engine string) (dbpitr.Conn, string, error) {
	engine, ok := dbpitr.Engine(engine)
	if !ok {
		return dbpitr.Conn{}, "", dbpitr.ErrInvalid
	}
	raw, exists, err := h.Connections.Get(ctx, databaseConnectionKey(user, hostID, engine))
	if err != nil {
		return dbpitr.Conn{}, "", err
	}
	var saved databaseConnection
	if !exists || json.Unmarshal([]byte(raw), &saved) != nil || saved.CredentialID == "" {
		return dbpitr.Conn{}, "", errNoConnection
	}
	secret, err := h.Credentials.ResolveForUser(saved.CredentialID, user.ID, user.Role)
	if err != nil {
		return dbpitr.Conn{}, "", errNoConnection
	}
	return dbpitr.Conn{Engine: engine, Port: saved.Port, User: secret.Username, Password: secret.Password}, saved.CredentialID, nil
}

func (h *PITRHandler) record(c *gin.Context, principal server.Principal, action, hostID, target string, err error) {
	outcome, message := "success", ""
	if err != nil {
		outcome, message = "failure", err.Error()
		if len(message) > 300 {
			message = message[:300]
		}
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "database.pitr." + action, HostID: hostID, Target: target, Outcome: outcome, Message: message})
}

func writePITRError(c *gin.Context, err error) {
	message := err.Error()
	for _, sentinel := range []error{dbpitr.ErrInvalid, dbpitr.ErrFailed, dbpitr.ErrUnsupported, dbpitr.ErrNoBase} {
		message = strings.ReplaceAll(message, sentinel.Error()+": ", "")
	}
	switch {
	case errors.Is(err, errNoConnection):
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "NO_CONNECTION", "message": "请先在这台主机的数据库页连接数据库"})
	case errors.Is(err, dbpitr.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": message})
	case errors.Is(err, dbpitr.ErrOff):
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "PITR_OFF", "message": "这台主机的数据库没有开启时间点恢复"})
	case errors.Is(err, dbpitr.ErrNoBase):
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "PITR_NO_BASE", "message": "没有覆盖这个时间的基础备份：只能恢复到开启以后、最近 7 天内"})
	case errors.Is(err, dbpitr.ErrBusy), errors.Is(err, trial.ErrBusy):
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "BUSY", "message": "这台主机上已有一个同类任务在进行"})
	case errors.Is(err, dbpitr.ErrUnsupported):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": message})
	case errors.Is(err, dbpitr.ErrFailed):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "message": message})
	case errors.Is(err, context.DeadlineExceeded):
		c.JSON(http.StatusGatewayTimeout, gin.H{"success": false, "message": "主机执行超时"})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": message})
	}
}

func (h *PITRHandler) respond(c *gin.Context, hostID, engine, trialID string) {
	settings, err := h.Service.Settings(c.Request.Context(), hostID, engine)
	if err != nil {
		writePITRError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "settings": settings, "trialId": trialID})
}

func (h *PITRHandler) Settings(c *gin.Context) {
	if _, _, ok := h.ready(c); !ok {
		return
	}
	engine, ok := dbpitr.Engine(c.Query("engine"))
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "unknown engine"})
		return
	}
	h.respond(c, c.Param("hostId"), engine, "")
}

func (h *PITRHandler) Preview(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8PitrInput
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	hostID := c.Param("hostId")
	conn, _, err := h.conn(c.Request.Context(), user, hostID, input.Engine)
	if err != nil {
		writePITRError(c, err)
		return
	}
	preview, err := h.Service.Preview(c.Request.Context(), user, hostID, conn, input.Audit)
	if err != nil {
		writePITRError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "preview": preview})
}

func (h *PITRHandler) Enable(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8PitrInput
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	hostID := c.Param("hostId")
	conn, credentialID, err := h.conn(c.Request.Context(), user, hostID, input.Engine)
	trialID := ""
	if err == nil {
		_, trialID, err = h.Service.Enable(c.Request.Context(), user, hostID, conn, credentialID, input.Audit)
	}
	target := input.Engine
	if input.Audit {
		target += " (audit)"
	}
	h.record(c, principal, "enable", hostID, target, err)
	if err != nil {
		writePITRError(c, err)
		return
	}
	h.respond(c, hostID, conn.Engine, trialID)
}

func (h *PITRHandler) Disable(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8PitrDisable
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	hostID := c.Param("hostId")
	host, err := h.Hosts.AuthorizeHost(user, hostID)
	if err != nil {
		writePITRError(c, err)
		return
	}
	if strings.TrimSpace(input.Confirm) != host.Name {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请输入主机名确认"})
		return
	}
	conn, _, err := h.conn(c.Request.Context(), user, hostID, input.Engine)
	if err == nil {
		_, err = h.Service.Disable(c.Request.Context(), user, hostID, conn)
	}
	h.record(c, principal, "disable", hostID, input.Engine, err)
	if err != nil {
		writePITRError(c, err)
		return
	}
	h.respond(c, hostID, conn.Engine, "")
}

func (h *PITRHandler) Base(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8PitrInput
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	hostID := c.Param("hostId")
	conn, _, err := h.conn(c.Request.Context(), user, hostID, input.Engine)
	if err == nil {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(c.Request.Context()), 2*time.Hour)
		defer cancel()
		_, err = h.Service.Base(ctx, hostID, conn.Engine, conn)
	}
	h.record(c, principal, "base", hostID, input.Engine, err)
	if err != nil {
		writePITRError(c, err)
		return
	}
	h.respond(c, hostID, conn.Engine, "")
}

func (h *PITRHandler) Restore(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8PitrRestoreInput
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(input.At))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "时间格式不对"})
		return
	}
	hostID := c.Param("hostId")
	conn, _, err := h.conn(c.Request.Context(), user, hostID, input.Engine)
	var restore dbpitr.Restore
	if err == nil {
		restore, err = h.Service.StartRestore(c.Request.Context(), user, conn, dbpitr.RestoreRequest{HostID: hostID, Engine: input.Engine, Database: strings.TrimSpace(input.Database), Name: strings.TrimSpace(input.Name), At: at, Username: principal.Username})
	}
	target := input.Database + " @ " + at.UTC().Format(time.RFC3339)
	if restore.Name != "" {
		target += " -> " + restore.Name
	}
	h.record(c, principal, "restore", hostID, target, err)
	if err != nil {
		writePITRError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "restore": restore})
}
