// Package k8s is the panel's Kubernetes module: cluster access, the policy
// layer, redaction, typed reads and the shared watch hub (see
// docs/k8s-module-design.md). It talks to the API server over plain HTTPS with
// its own small client instead of client-go: every request goes through
// Client.Do, which enforces the path allowlist and attaches the impersonated
// panel identity.
package k8s

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/gorilla/websocket"
)

var (
	ErrUnavailable = errors.New("kubernetes cluster is unavailable")
	ErrPathDenied  = errors.New("kubernetes API path is not allowed")
)

// Identity is the panel user a request acts as. The server-panel service
// account impersonates it, so the cluster's RBAC makes the final decision and
// the cluster's own audit log names the panel user.
type Identity struct {
	User   string
	Groups []string
}

// Endpoint is how the panel reaches one API server.
type Endpoint struct {
	Server string // https://host:port
	CA     []byte // PEM; empty means the system roots
	Token  string // bearer token (server-panel service account)
	// Client certificate, only used while bootstrapping an imported cluster.
	CertPEM, KeyPEM []byte
	// Dial replaces the network dialer (the Agent tunnel for Agent clusters).
	Dial func(ctx context.Context, network, address string) (net.Conn, error)
}

// Client is a minimal Kubernetes REST client.
type Client struct {
	server    *url.URL
	token     string
	http      *http.Client
	stream    *http.Client
	transport *http.Transport
	tls       *tls.Config
	dial      func(ctx context.Context, network, address string) (net.Conn, error)
	// allowProxy is an imported Prometheus ("namespace/service:port") the
	// panel may query through the service proxy.
	allowProxy atomicString
	// scope lists the namespaces a project-scoped identity (a member) may
	// read. Such an identity has no cluster-wide read, so Do answers its
	// cluster-wide list of a namespaced kind by reading each of those
	// namespaces as that identity and merging the items.
	scope func(ctx context.Context, as *Identity) (namespaces []string, scoped bool)
	// impersonationDenied refreshes the impersonator role after the cluster
	// refused an identity; it reports whether a retry may succeed.
	impersonationDenied func(ctx context.Context) bool
}

func NewClient(endpoint Endpoint) (*Client, error) {
	server, err := url.Parse(strings.TrimRight(strings.TrimSpace(endpoint.Server), "/"))
	if err != nil || server.Scheme != "https" || server.Host == "" {
		return nil, fmt.Errorf("invalid API server address %q", endpoint.Server)
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12}
	if len(endpoint.CA) > 0 {
		pool := x509.NewCertPool()
		if !pool.AppendCertsFromPEM(endpoint.CA) {
			return nil, errors.New("the cluster CA certificate is invalid")
		}
		tlsConfig.RootCAs = pool
	}
	if len(endpoint.CertPEM) > 0 {
		pair, err := tls.X509KeyPair(endpoint.CertPEM, endpoint.KeyPEM)
		if err != nil {
			return nil, errors.New("the client certificate is invalid")
		}
		tlsConfig.Certificates = []tls.Certificate{pair}
	}
	dial := endpoint.Dial
	if dial == nil {
		dialer := &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}
		dial = dialer.DialContext
	}
	// HTTP/2 multiplexes lists and long-lived watches over one connection,
	// which matters when that connection is an Agent tunnel session.
	transport := &http.Transport{
		DialContext:         dial,
		TLSClientConfig:     tlsConfig,
		ForceAttemptHTTP2:   true,
		MaxIdleConnsPerHost: 4,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 15 * time.Second,
	}
	return &Client{
		server:    server,
		token:     endpoint.Token,
		transport: transport,
		tls:       tlsConfig,
		dial:      dial,
		http:      &http.Client{Transport: transport, Timeout: 30 * time.Second},
		stream:    &http.Client{Transport: transport},
	}, nil
}

// Close drops idle connections (the cluster was edited or removed).
func (c *Client) Close() {
	if c != nil && c.transport != nil {
		c.transport.CloseIdleConnections()
	}
}

// Request is one API call.
type Request struct {
	Method      string
	Path        string
	Query       url.Values
	Body        []byte
	ContentType string
	As          *Identity // nil: the server-panel account itself
}

