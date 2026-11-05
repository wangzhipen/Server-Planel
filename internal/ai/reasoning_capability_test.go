package ai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func reasoningFixture(t *testing.T, controlAccepted bool) (*Service, *int) {
	t.Helper()
	calls := new(int)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*calls++
		var p map[string]any
		json.NewDecoder(r.Body).Decode(&p)
		w.Header().Set("Content-Type", "application/json")
		switch p["reasoning_effort"] {
		case "medium":
			w.WriteHeader(400)
			io.WriteString(w, `{"error":{"message":"unsupported reasoning_effort"}}`)
		case "high":
			w.WriteHeader(429)
			io.WriteString(w, `{"error":{"message":"quota"}}`)
		case "xhigh":
			io.WriteString(w, `{"error":{"message":"upstream failure"}}`)
		case "__panel_invalid_effort__":
			if !controlAccepted {
				w.WriteHeader(422)
				io.WriteString(w, `{"error":{"message":"请求未被接受，请检查请求内容后重试","type":"invalid_request_error"}}`)
				return
			}
			fallthrough
		default:
			io.WriteString(w, `{"choices":[{"finish_reason":"stop","message":{"content":"OK"}}],"usage":{"prompt_tokens":12,"completion_tokens":1,"total_tokens":13}}`)
		}
	}))
	t.Cleanup(upstream.Close)
	s := NewService(streamTestDB(t), Config{ProviderID: "fixture", Model: "test-model", BaseURL: upstream.URL, APIKey: "fixture-secret", AllowHTTP: true, AllowPrivate: true, HTTPClient: upstream.Client()})
	return s, calls
}
func TestReasoningCapabilitySeparatesUnsupportedUnknownAndValidated(t *testing.T) {
	s, calls := reasoningFixture(t, false)
	report, err := s.TestReasoningCapabilities(context.Background(), "fixture", "test-model", "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if !report.Validated || strings.Join(report.Supported, ",") != "low" || strings.Join(report.Rejected, ",") != "medium" || strings.Join(report.Unknown, ",") != "high,xhigh" {
		t.Fatalf("%+v", report)
	}
	if *calls != 5 {
		t.Fatal(*calls)
	}
	if _, err := s.TestReasoningCapabilities(context.Background(), "fixture", "test-model", "user-1"); err != nil || *calls != 5 {
		t.Fatalf("rapid probe not cached: %v %d", err, *calls)
	}
	if err := s.ValidateReasoningEffort(context.Background(), "fixture", "test-model", "low"); err != nil {
		t.Fatal(err)
	}
	for _, level := range []string{"medium", "high", "xhigh", "invalid"} {
		if !errors.Is(s.ValidateReasoningEffort(context.Background(), "fixture", "test-model", level), ErrReasoningEffortUnavailable) {
			t.Fatal(level)
		}
	}
	p := map[string]any{"max_tokens": 4096, "thinking": map[string]any{"type": "disabled"}, "temperature": 0.2}
	if err := s.applyReasoningEffort(context.Background(), p, ChatRequest{ReasoningEffort: "low"}, "fixture", "test-model"); err != nil {
		t.Fatal(err)
	}
	if p["reasoning_effort"] != "low" || p["max_tokens"] != nil || p["thinking"] != nil || p["temperature"] != nil || p["max_completion_tokens"] == nil {
		t.Fatal(p)
	}
	s.cfg.APIKey = "different-secret"
	fresh, err := s.ReasoningCapability(context.Background(), "fixture", "test-model")
	if err != nil || fresh.Known {
		t.Fatalf("old key cache reused: %+v %v", fresh, err)
	}
}
func TestReasoningCapabilityDoesNotTrustIgnoredParameters(t *testing.T) {
	s, _ := reasoningFixture(t, true)
	report, err := s.TestReasoningCapabilities(context.Background(), "fixture", "test-model", "user-1")
	if err != nil {
		t.Fatal(err)
	}
	if report.Validated || len(report.Supported) > 0 {
		t.Fatalf("silent ignore presented as support: %+v", report)
	}
	if !errors.Is(s.ValidateReasoningEffort(context.Background(), "fixture", "test-model", "low"), ErrReasoningEffortUnavailable) {
		t.Fatal("ignored parameter allowed")
	}
}
func TestReasoningEffortRejectsBeforeUpstreamAndExpires(t *testing.T) {
	s, calls := reasoningFixture(t, false)
	var out strings.Builder
	err := s.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "fixture", Model: "test-model", ReasoningEffort: "xhigh", Messages: []ChatMessage{{Role: "user", Content: "hello"}}}, &out)
	if !errors.Is(err, ErrReasoningEffortUnavailable) || *calls != 0 {
		t.Fatalf("unverified request sent: %v/%d", err, *calls)
	}
	_, err = s.TestReasoningCapabilities(context.Background(), "fixture", "test-model", "user-1")
	if err != nil {
		t.Fatal(err)
	}
	s.cfg.Now = func() time.Time { return time.Now().Add(8 * 24 * time.Hour) }
	if !errors.Is(s.ValidateReasoningEffort(context.Background(), "fixture", "test-model", "low"), ErrReasoningEffortUnavailable) {
		t.Fatal("expired capability accepted")
	}
}
func TestReasoningProbeRejectsConcurrentAndCanceledRequests(t *testing.T) {
	s, calls := reasoningFixture(t, false)
	s.reasoningProbeMu.Lock()
	_, err := s.TestReasoningCapabilities(context.Background(), "fixture", "test-model", "user-1")
	s.reasoningProbeMu.Unlock()
	if !errors.Is(err, ErrDuplicateRequest) || *calls != 0 {
		t.Fatal("concurrent probe not blocked")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = s.TestReasoningCapabilities(ctx, "fixture", "test-model", "user-1")
	if err == nil || *calls != 0 {
		t.Fatal("canceled probe sent requests")
	}
}

func TestReasoningParameterErrorFormats(t *testing.T) {
	for _, body := range []string{`{"error":{"message":"Invalid reasoning effort"}}`, `{"error":{"param":"reasoning.effort"}}`, `{"error":"unsupported reasoning_effort"}`} {
		if !reasoningParameterError([]byte(body)) {
			t.Fatal(body)
		}
	}
	for _, body := range []string{`{"error":"invalid API key"}`, `{"error":"model not found"}`, `{"error":"quota exceeded"}`} {
		if reasoningParameterError([]byte(body)) {
			t.Fatal(body)
		}
	}
}

func TestReasoningGenericErrorRequiresInvalidValueControl(t *testing.T) {
	body := []byte(`{"error":{"message":"请求未被接受，请检查请求内容后重试","type":"invalid_request_error"}}`)
	if !reasoningProbeRejected(body, true) || reasoningProbeRejected(body, false) {
		t.Fatal("generic error was not bounded to the differential control")
	}
	if reasoningProbeRejected([]byte(`{"error":{"type":"authentication_error"}}`), true) {
		t.Fatal("authentication is not parameter validation")
	}
}
