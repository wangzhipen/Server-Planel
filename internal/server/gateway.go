// Package server owns the versioned HTTP gateway. It provides the V8 API seam
// while the web mux remains the fallback for non-V8 pages and sockets.
package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/logctx"
	"github.com/gin-gonic/gin"
)

const (
	requestIDHeader = "X-Request-ID"
	principalKey    = "server.panel.principal"
)

type principalContextKey struct{}

type responseControllerKey struct{}

// SetResponseWriteDeadline reaches the original HTTP transport before Gin
// wraps it. Gin's writer does not implement ResponseController.Unwrap.
func SetResponseWriteDeadline(request *http.Request, deadline time.Time) error {
	controller, ok := request.Context().Value(responseControllerKey{}).(*http.ResponseController)
	if !ok {
		return http.ErrNotSupported
	}
	return controller.SetWriteDeadline(deadline)
}

var (
	ErrAuthenticationRequired = errors.New("authentication required")
	ErrPermissionDenied       = errors.New("permission denied")
	ErrContractMismatch       = errors.New("API contract mismatch")
	// ErrHostIDRequired is a host route called without its hostId: a bad
	// request, not a refusal (A-02, 2026-11 inspection).
	ErrHostIDRequired = errors.New("hostId is required")
	// ErrReauthRequired refuses a sensitive action until the session
	// confirms its owner again; the answer carries code REAUTH_REQUIRED.
	ErrReauthRequired = errors.New("请先确认身份")
)

// Principal is the small identity interface exposed to V8 handlers and
// services. It deliberately does not expose authentication storage details.
type Principal struct {
	ID       string
	Username string
	Role     string
	// Restricted is "password" or "mfa" while the account must first change
	// its password or enable two-factor authentication; only the account
	// routes are admitted until then.
	Restricted string
	// AuthMethod records how the principal was authenticated ("session",
	// "apitoken", or "ai") so downstream guards never re-parse raw headers.
	AuthMethod string
}

type Authenticator func(context.Context, *http.Request) (Principal, error)
type PermissionChecker func(context.Context, Principal, *http.Request) error
type Auditor func(context.Context, Principal, *http.Request, int)

