package api

import (
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type credentialReaderStub struct{}

type credentialReferenceStub struct{ count int }

func (s credentialReferenceStub) CredentialUsage(string) (int, error) { return s.count, nil }

func (credentialReaderStub) Public() ([]credentials.Public, error) {
	return []credentials.Public{{
		ID:          "database-prod",
		Username:    "db-admin",
		HasPassword: true,
		HasPrivateKey: true,
	}}, nil
}

func TestCredentialHandlerReturnsMetadataWithoutSecrets(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterCredentialRoutes(engine.Group("/api/v8"), NewCredentialHandler(credentialReaderStub{}))
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v8/credentials", nil))
	body := record.Body.String()
	if record.Code != http.StatusOK || !strings.Contains(body, "database-prod") || !strings.Contains(body, "db-admin") || !strings.Contains(body, "configured") || !strings.Contains(body, `"hasPrivateKey":true`) {
		t.Fatalf("credential response=%d %s", record.Code, body)
	}
	for _, secret := range []string{"password", "private-key", "apiKey", "token"} {
		if strings.Contains(body, secret) {
			t.Fatalf("secret leaked in credential response: %q", secret)
		}
	}
}

func TestCredentialHandlerStoresAndDeletesSecretsOnlyForAdmin(t *testing.T) {
	gin.SetMode(gin.TestMode)
	resolver, err := credentials.NewResolver(
		credentials.NewMemoryRepository(),
		base64.StdEncoding.EncodeToString(make([]byte, 32)),
	)
	if err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "admin-1", Role: "admin"})
		c.Next()
	})
	RegisterCredentialRoutes(group, NewCredentialHandler(resolver, resolver))

	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/credentials", strings.NewReader(`{"username":"root","password":"super-secret"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(record, request)
	if record.Code != http.StatusCreated || strings.Contains(record.Body.String(), "super-secret") || !strings.Contains(record.Body.String(), `"configured":true`) {
		t.Fatalf("credential create response=%d %s", record.Code, record.Body.String())
	}
	items, err := resolver.Public()
	if err != nil || len(items) != 1 || !items[0].HasPassword {
		t.Fatalf("credential metadata=%#v err=%v", items, err)
	}
	secret, err := resolver.Resolve(items[0].ID)
	if err != nil || secret.Password != "super-secret" {
		t.Fatalf("credential secret=%#v err=%v", secret, err)
	}

	record = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPatch, "/api/v8/credentials/"+items[0].ID, strings.NewReader(`{"username":"root","privateKey":"private-material"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(record, request)
	if record.Code != http.StatusOK || strings.Contains(record.Body.String(), "private-material") {
		t.Fatalf("credential update response=%d %s", record.Code, record.Body.String())
	}
	secret, err = resolver.Resolve(items[0].ID)
	if err != nil || secret.PrivateKey != "private-material" || secret.Password != "" {
		t.Fatalf("updated credential secret=%#v err=%v", secret, err)
	}

	record = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPost, "/api/v8/credentials", strings.NewReader(`{"username":"missing-secret"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(record, request)
	if record.Code != http.StatusBadRequest || !strings.Contains(record.Body.String(), "metadata is invalid") {
		t.Fatalf("invalid credential create response=%d %s", record.Code, record.Body.String())
	}

	record = httptest.NewRecorder()
	request = httptest.NewRequest(http.MethodPatch, "/api/v8/credentials/missing", strings.NewReader(`{"username":"root","password":"secret"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(record, request)
	if record.Code != http.StatusNotFound || !strings.Contains(record.Body.String(), "credential not found") {
		t.Fatalf("missing credential update response=%d %s", record.Code, record.Body.String())
	}

	record = httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodDelete, "/api/v8/credentials/"+items[0].ID, nil))
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"success":true`) {
		t.Fatalf("credential delete response=%d %s", record.Code, record.Body.String())
	}
}

func TestCredentialHandlerRejectsMemberWrites(t *testing.T) {
	gin.SetMode(gin.TestMode)
	resolver, err := credentials.NewResolver(
		credentials.NewMemoryRepository(),
		base64.StdEncoding.EncodeToString(make([]byte, 32)),
	)
	if err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "member-1", Role: "member"})
		c.Next()
	})
	RegisterCredentialRoutes(group, NewCredentialHandler(resolver, resolver))
	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodPost, "/api/v8/credentials", strings.NewReader(`{"username":"root","password":"secret"}`))
	request.Header.Set("Content-Type", "application/json")
	engine.ServeHTTP(record, request)
	if record.Code != http.StatusForbidden || !strings.Contains(record.Body.String(), "admin access required") {
		t.Fatalf("member credential write response=%d %s", record.Code, record.Body.String())
	}
}

func TestCredentialHandlerRejectsDeleteWhenCredentialIsReferenced(t *testing.T) {
	gin.SetMode(gin.TestMode)
	resolver, err := credentials.NewResolver(
		credentials.NewMemoryRepository(),
		base64.StdEncoding.EncodeToString(make([]byte, 32)),
	)
	if err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "admin-1", Role: "admin"})
		c.Next()
	})
	handler := NewCredentialHandler(resolver, resolver).SetReferenceChecker(credentialReferenceStub{count: 2})
	RegisterCredentialRoutes(group, handler)

	request := httptest.NewRequest(http.MethodPost, "/api/v8/credentials", strings.NewReader(`{"username":"root","password":"secret"}`))
	request.Header.Set("Content-Type", "application/json")
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, request)
	if record.Code != http.StatusCreated {
		t.Fatalf("credential create response=%d %s", record.Code, record.Body.String())
	}
	items, err := resolver.Public()
	if err != nil || len(items) != 1 {
		t.Fatalf("credential metadata=%#v err=%v", items, err)
	}

	record = httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodDelete, "/api/v8/credentials/"+items[0].ID, nil))
	if record.Code != http.StatusConflict || !strings.Contains(record.Body.String(), "CREDENTIAL_IN_USE") || !strings.Contains(record.Body.String(), `"usageCount":2`) {
		t.Fatalf("referenced credential delete response=%d %s", record.Code, record.Body.String())
	}
	if _, err := resolver.Resolve(items[0].ID); err != nil {
		t.Fatalf("referenced credential was deleted: %v", err)
	}
}
