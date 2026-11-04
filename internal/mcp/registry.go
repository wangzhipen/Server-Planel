// Package mcp provides the server-owned MCP connector boundary. Connectors
// register declarative manifests and typed, read-only tools; the Gateway is
// the only execution seam exposed to AI or HTTP callers.
package mcp

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/google/uuid"
)

const (
	ConnectorHost   = "host"
	ConnectorDocker = "docker"
	ConnectorCloud  = "cloud"
	ConnectorPlugin = "plugin"
	// ConnectorV8Operations is reserved for the in-process V8 service seam.
	// Metadata-only/plugin connectors can never register mutating tools under
	// this identity because duplicate connector IDs are rejected by Registry.
	ConnectorV8Operations = "v8-ops"
)

var (
	ErrInvalidManifest    = errors.New("mcp connector manifest is invalid")
	ErrInvalidTool        = errors.New("mcp tool definition is invalid")
	ErrSensitiveSchema    = errors.New("mcp schema contains sensitive fields")
	ErrConnectorExists    = errors.New("mcp connector already exists")
	ErrConnectorMissing   = errors.New("mcp connector not found")
	ErrToolMissing        = errors.New("mcp tool not found")
	ErrDisabled           = errors.New("mcp connector is disabled")
	ErrDenied             = errors.New("mcp permission denied")
	ErrConfirmation       = errors.New("mcp mutation confirmation is required")
	ErrStrongConfirmation = errors.New("mcp strong confirmation is required")
	ErrInvalidArguments   = errors.New("mcp tool arguments are invalid")
	ErrAuditUnavailable   = errors.New("mcp audit is unavailable")
	ErrOutputTooLarge     = errors.New("mcp tool output exceeds the response limit")
	// Stable MCP error aliases used by V8 clients; legacy names above remain
	// for source compatibility with existing handlers and tests.
	ErrInvalidInput      = ErrInvalidArguments
	ErrPermissionDenied  = ErrDenied
	ErrConnectorDegraded = errors.New("mcp connector is degraded")
	ErrToolTimeout       = errors.New("mcp tool timed out")
)

// ErrorCode maps gateway failures to the stable V8 vocabulary consumed by
// the AI stream and browser clients. Callers must not expose wrapped error
// text because connector output can contain untrusted data.
func ErrorCode(err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrInvalidArguments):
		return "INVALID_INPUT"
	case errors.Is(err, ErrDenied):
		return "FORBIDDEN"
	case errors.Is(err, ErrConnectorMissing), errors.Is(err, ErrToolMissing):
		return "NOT_FOUND"
	case errors.Is(err, ErrConfirmation), errors.Is(err, ErrStrongConfirmation):
		return "CONFIRMATION_REQUIRED"
	case errors.Is(err, ErrToolTimeout):
		return "TIMEOUT"
	case errors.Is(err, ErrConnectorDegraded), errors.Is(err, ErrDisabled):
		return "CAPABILITY_UNAVAILABLE"
	case errors.Is(err, context.DeadlineExceeded):
		return "TIMEOUT"
	case errors.Is(err, ErrAuditUnavailable):
		return "UPSTREAM_ERROR"
	case errors.Is(err, ErrOutputTooLarge):
		return "OUTPUT_TOO_LARGE"
	case errors.Is(err, ErrMutationVerification):
		return "VERIFY_FAILED"
	default:
		return "EXECUTION_FAILED"
	}
}

const maxToolOutputBytes = 1 << 20

// MetricsRecorder is deliberately tiny so MCP runtime metrics can bind to the
// panel registry without importing the monitoring package (which would create
// a package cycle). Implementations must enforce their own bounded label set.
type MetricsRecorder interface {
	Add(string, float64, map[string]string) error
}

// User carries the authenticated identity into the Gateway. The HostAccess
// resolver receives only the ID and role; Username is retained for audit.
type User struct {
	ID       string
	Username string
	Role     string
}

type Manifest struct {
	ID           string           `json:"id"`
	Name         string           `json:"name"`
	Version      string           `json:"version"`
	Type         string           `json:"type"`
	Capabilities []string         `json:"capabilities,omitempty"`
	Permissions  []string         `json:"permissions,omitempty"`
	Tools        []ToolDefinition `json:"tools"`
}

type Schema struct {
	Type       string                    `json:"type,omitempty"`
	Required   []string                  `json:"required,omitempty"`
	Properties map[string]SchemaProperty `json:"properties,omitempty"`
}

type SchemaProperty struct {
	Type        string `json:"type,omitempty"`
	Description string `json:"description,omitempty"`
}

type ToolDefinition struct {
	ID                   string `json:"id,omitempty"`
	Name                 string `json:"name"`
	Version              string `json:"version,omitempty"`
	Category             string `json:"category,omitempty"`
	Description          string `json:"description"`
	Permission           string `json:"permission"`
	Connector            string `json:"connector"`
	ReadOnly             bool   `json:"readOnly"`
	HostRequired         bool   `json:"hostRequired"`
	Timeout              int    `json:"timeout,omitempty"`
	MaxOutput            int    `json:"maxOutput,omitempty"`
	Capability           string `json:"capability,omitempty"`
	RequiresConfirmation bool   `json:"requiresConfirmation"`
	// Risk is the server-owned safety tier for mutating tools. L1 is read-only,
	// L2 is an ordinary recoverable change, and L3 requires strong confirmation.
	Risk         string `json:"risk,omitempty"`
	Confirmation string `json:"confirmation,omitempty"`
	InputSchema  Schema `json:"inputSchema"`
	OutputSchema Schema `json:"outputSchema"`
}

