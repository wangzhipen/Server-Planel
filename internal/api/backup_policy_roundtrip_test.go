package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/backupcenter"
	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// Exercise the exact browser flow: list returns a redacted source DTO, which
// the website dialog sends back when it changes only schedule/retention.
func TestBackupPolicyRedactedListRoundTrip(t *testing.T) {
	root := t.TempDir()
	service := backupcenter.NewService(backupcenter.NewMemoryRepository(filepath.Join(root, "storage")), filepath.Join(root, "storage"), []string{root}, nil)
	source := backupcenter.Source{ID: "site-roundtrip", Kind: backupcenter.SourceFiles, Name: "site", Path: filepath.Join(root, "site"), Includes: []string{"*.conf"}, Excludes: []string{"cache/*"}, CredentialID: "private-reference"}
	policy, err := service.SavePolicy(context.Background(), hosts.User{ID: "test-user", Role: "admin"}, backupcenter.Policy{ID: "policy-roundtrip", Name: "site schedule", Source: source, StorageID: "local", Schedule: "daily", RetentionCount: 7, MaxAgeDays: 7})
	if err != nil {
		t.Fatal(err)
	}
	engine := newBackupTestEngine(service, "admin")
	listed := httptest.NewRecorder()
	engine.ServeHTTP(listed, httptest.NewRequest(http.MethodGet, "/api/v8/backups/policies", nil))
	var result struct {
		Policies []map[string]any `json:"policies"`
	}
	if err := json.Unmarshal(listed.Body.Bytes(), &result); err != nil || len(result.Policies) != 1 {
		t.Fatalf("list: %s %v", listed.Body.String(), err)
	}
	input := result.Policies[0]
	for _, key := range []string{"path", "credentialId", "includes", "excludes"} {
		if _, present := input["source"].(map[string]any)[key]; present {
			t.Fatalf("list exposed %s", key)
		}
	}
	input["schedule"], input["retentionCount"], input["maxAgeDays"] = "weekly", 9, 63
	request := func(body map[string]any) *httptest.ResponseRecorder {
		encoded, _ := json.Marshal(body)
		req := httptest.NewRequest(http.MethodPatch, "/api/v8/backups/policies/"+policy.ID, strings.NewReader(string(encoded)))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		engine.ServeHTTP(rec, req)
		return rec
	}
	updated := request(input)
	if updated.Code != http.StatusOK {
		t.Fatalf("redacted policy update: status=%d body=%s", updated.Code, updated.Body.String())
	}
	saved, err := service.GetPolicy(context.Background(), policy.ID)
	if err != nil || saved.Schedule != "weekly" || saved.RetentionCount != 9 || !reflect.DeepEqual(saved.Source, source) || !saved.CreatedAt.Equal(policy.CreatedAt) {
		t.Fatalf("source/schedule changed incorrectly: %+v %v", saved, err)
	}
	input["storageId"] = "missing-storage"
	if failed := request(input); failed.Code == http.StatusOK {
		t.Fatal("missing storage accepted")
	}
	after, err := service.GetPolicy(context.Background(), policy.ID)
	if err != nil || !reflect.DeepEqual(saved, after) {
		t.Fatalf("failed update changed persisted policy: %+v %v", after, err)
	}
	input["storageId"] = "local"
	input["source"].(map[string]any)["id"] = "different-source"
	if changed := request(input); changed.Code != http.StatusBadRequest {
		t.Fatalf("redacted source identity change accepted: %d", changed.Code)
	}
	// Supplying a complete source remains supported for the backup center.
	explicit := source
	explicit.Path = filepath.Join(root, "other-site")
	explicit.Includes, explicit.Excludes = []string{}, []string{}
	input["source"] = explicit
	if changed := request(input); changed.Code != http.StatusOK {
		t.Fatalf("explicit source edit failed: %d %s", changed.Code, changed.Body.String())
	}
	changed, err := service.GetPolicy(context.Background(), policy.ID)
	if err != nil || changed.Source.Path != explicit.Path || len(changed.Source.Includes) != 0 || len(changed.Source.Excludes) != 0 {
		t.Fatalf("explicit source edit was ignored: %+v %v", changed.Source, err)
	}
}
