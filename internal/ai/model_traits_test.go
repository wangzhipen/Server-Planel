package ai

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestTraitsForModelFamilies(t *testing.T) {
	for model, want := range map[string]string{
		"deepseek-reasoner":            ThinkingAlways,
		"deepseek-ai/DeepSeek-R1":      ThinkingAlways,
		"qwq-32b":                      ThinkingAlways,
		"kimi-k2-thinking":             ThinkingAlways,
		"o3-mini":                      ThinkingEffort,
		"gpt-5":                        ThinkingEffort,
		"qwen3-235b-a22b":              ThinkingToggle,
		"qwen-plus":                    ThinkingToggle,
		"glm-4.5":                      ThinkingToggle,
		"doubao-seed-1-6-250615":       ThinkingToggle,
		"deepseek-chat":                ThinkingNone,
		"gpt-4o-mini":                  ThinkingNone,
		"Pro/Qwen/Qwen2.5-7B-Instruct": ThinkingNone,
	} {
		if got := TraitsForModel(model).Thinking; got != want {
			t.Errorf("%s: thinking=%q want %q", model, got, want)
		}
	}
	if modes := TraitsForModel("deepseek-reasoner").Modes; len(modes) != 2 || modes[0] != ModeStandard {
		t.Errorf("an always-thinking model must not offer fast mode: %v", modes)
	}
}

func TestNormalizeModeKeepsTheOldFlag(t *testing.T) {
	if NormalizeMode("", true) != ModeDeep || NormalizeMode("", false) != ModeStandard || NormalizeMode("FAST", true) != ModeFast || NormalizeMode("bogus", false) != ModeStandard {
		t.Fatal("mode normalization changed")
	}
}

func TestApplyModePayload(t *testing.T) {
	payload := map[string]any{"stream": true}
	applyModePayload(payload, "qwen3-32b", ModeDeep)
	if payload["enable_thinking"] != true || payload["max_tokens"] != 32768 {
		t.Fatalf("qwen deep: %v", payload)
	}
	payload = map[string]any{"stream": false}
	applyModePayload(payload, "qwen3-32b", ModeDeep)
	if payload["enable_thinking"] != false {
		t.Fatalf("DashScope rejects thinking on non-streaming calls: %v", payload)
	}
	payload = map[string]any{"stream": true}
	applyModePayload(payload, "glm-4.5", ModeFast)
	if thinking, _ := payload["thinking"].(map[string]any); thinking["type"] != "disabled" {
		t.Fatalf("glm fast: %v", payload)
	}
	payload = map[string]any{}
	applyModePayload(payload, "gpt-5-mini", ModeFast)
	if payload["reasoning_effort"] != "minimal" || payload["temperature"] != nil || payload["max_tokens"] != nil {
		t.Fatalf("gpt-5 fast: %v", payload)
	}
	payload = map[string]any{}
	applyModePayload(payload, "gpt-4o", ModeStandard)
	if payload["max_tokens"] != 8192 || payload["enable_thinking"] != nil || payload["thinking"] != nil || payload["reasoning_effort"] != nil {
		t.Fatalf("an unknown family must get no provider-specific switch: %v", payload)
	}
}

func streamEvents(t *testing.T, raw string) (answer, reasoning string) {
	t.Helper()
	var output bytes.Buffer
	var assistant strings.Builder
	if err := consumeSSEStream(strings.NewReader(raw), &output, &assistant, nil, nil); err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(output.String(), "\n") {
		if !strings.HasPrefix(line, "data: ") {
			continue
		}
		var event streamEvent
		if json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &event) != nil {
			continue
		}
		answer += event.Content
		reasoning += event.Reasoning
	}
	if assistant.String() != answer {
		t.Fatalf("persisted answer %q differs from streamed %q", assistant.String(), answer)
	}
	return answer, reasoning
}

func TestStreamSeparatesReasoning(t *testing.T) {
	answer, reasoning := streamEvents(t, `data: {"choices":[{"delta":{"reasoning_content":"先看负载"}}]}
data: {"choices":[{"delta":{"reasoning_content":"，再看内存"}}]}
data: {"choices":[{"delta":{"content":"负载正常。"}}]}
data: [DONE]
`)
	if answer != "负载正常。" || reasoning != "先看负载，再看内存" {
		t.Fatalf("answer=%q reasoning=%q", answer, reasoning)
	}
	answer, reasoning = streamEvents(t, `data: {"choices":[{"delta":{"content":"<thi"}}]}
data: {"choices":[{"delta":{"content":"nk>检查磁盘使用"}}]}
data: {"choices":[{"delta":{"content":"率</think>磁盘还剩 40%。"}}]}
data: [DONE]
`)
	if answer != "磁盘还剩 40%。" || reasoning != "检查磁盘使用率" {
		t.Fatalf("think tags: answer=%q reasoning=%q", answer, reasoning)
	}
}
