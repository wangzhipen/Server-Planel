package ai

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// lightUpstream answers every call and notes which model each one asked for.
func lightUpstream(t *testing.T) (*Service, func() []string) {
	t.Helper()
	var mu sync.Mutex
	models := []string{}
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(request.Body).Decode(&payload)
		mu.Lock()
		models = append(models, payload.Model)
		mu.Unlock()
		encoded, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": `{"value":"0 3 * * *","note":"x"}`}}},
			"usage":   map[string]any{"prompt_tokens": 100, "completion_tokens": 20, "total_tokens": 120},
		})
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write(encoded)
	}))
	t.Cleanup(upstream.Close)
	t.Cleanup(func() { SetLightModel("", "") })
	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "strong", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	return service, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), models...)
	}
}

func usagePurposes(t *testing.T, service *Service, userID string) map[string]string {
	t.Helper()
	rows, err := service.db.Query(`SELECT model,purpose FROM ai_usage_records WHERE user_id=?`, userID)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	out := map[string]string{}
	for rows.Next() {
		var model, purpose string
		if err := rows.Scan(&model, &purpose); err != nil {
			t.Fatal(err)
		}
		out[purpose] = model
	}
	return out
}

// Light work goes to the light model when one is set, and is recorded under
// its purpose with that model (plan A10).
func TestLightWorkGoesToTheLightModel(t *testing.T) {
	service, models := lightUpstream(t)
	ctx := context.Background()
	if _, err := service.Draft(ctx, DraftRequest{Kind: "cron", Description: "每天三点", UserID: "alice"}); err != nil {
		t.Fatal(err)
	}
	SetLightModel("", "cheap")
	if _, err := service.Draft(ctx, DraftRequest{Kind: "cron", Description: "每天三点", UserID: "bob"}); err != nil {
		t.Fatal(err)
	}
	if got := models(); len(got) != 2 || got[0] != "strong" || got[1] != "cheap" {
		t.Fatalf("models asked %v, want strong then cheap", got)
	}
	if got := usagePurposes(t, service, "bob"); got[PurposeDraft] != "cheap" {
		t.Fatalf("bob's usage %v, want a draft on cheap", got)
	}
	if got := usagePurposes(t, service, "alice"); got[PurposeDraft] != "strong" {
		t.Fatalf("alice's usage %v, want a draft on strong", got)
	}
}

// A light model whose provider cannot be reached does not break the work:
// it falls back to the work's own model.
func TestLightModelFallsBackWhenItsProviderIsGone(t *testing.T) {
	service, models := lightUpstream(t)
	SetLightModel("missing-provider", "cheap")
	if provider, model := service.lightTarget(context.Background(), "test", "strong"); provider != "test" || model != "strong" {
		t.Fatalf("fallback %s/%s", provider, model)
	}
	if _, err := service.Draft(context.Background(), DraftRequest{Kind: "cron", Description: "每天三点", UserID: "alice"}); err != nil {
		t.Fatal(err)
	}
	if got := models(); len(got) != 1 || got[0] != "strong" {
		t.Fatalf("models asked %v", got)
	}
	SetLightModel("", "")
	if provider, model := LightModel(); provider != "" || model != "" {
		t.Fatal("the light model was not turned off")
	}
}

// A conversation's usage is split by model and purpose, for its owner only.
func TestConversationUsageShowsEachModelForTheOwnerOnly(t *testing.T) {
	service, _ := lightUpstream(t)
	ctx := context.Background()
	conversation, err := service.CreateConversation(ctx, "alice", "排查磁盘", "")
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range []usageRecord{
		{UserID: "alice", ConversationID: conversation.ID, ProviderID: "test", Model: "strong", Success: true},
		{UserID: "alice", ConversationID: conversation.ID, ProviderID: "test", Model: "strong", Success: true, Purpose: PurposeChat},
		{UserID: "alice", ConversationID: conversation.ID, ProviderID: "test", Model: "cheap", Success: true, Purpose: PurposeSummary},
	} {
		record.TotalTokens = sqlInt64(50)
		if err := recordUsage(ctx, service.db, record); err != nil {
			t.Fatal(err)
		}
	}
	usage, err := service.ConversationUsage(ctx, "alice", conversation.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]ModelUsage{}
	for _, item := range usage {
		got[item.Model+"/"+item.Purpose] = item
	}
	if len(got) != 2 || got["strong/chat"].Requests != 2 || got["strong/chat"].Tokens != 100 || got["cheap/summary"].Requests != 1 {
		t.Fatalf("usage %+v", usage)
	}
	if _, err := service.ConversationUsage(ctx, "bob", conversation.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("bob read alice's usage: %v", err)
	}
}

