package ai

import (
	"context"
	"crypto/tls"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptrace"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
)

type Config struct {
	// ResolveUser returns the current enabled identity for background approvals.
	ResolveUser  func(context.Context, string) (string, error)
	ProviderID   string
	ProviderName string
	BaseURL      string
	Model        string
	APIKey       string
	Reasoning    bool
	AllowHTTP    bool
	AllowPrivate bool
	HTTPClient   *http.Client
	Context      func(context.Context, string, string, string, string) (string, error)
	Trace        func(context.Context, TraceEvent)
	// Metric accepts only the pre-declared, low-cardinality metric names owned
	// by the panel registry. Request IDs and host/provider values must never be
	// passed as labels.
	Metric func(name string, value float64, labels map[string]string, add bool) error
	Now    func() time.Time
}

// TraceEvent is a privacy-safe timing marker for one AI request. It contains
// no prompt, provider key, host output, or tool payload; callers may use it to
// correlate the user-visible stream with server-side latency diagnostics.
type TraceEvent struct {
	ContextProfile      string
	InitialSystemBytes  int
	InitialHistoryBytes int
	RequestID           string
	Stage               string
	ElapsedMS           int64
	RequestBytes        int
	ToolSchemaBytes     int
	// Detail is a short, redacted failure reason (never prompt or output).
	Detail string
}

// MCPTool is the provider-neutral, JSON-safe projection of a server-owned V8
// MCP tool. Mutating tools carry an explicit safety tier; no Agent or shell
// implementation details are exposed to the provider.
type MCPTool struct {
	Name         string
	Description  string
	Parameters   any
	ReadOnly     bool
	Risk         string
	Confirmation string
	Status       string
	local        *LocalTool
	// client tools run in the user's Windows client (plan CA2).
	client bool
}

// MCPConfirmation is the browser-safe result of a server-side action plan.
// Only the opaque token and display metadata are exposed; arguments remain in
// the MCP gateway until the user confirms.
type MCPConfirmation struct {
	AdminApproval bool               `json:"adminApproval,omitempty"`
	Preview       []PanelPreviewStep `json:"preview,omitempty"`
	Token         string             `json:"confirmationToken"`
	Tool          string             `json:"tool"`
	HostID        string             `json:"hostId"`
	Risk          string             `json:"risk"`
	ExpiresAt     time.Time          `json:"expiresAt"`
	// Source is "ai" for panel-owned actions (confirmed through the AI action
	// endpoint) and "mcp" for MCP plans (confirmed through MCP invoke).
	Source  string `json:"source,omitempty"`
	Summary string `json:"summary,omitempty"`
	// Undo says before the change runs whether it can be undone afterwards
	// ({available, reason}); absent for MCP plans.
	Undo map[string]any `json:"undo,omitempty"`
	// Rule is the rule "always allow things like this" would keep (DA6):
	// {rule, scope, workspaceId}.
	Rule map[string]any `json:"rule,omitempty"`
}

type MCPBridge struct {
	Tools func(context.Context) []MCPTool
	// ToolsFor may narrow the tool set using the authenticated actor and page
	// context. Tools remains as a compatibility fallback for embedded callers.
	ToolsFor func(context.Context, string, string, string, string) []MCPTool
	Invoke   func(context.Context, string, string, string, string, map[string]any) (any, error)
	Plan     func(context.Context, string, string, string, string, map[string]any) (MCPConfirmation, error)
}

