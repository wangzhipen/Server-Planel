package mcpserver

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/netguard"
	"github.com/google/uuid"
)

// External is one MCP server the panel's AI may use. Header values carry
// credentials and are sealed at rest; the browser only sees their names.
type External struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	URL     string            `json:"url"`
	Enabled bool              `json:"enabled"`
	Headers map[string]string `json:"headers,omitempty"`
	// AllowChanges offers tools that are not marked read-only (always with
	// a confirmation, and to administrators only).
	AllowChanges bool      `json:"allowChanges"`
	UpdatedAt    time.Time `json:"updatedAt"`
	// Status from the last tool listing.
	ToolCount int    `json:"toolCount"`
	LastError string `json:"lastError,omitempty"`
	// plain: header values are as written in a workspace's mcp.json, not
	// sealed (DA9).
	plain bool
	// publicOnly: block loopback and private/LAN networks (used for non-admin
	// personal MCP servers running on the panel).
	publicOnly bool
}

// ExternalView is what the browser sees.
type ExternalView struct {
	External
	Headers    []string   `json:"headerNames"`
	ServerName string     `json:"serverName,omitempty"`
	ToolNames  []string   `json:"toolNames,omitempty"`
	CheckedAt  *time.Time `json:"checkedAt,omitempty"`
}

type remoteTool struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	InputSchema map[string]any `json:"inputSchema"`
	Annotations struct {
		ReadOnlyHint    *bool `json:"readOnlyHint"`
		DestructiveHint *bool `json:"destructiveHint"`
	} `json:"annotations"`
}

type listing struct {
	at         time.Time
	serverName string
	tools      []remoteTool
	err        error
}

// Client manages external servers and their tools.
type Client struct {
	AI   *ai.Service
	Seal func(string) (string, error)
	Open func(string) (string, error)
	HTTP *http.Client

	mu       sync.Mutex
	listings map[string]listing
	// refreshing holds the listings under way, so a server is asked once.
	refreshing map[string]chan struct{}
	sessions   map[string]string
	nextID     atomic.Int64
}

const (
	externalKey  = "mcp.servers"
	listingFresh = 5 * time.Minute
)

var (
	ErrExternalInvalid  = errors.New("MCP 服务器地址或名称无效")
	ErrExternalNotFound = errors.New("MCP server not found")
	// ErrExternalNotListed: the server has not answered yet.
	ErrExternalNotListed = errors.New("MCP server tools are not listed yet")
	headerName           = regexp.MustCompile(`^[A-Za-z0-9-]{1,64}$`)
)

// mcpTransport is shared so connections to admin MCP servers are reused.
var mcpTransport = &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: netguard.Dialer(10*time.Second, true).DialContext, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 90 * time.Second}

// mcpPublicTransport blocks loopback, LAN and private networks for non-admin personal MCP servers.
var mcpPublicTransport = &http.Transport{Proxy: http.ProxyFromEnvironment, DialContext: netguard.Dialer(10*time.Second, false).DialContext, TLSHandshakeTimeout: 10 * time.Second, IdleConnTimeout: 90 * time.Second}

func (c *Client) httpClientFor(server External) *http.Client {
	transport := mcpTransport
	if server.publicOnly {
		transport = mcpPublicTransport
	}
	client := http.Client{Timeout: 60 * time.Second, Transport: transport}
	if c.HTTP != nil {
		client = *c.HTTP
	}
	// No redirect is necessary for MCP. Refuse before any custom credential,
	// session or payload can cross the configured endpoint boundary.
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &client
}

func (c *Client) load(ctx context.Context) []External {
	var items []External
	if c != nil && c.AI != nil {
		_ = c.AI.Setting(ctx, externalKey, &items)
	}
	return items
}

func (c *Client) store(ctx context.Context, items []External) error {
	return c.AI.SetSetting(ctx, externalKey, items)
}

