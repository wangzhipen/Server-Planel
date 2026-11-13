package aiauto

import (
	"context"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/ai"
)

func TestPostmortemNeedsAnAlertAndAPerson(t *testing.T) {
	service := triggerService(t)
	for name, request := range map[string]PostmortemRequest{
		"no event":    {UserID: "u1", Material: "x"},
		"no material": {EventID: "e1", UserID: "u1", Material: "  "},
		"no person":   {EventID: "e1", Material: "x"},
	} {
		if _, err := service.Postmortem(context.Background(), request); err != ErrPostmortemInvalid {
			t.Fatalf("%s: %v", name, err)
		}
	}
	var missing *Service
	if _, err := missing.Postmortem(context.Background(), PostmortemRequest{EventID: "e1", UserID: "u1", Material: "x"}); err != ErrUnavailable {
		t.Fatalf("no service: %v", err)
	}
}

func TestLatestPostmortemBelongsToItsAlert(t *testing.T) {
	service := triggerService(t)
	ctx := context.Background()
	if _, ok := service.LatestPostmortem(ctx, "e1"); ok {
		t.Fatal("nothing written yet")
	}
	for _, report := range []ai.Report{
		{Kind: "postmortem", Title: "other", Source: PostmortemSource("e2"), Status: "success", Content: "b"},
		{Kind: "incident", Title: "analysis", Source: PostmortemSource("e1"), Status: "success", Content: "c"},
		{Kind: "postmortem", Title: "mine", Source: PostmortemSource("e1"), Status: "success", Content: "a"},
	} {
		if _, err := service.AI.SaveReport(ctx, report); err != nil {
			t.Fatal(err)
		}
	}
	report, ok := service.LatestPostmortem(ctx, "e1")
	if !ok || report.Title != "mine" {
		t.Fatalf("got %+v %v", report, ok)
	}
}
