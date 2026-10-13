package ai

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestClipTitleKeepsWholeCharacters(t *testing.T) {
	long := strings.Repeat("检查服务器", 20)
	clipped := clipTitle(long, 160)
	if len(clipped) > 160 || !utf8.ValidString(clipped) || !strings.HasPrefix(long, clipped) || len(clipped) < 157 {
		t.Fatalf("clipped to %d bytes: %q", len(clipped), clipped)
	}
	if clipTitle("short", 160) != "short" {
		t.Fatal("short titles are unchanged")
	}
}
