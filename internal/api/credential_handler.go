package api

import (
	"net/http"

	"github.com/dapenginfo/server-panel-v4/internal/api/generated"
	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/gin-gonic/gin"
)

type CredentialReader interface {
	Public() ([]credentials.Public, error)
}

type CredentialHandler struct {
	reader CredentialReader
}

func NewCredentialHandler(reader CredentialReader) *CredentialHandler {
	return &CredentialHandler{reader: reader}
}

func RegisterCredentialRoutes(group *gin.RouterGroup, handler *CredentialHandler) {
	group.GET(generated.GinPath("credentials.list"), handler.List)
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
			"id":          item.ID,
			"displayName": item.Username,
			"configured":  item.HasPassword || item.HasPrivateKey,
		})
	}
	c.JSON(http.StatusOK, gin.H{"success": true, "credentials": public})
}
