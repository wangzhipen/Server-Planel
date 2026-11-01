package ai

import (
	"strings"
	"testing"
)

func TestPrefaceHold(t *testing.T) {
	t.Run("words before a tool call go", func(t *testing.T) {
		hold := prefaceHold{}
		if out := hold.Write("I'll check the host's current state.\n\n"); out != "" {
			t.Fatalf("passed %q", out)
		}
		hold.Drop()
		if out := hold.Flush(); out != "" {
			t.Fatalf("flushed %q", out)
		}
	})
	t.Run("a short answer arrives whole at the end", func(t *testing.T) {
		hold := prefaceHold{}
		if out := hold.Write("收到"); out != "" {
			t.Fatalf("passed %q", out)
		}
		if out := hold.Flush(); out != "收到" {
			t.Fatalf("flushed %q", out)
		}
	})
	t.Run("a long answer is not held for long", func(t *testing.T) {
		hold := prefaceHold{}
		long := strings.Repeat("磁", prefaceLimit+1)
		if out := hold.Write(long); out != long {
			t.Fatalf("passed %q", out)
		}
		if out := hold.Write("盘"); out != "盘" {
			t.Fatalf("after passing: %q", out)
		}
	})
	t.Run("a second paragraph is an answer", func(t *testing.T) {
		hold := prefaceHold{}
		if out := hold.Write("没有问题。\n\n"); out != "" {
			t.Fatalf("passed %q", out)
		}
		if out := hold.Write("CPU 3%"); out != "没有问题。\n\nCPU 3%" {
			t.Fatalf("passed %q", out)
		}
	})
}

func TestCollectorKeepsTheLastWords(t *testing.T) {
	frame := func(kind, content string) []byte {
		return []byte(`data: {"type":"` + kind + `","content":"` + content + `"}` + "\n\n")
	}
	collector := &eventCollector{}
	_, _ = collector.Write(frame("delta", "I'll start with the overview."))
	_, _ = collector.Write(frame("tool.started", ""))
	_, _ = collector.Write(frame("delta", "没有发现问题"))
	if got := collector.content(); got != "没有发现问题" {
		t.Fatalf("report = %q", got)
	}
	silent := &eventCollector{}
	_, _ = silent.Write(frame("delta", "只有这一段"))
	_, _ = silent.Write(frame("tool.started", ""))
	if got := silent.content(); got != "只有这一段" {
		t.Fatalf("a run with nothing after its last tool lost its text: %q", got)
	}
}

func TestReportLanguageRule(t *testing.T) {
	if ReportLanguageRule("en-US") == "" {
		t.Fatal("English needs asking for: the prompts are in Chinese")
	}
	if ReportLanguageRule("zh-CN") != "" || ReportLanguageRule("") != "" {
		t.Fatal("Chinese is what the prompts produce already")
	}
}
