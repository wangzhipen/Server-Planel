package ai

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	_ "modernc.org/sqlite"
)

func testKey() string { return "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=" }

func TestSecretBoxSealOpenRoundtrip(t *testing.T) {
	box, err := NewSecretBox(testKey())
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := box.Seal("sk-super-secret-key")
	if err != nil {
		t.Fatal(err)
	}
	if sealed == "" || sealed == "sk-super-secret-key" {
		t.Fatalf("seal must produce ciphertext, got %q", sealed)
	}
	opened, err := box.Open(sealed)
	if err != nil || opened != "sk-super-secret-key" {
		t.Fatalf("open roundtrip failed: %v %q", err, opened)
	}
}

func TestMaskAndRedact(t *testing.T) {
	if got := Mask("sk-abcdefgh1234"); got == "" || strings.Contains(got, "abcdefgh") {
		t.Fatalf("mask leaked secret: %q", got)
	}
	if got := redact("error with sk-secret inside", "sk-secret"); !strings.Contains(got, "[REDACTED]") || strings.Contains(got, "sk-secret") {
		t.Fatalf("redact failed: %q", got)
	}
}

func TestReasoningFilterHandlesSplitProviderTags(t *testing.T) {
	filter := reasoningFilter{}
	var visible strings.Builder
	for _, chunk := range []string{"visible<thi", "nk>hidden</thi", "nk> after"} {
		visible.WriteString(filter.Write(chunk))
	}
	visible.WriteString(filter.Flush())
	if visible.String() != "visible after" {
		t.Fatalf("reasoning filter output = %q", visible.String())
	}
}

func TestProviderStoreSaveListRedacted(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	box, _ := NewSecretBox(testKey())
	store := NewProviderStore(db, box)
	pub, err := store.Save(context.Background(), "", ProviderInput{Name: "dash", Kind: KindDashScope, BaseURL: "https://dashscope.example.com/v1", Model: "qwen-plus", APIKey: "sk-plaintext-key-abcdef"})
	if err != nil {
		t.Fatal(err)
	}
	if !pub.HasKey || pub.KeyHint == "" || strings.Contains(pub.KeyHint, "plaintext") {
		t.Fatalf("public projection must be redacted: %+v", pub)
	}
	list := store.List(context.Background())
	if len(list) != 1 {
		t.Fatalf("expected 1 provider, got %d", len(list))
	}
	encoded, _ := jsonMarshalProvider(list[0])
	if strings.Contains(encoded, "sk-plaintext-key-abcdef") {
		t.Fatalf("list leaked plaintext key: %s", encoded)
	}
	// internal decrypt works for streaming
	stored, err := store.Decrypted(context.Background(), pub.ID)
	if err != nil || stored.APIKeyEnc != "sk-plaintext-key-abcdef" {
		t.Fatalf("decrypted key mismatch: %v", err)
	}
	if err := store.Delete(context.Background(), pub.ID); err != nil {
		t.Fatal(err)
	}
	if len(store.List(context.Background())) != 0 {
		t.Fatalf("delete failed")
	}
}

func TestProviderStoreRequiresHTTPSByDefault(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	box, _ := NewSecretBox(testKey())
	store := NewProviderStore(db, box)
	if _, err := store.Save(context.Background(), "", ProviderInput{Name: "insecure", BaseURL: "http://provider.example", Model: "model", APIKey: "secret"}); err == nil || !strings.Contains(err.Error(), "HTTPS") {
		t.Fatalf("HTTP provider should be rejected, got %v", err)
	}
}

func jsonMarshalProvider(v ProviderPublic) (string, error) {
	b, err := json.Marshal(v)
	return string(b), err
}

func TestProviderStoreEnabledStateIsPersistedAndFailsClosed(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	box, _ := NewSecretBox(testKey())
	store := NewProviderStore(db, box)
	disabled := false
	provider, err := store.Save(context.Background(), "", ProviderInput{Name: "disabled", BaseURL: "https://example.invalid/v1", Model: "model", APIKey: "secret", Enabled: &disabled})
	if err != nil {
		t.Fatal(err)
	}
	if provider.Enabled {
		t.Fatal("provider should be disabled")
	}
	if _, err := store.Decrypted(context.Background(), provider.ID); err != ErrProviderUnavailable {
		t.Fatalf("disabled provider should fail closed, got %v", err)
	}
	enabled := true
	updated, err := store.Save(context.Background(), provider.ID, ProviderInput{Name: "disabled", BaseURL: "https://example.invalid/v1", Model: "model", Enabled: &enabled})
	if err != nil {
		t.Fatal(err)
	}
	if !updated.Enabled || !store.List(context.Background())[0].Enabled {
		t.Fatal("provider enable state was not persisted")
	}
}

