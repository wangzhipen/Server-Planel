package ai

import (
	"context"
	"strings"
	"time"
)

// The model roster is the list of models an administrator has added and
// tested, across providers; the chat's model picker offers them first. One
// provider (an OpenAI-compatible gateway) usually serves many models with a
// single key, so a roster entry is a provider plus a model name.
type RosterModel struct {
	ProviderID  string     `json:"providerId"`
	Model       string     `json:"model"`
	Label       string     `json:"label,omitempty"`
	Enabled     bool       `json:"enabled"`
	TestedAt    *time.Time `json:"testedAt,omitempty"`
	TestOK      bool       `json:"testOk"`
	TestMessage string     `json:"testMessage,omitempty"`
	LatencyMS   int64      `json:"latencyMs,omitempty"`
	// ContextWindow overrides the window known for the model family, in
	// tokens (AG2); 0 uses the family table.
	ContextWindow int `json:"contextWindow,omitempty"`
}

const maxRosterModels = 40

func (s *Service) ModelRoster(ctx context.Context) []RosterModel {
	models := []RosterModel{}
	_ = s.Setting(ctx, "models", &models)
	return models
}

// SetModelRoster replaces the roster; entries without a provider or a model
// are dropped and duplicates keep their first occurrence.
func (s *Service) SetModelRoster(ctx context.Context, input []RosterModel) ([]RosterModel, error) {
	seen := map[string]bool{}
	models := make([]RosterModel, 0, len(input))
	for _, item := range input {
		item.ProviderID, item.Model = strings.TrimSpace(item.ProviderID), strings.TrimSpace(item.Model)
		item.Label = truncate(strings.TrimSpace(item.Label), 60)
		item.TestMessage = truncate(strings.TrimSpace(item.TestMessage), 300)
		if item.ContextWindow != 0 && (item.ContextWindow < 2_000 || item.ContextWindow > 10_000_000) {
			return nil, ErrInvalid
		}
		key := item.ProviderID + "\x00" + item.Model
		if item.ProviderID == "" || item.Model == "" || len(item.Model) > 200 || seen[key] {
			continue
		}
		seen[key] = true
		models = append(models, item)
	}
	if len(models) > maxRosterModels {
		return nil, ErrInvalid
	}
	if err := s.SetSetting(ctx, "models", models); err != nil {
		return nil, err
	}
	return models, nil
}
