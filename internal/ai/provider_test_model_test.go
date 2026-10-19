package ai

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Testing a model of a gateway probes that model, not the provider's stored
// one; otherwise every model in the list reports the same result.
func TestProviderTestModelProbesTheNamedModel(t *testing.T) {
	var probed []string
	upstream := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		var payload struct {
			Model string `json:"model"`
		}
		_ = json.NewDecoder(request.Body).Decode(&payload)
		probed = append(probed, payload.Model)
		if payload.Model == "missing-model" {
			writer.WriteHeader(http.StatusNotFound)
			_, _ = writer.Write([]byte(`{"error":{"message":"model not found"}}`))
			return
		}
		_, _ = writer.Write([]byte(`{"choices":[{"message":{"content":"pong"}}]}`))
	}))
	defer upstream.Close()
	box, _ := NewSecretBox(testKey())
	store := NewProviderStoreWithPolicy(streamTestDB(t), box, true, true)
	saved, err := store.Save(context.Background(), "", ProviderInput{Name: "gateway", Kind: KindOpenAI, BaseURL: upstream.URL, Model: "stored-model", APIKey: "key"})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.TestModel(context.Background(), saved.ID, "other-model"); err != nil {
		t.Fatal(err)
	}
	if err := store.TestModel(context.Background(), saved.ID, "missing-model"); err == nil {
		t.Fatal("a missing model passed its test")
	}
	if err := store.Test(context.Background(), saved.ID); err != nil {
		t.Fatal(err)
	}
	if len(probed) != 3 || probed[0] != "other-model" || probed[1] != "missing-model" || probed[2] != "stored-model" {
		t.Fatalf("probed %v", probed)
	}
}
