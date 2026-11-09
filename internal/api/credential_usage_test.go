package api

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/credentials"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

type credentialUsageStub struct {
	uses     map[string][]CredentialUse
	from, to string
}

func (s *credentialUsageStub) CredentialUses(context.Context) (map[string][]CredentialUse, error) {
	return s.uses, nil
}

func (s *credentialUsageStub) ReplaceCredential(_ context.Context, from, to string) (int, []string, error) {
	s.from, s.to = from, to
	moved := len(s.uses[from])
	s.uses[to] = append(s.uses[to], s.uses[from]...)
	delete(s.uses, from)
	return moved, []string{"lab-vm (lab VM login, kept)"}, nil
}

func credentialUsageEngine(t *testing.T, role string) (*gin.Engine, *credentials.Resolver, *credentialUsageStub) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	resolver, err := credentials.NewResolver(credentials.NewMemoryRepository(), base64.StdEncoding.EncodeToString(make([]byte, 32)))
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"old", "new"} {
		if _, err := resolver.Store(id, "root", "secret-"+id, ""); err != nil {
			t.Fatal(err)
		}
	}
	usage := &credentialUsageStub{uses: map[string][]CredentialUse{"old": {{Kind: "host", ID: "h1", Name: "web01"}, {Kind: "backup-policy", ID: "p1", Name: "nightly db"}}}}
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "user-1", Username: "u", Role: role})
		c.Next()
	})
	RegisterCredentialRoutes(group, NewCredentialHandler(resolver, resolver).SetUsage(usage, nil))
	return engine, resolver, usage
}

func serveJSON(engine *gin.Engine, method, path, body string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, request)
	return record
}

func TestCredentialListShowsUsesAndLastChange(t *testing.T) {
	engine, _, _ := credentialUsageEngine(t, "admin")
	record := serveJSON(engine, http.MethodGet, "/api/v8/credentials", "")
	body := record.Body.String()
	if record.Code != http.StatusOK || !strings.Contains(body, `"name":"web01"`) || !strings.Contains(body, `"kind":"backup-policy"`) || !strings.Contains(body, `"updatedAt":"`) || !strings.Contains(body, `"uses":[]`) {
		t.Fatalf("list = %d %s", record.Code, body)
	}
	if strings.Contains(body, "secret-") {
		t.Fatal("secret leaked")
	}
}

func TestCredentialInUseCannotBeDeletedUntilReplaced(t *testing.T) {
	engine, resolver, usage := credentialUsageEngine(t, "admin")
	record := serveJSON(engine, http.MethodDelete, "/api/v8/credentials/old", "")
	if record.Code != http.StatusConflict || !strings.Contains(record.Body.String(), `"usageCount":2`) {
		t.Fatalf("delete in use = %d %s", record.Code, record.Body.String())
	}
	for _, body := range []string{`{"targetId":"new"}`, `{"targetId":"old","confirm":true}`, `{"targetId":"missing","confirm":true}`} {
		if record := serveJSON(engine, http.MethodPost, "/api/v8/credentials/old/replace", body); record.Code != http.StatusBadRequest {
			t.Fatalf("replace %s = %d %s", body, record.Code, record.Body.String())
		}
	}
	if record := serveJSON(engine, http.MethodPost, "/api/v8/credentials/nope/replace", `{"targetId":"new","confirm":true}`); record.Code != http.StatusNotFound {
		t.Fatalf("replace unknown = %d", record.Code)
	}
	record = serveJSON(engine, http.MethodPost, "/api/v8/credentials/old/replace", `{"targetId":"new","confirm":true}`)
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"replaced":2`) || !strings.Contains(record.Body.String(), "lab-vm") || usage.from != "old" || usage.to != "new" {
		t.Fatalf("replace = %d %s", record.Code, record.Body.String())
	}
	if record := serveJSON(engine, http.MethodDelete, "/api/v8/credentials/old", ""); record.Code != http.StatusOK {
		t.Fatalf("delete after replace = %d %s", record.Code, record.Body.String())
	}
	if _, err := resolver.Resolve("old"); err == nil {
		t.Fatal("old credential still there")
	}
}

func TestCredentialReplaceIsAdminOnly(t *testing.T) {
	engine, _, usage := credentialUsageEngine(t, "member")
	if record := serveJSON(engine, http.MethodPost, "/api/v8/credentials/old/replace", `{"targetId":"new","confirm":true}`); record.Code != http.StatusForbidden || usage.from != "" {
		t.Fatalf("member replace = %d", record.Code)
	}
	record := serveJSON(engine, http.MethodGet, "/api/v8/credentials", "")
	if strings.Contains(record.Body.String(), "web01") {
		t.Fatalf("member sees uses: %s", record.Body.String())
	}
}
