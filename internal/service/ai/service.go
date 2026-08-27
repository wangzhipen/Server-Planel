// Package ai contains the V8 AI business seam. The existing AI engine remains
// responsible for provider resolution, capability selection, native tools, and
// fallback tool loops; this module owns transport-neutral authorization and
// provider/conversation workflows.
package ai

import (
	"context"
	"io"
	"strings"
	"time"

	core "github.com/dapenginfo/server-panel-v4/internal/ai"
	"github.com/dapenginfo/server-panel-v4/internal/audit"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

type Engine interface {
	Providers() []core.Provider
	CreateConversation(context.Context, string, string, string) (core.Conversation, error)
	ListConversations(context.Context, string, int, int) ([]core.Conversation, int, error)
	GetConversation(context.Context, string, string) (core.Conversation, error)
	UpdateConversation(context.Context, string, string, string, string) (core.Conversation, error)
	DeleteConversation(context.Context, string, string) error
	Messages(context.Context, string, string, int, int) ([]core.Message, error)
	UsageSummary(context.Context, string, time.Time) (core.UsageSummary, error)
	Stream(context.Context, string, core.ChatRequest, io.Writer) error
	ProviderCapability(context.Context, string, string) (core.CapabilityReport, bool)
	TestProviderCapabilities(context.Context, string, string) (core.CapabilityReport, error)
	ProviderCapabilityOverride(context.Context, string, string) (core.ProviderCapabilityOverride, bool)
	CreateProviderCapabilityOverride(context.Context, string, string, bool, string, string, time.Duration) (core.ProviderCapabilityOverride, error)
	DeleteProviderCapabilityOverride(context.Context, string, string) error
}

type ProviderRegistry interface {
	List(context.Context) []core.ProviderPublic
	Save(context.Context, string, core.ProviderInput) (core.ProviderPublic, error)
	Delete(context.Context, string) error
	Test(context.Context, string) error
}

type HostAccess interface {
	AuthorizeHost(hosts.User, string) (hosts.Host, error)
}

type Service struct {
	engine    Engine
	providers ProviderRegistry
	access    HostAccess
	audit     audit.Recorder
}

func NewService(engine Engine, providers ProviderRegistry, access HostAccess, auditors ...audit.Recorder) *Service {
	service := &Service{engine: engine, providers: providers, access: access}
	if len(auditors) > 0 {
		service.audit = auditors[0]
	}
	return service
}

func (s *Service) Providers(ctx context.Context) ([]core.Provider, []core.ProviderPublic, error) {
	if s == nil || s.engine == nil {
		return nil, nil, core.ErrUnavailable
	}
	var managed []core.ProviderPublic
	if s.providers != nil {
		managed = s.providers.List(ctx)
	}
	return s.engine.Providers(), managed, nil
}

func (s *Service) authorizeHost(actor hosts.User, hostID string) error {
	if strings.TrimSpace(hostID) == "" {
		return nil
	}
	if s == nil || s.access == nil {
		return core.ErrUnavailable
	}
	_, err := s.access.AuthorizeHost(actor, hostID)
	return err
}

func (s *Service) CreateConversation(ctx context.Context, actor hosts.User, title, hostID string) (core.Conversation, error) {
	if s == nil || s.engine == nil {
		return core.Conversation{}, core.ErrUnavailable
	}
	if err := s.authorizeHost(actor, hostID); err != nil {
		return core.Conversation{}, err
	}
	return s.engine.CreateConversation(ctx, actor.ID, title, hostID)
}

func (s *Service) ListConversations(ctx context.Context, actor hosts.User, limit, offset int) ([]core.Conversation, int, error) {
	if s == nil || s.engine == nil {
		return nil, 0, core.ErrUnavailable
	}
	return s.engine.ListConversations(ctx, actor.ID, limit, offset)
}

func (s *Service) GetConversation(ctx context.Context, actor hosts.User, id string) (core.Conversation, []core.Message, error) {
	if s == nil || s.engine == nil {
		return core.Conversation{}, nil, core.ErrUnavailable
	}
	conversation, err := s.engine.GetConversation(ctx, actor.ID, id)
	if err != nil {
		return core.Conversation{}, nil, err
	}
	messages, err := s.engine.Messages(ctx, actor.ID, id, 100, 0)
	if err != nil {
		return core.Conversation{}, nil, err
	}
	return conversation, messages, nil
}

func (s *Service) Chat(ctx context.Context, actor hosts.User, input core.ChatRequest, output io.Writer) error {
	if s == nil || s.engine == nil {
		return core.ErrUnavailable
	}
	if err := s.authorizeHost(actor, input.HostID); err != nil {
		return err
	}
	input.UserID, input.UserRole = actor.ID, actor.Role
	return s.engine.Stream(ctx, actor.ID, input, output)
}

func (s *Service) Capability(ctx context.Context, providerID, model string) (core.CapabilityReport, bool, error) {
	if s == nil || s.engine == nil {
		return core.CapabilityReport{}, false, core.ErrUnavailable
	}
	report, known := s.engine.ProviderCapability(ctx, providerID, model)
	return report, known, nil
}

func (s *Service) TestCapabilities(ctx context.Context, providerID, model string) (core.CapabilityReport, error) {
	if s == nil || s.engine == nil {
		return core.CapabilityReport{}, core.ErrUnavailable
	}
	return s.engine.TestProviderCapabilities(ctx, providerID, model)
}

func (s *Service) SaveProvider(ctx context.Context, actor hosts.User, id string, input core.ProviderInput) (core.ProviderPublic, error) {
	if actor.Role != "admin" || s == nil || s.providers == nil {
		return core.ProviderPublic{}, core.ErrProviderUnavailable
	}
	return s.providers.Save(ctx, id, input)
}

func (s *Service) DeleteProvider(ctx context.Context, actor hosts.User, id string) error {
	if actor.Role != "admin" || s == nil || s.providers == nil {
		return core.ErrProviderUnavailable
	}
	return s.providers.Delete(ctx, id)
}

func (s *Service) ProviderCapabilityOverride(ctx context.Context, actor hosts.User, providerID, model string) (core.ProviderCapabilityOverride, bool, error) {
	if actor.Role != "admin" || s == nil || s.engine == nil {
		return core.ProviderCapabilityOverride{}, false, core.ErrProviderUnavailable
	}
	item, ok := s.engine.ProviderCapabilityOverride(ctx, providerID, model)
	return item, ok, nil
}

func (s *Service) CreateProviderCapabilityOverride(ctx context.Context, actor hosts.User, providerID, model string, supportsTools bool, reason string, ttl time.Duration) (core.ProviderCapabilityOverride, error) {
	if actor.Role != "admin" || s == nil || s.engine == nil {
		return core.ProviderCapabilityOverride{}, core.ErrProviderUnavailable
	}
	return s.engine.CreateProviderCapabilityOverride(ctx, providerID, model, supportsTools, reason, actor.ID, ttl)
}

func (s *Service) DeleteProviderCapabilityOverride(ctx context.Context, actor hosts.User, providerID, model string) error {
	if actor.Role != "admin" || s == nil || s.engine == nil {
		return core.ErrProviderUnavailable
	}
	return s.engine.DeleteProviderCapabilityOverride(ctx, providerID, model)
}
