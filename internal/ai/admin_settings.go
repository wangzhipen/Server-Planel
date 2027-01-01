package ai

import (
	"context"
	"database/sql"
	"errors"
	"strings"
	"sync/atomic"
	"time"
)

// toolRounds is the configurable bound of one agentic turn; zero means the
// built-in default.
var toolRounds atomic.Int32

// SetToolRounds changes how many tool rounds one reply may take (1-20).
func SetToolRounds(n int) {
	if n < 1 || n > 20 {
		n = 0
	}
	toolRounds.Store(int32(n))
}

var maxRuns atomic.Int32

// SetMaxRuns changes how many conversations one user may run at once (1-8;
// anything else is the default).
func SetMaxRuns(n int) {
	if n < 1 || n > runMaxPerUserCeiling {
		n = 0
	}
	maxRuns.Store(int32(n))
}

// MaxRuns is how many conversations one user may run at once.
func MaxRuns() int {
	if n := int(maxRuns.Load()); n > 0 {
		return n
	}
	return runMaxPerUser
}

// ToolRounds returns the active bound.
func ToolRounds() int {
	if n := int(toolRounds.Load()); n > 0 {
		return n
	}
	return maxToolRounds
}

// What a model call was for (plan A10). Light work (summaries, wizard drafts)
// can go to a cheaper model; the rest stays on the conversation's model.
const (
	PurposeChat    = "chat"
	PurposeTask    = "task"
	PurposeFanout  = "fanout"
	PurposeSummary = "summary"
	PurposeDraft   = "draft"
	PurposeCase    = "case"
	PurposeProbe   = "probe"
)

// turnPurpose is what a chat turn is for: automation, a fan-out sub-task, or chat.
func turnPurpose(input ChatRequest) string {
	switch {
	case input.SubAgent != nil:
		return PurposeAgent
	case input.Headless && input.ContextType == "ai-fanout":
		return PurposeFanout
	case input.Headless:
		return PurposeTask
	}
	return PurposeChat
}

type lightChoice struct{ provider, model string }

var lightModel atomic.Pointer[lightChoice]

// SetLightModel sets the model light work goes to; both empty turns it off.
// An empty provider means the provider of the work in hand.
func SetLightModel(provider, model string) {
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	if provider == "" && model == "" {
		lightModel.Store(nil)
		return
	}
	lightModel.Store(&lightChoice{provider: provider, model: model})
}

var defaultModel atomic.Pointer[lightChoice]

// SetDefaultModel sets the provider and model that work naming no provider
// goes to (system settings → AI). Wizard drafts, terminal suggestions and
// other one-shot calls name none; without this they only saw the provider
// from the environment, which a panel set up in the UI does not have.
func SetDefaultModel(provider, model string) {
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	if provider == "" {
		defaultModel.Store(nil)
		return
	}
	defaultModel.Store(&lightChoice{provider: provider, model: model})
}

// DefaultModel is the provider and model set in system settings, if any.
func DefaultModel() (provider, model string) {
	if choice := defaultModel.Load(); choice != nil {
		return choice.provider, choice.model
	}
	return "", ""
}

// LightModel is the model set for light work, if any.
func LightModel() (provider, model string) {
	if choice := lightModel.Load(); choice != nil {
		return choice.provider, choice.model
	}
	return "", ""
}

var agentModel atomic.Pointer[lightChoice]

// SetAgentModel sets the model sub-agents that name none go to (DA11); both
// empty turns it off. An empty provider means the conversation's provider.
func SetAgentModel(provider, model string) {
	provider, model = strings.TrimSpace(provider), strings.TrimSpace(model)
	if provider == "" && model == "" {
		agentModel.Store(nil)
		return
	}
	agentModel.Store(&lightChoice{provider: provider, model: model})
}

// AgentModel is the model set for sub-agents, if any.
func AgentModel() (provider, model string) {
	if choice := agentModel.Load(); choice != nil {
		return choice.provider, choice.model
	}
	return "", ""
}

// agentTarget is the provider and model of a sub-agent that inherits: the
// sub-agent model when one is set and its provider answers, else the
// conversation's.
func (s *Service) agentTarget(ctx context.Context, providerID, model string) (string, string) {
	wantProvider, wantModel := AgentModel()
	if wantProvider == "" && wantModel == "" {
		return providerID, model
	}
	if wantProvider == "" {
		wantProvider = providerID
	}
	if _, key, fallback, _, err := s.resolveProvider(ctx, wantProvider); err == nil && strings.TrimSpace(key) != "" {
		if wantModel == "" {
			wantModel = fallback
		}
		return wantProvider, wantModel
	}
	return providerID, model
}

