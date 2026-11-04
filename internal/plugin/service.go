// Package plugin provides a deliberately small extension registry. Plugins
// describe UI/integration capabilities; they never receive shell or database
// execution privileges from the core panel.
package plugin

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
)

var (
	ErrInvalid   = errors.New("plugin metadata is invalid")
	ErrExists    = errors.New("plugin already registered")
	ErrMissing   = errors.New("plugin not found")
	ErrProtected = errors.New("built-in plugin cannot be disabled")
	ErrRequired  = errors.New("plugin has dependents")
)

type Plugin struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Version      string         `json:"version"`
	Author       string         `json:"author,omitempty"`
	Description  string         `json:"description,omitempty"`
	Type         string         `json:"type,omitempty"`
	Frontend     bool           `json:"frontend"`
	Backend      bool           `json:"backend"`
	Dependencies []string       `json:"dependencies,omitempty"`
	Capabilities []string       `json:"capabilities,omitempty"`
	Permissions  []string       `json:"permissions,omitempty"`
	MCPTools     []ToolManifest `json:"tools,omitempty"`
	Source       string         `json:"source,omitempty"`
	Status       string         `json:"status"`
	Enabled      bool           `json:"enabled"`
	BuiltIn      bool           `json:"builtIn"`
	Installed    bool           `json:"installed"`
	UpdatedAt    time.Time      `json:"updatedAt"`
	Contract     Contract       `json:"contract,omitempty"`
}

// Contract is the declarative boundary a plugin may register. It is metadata
// only: routes still execute through core Go handlers and capabilities are
// checked by the existing HostAccessResolver.
type Contract struct {
	Routes       []ContractRoute `json:"routes,omitempty"`
	Permissions  []string        `json:"permissions,omitempty"`
	Features     []string        `json:"features,omitempty"`
	UIEntry      string          `json:"uiEntry,omitempty"`
	Capabilities []string        `json:"capabilities,omitempty"`
}

type ContractRoute struct {
	Name   string `json:"name"`
	Method string `json:"method"`
	Path   string `json:"path"`
}

type Service struct {
	journal      *LifecycleJournal
	journalReady bool
	db           *sql.DB
	mu           sync.RWMutex
	items        map[string]Plugin
	now          func() time.Time
}

func NewService(db *sql.DB) *Service {
	s := &Service{db: db, items: make(map[string]Plugin), now: time.Now}
	if db != nil {
		_ = ensureSchema(context.Background(), db)
	}
	for _, item := range builtIns() {
		if err := s.Register(context.Background(), item); err != nil && !errors.Is(err, ErrExists) {
			continue
		}
	}
	return s
}

func builtIns() []Plugin {
	return []Plugin{
		{ID: "docker", Name: "Docker", Version: "v6", Author: "Server Panel", Description: "Docker 容器与 Compose 管理", Type: "builtin", Backend: true, Source: "builtin", Status: "enabled", Enabled: true, BuiltIn: true, Installed: true},
		{ID: "deployment", Name: "部署中心", Version: "v8.5", Author: "Server Panel", Description: "通过 Agent 执行声明式部署与回滚", Type: "deployment", Backend: true, Frontend: true, Source: "builtin", Status: "enabled", Enabled: true, BuiltIn: true, Installed: true, Permissions: []string{"host.read", "host.deploy"}},
		{ID: "website", Name: "Website", Version: "v6", Author: "Server Panel", Description: "受控 Nginx 网站管理", Type: "builtin", Backend: true, Source: "builtin", Status: "enabled", Enabled: true, BuiltIn: true, Installed: true},
		{ID: "database", Name: "Database", Version: "v6", Author: "Server Panel", Description: "数据库状态与备份入口", Type: "builtin", Backend: true, Source: "builtin", Status: "enabled", Enabled: true, BuiltIn: true, Installed: true},
	}
}