func TestTurnPurposes(t *testing.T) {
	for want, input := range map[string]ChatRequest{
		PurposeChat:   {},
		PurposeTask:   {Headless: true},
		PurposeFanout: {Headless: true, ContextType: "ai-fanout"},
	} {
		if got := turnPurpose(input); got != want {
			t.Errorf("%+v: %s, want %s", input, got, want)
		}
	}
}

// A panel whose provider was added in the UI has none in its environment:
// drafts and other work naming no provider use the default from system
// settings, and fail as unavailable when that default is gone.
func TestWorkNamingNoProviderUsesTheSettingsDefault(t *testing.T) {
	var mu sync.Mutex
	models := []string{}
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(request.Body).Decode(&payload)
		mu.Lock()
		models = append(models, payload.Model)
		mu.Unlock()
		encoded, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": `{"value":"0 3 * * *","note":"x"}`}}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 2, "total_tokens": 12},
		})
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write(encoded)
	}))
	defer upstream.Close()
	t.Cleanup(func() { SetDefaultModel("", ""); SetLightModel("", "") })
	db := streamTestDB(t)
	service := NewService(db, Config{AllowHTTP: true, AllowPrivate: true})
	box, _ := NewSecretBox(testKey())
	store := NewProviderStoreWithPolicy(db, box, true, true)
	saved, err := store.Save(context.Background(), "", ProviderInput{Name: "ui", Kind: "openai", BaseURL: upstream.URL, Model: "ui-model", APIKey: "ui-key"})
	if err != nil {
		t.Fatal(err)
	}
	service.SetProviderStore(store)
	ctx := context.Background()
	request := DraftRequest{Kind: "cron", Description: "每天三点", UserID: "alice"}
	// No default in settings and none from the environment: the provider
	// saved in the UI, rather than "AI provider is unavailable".
	if _, err := service.Draft(ctx, request); err != nil {
		t.Fatalf("no default and no environment provider: %v", err)
	}
	SetDefaultModel(saved.ID, "chosen-model")
	if _, err := service.Draft(ctx, request); err != nil {
		t.Fatalf("draft with the settings default: %v", err)
	}
	SetDefaultModel(saved.ID, "")
	if _, err := service.Draft(ctx, request); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	got := append([]string(nil), models...)
	mu.Unlock()
	if len(got) != 3 || got[0] != "ui-model" || got[1] != "chosen-model" || got[2] != "ui-model" {
		t.Fatalf("models asked %v, want the saved provider's ui-model, chosen-model, then ui-model", got)
	}
	// A default that no longer exists falls back to the saved provider too.
	SetDefaultModel("deleted-provider", "x")
	if _, err := service.Draft(ctx, request); err != nil {
		t.Fatalf("a default that no longer exists: %v", err)
	}
	// With the only provider switched off there is nothing to run on.
	off := false
	if _, err := store.Save(ctx, saved.ID, ProviderInput{Name: "ui", Kind: "openai", BaseURL: upstream.URL, Model: "ui-model", Enabled: &off}); err != nil {
		t.Fatal(err)
	}
	SetDefaultModel("", "")
	if _, err := service.Draft(ctx, request); !errors.Is(err, ErrProviderUnavailable) {
		t.Fatalf("only a disabled provider: %v", err)
	}
}
