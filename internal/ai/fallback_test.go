package ai

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestStreamFallsBackToBackupModelWhenMainFailsBeforeOutput(t *testing.T) {
	fastRetries(t)
	var models []string
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.Header.Get("Authorization"), "main-key") {
			models = append(models, "main")
			http.Error(w, "upstream down", http.StatusBadGateway)
			return
		}
		models = append(models, "backup")
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"from backup\"}}]}\n\ndata: [DONE]\n\n"))
	}))
	defer provider.Close()
	db := streamTestDB(t)
	service := NewService(db, Config{ProviderID: "main", BaseURL: provider.URL, Model: "main-model", APIKey: "main-key", AllowHTTP: true, AllowPrivate: true, HTTPClient: provider.Client()})
	box, _ := NewSecretBox(testKey())
	store := NewProviderStoreWithPolicy(db, box, true, true)
	backup, err := store.Save(context.Background(), "", ProviderInput{Name: "backup", Kind: "openai", BaseURL: provider.URL, Model: "backup-model", APIKey: "backup-key"})
	if err != nil {
		t.Fatal(err)
	}
	service.SetProviderStore(store)
	ask := func() (string, error) {
		var output flushCapture
		err := service.Stream(context.Background(), "user-1", ChatRequest{ProviderID: "main", Model: "main-model", Messages: []ChatMessage{{Role: "user", Content: "hi"}}}, &output)
		return output.String(), err
	}
	if _, err := ask(); err == nil {
		t.Fatal("without a backup the failure is reported")
	}
	if _, err := service.SetFallback(context.Background(), Fallback{ProviderID: backup.ID}); err != nil {
		t.Fatal(err)
	}
	models = nil
	out, err := ask()
	if err != nil || !strings.Contains(out, "om backup") || !strings.Contains(out, `"status":"fallback"`) {
		t.Fatalf("fallback answer: err=%v out=%s", err, out)
	}
	if strings.Contains(out, "main-key") || strings.Contains(out, "backup-key") {
		t.Fatal("keys leaked")
	}
	if len(models) != providerRetriesPerRound+1 || models[0] != "main" || models[len(models)-1] != "backup" {
		t.Fatalf("order = %v", models)
	}
}