type Service struct {
	reasoningProbeMu sync.Mutex
	db               *sql.DB
	cfg              Config
	store            *ProviderStore
	memory           *MemoryStore
	projectFiles     ProjectFilesLoader
	agentFiles       AgentFilesLoader
	extensionFiles   ExtensionFilesLoader
	worktreeMaker    WorktreeMaker
	gitBox           *SecretBox
	workspaceConfigs WorkspaceConfigLoader
	hookRunner       HookRunner
	agents           subAgentRegistry
	summary          *SummaryStore
	hostPolicy       hostPolicyCache
	privacy          privacyCache
	mcp              MCPBridge
	inspection       *InspectionEngine
	local            LocalToolset
	actions          actionStore
	confirmHooks     ConfirmationHooks
	extReady         bool
	usageOpt         sync.Map // provider ID -> false when stream_options is rejected
	thinkOff         sync.Map // provider|model -> *thinkSwitch learned for that model
	traces           *traceStore
	initErr          error
	// schemaBootstrap is enabled only for the isolated SQLite/test
	// constructor. Production PostgreSQL must be prepared by panel-migrate;
	// request paths must never issue DDL.
	schemaBootstrap bool
	runs            runRegistry
	toolKinds       sync.Map
	requestMu       sync.Mutex
	activeReqs      map[string]time.Time
	clientOnce      sync.Once
	clientCallStore *clientCalls
	// clients is the channel to signed-in Windows clients (DA0).
	clientsOnce sync.Once
	clients     *ClientHub
}

func (s *Service) SetMCPBridge(bridge MCPBridge) {
	if s != nil {
		s.mcp = bridge
	}
}

// SetInspectionEngine attaches the bounded server-side read-only inspection
// workflow used by the V8 diagnostic service.
func (s *Service) SetInspectionEngine(engine *InspectionEngine) {
	if s != nil {
		s.inspection = engine
	}
}

func (s *Service) InspectHost(ctx context.Context, userID, role, hostID string) InspectionResult {
	if s == nil || s.inspection == nil {
		return InspectionResult{HostID: strings.TrimSpace(hostID), Status: "ERROR", Findings: []InspectionFinding{{Severity: "error", Status: "unavailable", Evidence: "inspection engine is unavailable"}}, Tools: []string{}}
	}
	if s.HostAIAccess(ctx, hostID) == HostAIOff {
		return InspectionResult{HostID: strings.TrimSpace(hostID), Status: "ERROR", Findings: []InspectionFinding{{Severity: "error", Status: "unavailable", EvidenceClass: "UNKNOWN", Reason: ErrHostAIOff.Error()}}, Tools: []string{}}
	}
	return s.inspection.InspectHost(ctx, userID, role, hostID)
}

// SetProviderStore attaches the server-side provider registry (encrypted keys).
func (s *Service) SetProviderStore(store *ProviderStore) {
	if s != nil {
		s.store = store
	}
}

// SetMemoryStore attaches the bounded, secret-free memory repository used by
// V1.1 summaries and decisions. The provider stream never receives raw memory
// rows unless the caller explicitly includes a redacted value in context.
func (s *Service) SetMemoryStore(store *MemoryStore) {
	if s != nil {
		s.memory = store
	}
}

// SetSummaryStore attaches the bounded conversation summary repository. A
// summary is an optimization and is never required for a successful chat.
func (s *Service) SetSummaryStore(store *SummaryStore) {
	if s != nil {
		s.summary = store
	}
}

func (s *Service) SummaryStore() *SummaryStore {
	if s == nil {
		return nil
	}
	return s.summary
}

func (s *Service) MemoryStore() *MemoryStore {
	if s == nil {
		return nil
	}
	return s.memory
}

// RememberExplicit stores only an explicit, secret-free user instruction.
// Callers should treat ErrMemorySensitive as a degraded memory result, not as
// a failed chat response.
func (s *Service) RememberExplicit(ctx context.Context, userID, hostID, content string) (MemoryEntry, error) {
	if s == nil || s.memory == nil {
		return MemoryEntry{}, ErrUnavailable
	}
	entry, err := ExtractExplicitMemory(userID, hostID, content, s.cfg.Now().UTC())
	if err != nil {
		return MemoryEntry{}, err
	}
	return s.memory.Put(ctx, entry)
}

func (s *Service) ListMemory(ctx context.Context, userID, hostID string, limit int) ([]MemoryEntry, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if s.memory == nil {
		return []MemoryEntry{}, nil
	}
	return s.memory.Retrieve(ctx, MemoryQuery{UserID: userID, HostID: hostID, Limit: limit})
}

