package api

import (
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/audit"
)

// MCPToolStats is how one tool has fared over the recent calls.
type MCPToolStats struct {
	Tool   string `json:"tool"`
	Calls  int    `json:"calls"`
	Failed int    `json:"failed"`
	AvgMs  int64  `json:"avgMs"`
	MaxMs  int64  `json:"maxMs"`
}

// MCPTokenStats is how one token has been used over the recent calls.
type MCPTokenStats struct {
	Token   string `json:"token"`
	Calls   int    `json:"calls"`
	Failed  int    `json:"failed"`
	Limited int    `json:"limited"`
	Denied  int    `json:"denied"`
}

// MCPFailureReason groups failed calls by what went wrong.
type MCPFailureReason struct {
	Reason string   `json:"reason"`
	Count  int      `json:"count"`
	Tools  []string `json:"tools"`
}

// MCPCallStats summarises the recent MCP calls for the calls tab.
type MCPCallStats struct {
	Since   *time.Time         `json:"since,omitempty"`
	Calls   int                `json:"calls"`
	Failed  int                `json:"failed"`
	Limited int                `json:"limited"`
	Denied  int                `json:"denied"`
	Tools   []MCPToolStats     `json:"tools"`
	Tokens  []MCPTokenStats    `json:"tokens"`
	Reasons []MCPFailureReason `json:"reasons"`
}

var (
	mcpTokenName     = regexp.MustCompile(`^MCP token (.*?) \[`)
	mcpVariablePart  = regexp.MustCompile(`(?i)\b[0-9a-f]{8}-[0-9a-f-]{27,}\b|host-[0-9a-f-]{8,}|\b\d+(\.\d+)?\b`)
	mcpFailureSuffix = " — error: "
)

// mcpFailureReason is the error a failed call recorded, with ids and numbers
// blanked so the same failure on different hosts counts as one reason.
func mcpFailureReason(message string) string {
	index := strings.Index(message, mcpFailureSuffix)
	if index < 0 {
		return ""
	}
	return strings.TrimSpace(mcpVariablePart.ReplaceAllString(message[index+len(mcpFailureSuffix):], "#"))
}

func mcpEventToken(event audit.Event) string {
	if match := mcpTokenName.FindStringSubmatch(event.Message); match != nil {
		return match[1]
	}
	return event.Target
}

// mcpCallStats counts calls, failures, rate-limit refusals and refused
// addresses per tool, per token and per failure reason.
func mcpCallStats(events []audit.Event) MCPCallStats {
	stats := MCPCallStats{Tools: []MCPToolStats{}, Tokens: []MCPTokenStats{}, Reasons: []MCPFailureReason{}}
	tools := map[string]*MCPToolStats{}
	tokens := map[string]*MCPTokenStats{}
	reasons := map[string]*MCPFailureReason{}
	elapsedTotal := map[string]int64{}
	timed := map[string]int64{}
	for _, event := range events {
		if stats.Since == nil || event.CreatedAt.Before(*stats.Since) {
			at := event.CreatedAt
			stats.Since = &at
		}
		name := mcpEventToken(event)
		token := tokens[name]
		if token == nil {
			token = &MCPTokenStats{Token: name}
			tokens[name] = token
		}
		switch event.Action {
		case "mcp.server.limited":
			stats.Limited++
			token.Limited++
			continue
		case "mcp.server.denied":
			stats.Denied++
			token.Denied++
			continue
		}
		failed := audit.IsFailedOutcome(event.Outcome)
		stats.Calls++
		token.Calls++
		tool := tools[event.Target]
		if tool == nil {
			tool = &MCPToolStats{Tool: event.Target}
			tools[event.Target] = tool
		}
		tool.Calls++
		if event.StartedAt != nil && event.CompletedAt != nil {
			elapsed := event.CompletedAt.Sub(*event.StartedAt).Milliseconds()
			elapsedTotal[event.Target] += elapsed
			timed[event.Target]++
			if elapsed > tool.MaxMs {
				tool.MaxMs = elapsed
			}
		}
		if !failed {
			continue
		}
		stats.Failed++
		token.Failed++
		tool.Failed++
		reason := mcpFailureReason(event.Message)
		if reason == "" {
			reason = "unrecorded"
		}
		entry := reasons[reason]
		if entry == nil {
			entry = &MCPFailureReason{Reason: reason, Tools: []string{}}
			reasons[reason] = entry
		}
		entry.Count++
		if !containsString(entry.Tools, event.Target) {
			entry.Tools = append(entry.Tools, event.Target)
		}
	}
	for name, tool := range tools {
		if timed[name] > 0 {
			tool.AvgMs = elapsedTotal[name] / timed[name]
		}
		stats.Tools = append(stats.Tools, *tool)
	}
	for _, token := range tokens {
		stats.Tokens = append(stats.Tokens, *token)
	}
	for _, reason := range reasons {
		stats.Reasons = append(stats.Reasons, *reason)
	}
	sort.Slice(stats.Tools, func(i, j int) bool {
		a, b := stats.Tools[i], stats.Tools[j]
		return a.Calls > b.Calls || a.Calls == b.Calls && a.Tool < b.Tool
	})
	sort.Slice(stats.Tokens, func(i, j int) bool {
		a, b := stats.Tokens[i], stats.Tokens[j]
		return a.Calls+a.Limited+a.Denied > b.Calls+b.Limited+b.Denied || a.Calls+a.Limited+a.Denied == b.Calls+b.Limited+b.Denied && a.Token < b.Token
	})
	sort.Slice(stats.Reasons, func(i, j int) bool {
		a, b := stats.Reasons[i], stats.Reasons[j]
		return a.Count > b.Count || a.Count == b.Count && a.Reason < b.Reason
	})
	if len(stats.Reasons) > 10 {
		stats.Reasons = stats.Reasons[:10]
	}
	return stats
}

func containsString(list []string, value string) bool {
	for _, item := range list {
		if item == value {
			return true
		}
	}
	return false
}
