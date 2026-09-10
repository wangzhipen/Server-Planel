package ai

import (
	"net"
	"net/http"
	"time"
)

// providerTransport is shared by every V8 AI request. Reusing one transport
// keeps DNS, TCP and TLS connections pooled across chat, capability probes and
// provider health checks while retaining the caller's context cancellation.
// TLS verification stays enabled because TLSClientConfig is intentionally nil.
var providerTransport = &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	ForceAttemptHTTP2:     true,
	MaxIdleConns:          64,
	MaxIdleConnsPerHost:   16,
	MaxConnsPerHost:       32,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ResponseHeaderTimeout: 90 * time.Second,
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