func (s *Service) DeleteMemory(ctx context.Context, userID, id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	if s.memory == nil {
		return ErrUnavailable
	}
	return s.memory.Delete(ctx, userID, id)
}

// ProviderStore returns the attached registry, or nil when none is configured.
func (s *Service) ProviderStore() *ProviderStore {
	if s == nil {
		return nil
	}
	return s.store
}

func NewService(db *sql.DB, cfg Config) *Service {
	return newService(db, cfg, true)
}

// NewPostgresService builds the AI service against the already-migrated
// PostgreSQL schema. It deliberately skips SQLite DDL bootstrap.
func NewPostgresService(db *sql.DB, cfg Config) *Service {
	return newService(db, cfg, false)
}

func newService(db *sql.DB, cfg Config, initializeSchema bool) *Service {
	if cfg.ProviderID == "" {
		cfg.ProviderID = "default"
	}
	if cfg.ProviderName == "" {
		cfg.ProviderName = cfg.ProviderID
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = NewProviderHTTPClient(providerStreamTimeout)
	}
	service := &Service{db: db, cfg: cfg, schemaBootstrap: initializeSchema, traces: newTraceStore()}
	// Every trace event is also kept per request for the request-trace view.
	logTrace := cfg.Trace
	service.cfg.Trace = func(ctx context.Context, event TraceEvent) {
		service.recordTrace(event)
		if logTrace != nil {
			logTrace(ctx, event)
		}
	}
	if db != nil && initializeSchema {
		service.initErr = ensureSchema(context.Background(), db)
		service.extReady = service.initErr == nil && EnsureExtensionSchema(context.Background(), db) == nil
		service.memory = NewMemoryStore(db)
		service.summary = NewSummaryStore(db)
	} else if db != nil {
		service.summary = NewPostgresSummaryStore(db)
	}
	return service
}

func (s *Service) providerClient() *http.Client {
	if s != nil && s.cfg.HTTPClient != nil {
		return s.cfg.HTTPClient
	}
	return NewProviderHTTPClient(providerStreamTimeout)
}

// providerTraceContext records transport timing without including provider
// URLs, credentials or payloads. The request ID remains the only correlation
// value exposed to logs and metrics.
func (s *Service) providerTraceContext(ctx context.Context, started time.Time) context.Context {
	state := &providerAttempt{}
	ctx = context.WithValue(ctx, providerAttemptKey{}, state)
	if s == nil || s.cfg.Trace == nil {
		return ctx
	}
	emit := func(stage string) {
		elapsed := time.Since(started).Milliseconds()
		if elapsed < 0 {
			elapsed = 0
		}
		s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: stage, ElapsedMS: elapsed})
	}
	trace := &httptrace.ClientTrace{
		WroteHeaders: func() { state.sent.Store(true) }, GetConn: func(string) { emit("provider_pool_wait") },
		GotConn: func(info httptrace.GotConnInfo) {
			if info.Reused {
				emit("provider_connection_reused")
			} else {
				emit("provider_connection_ready")
			}
		},
		DNSStart:     func(httptrace.DNSStartInfo) { emit("provider_dns") },
		DNSDone:      func(httptrace.DNSDoneInfo) { emit("provider_dns_done") },
		ConnectStart: func(_, _ string) { emit("provider_tcp_start") },
		ConnectDone: func(_, _ string, err error) {
			if err == nil {
				emit("provider_tcp_done")
			} else {
				emit("provider_tcp_failed")
			}
		},
		TLSHandshakeStart: func() { emit("provider_tls") },
		TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
			if err == nil {
				emit("provider_tls_done")
			} else {
				emit("provider_tls_failed")
			}
		},
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				state.sent.Store(true)
				emit("provider_request_sent")
			} else {
				emit("provider_write_failed")
			}
		},
		GotFirstResponseByte: func() { emit("provider_ttfb") },
	}
	ctx = context.WithValue(ctx, providerRetryTraceKey{}, func() { emit("provider_transport_retry") })
	return httptrace.WithClientTrace(ctx, trace)
}

