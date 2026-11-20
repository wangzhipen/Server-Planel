package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

type CredentialReader interface {
	Public() ([]credentials.Public, error)
}

type CredentialWriter interface {
	Store(string, string, string, string) (credentials.Public, error)
	StoreOwned(string, string, string, string, string) (credentials.Public, error)
	Update(string, string, string, string) (credentials.Public, error)
	Delete(string) error
	DeleteOwned(string, string) error
}

type scopedCredentialReader interface {
	PublicFor(string, string) ([]credentials.Public, error)
}

type CredentialReferenceChecker interface {
	CredentialUsage(string) (int, error)
}

type CredentialHandler struct {
	reader     CredentialReader
	writer     CredentialWriter
	references CredentialReferenceChecker
	usage      CredentialUsageService
	audit      *audit.Service
}

// CredentialUse is one place a credential is referenced.
type CredentialUse struct {
	Kind string `json:"kind"` // host | backup-policy | vm
	ID   string `json:"id"`
	Name string `json:"name"`
}

// CredentialUsageService finds and moves the references to credentials.
type CredentialUsageService interface {
	CredentialUses(ctx context.Context) (map[string][]CredentialUse, error)
	// ReplaceCredential points hosts and backup policies that use from at to.
	ReplaceCredential(ctx context.Context, from, to string) (replaced int, skipped []string, err error)
}

// SetUsage turns on usage listing and replacement, and blocks deleting a
// credential anything still uses.
func (h *CredentialHandler) SetUsage(usage CredentialUsageService, recorder *audit.Service) *CredentialHandler {
	if h != nil {
		h.usage, h.audit = usage, recorder
		if usage != nil && h.references == nil {
			h.references = usageCounter{usage}
		}
	}
	return h
}

type usageCounter struct{ usage CredentialUsageService }

func (u usageCounter) CredentialUsage(id string) (int, error) {
	uses, err := u.usage.CredentialUses(context.Background())
	if err != nil {
		return 0, err
	}
	return len(uses[id]), nil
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
	group.POST(generated.GinPath("credentials.replace"), handler.Replace)
}

func (h *CredentialHandler) List(c *gin.Context) {
	if h == nil || h.reader == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential listing unavailable"})
		return
	}
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	var items []credentials.Public
	var err error
	if principal.Role == "admin" {
		items, err = h.reader.Public()
	} else if scoped, supported := h.reader.(scopedCredentialReader); supported {
		items, err = scoped.PublicFor(principal.ID, principal.Role)
	} else {
		err = errors.New("credential ownership listing unavailable")
	}
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential listing unavailable"})
		return
	}
	var uses map[string][]CredentialUse
	if h.usage != nil && principal.Role == "admin" {
		uses, _ = h.usage.CredentialUses(c.Request.Context())
	}
	public := make([]gin.H, 0, len(items))
	for _, item := range items {
		entry := gin.H{
			"id":            item.ID,
			"displayName":   item.Username,
			"configured":    item.HasPassword || item.HasPrivateKey,
			"hasPrivateKey": item.HasPrivateKey,
		}
		if !item.UpdatedAt.IsZero() {
			entry["updatedAt"] = item.UpdatedAt.UTC().Format(time.RFC3339)
		}
		if uses != nil {
			list := uses[item.ID]
			if list == nil {
				list = []CredentialUse{}
			}
			entry["uses"] = list
		}
		public = append(public, entry)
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
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if pathID != "" && principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	if principal.Role != "admin" && principal.Role != "member" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "credential access denied"})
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
	if principal.Role == "member" {
		// User-owned credentials always receive a server-generated identifier;
		// client-selected IDs cannot overwrite global or another user's row.
		id = "credential-" + uuid.NewString()
	} else if id == "" {
		id = "credential-" + uuid.NewString()
	}
	store := h.writer.Store
	status := http.StatusCreated
	if pathID != "" {
		id = strings.TrimSpace(pathID)
		store = h.writer.Update
		status = http.StatusOK
	}
	var public credentials.Public
	var err error
	if principal.Role == "member" {
		public, err = h.writer.StoreOwned(principal.ID, id, strings.TrimSpace(input.Username), input.Password, input.PrivateKey)
	} else {
		public, err = store(id, strings.TrimSpace(input.Username), input.Password, input.PrivateKey)
	}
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
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if principal.Role != "admin" && principal.Role != "member" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "credential access denied"})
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
	if principal.Role == "member" {
		scoped, supported := h.reader.(scopedCredentialReader)
		if !supported {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential ownership check unavailable"})
			return
		}
		items, err := scoped.PublicFor(principal.ID, principal.Role)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential ownership check unavailable"})
			return
		}
		owned := false
		for _, item := range items {
			owned = owned || item.ID == id
		}
		if !owned {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "credential not found"})
			return
		}
	}
	if h.references != nil {
		usageCount, err := h.references.CredentialUsage(id)
		if err != nil {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential usage unavailable"})
			return
		}
		if usageCount > 0 {
			c.JSON(http.StatusConflict, gin.H{"success": false, "code": "CREDENTIAL_IN_USE", "message": "credential is still used by hosts, backup policies or VMs; replace it there first", "usageCount": usageCount})
			return
		}
	}
	var deleteErr error
	if principal.Role == "member" {
		deleteErr = h.writer.DeleteOwned(id, principal.ID)
	} else {
		deleteErr = h.writer.Delete(id)
	}
	if deleteErr != nil {
		if errors.Is(deleteErr, credentials.ErrNotFound) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "credential not found"})
		} else {
			c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential could not be removed"})
		}
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true})
}

// Replace points every host and backup policy that uses one credential at
// another, so a changed password stored as a new credential reaches them all.
func (h *CredentialHandler) Replace(c *gin.Context) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.JSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return
	}
	if h == nil || h.usage == nil || h.reader == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential replacement unavailable"})
		return
	}
	from := strings.TrimSpace(c.Param("credentialId"))
	var input generated.V8CredentialReplace
	if err := c.ShouldBindJSON(&input); err != nil || !input.Confirm {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "the replacement must be confirmed"})
		return
	}
	to := strings.TrimSpace(input.TargetId)
	if from == "" || to == "" || from == to {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "choose a different credential to switch to"})
		return
	}
	items, err := h.reader.Public()
	if err != nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "credential listing unavailable"})
		return
	}
	found := map[string]bool{}
	for _, item := range items {
		found[item.ID] = item.HasPassword || item.HasPrivateKey
	}
	if _, exists := found[from]; !exists {
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "credential not found"})
		return
	}
	if configured, exists := found[to]; !exists || !configured {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "the credential to switch to does not exist or has no password or key"})
		return
	}
	replaced, skipped, err := h.usage.ReplaceCredential(c.Request.Context(), from, to)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	audit.RecordBestEffort(c.Request.Context(), h.audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: "credentials.replace", Target: from, Outcome: outcome, Message: fmt.Sprintf("%s -> %s: %d replaced, %d skipped", from, to, replaced, len(skipped))})
	if err != nil {
		attachCause(c, err)
		c.JSON(http.StatusInternalServerError, gin.H{"success": false, "message": err.Error(), "replaced": replaced})
		return
	}
	if skipped == nil {
		skipped = []string{}
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "replaced": replaced, "skipped": skipped})
}

func publicCredential(item credentials.Public) generated.V8CredentialPublic {
	return generated.V8CredentialPublic{ID: item.ID, DisplayName: item.Username, Configured: item.HasPassword || item.HasPrivateKey, HasPrivateKey: item.HasPrivateKey}
}
