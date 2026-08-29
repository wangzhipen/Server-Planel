package api

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/gin-gonic/gin"
)

type credentialReaderStub struct{}

func (credentialReaderStub) Public() ([]credentials.Public, error) {
	return []credentials.Public{{
		ID: "database-prod",
		Username: "db-admin",
		HasPassword: true,
	}}, nil
}

func TestCredentialHandlerReturnsMetadataWithoutSecrets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterCredentialRoutes(engine.Group("/api/v8"), NewCredentialHandler(credentialReaderStub{}))
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v8/credentials", nil))
	body := record.Body.String()
	if record.Code != http.StatusOK || !strings.Contains(body, "database-prod") || !strings.Contains(body, "db-admin") || !strings.Contains(body, "configured") {
		t.Fatalf("credential response=%d %s", record.Code, body)
	}
	for _, secret := range []string{"password", "private-key", "apiKey", "token"} {
		if strings.Contains(body, secret) {
			t.Fatalf("secret leaked in credential response: %q", secret)
		}
	}
}
