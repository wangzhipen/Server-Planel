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
	Get(context.Context, string) (core.ProviderPublic, bool)
	Save(context.Context, string, core.ProviderInput) (core.ProviderPublic, error)
	Delete(context.Context, string) error
	Test(context.Context, string) error
}

type MemoryEngine interface {
	ListMemory(context.Context, string, string, int) ([]core.MemoryEntry, error)
	DeleteMemory(context.Context, string, string) error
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

func (s *Service) authorizeHostLevel(actor hosts.User, hostID string, need hosts.Level) error {
	if err := s.authorizeHost(actor, hostID); err != nil {
		return err
	}
	if strings.TrimSpace(hostID) == "" {
		return nil
	}
	return hosts.RequireLevel(s.access, actor, hostID, need)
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

type conversationSearcher interface {
	SearchConversations(ctx context.Context, userID, query string, limit int) ([]core.Conversation, error)
}

// SearchConversations finds the actor's conversations by title or text.
func (s *Service) SearchConversations(ctx context.Context, actor hosts.User, query string, limit int) ([]core.Conversation, error) {
	engine, ok := s.engine.(conversationSearcher)
	if s == nil || !ok {
		return nil, core.ErrUnavailable
	}
	return engine.SearchConversations(ctx, actor.ID, query, limit)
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
	// The newest rows: a reopened long conversation shows (and the browser
	// sends the model) its latest turns, not its first hundred rows.
	messages, err := s.engine.Messages(ctx, actor.ID, id, 200, core.LatestMessages)
	if err != nil {
		return core.Conversation{}, nil, err
	}
	return conversation, messages, nil
}

func (s *Service) UpdateConversation(ctx context.Context, actor hosts.User, id, title, hostID string) (core.Conversation, error) {
	if s == nil || s.engine == nil {
		return core.Conversation{}, core.ErrUnavailable
	}
	if err := s.authorizeHost(actor, hostID); err != nil {
		return core.Conversation{}, err
	}
	return s.engine.UpdateConversation(ctx, actor.ID, id, title, hostID)
}

func (s *Service) DeleteConversation(ctx context.Context, actor hosts.User, id string) error {
	if s == nil || s.engine == nil {
		return core.ErrUnavailable
	}
	return s.engine.DeleteConversation(ctx, actor.ID, id)
}

// compressionEngine is the engine's context compression, when it has one.
type compressionEngine interface {
	ConversationCompression(context.Context, string, string) (core.CompressionStats, error)
	CompressConversation(context.Context, string, string, string, string) (core.CompressionStats, error)
}

// ConversationCompression reports how much history compression has replaced
// in one of the actor's conversations; compress=true summarizes it now.
func (s *Service) ConversationCompression(ctx context.Context, actor hosts.User, id string, compress bool, providerID, model string) (core.CompressionStats, error) {
	engine, ok := s.engine.(compressionEngine)
	if s == nil || !ok {
		return core.CompressionStats{}, core.ErrUnavailable
	}
	if compress {
		return engine.CompressConversation(ctx, actor.ID, id, providerID, model)
	}
	return engine.ConversationCompression(ctx, actor.ID, id)
}

// reasoningTranslator is the engine's reasoning translation, when it has one.
type reasoningTranslator interface {
	TranslateReasoning(context.Context, string, string, string, string) (string, error)
}

// TranslateReasoning puts a model's reasoning into Simplified Chinese.
func (s *Service) TranslateReasoning(ctx context.Context, actor hosts.User, providerID, model, text string) (string, error) {
	if s == nil {
		return "", core.ErrUnavailable
	}
	engine, ok := s.engine.(reasoningTranslator)
	if !ok {
		return "", core.ErrUnavailable
	}
	return engine.TranslateReasoning(ctx, actor.ID, providerID, model, text)
}

type codeCompleter interface {
	CompleteCode(context.Context, string, string, string, string, string) (string, error)
}

// CompleteCode is the code editor's inline suggestion at the cursor.
func (s *Service) CompleteCode(ctx context.Context, actor hosts.User, path, language, before, after string) (string, error) {
	if s == nil {
		return "", core.ErrUnavailable
	}
	engine, ok := s.engine.(codeCompleter)
	if !ok {
		return "", core.ErrUnavailable
	}
	return engine.CompleteCode(ctx, actor.ID, path, language, before, after)
}

func (s *Service) ListMemory(ctx context.Context, actor hosts.User, hostID string, limit int) ([]core.MemoryEntry, error) {
	if s == nil || s.engine == nil {
		return nil, core.ErrUnavailable
	}
	if err := s.authorizeHost(actor, hostID); err != nil {
		return nil, err
	}
	engine, ok := s.engine.(MemoryEngine)
	if !ok {
		return []core.MemoryEntry{}, nil
	}
	return engine.ListMemory(ctx, actor.ID, hostID, limit)
}

func (s *Service) DeleteMemory(ctx context.Context, actor hosts.User, id string) error {
	if s == nil || s.engine == nil {
		return core.ErrUnavailable
	}
	engine, ok := s.engine.(MemoryEngine)
	if !ok {
		return core.ErrUnavailable
	}
	err := engine.DeleteMemory(ctx, actor.ID, id)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(ctx, s.audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "ai.memory.delete", Target: id, Outcome: outcome, Message: "AI memory deletion"})
	return err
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

func (s *Service) TestCapabilitiesForActor(ctx context.Context, actor hosts.User, providerID, model string) (core.CapabilityReport, error) {
	if actor.Role != "admin" {
		return core.CapabilityReport{}, core.ErrProviderUnavailable
	}
	report, err := s.TestCapabilities(core.WithProbeActor(ctx, actor.ID), providerID, model)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	s.recordProviderAudit(ctx, actor, "provider.test", providerID, outcome, "AI provider capability probe")
	return report, err
}

func (s *Service) SaveProvider(ctx context.Context, actor hosts.User, id string, input core.ProviderInput) (core.ProviderPublic, error) {
	if actor.Role != "admin" || s == nil || s.providers == nil {
		return core.ProviderPublic{}, core.ErrProviderUnavailable
	}
	previous, existed := s.providers.Get(ctx, id)
	provider, err := s.providers.Save(ctx, id, input)
	if err != nil {
		return core.ProviderPublic{}, err
	}
	action := "provider.update"
	if !existed {
		action = "provider.create"
	} else if previous.Enabled != provider.Enabled {
		if provider.Enabled {
			action = "provider.enable"
		} else {
			action = "provider.disable"
		}
	}
	s.recordProviderAudit(ctx, actor, action, provider.ID, "success", "AI provider registry updated")
	return provider, nil
}

func (s *Service) DeleteProvider(ctx context.Context, actor hosts.User, id string) error {
	if actor.Role != "admin" || s == nil || s.providers == nil {
		return core.ErrProviderUnavailable
	}
	if err := s.providers.Delete(ctx, id); err != nil {
		return err
	}
	s.recordProviderAudit(ctx, actor, "provider.delete", id, "success", "AI provider deleted")
	return nil
}

// modelTester probes a named model of a provider, not only its stored one.
type modelTester interface {
	TestModel(context.Context, string, string) error
}

func (s *Service) TestProvider(ctx context.Context, actor hosts.User, id string, model ...string) error {
	if actor.Role != "admin" || s == nil || s.providers == nil {
		return core.ErrProviderUnavailable
	}
	var err error
	if tester, ok := s.providers.(modelTester); ok && len(model) > 0 && strings.TrimSpace(model[0]) != "" {
		err = tester.TestModel(ctx, id, strings.TrimSpace(model[0]))
	} else {
		err = s.providers.Test(ctx, id)
	}
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	s.recordProviderAudit(ctx, actor, "provider.test", id, outcome, "AI provider connection test")
	// What the model can do (tools, pictures) is probed after a good test, so
	// a model that cannot see images is known before a picture is sent to it.
	if err == nil && s.engine != nil {
		probed := ""
		if len(model) > 0 {
			probed = strings.TrimSpace(model[0])
		}
		go func() {
			probeCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
			defer cancel()
			_, _ = s.engine.TestProviderCapabilities(core.WithProbeActor(probeCtx, actor.ID), id, probed)
		}()
	}
	return err
}

func (s *Service) recordProviderAudit(ctx context.Context, actor hosts.User, action, target, outcome, message string) {
	audit.RecordBestEffort(ctx, s.audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: action, Target: target, Outcome: outcome, Message: message})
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

// AgentEngine is implemented by the core AI engine: confirmed panel actions,
// provider model discovery and user-authored memory.
type AgentEngine interface {
	ConfirmAction(context.Context, string, string, string) (map[string]any, error)
	RejectAction(string, string)
	ProviderModels(context.Context, string) ([]string, error)
	SaveMemory(context.Context, string, string, string, string) (core.MemoryEntry, error)
}

func (s *Service) agentEngine() (AgentEngine, error) {
	if s == nil || s.engine == nil {
		return nil, core.ErrUnavailable
	}
	engine, ok := s.engine.(AgentEngine)
	if !ok {
		return nil, core.ErrUnavailable
	}
	return engine, nil
}

func (s *Service) ConfirmAction(ctx context.Context, actor hosts.User, token string) (map[string]any, error) {
	engine, err := s.agentEngine()
	if err != nil {
		return nil, err
	}
	result, err := engine.ConfirmAction(ctx, actor.ID, actor.Role, token)
	outcome := "success"
	if err != nil || result["status"] != "success" {
		outcome = "failed"
	}
	target, _ := result["tool"].(string)
	hostID, _ := result["hostId"].(string)
	audit.RecordBestEffort(ctx, s.audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "ai.action.confirm", HostID: hostID, Target: target, Outcome: outcome, Message: "AI action confirmed by user"})
	return result, err
}

func (s *Service) RejectAction(actor hosts.User, token string) error {
	engine, err := s.agentEngine()
	if err != nil {
		return err
	}
	engine.RejectAction(actor.ID, token)
	return nil
}

// PrepareRetryAction creates a fresh confirmation card containing only the
// unfinished steps from a partially-failed batch or plan.
func (s *Service) PrepareRetryAction(ctx context.Context, actor hosts.User, conversationID, hostID, title string, steps []any) (string, map[string]any, error) {
	if s == nil || s.engine == nil {
		return "", nil, core.ErrUnavailable
	}
	if actor.Role != "admin" || strings.TrimSpace(actor.ID) == "" {
		return "", nil, core.ErrActionDenied
	}
	preparer, ok := s.engine.(interface {
		PrepareRetryAction(context.Context, string, string, string, string, string, []any) (string, map[string]any, error)
	})
	if !ok {
		return "", nil, core.ErrUnavailable
	}
	toolName, card, err := preparer.PrepareRetryAction(ctx, actor.ID, actor.Role, conversationID, hostID, title, steps)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	audit.RecordBestEffort(ctx, s.audit, audit.Event{UserID: actor.ID, Role: actor.Role, Action: "ai.action.retry", HostID: hostID, Target: toolName, Outcome: outcome, Message: "AI retry confirmation prepared for remaining steps"})
	return toolName, card, err
}

func (s *Service) ProviderModels(ctx context.Context, providerID string) ([]string, error) {
	engine, err := s.agentEngine()
	if err != nil {
		return nil, err
	}
	return engine.ProviderModels(ctx, providerID)
}

func (s *Service) SaveMemory(ctx context.Context, actor hosts.User, hostID, key, content string) (core.MemoryEntry, error) {
	engine, err := s.agentEngine()
	if err != nil {
		return core.MemoryEntry{}, err
	}
	if err := s.authorizeHost(actor, hostID); err != nil {
		return core.MemoryEntry{}, err
	}
	return engine.SaveMemory(ctx, actor.ID, hostID, key, content)
}

// PatchConversation authorizes the new host before changing a conversation.
func (s *Service) PatchConversation(ctx context.Context, actor hosts.User, id, title string, hostID *string) (core.Conversation, error) {
	if s == nil || s.engine == nil {
		return core.Conversation{}, core.ErrUnavailable
	}
	if hostID == nil {
		return s.UpdateConversation(ctx, actor, id, title, "")
	}
	label := "全部主机"
	if strings.TrimSpace(*hostID) != "" {
		if s.access == nil {
			return core.Conversation{}, core.ErrUnavailable
		}
		host, err := s.access.AuthorizeHost(actor, strings.TrimSpace(*hostID))
		if err != nil {
			return core.Conversation{}, err
		}
		label = host.Name
	}
	patcher, ok := s.engine.(interface {
		PatchConversation(context.Context, string, string, string, *string, string) (core.Conversation, error)
	})
	if !ok {
		return core.Conversation{}, core.ErrUnavailable
	}
	return patcher.PatchConversation(ctx, actor.ID, id, title, hostID, label)
}

type ReasoningEngine interface {
	ReasoningCapability(context.Context, string, string) (core.ReasoningCapability, error)
	TestReasoningCapabilities(context.Context, string, string, string) (core.ReasoningCapability, error)
}

func (s *Service) ReasoningCapability(ctx context.Context, provider, model string) (core.ReasoningCapability, error) {
	if s == nil {
		return core.ReasoningCapability{}, core.ErrUnavailable
	}
	engine, ok := s.engine.(ReasoningEngine)
	if !ok {
		return core.ReasoningCapability{}, core.ErrUnavailable
	}
	return engine.ReasoningCapability(ctx, provider, model)
}
func (s *Service) TestReasoningCapabilities(ctx context.Context, actor hosts.User, provider, model string) (core.ReasoningCapability, error) {
	if actor.Role != "admin" {
		return core.ReasoningCapability{}, hosts.ErrDenied
	}
	if s == nil {
		return core.ReasoningCapability{}, core.ErrUnavailable
	}
	engine, ok := s.engine.(ReasoningEngine)
	if !ok {
		return core.ReasoningCapability{}, core.ErrUnavailable
	}
	report, err := engine.TestReasoningCapabilities(ctx, provider, model, actor.ID)
	outcome := "success"
	if err != nil {
		outcome = "failed"
	}
	s.recordProviderAudit(ctx, actor, "provider.reasoning.test", provider, outcome, "AI reasoning parameter capability probe")
	return report, err
}

// feedbackEngine is the engine's answer ratings, when it has them.
type feedbackEngine interface {
	SetAnswerFeedback(ctx context.Context, userID, conversationID, messageID, requestID, rating, note string) (core.AnswerFeedback, error)
	ConversationFeedback(ctx context.Context, userID, conversationID string) (map[string]string, error)
	AnswerFeedbackStats(ctx context.Context, userID string, since time.Time) (core.FeedbackStats, error)
}

// RateAnswer marks one of the actor's answers helpful ("up") or not ("down");
// an empty rating takes it back.
func (s *Service) RateAnswer(ctx context.Context, actor hosts.User, conversationID, messageID, requestID, rating, note string) (core.AnswerFeedback, error) {
	engine, ok := s.engine.(feedbackEngine)
	if s == nil || !ok {
		return core.AnswerFeedback{}, core.ErrUnavailable
	}
	return engine.SetAnswerFeedback(ctx, actor.ID, conversationID, messageID, requestID, rating, note)
}

// usageEngine is the engine's per-model usage, when it has it.
type usageEngine interface {
	ConversationUsage(ctx context.Context, userID, conversationID string) ([]core.ModelUsage, error)
}

// ConversationUsage is what each model spent on one of the actor's
// conversations, by purpose (plan A10).
func (s *Service) ConversationUsage(ctx context.Context, actor hosts.User, conversationID string) ([]core.ModelUsage, error) {
	engine, ok := s.engine.(usageEngine)
	if s == nil || !ok {
		return []core.ModelUsage{}, nil
	}
	return engine.ConversationUsage(ctx, actor.ID, conversationID)
}

// AnswerRatings is the actor's ratings in one conversation, by message.
func (s *Service) AnswerRatings(ctx context.Context, actor hosts.User, conversationID string) (map[string]string, error) {
	engine, ok := s.engine.(feedbackEngine)
	if s == nil || !ok {
		return map[string]string{}, nil
	}
	return engine.ConversationFeedback(ctx, actor.ID, conversationID)
}

// AnswerRatingStats sums the actor's ratings over the last days.
func (s *Service) AnswerRatingStats(ctx context.Context, actor hosts.User, days int) (core.FeedbackStats, error) {
	engine, ok := s.engine.(feedbackEngine)
	if s == nil || !ok {
		return core.FeedbackStats{Models: []core.ModelFeedback{}, Recent: []core.AnswerFeedback{}}, nil
	}
	if days <= 0 || days > 365 {
		days = 30
	}
	return engine.AnswerFeedbackStats(ctx, actor.ID, time.Now().AddDate(0, 0, -days))
}