// Config describes the gateway seam. Public is kept outside Gin's protected
// API group for the small set of V8 application, authentication and asset
// endpoints that are served by the panel mux.
type Config struct {
	Public              http.Handler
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
// non-API requests are delegated to the V8 public handler.
type Gateway struct {
	engine *gin.Engine
	group  *gin.RouterGroup
	ws     *gin.RouterGroup
	public http.Handler
}

func NewGateway(config Config) *Gateway {
	gin.SetMode(gin.ReleaseMode)
	engine := gin.New()
	engine.Use(gin.Recovery())
	gateway := &Gateway{engine: engine, public: config.Public}
	middleware := []gin.HandlerFunc{
		RequestIDMiddleware(),
		RequestLogMiddleware(),
		ServerTimingMiddleware(),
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
	group.Use(GzipMiddleware())
	group.Use(middleware...)
	gateway.group = group
	ws := engine.Group("/ws/v8")
	ws.Use(middleware...)
	gateway.ws = ws
	engine.NoRoute(func(c *gin.Context) {
		if isGatewayPath(c.Request.URL.Path) {
			c.JSON(http.StatusNotFound, gin.H{"success": false, "message": "route not found"})
			return
		}
		if gateway.public != nil {
			gateway.public.ServeHTTP(c.Writer, c.Request)
			return
		}
		c.Status(http.StatusNotFound)
	})
	return gateway
}

type serverTimingKey struct{}

type timingPart struct {
	name string
	dur  time.Duration
}

type timingCollector struct {
	mu    sync.Mutex
	parts []timingPart
}

// AddServerTiming records a named backend phase for the current request. It is
// safe for handlers and services to call from nested contexts; the gateway
// emits the collected phases before the first response byte is written.
func AddServerTiming(ctx context.Context, name string, duration time.Duration) {
	if ctx == nil || strings.TrimSpace(name) == "" || duration < 0 {
		return
	}
	collector, _ := ctx.Value(serverTimingKey{}).(*timingCollector)
	if collector == nil {
		return
	}
	collector.mu.Lock()
	collector.parts = append(collector.parts, timingPart{name: strings.TrimSpace(name), dur: duration})
	collector.mu.Unlock()
}

type timingResponseWriter struct {
	gin.ResponseWriter
	started   time.Time
	collector *timingCollector
	committed bool
}

func (w *timingResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *timingResponseWriter) commit() {
	if w.committed {
		return
	}
	w.committed = true
	parts := []string{fmt.Sprintf("gateway;dur=%.1f", float64(time.Since(w.started).Microseconds())/1000)}
	if w.collector != nil {
		w.collector.mu.Lock()
		for _, part := range w.collector.parts {
			parts = append(parts, fmt.Sprintf("%s;dur=%.1f", part.name, float64(part.dur.Microseconds())/1000))
		}
		w.collector.mu.Unlock()
	}
	w.Header().Set("Server-Timing", strings.Join(parts, ", "))
}

func (w *timingResponseWriter) WriteHeader(code int) { w.commit(); w.ResponseWriter.WriteHeader(code) }
func (w *timingResponseWriter) WriteHeaderNow()      { w.commit(); w.ResponseWriter.WriteHeaderNow() }
func (w *timingResponseWriter) Write(value []byte) (int, error) {
	w.commit()
	return w.ResponseWriter.Write(value)
}
func (w *timingResponseWriter) WriteString(value string) (int, error) {
	w.commit()
	return w.ResponseWriter.WriteString(value)
}
func (w *timingResponseWriter) Flush() { w.commit(); w.ResponseWriter.Flush() }

// ServerTimingMiddleware adds an observable first-byte budget without
// buffering responses. Named phase timings can be appended by deeper layers.
func ServerTimingMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		collector := &timingCollector{}
		request := c.Request.WithContext(context.WithValue(c.Request.Context(), serverTimingKey{}, collector))
		c.Request = request
		c.Writer = &timingResponseWriter{ResponseWriter: c.Writer, started: time.Now(), collector: collector}
		c.Next()
	}
}

// API returns the protected /api/v8 route group. Handlers should contain
// parsing and response mapping only; business behavior belongs behind it.
func (g *Gateway) API() *gin.RouterGroup { return g.group }

// Routes lists the registered routes (for policy coverage tests).
func (g *Gateway) Routes() gin.RoutesInfo { return g.engine.Routes() }

// WebSocket registers a protected V8 stream. The concrete handler owns the
// upgrade and stream lifecycle; Gin only supplies the authenticated request.
func (g *Gateway) WebSocket(path string, handler http.Handler) {
	if g == nil || g.ws == nil || handler == nil || strings.TrimSpace(path) == "" {
		return
	}
	g.ws.GET(path, func(c *gin.Context) {
		handler.ServeHTTP(c.Writer, c.Request)
		c.Abort()
	})
}

func (g *Gateway) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	if !isGatewayPath(request.URL.Path) {
		if g.public != nil {
			g.public.ServeHTTP(writer, request)
			return
		}
		http.NotFound(writer, request)
		return
	}
	request = request.WithContext(context.WithValue(request.Context(), responseControllerKey{}, http.NewResponseController(writer)))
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
		// A client's ID is kept only when it can't forge a log line.
		requestID := logctx.AcceptID(c.GetHeader(requestIDHeader))
		c.Set(requestIDHeader, requestID)
		c.Header(requestIDHeader, requestID)
		c.Request = c.Request.WithContext(logctx.With(c.Request.Context(), logctx.Fields{RequestID: requestID, Module: logctx.ModuleOf(c.Request.URL.Path)}))
		c.Next()
	}
}

