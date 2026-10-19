package ai

import "testing"

// Text is shown as it arrives; only a tail that may be a tag is held back.
func TestReasoningFilterDoesNotHoldTheLastWords(t *testing.T) {
	var filter reasoningFilter
	if got := filter.Write("磁盘占用正常。"); got != "磁盘占用正常。" {
		t.Fatalf("held back: %q", got)
	}
	if got := filter.Write("下一步<thi"); got != "下一步" {
		t.Fatalf("partial tag: %q", got)
	}
	if got := filter.Write("nk>想法</think>结论"); got != "结论" {
		t.Fatalf("after tag: %q", got)
	}
	if got := filter.Write(" a<b 比较"); got != " a<b 比较" {
		t.Fatalf("plain '<': %q", got)
	}
	if hidden := filter.TakeHidden(); hidden != "想法" {
		t.Fatalf("hidden: %q", hidden)
	}
}
