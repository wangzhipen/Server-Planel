package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
)

func TestGinGatewayRunsMiddlewareAndKeepsV8PublicFallback(t *testing.T) {
	var audited int
	gateway := NewGateway(Config{
		Public: http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
			writer.WriteHeader(http.StatusTeapot)
		}),
		Authenticate: func(context.Context, *http.Request) (Principal, error) {
			return Principal{ID: "user-1", Role: "member"}, nil
		},
		Authorize: func(context.Context, Principal, *http.Request) error { return nil },
		Audit: func(_ context.Context, principal Principal, _ *http.Request, status int) {
			if principal.ID == "user-1" && status == http.StatusOK {
				audited++
			}
		},
		APIContractHash: "contract-1",
		APIVersion:      "v8",
		APIVersionHash:  "version-1",
		RateLimit:       NewRateLimiter(2, time.Minute),
	})
	gateway.API().GET("/probe", func(c *gin.Context) {
		AddServerTiming(c.Request.Context(), "handler", 750*time.Microsecond)
		c.JSON(http.StatusOK, gin.H{"ok": true})
	})

	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v8/probe", nil)
	gateway.ServeHTTP(record, request)
	if record.Code != http.StatusOK || record.Header().Get("X-Request-ID") == "" || record.Header().Get("X-API-Version") != "v8" || record.Header().Get("X-API-Contract-Hash") != "contract-1" || !strings.Contains(record.Header().Get("Server-Timing"), "gateway") || !strings.Contains(record.Header().Get("Server-Timing"), "handler") {
		t.Fatalf("gateway response status=%d headers=%v body=%s", record.Code, record.Header(), record.Body.String())
	}
	if audited != 1 {
		t.Fatalf("audit count=%d want 1", audited)
	}

	public := httptest.NewRecorder()
	gateway.ServeHTTP(public, httptest.NewRequest(http.MethodGet, "/app", nil))
	if public.Code != http.StatusTeapot {
		t.Fatalf("public status=%d want %d", public.Code, http.StatusTeapot)
	}
}

func TestGinGatewayRejectsContractMismatchAndPermission(t *testing.T) {
	gateway := NewGateway(Config{
		Authenticate: func(context.Context, *http.Request) (Principal, error) {
			return Principal{ID: "user-1", Role: "member"}, nil
		},
		Authorize:           func(context.Context, Principal, *http.Request) error { return ErrPermissionDenied },
		APIContractHash:     "contract-1",
		TrustContractHeader: true,
	})
	gateway.API().GET("/probe", func(c *gin.Context) { c.Status(http.StatusOK) })

	permission := httptest.NewRecorder()
	gateway.ServeHTTP(permission, httptest.NewRequest(http.MethodGet, "/api/v8/probe", nil))
	if permission.Code != http.StatusForbidden {
		t.Fatalf("permission status=%d body=%s", permission.Code, permission.Body.String())
	}

	contract := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/api/v8/probe", nil)
	request.Header.Set("X-API-Contract-Hash", "stale")
	gateway = NewGateway(Config{
		Authenticate:    func(context.Context, *http.Request) (Principal, error) { return Principal{ID: "u"}, nil },
		APIContractHash: "contract-1", TrustContractHeader: true,
	})
	gateway.API().GET("/probe", func(c *gin.Context) { c.Status(http.StatusOK) })
	gateway.ServeHTTP(contract, request)
	if contract.Code != http.StatusConflict {
		t.Fatalf("contract status=%d body=%s", contract.Code, contract.Body.String())
	}
}

func TestGinGatewayProtectsV8WebSocketsWithTheSameMiddleware(t *testing.T) {
	var authorized bool
	gateway := NewGateway(Config{
		Authenticate: func(context.Context, *http.Request) (Principal, error) {
			return Principal{ID: "user-1", Role: "member"}, nil
		},
		Authorize: func(_ context.Context, principal Principal, request *http.Request) error {
			authorized = principal.ID == "user-1" && request.URL.Query().Get("hostId") == "host-1"
			if !authorized {
				return ErrPermissionDenied
			}
			return nil
		},
		APIContractHash: "contract-1",
		APIVersion:      "v8",
	})
	gateway.WebSocket("/probe", http.HandlerFunc(func(writer http.ResponseWriter, _ *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	}))

	record := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/ws/v8/probe?hostId=host-1", nil)
	gateway.ServeHTTP(record, request)
	if record.Code != http.StatusNoContent || !authorized || record.Header().Get("X-Request-ID") == "" || record.Header().Get("X-API-Version") != "v8" {
		t.Fatalf("websocket middleware status=%d authorized=%v headers=%v body=%s", record.Code, authorized, record.Header(), record.Body.String())
	}

	denied := httptest.NewRecorder()
	gateway.ServeHTTP(denied, httptest.NewRequest(http.MethodGet, "/ws/v8/probe?hostId=other", nil))
	if denied.Code != http.StatusForbidden {
		t.Fatalf("websocket denied status=%d body=%s", denied.Code, denied.Body.String())
	}
}

func TestRateLimiterRejectsAfterLimit(t *testing.T) {
	gateway := NewGateway(Config{
		Authenticate: func(context.Context, *http.Request) (Principal, error) { return Principal{ID: "u"}, nil },
		RateLimit:    NewRateLimiter(1, time.Minute),
	})
	gateway.API().GET("/probe", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	for index, want := range []int{http.StatusNoContent, http.StatusTooManyRequests} {
		record := httptest.NewRecorder()
		gateway.ServeHTTP(record, httptest.NewRequest(http.MethodGet, "/api/v8/probe", nil))
		if record.Code != want {
			t.Fatalf("request %d status=%d want %d", index, record.Code, want)
		}
	}
}

func TestRateLimiterPartitionsSharedAgentAddressByIdentity(t *testing.T) {
	limiter := NewRateLimiter(1, time.Minute)
	request := httptest.NewRequest(http.MethodPost, "/agent/v8/heartbeat", nil)
	request.RemoteAddr = "192.0.2.10:443"
	if !limiter.AllowKey(request, "agent:first") {
		t.Fatal("first Agent identity was rejected")
	}
	if limiter.AllowKey(request, "agent:first") {
		t.Fatal("same Agent identity exceeded its budget")
	}
	if !limiter.AllowKey(request, "agent:second") {
		t.Fatal("shared source address incorrectly coupled distinct Agent identities")
	}
}
func TestServerTimingPreservesResponseControllerDeadlines(t *testing.T) {
	gateway := NewGateway(Config{Audit: func(context.Context, Principal, *http.Request, int) {}, Authenticate: func(context.Context, *http.Request) (Principal, error) {
		return Principal{ID: "fixture", Role: "admin"}, nil
	}, Authorize: func(context.Context, Principal, *http.Request) error { return nil }})
	gateway.API().GET("/deadline-fixture", func(c *gin.Context) {
		controller := http.NewResponseController(c.Writer)
		if err := controller.SetWriteDeadline(time.Now().Add(time.Second)); err != nil {
			c.String(http.StatusInternalServerError, "deadline unsupported")
			return
		}
		defer controller.SetWriteDeadline(time.Time{})
		c.String(http.StatusOK, "deadline supported")
	})
	server := httptest.NewServer(gateway)
	defer server.Close()
	response, err := http.Get(server.URL + "/api/v8/deadline-fixture")
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatal("response controller was blocked by middleware", response.StatusCode)
	}
}