func (s *Service) List(ctx context.Context) ([]Plugin, error) {
	if s == nil {
		return nil, ErrMissing
	}
	if s.db != nil {
		return listSQLite(ctx, s.db)
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := make([]Plugin, 0, len(s.items))
	for _, item := range s.items {
		items = append(items, item)
	}
	return items, nil
}

func (s *Service) Get(ctx context.Context, id string) (Plugin, error) {
	items, err := s.List(ctx)
	if err != nil {
		return Plugin{}, err
	}
	for _, item := range items {
		if item.ID == strings.ToLower(strings.TrimSpace(id)) {
			return item, nil
		}
	}
	return Plugin{}, ErrMissing
}

func mustList(items []Plugin, err error) []Plugin {
	if err != nil {
		return nil
	}
	return items
}

func (s *Service) Register(ctx context.Context, item Plugin) error {
	if s == nil || !valid(item) {
		return ErrInvalid
	}
	item.ID = strings.ToLower(strings.TrimSpace(item.ID))
	item.Name, item.Version, item.Author, item.Description, item.Source = strings.TrimSpace(item.Name), strings.TrimSpace(item.Version), strings.TrimSpace(item.Author), strings.TrimSpace(item.Description), strings.TrimSpace(item.Source)
	item.Dependencies = normalizeDependencies(item.Dependencies)
	item.Capabilities = normalizeCapabilities(item.Capabilities)
	item.Permissions = normalizeCapabilities(item.Permissions)
	item.MCPTools = normalizeTools(item.MCPTools)
	item.Contract = normalizeContract(item.Contract)
	if !item.Installed {
		item.Installed = true
	}
	item.Status = normalizeStatus(item.Status, item.Installed, item.Enabled)
	item.Enabled = item.Status == "enabled"
	if item.UpdatedAt.IsZero() {
		item.UpdatedAt = s.now().UTC()
	}
	if s.db != nil {
		contractJSON, _ := json.Marshal(item.Contract)
		toolsJSON, _ := json.Marshal(item.MCPTools)
		dependenciesJSON, _ := json.Marshal(item.Dependencies)
		capabilitiesJSON, _ := json.Marshal(item.Capabilities)
		permissionsJSON, _ := json.Marshal(item.Permissions)
		_, err := s.db.ExecContext(ctx, `INSERT INTO plugins (id,name,version,author,description,type,frontend,backend,dependencies,capabilities,permissions,mcp_tools,source,status,enabled,built_in,installed,contract_json,updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, item.ID, item.Name, item.Version, item.Author, item.Description, item.Type, boolValue(item.Frontend), boolValue(item.Backend), string(dependenciesJSON), string(capabilitiesJSON), string(permissionsJSON), string(toolsJSON), item.Source, item.Status, boolValue(item.Enabled), boolValue(item.BuiltIn), boolValue(item.Installed), string(contractJSON), item.UpdatedAt.Format(time.RFC3339Nano))
		if err != nil {
			if strings.Contains(strings.ToLower(err.Error()), "unique") {
				return ErrExists
			}
			return err
		}
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.items[item.ID]; exists {
		return ErrExists
	}
	s.items[item.ID] = item
	return nil
}

// Install registers a marketplace manifest. It does not execute plugin code;
// any runtime integration remains owned by the core's typed service seams.
func (s *Service) Install(ctx context.Context, item Plugin) (Plugin, error) {
	item.BuiltIn = false
	item.Installed = true
	item.Dependencies = normalizeDependencies(item.Dependencies)
	item.Capabilities = normalizeCapabilities(item.Capabilities)
	item.Permissions = normalizeCapabilities(item.Permissions)
	item.MCPTools = normalizeTools(item.MCPTools)
	item.Status = "installed"
	item.Enabled = false
	for _, dependency := range item.Dependencies {
		if dependency == strings.ToLower(strings.TrimSpace(item.ID)) {
			return Plugin{}, ErrInvalid
		}
		if _, err := s.Get(ctx, dependency); err != nil {
			return Plugin{}, ErrInvalid
		}
	}
	if err := s.Register(ctx, item); err != nil {
		return Plugin{}, err
	}
	return s.Get(ctx, item.ID)
}

func (s *Service) Uninstall(ctx context.Context, id string) error {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return ErrInvalid
	}
	item, err := s.Get(ctx, id)
	if err != nil {
		return err
	}
	if item.BuiltIn {
		return ErrProtected
	}
	if s.db != nil {
		var dependent string
		err = s.db.QueryRowContext(ctx, `SELECT id FROM plugins WHERE (',' || dependencies || ',') LIKE ? LIMIT 1`, "%,"+id+",%").Scan(&dependent)
		if err == nil {
			return ErrRequired
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		_, err = s.db.ExecContext(ctx, `DELETE FROM plugins WHERE id=?`, id)
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, other := range s.items {
		for _, dependency := range other.Dependencies {
			if dependency == id {
				return ErrRequired
			}
		}
	}
	delete(s.items, id)
	return nil
}

func (s *Service) Upgrade(ctx context.Context, id, version string) (Plugin, error) {
	id, version = strings.ToLower(strings.TrimSpace(id)), strings.TrimSpace(version)
	if id == "" || version == "" || len(version) > 64 {
		return Plugin{}, ErrInvalid
	}
	item, err := s.Get(ctx, id)
	if err != nil {
		return Plugin{}, err
	}
	if item.Version == version {
		return item, nil
	}
	stamp := s.now().UTC()
	if s.db != nil {
		if _, err = s.db.ExecContext(ctx, `UPDATE plugins SET version=?,updated_at=? WHERE id=?`, version, stamp.Format(time.RFC3339Nano), id); err != nil {
			return Plugin{}, err
		}
		return s.Get(ctx, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item.Version, item.UpdatedAt = version, stamp
	s.items[id] = item
	return item, nil
}

func (s *Service) SetEnabled(ctx context.Context, id string, enabled bool) (Plugin, error) {
	id = strings.ToLower(strings.TrimSpace(id))
	if id == "" {
		return Plugin{}, ErrInvalid
	}
	if s.db != nil {
		current, err := s.Get(ctx, id)
		if err != nil {
			return Plugin{}, err
		}
		if current.BuiltIn && !enabled {
			return Plugin{}, ErrProtected
		}
		status := "disabled"
		if enabled {
			status = "enabled"
		}
		result, err := s.db.ExecContext(ctx, `UPDATE plugins SET status=?,enabled=?,updated_at=? WHERE id=?`, status, boolValue(enabled), s.now().UTC().Format(time.RFC3339Nano), id)
		if err != nil {
			return Plugin{}, err
		}
		if count, _ := result.RowsAffected(); count != 1 {
			return Plugin{}, ErrMissing
		}
		return s.Get(ctx, id)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	item, ok := s.items[id]
	if !ok {
		return Plugin{}, ErrMissing
	}
	if item.BuiltIn && !enabled {
		return Plugin{}, ErrProtected
	}
	item.Enabled, item.UpdatedAt = enabled, s.now().UTC()
	if enabled {
		item.Status = "enabled"
	} else {
		item.Status = "disabled"
	}
	s.items[id] = item
	return item, nil
}

func valid(item Plugin) bool {
	if strings.TrimSpace(item.ID) == "" || len(item.ID) > 64 || strings.TrimSpace(item.Name) == "" || len(item.Name) > 128 || strings.TrimSpace(item.Version) == "" || len(item.Version) > 64 {
		return false
	}
	for _, r := range strings.ToLower(strings.TrimSpace(item.ID)) {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	if len(item.Author) > 128 || len(item.Description) > 512 || len(item.Source) > 256 || len(item.Type) > 64 {
		return false
	}
	if item.Status != "" && item.Status != "installed" && item.Status != "enabled" && item.Status != "disabled" && item.Status != "error" {
		return false
	}
	for _, dependency := range item.Dependencies {
		if !validID(strings.TrimSpace(dependency)) {
			return false
		}
	}
	for _, capability := range append(append([]string{}, item.Capabilities...), item.Permissions...) {
		if !validCapability(capability) {
			return false
		}
	}
	for _, capability := range item.Contract.Capabilities {
		if !validCapability(capability) {
			return false
		}
	}
	for _, permission := range item.Contract.Permissions {
		if !validCapability(permission) {
			return false
		}
	}
	if err := (Manifest{Name: item.Name, Version: item.Version, Description: item.Description, Type: item.Type, Frontend: item.Frontend, Backend: item.Backend, Permissions: item.Permissions, MCPTools: item.MCPTools}).Validate(); item.Type != "" && err != nil {
		return false
	}
	if len(item.Contract.UIEntry) > 256 || strings.ContainsAny(item.Contract.UIEntry, "\r\n") {
		return false
	}
	for _, route := range item.Contract.Routes {
		if strings.TrimSpace(route.Name) == "" || strings.TrimSpace(route.Method) == "" || !strings.HasPrefix(strings.TrimSpace(route.Path), "/") || strings.ContainsAny(route.Path, "\r\n") {
			return false
		}
	}
	return true
}

func normalizeContract(value Contract) Contract {
	value.Permissions = normalizeCapabilities(value.Permissions)
	value.Features = normalizeCapabilities(value.Features)
	value.Capabilities = normalizeCapabilities(value.Capabilities)
	value.UIEntry = strings.TrimSpace(value.UIEntry)
	for i := range value.Routes {
		value.Routes[i].Name = strings.TrimSpace(value.Routes[i].Name)
		value.Routes[i].Method = strings.ToUpper(strings.TrimSpace(value.Routes[i].Method))
		value.Routes[i].Path = strings.TrimSpace(value.Routes[i].Path)
	}
	return value
}

// Contract returns a defensive copy for the UI/contract registry boundary.
func (s *Service) Contract(ctx context.Context, id string) (Contract, error) {
	item, err := s.Get(ctx, id)
	if err != nil {
		return Contract{}, err
	}
	value := normalizeContract(item.Contract)
	if len(value.Capabilities) == 0 {
		value.Capabilities = append([]string(nil), item.Capabilities...)
	}
	if len(value.Permissions) == 0 {
		value.Permissions = append([]string(nil), item.Permissions...)
	}
	if len(value.Features) == 0 && item.ID != "" {
		value.Features = []string{"plugin." + item.ID}
	}
	value.Routes = append([]ContractRoute(nil), value.Routes...)
	return value, nil
}

func validCapability(value string) bool {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "" || strings.Contains(value, "secret") || strings.Contains(value, "credential") || strings.Contains(value, "private") || strings.Contains(value, "password") || strings.Contains(value, "token") || strings.Contains(value, "api_key") || strings.Contains(value, "api-key") || strings.Contains(value, "core.db") || strings.Contains(value, "bypass") {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.' || r == ':') {
			return false
		}
	}
	return len(value) <= 96
}

func ensureSchema(ctx context.Context, db *sql.DB) error {
	if _, err := db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS plugins (id TEXT PRIMARY KEY,name TEXT NOT NULL,version TEXT NOT NULL,author TEXT NOT NULL DEFAULT '',description TEXT NOT NULL DEFAULT '',type TEXT NOT NULL DEFAULT '',frontend INTEGER NOT NULL DEFAULT 0,backend INTEGER NOT NULL DEFAULT 0,dependencies TEXT NOT NULL DEFAULT '',capabilities TEXT NOT NULL DEFAULT '',permissions TEXT NOT NULL DEFAULT '',mcp_tools TEXT NOT NULL DEFAULT '[]',source TEXT NOT NULL DEFAULT '',status TEXT NOT NULL DEFAULT 'installed',enabled INTEGER NOT NULL, built_in INTEGER NOT NULL,installed INTEGER NOT NULL DEFAULT 1,contract_json TEXT NOT NULL DEFAULT '{}',updated_at TEXT NOT NULL);`); err != nil {
		return err
	}
	for _, column := range []string{"author TEXT NOT NULL DEFAULT ''", "dependencies TEXT NOT NULL DEFAULT ''", "capabilities TEXT NOT NULL DEFAULT ''", "permissions TEXT NOT NULL DEFAULT ''", "type TEXT NOT NULL DEFAULT ''", "frontend INTEGER NOT NULL DEFAULT 0", "backend INTEGER NOT NULL DEFAULT 0", "mcp_tools TEXT NOT NULL DEFAULT '[]'", "source TEXT NOT NULL DEFAULT ''", "status TEXT NOT NULL DEFAULT 'installed'", "installed INTEGER NOT NULL DEFAULT 1", "contract_json TEXT NOT NULL DEFAULT '{}'"} {
		name := strings.Fields(column)[0]
		var present string
		err := db.QueryRowContext(ctx, `SELECT name FROM pragma_table_info('plugins') WHERE name=?`, name).Scan(&present)
		if errors.Is(err, sql.ErrNoRows) {
			if _, err = db.ExecContext(ctx, `ALTER TABLE plugins ADD COLUMN `+column); err != nil {
				return err
			}
		} else if err != nil {
			return err
		}
	}
	return nil
}

func listSQLite(ctx context.Context, db *sql.DB) ([]Plugin, error) {
	rows, err := db.QueryContext(ctx, `SELECT id,name,version,author,description,type,frontend,backend,dependencies,capabilities,permissions,mcp_tools,source,status,enabled,built_in,installed,contract_json,updated_at FROM plugins ORDER BY name COLLATE NOCASE,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []Plugin{}
	for rows.Next() {
		var item Plugin
		var frontend, backend, enabled, builtIn, installed int
		var dependencies, capabilities, permissions, toolsJSON, status string
		var stamp, contractJSON string
		if err := rows.Scan(&item.ID, &item.Name, &item.Version, &item.Author, &item.Description, &item.Type, &frontend, &backend, &dependencies, &capabilities, &permissions, &toolsJSON, &item.Source, &status, &enabled, &builtIn, &installed, &contractJSON, &stamp); err != nil {
			return nil, err
		}
		item.Frontend, item.Backend = frontend != 0, backend != 0
		item.Enabled, item.BuiltIn, item.Installed, item.Status = enabled != 0, builtIn != 0, installed != 0, normalizeStatus(status, installed != 0, enabled != 0)
		item.Dependencies = decodeStringSlice(dependencies)
		item.Capabilities = decodeStringSlice(capabilities)
		item.Permissions = decodeStringSlice(permissions)
		_ = json.Unmarshal([]byte(toolsJSON), &item.MCPTools)
		item.MCPTools = normalizeTools(item.MCPTools)
		_ = json.Unmarshal([]byte(contractJSON), &item.Contract)
		item.Contract = normalizeContract(item.Contract)
		item.UpdatedAt, _ = time.Parse(time.RFC3339Nano, stamp)
		items = append(items, item)
	}
	return items, rows.Err()
}

func decodeStringSlice(raw string) []string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	var values []string
	if json.Unmarshal([]byte(raw), &values) == nil {
		return normalizeCapabilities(values)
	}
	return normalizeCapabilities(strings.Split(raw, ","))
}

func normalizeDependencies(items []string) []string {
	seen := make(map[string]struct{}, len(items))
	result := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		result = append(result, item)
	}
	return result
}

func normalizeCapabilities(items []string) []string {
	seen := map[string]struct{}{}
	result := make([]string, 0, len(items))
	for _, item := range items {
		item = strings.ToLower(strings.TrimSpace(item))
		if item == "" {
			continue
		}
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		result = append(result, item)
	}
	return result
}

func normalizeStatus(value string, installed, enabled bool) string {
	value = strings.ToLower(strings.TrimSpace(value))
	if value == "installed" || value == "enabled" || value == "disabled" || value == "error" {
		return value
	}
	if !installed {
		return "error"
	}
	if enabled {
		return "enabled"
	}
	return "installed"
}

func validID(value string) bool {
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

func boolValue(value bool) int {
	if value {
		return 1
	}
	return 0
}
