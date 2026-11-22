package ai

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// Context windows (AG2). How much a request may carry follows the model it
// goes to: the window its family is known to have, or what an administrator
// entered for it in the model list. Token counts are estimates (the panel does
// not run the provider's tokenizer), corrected by what the provider reports
// it counted for the requests already sent.

// defaultContextWindow is assumed for a model nobody recognizes.
const defaultContextWindow = 32_000

// maxWorkingTokens bounds what one request carries however large the window:
// every round of a long task sends it again, so a million-token window used
// to the full would cost a fortune and answer slowly.
const maxWorkingTokens = 160_000

var windowSuffix = regexp.MustCompile(`(?:^|[-_:])(\d{1,4})k(?:$|[-_:])`)

type windowRule struct {
	prefix, contains string
	tokens           int
}

// windowRules are tried in order; the first that matches wins.
var windowRules = []windowRule{
	{contains: "claude", tokens: 200_000},
	{prefix: "gpt-4.1", tokens: 1_000_000},
	{prefix: "gpt-5", tokens: 400_000},
	{prefix: "gpt-4o", tokens: 128_000},
	{prefix: "gpt-4-turbo", tokens: 128_000},
	{prefix: "chatgpt-4o", tokens: 128_000},
	{prefix: "gpt-4", tokens: 8_192},
	{prefix: "gpt-3.5", tokens: 16_385},
	{prefix: "o1", tokens: 200_000},
	{prefix: "o3", tokens: 200_000},
	{prefix: "o4", tokens: 200_000},
	{contains: "gemini", tokens: 1_000_000},
	{prefix: "deepseek", tokens: 128_000},
	{prefix: "qwen-long", tokens: 1_000_000},
	{prefix: "qwen-turbo", tokens: 1_000_000},
	{prefix: "qwen-plus", tokens: 128_000},
	{prefix: "qwen-max", tokens: 32_000},
	{prefix: "qwen3", tokens: 128_000},
	{prefix: "qwq", tokens: 128_000},
	{prefix: "qwen2.5", tokens: 32_000},
	{prefix: "glm-4.6", tokens: 200_000},
	{prefix: "glm-", tokens: 128_000},
	{prefix: "kimi-k2", tokens: 128_000},
	{prefix: "kimi", tokens: 128_000},
	{prefix: "moonshot", tokens: 128_000},
	{prefix: "doubao-seed", tokens: 256_000},
	{prefix: "doubao", tokens: 128_000},
	{prefix: "ernie-4.5", tokens: 128_000},
	{prefix: "hunyuan", tokens: 32_000},
	{prefix: "minimax", tokens: 1_000_000},
	{prefix: "abab", tokens: 245_000},
	{prefix: "grok", tokens: 128_000},
	{prefix: "mistral-large", tokens: 128_000},
	{prefix: "llama-3", tokens: 128_000},
	{prefix: "llama3", tokens: 128_000},
}

// KnownContextWindow is the window of a model's family, from its name: an
// explicit size in the name (moonshot-v1-32k) first, then the family table.
func KnownContextWindow(model string) (int, bool) {
	key := modelKey(model)
	if match := windowSuffix.FindStringSubmatch(key); match != nil {
		if size, err := strconv.Atoi(match[1]); err == nil && size >= 4 {
			return size * 1000, true
		}
	}
	for _, rule := range windowRules {
		if (rule.prefix != "" && strings.HasPrefix(key, rule.prefix)) || (rule.contains != "" && strings.Contains(key, rule.contains)) {
			return rule.tokens, true
		}
	}
	return defaultContextWindow, false
}

// ContextWindow is the window used for providerID's model: an administrator's
// entry in the model list wins over the family table.
func (s *Service) ContextWindow(ctx context.Context, providerID, model string) (int, string) {
	if s != nil && s.extensions() {
		for _, item := range s.ModelRoster(ctx) {
			if item.ProviderID == providerID && item.Model == model && item.ContextWindow > 0 {
				return item.ContextWindow, "configured"
			}
		}
	}
	if tokens, known := KnownContextWindow(model); known {
		return tokens, "family"
	}
	return defaultContextWindow, "default"
}

// tokenCalibration is, per model, how many tokens the provider counted for
// each token the panel estimated (a moving average; 1 until a provider
// reports usage).
var tokenCalibration sync.Map

func calibrationRatio(model string) float64 {
	if value, ok := tokenCalibration.Load(modelKey(model)); ok {
		return value.(float64)
	}
	return 1
}

