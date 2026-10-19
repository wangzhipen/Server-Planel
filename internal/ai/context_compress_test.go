package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Compressing a conversation replaces its older turns with a model summary:
// the next request sends the summary and the last few messages only, and
// both the compression and the request's saving are recorded.
func TestCompressionReplacesCoveredHistory(t *testing.T) {
	var sentHistory int
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload map[string]any
		_ = json.NewDecoder(request.Body).Decode(&payload)
		if streaming, _ := payload["stream"].(bool); !streaming {
			writer.Header().Set("Content-Type", "application/json")
			_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"1. 目标：排查磁盘。2. 已确认：/var 占用 80%。"}}]}`))
			return
		}
		messages, _ := payload["messages"].([]any)
		sentHistory = 0
		for _, raw := range messages {
			if message, _ := raw.(map[string]any); message["role"] != "system" {
				sentHistory++
			}
		}
		writer.Header().Set("Content-Type", "text/event-stream")
		_, _ = writer.Write([]byte(answerStream("ok")))
	}))
	defer upstream.Close()
	db := streamTestDB(t)
	service := NewService(db, Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	service.SetSummaryStore(NewSummaryStore(db))
	ctx := context.Background()
	conversation, err := service.CreateConversation(ctx, "user-1", "disk", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CompressConversation(ctx, "user-1", conversation.ID, "", ""); err != ErrNothingToCompress {
		t.Fatalf("empty chat: %v", err)
	}
	var history []ChatMessage
	for i := 0; i < 10; i++ {
		role := map[bool]string{true: "user", false: "assistant"}[i%2 == 0]
		content := strings.Repeat("磁盘检查记录 ", 40) + string(rune('A'+i))
		if _, err := service.AddMessage(ctx, "user-1", conversation.ID, Message{Role: role, Content: content}); err != nil {
			t.Fatal(err)
		}
		history = append(history, ChatMessage{Role: role, Content: content})
	}
	stats, err := service.CompressConversation(ctx, "user-1", conversation.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if stats.Compressions != 1 || stats.CoveredMessages != 10 || stats.LastAfterTokens >= stats.LastBeforeTokens || !strings.Contains(stats.Summary, "/var") {
		t.Fatalf("stats=%+v", stats)
	}
	var output strings.Builder
	request := ChatRequest{ProviderID: "test", Model: "test-model", ConversationID: conversation.ID, Messages: append(history, ChatMessage{Role: "user", Content: "继续"})}
	if err := service.Stream(ctx, "user-1", request, &output); err != nil {
		t.Fatal(err)
	}
	if sentHistory != compressKeepRecent+1 {
		t.Fatalf("sent %d messages, want the last %d and the question", sentHistory, compressKeepRecent)
	}
	if !strings.Contains(output.String(), "context_compressed") {
		t.Fatal("no compression event")
	}
	after, _ := service.ConversationCompression(ctx, "user-1", conversation.ID)
	if after.Requests != 1 || after.SavedTokens <= 0 {
		t.Fatalf("request saving not recorded: %+v", after)
	}
	// The next answer's bounded summary must not overwrite the model's.
	if summary, _, _ := service.summary.Get(ctx, "user-1", conversation.ID); !isModelSummary(summary) {
		t.Fatalf("model summary replaced: %q", summary.Summary)
	}
	if err := service.DeleteConversation(ctx, "user-1", conversation.ID); err != nil {
		t.Fatal(err)
	}
	if left := service.compressionStats(ctx, "user-1", conversation.ID); left.Requests != 0 {
		t.Fatal("stats survived the conversation")
	}
}
