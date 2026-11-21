package ai

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
)

// providerTransport is shared by every V8 AI request. Reusing one transport
// keeps DNS, TCP and TLS connections pooled across chat, capability probes and
// provider health checks while retaining the caller's context cancellation.
// TLS verification stays enabled because TLSClientConfig is intentionally nil.
var providerTransport http.RoundTripper = &retryTransport{base: baseProviderTransport, attempts: 3}

var baseProviderTransport = &http.Transport{
	Proxy: providerProxy,
	// Providers may be local (Ollama on the LAN); cloud metadata never is.
	DialContext:         netguard.Dialer(10*time.Second, true).DialContext,
	ForceAttemptHTTP2:   true,
	MaxIdleConns:        64,
	MaxIdleConnsPerHost: 16,
	MaxConnsPerHost:     32,
	IdleConnTimeout:     90 * time.Second,
	TLSHandshakeTimeout: 10 * time.Second,
	// Hosted reasoning models can take well over a minute before the first
	// byte when a large tool catalogue is attached.
	ResponseHeaderTimeout: 180 * time.Second,
	ExpectContinueTimeout: 1 * time.Second,
}

// NewProviderHTTPClient returns a bounded client backed by the shared V8
// provider pool. A custom client may still be injected through ai.Config for
// tests or deployments that provide their own transport policy.
func NewProviderHTTPClient(timeout time.Duration) *http.Client {
	if timeout <= 0 {
		timeout = providerStreamTimeout
	}
	return &http.Client{Transport: providerTransport, Timeout: timeout}
}

// providerProxy routes AI traffic through PANEL_AI_PROXY when set (for hosts
// whose direct path to the provider is unreliable), else the standard
// HTTPS_PROXY/NO_PROXY environment.
func providerProxy(request *http.Request) (*url.URL, error) {
	if raw := strings.TrimSpace(os.Getenv("PANEL_AI_PROXY")); raw != "" {
		return url.Parse(raw)
	}
	return http.ProxyFromEnvironment(request)
}

// retryTransport retries a request whose connection could not be
// established (dial, TLS handshake, reset before any response). Once a
// response arrives it is returned as-is; HTTP errors are never retried here.
type retryTransport struct {
	base     http.RoundTripper
	attempts int
}

type providerRetryTraceKey struct{}

// transportRetryStep is how much longer each connection retry waits; tests
// shorten it.
var transportRetryStep = 700 * time.Millisecond

func (t *retryTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	var lastErr error
	for attempt := 0; attempt < t.attempts; attempt++ {
		if err := request.Context().Err(); err != nil {
			return nil, err
		}
		current := request
		if attempt > 0 {
			if err := requireProviderRetry(request.Context()); err != nil {
				return nil, err
			}
			if request.Body != nil && request.GetBody == nil {
				return nil, lastErr
			}
			current = request.Clone(request.Context())
			if request.GetBody != nil {
				body, err := request.GetBody()
				if err != nil {
					return nil, lastErr
				}
				current.Body = body
			}
			select {
			case <-request.Context().Done():
				return nil, request.Context().Err()
			case <-time.After(time.Duration(attempt) * transportRetryStep):
			}
			if emit, ok := request.Context().Value(providerRetryTraceKey{}).(func()); ok {
				emit()
			}
		}
		var sent atomic.Bool
		current = current.Clone(httptrace.WithClientTrace(current.Context(), &httptrace.ClientTrace{WroteHeaders: func() { sent.Store(true) }, WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				sent.Store(true)
			}
		}}))
		response, err := t.base.RoundTrip(current)
		if err == nil {
			return response, nil
		}
		if response != nil && response.Body != nil {
			response.Body.Close()
		}
		if canceled := request.Context().Err(); canceled != nil {
			return nil, canceled
		}
		if sent.Load() && request.Method != http.MethodGet && request.Method != http.MethodHead && request.Method != http.MethodOptions {
			return nil, ErrProviderOutcomeUnknown
		}
		lastErr = err
		if !retriableTransportError(request.Context(), err) {
			return nil, err
		}
	}
	return nil, lastErr
}

func retriableTransportError(ctx context.Context, err error) bool {
	if ctx.Err() != nil {
		return false
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		// A response-header timeout means the provider accepted the request;
		// retrying would double the work and the wait.
		return !strings.Contains(err.Error(), "awaiting headers")
	}
	return errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || strings.Contains(err.Error(), "connection reset") || strings.Contains(err.Error(), "handshake") || strings.Contains(err.Error(), "connection refused") || strings.Contains(err.Error(), "no such host") || strings.Contains(err.Error(), "broken pipe")
}
