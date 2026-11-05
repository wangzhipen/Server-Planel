package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A turn the provider cuts off at its output limit is asked again with more
// room (twice at most); nothing from the cut-off turn runs.
func TestCutOffToolTurnIsRetriedWithMoreRoom(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cuts      int
		wantCalls int
		wantError bool
	}{{name: "recovers", cuts: 1, wantCalls: 2}, {name: "recovers on the last retry", cuts: 2, wantCalls: 3}, {name: "gives up after two retries", cuts: 99, wantCalls: 3, wantError: true}} {
		t.Run(tc.name, func(t *testing.T) {
			var limits []float64
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				var payload map[string]any
				_ = json.NewDecoder(request.Body).Decode(&payload)
				limit, _ := payload["max_tokens"].(float64)
				limits = append(limits, limit)
				writer.Header().Set("Content-Type", "text/event-stream")
				if len(limits) <= tc.cuts {
					_, _ = writer.Write([]byte(toolStream("length", `"{\"hostId\":"`)))
					return
				}
				_, _ = writer.Write([]byte(answerStream("all checked")))
			}))
			defer upstream.Close()
			service := cutOffTestService(t, upstream.URL, func() { t.Fatal("a cut-off tool call must not run") })
			var output strings.Builder
			err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查主机"}}}, &output)
			if len(limits) != tc.wantCalls || limits[1] != 2*limits[0] {
				t.Fatalf("limits=%v", limits)
			}
			if tc.wantError {
				if !errors.Is(err, ErrToolCallCutOff) {
					t.Fatalf("err=%v", err)
				}
				return
			}
			if err != nil || !strings.Contains(output.String(), `"type":"done"`) || !strings.Contains(output.String(), "checked") {
				t.Fatalf("err=%v output=%q", err, output.String())
			}
		})
	}
}

// A turn that is only reasoning (the limit ran out while thinking, or the
// model simply said nothing) is asked again instead of failing the chat.
func TestReasoningOnlyTurnIsAskedAgain(t *testing.T) {
	for _, finish := range []string{"length", "stop"} {
		t.Run(finish, func(t *testing.T) {
			calls := 0
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				calls++
				writer.Header().Set("Content-Type", "text/event-stream")
				if calls == 1 {
					_, _ = writer.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"思考中\"},\"finish_reason\":null}]}\n\ndata: {\"choices\":[{\"index\":0,\"delta\":{},\"finish_reason\":\"" + finish + "\"}]}\n\ndata: [DONE]\n\n"))
					return
				}
				_, _ = writer.Write([]byte(answerStream("all fine")))
			}))
			defer upstream.Close()
			service := cutOffTestService(t, upstream.URL, nil)
			var output strings.Builder
			err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查主机"}}}, &output)
			if err != nil || calls != 2 || !strings.Contains(output.String(), "fine") {
				t.Fatalf("err=%v calls=%d output=%q", err, calls, output.String())
			}
		})
	}
}

// Complete tool calls are run whatever finish reason the gateway reports,
// and an incomplete transport response stops without replay.
func TestToolTurnToleratesGatewayQuirks(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first string
	}{
		{name: "unknown finish reason", first: hostToolStream("insufficient_system_resource", `"{\"hostId\":\"host-1\"}"`)},
		{name: "broken stream", first: "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"\"}}]}\n\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls, ran := 0, 0
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				calls++
				writer.Header().Set("Content-Type", "text/event-stream")
				switch {
				case calls == 1:
					_, _ = writer.Write([]byte(tc.first))
				case calls == 2 && tc.name == "broken stream":
					_, _ = writer.Write([]byte(hostToolStream("tool_calls", `"{\"hostId\":\"host-1\"}"`)))
				default:
					_, _ = writer.Write([]byte(answerStream("done checking")))
				}
			}))
			defer upstream.Close()
			service := cutOffTestService(t, upstream.URL, func() { ran++ })
			var output strings.Builder
			err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查主机"}}}, &output)
			if tc.name == "broken stream" {
				if !errors.Is(err, ErrProviderOutcomeUnknown) || calls != 1 || ran != 0 {
					t.Fatalf("broken stream replayed: err=%v calls=%d ran=%d", err, calls, ran)
				}
				return
			}
			if err != nil || ran != 1 || !strings.Contains(output.String(), `"type":"done"`) {
				t.Fatalf("err=%v calls=%d ran=%d output=%q", err, calls, ran, output.String())
			}
		})
	}
}

// A model that goes quiet after running tools hands the turn back to the
// browser to continue with the evidence, instead of starting over without it.
func TestQuietTurnAfterToolsContinues(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		calls++
		writer.Header().Set("Content-Type", "text/event-stream")
		if calls == 1 {
			_, _ = writer.Write([]byte(hostToolStream("tool_calls", `"{\"hostId\":\"host-1\"}"`)))
			return
		}
		_, _ = writer.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"嗯\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer upstream.Close()
	service := cutOffTestService(t, upstream.URL, func() {})
	var output strings.Builder
	err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查主机"}}}, &output)
	if err != nil || calls != 3 || !strings.Contains(output.String(), "rounds_exhausted") {
		t.Fatalf("err=%v calls=%d output=%q", err, calls, output.String())
	}
}

func answerStream(text string) string {
	return "data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"" + text + "\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
}

func cutOffTestService(t *testing.T, url string, onInvoke func()) *Service {
	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: url, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	service.SetMCPBridge(MCPBridge{
		Tools: func(context.Context) []MCPTool {
			return []MCPTool{{Name: "linux.host.info", Description: "read host", ReadOnly: true, Parameters: map[string]any{"type": "object"}}}
		},
		Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) {
			if onInvoke == nil {
				t.Fatal("no tool should run")
			}
			onInvoke()
			return map[string]any{"ok": true}, nil
		},
	})
	return service
}

// hostToolStream is toolStream calling the registered linux.host.info tool.
func hostToolStream(finish, arguments string) string {
	return strings.ReplaceAll(toolStream(finish, arguments), `"host_diagnose"`, `"`+providerFunctionName("linux.host.info")+`"`)
}
