package ai

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestCompactToolMessagesShrinksOnlyLongToolResults(t *testing.T) {
	long := strings.Repeat("日志", 2000)
	messages := []map[string]any{
		{"role": "user", "content": long},
		{"role": "tool", "content": long},
		{"role": "tool", "content": "short"},
	}
	compactToolMessages(messages, 1500)
	if messages[0]["content"] != long || messages[2]["content"] != "short" {
		t.Fatalf("only long tool results may change: %#v", messages)
	}
	var compacted map[string]any
	if err := json.Unmarshal([]byte(messages[1]["content"].(string)), &compacted); err != nil {
		t.Fatal(err)
	}
	if compacted["compacted"] != true || len(compacted["preview"].(string)) > 1500 || !strings.HasPrefix(long, compacted["preview"].(string)) {
		t.Fatalf("compacted = %#v", compacted)
	}
}

func TestCachedTokensReadsProviderFields(t *testing.T) {
	for _, usage := range []map[string]any{
		{"prompt_cache_hit_tokens": 120.0},
		{"cache_read_input_tokens": 120.0},
		{"prompt_tokens_details": map[string]any{"cached_tokens": 120.0}},
	} {
		if got := cachedTokens(usage); got != 120 {
			t.Fatalf("cachedTokens(%v) = %d", usage, got)
		}
	}
}
