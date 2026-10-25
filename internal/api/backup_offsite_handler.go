package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/gin-gonic/gin"
)

func (h *BackupHandler) offsite(c *gin.Context) (*backupcenter.Offsite, bool) {
	if h.service == nil || h.service.Offsite == nil {
		writeBackupError(c, backupcenter.ErrUnavailable)
		return nil, false
	}
	return h.service.Offsite, true
}

// writeOffsiteError shows why a target test or copy failed: the reason
// (an S3 or SSH error) is what the user needs to fix the settings, and it
// never contains the stored secrets.
func writeOffsiteError(c *gin.Context, err error) {
	if errors.Is(err, backupcenter.ErrInvalid) || errors.Is(err, backupcenter.ErrChecksum) {
		status := http.StatusBadRequest
		if errors.Is(err, backupcenter.ErrChecksum) {
			status = http.StatusUnprocessableEntity
		}
		c.JSON(status, gin.H{"success": false, "code": "OFFSITE_INVALID", "message": err.Error(), "safeMessage": err.Error()})
		return
	}
	writeBackupError(c, err)
}

func (h *BackupHandler) OffsiteTargets(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	offsite, ok := h.offsite(c)
	if !ok {
		return
	}
	targets, err := offsite.Targets(c.Request.Context())
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "targets": targets, "summary": offsite.Summary(c.Request.Context())})
}

func (h *BackupHandler) SaveOffsiteTarget(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	offsite, ok := h.offsite(c)
	if !ok {
		return
	}
	var input backupcenter.OffsiteTargetInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "异地存储参数无效"})
		return
	}
	target, err := offsite.SaveTarget(c.Request.Context(), actor, input)
	if err != nil {
		writeOffsiteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "target": target})
}

func (h *BackupHandler) TestOffsiteTarget(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	offsite, ok := h.offsite(c)
	if !ok {
		return
	}
	target, err := offsite.TestTarget(c.Request.Context(), actor, c.Param("targetId"))
	if err != nil {
		writeOffsiteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "target": target})
}

func (h *BackupHandler) DeleteOffsiteTarget(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	offsite, ok := h.offsite(c)
	if !ok {
		return
	}
	var input struct {
		RemoveCopies bool `json:"removeCopies"`
	}
	_ = c.ShouldBindJSON(&input)
	if err := offsite.DeleteTarget(c.Request.Context(), actor, c.Param("targetId"), input.RemoveCopies); err != nil {
		writeOffsiteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func (h *BackupHandler) OffsiteCopies(c *gin.Context) {
	if _, ok := actorFromContext(c); !ok {
		return
	}
	offsite, ok := h.offsite(c)
	if !ok {
		return
	}
	copies, err := offsite.Copies(c.Request.Context(), c.Query("targetId"))
	if err != nil {
		writeBackupError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "copies": copies})
}

func (h *BackupHandler) CopyArtifactOffsite(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	offsite, ok := h.offsite(c)
	if !ok {
		return
	}
	var input struct {
		TargetID string `json:"targetId"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.TargetID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请选择异地存储"})
		return
	}
	item, err := offsite.CopyArtifact(c.Request.Context(), actor, c.Param("artifactId"), input.TargetID)
	if err != nil {
		writeOffsiteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "copy": item})
}

func (h *BackupHandler) RetryOffsiteCopy(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	offsite, ok := h.offsite(c)
	if !ok {
		return
	}
	item, err := offsite.RetryCopy(c.Request.Context(), actor, c.Param("copyId"))
	if err != nil {
		writeOffsiteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "copy": item})
}

func (h *BackupHandler) FetchOffsiteCopy(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	offsite, ok := h.offsite(c)
	if !ok {
		return
	}
	item, err := offsite.FetchArtifact(c.Request.Context(), actor, c.Param("copyId"))
	if err != nil {
		writeOffsiteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "artifact": mapBackupArtifact(item)})
}