func (c *Client) Servers(ctx context.Context) []ExternalView {
	views := []ExternalView{}
	for _, item := range c.load(ctx) {
		view := ExternalView{External: item, Headers: []string{}}
		for name := range item.Headers {
			view.Headers = append(view.Headers, name)
		}
		view.External.Headers = nil
		c.mu.Lock()
		if cached, ok := c.listings[item.ID]; ok {
			at := cached.at
			view.CheckedAt, view.ServerName = &at, cached.serverName
			for _, tool := range cached.tools {
				view.ToolNames = append(view.ToolNames, tool.Name)
			}
		}
		c.mu.Unlock()
		views = append(views, view)
	}
	return views
}

// Save creates or updates a server. Headers with an empty value keep the
// stored value; a header missing from the map is removed.
func (c *Client) Save(ctx context.Context, input External, keep []string) (ExternalView, error) {
	input.Name = strings.TrimSpace(input.Name)
	input.URL = strings.TrimSpace(input.URL)
	parsed, err := url.Parse(input.URL)
	if input.Name == "" || len([]rune(input.Name)) > 40 || err != nil || (parsed.Scheme != "https" && parsed.Scheme != "http") || parsed.Host == "" || parsed.User != nil {
		return ExternalView{}, ErrExternalInvalid
	}
	items := c.load(ctx)
	var previous *External
	for index := range items {
		if items[index].ID == input.ID {
			previous = &items[index]
		}
	}
	if input.ID != "" && previous == nil {
		return ExternalView{}, ErrExternalNotFound
	}
	headers := map[string]string{}
	for name, value := range input.Headers {
		if !headerName.MatchString(name) {
			return ExternalView{}, ErrExternalInvalid
		}
		if value == "" {
			continue
		}
		sealed := value
		if c.Seal != nil {
			if sealed, err = c.Seal(value); err != nil {
				return ExternalView{}, err
			}
		}
		headers[name] = sealed
	}
	if previous != nil {
		for _, name := range keep {
			if _, set := headers[name]; !set {
				if value, ok := previous.Headers[name]; ok {
					headers[name] = value
				}
			}
		}
	}
	input.Headers = headers
	input.UpdatedAt = time.Now().UTC()
	if previous == nil {
		input.ID = uuid.NewString()
		items = append(items, input)
	} else {
		input.ToolCount, input.LastError = previous.ToolCount, previous.LastError
		*previous = input
	}
	if err := c.store(ctx, items); err != nil {
		return ExternalView{}, err
	}
	c.forget(input.ID)
	for _, view := range c.Servers(ctx) {
		if view.ID == input.ID {
			return view, nil
		}
	}
	return ExternalView{}, ErrExternalNotFound
}

func (c *Client) Delete(ctx context.Context, id string) error {
	items := c.load(ctx)
	kept := items[:0]
	for _, item := range items {
		if item.ID != id {
			kept = append(kept, item)
		}
	}
	if len(kept) == len(items) {
		return ErrExternalNotFound
	}
	c.forget(id)
	return c.store(ctx, kept)
}

func (c *Client) forget(id string) {
	c.mu.Lock()
	delete(c.listings, id)
	delete(c.sessions, id)
	c.mu.Unlock()
}

// Test lists the tools now, bypassing the cache.
func (c *Client) Test(ctx context.Context, id string) (ExternalView, error) {
	for _, item := range c.load(ctx) {
		if item.ID == id {
			c.forget(id)
			_, err := c.tools(ctx, item)
			for _, view := range c.Servers(ctx) {
				if view.ID == id {
					return view, err
				}
			}
		}
	}
	return ExternalView{}, ErrExternalNotFound
}

// firstListingWait is how long a chat waits for a server not listed yet. A
// slow or dead server joins later; it must not hold up the first word.
const firstListingWait = time.Second

