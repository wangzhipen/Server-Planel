// Package mcp contains the V8 MCP business seam. Registry metadata and the
// existing Gateway remain the source of truth for schemas, permissions, audit,
// and connector execution.
package mcp

import (
	"context"
	"strings"

	core "github.com/dapenginfo/server-panel-v4/internal/mcp"
)

type Registry interface {
	List(context.Context) []core.ConnectorView
	Tools(context.Context) []core.ToolDefinition
	ContractHash() string
	Install(context.Context, core.Manifest) (core.ConnectorView, error)
	Remove(context.Context, string) error
	SetEnabled(context.Context, string, bool) (core.ConnectorView, error)
	Update(context.Context, string, string) (core.ConnectorView, error)
}

type Gateway interface {
	Invoke(context.Context, core.User, string, string, map[string]any) (any, error)
}

type Service struct {
	registry Registry
	gateway  Gateway
}

func NewService(registry Registry, gateway Gateway) *Service {
	return &Service{registry: registry, gateway: gateway}
}

func (s *Service) Contract(ctx context.Context) (string, []core.ConnectorView, []core.ToolDefinition, error) {
	if s == nil || s.registry == nil {
		return "", nil, nil, core.ErrConnectorMissing
	}
	return s.registry.ContractHash(), s.registry.List(ctx), s.registry.Tools(ctx), nil
}

func (s *Service) Tools(ctx context.Context) (string, []core.ToolDefinition, error) {
	if s == nil || s.registry == nil {
		return "", nil, core.ErrConnectorMissing
	}
	return s.registry.ContractHash(), s.registry.Tools(ctx), nil
}

// ToolList is the runtime view consumed by the V8 endpoint. It preserves the
// declarative tool contract while exposing live availability separately so a
// persisted but unbound connector cannot look healthy to the UI or planner.
func (s *Service) ToolList(ctx context.Context) (string, []map[string]any, error) {
	hash, definitions, err := s.Tools(ctx)
	if err != nil {
		return "", nil, err
	}
	statusProvider, _ := s.registry.(interface{ ToolStatus(string) string })
	items := make([]map[string]any, 0, len(definitions))
	for _, definition := range definitions {
		item := map[string]any{"id": definition.ID, "name": definition.Name, "version": definition.Version, "category": definition.Category, "description": definition.Description, "permission": definition.Permission, "connector": definition.Connector, "readOnly": definition.ReadOnly, "hostRequired": definition.HostRequired, "timeout": definition.Timeout, "maxOutput": definition.MaxOutput, "capability": definition.Capability, "requiresConfirmation": definition.RequiresConfirmation, "risk": definition.Risk, "confirmation": definition.Confirmation, "inputSchema": definition.InputSchema, "outputSchema": definition.OutputSchema}
		if statusProvider != nil {
			item["status"] = statusProvider.ToolStatus(definition.Name)
		}
		items = append(items, item)
	}
	return hash, items, nil
}

func (s *Service) Connectors(ctx context.Context) ([]core.ConnectorView, error) {
	if s == nil || s.registry == nil {
		return nil, core.ErrConnectorMissing
	}
	return s.registry.List(ctx), nil
}

func (s *Service) Invoke(ctx context.Context, user core.User, hostID, tool string, arguments map[string]any) (any, error) {
	if s == nil || s.gateway == nil {
		return nil, core.ErrToolMissing
	}
	return s.gateway.Invoke(ctx, user, hostID, tool, arguments)
}

func requireAdmin(user core.User) error {
	if strings.EqualFold(strings.TrimSpace(user.Role), "admin") {
		return nil
	}
	return core.ErrDenied
}

func (s *Service) Install(ctx context.Context, user core.User, manifest core.Manifest) (core.ConnectorView, error) {
	if s == nil || s.registry == nil {
		return core.ConnectorView{}, core.ErrConnectorMissing
	}
	if err := requireAdmin(user); err != nil {
		return core.ConnectorView{}, err
	}
	return s.registry.Install(ctx, manifest)
}

func (s *Service) Remove(ctx context.Context, user core.User, id string) error {
	if s == nil || s.registry == nil {
		return core.ErrConnectorMissing
	}
	if err := requireAdmin(user); err != nil {
		return err
	}
	return s.registry.Remove(ctx, id)
}

func (s *Service) SetEnabled(ctx context.Context, user core.User, id string, enabled bool) (core.ConnectorView, error) {
	if s == nil || s.registry == nil {
		return core.ConnectorView{}, core.ErrConnectorMissing
	}
	if err := requireAdmin(user); err != nil {
		return core.ConnectorView{}, err
	}
	return s.registry.SetEnabled(ctx, id, enabled)
}

func (s *Service) Update(ctx context.Context, user core.User, id, version string) (core.ConnectorView, error) {
	if s == nil || s.registry == nil {
		return core.ConnectorView{}, core.ErrConnectorMissing
	}
	if err := requireAdmin(user); err != nil {
		return core.ConnectorView{}, err
	}
	return s.registry.Update(ctx, id, version)
}
