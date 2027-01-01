package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
)

func parseTime(value string) time.Time {
	parsed, err := time.Parse(time.RFC3339Nano, value)
	if err != nil {
		return time.Time{}
	}
	return parsed
}

// Provider kinds supported by v4.1. All are OpenAI-compatible chat completions
// APIs; DashScope (阿里百炼) is exposed as a named preset with its own base URL.
const (
	KindOpenAI    = "openai"
	KindDashScope = "dashscope"
	KindCustom    = "custom"
	// KindAnthropic speaks Anthropic's native Messages API (see anthropic.go).
	KindAnthropic = "anthropic"
)

// StoredProvider is the server-side provider record. The API key is stored only
// as an encrypted blob and is never serialized to clients.
type StoredProvider struct {
	ID        string
	Name      string
	Kind      string
	BaseURL   string
	Model     string
	Reasoning bool
	Enabled   bool
	APIKeyEnc string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ProviderPublic is the browser-safe projection: no plaintext key, only a mask.
type ProviderPublic struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	Kind         string            `json:"kind"`
	BaseURL      string            `json:"baseUrl"`
	Model        string            `json:"model"`
	Reasoning    bool              `json:"reasoning"`
	Enabled      bool              `json:"enabled"`
	HasKey       bool              `json:"hasKey"`
	KeyHint      string            `json:"keyHint,omitempty"`
	Capabilities *CapabilityReport `json:"capabilities,omitempty"`
}

// ProviderInput is the admin-supplied provider payload. APIKey may be empty on
// update to keep the existing stored key.
type ProviderInput struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	BaseURL   string `json:"baseUrl"`
	Model     string `json:"model"`
	Reasoning bool   `json:"reasoning"`
	APIKey    string `json:"apiKey"`
	// Enabled is optional so V4/V7 clients that do not know the V8 field keep
	// the existing state on update and default new providers to enabled.
	Enabled *bool `json:"enabled"`
}

// ProviderStore persists providers with encrypted API keys.
type ProviderStore struct {
	db           *sql.DB
	box          *SecretBox
	client       *http.Client
	allowHTTP    bool
	allowPrivate bool
}

func NewProviderStore(db *sql.DB, box *SecretBox) *ProviderStore {
	return NewProviderStoreWithPolicy(db, box, false, false)
}

// NewPostgresProviderStore uses the schema applied by panel-migrate and does
// not execute SQLite CREATE/ALTER statements at runtime.
func NewPostgresProviderStore(db *sql.DB, box *SecretBox) *ProviderStore {
	return &ProviderStore{db: db, box: box, client: NewProviderHTTPClient(45 * time.Second)}
}

// NewProviderStoreWithPolicy is intended for isolated development/test
// providers. Production construction should use NewProviderStore so registry
// URLs remain HTTPS-only and cannot target private networks.
func NewProviderStoreWithPolicy(db *sql.DB, box *SecretBox, allowHTTP, allowPrivate bool) *ProviderStore {
	store := &ProviderStore{db: db, box: box, client: NewProviderHTTPClient(45 * time.Second), allowHTTP: allowHTTP, allowPrivate: allowPrivate}
	if db != nil {
		_ = store.ensureSchema(context.Background())
	}
	return store
}

