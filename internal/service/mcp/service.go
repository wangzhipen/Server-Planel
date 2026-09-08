// Package mcp contains the V8 MCP business seam. Registry metadata and the
// existing Gateway remain the source of truth for schemas, permissions, audit,
// and connector execution.
package mcp

import (
	"context"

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

func (s *Service) Install(ctx context.Context, manifest core.Manifest) (core.ConnectorView, error) {
	if s == nil || s.registry == nil {
		return core.ConnectorView{}, core.ErrConnectorMissing
	}
	return s.registry.Install(ctx, manifest)
}

func (s *Service) Remove(ctx context.Context, id string) error {
	if s == nil || s.registry == nil {
		return core.ErrConnectorMissing
	}
	return s.registry.Remove(ctx, id)
}

func (s *Service) SetEnabled(ctx context.Context, id string, enabled bool) (core.ConnectorView, error) {
	if s == nil || s.registry == nil {
		return core.ConnectorView{}, core.ErrConnectorMissing
	}
	return s.registry.SetEnabled(ctx, id, enabled)
}

func (s *Service) Update(ctx context.Context, id, version string) (core.ConnectorView, error) {
	if s == nil || s.registry == nil {
		return core.ConnectorView{}, core.ErrConnectorMissing
	}
	return s.registry.Update(ctx, id, version)
}
