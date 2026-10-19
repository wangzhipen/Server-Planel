package ai

import (
	"sync"
)

// Models outside the known families (gateway names like deepseek-v4.1-flash)
// may think on every request, and on a long tool task that thinking takes
// longer than the work: each round reasons for 10-30 s before a tool that
// answers in under one. Gateways differ in how thinking is switched off, so
// the panel learns it per model: once a model is seen thinking, quick rounds
// send one switch at a time, keeping the first that the gateway accepts and
// that really stops the reasoning. Nothing is sent to models that never
// think, and nothing persists: a restart learns again in a request or two.
var thinkOffVariants = []map[string]any{
	{"thinking": map[string]any{"type": "disabled"}},
	{"chat_template_kwargs": map[string]any{"thinking": false, "enable_thinking": false}},
	{"enable_thinking": false},
}

type thinkSwitch struct {
	mu      sync.Mutex
	seen    bool // the model has produced reasoning
	variant int  // next switch to use; len(thinkOffVariants) when none works
	works   bool // the current variant stopped reasoning at least once
}

func (s *Service) thinkState(providerID, model string) *thinkSwitch {
	value, _ := s.thinkOff.LoadOrStore(providerID+"|"+model, &thinkSwitch{})
	return value.(*thinkSwitch)
}

// applyThinkOff adds the current switch to a quick round's payload and says
// which one it added (-1 for none).
func (s *Service) applyThinkOff(payload map[string]any, providerID, model string) int {
	if TraitsForModel(model).Thinking != ThinkingNone {
		return -1 // known families are switched by applyModePayload
	}
	state := s.thinkState(providerID, model)
	state.mu.Lock()
	defer state.mu.Unlock()
	if !state.seen || state.variant >= len(thinkOffVariants) {
		return -1
	}
	for key, value := range thinkOffVariants[state.variant] {
		payload[key] = value
	}
	return state.variant
}

// removeThinkOff takes a rejected switch back out of the payload and moves
// on to the next one.
func (s *Service) removeThinkOff(payload map[string]any, providerID, model string, variant int) {
	for key := range thinkOffVariants[variant] {
		delete(payload, key)
	}
	state := s.thinkState(providerID, model)
	state.mu.Lock()
	defer state.mu.Unlock()
	// A rejection always moves on, so a retry loop ends after the last one.
	if state.variant == variant {
		state.variant++
		state.works = false
	}
}

// observeThinking records what a round did: reasoning from a model teaches
// that it thinks, and reasoning despite a switch means that switch is ignored.
func (s *Service) observeThinking(providerID, model string, variant int, reasoned bool) {
	state := s.thinkState(providerID, model)
	state.mu.Lock()
	if reasoned {
		state.seen = true
	}
	if variant >= 0 && variant == state.variant {
		if reasoned && !state.works {
			state.variant++
		} else if !reasoned {
			state.works = true
		}
	}
	state.mu.Unlock()
}
