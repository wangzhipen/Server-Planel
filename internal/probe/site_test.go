package probe

import (
	"context"
	"errors"
	"net"
	"strings"
	"testing"
)

func fakeSiteDNS(t *testing.T, answers map[string]string) {
	t.Helper()
	previous := lookupSiteIP
	lookupSiteIP = func(_ context.Context, host string) ([]net.IP, error) {
		if ip, ok := answers[host]; ok {
			return []net.IP{net.ParseIP(ip)}, nil
		}
		return nil, errors.New("no such host")
	}
	t.Cleanup(func() { lookupSiteIP = previous })
}

func TestANewPublicSiteGetsOneAvailabilityCheck(t *testing.T) {
	fakeSiteDNS(t, map[string]string{"shop.example.com": "203.0.113.20", "api.example.com": "203.0.113.21"})
	service, ctx := newTestService(t), context.Background()
	check, reason, err := service.WatchSite(ctx, "Shop.Example.com.", 80)
	if err != nil || reason != "" {
		t.Fatalf("watch: %v %q", err, reason)
	}
	if check.Site != "shop.example.com" || check.Spec.Kind != KindHTTP || check.Spec.Target != "http://shop.example.com/" || !check.Enabled || check.Rules.FailCount != 3 || check.Interval != 300 {
		t.Fatalf("check: %+v", check)
	}
	// Creating the same site again (or a retry) adds nothing.
	if _, reason, err := service.WatchSite(ctx, "shop.example.com", 80); err != nil || !strings.Contains(reason, "already watched") {
		t.Fatalf("second: %v %q", err, reason)
	}
	if check, _, _ := service.WatchSite(ctx, "api.example.com", 8080); check.Spec.Target != "http://api.example.com:8080/" {
		t.Fatalf("port: %+v", check.Spec)
	}
	if checks, _ := service.Store.Checks(ctx); len(checks) != 2 {
		t.Fatalf("checks: %d", len(checks))
	}
}

// A site whose domain does not resolve yet, or resolves only inside the
// network, would raise an outage on its first runs: it is left alone.
func TestASiteThePanelCannotReachIsNotWatched(t *testing.T) {
	fakeSiteDNS(t, map[string]string{"intranet.example.com": "10.0.0.5", "a.example.com": "203.0.113.5"})
	service, ctx := newTestService(t), context.Background()
	for domain, want := range map[string]string{"new.example.com": "does not resolve", "intranet.example.com": "private", "*.example.com": "not a hostname", "": "not a hostname", "bad domain": "not a hostname"} {
		if check, reason, err := service.WatchSite(ctx, domain, 80); err != nil || check.ID != "" || !strings.Contains(reason, want) {
			t.Fatalf("%q: %+v %q %v", domain, check, reason, err)
		}
	}
	// A check someone added by hand for the domain counts.
	if _, err := service.Save(ctx, Check{Name: "mine", Spec: Spec{Kind: KindHTTP, Target: "https://a.example.com/health"}}); err != nil {
		t.Fatal(err)
	}
	if _, reason, _ := service.WatchSite(ctx, "a.example.com", 443); !strings.Contains(reason, "mine") {
		t.Fatalf("hand-made check: %q", reason)
	}
	if checks, _ := service.Store.Checks(ctx); len(checks) != 1 {
		t.Fatalf("checks: %d", len(checks))
	}
}
