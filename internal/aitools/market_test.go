package aitools

import (
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/market"
	"github.com/dapenginfo/server-panel-v4/internal/marketrun"
)

func TestRecommendedVersionPrefersRecommendedUnblockedLine(t *testing.T) {
	entry := market.Entry{ID: "redis", Lines: []market.Line{{ID: "8.0", Versions: []string{"8.0.3"}}, {ID: "7.4", Versions: []string{"7.4.11", "7.4.10"}}, {ID: "7.2", Versions: []string{"7.2.9"}}}}
	check := marketrun.CheckResult{Apps: []market.AppCheck{{ID: "redis", Lines: []market.LineCheck{{Line: "8.0", Status: "blocked"}, {Line: "7.4", Status: "ok", Recommended: true}, {Line: "7.2", Status: "ok"}}}}}
	if got := recommendedVersion(entry, check); got != "7.4.11" {
		t.Fatalf("recommended = %q", got)
	}
	check.Apps[0].Lines[1].Recommended = false
	check.Apps[0].Lines[1].Status = "blocked"
	if got := recommendedVersion(entry, check); got != "7.2.9" {
		t.Fatalf("fallback = %q", got)
	}
	check.Apps[0].Lines[2].Status = "blocked"
	if got := recommendedVersion(entry, check); got != "" {
		t.Fatalf("all blocked = %q", got)
	}
}

func TestMarketInstallToolIsAdminOnly(t *testing.T) {
	deps := &Deps{Market: &marketrun.Service{Catalog: market.NewDiscoverer()}}
	names := func(admin bool) map[string]bool {
		out := map[string]bool{}
		for _, tool := range deps.marketTools(admin) {
			out[tool.Name] = true
			if tool.Name == "market_install" && (tool.ReadOnly || tool.Summary == nil) {
				t.Fatal("market_install must be a confirmed mutating tool")
			}
		}
		return out
	}
	if member := names(false); member["market_install"] || !member["market_check"] {
		t.Fatalf("member tools %v", member)
	}
	if admin := names(true); !admin["market_install"] {
		t.Fatalf("admin tools %v", admin)
	}
}
