package ai

import (
	"strings"
	"testing"
)

func toolStream(finish string, arguments string) string {
	return "data: " + `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"id":"call_1","type":"function","function":{"name":"host_diagnose","arguments":""}}]}}]}` + "\n\n" +
		"data: " + `{"choices":[{"index":0,"delta":{"tool_calls":[{"index":0,"function":{"arguments":` + arguments + `}}]},"finish_reason":"` + finish + `"}]}` + "\n\n" +
		"data: [DONE]\n\n"
}

func TestToolCallsEndingWithStopAreAccepted(t *testing.T) {
	for _, finish := range []string{"tool_calls", "stop", "function_call"} {
		response, err := decodeProviderToolsStream(strings.NewReader(toolStream(finish, `"{\"hostId\":\"h1\"}"`)), "text/event-stream", nil, nil)
		if err != nil {
			t.Fatalf("%s: %v", finish, err)
		}
		message := response["choices"].([]any)[0].(map[string]any)["message"].(map[string]any)
		if calls := message["tool_calls"].([]any); len(calls) != 1 {
			t.Fatalf("%s: calls=%v", finish, calls)
		}
	}
}

func TestCutOffOrIncompleteToolCallsNeverRun(t *testing.T) {
	if _, err := decodeProviderToolsStream(strings.NewReader(toolStream("length", `"{\"hostId\":\"h1\"}"`)), "text/event-stream", nil, nil); err == nil || !strings.Contains(err.Error(), "cut") {
		t.Fatalf("length: %v", err)
	}
	if _, err := decodeProviderToolsStream(strings.NewReader(toolStream("content_filter", `"{\"hostId\":\"h1\"}"`)), "text/event-stream", nil, nil); err == nil {
		t.Fatal("content_filter accepted")
	}
	if _, err := decodeProviderToolsStream(strings.NewReader(toolStream("stop", `"{\"hostId\":"`)), "text/event-stream", nil, nil); err == nil {
		t.Fatal("truncated arguments accepted")
	}
}
