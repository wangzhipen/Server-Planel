package api

import (
	"errors"
	"io"
	"net/http"

	generated "github.com/dapenginfo/server-panel-v4/internal/api/generated"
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
	if errors.Is(err, backupcenter.ErrOffsitePassphrase) {
		c.JSON(http.StatusUnprocessableEntity, gin.H{"success": false, "code": "OFFSITE_PASSPHRASE_REQUIRED", "message": err.Error()})
		return
	}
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
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if actor.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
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
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	offsite, ok := h.offsite(c)
	if !ok {
		return
	}
	copies, err := offsite.CopiesForActor(c.Request.Context(), actor, c.Query("targetId"))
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
	var input generated.V8BackupOffsiteFetchInput
	if c.Request.ContentLength != 0 {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 8<<10)
		if err := c.ShouldBindJSON(&input); err != nil && !errors.Is(err, io.EOF) {
			c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid fetch request"})
			return
		}
	}
	item, err := offsite.FetchArtifactWithPassphrase(c.Request.Context(), actor, c.Param("copyId"), input.Passphrase)
	if err != nil {
		writeOffsiteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "artifact": mapBackupArtifact(item)})
}

// Coverage is the 3-2-1 check: for each policy, how many copies of its newest
// backup exist, on which kinds of storage and whether one is offsite.
func (h *BackupHandler) Coverage(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	report, err := h.service.CoverageForActor(c.Request.Context(), actor)
	if err != nil {
		writeBackupError(c, err)
		return
	}
	items := make([]gin.H, 0, len(report.Items))
	for _, item := range report.Items {
		entry := gin.H{"policyId": item.PolicyID, "name": item.Name, "source": mapBackupSource(item.Source), "artifactId": item.ArtifactID, "copies": item.Copies, "media": item.Media, "offsite": item.Offsite, "pending": item.Pending, "targets": item.Targets, "state": item.State}
		if item.OffsiteAt != nil {
			entry["offsiteAt"] = item.OffsiteAt.UTC().Format(timeFormat)
		}
		items = append(items, entry)
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "items": items, "targets": report.Targets, "ok": report.OK, "local": report.Local})
}

// AddPolicyOffsite makes a target copy the policy and sends its newest backup.
func (h *BackupHandler) AddPolicyOffsite(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	if _, ok := h.offsite(c); !ok {
		return
	}
	var input struct {
		TargetID string `json:"targetId"`
	}
	if err := c.ShouldBindJSON(&input); err != nil || input.TargetID == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请选择异地存储"})
		return
	}
	target, copied, err := h.service.AddPolicyOffsite(c.Request.Context(), actor, input.TargetID, c.Param("policyId"))
	if err != nil {
		writeOffsiteError(c, err)
		return
	}
	payload := gin.H{"success": true, "target": target}
	if copied != nil {
		payload["copy"] = copied
	}
	c.JSON(http.StatusOK, payload)
}

// StartOneDriveLogin asks Microsoft for a device code: the person enters it
// at the returned address and approves the panel's access to their drive.
func (h *BackupHandler) StartOneDriveLogin(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	offsite, ok := h.offsite(c)
	if !ok {
		return
	}
	var input struct {
		Cloud    string `json:"cloud"`
		Tenant   string `json:"tenant"`
		ClientID string `json:"clientId"`
	}
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "OneDrive 登录参数无效"})
		return
	}
	login, err := offsite.StartOneDriveLogin(c.Request.Context(), actor, input.Cloud, input.Tenant, input.ClientID)
	if err != nil {
		writeOffsiteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "login": login})
}

// PollOneDriveLogin says whether the person has approved the sign-in yet.
func (h *BackupHandler) PollOneDriveLogin(c *gin.Context) {
	actor, ok := actorFromContext(c)
	if !ok {
		return
	}
	offsite, ok := h.offsite(c)
	if !ok {
		return
	}
	state, err := offsite.PollOneDriveLogin(c.Request.Context(), actor, c.Param("loginId"))
	if err != nil {
		writeOffsiteError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "state": state.State, "account": state.Account})
}