// StatusError is a non-2xx answer from the API server.
type StatusError struct {
	Code    int
	Reason  string
	Message string
}

func (e *StatusError) Error() string {
	if e.Message != "" {
		return fmt.Sprintf("kubernetes: %s (%d)", e.Message, e.Code)
	}
	return fmt.Sprintf("kubernetes: HTTP %d", e.Code)
}

// IsStatus reports an API error with the given HTTP code.
func IsStatus(err error, code int) bool {
	var status *StatusError
	return errors.As(err, &status) && status.Code == code
}

func (c *Client) build(ctx context.Context, request Request) (*http.Request, error) {
	if c == nil {
		return nil, ErrUnavailable
	}
	method := request.Method
	if method == "" {
		method = http.MethodGet
	}
	if err := AllowPath(method, request.Path, request.Query); err != nil && !(method == http.MethodGet && proxyAllowed(request.Path, c.allowProxy.Load())) {
		return nil, err
	}
	target := *c.server
	target.Path = strings.TrimRight(c.server.Path, "/") + request.Path
	target.RawQuery = request.Query.Encode()
	var body io.Reader
	if request.Body != nil {
		body = bytes.NewReader(request.Body)
	}
	httpRequest, err := http.NewRequestWithContext(ctx, method, target.String(), body)
	if err != nil {
		return nil, err
	}
	httpRequest.Header.Set("Accept", "application/json")
	httpRequest.Header.Set("User-Agent", "server-panel")
	if request.Body != nil {
		contentType := request.ContentType
		if contentType == "" {
			contentType = "application/json"
		}
		httpRequest.Header.Set("Content-Type", contentType)
	}
	if c.token != "" {
		httpRequest.Header.Set("Authorization", "Bearer "+c.token)
	}
	if request.As != nil {
		httpRequest.Header.Set("Impersonate-User", request.As.User)
		for _, group := range request.As.Groups {
			httpRequest.Header.Add("Impersonate-Group", group)
		}
	}
	return httpRequest, nil
}

// Do runs a request and decodes a JSON answer into out (when out is not nil).
func (c *Client) Do(ctx context.Context, request Request, out any) error {
	if c != nil && c.scope != nil && request.As != nil && (request.Method == "" || request.Method == http.MethodGet) {
		if resource, ok := namespacedList(request.Path); ok {
			if namespaces, scoped := c.scope(ctx, request.As); scoped {
				return c.fanOut(ctx, request, resource, namespaces, out)
			}
		}
	}
	return c.do(ctx, request, out, true)
}

// do runs one request. With retry, an identity the impersonator role does
// not list yet (a new panel account) gets one more try after a refresh.
func (c *Client) do(ctx context.Context, request Request, out any, retry bool) error {
	httpRequest, err := c.build(ctx, request)
	if err != nil {
		return err
	}
	response, err := c.http.Do(httpRequest)
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, 64<<20))
	if err != nil {
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		failure := statusError(response.StatusCode, data)
		if retry && response.StatusCode == http.StatusForbidden && request.As != nil && request.As != panelIdentity &&
			c.impersonationDenied != nil && strings.Contains(failure.Error(), "cannot impersonate") && c.impersonationDenied(ctx) {
			return c.do(ctx, request, out, false)
		}
		return failure
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	return json.Unmarshal(data, out)
}

// namespacedList finds the namespaced kind a cluster-wide list path reads.
func namespacedList(path string) (Resource, bool) {
	for _, resource := range append(Resources[:len(Resources):len(Resources)], extraResources...) {
		if resource.Namespaced && resource.Path("", "") == path {
			return resource, true
		}
	}
	return Resource{}, false
}

