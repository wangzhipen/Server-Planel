package ai

import (
	"context"
	"database/sql"
	"strings"
	"time"
)

// PurposeEval marks the calls of a model evaluation (plan A8).
const PurposeEval = "eval"

// EvalSandbox is a copy of the service for evaluating a model (plan A8). It
// reaches the same providers with the same keys, but keeps its conversations,
// waiting changes, settings and usage in db (an in-memory database of its
// own), and has no panel tools, MCP servers, page context, hooks or
// notifications: the evaluation gives it replayed tools instead.
func (s *Service) EvalSandbox(db *sql.DB) *Service {
	cfg := s.cfg
	cfg.ResolveUser, cfg.Context, cfg.Trace, cfg.Metric = nil, nil, nil, nil
	sandbox := NewService(db, cfg)
	sandbox.store = s.store
	return sandbox
}

// EvalBudget is nil when the panel's monthly AI budget leaves room for an
// evaluation.
func (s *Service) EvalBudget(ctx context.Context) error {
	return s.checkBudget(ctx)
}

// RecordEvalUsage counts what one evaluation spent in the panel's usage, so
// it shows in the usage table and the monthly budget.
func (s *Service) RecordEvalUsage(ctx context.Context, userID, providerID, model string, tokens int64, ok bool) error {
	if s == nil || s.db == nil || strings.TrimSpace(userID) == "" {
		return ErrUnavailable
	}
	if providerID == "" {
		providerID = s.cfg.ProviderID
	}
	record := usageRecord{UserID: userID, ProviderID: providerID, Model: model, Success: ok, Purpose: PurposeEval, CreatedAt: s.cfg.Now().UTC()}
	if tokens > 0 {
		record.TotalTokens = sqlInt64(tokens)
	}
	return recordUsage(ctx, s.db, record)
}

// UsageSince is the tokens a user's calls spent since from.
func (s *Service) UsageSince(ctx context.Context, userID string, from time.Time) (int64, error) {
	if err := s.ready(); err != nil {
		return 0, err
	}
	summary, err := usageSummary(ctx, s.db, userID, from)
	return summary.KnownTokens, err
}

// ProviderModel is the model a provider answers with when none is named.
func (s *Service) ProviderModel(ctx context.Context, providerID string) (string, error) {
	_, key, model, _, err := s.resolveProvider(ctx, providerID)
	if err != nil || strings.TrimSpace(key) == "" {
		return "", ErrProviderUnavailable
	}
	return model, nil
}
