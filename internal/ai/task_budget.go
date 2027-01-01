package ai

import (
	"context"
	"database/sql"
	"errors"
	"math"
	"strings"
)

// A task's own budget (DA11): a token and/or cost ceiling on one
// conversation. At 80% the transcript says so; at the ceiling the turn stops
// before its next model call and waits: the person raises the budget and
// says "continue". Cost comes from the prices in the usage settings, so a
// cost ceiling only counts models that have a price.

var taskBudgetTables = []string{
	`CREATE TABLE IF NOT EXISTS ai_conversation_budgets (conversation_id TEXT PRIMARY KEY, user_id TEXT NOT NULL, max_tokens INTEGER NOT NULL DEFAULT 0, max_cost REAL NOT NULL DEFAULT 0, updated_at TEXT NOT NULL)`,
}

func init() { extensionTables = append(extensionTables, taskBudgetTables...) }

// TaskBudgetTool is the transcript entry of a budget warning or stop.
const TaskBudgetTool = "task_budget"

// taskBudgetWarn is the share of the budget that brings the warning.
const taskBudgetWarn = 0.8

// TaskBudget is a conversation's ceiling; zero means none of that kind.
type TaskBudget struct {
	MaxTokens int64   `json:"maxTokens"`
	MaxCost   float64 `json:"maxCost"`
}

// TaskSpend is what a conversation used against its budget.
type TaskSpend struct {
	TaskBudget
	Tokens   int64   `json:"tokens"`
	Cost     float64 `json:"cost"`
	Currency string  `json:"currency,omitempty"`
	// Unpriced counts the models used that have no price, so Cost is partial.
	Unpriced int `json:"unpriced,omitempty"`
}

var ErrTaskBudgetInvalid = errorText("预算需要是 0（不限）或正数：Token 不超过 1000 亿，费用不超过 100 万")

// ConversationBudget is the person's budget for one of their conversations.
func (s *Service) ConversationBudget(ctx context.Context, userID, conversationID string) (TaskBudget, error) {
	if !s.extensions() {
		return TaskBudget{}, ErrUnavailable
	}
	var budget TaskBudget
	err := s.db.QueryRowContext(ctx, `SELECT max_tokens, max_cost FROM ai_conversation_budgets WHERE conversation_id=? AND user_id=?`, conversationID, userID).Scan(&budget.MaxTokens, &budget.MaxCost)
	if errors.Is(err, sql.ErrNoRows) {
		return TaskBudget{}, nil
	}
	return budget, err
}

// SetConversationBudget saves (or, all zero, clears) a conversation's budget.
func (s *Service) SetConversationBudget(ctx context.Context, userID, conversationID string, budget TaskBudget) (TaskBudget, error) {
	if !s.extensions() {
		return TaskBudget{}, ErrUnavailable
	}
	if budget.MaxTokens < 0 || budget.MaxTokens > 100_000_000_000 || budget.MaxCost < 0 || budget.MaxCost > 1_000_000 || math.IsNaN(budget.MaxCost) {
		return TaskBudget{}, ErrTaskBudgetInvalid
	}
	if _, err := getConversation(ctx, s.db, userID, conversationID); errors.Is(err, sql.ErrNoRows) {
		return TaskBudget{}, ErrNotFound
	} else if err != nil {
		return TaskBudget{}, err
	}
	budget.MaxCost = math.Round(budget.MaxCost*10000) / 10000
	if budget.MaxTokens == 0 && budget.MaxCost == 0 {
		_, err := s.db.ExecContext(ctx, `DELETE FROM ai_conversation_budgets WHERE conversation_id=? AND user_id=?`, conversationID, userID)
		return TaskBudget{}, err
	}
	now := formatTime(s.cfg.Now().UTC())
	result, err := s.db.ExecContext(ctx, `UPDATE ai_conversation_budgets SET max_tokens=?, max_cost=?, updated_at=? WHERE conversation_id=? AND user_id=?`, budget.MaxTokens, budget.MaxCost, now, conversationID, userID)
	if err != nil {
		return TaskBudget{}, err
	}
	if changed, _ := result.RowsAffected(); changed == 0 {
		if _, err := s.db.ExecContext(ctx, `INSERT INTO ai_conversation_budgets (conversation_id, user_id, max_tokens, max_cost, updated_at) VALUES (?, ?, ?, ?, ?)`, conversationID, userID, budget.MaxTokens, budget.MaxCost, now); err != nil {
			return TaskBudget{}, err
		}
	}
	return budget, nil
}

// ConversationSpend is a conversation's budget and what it used so far.
func (s *Service) ConversationSpend(ctx context.Context, userID, conversationID string) (TaskSpend, error) {
	budget, err := s.ConversationBudget(ctx, userID, conversationID)
	if err != nil {
		return TaskSpend{}, err
	}
	return s.conversationSpend(ctx, userID, conversationID, budget, s.Budget(ctx))
}