// toolsNow answers from what is known and refreshes behind the scenes.
func (c *Client) toolsNow(ctx context.Context, server External) (listing, error) {
	c.mu.Lock()
	cached, ok := c.listings[server.ID]
	if ok && time.Since(cached.at) < listingFresh {
		c.mu.Unlock()
		return cached, cached.err
	}
	if c.refreshing == nil {
		c.refreshing = map[string]chan struct{}{}
	}
	finished, running := c.refreshing[server.ID]
	if !running {
		finished = make(chan struct{})
		c.refreshing[server.ID] = finished
		go func() {
			_, _ = c.tools(context.WithoutCancel(ctx), server)
			c.mu.Lock()
			delete(c.refreshing, server.ID)
			c.mu.Unlock()
			close(finished)
		}()
	}
	c.mu.Unlock()
	if ok {
		return cached, cached.err
	}
	select {
	case <-finished:
		c.mu.Lock()
		defer c.mu.Unlock()
		current := c.listings[server.ID]
		return current, current.err
	case <-time.After(firstListingWait):
	case <-ctx.Done():
	}
	return listing{}, ErrExternalNotListed
}

func (c *Client) tools(ctx context.Context, server External) (listing, error) {
	c.mu.Lock()
	cached, ok := c.listings[server.ID]
	c.mu.Unlock()
	if ok && time.Since(cached.at) < listingFresh {
		return cached, cached.err
	}
	result := listing{at: time.Now()}
	listCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	name, err := c.initialize(listCtx, server)
	if err == nil {
		result.serverName = name
		var payload struct {
			Tools      []remoteTool `json:"tools"`
			NextCursor string       `json:"nextCursor"`
		}
		cursor := ""
		for page := 0; page < 5; page++ {
			params := map[string]any{}
			if cursor != "" {
				params["cursor"] = cursor
			}
			raw, callErr := c.rpc(listCtx, server, "tools/list", params)
			if callErr != nil {
				err = callErr
				break
			}
			payload.NextCursor = ""
			payload.Tools = nil
			if err = json.Unmarshal(raw, &payload); err != nil {
				break
			}
			result.tools = append(result.tools, payload.Tools...)
			if payload.NextCursor == "" {
				break
			}
			cursor = payload.NextCursor
		}
	}
	result.err = err
	c.mu.Lock()
	if c.listings == nil {
		c.listings = map[string]listing{}
	}
	c.listings[server.ID] = result
	c.mu.Unlock()
	c.recordStatus(context.WithoutCancel(ctx), server.ID, len(result.tools), err)
	return result, err
}

func (c *Client) recordStatus(ctx context.Context, id string, count int, err error) {
	_ = c.AI.UpdateSetting(ctx, externalKey, func(raw json.RawMessage) (any, error) {
		var items []External
		if e := json.Unmarshal(raw, &items); e != nil {
			return nil, e
		}
		for index := range items {
			if items[index].ID == id {
				items[index].ToolCount = count
				items[index].LastError = ""
				if err != nil {
					items[index].LastError = truncate(err.Error(), 300)
				}
			}
		}
		return items, nil
	})
}

func (c *Client) initialize(ctx context.Context, server External) (string, error) {
	c.mu.Lock()
	if c.sessions == nil {
		c.sessions = map[string]string{}
	}
	delete(c.sessions, server.ID)
	c.mu.Unlock()
	raw, err := c.rpc(ctx, server, "initialize", map[string]any{
		"protocolVersion": protocolVersion,
		"capabilities":    map[string]any{},
		"clientInfo":      map[string]any{"name": "server-panel", "version": "1"},
	})
	if err != nil {
		return "", err
	}
	var result struct {
		ServerInfo struct {
			Name string `json:"name"`
		} `json:"serverInfo"`
	}
	_ = json.Unmarshal(raw, &result)
	_ = c.notify(ctx, server, "notifications/initialized")
	return result.ServerInfo.Name, nil
}

func (c *Client) headers(server External, request *http.Request) error {
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "application/json, text/event-stream")
	request.Header.Set("MCP-Protocol-Version", protocolVersion)
	for name, sealed := range server.Headers {
		value := sealed
		if c.Open != nil && !server.plain {
			opened, err := c.Open(sealed)
			if err != nil {
				return errors.New("stored MCP header could not be decrypted")
			}
			value = opened
		}
		request.Header.Set(name, value)
	}
	c.mu.Lock()
	session := c.sessions[server.ID]
	c.mu.Unlock()
	if session != "" {
		request.Header.Set("Mcp-Session-Id", session)
	}
	return nil
}

