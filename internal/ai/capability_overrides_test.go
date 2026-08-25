package ai

import (
	"context"
	"testing"
	"time"
)

func TestProviderCapabilityOverrideLifecycle(t *testing.T) {
	now := time.Date(2026, 8, 25, 12, 0, 0, 0, time.UTC)
	service := NewService(testDB(t), Config{Now: func() time.Time { return now }})
	ctx := context.Background()
	base := CapabilityReport{Provider: "lingyun", Model: "gpt-5.5", Chat: true, Stream: true, Tools: true, JSONMode: true}
	if err := service.SaveProviderCapability(ctx, base); err != nil {
		t.Fatal(err)
	}
	baseHash := service.ProviderCapabilityContractHash(ctx)

	override, err := service.CreateProviderCapabilityOverride(ctx, "lingyun", "gpt-5.5", false, "Release Gate fallback validation", "admin", 24*time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if override.ProviderID != "lingyun" || override.Model != "gpt-5.5" || override.SupportsToolsOverride || override.CreatedBy != "admin" {
		t.Fatalf("unexpected override: %+v", override)
	}
	report, known := service.ProviderCapability(ctx, "lingyun", "gpt-5.5")
	if !known || !report.Chat || !report.Stream || !report.JSONMode || report.Tools || !report.Fallback {
		t.Fatalf("override not applied: known=%v report=%+v", known, report)
	}
	if service.ProviderCapabilityContractHash(ctx) == baseHash {
		t.Fatal("effective capability hash did not change under active override")
	}

	now = now.Add(24 * time.Hour)
	report, known = service.ProviderCapability(ctx, "lingyun", "gpt-5.5")
	if !known || !report.Tools || report.Fallback {
		t.Fatalf("expired override still applied: known=%v report=%+v", known, report)
	}

	now = time.Date(2026, 8, 25, 12, 0, 0, 0, time.UTC)
	if err := service.DeleteProviderCapabilityOverride(ctx, "lingyun", "gpt-5.5"); err != nil {
		t.Fatal(err)
	}
	report, known = service.ProviderCapability(ctx, "lingyun", "gpt-5.5")
	if !known || !report.Tools || report.Fallback {
		t.Fatalf("delete did not restore base capability: known=%v report=%+v", known, report)
	}
	if service.ProviderCapabilityContractHash(ctx) != baseHash {
		t.Fatal("effective capability hash did not restore after override deletion")
	}
}

func TestProviderCapabilityOverrideValidation(t *testing.T) {
	service := NewService(testDB(t), Config{})
	ctx := context.Background()
	cases := []struct {
		name     string
		provider string
		model    string
		reason   string
		ttl      time.Duration
	}{
		{name: "missing provider", model: "gpt-5.5", reason: "test", ttl: time.Hour},
		{name: "missing model", provider: "lingyun", reason: "test", ttl: time.Hour},
		{name: "missing reason", provider: "lingyun", model: "gpt-5.5", ttl: time.Hour},
		{name: "ttl too long", provider: "lingyun", model: "gpt-5.5", reason: "test", ttl: 25 * time.Hour},
	}
	for _, item := range cases {
		t.Run(item.name, func(t *testing.T) {
			if _, err := service.CreateProviderCapabilityOverride(ctx, item.provider, item.model, false, item.reason, "admin", item.ttl); err != ErrInvalid {
				t.Fatalf("error=%v want=%v", err, ErrInvalid)
			}
		})
	}
}
