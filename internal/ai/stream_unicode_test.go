package ai

import (
	"encoding/json"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestReasoningFilterPreservesUnicodeInEveryEmittedDelta(t *testing.T) {
	cases := [][]string{
		{"主机名称：", "delivery", "实际 CPU 使用率", "正常。😀"},
		{"İ当前主机<TH", "INK>秘密内容</THI", "NK>就绪。"},
		{"开始<ana", "lysis>隐藏", "内容</analysis>", "完成✅"},
	}
	wants := []string{"主机名称：delivery实际 CPU 使用率正常。😀", "İ当前主机就绪。", "开始完成✅"}
	for i, chunks := range cases {
		var filter reasoningFilter
		var result strings.Builder
		check := func(delta string) {
			t.Helper()
			if !utf8.ValidString(delta) {
				t.Fatalf("case %d invalid UTF-8 delta %q", i, delta)
			}
			// Validate each JSON event, not just the recombined string: JSON
			// replaces split UTF-8 bytes before the browser can join them.
			encoded, err := json.Marshal(delta)
			if err != nil {
				t.Fatal(err)
			}
			var decoded string
			if err := json.Unmarshal(encoded, &decoded); err != nil {
				t.Fatal(err)
			}
			result.WriteString(decoded)
		}
		for _, chunk := range chunks {
			check(filter.Write(chunk))
		}
		check(filter.Flush())
		if result.String() != wants[i] {
			t.Fatalf("case %d got %q want %q", i, result.String(), wants[i])
		}
	}
}