func (c *Client) notify(ctx context.Context, server External, method string) error {
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "method": method})
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL, bytes.NewReader(body))
	if err != nil {
		return err
	}
	if err := c.headers(server, request); err != nil {
		return err
	}
	response, err := c.httpClientFor(server).Do(request)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 64<<10))
	response.Body.Close()
	return nil
}

// rpc sends one request and reads its response from a JSON body or from
// the SSE stream a Streamable HTTP server may answer with.
func (c *Client) rpc(ctx context.Context, server External, method string, params any) (json.RawMessage, error) {
	id := c.nextID.Add(1)
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": id, "method": method, "params": params})
	if err != nil {
		return nil, err
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, server.URL, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	if err := c.headers(server, request); err != nil {
		return nil, err
	}
	response, err := c.httpClientFor(server).Do(request)
	if err != nil {
		return nil, fmt.Errorf("MCP server unreachable: %w", err)
	}
	defer response.Body.Close()
	if session := response.Header.Get("Mcp-Session-Id"); session != "" {
		c.mu.Lock()
		if c.sessions == nil {
			c.sessions = map[string]string{}
		}
		c.sessions[server.ID] = session
		c.mu.Unlock()
	}
	if response.StatusCode == http.StatusNotFound && method != "initialize" && ctx.Value(retriedKey{}) == nil {
		// The server dropped the session: start a new one and retry once.
		if _, err := c.initialize(ctx, server); err == nil {
			return c.rpc(context.WithValue(ctx, retriedKey{}, true), server, method, params)
		}
	}
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		detail, _ := io.ReadAll(io.LimitReader(response.Body, 2048))
		return nil, fmt.Errorf("MCP server answered HTTP %d: %s", response.StatusCode, truncate(strings.TrimSpace(string(detail)), 200))
	}
	var message struct {
		ID     json.RawMessage `json:"id"`
		Result json.RawMessage `json:"result"`
		Error  *rpcError       `json:"error"`
	}
	if strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
		found := false
		scanner := bufio.NewScanner(io.LimitReader(response.Body, 16<<20))
		scanner.Buffer(make([]byte, 4096), 8<<20)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if !strings.HasPrefix(line, "data:") {
				continue
			}
			if json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &message) == nil && string(message.ID) == fmt.Sprint(id) {
				found = true
				break
			}
		}
		if !found {
			return nil, errors.New("MCP server stream ended without a response")
		}
	} else {
		data, err := io.ReadAll(io.LimitReader(response.Body, 16<<20))
		if err != nil {
			return nil, err
		}
		if err := json.Unmarshal(data, &message); err != nil {
			return nil, errors.New("MCP server returned invalid JSON")
		}
	}
	if string(message.ID) != fmt.Sprint(id) {
		return nil, errors.New("MCP response id does not match request")
	}
	if message.Error != nil {
		return nil, fmt.Errorf("MCP error %d: %s", message.Error.Code, message.Error.Message)
	}
	return message.Result, nil
}

