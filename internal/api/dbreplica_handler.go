package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/dbreplica"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

// ReplicationHandler shows and sets up database replication. It logs in with
// the connection each host's database page saved, so the wizard never asks
// for a database password.
type ReplicationHandler struct {
	Service     *dbreplica.Service
	Watches     *dbreplica.Watches
	Connections settings.Store
	Credentials *credentials.Resolver
	Hosts       *hosts.AccessResolver
	Audit       *audit.Service
	// Fire sends a watch's state to the alert center (a removed watch
	// resolves its alert).
	Fire func(dbreplica.Alert)
}

func RegisterReplicationRoutes(group *gin.RouterGroup, handler *ReplicationHandler) {
	group.GET(generated.GinPath("dbreplica.status"), handler.Status)
	group.GET(generated.GinPath("dbreplica.copy"), handler.Copy)
	group.POST(generated.GinPath("dbreplica.stop"), handler.Stop)
	group.PUT(generated.GinPath("dbreplica.watch"), handler.Watch)
	group.POST(generated.GinPath("dbreplica.setup"), handler.Setup)
}

func (h *ReplicationHandler) ready(c *gin.Context) (server.Principal, hosts.User, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, hosts.User{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, hosts.User{}, false
	}
	if h == nil || h.Service == nil || h.Connections == nil || h.Credentials == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "database replication is unavailable"})
		return server.Principal{}, hosts.User{}, false
	}
	return principal, hosts.User{ID: principal.ID, Role: principal.Role}, true
}

func (h *ReplicationHandler) record(c *gin.Context, principal server.Principal, action, hostID, target string, err error) {
	outcome, message := "success", ""
	if err != nil {
		outcome, message = "failure", err.Error()
		if len(message) > 300 {
			message = message[:300]
		}
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "database.replication." + action, HostID: hostID, Target: target, Outcome: outcome, Message: message})
}

// replicationEngine is the engine the page names; the saved connection is
// kept under mysql for MariaDB too.
func replicationEngine(value string) (engine, connectionEngine string, ok bool) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "mysql":
		return "mysql", "mysql", true
	case "mariadb":
		return "mariadb", "mysql", true
	case "postgresql", "postgres":
		return "postgresql", "postgresql", true
	}
	return "", "", false
}

var errNoConnection = errors.New("no saved database connection")

// conn is the saved connection of user for a host's database.
func (h *ReplicationHandler) conn(ctx context.Context, user hosts.User, hostID, engine string) (dbreplica.Conn, string, error) {
	engine, connectionEngine, ok := replicationEngine(engine)
	if !ok {
		return dbreplica.Conn{}, "", invalidReplication("不支持的数据库类型")
	}
	raw, exists, err := h.Connections.Get(ctx, databaseConnectionKey(user, hostID, connectionEngine))
	if err != nil {
		return dbreplica.Conn{}, "", err
	}
	var saved databaseConnection
	if !exists || json.Unmarshal([]byte(raw), &saved) != nil || saved.CredentialID == "" {
		return dbreplica.Conn{}, "", errNoConnection
	}
	secret, err := h.Credentials.ResolveForUser(saved.CredentialID, user.ID, user.Role)
	if err != nil {
		return dbreplica.Conn{}, "", errNoConnection
	}
	return dbreplica.Conn{Engine: engine, Port: saved.Port, User: secret.Username, Password: secret.Password}, saved.CredentialID, nil
}

func invalidReplication(message string) error {
	return errors.Join(dbreplica.ErrInvalid, errors.New(message))
}

func writeReplicationError(c *gin.Context, err error) {
	// The sentinel words go; the side ("主库：") and the reason stay.
	reason := func() string {
		message := err.Error()
		for _, sentinel := range []error{dbreplica.ErrInvalid, dbreplica.ErrFailed, dbreplica.ErrUnsupported} {
			message = strings.ReplaceAll(message, sentinel.Error()+": ", "")
			message = strings.ReplaceAll(message, sentinel.Error()+"\n", "")
		}
		return message
	}
	switch {
	case errors.Is(err, errNoConnection):
		c.JSON(http.StatusConflict, gin.H{"success": false, "code": "NO_CONNECTION", "message": "请先在这台主机的数据库页连接数据库"})
	case errors.Is(err, dbreplica.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": reason()})
	case errors.Is(err, dbreplica.ErrFailed):
		c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "message": reason()})
	case errors.Is(err, dbreplica.ErrUnsupported):
		c.JSON(http.StatusConflict, gin.H{"success": false, "message": reason()})
	case errors.Is(err, hosts.ErrDenied):
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "host access denied"})
	case errors.Is(err, context.DeadlineExceeded):
		c.JSON(http.StatusGatewayTimeout, gin.H{"success": false, "message": "主机执行超时"})
	default:
		c.JSON(http.StatusBadGateway, gin.H{"success": false, "message": err.Error()})
	}
}

func (h *ReplicationHandler) Status(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	hostID, engine := c.Param("hostId"), c.Query("engine")
	conn, _, err := h.conn(c.Request.Context(), user, hostID, engine)
	if err != nil {
		writeReplicationError(c, err)
		return
	}
	status, err := h.Service.Status(c.Request.Context(), user, hostID, conn)
	if err != nil {
		writeReplicationError(c, err)
		return
	}
	response := gin.H{"success": true, "replication": status}
	if h.Watches != nil {
		if watch, found := h.Watches.Find(c.Request.Context(), hostID, conn.Engine); found {
			response["watch"] = gin.H{"maxLagSeconds": watch.MaxLagSeconds}
		}
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, response)
}