// fanOut reads a list namespace by namespace as the scoped identity, so
// the cluster still decides every read. A namespace the identity lost
// access to (a stale membership) is skipped. Pages do not span namespaces:
// each namespace is read up to the requested limit.
func (c *Client) fanOut(ctx context.Context, request Request, resource Resource, namespaces []string, out any) error {
	query := url.Values{}
	for key, values := range request.Query {
		if key != "continue" {
			query[key] = values
		}
	}
	items := []json.RawMessage{}
	for _, namespace := range namespaces {
		var page struct {
			Items []json.RawMessage `json:"items"`
		}
		inner := request
		inner.Path, inner.Query = resource.Path(namespace, ""), query
		httpRequest, err := c.build(ctx, inner)
		if err != nil {
			return err
		}
		response, err := c.http.Do(httpRequest)
		if err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		data, err := io.ReadAll(io.LimitReader(response.Body, 64<<20))
		response.Body.Close()
		if err != nil {
			return fmt.Errorf("%w: %v", ErrUnavailable, err)
		}
		if response.StatusCode == http.StatusForbidden || response.StatusCode == http.StatusNotFound {
			continue
		}
		if response.StatusCode < 200 || response.StatusCode > 299 {
			return statusError(response.StatusCode, data)
		}
		if err := json.Unmarshal(data, &page); err != nil {
			return err
		}
		items = append(items, page.Items...)
	}
	if out == nil {
		return nil
	}
	merged, err := json.Marshal(map[string]any{"apiVersion": "v1", "kind": "List", "metadata": map[string]any{}, "items": items})
	if err != nil {
		return err
	}
	return json.Unmarshal(merged, out)
}

// Stream runs a request whose body is read incrementally (watch, logs). The
// caller closes the returned body.
func (c *Client) Stream(ctx context.Context, request Request) (io.ReadCloser, error) {
	httpRequest, err := c.build(ctx, request)
	if err != nil {
		return nil, err
	}
	response, err := c.stream.Do(httpRequest)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	if response.StatusCode < 200 || response.StatusCode > 299 {
		data, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
		response.Body.Close()
		return nil, statusError(response.StatusCode, data)
	}
	return response.Body, nil
}

func statusError(code int, data []byte) error {
	var status struct {
		Reason  string `json:"reason"`
		Message string `json:"message"`
	}
	_ = json.Unmarshal(data, &status)
	if status.Message == "" {
		status.Message = strings.TrimSpace(string(data))
		if len(status.Message) > 300 {
			status.Message = status.Message[:300]
		}
	}
	return &StatusError{Code: code, Reason: status.Reason, Message: status.Message}
}

// WebSocket opens a streaming subresource (exec, attach) over WebSocket
// with the given subprotocols, through the same pinned dialer, TLS settings
// and impersonated identity as every other request.
func (c *Client) WebSocket(ctx context.Context, request Request, protocols []string) (*websocket.Conn, error) {
	httpRequest, err := c.build(ctx, request)
	if err != nil {
		return nil, err
	}
	target := *httpRequest.URL
	target.Scheme = "wss"
	header := http.Header{}
	for _, key := range []string{"Authorization", "Impersonate-User", "User-Agent"} {
		if value := httpRequest.Header.Get(key); value != "" {
			header.Set(key, value)
		}
	}
	for _, group := range httpRequest.Header.Values("Impersonate-Group") {
		header.Add("Impersonate-Group", group)
	}
	tlsConfig := c.tls.Clone()
	// The HTTP/2 transport may have added "h2"; WebSocket needs HTTP/1.1.
	tlsConfig.NextProtos = []string{"http/1.1"}
	dialer := websocket.Dialer{
		NetDialContext:   c.dial,
		TLSClientConfig:  tlsConfig,
		Subprotocols:     protocols,
		HandshakeTimeout: 20 * time.Second,
		ReadBufferSize:   32 << 10,
		WriteBufferSize:  32 << 10,
	}
	connection, response, err := dialer.DialContext(ctx, target.String(), header)
	if err != nil {
		if response != nil {
			data, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
			response.Body.Close()
			return nil, statusError(response.StatusCode, data)
		}
		return nil, fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	return connection, nil
}

type atomicString struct{ value atomic.Value }

func (a *atomicString) Load() string {
	value, _ := a.value.Load().(string)
	return value
}

func (a *atomicString) Store(value string) { a.value.Store(value) }

// AllowPrometheus lets the client query one imported Prometheus service.
func (c *Client) AllowPrometheus(namespaceService string) {
	if c != nil {
		c.allowProxy.Store(namespaceService)
	}
}
