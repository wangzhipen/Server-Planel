package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"regexp"
	"strings"
	"testing"
)

func TestProviderFunctionNamesAreLegalDistinctAndBounded(t *testing.T) {
	seen := map[string]bool{}
	for _, name := range []string{"host.info", "host_info", "host-info", "linux.host.info", strings.Repeat("a", 300), "主机.信息"} {
		alias := providerFunctionName(name)
		if len(alias) > 64 || !regexp.MustCompile(`^[A-Za-z0-9_-]+$`).MatchString(alias) || seen[alias] {
			t.Fatalf("invalid or colliding alias: %s", alias)
		}
		seen[alias] = true
	}
}

func TestDecodeRealLingYunStructuredToolStream(t *testing.T) {
	data, err := os.ReadFile("testdata/lingyun-native-tool.sse")
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := decodeProviderTools(strings.NewReader(string(data)), "text/event-stream")
	if err != nil {
		t.Fatal(err)
	}
	content, calls := providerToolCalls(decoded)
	if content != "" || len(calls) != 1 || calls[0].Name != "host_info" || calls[0].ID == "" || len(calls[0].Arguments) != 0 {
		t.Fatalf("content=%q calls=%+v", content, calls)
	}
	for _, truncated := range []string{strings.ReplaceAll(string(data), "data: [DONE]", ""), strings.ReplaceAll(string(data), `"finish_reason":"tool_calls"`, `"finish_reason":null`), strings.ReplaceAll(string(data), `"arguments":"{}"`, `"arguments":"{"`)} {
		if _, err := decodeProviderTools(strings.NewReader(truncated), "text/event-stream"); err == nil {
			t.Fatal("incomplete native call was accepted")
		}
	}
}

func TestNativeStreamAliasesInvokeCanonicalToolAndReturnResult(t *testing.T) {
	fixture, err := os.ReadFile("testdata/lingyun-native-tool.sse")
	if err != nil {
		t.Fatal(err)
	}
	rounds, invocations := 0, 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if json.NewDecoder(r.Body).Decode(&payload) != nil {
			t.Error("invalid request")
			return
		}
		rounds++
		if rounds == 1 {
			tools := payload["tools"].([]any)
			fn := tools[0].(map[string]any)["function"].(map[string]any)
			if fn["name"] != providerFunctionName("host.info") {
				t.Error("canonical MCP name leaked to provider")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte(strings.ReplaceAll(string(fixture), "host_info", fn["name"].(string))))
			return
		}
		messages := payload["messages"].([]any)
		last := messages[len(messages)-1].(map[string]any)
		if last["role"] != "tool" || !strings.Contains(last["content"].(string), "web01-fixture") {
			t.Error("tool result missing in second round")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"web01-fixture verified"}}]}`))
	}))
	defer upstream.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(db, Config{ProviderID: "test", BaseURL: upstream.URL, Model: "gpt-5.5", APIKey: "fixture", AllowHTTP: true, AllowPrivate: true})
	if err := service.SaveProviderCapability(context.Background(), CapabilityReport{Provider: "test", Model: "gpt-5.5", Chat: true, Stream: true, Tools: true}); err != nil {
		t.Fatal(err)
	}
	service.SetMCPBridge(MCPBridge{
		Tools: func(context.Context) []MCPTool {
			return []MCPTool{{Name: "host.info", ReadOnly: true, Parameters: map[string]any{"type": "object"}}}
		},
		Invoke: func(_ context.Context, user, role, host, name string, args map[string]any) (any, error) {
			invocations++
			if host != "host-fixture" || name != "host.info" {
				t.Fatal("tool targeted the wrong host or canonical tool")
			}
			return map[string]any{"hostname": "web01-fixture"}, nil
		},
	})
	var output strings.Builder
	err = service.Stream(context.Background(), "user-fixture", ChatRequest{HostID: "host-fixture", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "检查主机，必须调用 host.info"}}}, &output)
	if err != nil || invocations != 1 || rounds != 2 || !strings.Contains(output.String(), `"type":"tool_result"`) || !strings.Contains(output.String(), "web01-fixture verified") {
		t.Fatalf("err=%v calls=%d rounds=%d output=%s", err, invocations, rounds, output.String())
	}
}