// calibrate records what the provider counted for a request the panel
// estimated at estimate tokens.
func calibrate(model string, estimate, actual int64) {
	if estimate < 200 || actual <= 0 {
		return
	}
	ratio := float64(actual) / float64(estimate)
	if ratio < 0.25 || ratio > 4 {
		return // a gateway counting something else entirely
	}
	key := modelKey(model)
	if previous, ok := tokenCalibration.Load(key); ok {
		ratio = previous.(float64)*0.7 + ratio*0.3
	}
	tokenCalibration.Store(key, ratio)
}

// contextPlan is how much one run's requests may carry.
type contextPlan struct {
	model   string
	window  int // the model's window
	working int // what a request may carry: the window less room to answer, capped
}

func newContextPlan(model string, window int) contextPlan {
	if window <= 0 {
		window = defaultContextWindow
	}
	reserve := min(16_384, window/8)
	working := min(window*3/4-reserve, maxWorkingTokens)
	return contextPlan{model: model, window: window, working: max(working, 2_000)}
}

// Bounds of a context size the person chooses.
const (
	minChosenWindow = 8_000
	maxChosenWindow = 100_000_000
)

// chosenContextPlan is the plan for a window the person chose in the
// composer: it is used as given (within bounds), without the cost cap that
// guards a guessed window, since the person asked for that much.
func chosenContextPlan(model string, window int) contextPlan {
	window = min(max(window, minChosenWindow), maxChosenWindow)
	reserve := min(16_384, window/8)
	return contextPlan{model: model, window: window, working: max(window*3/4-reserve, 2_000)}
}

// estimate is the calibrated token count of a provider request's messages.
func (p contextPlan) estimate(messages []map[string]any) int {
	total := 0
	for _, message := range messages {
		total += 4 // role and framing
		if content, ok := message["content"].(string); ok {
			total += estimateTokens(content)
		} else if parts, ok := message["content"].([]any); ok {
			for _, part := range parts {
				if entry, ok := part.(map[string]any); ok {
					if text, ok := entry["text"].(string); ok {
						total += estimateTokens(text)
					} else {
						total += 800 // an image
					}
				}
			}
		}
		if calls, ok := message["tool_calls"].([]any); ok {
			for _, call := range calls {
				entry, _ := call.(map[string]any)
				function, _ := entry["function"].(map[string]any)
				arguments, _ := function["arguments"].(string)
				name, _ := function["name"].(string)
				total += 8 + estimateTokens(name) + estimateTokens(arguments)
			}
		}
	}
	return int(float64(total) * calibrationRatio(p.model))
}

// foldAt is where earlier tool results are cut to previews; summarizeAt is
// where earlier rounds are replaced by a written summary of the work.
func (p contextPlan) foldAt() int      { return p.working / 2 }
func (p contextPlan) summarizeAt() int { return p.working * 3 / 4 }

// budget is the history budget of the context builder for this plan, in
// bytes. Small windows get less than the default; large ones more, up to a
// bound.
func (p contextPlan) budget() ContextBudget {
	budget := DefaultContextBudget
	// About three bytes per token across Chinese and English text.
	bytes := p.working * 3
	scale := func(value, share, ceiling int) int {
		return min(max(value, bytes*share/100), ceiling)
	}
	if bytes < 110_000 {
		// The defaults alone are about 100 KB: shrink them to fit.
		factor := float64(bytes) / 110_000
		shrink := func(value int) int { return max(int(float64(value)*factor), 1_000) }
		return ContextBudget{SystemChars: max(shrink(budget.SystemChars), 8_000), RecentChars: shrink(budget.RecentChars), SummaryChars: shrink(budget.SummaryChars), MemoryChars: shrink(budget.MemoryChars), ToolSchemaChars: shrink(budget.ToolSchemaChars), EvidenceChars: shrink(budget.EvidenceChars)}
	}
	budget.RecentChars = scale(budget.RecentChars, 30, 240_000)
	budget.EvidenceChars = scale(budget.EvidenceChars, 8, 48_000)
	budget.SummaryChars = scale(budget.SummaryChars, 4, 16_000)
	return budget
}

type contextPlanKey struct{}

func withContextPlan(ctx context.Context, plan contextPlan) context.Context {
	return context.WithValue(ctx, contextPlanKey{}, plan)
}

// contextPlanFrom is the run's plan, or one from the model's family window.
func contextPlanFrom(ctx context.Context, model string) contextPlan {
	if plan, ok := ctx.Value(contextPlanKey{}).(contextPlan); ok {
		return plan
	}
	window, _ := KnownContextWindow(model)
	return newContextPlan(model, window)
}
