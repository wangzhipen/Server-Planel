package api

import (
	"context"
	"errors"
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
// checked the caller's access to the host.
type RedisHandler struct {
	Redis       *redisadmin.Service
	Credentials interface {
		ResolveForUser(id, ownerID, role string) (credentials.Secret, error)
	}
	Audit *audit.Service
}

func RegisterRedisRoutes(group *gin.RouterGroup, handler *RedisHandler) {
	group.POST("/hosts/:hostId/redis", handler.Handle)
}

type redisInput struct {
	Action string `json:"action"`
	Conn   struct {
		Host         string `json:"host"`
		Port         int    `json:"port"`
		DB           int    `json:"db"`
		Container    string `json:"container"`
		CredentialID string `json:"credentialId"`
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
	case "delete", "expire", "set":
		if actor.Role == "readonly" {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "read-only account"})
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
