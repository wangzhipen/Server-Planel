package ai

import (
	"context"
	"encoding/json"
)

func priorityTools(ctx context.Context, in ChatRequest) map[string]bool {
	if len(in.Messages) == 0 {
		return nil
	}
	if in.WorkspaceID == "" {
		in.WorkspaceID = ActiveWorkspace(ctx)
	}
	focus := taskTools(in, requestToolIntent(in.Messages[len(in.Messages)-1].Content))
	if focus["panel_module_map"] {
		return map[string]bool{"panel_module_map": true}
	}
	return focus
}

// Ensure trimming never leaves a request without a way to load a missing tool.
func planNeedsDiscovery(plan contextPlan, defs []any) bool {
	return plan.toolTokens(defs) > plan.working/3*4/5
}

// Reserve room for discovery even on small models. Only remove whole
// definitions. The lookup, progress and context tools stay in the request.
// One exact lookup can replace earlier definitions when the budget is full.
func fitNativeTools(plan contextPlan, defs []any, loaded map[string]bool, requested []MCPTool, preferred map[string]bool) []any {
	limit := plan.working / 3
	target := limit
	if len(requested) == 0 {
		target = limit * 4 / 5
	}
	if plan.toolTokens(defs) <= target {
		return defs
	}
	names := make(map[string]string, len(loaded))
	for name := range loaded {
		names[providerFunctionName(name)] = name
	}
	pinned := make(map[string]bool, len(requested))
	for _, t := range requested {
		pinned[t.Name] = true
	}
	keep := make([]bool, len(defs))
	var optional, priority []int
	// Brackets and commas add n+1 characters to a nonempty JSON array.
	cost := make([]tokenChars, len(defs))
	ratio := calibrationRatio(plan.model)
	total := tokenChars{other: 1}
	include := func(idx int, mandatory bool) {
		option := tokenChars{cjk: total.cjk + cost[idx].cjk, other: total.other + cost[idx].other + 1}
		if !mandatory && int(float64(option.tokens())*ratio) > target {
			return
		}
		total = option
		keep[idx] = true
	}
	labels := make([]string, len(defs))
	for i, def := range defs {
		m, _ := def.(map[string]any)
		fn, _ := m["function"].(map[string]any)
		id, _ := fn["name"].(string)
		name := names[id]
		labels[i] = name
		raw, err := json.Marshal(def)
		if err != nil {
			return defs
		}
		cost[i] = countTokenChars(string(raw))
		if name == "" || pinned[name] {
			include(i, true)
		} else if preferred[name] {
			priority = append(priority, i)
		} else {
			optional = append(optional, i)
		}
	}
	// If the requested tool alone cannot fit, the caller rejects the search
	// without losing any previously loaded definition.
	if int(float64(total.tokens())*ratio) > limit && len(requested) > 0 {
		return defs
	}
	// Prefer the most recently discovered tools. Keep the original order in
	// the actual request to avoid invalidating the provider prefix cache.
	for _, indices := range [][]int{priority, optional} {
		for i := len(indices) - 1; i >= 0; i-- {
			include(indices[i], false)
		}
	}
	out := make([]any, 0, len(defs))
	for i, def := range defs {
		if keep[i] {
			out = append(out, def)
		} else {
			delete(loaded, labels[i])
		}
	}
	return out
}

func fitCompatibilityTools(plan contextPlan, initial, deferred []MCPTool, more bool, preferred map[string]bool) ([]MCPTool, []MCPTool) {
	limit := plan.working / 3
	ratio := calibrationRatio(plan.model)
	for len(initial) > 0 && int(float64(estimateTokens(fallbackToolPrompt(initial, deferred, more)))*ratio) > limit {
		last := len(initial) - 1
		for idx := last; idx >= 0; idx-- {
			if !preferred[initial[idx].Name] {
				last = idx
				break
			}
		}
		deferred = append(deferred, initial[last])
		initial = append(initial[:last], initial[last+1:]...)
	}
	return initial, deferred
}