func TestProviderFailureClassificationIsSafe(t *testing.T) {
	if classifyProviderFailure(http.StatusUnauthorized, `{"error":"secret details"}`) != ErrProviderAuth {
		t.Fatal("401 should classify as authentication failure")
	}
	if classifyProviderFailure(http.StatusForbidden, "quota exhausted") != ErrProviderQuota {
		t.Fatal("403 should classify as quota failure")
	}
	if classifyProviderFailure(http.StatusNotFound, "model missing") != ErrProviderModel {
		t.Fatal("404 should classify as model failure")
	}
}

func TestStreamUsesRegistryProviderAndRedactsKey(t *testing.T) {
	const secret = "sk-registry-key-xyz"
	var gotAuth string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotAuth = r.Header.Get("Authorization")
		w.Header().Set("Content-Type", "text/event-stream")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"hello\"}}]}\n\n"))
		w.Write([]byte("data: [DONE]\n\n"))
	}))
	defer upstream.Close()

	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	box, _ := NewSecretBox(testKey())
	store := NewProviderStoreWithPolicy(db, box, true, true)
	pub, err := store.Save(context.Background(), "", ProviderInput{Name: "reg", Kind: KindOpenAI, BaseURL: upstream.URL, Model: "test-model", APIKey: secret})
	if err != nil {
		t.Fatal(err)
	}

	service := NewService(db, Config{AllowHTTP: true, AllowPrivate: true})
	service.SetProviderStore(store)

	var out strings.Builder
	err = service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: pub.ID, Messages: []ChatMessage{{Role: "user", Content: "hi"}}}, &out)
	if err != nil {
		t.Fatalf("stream failed: %v", err)
	}
	if gotAuth != "Bearer "+secret {
		t.Fatalf("provider auth not from registry: %q", gotAuth)
	}
	if !strings.Contains(out.String(), "hello") {
		t.Fatalf("stream output missing delta: %q", out.String())
	}
	if strings.Contains(out.String(), secret) {
		t.Fatalf("stream leaked key")
	}
}

func TestStreamFailsClosedWithoutProvider(t *testing.T) {
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(db, Config{})
	var out strings.Builder
	if err := service.Stream(context.Background(), "user-1", ChatRequest{Messages: []ChatMessage{{Role: "user", Content: "hi"}}}, &out); err == nil {
		t.Fatalf("expected fail-closed without provider")
	}
}

func TestStreamInvokesReadOnlyMCPToolLoop(t *testing.T) {
	var requests []map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		requests = append(requests, payload)
		w.Header().Set("Content-Type", "application/json")
		if len(requests) == 1 {
			_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"","tool_calls":[{"id":"call-1","type":"function","function":{"name":"` + providerFunctionName("linux.host.info") + `","arguments":"{}"}}]}}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"<think>internal reasoning</think>CPU is healthy"}}]}`))
	}))
	defer upstream.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(db, Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	if err := service.SaveProviderCapability(context.Background(), CapabilityReport{Provider: "test", Model: "test-model", Chat: true, Stream: true, Tools: true}); err != nil {
		t.Fatal(err)
	}
	service.SetMCPBridge(MCPBridge{
		Tools: func(context.Context) []MCPTool {
			return []MCPTool{{Name: "linux.host.info", Description: "read host", ReadOnly: true, Parameters: map[string]any{"type": "object"}}}
		},
		Invoke: func(_ context.Context, userID, role, hostID, name string, args map[string]any) (any, error) {
			if userID != "user-1" || role != "member" || hostID != "host-1" || name != "linux.host.info" || args == nil {
				t.Fatalf("unexpected tool invocation: %s %s %s %s %#v", userID, role, hostID, name, args)
			}
			return map[string]any{"cpu": "2"}, nil
		},
	})
	var out strings.Builder
	err = service.Stream(context.Background(), "user-1", ChatRequest{HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "check cpu"}}}, &out)
	if err != nil {
		t.Fatalf("MCP stream failed: %v", err)
	}
	if len(requests) != 2 || !strings.Contains(out.String(), "CPU is healthy") || strings.Contains(out.String(), "internal reasoning") || strings.Contains(out.String(), "<think>") || !strings.Contains(out.String(), `"type":"tool_result"`) || !strings.Contains(out.String(), `"cpu":"2"`) {
		t.Fatalf("tool loop requests=%d output=%q", len(requests), out.String())
	}
	if _, ok := requests[0]["tools"]; !ok {
		t.Fatalf("provider payload missing tools: %#v", requests[0])
	}
}

func TestGPT5MCPPayloadUsesCompletionTokens(t *testing.T) {
	var payload map[string]any
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&payload)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"ok"}}]}`))
	}))
	defer upstream.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(db, Config{ProviderID: "test", BaseURL: upstream.URL, Model: "gpt-5.5", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	service.SetMCPBridge(MCPBridge{Tools: func(context.Context) []MCPTool {
		return []MCPTool{{Name: "linux.host.info", Description: "read host", ReadOnly: true, Parameters: map[string]any{"type": "object"}}}
	}, Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) {
		return nil, nil
	}})
	var out strings.Builder
	if err := service.Stream(context.Background(), "user-1", ChatRequest{HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "check"}}}, &out); err != nil {
		t.Fatal(err)
	}
	if _, ok := payload["max_completion_tokens"]; !ok {
		t.Fatalf("GPT-5 payload missing max_completion_tokens: %#v", payload)
	}
	if _, ok := payload["temperature"]; ok {
		t.Fatalf("GPT-5 payload must omit temperature: %#v", payload)
	}
	if _, ok := payload["max_tokens"]; ok {
		t.Fatalf("GPT-5 payload must omit max_tokens: %#v", payload)
	}
}

