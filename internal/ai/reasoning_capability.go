package ai

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

// The gateway's accepted wire parameters, not a claim about its hidden model.
// Unknown transport/auth/quota failures never become 'unsupported'.
type ReasoningCapability struct {
	ProviderID   string    `json:"providerId"`
	Model        string    `json:"model"`
	Validated    bool      `json:"validated"`
	Known        bool      `json:"known"`
	Supported    []string  `json:"supported"`
	Rejected     []string  `json:"rejected"`
	Unknown      []string  `json:"unknown"`
	ProbeVersion int       `json:"probeVersion"`
	UpdatedAt    time.Time `json:"updatedAt"`
}

var reasoningLevels = []string{"low", "medium", "high", "xhigh"}

func validReasoningEffort(value string) bool {
	for _, level := range reasoningLevels {
		if value == level {
			return true
		}
	}
	return false
}
func reasoningCapabilityKey(provider, model, base, key string) string {
	data, _ := json.Marshal([]string{provider, model, base, key})
	sum := sha256.Sum256(data)
	return "reasoning-capability:" + hex.EncodeToString(sum[:])
}
func (s *Service) reasoningCapabilityResolved(ctx context.Context, provider, model, base, key string) (ReasoningCapability, bool) {
	report := ReasoningCapability{ProviderID: provider, Model: model, Supported: []string{}, Rejected: []string{}, Unknown: []string{}}
	if s.Setting(ctx, reasoningCapabilityKey(provider, model, base, key), &report) != nil || !report.Known || report.ProbeVersion != 2 || s.cfg.Now().Sub(report.UpdatedAt) > 7*24*time.Hour {
		return ReasoningCapability{ProviderID: provider, Model: model, Supported: []string{}, Rejected: []string{}, Unknown: []string{}}, false
	}
	return report, true
}
func (s *Service) ReasoningCapability(ctx context.Context, provider, model string) (ReasoningCapability, error) {
	if s == nil {
		return ReasoningCapability{}, ErrProviderUnavailable
	}
	base, key, defaultModel, _, err := s.resolveProvider(ctx, provider)
	if err != nil {
		return ReasoningCapability{}, err
	}
	if model == "" {
		model = defaultModel
	}
	if model == "" || len(model) > 160 {
		return ReasoningCapability{}, ErrInvalid
	}
	report, _ := s.reasoningCapabilityResolved(ctx, provider, model, base, key)
	return report, nil
}
func (s *Service) ValidateReasoningEffort(ctx context.Context, provider, model, effort string) error {
	if effort == "" {
		return nil
	}
	if !validReasoningEffort(effort) {
		return ErrReasoningEffortUnavailable
	}
	report, err := s.ReasoningCapability(ctx, provider, model)
	if err != nil {
		return err
	}
	if !report.Validated {
		return ErrReasoningEffortUnavailable
	}
	for _, level := range report.Supported {
		if level == effort {
			return nil
		}
	}
	return ErrReasoningEffortUnavailable
}
func (s *Service) applyReasoningEffort(ctx context.Context, payload map[string]any, input ChatRequest, provider, model string) error {
	if input.ReasoningEffort == "" {
		return nil
	}
	if err := s.ValidateReasoningEffort(ctx, provider, model, input.ReasoningEffort); err != nil {
		return err
	}
	delete(payload, "thinking")
	delete(payload, "enable_thinking")
	delete(payload, "thinking_budget")
	delete(payload, "chat_template_kwargs")
	delete(payload, "max_tokens")
	delete(payload, "temperature")
	if payload["max_completion_tokens"] == nil {
		payload["max_completion_tokens"] = 16384
	}
	payload["reasoning_effort"] = input.ReasoningEffort
	return nil
}

