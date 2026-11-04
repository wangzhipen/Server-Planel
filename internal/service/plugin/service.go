// Package plugin exposes the V8 business seam for declarative plugins.
// Executable plugin code is never loaded from an HTTP manifest.
package plugin

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	core "github.com/dapenginfo/server-panel-v4/internal/mcp"
	pluginregistry "github.com/dapenginfo/server-panel-v4/internal/plugin"
)

var (
	ErrPermissionDenied = errors.New("plugin permission denied")
	ErrUnavailable      = errors.New("plugin runtime unavailable")
)

type MCPRegistry interface {
	Install(context.Context, core.User, core.Manifest) (core.ConnectorView, error)
	SetEnabled(context.Context, core.User, string, bool) (core.ConnectorView, error)
	Remove(context.Context, core.User, string) error
}

type Contract struct {
	Plugin         pluginregistry.Plugin
	FrontendRoute  string
	FrontendEntry  string
	BackendEnabled bool
	Tools          []pluginregistry.ToolManifest
}

type Service struct {
	lifecycleMu sync.Mutex
	registry    *pluginregistry.Service
	mcp         MCPRegistry
	audit       audit.Recorder
}

func NewService(registry *pluginregistry.Service, mcpRegistry MCPRegistry, recorder audit.Recorder) *Service {
	return &Service{registry: registry, mcp: mcpRegistry, audit: recorder}
}

func (s *Service) List(ctx context.Context) ([]pluginregistry.Plugin, error) {
	if s == nil || s.registry == nil {
		return nil, ErrUnavailable
	}
	if err := s.reconcileRead(ctx); err != nil {
		return nil, err
	}
	return s.registry.List(ctx)
}

func (s *Service) Get(ctx context.Context, id string) (pluginregistry.Plugin, error) {
	if s == nil || s.registry == nil {
		return pluginregistry.Plugin{}, ErrUnavailable
	}
	if err := s.reconcileRead(ctx); err != nil {
		return pluginregistry.Plugin{}, err
	}
	return s.registry.Get(ctx, id)
}

func (s *Service) Contract(ctx context.Context, id string) (Contract, error) {
	item, err := s.Get(ctx, id)
	if err != nil {
		return Contract{}, err
	}
	value, err := s.registry.Contract(ctx, id)
	if err != nil {
		return Contract{}, err
	}
	return Contract{Plugin: item, FrontendRoute: firstRoute(value.Routes), FrontendEntry: value.UIEntry, BackendEnabled: item.Backend, Tools: append([]pluginregistry.ToolManifest(nil), item.MCPTools...)}, nil
}

func (s *Service) installUnsafe(ctx context.Context, actor hosts.User, manifest pluginregistry.Manifest) (pluginregistry.Plugin, error) {
	if !s.admin(actor) {
		s.record(ctx, actor, "plugin.install", manifest.Name, "failed")
		return pluginregistry.Plugin{}, ErrPermissionDenied
	}
	item, err := manifest.Plugin("", "v8")
	if err != nil {
		s.record(ctx, actor, "plugin.install", manifest.Name, "failed")
		return pluginregistry.Plugin{}, err
	}
	item, err = s.registry.Install(ctx, item)
	if err != nil {
		s.record(ctx, actor, "plugin.install", item.ID, "failed")
		return pluginregistry.Plugin{}, err
	}
	if err := s.installMCP(ctx, actor, item); err != nil {
		_ = s.registry.Uninstall(ctx, item.ID)
		s.record(ctx, actor, "plugin.install", item.ID, "failed")
		return pluginregistry.Plugin{}, err
	}
	s.record(ctx, actor, "plugin.install", item.ID, "success")
	return item, nil
}

func (s *Service) setEnabledUnsafe(ctx context.Context, actor hosts.User, id string, enabled bool) (pluginregistry.Plugin, error) {
	if !s.admin(actor) {
		s.record(ctx, actor, lifecycleAction(enabled), id, "failed")
		return pluginregistry.Plugin{}, ErrPermissionDenied
	}
	item, err := s.registry.SetEnabled(ctx, id, enabled)
	if err != nil {
		s.record(ctx, actor, lifecycleAction(enabled), id, "failed")
		return pluginregistry.Plugin{}, err
	}
	if len(item.MCPTools) > 0 && s.mcp != nil {
		if _, err := s.mcp.SetEnabled(ctx, core.User{ID: actor.ID, Role: actor.Role}, item.ID, enabled); err != nil {
			s.record(ctx, actor, lifecycleAction(enabled), item.ID, "failed")
			return pluginregistry.Plugin{}, err
		}
	}
	s.record(ctx, actor, lifecycleAction(enabled), item.ID, "success")
	return item, nil
}

func (s *Service) uninstallUnsafe(ctx context.Context, actor hosts.User, id string) error {
	if !s.admin(actor) {
		s.record(ctx, actor, "plugin.uninstall", id, "failed")
		return ErrPermissionDenied
	}
	item, err := s.registry.Get(ctx, id)
	if err != nil {
		s.record(ctx, actor, "plugin.uninstall", id, "failed")
		return err
	}
	if len(item.MCPTools) > 0 && s.mcp != nil {
		if err := s.mcp.Remove(ctx, core.User{ID: actor.ID, Role: actor.Role}, item.ID); err != nil && !errors.Is(err, core.ErrConnectorMissing) {
			s.record(ctx, actor, "plugin.uninstall", item.ID, "failed")
			return err
		}
	}
	if err := s.registry.Uninstall(ctx, item.ID); err != nil {
		s.record(ctx, actor, "plugin.uninstall", item.ID, "failed")
		return err
	}
	s.record(ctx, actor, "plugin.uninstall", item.ID, "success")
	return nil
}

func (s *Service) installMCP(ctx context.Context, actor hosts.User, item pluginregistry.Plugin) error {
	if s.mcp == nil || len(item.MCPTools) == 0 {
		return nil
	}
	manifest, err := item.MCPManifest()
	if err != nil {
		return err
	}
	_, err = s.mcp.Install(ctx, core.User{ID: actor.ID, Role: actor.Role}, manifest)
	return err
}

func (s *Service) admin(actor hosts.User) bool {
	return s != nil && s.registry != nil && strings.EqualFold(strings.TrimSpace(actor.Role), "admin")
}

func (s *Service) record(ctx context.Context, actor hosts.User, action, target, outcome string) {
	if s == nil || s.audit == nil {
		return
	}
	audit.RecordBestEffort(ctx, s.audit, audit.Event{UserID: actor.ID, Username: actor.ID, Role: actor.Role, Action: action, Target: strings.TrimSpace(target), Outcome: outcome, Message: "plugin lifecycle operation"})
}

func lifecycleAction(enabled bool) string {
	if enabled {
		return "plugin.enable"
	}
	return "plugin.disable"
}

func firstRoute(routes []pluginregistry.ContractRoute) string {
	if len(routes) == 0 {
		return ""
	}
	return routes[0].Path
}
