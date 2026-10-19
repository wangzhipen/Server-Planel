package mcp

import "testing"

func TestOrdinaryWordsContainingSkAreNotRedacted(t *testing.T) {
	for _, value := range []string{"disk-1", "task-7f3a", "risk-level", "desk-top"} {
		if got := FilterSensitive(value); got != value {
			t.Fatalf("%q was redacted to %v", value, got)
		}
	}
	if got := FilterSensitive("key sk-abcdefghijklmnopqrstuvwxyz"); got != redacted {
		t.Fatalf("provider key was not redacted: %v", got)
	}
}

func TestReferencesAndLabelsAreKeptButSecretsHidden(t *testing.T) {
	got := FilterSensitive(map[string]any{
		"credentialId": "cred-1", "tokenId": "tok-1", "environment": "production",
		"password": "hunter2", "credential": "raw", "apiKey": "k",
		"env": []any{"DB_PASSWORD=x"}, "Environment": "A=b",
	}).(map[string]any)
	for key, want := range map[string]any{"credentialId": "cred-1", "tokenId": "tok-1", "environment": "production"} {
		if got[key] != want {
			t.Fatalf("%s=%v", key, got[key])
		}
	}
	for _, key := range []string{"password", "credential", "apiKey", "env", "Environment"} {
		if got[key] != redacted {
			t.Fatalf("%s was not redacted: %v", key, got[key])
		}
	}
}