func (s *Service) conversationSpend(ctx context.Context, userID, conversationID string, budget TaskBudget, settings Budget) (TaskSpend, error) {
	usage, err := s.conversationUsage(ctx, userID, conversationID, settings.Prices, false)
	if err != nil {
		return TaskSpend{}, err
	}
	spend := TaskSpend{TaskBudget: budget, Currency: settings.Currency}
	for _, item := range usage {
		spend.Tokens += item.Tokens
		if item.Cost != nil {
			spend.Cost += *item.Cost
		} else if item.Tokens > 0 {
			spend.Unpriced++
		}
	}
	return spend, nil
}

// budgetGuard watches one turn against its conversation's budget.
type budgetGuard struct {
	spend  TaskSpend
	prices []ModelPrice
	price  ModelPrice
	priced bool
	warned bool
}

// taskBudgetGuard is the guard of a person's chat turn, nil when the
// conversation has no budget (sub-agents and headless runs have their own
// token caps).
func (s *Service) taskBudgetGuard(ctx context.Context, userID string, input ChatRequest, providerID, model string) (*budgetGuard, error) {
	if input.SubAgent != nil || input.Headless || strings.TrimSpace(input.ConversationID) == "" || !s.extensions() {
		return nil, nil
	}
	budget, err := s.ConversationBudget(ctx, userID, input.ConversationID)
	if err != nil || (budget.MaxTokens == 0 && budget.MaxCost == 0) {
		return nil, err
	}
	var settings Budget
	if err := s.Setting(ctx, "budget", &settings); err != nil {
		return nil, err
	}
	spend, err := s.conversationSpend(ctx, userID, input.ConversationID, budget, settings)
	if err != nil {
		return nil, err
	}
	guard := &budgetGuard{spend: spend, prices: settings.Prices}
	guard.price, guard.priced = priceFor(guard.prices, providerID, model)
	return guard, nil
}

// now is the spend so far, this turn's tokens included.
func (g *budgetGuard) now(meter *usageMeter) TaskSpend {
	if meter == nil {
		if g != nil {
			return g.spend
		}
		return TaskSpend{}
	}
	meter.mu.Lock()
	defer meter.mu.Unlock()
	return g.nowLocked(meter)
}

func (g *budgetGuard) nowLocked(meter *usageMeter) TaskSpend {
	var spend TaskSpend
	if g != nil {
		spend = g.spend
	}
	for _, part := range meter.previous {
		spend.Tokens += part.total
		if g != nil {
			if price, ok := priceFor(g.prices, part.providerID, part.model); ok {
				spend.Cost += cacheCost(price, part.prompt, part.completion, part.cached, part.written)
				continue
			}
		}
		spend.Unpriced++
	}
	prompt, completion, total, _ := meter.activeTotalsLocked()
	spend.Tokens += total + meter.delegated.Tokens
	spend.Cost += meter.delegated.Cost
	spend.Unpriced += meter.delegated.Unpriced
	if g != nil && g.priced {
		if prompt == 0 && completion == 0 {
			prompt = total
		}
		spend.Cost += cacheCost(g.price, prompt, completion, meter.cached, meter.written)
	} else if total > 0 {
		spend.Unpriced++
	}
	return spend
}

// share is the largest used share of the ceilings set.
func (spend TaskSpend) share() float64 {
	share := 0.0
	if spend.MaxTokens > 0 {
		share = float64(spend.Tokens) / float64(spend.MaxTokens)
	}
	if spend.MaxCost > 0 {
		share = max(share, spend.Cost/spend.MaxCost)
	}
	return share
}

// check says whether to warn (once a turn) or to stop, with the numbers.
func (g *budgetGuard) check(meter *usageMeter) (warn, stop bool, spend TaskSpend) {
	if g == nil {
		return false, false, TaskSpend{}
	}
	spend = g.now(meter)
	share := spend.share()
	if share >= 1 {
		return false, true, spend
	}
	if share >= taskBudgetWarn && !g.warned {
		g.warned = true
		return true, false, spend
	}
	return false, false, spend
}

// budgetEntry is what the transcript card shows.
func budgetEntry(level string, spend TaskSpend) map[string]any {
	entry := map[string]any{"level": level, "tokens": spend.Tokens, "maxTokens": spend.MaxTokens, "percent": int(math.Floor(spend.share() * 100))}
	if spend.MaxCost > 0 {
		entry["cost"] = math.Round(spend.Cost*10000) / 10000
		entry["maxCost"] = spend.MaxCost
		entry["currency"] = spend.Currency
		if spend.Unpriced > 0 {
			entry["unpriced"] = spend.Unpriced
		}
	}
	return entry
}

// budgetStopText ends a turn stopped by the budget.
const budgetStopText = "\n\n（这个任务已用到设定的预算上限，先停在这里。提高预算后回复“继续”会从这里接着做。）"