func TestStreamFallsBackWhenProviderRejectsMCPTools(t *testing.T) {
	var toolRequest bool
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		if _, ok := payload["tools"]; ok {
			toolRequest = true
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write([]byte(`{"error":"tools unsupported"}`))
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"fallback ok\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer upstream.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(db, Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	service.SetMCPBridge(MCPBridge{Tools: func(context.Context) []MCPTool {
		return []MCPTool{{Name: "linux.host.info", Description: "read host", ReadOnly: true, Parameters: map[string]any{"type": "object"}}}
	}, Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) {
		return map[string]any{"cpu": "2"}, nil
	}})
	var out strings.Builder
	if err := service.Stream(context.Background(), "user-1", ChatRequest{HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "check"}}}, &out); err != nil {
		t.Fatal(err)
	}
	if !toolRequest || !strings.Contains(out.String(), "fallback ok") {
		t.Fatalf("expected MCP rejection fallback, request=%v output=%q", toolRequest, out.String())
	}
}

func TestStreamRejectsIncompleteMCPStreamWithoutRetryingAsOrdinaryChat(t *testing.T) {
	var calls, plain int
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(r.Body).Decode(&payload)
		calls++
		if _, hasTools := payload["tools"]; hasTools {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"role\":\"assistant\"}}]}\n\ndata: [DONE]\n\n"))
			return
		}
		// An incomplete tool turn is asked once more with its tools, never
		// turned into a plain chat that answers without them.
		plain++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"stream fallback\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer upstream.Close()
	db, err := sql.Open("sqlite", ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	service := NewService(db, Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	if err := service.SaveProviderCapability(context.Background(), CapabilityReport{Provider: "test", Model: "test-model", Chat: true, Stream: true, Tools: true}); err != nil {
		t.Fatal(err)
	}
	service.SetMCPBridge(MCPBridge{
		Tools: func(context.Context) []MCPTool {
			return []MCPTool{{Name: "linux.host.info", Description: "read host", ReadOnly: true, Parameters: map[string]any{"type": "object"}}}
		},
		Invoke: func(context.Context, string, string, string, string, map[string]any) (any, error) {
			t.Fatal("empty tools response must not invoke an MCP tool")
			return nil, nil
		},
	})
	var output strings.Builder
	if err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "test", Model: "test-model", HostID: "host-1", UserRole: "member", Messages: []ChatMessage{{Role: "user", Content: "check"}}}, &output); err == nil {
		t.Fatal("incomplete tool stream must fail")
	}
	if calls != 2 || plain != 0 || strings.Contains(output.String(), "stream fallback") || strings.Contains(output.String(), `"type":"done"`) {
		t.Fatalf("incomplete tool stream caused a retry or false success: calls=%d output=%q", calls, output.String())
	}
}
