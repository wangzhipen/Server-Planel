package ai

import (
	"context"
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

// ToolRounds returns the active bound.
func ToolRounds() int {
	if n := int(toolRounds.Load()); n > 0 {
		return n
	}
	return maxToolRounds
}

// UsageBreakdown is assistant usage per provider and model.
type UsageBreakdown struct {
	ProviderID   string  `json:"providerId"`
	Model        string  `json:"model"`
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
	rows, err := s.db.QueryContext(ctx, `SELECT provider_id,model,COUNT(*),COALESCE(SUM(CASE WHEN success=1 THEN 0 ELSE 1 END),0),COALESCE(SUM(CASE WHEN total_tokens IS NULL THEN 0 ELSE total_tokens END),0),COALESCE(AVG(latency_ms),0),COUNT(DISTINCT user_id) FROM ai_usage_records WHERE created_at>=? GROUP BY provider_id,model ORDER BY COUNT(*) DESC LIMIT 50`, formatTime(from))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []UsageBreakdown{}
	for rows.Next() {
		var item UsageBreakdown
		if err := rows.Scan(&item.ProviderID, &item.Model, &item.Requests, &item.Failures, &item.Tokens, &item.AvgLatencyMS, &item.Users); err != nil {
			return nil, err
		}
		out = append(out, item)
	}
	return out, rows.Err()
}
