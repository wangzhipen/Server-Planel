package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// CapabilityReport is the server-owned result of probing one provider/model.
// It intentionally contains only booleans and identifiers; provider responses
// and credentials never leave the probe boundary.
type CapabilityReport struct {
	Provider  string    `json:"provider"`
	Model     string    `json:"model"`
	Chat      bool      `json:"chat"`
	Stream    bool      `json:"stream"`
	Tools     bool      `json:"tools"`
	JSONMode  bool      `json:"jsonMode"`
	Vision    bool      `json:"vision"`
	Fallback  bool      `json:"fallback"`
	Known     bool      `json:"known"`
	UpdatedAt time.Time `json:"updatedAt,omitempty"`
}

type capabilityRecord struct {
	Provider       string
	Model          string
	SupportsChat   bool
	SupportsTools  bool
	SupportsStream bool
	SupportsJSON   bool
	SupportsVision bool
	UpdatedAt      time.Time
}

func ensureCapabilitySchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return ErrUnavailable
	}
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS provider_capabilities (
		provider TEXT NOT NULL,
		model TEXT NOT NULL,
		supports_chat INTEGER NOT NULL DEFAULT 0,
		supports_tools INTEGER NOT NULL DEFAULT 0,
		supports_stream INTEGER NOT NULL DEFAULT 0,
		supports_json_mode INTEGER NOT NULL DEFAULT 0,
		supports_vision INTEGER NOT NULL DEFAULT 0,
		updated_at TEXT NOT NULL,
		PRIMARY KEY (provider, model)
	);
	CREATE INDEX IF NOT EXISTS provider_capabilities_updated ON provider_capabilities(updated_at DESC);`)
	if err != nil {
		return err
	}
	return ensureProviderCapabilityOverrideSchema(ctx, db)
}

func readProviderCapability(ctx context.Context, db *sql.DB, provider, model string) (CapabilityReport, bool) {
	if db == nil || strings.TrimSpace(provider) == "" || strings.TrimSpace(model) == "" {
		return CapabilityReport{}, false
	}
	var record capabilityRecord
	var chat, tools, stream, jsonMode, vision int
	var updated string
	err := db.QueryRowContext(ctx, `SELECT provider,model,supports_chat,supports_tools,supports_stream,supports_json_mode,supports_vision,updated_at FROM provider_capabilities WHERE provider=? AND model=?`, provider, model).Scan(&record.Provider, &record.Model, &chat, &tools, &stream, &jsonMode, &vision, &updated)
	if err != nil {
		return CapabilityReport{}, false
	}
	record.SupportsChat, record.SupportsTools, record.SupportsStream = chat == 1, tools == 1, stream == 1
	record.SupportsJSON, record.SupportsVision = jsonMode == 1, vision == 1
	record.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
	return capabilityReport(record), true
}

func saveProviderCapability(ctx context.Context, db *sql.DB, report CapabilityReport, bootstrapSchema bool) error {
	if db == nil {
		return ErrUnavailable
	}
	provider, model := strings.TrimSpace(report.Provider), strings.TrimSpace(report.Model)
	if provider == "" || model == "" || len(provider) > 160 || len(model) > 160 {
		return ErrInvalid
	}
	if bootstrapSchema {
		if err := ensureCapabilitySchema(ctx, db); err != nil {
			return err
		}
	}
	stamp := report.UpdatedAt.UTC()
	if stamp.IsZero() {
		stamp = time.Now().UTC()
	}
	_, err := db.ExecContext(ctx, `INSERT INTO provider_capabilities (provider,model,supports_chat,supports_tools,supports_stream,supports_json_mode,supports_vision,updated_at) VALUES (?,?,?,?,?,?,?,?) ON CONFLICT(provider,model) DO UPDATE SET supports_chat=excluded.supports_chat,supports_tools=excluded.supports_tools,supports_stream=excluded.supports_stream,supports_json_mode=excluded.supports_json_mode,supports_vision=excluded.supports_vision,updated_at=excluded.updated_at`, provider, model, boolInt(report.Chat), boolInt(report.Tools), boolInt(report.Stream), boolInt(report.JSONMode), boolInt(report.Vision), stamp.Format(time.RFC3339Nano))
	return err
}

func capabilityReport(record capabilityRecord) CapabilityReport {
	return CapabilityReport{Provider: record.Provider, Model: record.Model, Chat: record.SupportsChat, Stream: record.SupportsStream, Tools: record.SupportsTools, JSONMode: record.SupportsJSON, Vision: record.SupportsVision, Fallback: !record.SupportsTools, Known: true, UpdatedAt: record.UpdatedAt}
}

// ProviderCapability returns the last verified report for a provider/model.
// The boolean is false until a capability probe has completed.
func (s *Service) ProviderCapability(ctx context.Context, provider, model string) (CapabilityReport, bool) {
	if s == nil || s.db == nil {
		return CapabilityReport{}, false
	}
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	report, known := readProviderCapability(ctx, s.db, provider, model)
	return s.applyProviderCapabilityOverride(ctx, report, known, provider, model)
}

// SaveProviderCapability stores a server-generated report. It is intentionally
// exposed only as a service seam so tests and trusted composition code can seed
// a known capability; HTTP callers can only create reports through probing.
func (s *Service) SaveProviderCapability(ctx context.Context, report CapabilityReport) error {
	if s == nil || s.db == nil {
		return ErrUnavailable
	}
	return saveProviderCapability(ctx, s.db, report, s.schemaBootstrap)
}

// ProviderCapabilityContractHash is the stable hash of all verified provider
// capabilities. Secrets and probe response bodies are never part of it.
func (s *Service) ProviderCapabilityContractHash(ctx context.Context) string {
	if s == nil || s.db == nil {
		return capabilityContractHash(nil)
	}
	rows, err := s.db.QueryContext(ctx, `SELECT provider,model,supports_chat,supports_tools,supports_stream,supports_json_mode,supports_vision,updated_at FROM provider_capabilities ORDER BY provider,model`)
	if err != nil {
		return capabilityContractHash(nil)
	}
	items := make([]capabilityRecord, 0)
	for rows.Next() {
		var item capabilityRecord
		var chat, tools, stream, jsonMode, vision int
		var updated string
		if err := rows.Scan(&item.Provider, &item.Model, &chat, &tools, &stream, &jsonMode, &vision, &updated); err != nil {
			continue
		}
		item.SupportsChat, item.SupportsTools, item.SupportsStream = chat == 1, tools == 1, stream == 1
		item.SupportsJSON, item.SupportsVision = jsonMode == 1, vision == 1
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updated)
		items = append(items, item)
	}
	_ = rows.Close()
	for index := range items {
		if override, active := s.ProviderCapabilityOverride(ctx, items[index].Provider, items[index].Model); active {
			items[index].SupportsTools = override.SupportsToolsOverride
		}
	}
	return capabilityContractHash(items)
}

func capabilityContractHash(items []capabilityRecord) string {
	sort.Slice(items, func(i, j int) bool {
		if items[i].Provider == items[j].Provider {
			return items[i].Model < items[j].Model
		}
		return items[i].Provider < items[j].Provider
	})
	canonical := make([]map[string]any, 0, len(items))
	for _, item := range items {
		canonical = append(canonical, map[string]any{
			"provider": item.Provider,
			"model":    item.Model,
			"chat":     item.SupportsChat,
			"tools":    item.SupportsTools,
			"stream":   item.SupportsStream,
			"jsonMode": item.SupportsJSON,
			"vision":   item.SupportsVision,
		})
	}
	data, _ := json.Marshal(canonical)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

// EmptyProviderCapabilityContractHash is used by runtime composition when no
// AI provider is configured, keeping the frontend contract well-formed.
func EmptyProviderCapabilityContractHash() string { return capabilityContractHash(nil) }

type probeActorKey struct{}

func WithProbeActor(ctx context.Context, user string) context.Context {
	return context.WithValue(ctx, probeActorKey{}, user)
}

// TestProviderCapabilities probes independent protocol surfaces and persists
// only the resulting booleans. A rejected optional capability is a valid test
// result, not an endpoint error; callers receive the complete report.
func (s *Service) TestProviderCapabilities(ctx context.Context, providerID, model string) (CapabilityReport, error) {
	if s == nil || s.db == nil {
		return CapabilityReport{}, ErrUnavailable
	}
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		providerID = s.cfg.ProviderID
	}
	baseURL, apiKey, defaultModel, _, err := s.resolveProvider(ctx, providerID)
	if err != nil || strings.TrimSpace(baseURL) == "" || strings.TrimSpace(apiKey) == "" {
		return CapabilityReport{}, ErrProviderUnavailable
	}
	model = strings.TrimSpace(model)
	if model == "" {
		model = defaultModel
	}
	if model == "" || len(model) > 160 {
		return CapabilityReport{}, ErrInvalid
	}
	allowHTTP, allowPrivate := s.cfg.AllowHTTP, s.cfg.AllowPrivate
	// Keep local httptest/dev providers usable without weakening the production
	// default: only loopback HTTP is implicitly allowed, never a remote host.
	if !allowHTTP && strings.HasPrefix(strings.ToLower(strings.TrimSpace(baseURL)), "http://127.0.0.1:") {
		allowHTTP, allowPrivate = true, true
	}
	endpoint, err := providerEndpoint(baseURL, allowHTTP, allowPrivate)
	if err != nil {
		return CapabilityReport{}, err
	}
	client := s.cfg.HTTPClient
	if client == nil {
		// Capability probing exercises several independent protocol surfaces.
		// Hosted reasoning models can take tens of seconds per request, so a
		// short client timeout would report false negatives for a healthy
		// provider. Each probe remains bounded while allowing normal latency.
		client = NewProviderHTTPClient(45 * time.Second)
	}
	if isAnthropicEndpoint(baseURL) {
		wrapped := *client
		inner := client.Transport
		if inner == nil {
			inner = http.DefaultTransport
		}
		wrapped.Transport = anthropicTransport{inner: inner}
		client = &wrapped
	}
	if s.extensions() {
		if err := s.checkBudget(ctx); err != nil {
			return CapabilityReport{}, err
		}
	}
	actor, _ := ctx.Value(probeActorKey{}).(string)
	meter := &usageMeter{}
	if limit := s.Budget(ctx).MonthlyTokens; limit > 0 {
		available := limit - s.MonthTokens(ctx)
		if available <= 0 {
			return CapabilityReport{}, ErrBudgetExceeded
		}
		meter.setCap(available)
	}
	ctx = context.WithValue(ctx, usageMeterKey{}, meter)
	report := probeProviderCapabilities(ctx, client, endpoint, apiKey, providerID, model)
	if s.extensions() {
		if err := s.recordTurnUsage(ctx, usageRecord{UserID: actor, ProviderID: providerID, Model: model, Success: report.Known, Purpose: PurposeProbe}); err != nil && !s.schemaBootstrap {
			return report, err
		}
	}
	if !report.Known {
		return report, ErrProviderUnavailable
	}
	base, key, _, _, resolveErr := s.resolveProvider(ctx, providerID)
	if resolveErr != nil || base != baseURL || key != apiKey {
		return CapabilityReport{}, ErrProviderUnavailable
	}
	if err := saveProviderCapability(ctx, s.db, report, s.schemaBootstrap); err != nil {
		return CapabilityReport{}, err
	}
	return report, nil
}

type capabilityProbeResponse struct {
	Status      int
	ContentType string
	Body        []byte
}

func probeProviderCapabilities(ctx context.Context, client *http.Client, endpoint, apiKey, provider, model string) CapabilityReport {
	probe := func(payload map[string]any) capabilityProbeResponse {
		if ctx.Err() != nil || meterFrom(ctx).overCap() {
			return capabilityProbeResponse{}
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return capabilityProbeResponse{}
		}
		request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if err != nil {
			return capabilityProbeResponse{}
		}
		request.Header.Set("Authorization", "Bearer "+strings.TrimSpace(apiKey))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Accept", "application/json, text/event-stream")
		response, err := meterFrom(ctx).do(client, request, len(body))
		if err != nil {
			return capabilityProbeResponse{}
		}
		defer response.Body.Close()
		reader := io.Reader(response.Body)
		if response.StatusCode/100 == 2 {
			reader = meteredBody(ctx, reader, response.Header.Get("Content-Type"))
		}
		data, readErr := io.ReadAll(io.LimitReader(reader, maxProviderBody+1))
		if readErr != nil || len(data) > maxProviderBody {
			return capabilityProbeResponse{}
		}
		return capabilityProbeResponse{Status: response.StatusCode, ContentType: response.Header.Get("Content-Type"), Body: data}
	}
	valid := func(response capabilityProbeResponse) bool {
		if response.Status < 200 || response.Status >= 300 || len(response.Body) == 0 {
			return false
		}
		if strings.Contains(strings.ToLower(response.ContentType), "text/event-stream") {
			var content strings.Builder
			return consumeSSE(bytes.NewReader(response.Body), io.Discard, &content) == nil && strings.TrimSpace(content.String()) != ""
		}
		var decoded map[string]any
		if json.Unmarshal(response.Body, &decoded) != nil || checkProviderFinish(decoded) != nil {
			return false
		}
		content, calls := providerToolCalls(decoded)
		if strings.TrimSpace(content) != "" || len(calls) > 0 {
			return true
		}
		content, reasoning := providerDelta(decoded)
		return strings.TrimSpace(content) != "" || strings.TrimSpace(reasoning) != ""
	}
	chatPayload := map[string]any{"model": model, "stream": false, "messages": []map[string]string{{"role": "user", "content": "ping"}}}
	applySamplingPayload(chatPayload, model)
	chat := probe(chatPayload)
	streamPayload := map[string]any{"model": model, "stream": true, "messages": []map[string]string{{"role": "user", "content": "ping"}}}
	applySamplingPayload(streamPayload, model)
	stream := probe(streamPayload)
	toolsPayload := map[string]any{"model": model, "stream": false, "messages": []map[string]string{{"role": "user", "content": "Use the read-only probe tool if available."}}, "tools": []any{map[string]any{"type": "function", "function": map[string]any{"name": "server_panel_readonly_probe", "description": "Read-only capability probe", "parameters": map[string]any{"type": "object", "properties": map[string]any{}}}}}, "tool_choice": "auto"}
	toolsPayload["tool_choice"] = map[string]any{"type": "function", "function": map[string]string{"name": "server_panel_readonly_probe"}}
	applySamplingPayload(toolsPayload, model)
	tools := probe(toolsPayload)
	// Only advertise native tools when the actual streaming combination works.
	if toolResponseValid(tools, "server_panel_readonly_probe") {
		toolsPayload["stream"] = true
		tools = probe(toolsPayload)
	}
	jsonPayload := map[string]any{"model": model, "stream": false, "messages": []map[string]string{{"role": "user", "content": "Return a JSON object with the key status."}}, "response_format": map[string]string{"type": "json_object"}}
	applySamplingPayload(jsonPayload, model)
	jsonMode := probe(jsonPayload)
	visionPayload := map[string]any{"model": model, "stream": false, "messages": []map[string]any{{"role": "user", "content": []map[string]any{{"type": "text", "text": "Describe this image in one word."}, {"type": "image_url", "image_url": map[string]string{"url": "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mNk+A8AAQUBAScY42YAAAAASUVORK5CYII="}}}}}}
	applySamplingPayload(visionPayload, model)
	vision := probe(visionPayload)
	report := CapabilityReport{Provider: provider, Model: model, Chat: valid(chat), Stream: streamResponseValid(stream), Tools: toolResponseValid(tools, "server_panel_readonly_probe"), JSONMode: jsonResponseValid(jsonMode), Vision: valid(vision), Known: true, UpdatedAt: time.Now().UTC()}
	for _, res := range []capabilityProbeResponse{chat, stream, tools, jsonMode, vision} {
		if res.Status/100 != 2 && res.Status != 400 && res.Status != 422 {
			report.Known = false
		}
	}
	if !report.Chat || !report.Tools && !((tools.Status == 400 || tools.Status == 422) && rejectsField(string(tools.Body), "tools", "tool_choice", "function calling")) {
		report.Known = false
	}
	report.Fallback = report.Known && report.Chat && !report.Tools
	return report
}

func responseContent(response capabilityProbeResponse) (string, []providerToolCall, bool) {
	if response.Status < 200 || response.Status >= 300 || len(response.Body) == 0 {
		return "", nil, false
	}
	if strings.Contains(strings.ToLower(response.ContentType), "text/event-stream") {
		var content strings.Builder
		if consumeSSE(bytes.NewReader(response.Body), io.Discard, &content) != nil {
			return "", nil, false
		}
		return content.String(), nil, strings.TrimSpace(content.String()) != ""
	}
	var decoded map[string]any
	if json.Unmarshal(response.Body, &decoded) != nil || checkProviderFinish(decoded) != nil {
		return "", nil, false
	}
	content, calls := providerToolCalls(decoded)
	if strings.TrimSpace(content) == "" {
		content, reasoning := providerDelta(decoded)
		content = strings.TrimSpace(content + reasoning)
	}
	return content, calls, strings.TrimSpace(content) != "" || len(calls) > 0
}

func streamResponseValid(response capabilityProbeResponse) bool {
	return strings.Contains(strings.ToLower(response.ContentType), "text/event-stream") && responseContentValid(response)
}

func toolResponseValid(response capabilityProbeResponse, expectedTool string) bool {
	var calls []providerToolCall
	if strings.Contains(strings.ToLower(response.ContentType), "text/event-stream") {
		if response.Status < 200 || response.Status >= 300 {
			return false
		}
		// Use the same bounded native parser as chat. Plain text, incomplete calls,
		// missing finish markers and truncated streams cannot prove tool support.
		decoded, err := decodeProviderTools(bytes.NewReader(response.Body), response.ContentType)
		if err != nil {
			return false
		}
		_, calls, err = validatedProviderToolCalls(decoded)
		if err != nil {
			return false
		}
	} else {
		decoded, err := decodeProviderTools(bytes.NewReader(response.Body), response.ContentType)
		if err != nil || response.Status/100 != 2 {
			return false
		}
		_, calls, err = validatedProviderToolCalls(decoded)
		if err != nil {
			return false
		}
	}
	for _, call := range calls {
		if call.Name == expectedTool {
			return true
		}
	}
	return false
}

func jsonResponseValid(response capabilityProbeResponse) bool {
	content, _, ok := responseContent(response)
	if !ok {
		return false
	}
	var value map[string]any
	return json.Unmarshal([]byte(strings.TrimSpace(content)), &value) == nil
}

func responseContentValid(response capabilityProbeResponse) bool {
	_, _, ok := responseContent(response)
	return ok
}
