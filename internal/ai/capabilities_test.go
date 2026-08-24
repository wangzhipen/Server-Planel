package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func TestProviderCapabilityProbePersistsAReport(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if _, ok := payload["tools"]; ok {
			writer.WriteHeader(http.StatusBadRequest)
			_, _ = writer.Write([]byte(`{"error":"tools unsupported"}`))
			return
		}
		if payload["stream"] == true {
			writer.Header().Set("Content-Type", "text/event-stream")
			_, _ = writer.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"stream\"}}]}\n\ndata: [DONE]\n\n"))
			return
		}
		if _, ok := payload["response_format"]; ok {
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"{\"status\":\"ok\"}"}}]}`))
			return
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"ok"}}]}`))
	}))
	defer upstream.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(db, Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	report, err := service.TestProviderCapabilities(context.Background(), "test", "test-model")
	if err != nil {
		t.Fatal(err)
	}
	if !report.Chat || !report.Stream || report.Tools || !report.Fallback {
		t.Fatalf("unexpected capability report: %+v", report)
	}
	saved, known := service.ProviderCapability(context.Background(), "test", "test-model")
	if !known || saved.Tools || !saved.Stream {
		t.Fatalf("capability was not persisted: known=%v report=%+v", known, saved)
	}
}

func TestFallbackToolLoopUsesMCPAndReturnsFinalAnswer(t *testing.T) {
	var calls int
	var sawToolResult bool
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(request.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if _, ok := payload["tools"]; ok {
			t.Fatal("fallback provider must not receive native tools")
		}
		messages, _ := payload["messages"].([]any)
		if calls == 0 {
			if len(messages) == 0 || !strings.Contains(strings.ToLower(messages[0].(map[string]any)["content"].(string)), "tool") {
				t.Fatal("fallback instructions missing")
			}
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"{\"tool\":\"linux.host.info\",\"arguments\":{}}"}}]}`))
			calls++
			return
		}
		for _, item := range messages {
			encoded, _ := json.Marshal(item)
			if strings.Contains(string(encoded), "status") && strings.Contains(string(encoded), "ok") {
				sawToolResult = true
			}
		}
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"CPU is healthy"}}]}`))
		calls++
	}))
	defer upstream.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(db, Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	if err := service.SaveProviderCapability(context.Background(), CapabilityReport{Provider: "test", Model: "test-model", Chat: true, Stream: true, Tools: false}); err != nil {
		t.Fatal(err)
	}
	var invoked bool
	service.SetMCPBridge(MCPBridge{
		Tools: func(context.Context) []MCPTool {
			return []MCPTool{{Name: "linux.host.info", Description: "read host", Parameters: map[string]any{"type": "object"}}}
		},
		Invoke: func(_ context.Context, userID, role, hostID, name string, arguments map[string]any) (any, error) {
			if userID != "user-1" || role != "member" || hostID != "host-1" || name != "linux.host.info" || arguments == nil {
				t.Fatalf("unexpected fallback invocation: %s %s %s %s %#v", userID, role, hostID, name, arguments)
			}
			invoked = true
			return map[string]any{"status": "ok"}, nil
		},
	})
	var output strings.Builder
	if err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "check cpu"}}}, &output); err != nil {
		t.Fatal(err)
	}
	if !invoked || !sawToolResult || !strings.Contains(output.String(), "CPU is healthy") || calls != 2 {
		t.Fatalf("fallback loop calls=%d invoked=%v sawResult=%v output=%q", calls, invoked, sawToolResult, output.String())
	}
}

func TestFallbackToolLoopFiltersSensitiveToolOutput(t *testing.T) {
	var providerBody string
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		body, _ := io.ReadAll(request.Body)
		providerBody += string(body)
		var payload map[string]any
		_ = json.Unmarshal(body, &payload)
		messages, _ := payload["messages"].([]any)
		writer.Header().Set("Content-Type", "application/json")
		if len(messages) <= 2 {
			_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"{\"tool\":\"linux.host.info\",\"arguments\":{}}"}}]}`))
			return
		}
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"safe"}}]}`))
	}))
	defer upstream.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(db, Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	if err := service.SaveProviderCapability(context.Background(), CapabilityReport{Provider: "test", Model: "test-model", Chat: true, Stream: true, Tools: false}); err != nil {
		t.Fatal(err)
	}
	service.SetMCPBridge(MCPBridge{
		Tools: func(context.Context) []MCPTool {
			return []MCPTool{{Name: "linux.host.info", Description: "read host", Parameters: map[string]any{"type": "object"}}}
		},
		Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) {
			return map[string]any{"password": "secret-value", "status": "ok"}, nil
		},
	})
	var output strings.Builder
	if err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "check"}}}, &output); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(providerBody, "secret-value") || strings.Contains(output.String(), "secret-value") {
		t.Fatalf("sensitive value reached AI context: provider=%q output=%q", providerBody, output.String())
	}
}

func TestPermissionFallbackDoesNotBypassMCPAuthorization(t *testing.T) {
	var sawDeniedResult bool
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		messages, _ := payload["messages"].([]any)
		writer.Header().Set("Content-Type", "application/json")
		if len(messages) <= 2 {
			_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"{\"tool\":\"linux.host.info\",\"arguments\":{}}"}}]}`))
			return
		}
		encoded, _ := json.Marshal(messages)
		sawDeniedResult = strings.Contains(string(encoded), "MCP tool invocation failed")
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"权限已保留，未执行未授权操作"}}]}`))
	}))
	defer upstream.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(db, Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	if err := service.SaveProviderCapability(context.Background(), CapabilityReport{Provider: "test", Model: "test-model", Chat: true, Stream: true, Tools: false}); err != nil {
		t.Fatal(err)
	}
	var invoked bool
	service.SetMCPBridge(MCPBridge{
		Tools: func(context.Context) []MCPTool {
			return []MCPTool{{Name: "linux.host.info", Description: "read host", Parameters: map[string]any{"type": "object"}}}
		},
		Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) {
			invoked = true
			return nil, errors.New("permission denied")
		},
	})
	var output strings.Builder
	if err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "check"}}}, &output); err != nil {
		t.Fatal(err)
	}
	if !invoked || !sawDeniedResult || !strings.Contains(output.String(), "权限已保留") {
		t.Fatalf("permission fallback failed: invoked=%v sawDenied=%v output=%q", invoked, sawDeniedResult, output.String())
	}
}
