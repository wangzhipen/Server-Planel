package plugin

import (
	"bytes"
	"encoding/json"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/mcp"
	"github.com/goccy/go-yaml"
)

// Manifest is the declarative plugin.yaml format. It contains metadata only;
// it never contains executable code or a path that the server loads.
type Manifest struct {
	ID          string         `yaml:"id,omitempty" json:"id,omitempty"`
	Name        string         `yaml:"name" json:"name"`
	Version     string         `yaml:"version" json:"version"`
	Description string         `yaml:"description" json:"description"`
	Type        string         `yaml:"type" json:"type"`
	Frontend    bool           `yaml:"frontend" json:"frontend"`
	Backend     bool           `yaml:"backend" json:"backend"`
	Permissions []string       `yaml:"permissions" json:"permissions,omitempty"`
	MCPTools    []ToolManifest `yaml:"mcpTools" json:"mcpTools,omitempty"`
}

type ToolManifest struct {
	Name        string         `yaml:"name" json:"name"`
	Description string         `yaml:"description" json:"description"`
	Permission  string         `yaml:"permission" json:"permission"`
	ReadOnly    bool           `yaml:"readOnly" json:"readOnly"`
	InputSchema map[string]any `yaml:"inputSchema" json:"inputSchema,omitempty"`
}

func ParseManifest(data []byte) (Manifest, error) {
	if len(bytes.TrimSpace(data)) == 0 || len(data) > 64*1024 {
		return Manifest{}, ErrInvalid
	}
	var manifest Manifest
	if err := yaml.Unmarshal(data, &manifest); err != nil {
		return Manifest{}, ErrInvalid
	}
	if err := manifest.Validate(); err != nil {
		return Manifest{}, err
	}
	return normalizeManifest(manifest), nil
}

func (m Manifest) Validate() error {
	if strings.TrimSpace(m.Name) == "" || len(m.Name) > 128 || strings.TrimSpace(m.Version) == "" || len(m.Version) > 64 || pluginSensitiveText(m.Name) || pluginSensitiveText(m.Description) {
		return ErrInvalid
	}
	typ := strings.ToLower(strings.TrimSpace(m.Type))
	if typ == "" || strings.Contains(typ, "shell") || strings.Contains(typ, "exec") || strings.Contains(typ, "code") || strings.Contains(typ, "terminal") {
		return ErrInvalid
	}
	for _, permission := range m.Permissions {
		if !validCapability(permission) {
			return ErrInvalid
		}
	}
	if len(m.MCPTools) > 128 {
		return ErrInvalid
	}
	seen := map[string]struct{}{}
	for _, tool := range m.MCPTools {
		name := strings.ToLower(strings.TrimSpace(tool.Name))
		if !validPluginToolName(name) || strings.TrimSpace(tool.Description) == "" || len(tool.Description) > 512 || pluginSensitiveText(tool.Description) || !tool.ReadOnly || !validCapability(tool.Permission) {
			return ErrInvalid
		}
		if _, exists := seen[name]; exists {
			return ErrInvalid
		}
		seen[name] = struct{}{}
		if err := validateInputSchema(tool.InputSchema); err != nil {
			return err
		}
	}
	return nil
}

func (m Manifest) Plugin(id, source string) (Plugin, error) {
	if strings.TrimSpace(id) == "" {
		id = m.ID
	}
	if strings.TrimSpace(id) == "" {
		id = slugID(m.Name)
	}
	if err := m.Validate(); err != nil || !validID(strings.ToLower(strings.TrimSpace(id))) {
		return Plugin{}, ErrInvalid
	}
	return Plugin{
		ID:          strings.ToLower(strings.TrimSpace(id)),
		Name:        strings.TrimSpace(m.Name),
		Version:     strings.TrimSpace(m.Version),
		Description: strings.TrimSpace(m.Description),
		Type:        strings.ToLower(strings.TrimSpace(m.Type)),
		Frontend:    m.Frontend,
		Backend:     m.Backend,
		Permissions: normalizeCapabilities(m.Permissions),
		MCPTools:    normalizeTools(m.MCPTools),
		Source:      strings.TrimSpace(source),
		Installed:   true,
		Status:      "installed",
	}, nil
}

