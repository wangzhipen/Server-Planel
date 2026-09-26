package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type CredentialReader interface {
	Public() ([]credentials.Public, error)
}

type CredentialWriter interface {
	Store(string, string, string, string) (credentials.Public, error)
	Update(string, string, string, string) (credentials.Public, error)
	Delete(string) error
}

type CredentialReferenceChecker interface {
	CredentialUsage(string) (int, error)
}

type CredentialHandler struct {
	reader     CredentialReader
	writer     CredentialWriter
	references CredentialReferenceChecker
}

func NewCredentialHandler(reader CredentialReader, writers ...CredentialWriter) *CredentialHandler {
	handler := &CredentialHandler{reader: reader}
	if len(writers) > 0 {
		handler.writer = writers[0]
	}
	return handler
}

func (h *CredentialHandler) SetReferenceChecker(checker CredentialReferenceChecker) *CredentialHandler {
	if h != nil {
		h.references = checker
	}
	return h
}

func RegisterCredentialRoutes(group *gin.RouterGroup, handler *CredentialHandler) {
	group.GET(generated.GinPath("credentials.list"), handler.List)
	group.POST(generated.GinPath("credentials.create"), handler.Create)
	group.PATCH(generated.GinPath("credentials.update"), handler.Update)
	group.DELETE(generated.GinPath("credentials.delete"), handler.Delete)
}

func (h *CredentialHandler) List(c *gin.Context) {
	if h == nil || h.reader == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential listing unavailable"})
		return
	}
	items, err := h.reader.Public()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential listing unavailable"})
		return
	}
	public := make([]gin.H, 0, len(items))
	for _, item := range items {
		public = append(public, gin.H{
			"id":            item.ID,
			"displayName":   item.Username,
			"configured":    item.HasPassword || item.HasPrivateKey,
			"hasPrivateKey": item.HasPrivateKey,
		})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "credentials": public})
}

func (h *CredentialHandler) Create(c *gin.Context) {
	h.save(c, "")
}

func (h *CredentialHandler) Update(c *gin.Context) {
	h.save(c, strings.TrimSpace(c.Param("credentialId")))
}

func (h *CredentialHandler) save(c *gin.Context, pathID string) {
	if !requireAdmin(c) {
		return
	}
	if h == nil || h.writer == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential writing unavailable"})
		return
	}
	var input generated.V8CredentialInput
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "invalid credential request"})
		return
	}
	id := strings.TrimSpace(pathID)
	if id == "" {
		id = strings.TrimSpace(input.ID)
	}
	if id == "" {
		id = "credential-" + uuid.NewString()
	}
	store := h.writer.Store
	status := http.StatusCreated
	if pathID != "" {
		id = strings.TrimSpace(pathID)
		store = h.writer.Update
		status = http.StatusOK
	}
	public, err := store(id, strings.TrimSpace(input.Username), input.Password, input.PrivateKey)
	if err != nil {
		if pathID != "" && errors.Is(err, credentials.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "credential not found"})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "credential metadata is invalid"})
		return
	}
	c.JSON(status, gin.H{"success": true, "credential": publicCredential(public)})
}

func (h *CredentialHandler) Delete(c *gin.Context) {
	if !requireAdmin(c) {
		return
	}
	if h == nil || h.writer == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential writing unavailable"})
		return
	}
	id := strings.TrimSpace(c.Param("credentialId"))
	if id == "" {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "credential id is required"})
		return
	}
	if h.references != nil {
		usageCount, err := h.references.CredentialUsage(id)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential usage unavailable"})
			return
		}
		if usageCount > 0 {
			c.JSON(http.StatusConflict, gin.H{"success": false, "code": "CREDENTIAL_IN_USE", "message": "credential is referenced by hosts", "usageCount": usageCount})
			return
		}
	}
	if err := h.writer.Delete(id); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "credential not found"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

func publicCredential(item credentials.Public) generated.V8CredentialPublic {
	return generated.V8CredentialPublic{ID: item.ID, DisplayName: item.Username, Configured: item.HasPassword || item.HasPrivateKey, HasPrivateKey: item.HasPrivateKey}
}
