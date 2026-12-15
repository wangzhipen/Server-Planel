package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCompareModelsAnswersEachModel(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(request.Body).Decode(&payload)
		if payload.Model == "broken" {
			http.Error(writer, "no such model", http.StatusBadRequest)
			return
		}
		encoded, _ := json.Marshal(map[string]any{
			"choices": []any{map[string]any{"message": map[string]any{"content": "answer from " + payload.Model}}},
			"usage":   map[string]any{"prompt_tokens": 10, "completion_tokens": 5, "total_tokens": 15},
		})
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write(encoded)
	}))
	defer upstream.Close()
	service := NewService(streamTestDB(t), Config{ProviderID: "test", BaseURL: upstream.URL, Model: "test-model", APIKey: "key", AllowHTTP: true, AllowPrivate: true})
	ctx := context.Background()
	if _, err := service.CompareModels(ctx, "user-1", "  ", []CompareTarget{{ProviderID: "test"}}); err != ErrCompareInput {
		t.Fatalf("empty question: %v", err)
	}
	answers, err := service.CompareModels(ctx, "user-1", "nginx 和 caddy 怎么选？", []CompareTarget{{ProviderID: "test"}, {ProviderID: "test", Model: "other"}, {ProviderID: "test", Model: "broken"}})
	if err != nil {
		t.Fatal(err)
	}
	if answers[0].Model != "test-model" || answers[0].Answer != "answer from test-model" || answers[1].Answer != "answer from other" {
		t.Fatalf("answers %+v", answers)
	}
	if answers[2].Error == "" || answers[2].Answer != "" {
		t.Fatalf("a failing model should report its error: %+v", answers[2])
	}
}