// failureWriter keeps the start of a 5xx response body, so the log line
// says what failed without every handler logging it.
type failureWriter struct {
	gin.ResponseWriter
	body []byte
}

func (w *failureWriter) keep(p []byte) {
	if w.Status() >= 500 && len(w.body) < 400 {
		w.body = append(w.body, p[:min(len(p), 400-len(w.body))]...)
	}
}

// Unwrap lets http.ResponseController reach the connection (write deadlines).
func (w *failureWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *failureWriter) Write(p []byte) (int, error) {
	w.keep(p)
	return w.ResponseWriter.Write(p)
}

func (w *failureWriter) WriteString(s string) (int, error) {
	w.keep([]byte(s))
	return w.ResponseWriter.WriteString(s)
}

// failureMessage is the "message" (or "error") of a JSON error body.
func failureMessage(body []byte) string {
	var parsed struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	if json.Unmarshal(body, &parsed) == nil {
		if parsed.Message != "" {
			return parsed.Message
		}
		return parsed.Error
	}
	return strings.TrimSpace(string(body))
}

// RequestLogMiddleware logs failed (5xx) and slow API requests with their
// request ID, user, host and module, so a reported ID leads to the line.
func RequestLogMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		started := time.Now()
		writer := &failureWriter{ResponseWriter: c.Writer}
		c.Writer = writer
		c.Next()
		status, elapsed := c.Writer.Status(), time.Since(started)
		// Streams and WebSockets stay open by design.
		if c.GetHeader("Upgrade") != "" || strings.Contains(c.Writer.Header().Get("Content-Type"), "event-stream") {
			return
		}
		if status >= 500 || elapsed > 5*time.Second {
			ctx := logctx.With(c.Request.Context(), logctx.Fields{Host: c.Param("hostId")})
			args := []any{"method", c.Request.Method, "path", c.Request.URL.Path, "status", status, "elapsed", elapsed.Round(time.Millisecond).String()}
			if message := failureMessage(writer.body); message != "" {
				args = append(args, "error", message)
			}
			// The cause a handler attached with c.Error: the answer keeps
			// it to a plain sentence, the log needs the real error (O-03).
			if status >= 500 && len(c.Errors) > 0 {
				args = append(args, "cause", c.Errors.Last().Err.Error())
			}
			if status >= 500 {
				logctx.Error(ctx, "request failed", args...)
			} else {
				logctx.Warn(ctx, "slow request", args...)
			}
		}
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
		ctx := logctx.With(c.Request.Context(), logctx.Fields{User: principal.Username})
		c.Request = c.Request.WithContext(context.WithValue(ctx, principalContextKey{}, principal))
		c.Next()
	}
}

func PrincipalFromContext(ctx context.Context) (Principal, bool) {
	if ctx == nil {
		return Principal{}, false
	}
	principal, ok := ctx.Value(principalContextKey{}).(Principal)
	return principal, ok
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
				if errors.Is(err, ErrReauthRequired) {
					c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "code": "REAUTH_REQUIRED", "message": ErrReauthRequired.Error()})
					return
				}
				if errors.Is(err, ErrHostIDRequired) {
					c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"success": false, "code": "HOST_ID_REQUIRED", "message": ErrHostIDRequired.Error()})
					return
				}
				c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"success": false, "message": ErrPermissionDenied.Error()})
				return
			}
		}
		c.Next()
	}
}

func AuditMiddleware(audit Auditor) gin.HandlerFunc {
	return func(c *gin.Context) {
		if audit == nil {
			c.Next()
			return
		}
		recorder := &failureRecorder{ResponseWriter: c.Writer}
		c.Writer = recorder
		c.Next()
		principal, _ := CurrentPrincipal(c)
		ctx := c.Request.Context()
		if message := recorder.message(); message != "" {
			ctx = context.WithValue(ctx, failureMessageKey{}, message)
		}
		audit(ctx, principal, c.Request, c.Writer.Status())
	}
}