func (s *Service) emitProviderTrace(ctx context.Context, started time.Time, stage string) {
	if s == nil || s.cfg.Trace == nil {
		return
	}
	elapsed := time.Since(started).Milliseconds()
	if elapsed < 0 {
		elapsed = 0
	}
	s.cfg.Trace(ctx, TraceEvent{RequestID: requestID(ctx), Stage: stage, ElapsedMS: elapsed})
}

// Record sizes only. Never attach provider bodies or tool arguments to traces.
func (s *Service) traceProviderPayload(ctx context.Context, started time.Time, body []byte, tools any) {
	if s == nil || s.cfg.Trace == nil {
		return
	}
	schemaBytes := 0
	if tools != nil {
		if schema, err := json.Marshal(tools); err == nil {
			schemaBytes = len(schema)
		}
	}
	sizes, _ := ctx.Value(initialContextKey{}).(initialContextSize)
	s.cfg.Trace(ctx, TraceEvent{ContextProfile: sizes.Profile, InitialSystemBytes: sizes.System, InitialHistoryBytes: sizes.History, RequestID: requestID(ctx), Stage: "provider_payload", ElapsedMS: time.Since(started).Milliseconds(), RequestBytes: len(body), ToolSchemaBytes: schemaBytes})
}

func (s *Service) ready() error {
	if s == nil || s.db == nil {
		return ErrUnavailable
	}
	if s.initErr != nil {
		return fmt.Errorf("AI storage is unavailable: %w", s.initErr)
	}
	return nil
}

func (s *Service) metric(name string, value float64, add bool) {
	if s == nil || s.cfg.Metric == nil {
		return
	}
	_ = s.cfg.Metric(name, value, nil, add)
}

// beginRequest prevents a browser retry from running the same chat request
// concurrently. The entry is process-local and short-lived; it is a
// concurrency guard, not a durable task record.
func (s *Service) beginRequest(id string) bool {
	id = strings.TrimSpace(id)
	if s == nil || id == "" {
		return true
	}
	now := time.Now()
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	if s.activeReqs == nil {
		s.activeReqs = map[string]time.Time{}
	}
	for key, started := range s.activeReqs {
		if now.Sub(started) > 10*time.Minute {
			delete(s.activeReqs, key)
		}
	}
	if _, exists := s.activeReqs[id]; exists {
		return false
	}
	s.activeReqs[id] = now
	return true
}

func (s *Service) endRequest(id string) {
	if s == nil || strings.TrimSpace(id) == "" {
		return
	}
	s.requestMu.Lock()
	delete(s.activeReqs, strings.TrimSpace(id))
	s.requestMu.Unlock()
}

// Ready exposes the storage/schema health used by the runtime readiness
// endpoint. Callers should not infer readiness from a non-nil service alone:
// schema initialization can fail while the process is still running.
func (s *Service) Ready() error {
	return s.ready()
}

// Providers returns the browser-safe provider list: registry providers first,
// then the env-configured default when present. No plaintext keys are included.
func (s *Service) Providers() []Provider {
	if s == nil {
		return []Provider{}
	}
	out := []Provider{}
	if s.store != nil {
		for _, item := range s.store.List(context.Background()) {
			capabilities := item.Capabilities
			if report, ok := s.ProviderCapability(context.Background(), item.ID, item.Model); ok {
				capabilities = &report
			}
			out = append(out, Provider{ID: item.ID, Name: item.Name, Model: item.Model, Reasoning: item.Reasoning, Enabled: item.Enabled, Capabilities: capabilities})
		}
	}
	if s.db != nil && strings.TrimSpace(s.cfg.BaseURL) != "" && strings.TrimSpace(s.cfg.Model) != "" {
		var capabilities *CapabilityReport
		if report, ok := s.ProviderCapability(context.Background(), s.cfg.ProviderID, s.cfg.Model); ok {
			capabilities = &report
		}
		out = append(out, Provider{ID: s.cfg.ProviderID, Name: s.cfg.ProviderName, Model: s.cfg.Model, Reasoning: s.cfg.Reasoning, Enabled: true, Capabilities: capabilities})
	}
	return out
}

