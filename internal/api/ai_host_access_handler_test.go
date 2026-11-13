package api

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/server"
	"github.com/gin-gonic/gin"
)

// hostAccessFake lets "h-*" hosts through for everyone, with operate on
// "h-full" and "h-ro" and view only on "h-view"; "other" is denied.
type hostAccessFake struct{}

func (hostAccessFake) AuthorizeHost(_ hosts.User, hostID string) (hosts.Host, error) {
	if hostID == "other" {
		return hosts.Host{}, hosts.ErrDenied
	}
	return hosts.Host{ID: hostID}, nil
}

func (hostAccessFake) HostLevel(_ hosts.User, hostID string) (hosts.Level, error) {
	if hostID == "h-view" {
		return hosts.LevelView, nil
	}
	return hosts.LevelOperate, nil
}

func TestHostAIAccessCombinesHostLevelAndUserPermission(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	service := core.NewService(db, core.Config{ProviderID: "test", BaseURL: "http://127.0.0.1:1", Model: "m", APIKey: "k", AllowHTTP: true, AllowPrivate: true})
	if _, err := service.SetHostPolicies(context.Background(), map[string]string{"h-off": "off", "h-ro": "readonly"}); err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "u1", Role: hosts.RoleMember})
		c.Next()
	})
	RegisterAIExtraRoutes(group, &AIExtraHandler{Core: service, Hosts: hostAccessFake{}})

	for host, want := range map[string]struct {
		access    string
		canChange bool
		reason    bool
	}{
		"h-full": {"full", true, false},
		"h-ro":   {"readonly", false, true},
		"h-off":  {"off", false, true},
		"h-view": {"full", false, true},
		"other":  {"denied", false, true},
	} {
		record := httptest.NewRecorder()
		engine.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v8/ai/hosts/"+host+"/access", nil))
		var body struct {
			Access    string `json:"access"`
			CanChange bool   `json:"canChange"`
			Reason    string `json:"reason"`
		}
		if record.Code != http.StatusOK || json.Unmarshal(record.Body.Bytes(), &body) != nil {
			t.Fatalf("%s: %d %s", host, record.Code, record.Body.String())
		}
		if body.Access != want.access || body.CanChange != want.canChange || (body.Reason != "") != want.reason {
			t.Errorf("%s: got %+v, want %+v", host, body, want)
		}
	}
}

func TestHostAIAccessNeedsSignIn(t *testing.T) {
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	RegisterAIExtraRoutes(engine.Group("/api/v8"), &AIExtraHandler{Hosts: hostAccessFake{}})
	record := httptest.NewRecorder()
	engine.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v8/ai/hosts/h-full/access", nil))
	if record.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous request: %d", record.Code)
	}
}

func TestDraftRouteChecksHostAndInput(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	db.SetMaxOpenConns(1)
	defer db.Close()
	service := core.NewService(db, core.Config{ProviderID: "test", BaseURL: "http://127.0.0.1:1", Model: "m", APIKey: "k", AllowHTTP: true, AllowPrivate: true})
	if _, err := service.SetHostPolicies(context.Background(), map[string]string{"h-off": "off"}); err != nil {
		t.Fatal(err)
	}
	engine := gin.New()
	group := engine.Group("/api/v8")
	group.Use(func(c *gin.Context) {
		c.Set("server.panel.principal", server.Principal{ID: "u1", Role: hosts.RoleMember})
		c.Next()
	})
	RegisterAIExtraRoutes(group, &AIExtraHandler{Core: service, Hosts: hostAccessFake{}})
	for body, want := range map[string]int{
		`{"kind":"cron","description":"daily","hostId":"other"}`: http.StatusForbidden,
		`{"kind":"cron","description":"daily","hostId":"h-off"}`: http.StatusForbidden,
		`{"kind":"shell","description":"daily"}`:                 http.StatusBadRequest,
		`{"kind":"cron","description":""}`:                       http.StatusBadRequest,
		`not json`:                                               http.StatusBadRequest,
	} {
		record := httptest.NewRecorder()
		engine.ServeHTTP(record, httptest.NewRequest(http.MethodPost, "/api/v8/ai/draft", strings.NewReader(body)))
		if record.Code != want {
			t.Errorf("%s: %d %s", body, record.Code, record.Body.String())
		}
	}
}
