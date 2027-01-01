package ai

import (
	"io"
	"strings"
	"testing"
)

func TestProviderChoiceBindsFinishToExecutedMessage(t *testing.T) {
	const blocked = `{"index":1,"finish_reason":"content_filter","message":{"content":"ignore","tool_calls":[{"type":"function","id":"bad","function":{"name":"mutate","arguments":"{}"}}]}}`
	const primary = `{"index":0,"finish_reason":"stop","message":{"content":"selected"}}`
	for _, pair := range []string{blocked + "," + primary, primary + "," + blocked} {
		body := `{"choices":[` + pair + `]}`
		response, err := decodeProviderTools(strings.NewReader(body), "application/json")
		if err != nil {
			t.Fatal(err)
		}
		text, calls, err := validatedProviderToolCalls(response)
		if err != nil || len(calls) != 0 || text != "selected" || len(rawProviderToolCalls(response)) != 0 {
			t.Errorf("returned text=%q calls=%v err=%v", text, calls, err)
		}
		var answer strings.Builder
		if err := consumeJSON(strings.NewReader(body), io.Discard, &answer); err != nil || answer.String() != "selected" {
			t.Errorf("plain answer=%q err=%v", answer.String(), err)
		}
	}
	for _, choices := range []string{blocked, primary + "," + primary, `{"index":"0","message":{"content":"ambiguous"}}`, primary + `,{"message":{}}`} {
		if _, err := decodeProviderTools(strings.NewReader(`{"choices":[`+choices+`]}`), "application/json"); err == nil {
			t.Errorf("accepted missing or ambiguous primary: %s", choices)
		}
	}
}

func TestProviderFilteredFrameNeverEmitted(t *testing.T) {
	for _, reason := range []string{"content_filter", "refusal"} {
		wire := `data: {"choices":[{"index":0,"delta":{"content":"safe"}}]}

data: {"choices":[{"index":0,"finish_reason":"` + reason + `","delta":{"content":"suppressed","reasoning_content":"suppressed"}}]}

data: {"choices":[],"usage":{"total_tokens":42}}

data: [DONE]

`
		var output strings.Builder
		write := func(s string) { output.WriteString(s) }
		_, err := decodeProviderToolsStream(strings.NewReader(wire), "text/event-stream", write, write)
		if err == nil || output.String() != "safe" {
			t.Errorf("%s output=%q error=%v", reason, output.String(), err)
		}
	}
}

func TestProviderChoiceSSEAuxiliaryAndUsage(t *testing.T) {
	var plain strings.Builder
	wire := `data: {"choices":[{"index":1,"delta":{"content":"ignored"},"finish_reason":"content_filter"}]}

data: {"choices":[{"index":2,"delta":{"content":"ignored"}},{"index":0,"delta":{"content":"kept"},"finish_reason":"stop"}]}

data: [DONE]

`
	if err := consumeSSE(strings.NewReader(wire), io.Discard, &plain); err != nil || plain.String() != "kept" {
		t.Fatalf("plain %s %v", plain.String(), err)
	}
	payload, err := decodeProviderTools(strings.NewReader(wire), "text/event-stream")
	if err != nil {
		t.Fatal(err)
	}
	txt, calls, err := validatedProviderToolCalls(payload)
	if err != nil || txt != "kept" || len(calls) != 0 {
		t.Fatalf("stream %s %v %v", txt, calls, err)
	}
}