type failureMessageKey struct{}

// FailureMessage is the "message" a failed request answered with, so the
// audit log records why it failed and not only that it did.
func FailureMessage(ctx context.Context) string {
	message, _ := ctx.Value(failureMessageKey{}).(string)
	return message
}

// failureRecorder keeps the first bytes of an error response body.
type failureRecorder struct {
	gin.ResponseWriter
	failed bytes.Buffer
}

func (r *failureRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }

func (r *failureRecorder) Write(data []byte) (int, error) {
	if r.Status() >= http.StatusBadRequest && r.failed.Len() < 2048 {
		r.failed.Write(data[:min(len(data), 2048-r.failed.Len())])
	}
	return r.ResponseWriter.Write(data)
}

func (r *failureRecorder) WriteString(text string) (int, error) {
	return r.Write([]byte(text))
}

func (r *failureRecorder) message() string {
	if r.failed.Len() == 0 {
		return ""
	}
	var body struct {
		Message string `json:"message"`
		Error   string `json:"error"`
	}
	message := ""
	if json.Unmarshal(r.failed.Bytes(), &body) == nil {
		message = strings.TrimSpace(body.Message)
		if message == "" {
			message = strings.TrimSpace(body.Error)
		}
	} else if text := strings.TrimSpace(r.failed.String()); utf8.ValidString(text) && !strings.HasPrefix(text, "<") {
		// Plain-text errors (http.Error in the WebSocket and terminal paths,
		// a refused upgrade) keep their first line, so a failure is never
		// recorded without its reason.
		message, _, _ = strings.Cut(text, "\n")
		message = strings.TrimSpace(message)
	}
	if runes := []rune(message); len(runes) > 300 {
		message = string(runes[:300])
	}
	return message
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
	limit         int
	window        time.Duration
	clientAddress func(*http.Request) string
	mu            sync.Mutex
	items         map[string]rateWindow
}

// SetClientAddress configures how the limiter extracts the caller IP (e.g.
// honoring TrustedProxyPolicy behind a reverse proxy).
func (l *RateLimiter) SetClientAddress(fn func(*http.Request) string) {
	if l != nil {
		l.clientAddress = fn
	}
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
		if limiter == nil || limiter.allow(limiter.keyFor(c.Request)) {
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
	// Bound memory for scanners and short-lived clients. Expired entries are
	// cheap to discard while the lock is held; if the cap is still reached,
	// fail closed for a new key until an existing window expires.
	if _, exists := l.items[key]; !exists && len(l.items) >= 4096 {
		for itemKey, item := range l.items {
			if item.started.IsZero() || now.Sub(item.started) >= l.window {
				delete(l.items, itemKey)
			}
		}
		if len(l.items) >= 4096 {
			return false
		}
	}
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

// Allow exposes the same bounded limiter to the V8 WebSocket boundary. Web
// sockets do not pass through Gin's HTTP middleware, so they must share the
// gateway's admission policy explicitly.
func (l *RateLimiter) keyFor(request *http.Request) string {
	if l != nil && l.clientAddress != nil && request != nil {
		if addr := strings.TrimSpace(l.clientAddress(request)); addr != "" {
			return addr
		}
	}
	return clientKey(request)
}

func (l *RateLimiter) Allow(request *http.Request) bool {
	if l == nil || request == nil {
		return true
	}
	return l.allow(l.keyFor(request))
}

// AllowKey applies the same bounded limiter with an authenticated-protocol
// identity when one is available. Agent traffic can legitimately originate
// from a shared NAT address; keying every heartbeat by source IP would make a
// healthy fleet hit the per-client budget even though each Agent is distinct.
// Callers must still perform protocol authentication separately.
func (l *RateLimiter) AllowKey(request *http.Request, key string) bool {
	if l == nil {
		return true
	}
	key = strings.TrimSpace(key)
	if key == "" {
		return l.Allow(request)
	}
	return l.allow(key)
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
