package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestSecretsAreMaskedBeforeTheyLeaveForTheModel(t *testing.T) {
	text := strings.Join([]string{
		"DB_PASSWORD=Sup3rS3cret!",
		`{"api_key": "abcd1234efgh"}`,
		"mysql://root:hunter22@10.0.0.5:3306/app",
		"Authorization: Bearer abcdefghijklmnop.qrst",
		"aws AKIAABCDEFGHIJKLMNOP and sk-proj-0123456789abcdefghijkl",
		"-----BEGIN OPENSSH PRIVATE KEY-----\nb3BlbnNzaC1rZXk\n-----END OPENSSH PRIVATE KEY-----",
		"token: ghp_0123456789abcdefghijklmnopqrstuvwxyz",
	}, "\n")
	masked := string(RedactOutbound([]byte(text), Privacy{}))
	for _, secret := range []string{"Sup3rS3cret!", "abcd1234efgh", "hunter22", "abcdefghijklmnop.qrst", "AKIAABCDEFGHIJKLMNOP", "sk-proj-0123456789", "b3BlbnNzaC1rZXk", "ghp_0123456789"} {
		if strings.Contains(masked, secret) {
			t.Fatalf("%q survived:\n%s", secret, masked)
		}
	}
	// What the model needs to help stays: names, hosts, ports, addresses.
	for _, kept := range []string{"DB_PASSWORD=", "api_key", "mysql://root:", "10.0.0.5:3306", "Authorization: Bearer", "[hidden private key]"} {
		if !strings.Contains(masked, kept) {
			t.Fatalf("%q was lost:\n%s", kept, masked)
		}
	}
	// Ordinary text about passwords is not touched.
	for _, plain := range []string{"the password is wrong", "rotate the token weekly", "max_tokens is 4096"} {
		if got := string(RedactOutbound([]byte(plain), Privacy{})); got != plain {
			t.Fatalf("%q became %q", plain, got)
		}
	}
}

func TestAddressesAreOnlyHiddenWhenAsked(t *testing.T) {
	text := []byte("web-1 at 203.0.113.7 talks to 10.0.0.5, health on 127.0.0.1")
	if got := RedactOutbound(text, Privacy{}); !bytes.Equal(got, text) {
		t.Fatalf("addresses changed by default: %s", got)
	}
	got := string(RedactOutbound(text, Privacy{MaskAddresses: true}))
	if strings.Contains(got, "203.0.113.7") || strings.Contains(got, "10.0.0.5") || !strings.Contains(got, "127.0.0.1") {
		t.Fatalf("masked: %s", got)
	}
	// The same address always gets the same alias.
	again := string(RedactOutbound([]byte("203.0.113.7"), Privacy{MaskAddresses: true}))
	if !strings.Contains(got, again) {
		t.Fatalf("alias changed: %s vs %s", got, again)
	}
	// Switching secret masking off keeps secrets but still hides addresses.
	raw := string(RedactOutbound([]byte("password=abc123 on 203.0.113.7"), Privacy{SendRaw: true, MaskAddresses: true}))
	if !strings.Contains(raw, "abc123") || strings.Contains(raw, "203.0.113.7") {
		t.Fatalf("raw with addresses: %s", raw)
	}
}

type captureTransport struct{ body []byte }

func (c *captureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	c.body, _ = io.ReadAll(request.Body)
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{}")), Request: request}, nil
}

