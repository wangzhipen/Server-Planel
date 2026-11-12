package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/settings"
	"github.com/gin-gonic/gin"
)

// SavedDatabaseConnection reads the database connection a user saved for a
// host on the Databases page, for moving database backups onto that host.
func SavedDatabaseConnection(store settings.Store, resolver *credentials.Resolver) func(ctx context.Context, actor hosts.User, hostID, engine string) (string, int, bool) {
	return func(ctx context.Context, actor hosts.User, hostID, engine string) (string, int, bool) {
		if store == nil || resolver == nil {
			return "", 0, false
		}
		raw, exists, err := store.Get(ctx, databaseConnectionKey(actor, hostID, strings.ToLower(strings.TrimSpace(engine))))
		if err != nil || !exists {
			return "", 0, false
		}
		var value databaseConnection
		if json.Unmarshal([]byte(raw), &value) != nil || value.CredentialID == "" {
			return "", 0, false
		}
		if _, err := resolver.ResolveForUser(value.CredentialID, actor.ID, actor.Role); err != nil {
			return "", 0, false
		}
		return value.CredentialID, value.Port, true
	}
}

// MigrationPlan lists what moving a host onto another one would restore,
// in order, and checks the new host.
func (h *BackupHandler) MigrationPlan(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input struct {
		SourceHostID string `json:"sourceHostId"`
		TargetHostID string `json:"targetHostId"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请选择旧主机和新主机"})
		return
	}
	plan, err := h.service.MigrationPlanForActor(c.Request.Context(), actor, input.SourceHostID, input.TargetHostID)
	if err != nil {
		writeOffsiteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "plan": plan})
}

// MigrateArtifact points one backup at the new host so the usual restore
// can run there; the original backup is not changed.
func (h *BackupHandler) MigrateArtifact(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	var input struct {
		TargetHostID string `json:"targetHostId"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || strings.TrimSpace(input.TargetHostID) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请选择新主机"})
		return
	}
	item, err := h.service.MigrateArtifact(c.Request.Context(), actor, c.Param("artifactId"), input.TargetHostID)
	if err != nil {
		writeOffsiteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "artifact": mapBackupArtifacts([]backupcenter.Artifact{item})[0]})
}