func (s *ProviderStore) ensureSchema(ctx context.Context) error {
	if s == nil || s.db == nil {
		return ErrUnavailable
	}
	_, err := s.db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS ai_providers (
		id TEXT PRIMARY KEY,
		name TEXT NOT NULL,
		kind TEXT NOT NULL DEFAULT 'openai',
		base_url TEXT NOT NULL,
		model TEXT NOT NULL,
		reasoning INTEGER NOT NULL DEFAULT 0,
		enabled INTEGER NOT NULL DEFAULT 1,
		api_key_enc TEXT NOT NULL DEFAULT '',
		created_at TEXT NOT NULL,
		updated_at TEXT NOT NULL
	)`)
	if err != nil {
		return err
	}
	if _, err := s.db.ExecContext(ctx, `ALTER TABLE ai_providers ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1`); err != nil && !strings.Contains(strings.ToLower(err.Error()), "duplicate column") {
		return err
	}
	return ensureCapabilitySchema(ctx, s.db)
}

func (s *ProviderStore) available() bool { return s != nil && s.db != nil }

// Save creates or updates a provider. An empty APIKey on update preserves the
// stored key. Returns the public projection.
func (s *ProviderStore) Save(ctx context.Context, id string, input ProviderInput) (ProviderPublic, error) {
	if !s.available() {
		return ProviderPublic{}, ErrUnavailable
	}
	name := strings.TrimSpace(input.Name)
	baseURL := strings.TrimSpace(input.BaseURL)
	model := strings.TrimSpace(input.Model)
	if name == "" || baseURL == "" || model == "" {
		return ProviderPublic{}, ErrInvalid
	}
	if err := validateProviderBaseURL(baseURL, s.allowHTTP); err != nil {
		return ProviderPublic{}, err
	}
	kind := strings.TrimSpace(input.Kind)
	if kind == "" {
		kind = KindOpenAI
	}
	if kind != KindOpenAI && kind != KindDashScope && kind != KindCustom && kind != KindAnthropic {
		return ProviderPublic{}, ErrInvalid
	}
	now := time.Now().UTC()
	existing, exists := s.get(ctx, id)
	enabled := true
	if exists {
		enabled = existing.Enabled
	}
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	keyEnc := ""
	if exists {
		keyEnc = existing.APIKeyEnc
	}
	if strings.TrimSpace(input.APIKey) != "" {
		sealed, err := s.box.Seal(strings.TrimSpace(input.APIKey))
		if err != nil {
			return ProviderPublic{}, err
		}
		keyEnc = sealed
	}
	if id == "" {
		id = uuid.NewString()
	}
	if exists {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return ProviderPublic{}, err
		}
		defer tx.Rollback()
		if _, err := tx.ExecContext(ctx, `UPDATE ai_providers SET name=?,kind=?,base_url=?,model=?,reasoning=?,enabled=?,api_key_enc=?,updated_at=? WHERE id=?`,
			name, kind, baseURL, model, boolInt(input.Reasoning), boolInt(enabled), keyEnc, formatTime(now), id); err != nil {
			return ProviderPublic{}, err
		}
		if existing.BaseURL != baseURL || existing.Kind != kind || existing.APIKeyEnc != keyEnc {
			if _, err = tx.ExecContext(ctx, "DELETE FROM provider_capabilities WHERE provider=?", id); err != nil {
				return ProviderPublic{}, err
			}
		}
		if err = tx.Commit(); err != nil {
			return ProviderPublic{}, err
		}
	} else {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO ai_providers (id,name,kind,base_url,model,reasoning,enabled,api_key_enc,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?)`,
			id, name, kind, baseURL, model, boolInt(input.Reasoning), boolInt(enabled), keyEnc, formatTime(now), formatTime(now)); err != nil {
			return ProviderPublic{}, err
		}
	}
	stored, ok := s.get(ctx, id)
	if !ok {
		return ProviderPublic{}, ErrUnavailable
	}
	public := stored.public(s.box)
	if capability, ok := readProviderCapability(ctx, s.db, stored.ID, stored.Model); ok {
		public.Capabilities = &capability
	}
	return public, nil
}

func (s *ProviderStore) get(ctx context.Context, id string) (StoredProvider, bool) {
	if !s.available() || id == "" {
		return StoredProvider{}, false
	}
	row := s.db.QueryRowContext(ctx, `SELECT id,name,kind,base_url,model,reasoning,enabled,api_key_enc,created_at,updated_at FROM ai_providers WHERE id=?`, id)
	return scanProvider(row)
}

