package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
	databaseservice "github.com/dapenginfo/server-panel-v4/internal/database"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

type databaseConnection struct {
	CredentialID string `json:"credentialId"`
	Username     string `json:"username"`
	Port         int    `json:"port"`
}

func (h *DatabaseHandler) WithConnectionStore(store settings.Store) *DatabaseHandler {
	h.connectionStore = store
	return h
}

func databaseConnectionKey(actor hosts.User, host, engine string) string {
	digest := sha256.Sum256([]byte(actor.ID + "\x00" + host + "\x00" + engine))
	return "database.connection." + hex.EncodeToString(digest[:])
}

func (h *DatabaseHandler) Connection(c *gin.Context) {
	actor, ok := h.actor(c)
	if !ok {
		return
	}
	if h.connectionStore == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "connection settings unavailable"})
		return
	}
	engine := c.Query("engine")
	var input generated.V8DatabaseRequest
	if c.Request.Method == http.MethodPut {
		if actor.Role != "admin" && actor.Role != "member" {
			c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "connection settings denied"})
			return
		}
		if c.ShouldBindJSON(&input) != nil {
			h.writeError(c, databaseservice.ErrInvalid)
			return
		}
		engine = input.Engine
	}
	engine = strings.ToLower(strings.TrimSpace(engine))
	if engine != "mysql" && engine != "postgresql" {
		h.writeError(c, databaseservice.ErrInvalid)
		return
	}
	key := databaseConnectionKey(actor, c.Param("hostId"), engine)
	if c.Request.Method == http.MethodGet {
		raw, exists, err := h.connectionStore.Get(c.Request.Context(), key)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "connection settings unavailable"})
			return
		}
		var value *databaseConnection
		if exists && json.Unmarshal([]byte(raw), &value) != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "connection settings invalid"})
			return
		}
		if value != nil && h.credentials == nil {
			value = nil
		}
		if value != nil {
			if _, err := h.credentials.ResolveForUser(value.CredentialID, actor.ID, actor.Role); err != nil {
				value = nil
			}
		}
		c.JSON(http.StatusOK, gin.H{"success": true, "connection": value})
		return
	}
	if input.Port < 1 || input.Port > 65535 || h.credentials == nil || h.service == nil {
		h.writeError(c, databaseservice.ErrInvalid)
		return
	}
	secret, err := h.credentials.ResolveForUser(input.CredentialId, actor.ID, actor.Role)
	if err != nil {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "credential access denied"})
		return
	}
	request, cleanup, err := h.requestFromInput(c.Request.Context(), actor, input, "list_databases", "")
	defer cleanup()
	if err != nil {
		h.writeError(c, err)
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 15*time.Second)
	defer cancel()
	response, _, err := h.service.Execute(ctx, actor, c.Param("hostId"), request)
	if err != nil {
		h.writeError(c, err)
		return
	}
	if !response.Success {
		h.writeError(c, databaseservice.ErrUnavailable)
		return
	}
	value := databaseConnection{CredentialID: input.CredentialId, Username: secret.Username, Port: input.Port}
	raw, _ := json.Marshal(value)
	if err = h.connectionStore.SetMany(c.Request.Context(), map[string]string{key: string(raw)}); err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "connection settings could not be saved"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "connection": value})
}