// Tools returns the external tools as AI tools. Tools a server marks
// read-only run directly; the rest are offered to administrators only when
// the server allows changes, and every call then needs a confirmation.
func (c *Client) Tools(ctx context.Context, role string) []ai.LocalTool {
	if c == nil {
		return nil
	}
	admin := strings.EqualFold(role, "admin")
	out := []ai.LocalTool{}
	for _, server := range c.load(ctx) {
		if !server.Enabled {
			continue
		}
		current, err := c.toolsNow(ctx, server)
		if err != nil {
			continue
		}
		slug := slugFor(server)
		for _, tool := range current.tools {
			readOnly := tool.Annotations.ReadOnlyHint != nil && *tool.Annotations.ReadOnlyHint
			if !readOnly && (!server.AllowChanges || !admin) {
				continue
			}
			risk := "L1"
			if !readOnly {
				risk = "L2"
				if tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
					risk = "L3"
				}
			}
			schema := tool.InputSchema
			if schema == nil {
				schema = map[string]any{"type": "object", "properties": map[string]any{}}
			}
			server, toolName := server, tool.Name
			out = append(out, ai.LocalTool{
				Name:        ai.ExternalToolPrefix + slug + "__" + toolSlug(tool.Name),
				Description: "[外部 MCP：" + server.Name + "] " + truncate(tool.Description, 600),
				Parameters:  schema,
				ReadOnly:    readOnly,
				Risk:        risk,
				Summary: func(arguments map[string]any) string {
					encoded, _ := json.Marshal(arguments)
					return "调用外部 MCP 工具：" + server.Name + " / " + toolName + "\n参数：" + truncate(string(encoded), 500)
				},
				Run: func(ctx context.Context, call ai.LocalCall) (any, error) {
					current, err := c.currentServer(ctx, server.ID)
					if err != nil {
						return nil, err
					}
					if current.UpdatedAt != server.UpdatedAt || current.URL != server.URL || (!readOnly && (!current.AllowChanges || !strings.EqualFold(call.Role, "admin"))) {
						return nil, errors.New("MCP configuration changed; refresh tools and confirm again")
					}
					return c.Call(ctx, current, toolName, call.Arguments)
				},
			})
		}
	}
	return out
}

// Call runs one external tool and returns its content.
func (c *Client) Call(ctx context.Context, server External, name string, arguments map[string]any) (any, error) {
	if arguments == nil {
		arguments = map[string]any{}
	}
	callCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	c.mu.Lock()
	hasSession := c.sessions[server.ID] != ""
	c.mu.Unlock()
	if !hasSession {
		if _, err := c.initialize(callCtx, server); err != nil {
			return nil, err
		}
	}
	raw, err := c.rpc(callCtx, server, "tools/call", map[string]any{"name": name, "arguments": arguments})
	if err != nil {
		return nil, err
	}
	return externalResult(server.Name, name, raw)
}

// externalResult reads a tools/call result into what the assistant sees.
func externalResult(serverName, name string, raw json.RawMessage) (any, error) {
	var result struct {
		Content []struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			MimeType string `json:"mimeType"`
		} `json:"content"`
		StructuredContent any  `json:"structuredContent"`
		IsError           bool `json:"isError"`
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return nil, errors.New("MCP tool returned an invalid result")
	}
	var text []string
	for _, part := range result.Content {
		switch part.Type {
		case "text":
			text = append(text, part.Text)
		default:
			text = append(text, "["+part.Type+" "+part.MimeType+" 内容未展示]")
		}
	}
	if result.IsError {
		return nil, errors.New(truncate(strings.Join(text, "\n"), 1000))
	}
	output := map[string]any{"server": serverName, "tool": name, "text": strings.Join(text, "\n")}
	if result.StructuredContent != nil {
		output["structured"] = result.StructuredContent
	}
	return output, nil
}

type retriedKey struct{}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9_]`)

func sanitize(value string) string {
	value = unsafeName.ReplaceAllString(value, "_")
	if len(value) > 40 {
		value = value[:40]
	}
	return value
}

func slugFor(server External) string {
	digest := sha256.Sum256([]byte(server.ID))
	return strings.ToLower(sanitize(server.Name)) + hex.EncodeToString(digest[:2])
}

func truncate(value string, limit int) string {
	runes := []rune(value)
	if len(runes) <= limit {
		return value
	}
	return string(runes[:limit]) + "…"
}

func toolSlug(name string) string {
	digest := sha256.Sum256([]byte(name))
	return truncate(sanitize(name), 24) + "_" + hex.EncodeToString(digest[:8])
}
func (c *Client) currentServer(ctx context.Context, id string) (External, error) {
	for _, server := range c.load(ctx) {
		if server.ID == id && server.Enabled {
			return server, nil
		}
	}
	return External{}, ErrExternalNotFound
}