func scanProvider(row *sql.Row) (StoredProvider, bool) {
	var p StoredProvider
	var reasoning, enabled int
	var created, updated string
	if err := row.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.Model, &reasoning, &enabled, &p.APIKeyEnc, &created, &updated); err != nil {
		return StoredProvider{}, false
	}
	p.Reasoning = reasoning == 1
	p.Enabled = enabled == 1
	p.CreatedAt = parseTime(created)
	p.UpdatedAt = parseTime(updated)
	return p, true
}

// List returns browser-safe projections (no plaintext keys).
func (s *ProviderStore) List(ctx context.Context) []ProviderPublic {
	if !s.available() {
		return []ProviderPublic{}
	}
	rows, err := s.db.QueryContext(ctx, `SELECT p.id,p.name,p.kind,p.base_url,p.model,p.reasoning,p.enabled,p.api_key_enc,p.created_at,p.updated_at,c.supports_chat,c.supports_tools,c.supports_stream,c.supports_json_mode,c.supports_vision,c.updated_at FROM ai_providers p LEFT JOIN provider_capabilities c ON c.provider=p.id AND c.model=p.model ORDER BY p.created_at`)
	if err != nil {
		return []ProviderPublic{}
	}
	defer rows.Close()
	out := []ProviderPublic{}
	for rows.Next() {
		var p StoredProvider
		var reasoning, enabled int
		var created, updated string
		var chat, tools, stream, jsonMode, vision sql.NullInt64
		var capabilityUpdated sql.NullString
		if err := rows.Scan(&p.ID, &p.Name, &p.Kind, &p.BaseURL, &p.Model, &reasoning, &enabled, &p.APIKeyEnc, &created, &updated, &chat, &tools, &stream, &jsonMode, &vision, &capabilityUpdated); err != nil {
			continue
		}
		p.Reasoning = reasoning == 1
		p.Enabled = enabled == 1
		public := p.public(s.box)
		if capabilityUpdated.Valid {
			record := capabilityRecord{Provider: p.ID, Model: p.Model, SupportsChat: chat.Int64 == 1, SupportsTools: tools.Int64 == 1, SupportsStream: stream.Int64 == 1, SupportsJSON: jsonMode.Int64 == 1, SupportsVision: vision.Int64 == 1}
			record.UpdatedAt, _ = time.Parse(time.RFC3339Nano, capabilityUpdated.String)
			capability := capabilityReport(record)
			public.Capabilities = &capability
		}
		out = append(out, public)
	}
	return out
}

// Decrypted returns the internal provider with its API key opened, for Stream.
func (s *ProviderStore) Decrypted(ctx context.Context, id string) (StoredProvider, error) {
	stored, ok := s.get(ctx, id)
	if !ok {
		return StoredProvider{}, ErrNotFound
	}
	if !stored.Enabled {
		return StoredProvider{}, ErrProviderUnavailable
	}
	key, err := s.box.Open(stored.APIKeyEnc)
	if err != nil {
		return StoredProvider{}, ErrProviderUnavailable
	}
	stored.APIKeyEnc = key // caller treats APIKeyEnc as the plaintext key internally
	return stored, nil
}

func (s *ProviderStore) Delete(ctx context.Context, id string) error {
	if !s.available() {
		return ErrUnavailable
	}
	_, err := s.db.ExecContext(ctx, `DELETE FROM ai_providers WHERE id=?`, id)
	return err
}

// Get returns the browser-safe projection for one provider. It is used by the
// V8 service to classify enable/disable audit actions without opening a key.
func (s *ProviderStore) Get(ctx context.Context, id string) (ProviderPublic, bool) {
	stored, ok := s.get(ctx, id)
	if !ok {
		return ProviderPublic{}, false
	}
	public := stored.public(s.box)
	if capability, found := readProviderCapability(ctx, s.db, stored.ID, stored.Model); found {
		public.Capabilities = &capability
	}
	return public, true
}

// Test performs a lightweight connection check against the provider without
// exposing the key. Failures are explicit.
func (s *ProviderStore) Test(ctx context.Context, id string) error {
	return s.TestModel(ctx, id, "")
}

