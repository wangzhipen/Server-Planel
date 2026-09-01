// Package server owns the versioned HTTP gateway. It provides the V8 seam
// while the legacy web mux remains the fallback for all existing routes.
package server

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	requestIDHeader = "X-Request-ID"
	principalKey    = "server.panel.principal"
)

var (
	ErrAuthenticationRequired = errors.New("authentication required")
	ErrPermissionDenied       = errors.New("permission denied")
	ErrContractMismatch       = errors.New("API contract mismatch")
)

// Principal is the small identity interface exposed to V8 handlers and
// services. It deliberately does not expose authentication storage details.
type Principal struct {
	ID       string
	Username string
	Role     string
}

type Authenticator func(context.Context, *http.Request) (Principal, error)
type PermissionChecker func(context.Context, Principal, *http.Request) error
type Auditor func(context.Context, Principal, *http.Request, int)

// Config describes the gateway seam. Legacy is kept outside Gin's business
// routes so V4/V7 behavior remains unchanged during the migration.
type Config struct {
	Legacy              http.Handler
	Authenticate        Authenticator
	Authorize           PermissionChecker
	Audit               Auditor
	APIContractHash     string
	APIVersion          string
	APIVersionHash      string
	RateLimit           *RateLimiter
	TrustContractHeader bool
}

// Gateway is the V8 HTTP adapter. Callers register only versioned routes;
// unknown legacy paths are delegated to Legacy.
type Gateway struct {
	engine *gin.Engine
	group  *gin.RouterGroup
	ws     *gin.RouterGroup
	legacy http.Handler
}

func NewGateway(config Config) *Gateway {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(gin.Recovery())
	gateway := &Gateway{engine: engine, legacy: config.Legacy}
	middleware := []gin.HandlerFunc{
		RequestIDMiddleware(),
		AuditMiddleware(config.Audit),
		AuthMiddleware(config.Authenticate),
		PermissionMiddleware(config.Authorize),
		RateLimitMiddleware(config.RateLimit),
		ContractMiddleware(ContractConfig{
			APIVersion:          config.APIVersion,
			APIVersionHash:      config.APIVersionHash,
			APIContractHash:     config.APIContractHash,
			TrustContractHeader: config.TrustContractHeader,
		}),
	}
	group := engine.Group("/api/v8")
	group.Use(middleware...)
	gateway.group = group
	ws := engine.Group("/ws/v8")
	ws.Use(middleware...)
	gateway.ws = ws
	engine.NoRoute(func(c *gin.Context) {
		if isGatewayPath(c.Request.URL.Path) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "V8 route not found"})
			return
		}
		if gateway.legacy != nil {
			gateway.legacy.ServeHTTP(c.Writer, c.Request)
			return
		}
		c.Status(http.StatusNotFound)
	})
	return gateway
}

// API returns the protected /api/v8 route group. Handlers should contain
// parsing and response mapping only; business behavior belongs behind it.
func (g *Gateway) API() *gin.RouterGroup { return g.group }

// WebSocket registers a protected V8 stream. The handler remains an
// http.Handler because websocket upgrades must reach the concrete transport
// without being translated into a JSON response by Gin.
func (g *Gateway) WebSocket(path string, handler http.Handler) {
	if g == nil || g.ws == nil || handler == nil || path == "" {
		return
	}
	g.ws.GET(path, func(c *gin.Context) {
		handler.ServeHTTP(c.Writer, c.Request)
		c.Abort()
	})
}

func (g *Gateway) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if !isGatewayPath(request.URL.Path) {
		if g.legacy != nil {
			g.legacy.ServeHTTP(writer, request)
			return
		}
		http.NotFound(writer, request)
		return
	}
	g.engine.ServeHTTP(writer, request)
}

func isGatewayPath(path string) bool {
	return strings.HasPrefix(path, "/api/v8/") || path == "/api/v8" || strings.HasPrefix(path, "/ws/v8/") || path == "/ws/v8"
}

func CurrentPrincipal(c *gin.Context) (Principal, bool) {
	value, exists := c.Get(principalKey)
	if !exists {
		return Principal{}, false
	}
	principal, ok := value.(Principal)
	return principal, ok
}

func RequestIDMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		requestID := strings.TrimSpace(c.GetHeader(requestIDHeader))
		if requestID == "" {
			requestID = uuid.NewString()
		}
		c.Set(requestIDHeader, requestID)
		c.Header(requestIDHeader, requestID)
		c.Next()
	}
}

func AuthMiddleware(authenticate Authenticator) gin.HandlerFunc {
	return func(c *gin.Context) {
		if authenticate == nil {
			c.AbortWithStatusJSON(http.StatusInternalServerError, gin.H{"success": false, "message": "authentication is not configured"})
			return
		}
		principal, err := authenticate(c.Request.Context(), c.Request)
		if err != nil || strings.TrimSpace(principal.ID) == "" {
			c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": ErrAuthenticationRequired.Error()})
			return
		}
		c.Set(principalKey, principal)
		c.Next()
	}
}

func PermissionMiddleware(authorize PermissionChecker) gin.HandlerFunc {
	return func(c *gin.Context) {
		if authorize != nil {
			principal, ok := CurrentPrincipal(c)
			if !ok {
				c.AbortWithStatusJSON(http.StatusUnauthorized, gin.H{"success": false, "message": ErrAuthenticationRequired.Error()})
				return
			}
			if err := authorize(c.Request.Context(), principal, c.Request); err != nil {
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": ErrPermissionDenied.Error()})
				return
			}
		}
		c.Next()
	}
}

func AuditMiddleware(audit Auditor) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Next()
		if audit == nil {
			return
		}
		principal, _ := CurrentPrincipal(c)
		audit(c.Request.Context(), principal, c.Request, c.Writer.Status())
	}
}

type ContractConfig struct {
	APIVersion          string
	APIVersionHash      string
	APIContractHash     string
	TrustContractHeader bool
}

func ContractMiddleware(config ContractConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		if config.APIVersion != "" {
			c.Header("X-API-Version", config.APIVersion)
		}
		if config.APIVersionHash != "" {
			c.Header("X-API-Version-Hash", config.APIVersionHash)
		}
		if config.APIContractHash != "" {
			c.Header("X-API-Contract-Hash", config.APIContractHash)
		}
		if config.TrustContractHeader {
			provided := strings.TrimSpace(c.GetHeader("X-API-Contract-Hash"))
			if provided != "" && config.APIContractHash != "" && provided != config.APIContractHash {
				c.AbortWithStatusJSON(http.StatusConflict, gin.H{"success": false, "message": ErrContractMismatch.Error()})
				return
			}
		}
		c.Next()
	}
}

type RateLimiter struct {
	limit  int
	window time.Duration
	mu     sync.Mutex
	items  map[string]rateWindow
}

type rateWindow struct {
	started time.Time
	count   int
}

func NewRateLimiter(limit int, window time.Duration) *RateLimiter {
	if limit <= 0 {
		limit = 120
	}
	if window <= 0 {
		window = time.Minute
	}
	return &RateLimiter{limit: limit, window: window, items: map[string]rateWindow{}}
}

func RateLimitMiddleware(limiter *RateLimiter) gin.HandlerFunc {
	return func(c *gin.Context) {
		if limiter == nil || limiter.allow(clientKey(c.Request)) {
			c.Next()
			return
		}
		c.AbortWithStatusJSON(http.StatusTooManyRequests, gin.H{"success": false, "message": "rate limit exceeded"})
	}
}

func (l *RateLimiter) allow(key string) bool {
	now := time.Now()
	l.mu.Lock()
	defer l.mu.Unlock()
	item := l.items[key]
	if item.started.IsZero() || now.Sub(item.started) >= l.window {
		l.items[key] = rateWindow{started: now, count: 1}
		return true
	}
	if item.count >= l.limit {
		return false
	}
	item.count++
	l.items[key] = item
	return true
}

func clientKey(request *http.Request) string {
	if host, _, err := net.SplitHostPort(request.RemoteAddr); err == nil && host != "" {
		return host
	}
	if request.RemoteAddr != "" {
		return request.RemoteAddr
	}
	return "unknown"
}