func (h *ReplicationHandler) Copy(c *gin.Context) {
	_, user, ok := h.ready(c)
	if !ok {
		return
	}
	state, err := h.Service.CopyStatus(c.Request.Context(), user, c.Param("hostId"))
	if err != nil {
		writeReplicationError(c, err)
		return
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, gin.H{"success": true, "copy": state})
}

// hostName is the name the person types to confirm a change to a host.
func (h *ReplicationHandler) hostName(user hosts.User, hostID string) (hosts.Host, error) {
	if h.Hosts == nil {
		return hosts.Host{}, hosts.ErrDenied
	}
	return h.Hosts.AuthorizeHost(user, hostID)
}

func (h *ReplicationHandler) Stop(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8ReplicationStop
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	hostID := c.Param("hostId")
	host, err := h.hostName(user, hostID)
	if err != nil {
		writeReplicationError(c, err)
		return
	}
	if strings.TrimSpace(input.Confirm) != host.Name {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请输入主机名确认"})
		return
	}
	conn, _, err := h.conn(c.Request.Context(), user, hostID, input.Engine)
	if err == nil {
		err = h.Service.Stop(c.Request.Context(), user, hostID, conn)
	}
	h.record(c, principal, "stop", hostID, input.Engine, err)
	if err != nil {
		writeReplicationError(c, err)
		return
	}
	if h.Watches != nil {
		_ = h.Watches.Set(c.Request.Context(), dbreplica.Watch{HostID: hostID, Engine: conn.Engine}, true)
		h.fire(dbreplica.Alert{HostID: hostID, Key: dbreplica.AlertKey(hostID, conn.Engine), Resolved: true})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "复制已解除"})
}

func (h *ReplicationHandler) fire(alert dbreplica.Alert) {
	if h.Fire != nil {
		h.Fire(alert)
	}
}

func (h *ReplicationHandler) Watch(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8ReplicationWatch
	if c.ShouldBindJSON(&input) != nil || h.Watches == nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	hostID := c.Param("hostId")
	maxLag := 300.0
	if input.MaxLagSeconds != 0 {
		maxLag = float64(input.MaxLagSeconds)
	}
	if maxLag < 10 || maxLag > 86400 {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "延迟阈值要在 10 到 86400 秒之间"})
		return
	}
	conn, credentialID, err := h.conn(c.Request.Context(), user, hostID, input.Engine)
	if err == nil && input.Enabled {
		// Watching only makes sense for a replica that can be read now.
		var status dbreplica.Status
		if status, err = h.Service.Status(c.Request.Context(), user, hostID, conn); err == nil && status.Role != "replica" {
			err = invalidReplication("这台数据库不是从库，没有复制可监控")
		}
	}
	if err == nil {
		watch := dbreplica.Watch{HostID: hostID, Engine: conn.Engine, Port: conn.Port, CredentialID: credentialID, OwnerID: user.ID, OwnerRole: user.Role, MaxLagSeconds: maxLag}
		err = h.Watches.Set(c.Request.Context(), watch, !input.Enabled)
	}
	h.record(c, principal, "watch", hostID, input.Engine, err)
	if err != nil {
		writeReplicationError(c, err)
		return
	}
	if !input.Enabled {
		h.fire(dbreplica.Alert{HostID: hostID, Key: dbreplica.AlertKey(hostID, conn.Engine), Resolved: true})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "ok"})
}

func (h *ReplicationHandler) Setup(c *gin.Context) {
	principal, user, ok := h.ready(c)
	if !ok {
		return
	}
	var input generated.V8ReplicationSetup
	if c.ShouldBindJSON(&input) != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid request body"})
		return
	}
	replicaHost, err := h.hostName(user, input.ReplicaHostId)
	if err != nil {
		writeReplicationError(c, err)
		return
	}
	if _, err := h.hostName(user, input.PrimaryHostId); err != nil {
		writeReplicationError(c, err)
		return
	}
	if strings.TrimSpace(input.Confirm) != replicaHost.Name {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请输入从库主机名确认"})
		return
	}
	ctx := c.Request.Context()
	primaryConn, _, err := h.conn(ctx, user, input.PrimaryHostId, input.Engine)
	if err != nil {
		writeReplicationError(c, err)
		return
	}
	replicaConn, credentialID, err := h.conn(ctx, user, input.ReplicaHostId, input.Engine)
	if err != nil {
		writeReplicationError(c, err)
		return
	}
	listen := input.Listen
	steps, err := h.Service.Setup(ctx, user, dbreplica.SetupRequest{
		Primary: dbreplica.Endpoint{HostID: input.PrimaryHostId, Conn: primaryConn}, Replica: dbreplica.Endpoint{HostID: input.ReplicaHostId, Conn: replicaConn},
		PrimaryAddress: strings.TrimSpace(input.PrimaryAddress), ReplicaAddress: strings.TrimSpace(input.ReplicaAddress), Listen: listen,
	})
	h.record(c, principal, "setup", input.ReplicaHostId, input.Engine+" from "+input.PrimaryHostId, err)
	if err != nil {
		writeReplicationError(c, err)
		return
	}
	// The new replica is watched from the start (5 minutes of lag).
	if h.Watches != nil {
		_ = h.Watches.Set(ctx, dbreplica.Watch{HostID: input.ReplicaHostId, Engine: replicaConn.Engine, Port: replicaConn.Port, CredentialID: credentialID, OwnerID: user.ID, OwnerRole: user.Role, MaxLagSeconds: 300}, false)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "message": "已开始初始化从库", "steps": steps})
}
