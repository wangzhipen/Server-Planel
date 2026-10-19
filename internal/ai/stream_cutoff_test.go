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

// A turn the provider cuts off at its output limit is asked again once with
// more room; nothing from the cut-off turn runs.
func TestCutOffToolTurnIsRetriedWithMoreRoom(t *testing.T) {
	for _, tc := range []struct {
		name      string
		cutTwice  bool
		wantError bool
	}{{name: "recovers", cutTwice: false}, {name: "gives up after one retry", cutTwice: true, wantError: true}} {
		t.Run(tc.name, func(t *testing.T) {
			var limits []float64
			upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				var payload map[string]any
				_ = json.NewDecoder(request.Body).Decode(&payload)
				limit, _ := payload["max_tokens"].(float64)
				limits = append(limits, limit)
				writer.Header().Set("Content-Type", "text/event-stream")
				if len(limits) == 1 || tc.cutTwice {
					_, _ = writer.Write([]byte(toolStream("length", `"{\"hostId\":"`)))
					return
				}
				_, _ = writer.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"content\":\"all checked\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
			}))
			defer upstream.Close()
			service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
			service.SetMCPBridge(MCPBridge{
				Tools: func(context.Context) []MCPTool {
					return []MCPTool{{Name: "linux.host.info", Description: "read host", ReadOnly: true, Parameters: map[string]any{"type": "object"}}}
				},
				Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) {
					t.Fatal("a cut-off tool call must not run")
					return nil, nil
				},
			})
			var output strings.Builder
			err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查主机"}}}, &output)
			if len(limits) != 2 || limits[1] != 2*limits[0] {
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
