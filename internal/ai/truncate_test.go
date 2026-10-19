package ai

import (
	"strings"
	"testing"
	"unicode/utf8"
)

// Text cut for storage stays valid UTF-8; PostgreSQL rejects half a character
// (this is what made conversation summaries fail on Chinese chats).
func TestTruncateKeepsWholeCharacters(t *testing.T) {
	value := strings.Repeat("磁盘", 3000)
	for limit := 1; limit < 20; limit++ {
		cut := truncate(value, limit)
		if !utf8.ValidString(cut) || len(cut) > limit {
			t.Fatalf("limit %d: %q", limit, cut)
		}
	}
	summary := BuildBoundedSummary([]Message{{Role: "user", Content: strings.Repeat("检查磁盘", 400)}, {Role: "assistant", Content: strings.Repeat("磁盘使用率", 400)}}, "host-1")
	if !utf8.ValidString(summary) {
		t.Fatal("summary is not valid UTF-8")
	}
}