func slugID(value string) string {
	value = strings.ToLower(strings.TrimSpace(value))
	var b strings.Builder
	lastDash := false
	for _, r := range value {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			b.WriteRune(r)
			lastDash = false
			continue
		}
		if !lastDash && b.Len() > 0 {
			b.WriteByte('-')
			lastDash = true
		}
	}
	return strings.Trim(b.String(), "-")
}

func (p Plugin) MCPManifest() (mcp.Manifest, error) {
	tools := make([]mcp.ToolDefinition, 0, len(p.MCPTools))
	for _, item := range normalizeTools(p.MCPTools) {
		var schema mcp.Schema
		data, err := json.Marshal(item.InputSchema)
		if err != nil {
			return mcp.Manifest{}, ErrInvalid
		}
		if len(data) > 0 && string(data) != "null" {
			if err := json.Unmarshal(data, &schema); err != nil {
				return mcp.Manifest{}, ErrInvalid
			}
		}
		if schema.Type == "" {
			schema.Type = "object"
		}
		tools = append(tools, mcp.ToolDefinition{Name: item.Name, Description: item.Description, Permission: item.Permission, Connector: p.ID, ReadOnly: item.ReadOnly, InputSchema: schema, OutputSchema: mcp.Schema{Type: "object"}})
	}
	return mcp.Manifest{ID: p.ID, Name: p.Name, Version: p.Version, Type: mcp.ConnectorPlugin, Permissions: p.Permissions, Tools: tools}, nil
}

func normalizeManifest(value Manifest) Manifest {
	value.Name, value.Version, value.Description, value.Type = strings.TrimSpace(value.Name), strings.TrimSpace(value.Version), strings.TrimSpace(value.Description), strings.ToLower(strings.TrimSpace(value.Type))
	value.Permissions = normalizeCapabilities(value.Permissions)
	value.MCPTools = normalizeTools(value.MCPTools)
	return value
}

func normalizeTools(items []ToolManifest) []ToolManifest {
	result := make([]ToolManifest, 0, len(items))
	seen := map[string]struct{}{}
	for _, item := range items {
		item.Name, item.Description, item.Permission = strings.ToLower(strings.TrimSpace(item.Name)), strings.TrimSpace(item.Description), strings.ToLower(strings.TrimSpace(item.Permission))
		if item.Name == "" {
			continue
		}
		if _, exists := seen[item.Name]; exists {
			continue
		}
		seen[item.Name] = struct{}{}
		if item.InputSchema == nil {
			item.InputSchema = map[string]any{"type": "object", "properties": map[string]any{}}
		}
		result = append(result, item)
	}
	return result
}

func validateInputSchema(value map[string]any) error {
	if value == nil {
		return nil
	}
	typeName, _ := value["type"].(string)
	if typeName != "" && typeName != "object" {
		return ErrInvalid
	}
	properties, _ := value["properties"].(map[string]any)
	for name, property := range properties {
		if pluginSensitiveName(name) {
			return ErrInvalid
		}
		if data, ok := property.(map[string]any); ok {
			if description, _ := data["description"].(string); pluginSensitiveText(description) {
				return ErrInvalid
			}
		}
	}
	return nil
}

func validPluginToolName(value string) bool {
	if value == "" || len(value) > 128 || strings.Contains(strings.ToLower(value), "shell") || strings.Contains(strings.ToLower(value), "exec") {
		return false
	}
	for _, r := range value {
		if !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func pluginSensitiveText(value string) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	for _, marker := range []string{"password", "passwd", "token", "secret", "credential", "private key", "private_key", "api_key", "api-key", "apikey", "authorization"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

func pluginSensitiveName(value string) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	for _, marker := range []string{"password", "token", "secret", "credential", "private", "api_key", "api-key", "apikey", "authorization", "environment", "env"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}
