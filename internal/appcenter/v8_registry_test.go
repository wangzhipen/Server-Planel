package appcenter

import (
	"context"
	"testing"
)

func TestOfficialRegistryContainsValidatedTemplates(t *testing.T) {
	repository := NewOfficialTemplateRepository()
	items, err := repository.List(context.Background(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 {
		t.Fatalf("templates=%d want 3", len(items))
	}
	for _, item := range items {
		if err := item.Validate(); err != nil {
			t.Fatalf("%s: %v", item.ID, err)
		}
		if !item.Official || item.RuntimeType != "docker-compose" {
			t.Fatalf("untrusted template: %+v", item)
		}
	}
}

func TestOfficialRegistryFiltersAndClones(t *testing.T) {
	repository := NewOfficialTemplateRepository()
	items, err := repository.List(context.Background(), "postgres", "database")
	if err != nil || len(items) != 1 || items[0].ID != "postgresql" {
		t.Fatalf("filtered=%+v err=%v", items, err)
	}
	items[0].Deployment.Labels["com.serverpanel.template-id"] = "tampered"
	item, err := repository.Get(context.Background(), "postgresql")
	if err != nil {
		t.Fatal(err)
	}
	if item.Deployment.Labels["com.serverpanel.template-id"] == "tampered" {
		t.Fatal("registry returned mutable internal state")
	}
}

func TestConfigSummaryNeverReturnsSecretValues(t *testing.T) {
	template, err := NewOfficialTemplateRepository().Get(context.Background(), "postgresql")
	if err != nil {
		t.Fatal(err)
	}
	config, secrets, err := ConfigSummaryForInstall(template, map[string]any{"database": "panel", "user": "panel", "password": "dont-return-me"})
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := config.Values["password"]; ok {
		t.Fatal("password entered public config")
	}
	if len(config.SecretKeys) != 1 || config.SecretKeys[0] != "password" {
		t.Fatalf("secret keys=%v", config.SecretKeys)
	}
	if secrets["password"] != "dont-return-me" {
		t.Fatal("secret was not handed to vault seam")
	}
}

func TestPathPolicyRejectsTraversal(t *testing.T) {
	if PathAllowed("/opt/server-panel/apps/../etc", []string{"/opt/server-panel/apps"}) {
		t.Fatal("path traversal accepted")
	}
	if PathAllowed("/tmp/app", []string{"/opt/server-panel/apps"}) {
		t.Fatal("path outside allowed root accepted")
	}
}
