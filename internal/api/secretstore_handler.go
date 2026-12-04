package api

import (
	"errors"
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/secretstore"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// SecretStoreHandler manages the outside secret managers deploys read from
// (plan P-23). Admin only; credentials are write-only.
type SecretStoreHandler struct {
	Stores *secretstore.Service
	Audit  *audit.Service
}

func RegisterSecretStoreRoutes(group *gin.RouterGroup, handler *SecretStoreHandler) {
	group.GET(generated.GinPath("secretstores.list"), handler.List)
	group.POST(generated.GinPath("secretstores.create"), handler.Create)
	group.PUT(generated.GinPath("secretstores.update"), handler.Update)
	group.DELETE(generated.GinPath("secretstores.delete"), handler.Delete)
	group.POST(generated.GinPath("secretstores.test"), handler.Test)
}

func (h *SecretStoreHandler) ready(c *gin.Context) (server.Principal, bool) {
	principal, ok := server.CurrentPrincipal(c)
	if !ok {
		c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": "authentication required"})
		return server.Principal{}, false
	}
	if principal.Role != "admin" {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "admin access required"})
		return server.Principal{}, false
	}
	if h == nil || h.Stores == nil {
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": "secret stores are unavailable"})
		return server.Principal{}, false
	}
	return principal, true
}

func (h *SecretStoreHandler) record(c *gin.Context, principal server.Principal, action, target string, err error) {
	outcome := "success"
	message := ""
	if err != nil {
		outcome, message = "failure", err.Error()
	}
	audit.RecordBestEffort(c.Request.Context(), h.Audit, audit.Event{UserID: principal.ID, Username: principal.Username, Role: principal.Role, Action: action, Target: target, Outcome: outcome, Message: message})
}

func writeSecretStoreError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, secretstore.ErrInvalid):
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": err.Error()})
	case errors.Is(err, secretstore.ErrNotFound):
		c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "密钥库不存在"})
	default:
		c.JSON(http.StatusServiceUnavailable, gin.H{"success": false, "message": err.Error()})
	}
}

func (h *SecretStoreHandler) List(c *gin.Context) {
	if _, ok := h.ready(c); !ok {
		return
	}
	stores, err := h.Stores.List(c.Request.Context())
	if err != nil {
		writeSecretStoreError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "stores": stores})
}

func (h *SecretStoreHandler) save(c *gin.Context, id, action string) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	if viaToken(c) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "secret stores cannot be changed with an API token"})
		return
	}
	var input secretstore.Input
	if err := c.ShouldBindJSON(&input); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"success": false, "message": "请求格式无效"})
		return
	}
	store, err := h.Stores.Save(c.Request.Context(), id, input)
	h.record(c, principal, action, input.Name, err)
	if err != nil {
		writeSecretStoreError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "store": store})
}

func (h *SecretStoreHandler) Create(c *gin.Context) { h.save(c, "", "secretstore.create") }

func (h *SecretStoreHandler) Update(c *gin.Context) {
	h.save(c, c.Param("storeId"), "secretstore.update")
}

func (h *SecretStoreHandler) Delete(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	if viaToken(c) {
		c.JSON(http.StatusForbidden, gin.H{"success": false, "message": "secret stores cannot be changed with an API token"})
		return
	}
	store, err := h.Stores.Delete(c.Request.Context(), c.Param("storeId"))
	h.record(c, principal, "secretstore.delete", store.Name, err)
	if err != nil {
		writeSecretStoreError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "store": store})
}

// Test signs in to the store. A failed sign-in still answers 200 with the
// store's recorded error, so the page can show it beside the store.
func (h *SecretStoreHandler) Test(c *gin.Context) {
	principal, ok := h.ready(c)
	if !ok {
		return
	}
	store, err := h.Stores.Test(c.Request.Context(), c.Param("storeId"))
	if errors.Is(err, secretstore.ErrNotFound) || (err != nil && store.ID == "") {
		writeSecretStoreError(c, err)
		return
	}
	h.record(c, principal, "secretstore.test", store.Name, err)
	if err != nil {
		c.JSON(http.StatusOK, gin.H{"success": false, "store": store, "message": "连接失败：" + store.LastTestErr})
		return
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "store": store})
}
