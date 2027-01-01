package ai

import (
	"context"
	"io"
	"strconv"
)

// Each child gets a slice of the remaining run and conversation budgets.
// This is admission control between model requests, not a provider billing
// guarantee. One in-flight response can use more than its assigned share.
type delegationShare struct {
	tokens int64
	cost   float64
	prices []ModelPrice
}

func (m *usageMeter) splitLocked(count int, ceiling int64) delegationShare {
	share := delegationShare{tokens: ceiling}
	if m == nil || count < 1 {
		return share
	}
	spend := m.guard.nowLocked(m)
	if m.tokenCap > 0 {
		_, _, used, _ := m.totalsLocked()
		share.tokens = min(share.tokens, (m.tokenCap-used-m.delegated.Tokens-m.reserved.Tokens)/int64(count))
	}
	if spend.MaxTokens > 0 {
		share.tokens = min(share.tokens, (spend.MaxTokens-spend.Tokens-m.reserved.Tokens)/int64(count))
	}
	if spend.MaxCost > 0 {
		remaining := spend.MaxCost - spend.Cost - m.reserved.Cost
		if remaining <= 1e-12 {
			return delegationShare{}
		}
		share.cost = remaining / float64(count)
	}
	if m.guard != nil {
		share.prices = m.guard.prices
	}
	if share.tokens <= 0 {
		return delegationShare{}
	}
	return share
}

// One lock covers both the balance check and the whole batch reservation.
// Concurrent agent_task and task_fanout calls may use the same parent.
func (m *usageMeter) reserveDelegation(count int, ceiling int64) delegationShare {
	if m == nil {
		return delegationShare{tokens: ceiling}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	share := m.splitLocked(count, ceiling)
	m.reserved.Tokens += share.tokens * int64(count)
	m.reserved.Cost += share.cost * float64(count)
	return share
}

func (share delegationShare) newMeter() *usageMeter {
	child := &usageMeter{tokenCap: share.tokens}
	if share.cost > 0 || len(share.prices) > 0 {
		child.guard = &budgetGuard{prices: share.prices, spend: TaskSpend{TaskBudget: TaskBudget{MaxCost: share.cost}}}
	}
	return child
}

// settle is called once per row, including denied hosts and early stops.
// A runner that reports only a total can still be debited for its tokens.
func (m *usageMeter) settle(share delegationShare, child *usageMeter, tokens int64) {
	if m == nil {
		return
	}
	var spent TaskSpend
	if child != nil {
		spent = child.guard.now(child)
		if tokens > spent.Tokens {
			if g := child.guard; g != nil && g.priced {
				spent.Cost += tokenCost(g.price, tokens-spent.Tokens, 0)
			} else if spent.Tokens == 0 {
				spent.Unpriced++
			}
		}
	}
	spent.Tokens = max(spent.Tokens, tokens)
	m.mu.Lock()
	defer m.mu.Unlock()
	m.reserved.Tokens -= share.tokens
	m.reserved.Cost = max(0, m.reserved.Cost-share.cost)
	m.delegated.Tokens += spent.Tokens
	m.delegated.Cost += spent.Cost
	m.delegated.Unpriced += spent.Unpriced
}

func (m *usageMeter) useBudgetModel(provider, model string) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	next := modelChoice{provider, model}
	if m.choice.model != "" && m.choice != next {
		if part := m.segmentLocked(); part.total > 0 {
			m.previous = append(m.previous, part)
		}
		m.prompt, m.completion, m.total = 0, 0, 0
		m.cached, m.written = 0, 0
		m.reported, m.pending, m.estimated = false, false, false
		m.requestBytes, m.responseBytes = 0, 0
	}
	m.choice = next
	if g := m.guard; g != nil {
		g.price, g.priced = priceFor(g.prices, provider, model)
	}
}

// Shared across native tools, JSON fallback and text-only responses. The
// guard is created once before the first attempt, even on protocol switches.
func (s *Service) checkTurnBudget(ctx context.Context, userID string, input ChatRequest, output io.Writer, round int, text string) (bool, error) {
	m := meterFrom(ctx)
	if m == nil {
		return false, nil
	}
	if m.overCap() {
		return false, ErrRunBudget
	}
	warn, stop, spend := m.guard.check(m)
	if input.Headless || input.SubAgent != nil {
		if stop {
			return false, ErrRunBudget
		}
		return false, nil
	}
	if !warn && !stop {
		return false, nil
	}
	level := "warning"
	if stop {
		level = "reached"
	}
	entry := budgetEntry(level, spend)
	if err := writeToolResultEvent(output, s.cfg.Now(), input, TaskBudgetTool, "success", entry); err != nil {
		return false, err
	}
	s.persistTool(ctx, userID, input, "budget_"+strconv.Itoa(round)+"_"+level, TaskBudgetTool, "success", entry, utf16Len(text))
	return stop, nil
}

// Usage is attributed to the parent without saving a child's messages in it.
func usageConversation(ctx context.Context, input ChatRequest) string {
	if input.SubAgent != nil {
		return input.SubAgent.ConversationID
	}
	if input.Headless && input.ContextType == "ai-fanout" {
		return runConversation(ctx)
	}
	return input.ConversationID
}
