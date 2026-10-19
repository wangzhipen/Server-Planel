package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Each request leaves a trace an administrator can find by the short ID an
// error shows: its outcome, the failure reason, and where the time went.
func TestRequestsLeaveTraces(t *testing.T) {
	fail := false
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if fail {
			writer.WriteHeader(http.StatusUnauthorized)
			_, _ = writer.Write([]byte(`{"error":{"message":"bad key"}}`))
			return
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		time.Sleep(15 * time.Millisecond)
		_, _ = writer.Write([]byte("data: {\"choices\":[{\"index\":0,\"delta\":{\"reasoning_content\":\"想一想\"}}]}\n\n"))
		if flusher, ok := writer.(http.Flusher); ok {
			flusher.Flush()
		}
		time.Sleep(30 * time.Millisecond)
		_, _ = writer.Write([]byte(answerStream("ok")))
	}))
	defer upstream.Close()
	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	ctx := context.Background()
	var output strings.Builder
	if err := service.Stream(ctx, "user-1", ChatRequest{RequestID: "aaaa1111-ok", ProviderID: "test", Model: "test-model", Messages: []ChatMessage{{Role: "user", Content: "hi"}}}, &output); err != nil {
		t.Fatal(err)
	}
	fail = true
	_ = service.Stream(ctx, "user-1", ChatRequest{RequestID: "bbbb2222-bad", ProviderID: "test", Model: "test-model", Messages: []ChatMessage{{Role: "user", Content: "hi"}}}, &output)

	ok, err := service.Trace(ctx, "aaaa1111-ok")
	if err != nil || ok.Outcome != "success" || ok.ThinkingMS < 20 || ok.Rounds < 1 || len(ok.Stages) == 0 || ok.Model != "test-model" {
		t.Fatalf("success trace %+v err=%v", ok, err)
	}
	found := service.Traces(ctx, "bbbb2222", 10)
	if len(found) != 1 || found[0].Outcome != "failed" || found[0].Detail == "" {
		t.Fatalf("failed trace by short id: %+v", found)
	}
	if all := service.Traces(ctx, "", 10); len(all) != 2 || all[0].RequestID != "bbbb2222-bad" {
		t.Fatalf("recent traces: %+v", all)
	}
}