// resolveProvider returns the effective connection parameters for a provider ID,
// preferring the registry and falling back to the env default. The returned key
// is plaintext for internal use only and must never be logged or returned.
func (s *Service) resolveProvider(ctx context.Context, providerID string) (baseURL, apiKey, model string, reasoning bool, err error) {
	// No provider named: the default from system settings, when it is a
	// stored provider that still answers; else the environment's.
	if providerID == "" && s != nil && s.store != nil {
		if wantProvider, wantModel := DefaultModel(); wantProvider != "" {
			if stored, decErr := s.store.Decrypted(ctx, wantProvider); decErr == nil {
				if wantModel == "" {
					wantModel = stored.Model
				}
				return anthropicBase(stored.Kind, stored.BaseURL), stored.APIKeyEnc, wantModel, stored.Reasoning, nil
			}
		}
	}
	if s != nil && s.store != nil && providerID != "" {
		if stored, decErr := s.store.Decrypted(ctx, providerID); decErr == nil {
			return anthropicBase(stored.Kind, stored.BaseURL), stored.APIKeyEnc, stored.Model, stored.Reasoning, nil
		}
	}
	if providerID == "" && s != nil && s.store != nil && (strings.TrimSpace(s.cfg.APIKey) == "" || strings.TrimSpace(s.cfg.BaseURL) == "") {
		// No default in settings and none from the environment: the first
		// enabled provider saved with a key, so one-shot work (drafts,
		// suggestions, fan-out) runs on what the person set up in the UI
		// instead of failing with "AI provider is unavailable".
		for _, provider := range s.store.List(ctx) {
			if !provider.Enabled || !provider.HasKey {
				continue
			}
			if stored, decErr := s.store.Decrypted(ctx, provider.ID); decErr == nil && strings.TrimSpace(stored.APIKeyEnc) != "" {
				return anthropicBase(stored.Kind, stored.BaseURL), stored.APIKeyEnc, stored.Model, stored.Reasoning, nil
			}
		}
	}
	if providerID == "" || providerID == s.cfg.ProviderID {
		return s.cfg.BaseURL, s.cfg.APIKey, s.cfg.Model, s.cfg.Reasoning, nil
	}
	return "", "", "", false, ErrProviderUnavailable
}

func (s *Service) CreateConversation(ctx context.Context, userID, title, hostID string) (Conversation, error) {
	if err := s.ready(); err != nil {
		return Conversation{}, err
	}
	userID, title, hostID = strings.TrimSpace(userID), clipTitle(strings.TrimSpace(title), 160), strings.TrimSpace(hostID)
	if userID == "" || title == "" || len(hostID) > 128 {
		return Conversation{}, ErrInvalid
	}
	now := s.cfg.Now().UTC()
	item := Conversation{ID: uuidString(), Title: title, UserID: userID, DefaultHostID: hostID, CreatedAt: now, UpdatedAt: now}
	if err := createConversation(ctx, s.db, item); err != nil {
		return Conversation{}, err
	}
	return item, nil
}

func (s *Service) ListConversations(ctx context.Context, userID string, limit, offset int) ([]Conversation, int, error) {
	if err := s.ready(); err != nil {
		return nil, 0, err
	}
	return listConversations(ctx, s.db, userID, limit, offset)
}

func (s *Service) GetConversation(ctx context.Context, userID, id string) (Conversation, error) {
	if err := s.ready(); err != nil {
		return Conversation{}, err
	}
	item, err := getConversation(ctx, s.db, userID, id)
	if err == sql.ErrNoRows {
		return Conversation{}, ErrNotFound
	}
	if err == nil {
		_ = s.db.QueryRowContext(ctx, `SELECT COALESCE(SUM(total_tokens),0) FROM ai_usage_records WHERE conversation_id=? AND user_id=?`, id, userID).Scan(&item.Tokens)
	}
	return item, err
}