// lightTarget picks the provider and model for light work: the light model
// when one is set and its provider answers, else the ones given. The model
// returned is never empty when the provider has a default.
func (s *Service) lightTarget(ctx context.Context, providerID, model string) (string, string) {
	if providerID == "" {
		// Work naming no provider goes to the settings' default, so usage
		// is recorded against it rather than an empty provider.
		if wantProvider, wantModel := DefaultModel(); wantProvider != "" {
			if _, key, _, _, err := s.resolveProvider(ctx, wantProvider); err == nil && strings.TrimSpace(key) != "" {
				providerID = wantProvider
				if model == "" {
					model = wantModel
				}
			}
		}
	}
	if wantProvider, wantModel := LightModel(); wantProvider != "" || wantModel != "" {
		if wantProvider == "" {
			wantProvider = providerID
		}
		if _, key, fallback, _, err := s.resolveProvider(ctx, wantProvider); err == nil && strings.TrimSpace(key) != "" {
			if wantModel == "" {
				wantModel = fallback
			}
			return wantProvider, wantModel
		}
	}
	if model == "" {
		if _, _, fallback, _, err := s.resolveProvider(ctx, providerID); err == nil {
			model = fallback
		}
	}
	return providerID, model
}

// ModelUsage is one model's share of a conversation's calls, by purpose.
type ModelUsage struct {
	cached, written int64
	ProviderID      string `json:"providerId"`
	Model           string `json:"model"`
	Purpose         string `json:"purpose"`
	Requests        int    `json:"requests"`
	Tokens          int64  `json:"tokens"`
	// Cost is the estimated cost from the prices in the usage settings
	// (DA11); nil when the model has no price.
	Cost             *float64 `json:"cost,omitempty"`
	promptTokens     int64
	completionTokens int64
}

// ConversationUsage is what each model spent on one of the user's
// conversations, so a long task shows the strong and the light model apart.
func (s *Service) ConversationUsage(ctx context.Context, userID, conversationID string) ([]ModelUsage, error) {
	return s.conversationUsage(ctx, userID, conversationID, s.Budget(ctx).Prices, true)
}

// Only the display is limited to 50 groups. Budget enforcement counts every model.
func (s *Service) conversationUsage(ctx context.Context, userID, conversationID string, prices []ModelPrice, display bool) ([]ModelUsage, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	if _, err := getConversation(ctx, s.db, userID, conversationID); errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	} else if err != nil {
		return nil, err
	}
	limit := ""
	if display {
		limit = " LIMIT 50"
	}
	cacheCols := ",0,0"
	purpose := "'" + PurposeChat + "'"
	if usagePurposeReady.Load() {
		purpose = "purpose"
		cacheCols = ",SUM(cache_read_tokens),SUM(cache_write_tokens)"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT provider_id,model,`+purpose+`,COUNT(*),COALESCE(SUM(CASE WHEN total_tokens IS NULL THEN 0 ELSE total_tokens END),0),COALESCE(SUM(CASE WHEN COALESCE(prompt_tokens,0)=0 AND COALESCE(completion_tokens,0)=0 THEN total_tokens ELSE prompt_tokens END),0),COALESCE(SUM(CASE WHEN completion_tokens IS NULL THEN 0 ELSE completion_tokens END),0)`+cacheCols+` FROM ai_usage_records WHERE user_id=? AND conversation_id=? GROUP BY provider_id,model,`+purpose+` ORDER BY 5 DESC`+limit, userID, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []ModelUsage{}
	for rows.Next() {
		var item ModelUsage
		if err := rows.Scan(&item.ProviderID, &item.Model, &item.Purpose, &item.Requests, &item.Tokens, &item.promptTokens, &item.completionTokens, &item.cached, &item.written); err != nil {
			return nil, err
		}
		if price, ok := priceFor(prices, item.ProviderID, item.Model); ok {
			cost := cacheCost(price, item.promptTokens, item.completionTokens, item.cached, item.written)
			item.Cost = &cost
		}
		out = append(out, item)
	}
	return out, rows.Err()
}

// UsageBreakdown is assistant usage per provider and model.
type UsageBreakdown struct {
	ProviderID   string  `json:"providerId"`
	Model        string  `json:"model"`
	Purpose      string  `json:"purpose"`
	Requests     int     `json:"requests"`
	Failures     int     `json:"failures"`
	Tokens       int64   `json:"tokens"`
	AvgLatencyMS float64 `json:"avgLatencyMs"`
	Users        int     `json:"users"`
}

// UsageBreakdown aggregates every user's usage since from.
func (s *Service) UsageBreakdown(ctx context.Context, from time.Time) ([]UsageBreakdown, error) {
	if err := s.ready(); err != nil {
		return nil, err
	}
	purpose := "'" + PurposeChat + "'"
	if usagePurposeReady.Load() {
		purpose = "purpose"
	}
	rows, err := s.db.QueryContext(ctx, `SELECT provider_id,model,`+purpose+`,COUNT(*),COALESCE(SUM(CASE WHEN success=1 THEN 0 ELSE 1 END),0),COALESCE(SUM(CASE WHEN total_tokens IS NULL THEN 0 ELSE total_tokens END),0),COALESCE(AVG(latency_ms),0),COUNT(DISTINCT user_id) FROM ai_usage_records WHERE created_at>=? GROUP BY provider_id,model,`+purpose+` ORDER BY COUNT(*) DESC LIMIT 50`, formatTime(from))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageBreakdown{}
	for rows.Next() {
		var item UsageBreakdown
		if err := rows.Scan(&item.ProviderID, &item.Model, &item.Purpose, &item.Requests, &item.Failures, &item.Tokens, &item.AvgLatencyMS, &item.Users); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
