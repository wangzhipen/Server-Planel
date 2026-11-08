package api

import (
	"context"
	"errors"
	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/redisadmin"
	"github.com/gin-gonic/gin"
)

// RedisHandler serves the Redis manager of a host. The gateway has already
// checked that the caller can see the host; reads (summary, keys, values,
// slow queries) need no more, changes need operate permission.
type RedisHandler struct {
	Redis *redisadmin.Service
	// Levels tells the caller's permission on the host apart for changes.
	Levels      hosts.LevelChecker
	Credentials interface {
		ResolveForUser(id, ownerID, role string) (credentials.Secret, error)
	}
	Audit *audit.Service
}

func RegisterRedisRoutes(group *gin.RouterGroup, handler *RedisHandler) {
	group.POST(generated.GinPath("database.redis"), handler.Handle)
}

type redisInput struct {
	Action string `json:"action"`
	Conn   struct {
		Host         string `json:"host"`
		Port         int    `json:"port"`
		DB           int    `json:"db"`
		Container    string `json:"container"`
		CredentialID string `json:"credentialId"`
		// Password is sent with each request by accounts that cannot store
		// credentials (read-only auditors); it is never stored.
		Password string `json:"password"`
	} `json:"conn"`
	Cursor  string `json:"cursor"`
	Pattern string `json:"pattern"`
	Count   int    `json:"count"`
	Key     string `json:"key"`
	Value   string `json:"value"`
	Seconds int64  `json:"seconds"`
	Confirm bool   `json:"confirm"`
}

func (h *RedisHandler) Handle(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if h == nil || h.Redis == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "redis management is unavailable"})
		return
	}
	var input redisInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid redis request"})
		return
	}
	conn := redisadmin.Conn{Host: strings.TrimSpace(input.Conn.Host), Port: input.Conn.Port, DB: input.Conn.DB, Container: strings.TrimSpace(input.Conn.Container)}
	if conn.Port == 0 {
		conn.Port = 6379
	}
	if id := strings.TrimSpace(input.Conn.CredentialID); id != "" {
		if h.Credentials == nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credentials are unavailable"})
			return
		}
		secret, err := h.Credentials.ResolveForUser(id, actor.ID, actor.Role)
		if err != nil {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "credential access denied"})
			return
		}
		conn.Password = secret.Password
	} else {
		conn.Password = input.Conn.Password
	}
	hostID := c.Param("hostId")
	ctx, cancel := context.WithTimeout(c.Request.Context(), 45*time.Second)
	defer cancel()
	var (
		result any
		err    error
	)
	switch input.Action {
	case "info":
		result, err = h.Redis.Info(ctx, actor, hostID, conn)
	case "scan":
		result, err = h.Redis.Scan(ctx, actor, hostID, conn, input.Cursor, input.Pattern, input.Count)
	case "get":
		result, err = h.Redis.Get(ctx, actor, hostID, conn, input.Key)
	case "slowlog":
		result, err = h.Redis.SlowLog(ctx, actor, hostID, conn)
	case "bigkeys":
		result, err = h.Redis.BigKeys(ctx, actor, hostID, conn, input.Cursor, input.Pattern, input.Count)
	case "delete", "expire", "set":
		if actor.Role == "readonly" {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "read-only account"})
			return
		}
		if err := hosts.RequireLevel(h.Levels, actor, hostID, hosts.LevelOperate); err != nil {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "this needs operate permission on the host"})
			return
		}
		if !input.Confirm {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "changes must be confirmed"})
			return
		}
		err = h.Redis.Edit(ctx, actor, hostID, conn, input.Action, input.Key, input.Value, input.Seconds)
		h.record(c, actor, hostID, "redis."+input.Action, input.Key, err)
		result = gin.H{"done": err == nil}
	default:
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "unknown redis action"})
		return
	}
	if err != nil {
		status := http.StatusBadGateway
		switch {
		case errors.Is(err, redisadmin.ErrInvalid):
			status = http.StatusBadRequest
		case errors.Is(err, redisadmin.ErrNoClient):
			status = http.StatusNotFound
		case errors.Is(err, hosts.ErrDenied):
			status = http.StatusForbidden
		}
		c.JSON(status, gin.H{"success": false, "message": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "result": result})
}

func (h *RedisHandler) record(c *gin.Context, actor hosts.User, hostID, action, target string, err error) {
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: action, HostID: hostID, Target: clipText(target, 200), Outcome: outcome})
}