type Request struct {
	User      User
	HostID    string
	Tool      ToolDefinition
	Arguments map[string]any
}

// ConfirmationPlan is a short lived, server issued capability for one
// mutating MCP operation. The raw arguments never leave the server; callers
// must present the opaque token to Confirm, which rechecks the actor and host
// before executing the stored operation.
type ConfirmationPlan struct {
	Token     string    `json:"confirmationToken"`
	Tool      string    `json:"tool"`
	HostID    string    `json:"hostId"`
	Risk      string    `json:"risk"`
	ExpiresAt time.Time `json:"expiresAt"`
}

type confirmationRecord struct {
	Plan      ConfirmationPlan
	User      User
	Arguments map[string]any
	Digest    string
	Consumed  bool
	Done      chan struct{}
	Result    any
	Err       error
}

type Connector interface {
	Manifest() Manifest
	Call(context.Context, Request) (any, error)
}

type ConnectorView struct {
	Manifest  Manifest  `json:"manifest"`
	Status    string    `json:"status"`
	Enabled   bool      `json:"enabled"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type registeredConnector struct {
	manifest  Manifest
	connector Connector
	status    string
	updatedAt time.Time
}

type Registry struct {
	PendingPlugin func(context.Context) (string, error)
	db            *sql.DB
	mu            sync.RWMutex
	connectors    map[string]registeredConnector
	tools         map[string]string
	now           func() time.Time
	initErr       error
}

func NewRegistry(db *sql.DB) *Registry {
	r := &Registry{db: db, connectors: map[string]registeredConnector{}, tools: map[string]string{}, now: time.Now}
	if db != nil {
		if err := EnsureSchema(context.Background(), db); err == nil {
			if loadErr := r.loadSQLite(context.Background()); loadErr != nil {
				r.initErr = loadErr
			}
		} else {
			r.initErr = err
		}
	}
	return r
}

// RecordInitializationError keeps startup failures visible to readiness and
// diagnostics without changing the existing NewServer constructor contract.
func (r *Registry) RecordInitializationError(err error) {
	if r == nil || err == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.initErr == nil {
		r.initErr = err
	}
}

func (r *Registry) InitializationError() error {
	if r == nil {
		return ErrConnectorMissing
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.initErr
}

// ToolStatus exposes a stable status vocabulary for the UI and AI planner.
// A persisted connector without a live implementation is unavailable rather
// than silently treated as healthy.
func (r *Registry) ToolStatus(name string) string {
	if r == nil {
		return "UNAVAILABLE"
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	id, ok := r.tools[normalizeID(name)]
	if !ok {
		return "UNAVAILABLE"
	}
	item, ok := r.connectors[id]
	if !ok || item.connector == nil {
		return "UNAVAILABLE"
	}
	switch concrete := item.connector.(type) {
	case *LinuxConnector:
		if concrete.Operations == nil {
			return "DEGRADED"
		}
	case *DockerConnector:
		if concrete.Snapshots == nil {
			return "DEGRADED"
		}
	case *MutatingConnector:
		if concrete.runner == nil {
			return "DEGRADED"
		}
	}
	switch strings.ToLower(item.status) {
	case "enabled":
		return "AVAILABLE"
	case "degraded":
		return "DEGRADED"
	case "disabled":
		return "PERMISSION_DENIED"
	default:
		return "UNAVAILABLE"
	}
}

func (r *Registry) loadSQLite(ctx context.Context) error {
	rows, err := r.db.QueryContext(ctx, `SELECT manifest,status,updated_at FROM mcp_connectors ORDER BY id`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var data, status, stamp string
		if err := rows.Scan(&data, &status, &stamp); err != nil {
			return err
		}
		var manifest Manifest
		if json.Unmarshal([]byte(data), &manifest) != nil || ValidateManifest(manifest) != nil {
			continue
		}
		manifest = normalizeManifest(manifest)
		updated, _ := time.Parse(time.RFC3339Nano, stamp)
		r.connectors[manifest.ID] = registeredConnector{manifest: manifest, status: status, updatedAt: updated}
		for _, tool := range manifest.Tools {
			r.tools[tool.Name] = manifest.ID
		}
	}
	return rows.Err()
}

func (r *Registry) Register(connector Connector) error {
	if r == nil || connector == nil {
		return ErrInvalidManifest
	}
	manifest := connector.Manifest()
	if err := ValidateManifest(manifest); err != nil {
		return err
	}
	manifest = normalizeManifest(manifest)
	stamp := r.now().UTC()
	status := "enabled"
	r.mu.Lock()
	defer r.mu.Unlock()
	if existing, exists := r.connectors[manifest.ID]; exists {
		if existing.connector == nil {
			existing.connector = connector
			existing.manifest = manifest
			r.connectors[manifest.ID] = existing
			for _, tool := range manifest.Tools {
				r.tools[tool.Name] = manifest.ID
			}
			return nil
		}
		return ErrConnectorExists
	}
	if r.db != nil {
		if err := persistConnector(context.Background(), r.db, manifest, "enabled", stamp); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				if scanErr := r.db.QueryRow(`SELECT status FROM mcp_connectors WHERE id=?`, manifest.ID).Scan(&status); scanErr != nil {
					return ErrConnectorExists
				}
			} else {
				return err
			}
		}
	}
	r.connectors[manifest.ID] = registeredConnector{manifest: manifest, connector: connector, status: status, updatedAt: stamp}
	for _, tool := range manifest.Tools {
		r.tools[tool.Name] = manifest.ID
	}
	return nil
}

func (r *Registry) Install(ctx context.Context, manifest Manifest) (ConnectorView, error) {
	if err := ValidateManifest(manifest); err != nil {
		return ConnectorView{}, err
	}
	manifest = normalizeManifest(manifest)
	if err := r.lockMetadata(ctx); err != nil {
		return ConnectorView{}, err
	}
	defer r.mu.Unlock()
	if _, exists := r.connectors[manifest.ID]; exists {
		return ConnectorView{}, ErrConnectorExists
	}
	stamp := r.now().UTC()
	if r.db != nil {
		if err := persistConnector(ctx, r.db, manifest, "enabled", stamp); err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return ConnectorView{}, ErrConnectorExists
			}
			return ConnectorView{}, err
		}
	}
	// Installation registers metadata only. Executable connector seams are
	// bound explicitly by the server, never loaded from untrusted input.
	r.connectors[manifest.ID] = registeredConnector{manifest: manifest, status: "enabled", updatedAt: stamp}
	for _, tool := range manifest.Tools {
		r.tools[tool.Name] = manifest.ID
	}
	return viewOf(r.connectors[manifest.ID]), nil
}

// Bind attaches an executable implementation to an already installed
// manifest. Only trusted, server-owned code may call this method; HTTP clients
// can install metadata but can never upload or execute a connector binary.
func (r *Registry) Bind(id string, connector Connector) error {
	if r == nil || connector == nil {
		return ErrInvalidManifest
	}
	manifest := connector.Manifest()
	if normalizeID(manifest.ID) != normalizeID(id) {
		return ErrInvalidManifest
	}
	if err := ValidateManifest(manifest); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.connectors[normalizeID(id)]
	if !ok {
		return ErrConnectorMissing
	}
	item.connector = connector
	item.manifest = normalizeManifest(manifest)
	item.updatedAt = r.now().UTC()
	r.connectors[normalizeID(id)] = item
	for _, tool := range item.manifest.Tools {
		r.tools[tool.Name] = item.manifest.ID
	}
	return nil
}

func (r *Registry) SetEnabled(ctx context.Context, id string, enabled bool) (ConnectorView, error) {
	id = normalizeID(id)
	if err := r.lockMetadata(ctx); err != nil {
		return ConnectorView{}, err
	}
	defer r.mu.Unlock()
	item, ok := r.connectors[id]
	if !ok {
		return ConnectorView{}, ErrConnectorMissing
	}
	item.status = "disabled"
	if enabled {
		item.status = "enabled"
	}
	item.updatedAt = r.now().UTC()
	if r.db != nil {
		if _, err := r.db.ExecContext(ctx, `UPDATE mcp_connectors SET status=?,updated_at=? WHERE id=?`, item.status, item.updatedAt.Format(time.RFC3339Nano), id); err != nil {
			return ConnectorView{}, err
		}
	}
	r.connectors[id] = item
	return viewOf(item), nil
}

func (r *Registry) Update(ctx context.Context, id, version string) (ConnectorView, error) {
	id, version = normalizeID(id), strings.TrimSpace(version)
	if version == "" || len(version) > 64 {
		return ConnectorView{}, ErrInvalidManifest
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	item, ok := r.connectors[id]
	if !ok {
		return ConnectorView{}, ErrConnectorMissing
	}
	item.manifest.Version = version
	item.updatedAt = r.now().UTC()
	if r.db != nil {
		data, _ := json.Marshal(item.manifest)
		if _, err := r.db.ExecContext(ctx, `UPDATE mcp_connectors SET version=?,manifest=?,updated_at=? WHERE id=?`, version, string(data), item.updatedAt.Format(time.RFC3339Nano), id); err != nil {
			return ConnectorView{}, err
		}
	}
	r.connectors[id] = item
	return viewOf(item), nil
}

func (r *Registry) Remove(ctx context.Context, id string) error {
	id = normalizeID(id)
	if err := r.lockMetadata(ctx); err != nil {
		return err
	}
	defer r.mu.Unlock()
	if _, ok := r.connectors[id]; !ok {
		return ErrConnectorMissing
	}
	if r.db != nil {
		if _, err := r.db.ExecContext(ctx, `DELETE FROM mcp_connectors WHERE id=?`, id); err != nil {
			return err
		}
	}
	for tool, connectorID := range r.tools {
		if connectorID == id {
			delete(r.tools, tool)
		}
	}
	delete(r.connectors, id)
	return nil
}

func (r *Registry) List(_ context.Context) []ConnectorView {
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := make([]ConnectorView, 0, len(r.connectors))
	for _, item := range r.connectors {
		items = append(items, viewOf(item))
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Manifest.ID < items[j].Manifest.ID })
	return items
}

func (r *Registry) Tool(name string) (ToolDefinition, Connector, error) {
	pending := ""
	if r.PendingPlugin != nil {
		var err error
		pending, err = r.PendingPlugin(context.Background())
		if err != nil {
			return ToolDefinition{}, nil, ErrConnectorDegraded
		}
	}
	name = strings.ToLower(strings.TrimSpace(name))
	r.mu.RLock()
	defer r.mu.RUnlock()
	connectorID, ok := r.tools[name]
	if !ok {
		return ToolDefinition{}, nil, ErrToolMissing
	}
	item := r.connectors[connectorID]
	if pending != "" && pending == connectorID {
		return ToolDefinition{}, nil, ErrConnectorDegraded
	}
	if item.status != "enabled" {
		return ToolDefinition{}, nil, ErrDisabled
	}
	for _, tool := range item.manifest.Tools {
		if tool.Name == name {
			return tool, item.connector, nil
		}
	}
	return ToolDefinition{}, nil, ErrToolMissing
}

func (r *Registry) Tools(ctx context.Context) []ToolDefinition {
	pending := ""
	if r.PendingPlugin != nil {
		var err error
		pending, err = r.PendingPlugin(ctx)
		if err != nil {
			return nil
		}
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	items := make([]ToolDefinition, 0, len(r.tools))
	for _, item := range r.connectors {
		if item.manifest.ID == pending || item.status != "enabled" {
			continue
		}
		items = append(items, item.manifest.Tools...)
	}
	sort.Slice(items, func(i, j int) bool { return items[i].Name < items[j].Name })
	return items
}

func (r *Registry) Hash() string {
	return r.ContractHash()
}

// ContractHash is stable for a given registry state. Timestamps are excluded
// so routine persistence does not cause a browser reload, while install,
// update, enable and disable operations do change the advertised contract.
func (r *Registry) ContractHash() string {
	r.mu.RLock()
	items := make([]struct {
		Manifest Manifest `json:"manifest"`
		Status   string   `json:"status"`
	}, 0, len(r.connectors))
	allEnabled := true
	for _, item := range r.connectors {
		if item.status != "enabled" {
			allEnabled = false
		}
		items = append(items, struct {
			Manifest Manifest `json:"manifest"`
			Status   string   `json:"status"`
		}{Manifest: item.manifest, Status: item.status})
	}
	r.mu.RUnlock()
	sort.Slice(items, func(i, j int) bool { return items[i].Manifest.ID < items[j].Manifest.ID })
	if allEnabled {
		manifests := make([]Manifest, 0, len(items))
		for _, item := range items {
			manifests = append(manifests, item.Manifest)
		}
		data, _ := json.Marshal(manifests)
		hash := sha256.Sum256(data)
		return hex.EncodeToString(hash[:])
	}
	data, _ := json.Marshal(items)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

// BuiltinManifests is the immutable contract advertised before runtime
// connector implementations are wired by cmd/panel.
func BuiltinManifests() []Manifest {
	return []Manifest{normalizeManifest(linuxManifest()), normalizeManifest(dockerManifest()), normalizeManifest(mutatingManifest())}
}

// ContractHash covers connector manifests, tool schemas and permissions. It
// is deliberately independent of connector output and secrets.
func ContractHash() string {
	items := BuiltinManifests()
	sort.Slice(items, func(i, j int) bool { return items[i].ID < items[j].ID })
	data, _ := json.Marshal(items)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

type HostAuthorizer interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

type Gateway struct {
	Registry      *Registry
	Hosts         HostAuthorizer
	Audit         audit.Recorder
	Metrics       MetricsRecorder
	now           func() time.Time
	confirmMu     sync.Mutex
	confirmations map[string]*confirmationRecord
	// PlanGuard re-checks a plan's host when it is confirmed. Plans are made
	// for the AI, so the per-host AI access setting applies: a host switched
	// to read-only or off after the plan was made refuses it.
	PlanGuard func(ctx context.Context, hostID string) error
}

func NewGateway(registry *Registry, resolver HostAuthorizer, recorder audit.Recorder) *Gateway {
	return &Gateway{Registry: registry, Hosts: resolver, Audit: recorder, now: time.Now, confirmations: map[string]*confirmationRecord{}}
}

// Plan creates a confirmation token without executing a mutation. It is used
// by AI so a model can propose an action while the human remains the actor
// who explicitly confirms it.
func (g *Gateway) Plan(ctx context.Context, user User, hostID, toolName string, arguments map[string]any) (ConfirmationPlan, error) {
	if g == nil || g.Registry == nil {
		return ConfirmationPlan{}, ErrToolMissing
	}
	if g.Audit == nil {
		return ConfirmationPlan{}, ErrAuditUnavailable
	}
	tool, _, err := g.Registry.Tool(toolName)
	if err != nil {
		return ConfirmationPlan{}, err
	}
	if tool.ReadOnly {
		return ConfirmationPlan{}, ErrInvalidArguments
	}
	if strings.ToLower(strings.TrimSpace(user.Role)) != "admin" {
		return ConfirmationPlan{}, ErrDenied
	}
	if requiresHost(tool.Permission) {
		if strings.TrimSpace(hostID) == "" || g.Hosts == nil {
			return ConfirmationPlan{}, ErrDenied
		}
		if _, err := g.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID); err != nil {
			return ConfirmationPlan{}, ErrDenied
		}
	}
	prepared := normalizeToolArguments(tool.Name, arguments)
	prepared["confirm"] = true
	if strings.EqualFold(strings.TrimSpace(tool.Risk), "L3") {
		prepared["strongConfirm"] = true
	}
	if err := ValidateArguments(tool.InputSchema, prepared); err != nil {
		return ConfirmationPlan{}, err
	}
	digest := argumentsDigest(tool.Name, hostID, prepared)
	now := g.now().UTC()
	plan := ConfirmationPlan{Token: uuid.NewString(), Tool: tool.Name, HostID: hostID, Risk: tool.Risk, ExpiresAt: now.Add(5 * time.Minute)}
	g.confirmMu.Lock()
	if g.confirmations == nil {
		g.confirmations = map[string]*confirmationRecord{}
	}
	// Keep the in-memory capability store bounded and discard expired plans.
	for token, item := range g.confirmations {
		if item == nil || item.Plan.ExpiresAt.Before(now) {
			delete(g.confirmations, token)
		}
	}
	g.confirmations[plan.Token] = &confirmationRecord{Plan: plan, User: user, Arguments: prepared, Digest: digest}
	g.confirmMu.Unlock()
	if err := g.record(ctx, user, "mcp.tool."+tool.Name+".planned", hostID, "planned"); err != nil {
		g.confirmMu.Lock()
		delete(g.confirmations, plan.Token)
		g.confirmMu.Unlock()
		return ConfirmationPlan{}, err
	}
	return plan, nil
}

// Confirm consumes a plan exactly once. A replay returns the original result
// (or original error) and never invokes the underlying operation twice.
func (g *Gateway) Confirm(ctx context.Context, user User, token string) (any, error) {
	if g == nil {
		return nil, ErrToolMissing
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return nil, ErrConfirmation
	}
	g.confirmMu.Lock()
	record, ok := g.confirmations[token]
	if !ok || record == nil {
		g.confirmMu.Unlock()
		return nil, ErrConfirmation
	}
	if record.Plan.ExpiresAt.Before(g.now().UTC()) {
		delete(g.confirmations, token)
		g.confirmMu.Unlock()
		return nil, ErrConfirmation
	}
	if record.User.ID != user.ID || !strings.EqualFold(record.User.Role, user.Role) {
		g.confirmMu.Unlock()
		return nil, ErrDenied
	}
	if record.Digest == "" || record.Digest != argumentsDigest(record.Plan.Tool, record.Plan.HostID, record.Arguments) {
		g.confirmMu.Unlock()
		return nil, ErrConfirmation
	}
	if !record.Consumed && g.PlanGuard != nil && record.Plan.HostID != "" {
		if err := g.PlanGuard(ctx, record.Plan.HostID); err != nil {
			g.confirmMu.Unlock()
			return nil, err
		}
	}
	if record.Consumed {
		done := record.Done
		result, err := record.Result, record.Err
		g.confirmMu.Unlock()
		if done != nil {
			select {
			case <-done:
				g.confirmMu.Lock()
				result, err = record.Result, record.Err
				g.confirmMu.Unlock()
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return result, err
	}
	record.Consumed = true
	record.Done = make(chan struct{})
	g.confirmMu.Unlock()
	// Re-resolve authorization and execute through the ordinary Gateway path.
	result, err := g.Invoke(ctx, user, record.Plan.HostID, record.Plan.Tool, record.Arguments)
	g.confirmMu.Lock()
	record.Result, record.Err = result, err
	close(record.Done)
	g.confirmMu.Unlock()
	return result, err
}

func argumentsDigest(tool, hostID string, arguments map[string]any) string {
	canonical := map[string]any{"tool": tool, "hostId": hostID, "arguments": arguments}
	data, _ := json.Marshal(canonical)
	hash := sha256.Sum256(data)
	return hex.EncodeToString(hash[:])
}

func (g *Gateway) Invoke(ctx context.Context, user User, hostID, toolName string, arguments map[string]any) (value any, err error) {
	started := time.Now()
	defer func() {
		if g == nil || g.Metrics == nil {
			return
		}
		_ = g.Metrics.Add("server_panel_mcp_calls_total", 1, nil)
		_ = g.Metrics.Add("server_panel_mcp_call_duration_seconds", time.Since(started).Seconds(), nil)
		if err != nil {
			_ = g.Metrics.Add("server_panel_mcp_failures_total", 1, nil)
			if errors.Is(err, ErrToolTimeout) {
				_ = g.Metrics.Add("server_panel_mcp_timeouts_total", 1, nil)
			}
		}
	}()
	if g == nil || g.Registry == nil {
		return nil, ErrToolMissing
	}
	if g.Audit == nil {
		return nil, ErrAuditUnavailable
	}
	tool, connector, err := g.Registry.Tool(toolName)
	action := "mcp.tool." + strings.ToLower(strings.TrimSpace(toolName))
	if err != nil {
		if auditErr := g.record(ctx, user, action, hostID, "failed"); auditErr != nil {
			return nil, auditErr
		}
		return nil, err
	}
	if token, _ := arguments["confirmationToken"].(string); strings.TrimSpace(token) != "" {
		return g.Confirm(ctx, user, token)
	}
	arguments = normalizeToolArguments(tool.Name, arguments)
	if err = ValidateArguments(tool.InputSchema, arguments); err != nil {
		if auditErr := g.record(ctx, user, action, hostID, "failed"); auditErr != nil {
			return nil, auditErr
		}
		return nil, err
	}
	if !tool.ReadOnly {
		// Mutations are server-owned and require an administrator even when a
		// caller can read the same host. The structured connector performs the
		// domain authorization again before reaching an executor.
		if strings.ToLower(strings.TrimSpace(user.Role)) != "admin" {
			if auditErr := g.record(ctx, user, action, hostID, "failed"); auditErr != nil {
				return nil, auditErr
			}
			return nil, ErrDenied
		}
		confirmed, _ := arguments["confirm"].(bool)
		if !confirmed {
			if auditErr := g.record(ctx, user, action, hostID, "failed"); auditErr != nil {
				return nil, auditErr
			}
			return nil, ErrConfirmation
		}
		if strings.EqualFold(strings.TrimSpace(tool.Risk), "L3") {
			strong, _ := arguments["strongConfirm"].(bool)
			if !strong {
				if auditErr := g.record(ctx, user, action, hostID, "failed"); auditErr != nil {
					return nil, auditErr
				}
				return nil, ErrStrongConfirmation
			}
		}
	}
	if requiresHost(tool.Permission) {
		if strings.TrimSpace(hostID) == "" || g.Hosts == nil {
			if auditErr := g.record(ctx, user, action, hostID, "failed"); auditErr != nil {
				return nil, auditErr
			}
			return nil, ErrDenied
		}
		if _, err = g.Hosts.AuthorizeHost(hosts.User{ID: user.ID, Role: user.Role}, hostID); err != nil {
			if auditErr := g.record(ctx, user, action, hostID, "failed"); auditErr != nil {
				return nil, auditErr
			}
			return nil, ErrDenied
		}
	}
	if connector == nil {
		if auditErr := g.record(ctx, user, action, hostID, "failed"); auditErr != nil {
			return nil, auditErr
		}
		return nil, ErrConnectorMissing
	}
	callCtx := ctx
	var cancel context.CancelFunc
	if tool.Timeout > 0 {
		callCtx, cancel = context.WithTimeout(ctx, time.Duration(tool.Timeout)*time.Second)
		defer cancel()
	}
	value, err = connector.Call(callCtx, Request{User: user, HostID: hostID, Tool: tool, Arguments: arguments})
	if err != nil {
		if errors.Is(callCtx.Err(), context.DeadlineExceeded) {
			err = ErrToolTimeout
		}
		if auditErr := g.record(ctx, user, action, hostID, "failed"); auditErr != nil {
			return nil, auditErr
		}
		return nil, err
	}
	if !tool.ReadOnly && !mutationVerified(value) {
		if auditErr := g.record(ctx, user, action, hostID, "failed"); auditErr != nil {
			return nil, auditErr
		}
		return nil, ErrMutationVerification
	}
	if !outputWithinLimits(value) {
		if auditErr := g.record(ctx, user, action, hostID, "failed"); auditErr != nil {
			return nil, auditErr
		}
		return nil, ErrOutputTooLarge
	}
	safeValue := FilterSensitive(value)
	encoded, marshalErr := json.Marshal(safeValue)
	maxOutput := tool.MaxOutput
	if maxOutput <= 0 || maxOutput > maxToolOutputBytes {
		maxOutput = maxToolOutputBytes
	}
	if marshalErr != nil || len(encoded) > maxOutput {
		if auditErr := g.record(ctx, user, action, hostID, "failed"); auditErr != nil {
			return nil, auditErr
		}
		return nil, ErrOutputTooLarge
	}
	if err := g.record(ctx, user, action, hostID, "success"); err != nil {
		return nil, err
	}
	return safeValue, nil
}

func mutationVerified(value any) bool {
	object, ok := value.(map[string]any)
	if !ok {
		return false
	}
	verified, ok := object["verified"].(bool)
	if ok && verified {
		return true
	}
	// Asynchronous task backed mutations are accepted only when the service
	// returns a durable task identifier and explicitly marks the result
	// pending. They are never presented as final success to the AI/UI.
	pending, pendingOK := object["pending"].(bool)
	_, taskOK := object["taskId"].(string)
	return pendingOK && pending && taskOK
}

func normalizeToolArguments(toolName string, arguments map[string]any) map[string]any {
	copyArgs := make(map[string]any, len(arguments)+2)
	for key, value := range arguments {
		copyArgs[key] = value
	}
	// The deprecated softwareId alias is part of the task-oriented
	// install/upgrade/uninstall schemas only.  Adding it to service tools
	// (start/stop/restart/status) makes strict schema validation reject an
	// otherwise valid request because those tools intentionally expose only
	// the canonical `software` field.
	if toolName == "software.install" || toolName == "software.upgrade" || toolName == "software.uninstall" {
		if _, ok := copyArgs["softwareId"]; !ok {
			if value, exists := copyArgs["software"]; exists {
				copyArgs["softwareId"] = value
			}
		}
		if _, ok := copyArgs["software"]; !ok {
			if value, exists := copyArgs["softwareId"]; exists {
				copyArgs["software"] = value
			}
		}
	}
	return copyArgs
}

func (g *Gateway) record(ctx context.Context, user User, action, hostID, outcome string) error {
	if g == nil || g.Audit == nil {
		return ErrAuditUnavailable
	}
	username := user.Username
	if username == "" {
		username = user.ID
	}
	message := "MCP tool invocation denied"
	if outcome == "success" {
		message = "MCP tool invocation completed"
	} else if outcome == "planned" {
		message = "MCP tool invocation planned; awaiting confirmation"
	}
	if err := g.Audit.Record(ctx, audit.Event{ID: uuid.NewString(), UserID: user.ID, Username: username, Role: user.Role, Action: action, HostID: hostID, Target: strings.TrimPrefix(action, "mcp.tool."), Outcome: outcome, Message: message, CreatedAt: g.now().UTC()}); err != nil {
		return fmt.Errorf("%w: %v", ErrAuditUnavailable, err)
	}
	return nil
}

func requiresHost(permission string) bool {
	permission = strings.ToLower(strings.TrimSpace(permission))
	return strings.Contains(permission, "host")
}

func ValidateManifest(manifest Manifest) error {
	manifest = normalizeManifest(manifest)
	if !validID(manifest.ID) || strings.TrimSpace(manifest.Name) == "" || len(manifest.Name) > 128 || strings.TrimSpace(manifest.Version) == "" || len(manifest.Version) > 64 || sensitiveMetadataText(manifest.Name) {
		return ErrInvalidManifest
	}
	if manifest.Type != ConnectorHost && manifest.Type != ConnectorDocker && manifest.Type != ConnectorCloud && manifest.Type != ConnectorPlugin {
		return ErrInvalidManifest
	}
	if len(manifest.Tools) == 0 || len(manifest.Tools) > 128 {
		return ErrInvalidManifest
	}
	seen := map[string]struct{}{}
	for _, value := range append(append([]string{}, manifest.Capabilities...), manifest.Permissions...) {
		if !validPermission(value) || sensitiveMetadataText(value) {
			return ErrInvalidManifest
		}
	}
	for _, tool := range manifest.Tools {
		if err := validateTool(manifest.ID, tool); err != nil {
			return err
		}
		if _, ok := seen[tool.Name]; ok {
			return ErrInvalidTool
		}
		seen[tool.Name] = struct{}{}
	}
	return nil
}

func validateTool(connectorID string, tool ToolDefinition) error {
	if !validID(tool.ID) || !validToolName(tool.Name) || strings.TrimSpace(tool.Description) == "" || len(tool.Description) > 512 || sensitiveMetadataText(tool.Description) || normalizeID(tool.Connector) != normalizeID(connectorID) || !validPermission(tool.Permission) {
		return ErrInvalidTool
	}
	if !tool.ReadOnly {
		if normalizeID(connectorID) != ConnectorV8Operations || !validMutatingToolName(tool.Name) {
			return ErrInvalidTool
		}
		if tool.Risk != "L2" && tool.Risk != "L3" {
			return ErrInvalidTool
		}
		if tool.InputSchema.Properties["confirm"].Type != "boolean" || !contains(tool.InputSchema.Required, "confirm") {
			return ErrInvalidTool
		}
		if tool.Risk == "L3" && (tool.InputSchema.Properties["strongConfirm"].Type != "boolean" || !contains(tool.InputSchema.Required, "strongConfirm")) {
			return ErrInvalidTool
		}
	}
	if tool.InputSchema.Type != "object" || tool.OutputSchema.Type != "object" && tool.OutputSchema.Type != "array" && tool.OutputSchema.Type != "string" {
		return ErrInvalidTool
	}
	if tool.Timeout < 0 || tool.Timeout > 300 || tool.MaxOutput < 0 || tool.MaxOutput > 8<<20 || strings.TrimSpace(tool.Category) == "" || strings.TrimSpace(tool.Capability) == "" {
		return ErrInvalidTool
	}
	if schemaHasSensitiveFields(tool.InputSchema) || schemaHasSensitiveFields(tool.OutputSchema) || schemaHasSensitiveDescriptions(tool.InputSchema) || schemaHasSensitiveDescriptions(tool.OutputSchema) {
		return ErrSensitiveSchema
	}
	return nil
}

func ValidateArguments(schema Schema, arguments map[string]any) error {
	if schema.Type != "object" {
		return ErrInvalidArguments
	}
	for _, required := range schema.Required {
		if _, ok := arguments[required]; !ok {
			return ErrInvalidArguments
		}
	}
	for key, value := range arguments {
		property, ok := schema.Properties[key]
		if !ok || sensitiveName(key) || !validSchemaValue(property.Type, value) {
			return ErrInvalidArguments
		}
	}
	return nil
}

func validSchemaValue(kind string, value any) bool {
	switch kind {
	case "", "any":
		return true
	case "string":
		_, ok := value.(string)
		return ok
	case "number", "integer":
		switch value.(type) {
		case int, int64, float64, float32:
			return true
		default:
			return false
		}
	case "boolean":
		_, ok := value.(bool)
		return ok
	case "array":
		_, ok := value.([]any)
		return ok
	case "object":
		_, ok := value.(map[string]any)
		return ok
	default:
		return false
	}
}

func schemaHasSensitiveFields(schema Schema) bool {
	for name := range schema.Properties {
		if sensitiveName(name) {
			return true
		}
	}
	return false
}

func schemaHasSensitiveDescriptions(schema Schema) bool {
	for _, property := range schema.Properties {
		if sensitiveMetadataText(property.Description) {
			return true
		}
	}
	return false
}

func sensitiveMetadataText(value string) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	for _, marker := range []string{"password", "passwd", "token", "secret", "credential", "private key", "private_key", "api_key", "api-key", "apikey", "authorization"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func validToolName(value string) bool {
	if value == "" || len(value) > 128 || strings.EqualFold(value, "execute_shell") || strings.Contains(strings.ToLower(value), "shell") {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func validPermission(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" || sensitiveName(value) || strings.Contains(value, "bypass") {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == ':' || r == '-' || r == '_') {
			return false
		}
	}
	return true
}

func contains(values []string, wanted string) bool {
	for _, value := range values {
		if value == wanted {
			return true
		}
	}
	return false
}

func validMutatingToolName(name string) bool {
	allowed := map[string]struct{}{
		"software.detect": {}, "software.install": {}, "software.upgrade": {}, "software.uninstall": {}, "software.start": {}, "software.stop": {}, "software.restart": {},
		"service.status": {}, "service.start": {}, "service.stop": {}, "service.restart": {}, "service.enable": {}, "service.disable": {},
		"app.install": {}, "app.upgrade": {}, "app.rollback": {}, "app.uninstall": {},
		"website.create": {}, "website.update": {}, "website.delete": {},
		"database.create": {}, "database.backup": {}, "database.restore": {},
		"file.write": {}, "file.mkdir": {}, "file.move": {}, "file.delete": {},
		"docker.container.create": {}, "docker.container.start": {}, "docker.container.restart": {}, "docker.container.stop": {}, "docker.container.remove": {},
	}
	_, ok := allowed[name]
	return ok
}

func sensitiveName(value string) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	// References to a secret are not the secret: the AI must be able to pass
	// a credentialId or tokenId back to the panel.
	if strings.HasSuffix(lower, "id") || strings.HasSuffix(lower, "ids") || strings.HasSuffix(lower, "_id") {
		return false
	}
	for _, part := range []string{"password", "token", "secret", "credential", "private", "api_key", "api-key", "apikey", "authorization", "environment", "env"} {
		if strings.Contains(lower, part) {
			return true
		}
	}
	return false
}

func normalizeManifest(value Manifest) Manifest {
	value.ID, value.Type = normalizeID(value.ID), strings.ToLower(strings.TrimSpace(value.Type))
	value.Name, value.Version = strings.TrimSpace(value.Name), strings.TrimSpace(value.Version)
	value.Capabilities = normalizeList(value.Capabilities)
	value.Permissions = normalizeList(value.Permissions)
	for i := range value.Tools {
		if value.Tools[i].ID == "" {
			value.Tools[i].ID = strings.ToLower(strings.TrimSpace(value.Tools[i].Name))
		}
		value.Tools[i].Name = strings.ToLower(strings.TrimSpace(value.Tools[i].Name))
		value.Tools[i].ID = normalizeID(value.Tools[i].ID)
		if value.Tools[i].Version == "" {
			value.Tools[i].Version = value.Version
		}
		if value.Tools[i].Category == "" {
			value.Tools[i].Category = connectorCategory(value.ID, value.Tools[i].Name)
		}
		value.Tools[i].Connector = normalizeID(value.Tools[i].Connector)
		value.Tools[i].Permission = strings.ToLower(strings.TrimSpace(value.Tools[i].Permission))
		// Catalog and platform discovery tools are intentionally global. Their
		// permission namespace is retained for audit/policy purposes, but they
		// must remain usable before a host is attached. All execution and
		// inventory tools keep the normal host inference.
		if !globalTool(value.Tools[i].Name) {
			value.Tools[i].HostRequired = value.Tools[i].HostRequired || requiresHost(value.Tools[i].Permission)
		}
		if value.Tools[i].Timeout == 0 {
			value.Tools[i].Timeout = 30
		}
		if value.Tools[i].MaxOutput == 0 {
			value.Tools[i].MaxOutput = 256 << 10
		}
		if value.Tools[i].Capability == "" {
			if len(value.Capabilities) > 0 {
				value.Tools[i].Capability = value.Capabilities[0]
			} else {
				value.Tools[i].Capability = "read"
			}
		}
		value.Tools[i].RequiresConfirmation = value.Tools[i].RequiresConfirmation || !value.Tools[i].ReadOnly
		value.Tools[i].Description = strings.TrimSpace(value.Tools[i].Description)
		value.Tools[i].Risk = strings.ToUpper(strings.TrimSpace(value.Tools[i].Risk))
		value.Tools[i].Confirmation = strings.TrimSpace(value.Tools[i].Confirmation)
		if !value.Tools[i].ReadOnly && value.Tools[i].Confirmation == "" {
			if value.Tools[i].Risk == "L3" {
				value.Tools[i].Confirmation = "strongConfirm"
			} else {
				value.Tools[i].Confirmation = "confirm"
			}
		}
	}
	return value
}

func globalTool(name string) bool {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "software.search", "software.info", "software.versions", "software.dependencies", "software.plan", "host.list":
		return true
	default:
		return false
	}
}

func connectorCategory(connector, tool string) string {
	if strings.HasPrefix(tool, "monitor.") || strings.Contains(tool, "metric") {
		return "monitoring"
	}
	if strings.HasPrefix(tool, "docker.") {
		return "docker"
	}
	if strings.HasPrefix(tool, "service.") {
		return "services"
	}
	if strings.HasPrefix(tool, "software.") {
		return "software"
	}
	if strings.HasPrefix(tool, "task.") {
		return "tasks"
	}
	if strings.HasPrefix(tool, "host.") || strings.HasPrefix(tool, "linux.") {
		return "host"
	}
	if connector == ConnectorV8Operations {
		return "operations"
	}
	return "system"
}

func normalizeList(values []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func normalizeID(value string) string { return strings.ToLower(strings.TrimSpace(value)) }

func validID(value string) bool {
	value = normalizeID(value)
	if value == "" || len(value) > 64 {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

func viewOf(item registeredConnector) ConnectorView {
	return ConnectorView{Manifest: item.manifest, Status: item.status, Enabled: item.status == "enabled", UpdatedAt: item.updatedAt}
}

func EnsureSchema(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return errors.New("mcp database is unavailable")
	}
	_, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS mcp_connectors (id TEXT PRIMARY KEY,name TEXT NOT NULL,version TEXT NOT NULL,type TEXT NOT NULL,status TEXT NOT NULL,manifest TEXT NOT NULL,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)`)
	return err
}

func persistConnector(ctx context.Context, db *sql.DB, manifest Manifest, status string, stamp time.Time) error {
	data, err := json.Marshal(manifest)
	if err != nil {
		return fmt.Errorf("marshal mcp manifest: %w", err)
	}
	_, err = db.ExecContext(ctx, `INSERT INTO mcp_connectors (id,name,version,type,status,manifest,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?)`, manifest.ID, manifest.Name, manifest.Version, manifest.Type, status, string(data), stamp.Format(time.RFC3339Nano), stamp.Format(time.RFC3339Nano))
	return err
}

func (r *Registry) lockMetadata(ctx context.Context) error {
	bounded, stop := context.WithTimeout(ctx, 8*time.Second)
	defer stop()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := bounded.Err(); err != nil {
			return err
		}
		if r.mu.TryLock() {
			if err := bounded.Err(); err != nil {
				r.mu.Unlock()
				return err
			}
			return nil
		}
		select {
		case <-bounded.Done():
			return bounded.Err()
		case <-ticker.C:
		}
	}
}
