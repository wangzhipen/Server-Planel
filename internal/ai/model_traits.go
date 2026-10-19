package ai

import "strings"

// Chat modes. "standard" is the default; "deep" asks the model to think
// longer (and turns on provider thinking switches where a model has one);
// "fast" turns thinking off where it can and keeps answers short.
const (
	ModeFast     = "fast"
	ModeStandard = "standard"
	ModeDeep     = "deep"
)

// Thinking styles a model can have.
const (
	ThinkingNone   = "none"   // no separate reasoning; deep mode is prompt-only
	ThinkingToggle = "toggle" // a request switch turns reasoning on or off
	ThinkingEffort = "effort" // OpenAI-style reasoning_effort levels
	ThinkingAlways = "always" // always reasons; fast mode cannot switch it off
)

// ModelTraits tells the chat UI which modes a model really supports.
type ModelTraits struct {
	Thinking string   `json:"thinking"`
	Modes    []string `json:"modes"`
	// switchStyle is how the toggle is sent: "enable_thinking" (Qwen/DashScope)
	// or "thinking" (GLM, Doubao).
	switchStyle string
}

// NormalizeMode maps a request's mode (and the older boolean flag) to one of
// the three modes.
func NormalizeMode(mode string, reasoning bool) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case ModeFast:
		return ModeFast
	case ModeDeep:
		return ModeDeep
	case ModeStandard:
		return ModeStandard
	}
	if reasoning {
		return ModeDeep
	}
	return ModeStandard
}

func modelKey(model string) string {
	value := strings.ToLower(strings.TrimSpace(model))
	// "deepseek/deepseek-r1", "Pro/Qwen/Qwen3-8B" → last path segment.
	if index := strings.LastIndex(value, "/"); index >= 0 {
		value = value[index+1:]
	}
	return value
}

// TraitsForModel recognizes the common model families by name. Unknown models
// get no thinking switch: deep mode still works through the prompt, and no
// provider-specific parameter is sent that a strict gateway could reject.
func TraitsForModel(model string) ModelTraits {
	key := modelKey(model)
	has := func(values ...string) bool {
		for _, value := range values {
			if strings.Contains(key, value) {
				return true
			}
		}
		return false
	}
	prefix := func(values ...string) bool {
		for _, value := range values {
			if strings.HasPrefix(key, value) {
				return true
			}
		}
		return false
	}
	switch {
	case has("reasoner", "deepseek-r1", "qwq", "-thinking", "thinking-"), prefix("r1"):
		return ModelTraits{Thinking: ThinkingAlways, Modes: []string{ModeStandard, ModeDeep}}
	case prefix("o1", "o3", "o4", "gpt-5"):
		return ModelTraits{Thinking: ThinkingEffort, Modes: []string{ModeFast, ModeStandard, ModeDeep}}
	case prefix("qwen3", "qwen-plus", "qwen-turbo", "qwen-flash", "qwen-max-latest"):
		return ModelTraits{Thinking: ThinkingToggle, Modes: []string{ModeFast, ModeStandard, ModeDeep}, switchStyle: "enable_thinking"}
	case prefix("glm-4.5", "glm-4.6", "glm-4.7", "glm-5", "doubao-seed", "doubao-1.5-thinking"):
		return ModelTraits{Thinking: ThinkingToggle, Modes: []string{ModeFast, ModeStandard, ModeDeep}, switchStyle: "thinking"}
	}
	return ModelTraits{Thinking: ThinkingNone, Modes: []string{ModeFast, ModeStandard, ModeDeep}}
}

// scaleOutputLimit multiplies whichever output limit applyModePayload set.
func scaleOutputLimit(payload map[string]any, factor int) {
	if factor <= 1 {
		return
	}
	for _, key := range []string{"max_tokens", "max_completion_tokens"} {
		if limit, ok := payload[key].(int); ok {
			payload[key] = limit * factor
		}
	}
}

// applyModePayload sets output limits and the thinking switches for a mode.
// It replaces the old fixed 900-token limit, which cut longer answers short.
func applyModePayload(payload map[string]any, model, mode string) {
	traits := TraitsForModel(model)
	limit := map[string]int{ModeFast: 2048, ModeStandard: 4096, ModeDeep: 8192}[mode]
	if limit == 0 {
		limit = 4096
	}
	switch traits.Thinking {
	case ThinkingEffort:
		// Reasoning tokens count against this limit, so leave room for them.
		payload["max_completion_tokens"] = limit * 2
		effort := map[string]string{ModeFast: "low", ModeStandard: "medium", ModeDeep: "high"}[mode]
		if mode == ModeFast && strings.HasPrefix(modelKey(model), "gpt-5") {
			effort = "minimal"
		}
		if effort != "" {
			payload["reasoning_effort"] = effort
		}
		return
	case ThinkingAlways:
		payload["max_tokens"] = limit * 2
		return
	case ThinkingToggle:
		// DashScope rejects enable_thinking on non-streaming calls.
		streaming, _ := payload["stream"].(bool)
		on := mode == ModeDeep && (streaming || traits.switchStyle != "enable_thinking")
		if traits.switchStyle == "enable_thinking" {
			payload["enable_thinking"] = on
			if on {
				payload["thinking_budget"] = 8192
			}
		} else {
			kind := "disabled"
			if on {
				kind = "enabled"
			}
			payload["thinking"] = map[string]any{"type": kind}
		}
		if on {
			limit *= 2
		}
	}
	payload["max_tokens"] = limit
	if mode == ModeFast {
		payload["temperature"] = 0.3
	} else {
		payload["temperature"] = 0.2
	}
}