// Only the conversation is masked: the model, limits and tool definitions in
// the same request go out exactly as they were, and the body stays JSON.
func TestTheTransportMasksTheConversationOnly(t *testing.T) {
	payload := `{"model":"deepseek-chat","max_tokens":4096,"stream":true,"tools":[{"type":"function","function":{"name":"read_file","description":"password: never shown"}}],"messages":[{"role":"user","content":"why does login fail? DB_PASSWORD=Sup3rS3cret!"},{"role":"assistant","tool_calls":[{"id":"call_1","type":"function","function":{"name":"read_file","arguments":"{\"path\":\"/etc/app.env\",\"token\":\"tok_live_123456\"}"}}]},{"role":"tool","tool_call_id":"call_1","content":"API_KEY=xyz98765"}]}`
	for _, choice := range []Privacy{{}, {SendRaw: true}} {
		capture := &captureTransport{}
		transport := redactTransport{inner: capture, privacy: func() Privacy { return choice }}
		request, _ := http.NewRequest(http.MethodPost, "https://api.example.com/v1/chat/completions", strings.NewReader(payload))
		if _, err := transport.RoundTrip(request); err != nil {
			t.Fatal(err)
		}
		if choice.SendRaw {
			if string(capture.body) != payload {
				t.Fatalf("raw mode changed the body: %s", capture.body)
			}
			continue
		}
		var decoded map[string]any
		if err := json.Unmarshal(capture.body, &decoded); err != nil {
			t.Fatalf("not JSON any more: %v\n%s", err, capture.body)
		}
		body := string(capture.body)
		for _, secret := range []string{"Sup3rS3cret!", "tok_live_123456", "xyz98765"} {
			if strings.Contains(body, secret) {
				t.Fatalf("%q reached the model: %s", secret, body)
			}
		}
		for _, kept := range []string{`"max_tokens":4096`, `"model":"deepseek-chat"`, `"description":"password: never shown"`, `"tool_call_id":"call_1"`, "/etc/app.env"} {
			if !strings.Contains(body, kept) {
				t.Fatalf("%q changed: %s", kept, body)
			}
		}
	}
	// A request that is not a chat request is passed on untouched.
	capture := &captureTransport{}
	transport := redactTransport{inner: capture, privacy: func() Privacy { return Privacy{} }}
	request, _ := http.NewRequest(http.MethodPost, "https://api.example.com/v1/embeddings", strings.NewReader(`{"input":"password=abc123"}`))
	_, _ = transport.RoundTrip(request)
	if string(capture.body) != `{"input":"password=abc123"}` {
		t.Fatalf("non-chat body changed: %s", capture.body)
	}
}

// Through the real stream: the provider sees the masked conversation by
// default, the raw one once an administrator switches masking off, and the
// choice survives a fresh read of the setting.
func TestTheProviderSeesWhatThePrivacySettingAllows(t *testing.T) {
	var seen []string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen = append(seen, string(body))
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"ok\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer provider.Close()
	service := NewService(streamTestDB(t), Config{ProviderID: "main", BaseURL: provider.URL, Model: "m", APIKey: "k", AllowHTTP: true, AllowPrivate: true, HTTPClient: provider.Client()})
	ask := func() string {
		var output flushCapture
		if err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "main", Model: "m", Messages: []ChatMessage{{Role: "user", Content: "login fails, DB_PASSWORD=Sup3rS3cret! on 203.0.113.7"}}}, &output); err != nil {
			t.Fatal(err)
		}
		return seen[len(seen)-1]
	}
	if view := service.Privacy(context.Background()).View(); !view.Redact || view.MaskAddresses {
		t.Fatalf("default: %+v", view)
	}
	if body := ask(); strings.Contains(body, "Sup3rS3cret!") || !strings.Contains(body, "203.0.113.7") {
		t.Fatalf("default request: %s", body)
	}
	if _, err := service.SetPrivacy(context.Background(), PrivacyView{Redact: false}); err != nil {
		t.Fatal(err)
	}
	if body := ask(); !strings.Contains(body, "Sup3rS3cret!") {
		t.Fatalf("raw request: %s", body)
	}
	if _, err := service.SetPrivacy(context.Background(), PrivacyView{Redact: true, MaskAddresses: true}); err != nil {
		t.Fatal(err)
	}
	service.privacy.at = time.Time{} // read the stored choice again
	if body := ask(); strings.Contains(body, "Sup3rS3cret!") || strings.Contains(body, "203.0.113.7") {
		t.Fatalf("masked request: %s", body)
	}
}
