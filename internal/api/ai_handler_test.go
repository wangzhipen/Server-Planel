package api

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	aiservice "github.com/dapenginfo/server-panel-v4/internal/service/ai"
	"github.com/gin-gonic/gin"
)

type aiHandlerEngine struct{}

func (aiHandlerEngine) Providers() []core.Provider {
	return []core.Provider{{ID: "provider-1", Model: "model-1"}}
}
func (aiHandlerEngine) CreateConversation(context.Context, string, string, string) (core.Conversation, error) {
	return core.Conversation{ID: "conversation-1"}, nil
}
func (aiHandlerEngine) ListConversations(context.Context, string, int, int) ([]core.Conversation, int, error) {
	return []core.Conversation{}, 0, nil
}
func (aiHandlerEngine) GetConversation(context.Context, string, string) (core.Conversation, error) {
	return core.Conversation{ID: "conversation-1"}, nil
}
func (aiHandlerEngine) UpdateConversation(context.Context, string, string, string, string) (core.Conversation, error) {
	return core.Conversation{}, nil
}
func (aiHandlerEngine) DeleteConversation(context.Context, string, string) error { return nil }
func (aiHandlerEngine) Messages(context.Context, string, string, int, int) ([]core.Message, error) {
	return nil, nil
}
func (aiHandlerEngine) UsageSummary(context.Context, string, time.Time) (core.UsageSummary, error) {
	return core.UsageSummary{}, nil
}
func (aiHandlerEngine) Stream(_ context.Context, _ string, _ core.ChatRequest, output io.Writer) error {
	_, err := io.WriteString(output, `data: {"type":"delta","content":"host report"}`+"\n\n")
	return err
}
func (aiHandlerEngine) ProviderCapability(context.Context, string, string) (core.CapabilityReport, bool) {
	return core.CapabilityReport{}, true
}
func (aiHandlerEngine) TestProviderCapabilities(context.Context, string, string) (core.CapabilityReport, error) {
	return core.CapabilityReport{}, nil
}
func (aiHandlerEngine) ProviderCapabilityOverride(context.Context, string, string) (core.ProviderCapabilityOverride, bool) {
	return core.ProviderCapabilityOverride{}, false
}
func (aiHandlerEngine) CreateProviderCapabilityOverride(context.Context, string, string, bool, string, string, time.Duration) (core.ProviderCapabilityOverride, error) {
	return core.ProviderCapabilityOverride{}, nil
}
func (aiHandlerEngine) DeleteProviderCapabilityOverride(context.Context, string, string) error {
	return nil
}

type aiHandlerProviders struct{}

func (aiHandlerProviders) List(context.Context) []core.ProviderPublic {
	return []core.ProviderPublic{{ID: "managed-1"}}
}
func (aiHandlerProviders) Get(context.Context, string) (core.ProviderPublic, bool) {
	return core.ProviderPublic{}, false
}
func (aiHandlerProviders) Save(context.Context, string, core.ProviderInput) (core.ProviderPublic, error) {
	return core.ProviderPublic{}, nil
}
func (aiHandlerProviders) Delete(context.Context, string) error { return nil }
func (aiHandlerProviders) Test(context.Context, string) error   { return nil }

type aiHandlerAccess struct{}

func (aiHandlerAccess) AuthorizeHost(hosts.User, string) (hosts.Host, error) {
	return hosts.Host{ID: "host-1"}, nil
}

func TestAIHandlerExposesProviderAndConversationContracts(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: "member"})
		c.Next()
	})
	RegisterAIRoutes(group, NewAIHandler(aiservice.NewService(aiHandlerEngine{}, aiHandlerProviders{}, aiHandlerAccess{})))

	record := httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v8/ai/providers", nil))
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), "provider-1") || !strings.Contains(record.Body.String(), "managed-1") {
		t.Fatalf("unexpected AI provider response: %d %s", record.Code, record.Body.String())
	}
}

func TestAIHandlerExposesReadOnlyDiagnosticContract(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "user-1", Role: "member"})
		c.Next()
	})
	RegisterAIRoutes(group, NewAIHandler(aiservice.NewService(aiHandlerEngine{}, aiHandlerProviders{}, aiHandlerAccess{})))
	body := strings.NewReader(`{"kind":"host","hostId":"host-1"}`)
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodPost, "/api/v8/ai/diagnostics", body))
	if record.Code != http.StatusOK || !strings.Contains(record.Body.String(), `"readOnly":true`) || !strings.Contains(record.Body.String(), "host report") {
		t.Fatalf("unexpected AI diagnostic response: %d %s", record.Code, record.Body.String())
	}
}