func (s *Service) TestReasoningCapabilities(ctx context.Context, provider, model, userID string) (ReasoningCapability, error) {
	if !s.reasoningProbeMu.TryLock() {
		return ReasoningCapability{}, ErrDuplicateRequest
	}
	defer s.reasoningProbeMu.Unlock()
	base, key, defaultModel, _, err := s.resolveProvider(ctx, provider)
	if err != nil {
		return ReasoningCapability{}, err
	}
	if model == "" {
		model = defaultModel
	}
	if model == "" || len(model) > 160 {
		return ReasoningCapability{}, ErrInvalid
	}
	if cached, known := s.reasoningCapabilityResolved(ctx, provider, model, base, key); known && s.cfg.Now().Sub(cached.UpdatedAt) < time.Minute {
		return cached, nil
	}
	endpoint, err := providerEndpoint(base, s.cfg.AllowHTTP, s.cfg.AllowPrivate)
	if err != nil {
		return ReasoningCapability{}, err
	}
	report := ReasoningCapability{ProviderID: provider, Model: model, Known: true, ProbeVersion: 2, Supported: []string{}, Rejected: []string{}, Unknown: []string{}, UpdatedAt: s.cfg.Now().UTC()}
	ctx, cancel := context.WithTimeout(ctx, 110*time.Second)
	defer cancel()
	if err := s.checkBudget(ctx); err != nil {
		return ReasoningCapability{}, err
	}
	ctx, meter := withUsageMeter(ctx)
	started := s.cfg.Now()
	defer func() {
		if meter.calls > 0 {
			_ = s.recordTurnUsage(ctx, usageRecord{UserID: userID, ProviderID: provider, Model: model, LatencyMS: sqlInt64(time.Since(started).Milliseconds()), Success: len(report.Supported) > 0, Purpose: PurposeProbe})
		}
	}()
	client := s.providerClientFor(base)
	// Anthropic native adapters do not implement OpenAI reasoning_effort.
	if isAnthropicEndpoint(base) {
		report.Rejected = append(report.Rejected, reasoningLevels...)
	} else {
		probe := func(level string) string {
			if ctx.Err() != nil {
				return "unknown"
			}
			payload := map[string]any{"model": model, "stream": false, "messages": []map[string]string{{"role": "user", "content": "Reply OK."}}, "reasoning_effort": level, "max_completion_tokens": 128}
			data, _ := json.Marshal(payload)
			probeCtx, stop := context.WithTimeout(ctx, 20*time.Second)
			req, _ := http.NewRequestWithContext(probeCtx, http.MethodPost, endpoint, bytes.NewReader(data))
			req.Header.Set("Authorization", "Bearer "+key)
			req.Header.Set("Content-Type", "application/json")
			if err := s.checkBudget(ctx); err != nil {
				stop()
				return "unknown"
			}
			meter.request(len(data))
			res, err := client.Do(req)
			state := "unknown"
			if err == nil {
				body, readErr := io.ReadAll(io.LimitReader(meteredBody(ctx, res.Body, res.Header.Get("Content-Type")), 64<<10))
				res.Body.Close()
				if readErr == nil {
					if res.StatusCode >= 200 && res.StatusCode < 300 {
						var decoded struct {
							Choices []json.RawMessage `json:"choices"`
							Error   json.RawMessage   `json:"error"`
						}
						if json.Unmarshal(body, &decoded) == nil && len(decoded.Choices) > 0 && (len(decoded.Error) == 0 || string(decoded.Error) == "null") {
							state = "accepted"
						}
					} else if (res.StatusCode == 400 || res.StatusCode == 422) && reasoningProbeRejected(body, level == "__panel_invalid_effort__") {
						state = "rejected"
					}
				}
			}
			stop()
			return state
		}
		for _, level := range reasoningLevels {
			switch state := probe(level); state {
			case "accepted":
				report.Supported = append(report.Supported, level)
			case "rejected":
				report.Rejected = append(report.Rejected, level)
			default:
				report.Unknown = append(report.Unknown, level)
			}
		}
		if len(report.Supported) > 0 {
			report.Validated = probe("__panel_invalid_effort__") == "rejected"
			if !report.Validated {
				report.Unknown = append(report.Unknown, report.Supported...)
				report.Supported = []string{}
			}
		}
	}
	if ctx.Err() != nil {
		return ReasoningCapability{}, ctx.Err()
	}
	if err := s.SetSetting(ctx, reasoningCapabilityKey(provider, model, base, key), report); err != nil {
		return ReasoningCapability{}, err
	}
	return report, nil
}

// Compatible gateways use snake_case, dotted names or human-readable words.
// A generic 400 is not enough: keep requiring an error about this parameter.
func reasoningParameterError(body []byte) bool {
	normalized := strings.NewReplacer("_", "", " ", "", ".", "", "-", "").Replace(strings.ToLower(string(body)))
	return strings.Contains(normalized, "reasoningeffort")
}

// Some gateways deliberately replace validation details with a generic error.
// Only the invalid-value control may use that response: an otherwise identical
// request with a valid level has already returned a well-formed completion.
func reasoningProbeRejected(body []byte, invalidControl bool) bool {
	if reasoningParameterError(body) {
		return true
	}
	if !invalidControl {
		return false
	}
	var decoded struct {
		Error struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	return json.Unmarshal(body, &decoded) == nil && decoded.Error.Type == "invalid_request_error"
}
