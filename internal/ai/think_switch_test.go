package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// After its planning round a standard-mode turn switches thinking off,
// trying the gateway's switches until one is accepted and works.
func TestStandardModeLearnsToSwitchThinkingOff(t *testing.T) {
	var log []string
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		_, rejected := payload["thinking"]
		_, works := payload["chat_template_kwargs"]
		switch {
		case rejected:
			log = append(log, "thinking:400")
			writer.WriteHeader(http.StatusBadRequest)
			return
		case works:
			log = append(log, "kwargs")
		default:
			log = append(log, "plain")
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		thought := ""
		if !works {
			thought = "data: {\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"thinking\"}}]}\n\n"
		}
		if len(log) <= 2 {
			_, _ = writer.Write([]byte(thought + hostToolStream("tool_calls", `"{\"hostId\":\"host-1\"}"`)))
			return
		}
		_, _ = writer.Write([]byte(thought + answerStream("ok")))
	}))
	defer upstream.Close()
	service := cutOffTestService(t, upstream.URL, func() {})
	var output strings.Builder
	err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", Mode: ModeStandard, HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查主机"}}}, &output)
	if err != nil {
		t.Fatal(err)
	}
	// plan (thinks) → tools → thinking switch rejected → next switch works.
	if strings.Join(log, ",") != "plain,thinking:400,kwargs" {
		t.Fatalf("requests=%v", log)
	}
	if state := service.thinkState("test", "test-model"); state.variant != 1 || !state.works {
		t.Fatalf("learned %+v", state)
	}
	// Deep mode keeps thinking.
	log = nil
	output.Reset()
	if err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", Mode: ModeDeep, HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "再查"}}}, &output); err != nil {
		t.Fatal(err)
	}
	for _, entry := range log {
		if entry != "plain" {
			t.Fatalf("deep mode switched thinking off: %v", log)
		}
	}
}