func (s *Service) UpdateConversation(ctx context.Context, userID, id, title, hostID string) (Conversation, error) {
	var target *string
	if hostID != "" {
		target = &hostID
	}
	return s.PatchConversation(ctx, userID, id, title, target, hostID)
}

const conversationScopeNote = "[scope-change] "

// PatchConversation distinguishes an omitted host from explicitly selecting
// all hosts. Scope and its boundary note are persisted atomically.
func (s *Service) PatchConversation(ctx context.Context, userID, id, title string, hostID *string, hostName string) (Conversation, error) {
	if err := s.ready(); err != nil {
		return Conversation{}, err
	}
	current, err := s.GetConversation(ctx, userID, id)
	if err != nil {
		return Conversation{}, err
	}
	title = strings.TrimSpace(title)
	if title != "" && len(title) > 160 {
		return Conversation{}, ErrInvalid
	}
	target := current.DefaultHostID
	if hostID != nil {
		target = strings.TrimSpace(*hostID)
		if len(target) > 128 {
			return Conversation{}, ErrInvalid
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Conversation{}, err
	}
	defer tx.Rollback()
	now := s.cfg.Now().UTC()
	// Lock and re-read the actual scope; concurrent rename must not revert it.
	if _, err = tx.ExecContext(ctx, `UPDATE ai_conversations SET updated_at=? WHERE id=? AND user_id=?`, formatTime(now), id, userID); err != nil {
		return Conversation{}, err
	}
	var previous string
	if err = tx.QueryRowContext(ctx, `SELECT default_host_id FROM ai_conversations WHERE id=? AND user_id=?`, id, userID).Scan(&previous); err != nil {
		return Conversation{}, ErrNotFound
	}
	if hostID != nil {
		if _, err = tx.ExecContext(ctx, `UPDATE ai_conversations SET default_host_id=? WHERE id=? AND user_id=?`, target, id, userID); err != nil {
			return Conversation{}, err
		}
	}
	if title != "" {
		if _, err = tx.ExecContext(ctx, `UPDATE ai_conversations SET title=? WHERE id=? AND user_id=?`, title, id, userID); err != nil {
			return Conversation{}, err
		}
	}
	if hostID != nil && target != previous {
		if strings.TrimSpace(hostName) == "" {
			hostName = target
		}
		if target == "" {
			hostName = "全部主机"
		}
		note := conversationScopeNote + "已切换到 " + hostName + "。先前消息属于之前的主机范围，后续操作以当前主机为准。"
		// The note must sort after everything already said: messages are
		// ordered by time, then by a random ID that cannot break a tie.
		noteAt := now
		var latest sql.NullString
		if tx.QueryRowContext(ctx, `SELECT MAX(created_at) FROM ai_messages WHERE conversation_id=?`, id).Scan(&latest) == nil && latest.Valid {
			if last, parseErr := time.Parse(time.RFC3339Nano, latest.String); parseErr == nil && !noteAt.After(last) {
				noteAt = last.Add(time.Microsecond)
			}
		}
		if _, err = tx.ExecContext(ctx, `INSERT INTO ai_messages (id,conversation_id,role,content,model,provider_id,host_id,context_type,created_at) VALUES (?,?,?,?,?,?,?,?,?)`, uuidString(), id, "user", note, "", "", target, "ai.scope-change", formatTime(noteAt)); err != nil {
			return Conversation{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return Conversation{}, err
	}
	return s.GetConversation(ctx, userID, id)
}

func (s *Service) DeleteConversation(ctx context.Context, userID, id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	if err := deleteConversation(ctx, s.db, userID, id); err != nil {
		return err
	}
	s.deleteCompressionStats(ctx, userID, id)
	return nil
}

func (s *Service) AddMessage(ctx context.Context, userID, conversationID string, item Message) (Message, error) {
	// Tool records are written only by the stream itself, never by clients.
	if role := strings.TrimSpace(item.Role); role != "user" && role != "assistant" {
		return Message{}, ErrInvalid
	}
	message, _, err := s.addMessageOnce(ctx, userID, conversationID, item)
	return message, err
}

// maxStoredMessageBytes bounds one stored message. It is generous on
// purpose: a long report or a pasted log in Chinese is three bytes per
// character, and the model context is trimmed separately.
const maxStoredMessageBytes = 128 << 10

func (s *Service) addMessageOnce(ctx context.Context, userID, conversationID string, item Message) (Message, bool, error) {
	if err := s.ready(); err != nil {
		return Message{}, false, err
	}
	item.Role, item.Content = strings.TrimSpace(item.Role), strings.TrimSpace(item.Content)
	if (item.Role != "user" && item.Role != "assistant" && item.Role != "tool") || item.Content == "" || len(item.Content) > maxStoredMessageBytes {
		return Message{}, false, ErrInvalid
	}
	return addMessageIdempotent(ctx, s.db, userID, conversationID, item)
}

func (s *Service) Messages(ctx context.Context, userID, conversationID string, limit, offset int) ([]Message, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	messages, err := listMessages(ctx, s.db, userID, conversationID, limit, offset)
	if err != nil || len(messages) == 0 {
		return messages, err
	}
	// Each assistant answer carries the tokens its turn used.
	rows, queryErr := s.db.QueryContext(ctx, `SELECT message_id, COALESCE(SUM(total_tokens),0) FROM ai_usage_records WHERE conversation_id=? AND user_id=? AND message_id IS NOT NULL GROUP BY message_id`, conversationID, userID)
	if queryErr != nil {
		return messages, nil
	}
	defer rows.Close()
	byMessage := map[string]int64{}
	for rows.Next() {
		var id string
		var tokens int64
		if rows.Scan(&id, &tokens) == nil {
			byMessage[id] = tokens
		}
	}
	for index := range messages {
		messages[index].Tokens = byMessage[messages[index].ID]
	}
	return messages, nil
}
func (s *Service) UsageSummary(ctx context.Context, userID string, from time.Time) (UsageSummary, error) {
	if err := s.ready(); err != nil {
		return UsageSummary{}, err
	}
	return usageSummary(ctx, s.db, userID, from)
}

func (s *Service) RecordUsage(ctx context.Context, item usageRecord) error {
	if err := s.ready(); err != nil {
		return err
	}
	if item.CreatedAt.IsZero() {
		item.CreatedAt = s.cfg.Now().UTC()
	}
	return recordUsage(ctx, s.db, item)
}

func (s *Service) APIKey() string {
	if s == nil {
		return ""
	}
	return s.cfg.APIKey
}
func (s *Service) BaseURL() string {
	if s == nil {
		return ""
	}
	return s.cfg.BaseURL
}
func (s *Service) DefaultModel() string {
	if s == nil {
		return ""
	}
	return s.cfg.Model
}
func (s *Service) ProviderID() string {
	if s == nil {
		return ""
	}
	return s.cfg.ProviderID
}

func uuidString() string { return uuid.NewString() }

// clipTitle shortens a title to at most limit bytes without splitting a
// character. Titles are usually the start of the first question, and a
// long Chinese question must still open a conversation.
func clipTitle(title string, limit int) string {
	if len(title) <= limit {
		return title
	}
	cut := 0
	for index := range title {
		if index > limit {
			break
		}
		cut = index
	}
	if next := cut + utf8.RuneLen([]rune(title[cut:])[0]); next <= limit {
		cut = next
	}
	return strings.TrimSpace(title[:cut])
}

// requestActive reports whether a chat request with this id is running.
func (s *Service) requestActive(id string) bool {
	id = strings.TrimSpace(id)
	if s == nil || id == "" {
		return false
	}
	s.requestMu.Lock()
	defer s.requestMu.Unlock()
	started, ok := s.activeReqs[id]
	return ok && time.Since(started) <= 10*time.Minute
}