// TestModel probes one model of a provider (its stored model when empty):
// a gateway serves many models with one key, and each is tested on its own.
func (s *ProviderStore) TestModel(ctx context.Context, id, model string) error {
	stored, err := s.Decrypted(ctx, id)
	if err != nil {
		return err
	}
	endpoint, err := providerEndpoint(stored.BaseURL, s.allowHTTP, s.allowPrivate)
	if err != nil {
		return err
	}
	// Some hosted reasoning models take longer than ten seconds even for the
	// one-token connection probe. Keep the probe bounded, but allow the
	// provider enough time to return a valid response before classifying it as
	// unavailable.
	client := s.client
	if client == nil {
		client = NewProviderHTTPClient(45 * time.Second)
	}
	if baseURL := anthropicBase(stored.Kind, stored.BaseURL); isAnthropicEndpoint(baseURL) {
		if endpoint, err = providerEndpoint(baseURL, s.allowHTTP, s.allowPrivate); err != nil {
			return err
		}
		wrapped := *client
		inner := client.Transport
		if inner == nil {
			inner = http.DefaultTransport
		}
		wrapped.Transport = anthropicTransport{inner: inner}
		client = &wrapped
	}
	if strings.TrimSpace(model) == "" {
		model = stored.Model
	}
	body := `{"model":` + jsonString(strings.TrimSpace(model)) + `,"stream":false,"messages":[{"role":"user","content":"ping"}],"max_tokens":1}`
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return err
	}
	request.Header.Set("Authorization", "Bearer "+stored.APIKeyEnc)
	request.Header.Set("Content-Type", "application/json")
	response, err := client.Do(request)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return ErrProviderTimeout
		}
		return ErrProviderUnavailable
	}
	defer response.Body.Close()
	if response.StatusCode < 200 || response.StatusCode >= 300 {
		body, _ := io.ReadAll(io.LimitReader(response.Body, 4096))
		return classifyProviderFailure(response.StatusCode, string(body))
	}
	return nil
}

func validateProviderBaseURL(raw string, allowHTTP bool) error {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" {
		return ErrInvalid
	}
	if parsed.Scheme != "https" && !(allowHTTP && parsed.Scheme == "http") {
		return errors.New("AI provider base URL must use HTTPS")
	}
	return nil
}

func classifyProviderFailure(status int, body string) error {
	lower := strings.ToLower(body)
	switch {
	case status == http.StatusUnauthorized:
		return ErrProviderAuth
	case status == http.StatusForbidden || status == http.StatusTooManyRequests || strings.Contains(lower, "quota") || strings.Contains(lower, "credit"):
		return ErrProviderQuota
	case status == http.StatusNotFound:
		return ErrProviderModel
	case status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout:
		return ErrProviderTimeout
	default:
		return ErrProviderUnavailable
	}
}

// classifyProviderTransportFailure keeps provider transport details out of
// browser responses while preserving the actionable timeout distinction for
// the gateway and SSE error mapping.
func classifyProviderTransportFailure(err error) error {
	if errors.Is(err, ErrProviderOutcomeUnknown) {
		return ErrProviderOutcomeUnknown
	}
	if errors.Is(err, ErrProviderRetryBudget) {
		return ErrProviderRetryBudget
	}
	if errors.Is(err, context.Canceled) {
		return context.Canceled
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return ErrProviderTimeout
	}
	var networkErr net.Error
	if errors.As(err, &networkErr) && networkErr.Timeout() {
		return ErrProviderTimeout
	}
	return ErrProviderUnavailable
}

func (p StoredProvider) public(box *SecretBox) ProviderPublic {
	key, _ := box.Open(p.APIKeyEnc)
	return ProviderPublic{ID: p.ID, Name: p.Name, Kind: p.Kind, BaseURL: p.BaseURL, Model: p.Model, Reasoning: p.Reasoning, Enabled: p.Enabled, HasKey: key != "", KeyHint: Mask(key)}
}

func jsonString(value string) string {
	encoded, err := json.Marshal(value)
	if err != nil {
		return `""`
	}
	return string(encoded)
}
