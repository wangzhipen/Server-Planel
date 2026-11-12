package probe

import (
	"context"
	"errors"
	"testing"
)

func TestStatusPageDomain(t *testing.T) {
	ctx := context.Background()
	service := newTestService(t)
	statusDomains.forget()
	check, err := service.Save(ctx, Check{Name: "site", Spec: Spec{Kind: KindHTTP, Target: "https://example.com/"}, Enabled: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{"localhost", "status", "1.2.3.4", "status.example.com:8443", "-x.example.com", "a_b.example.com", "https://status.example.com"} {
		if _, err := service.SaveStatusPage(ctx, StatusPage{Title: "x", Checks: []string{check.ID}, Domain: bad}, false); !errors.Is(err, ErrInvalid) {
			t.Errorf("domain %q accepted: %v", bad, err)
		}
	}
	page, err := service.SaveStatusPage(ctx, StatusPage{Title: "Status", Checks: []string{check.ID}, Enabled: true, Domain: " Status.Example.COM. "}, false)
	if err != nil || page.Domain != "status.example.com" {
		t.Fatalf("page=%+v err=%v", page, err)
	}
	if _, err := service.SaveStatusPage(ctx, StatusPage{Title: "Other", Checks: []string{check.ID}, Domain: "status.example.com"}, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("a second page took the same domain: %v", err)
	}
	for _, host := range []string{"status.example.com", "STATUS.example.com:443", "status.example.com."} {
		if token, ok := service.TokenForHost(ctx, host); !ok || token != page.Token {
			t.Errorf("%s: %q %v", host, token, ok)
		}
	}
	for _, host := range []string{"panel.example.com", "113.44.208.126:8443", "", "[::1]:8443", "localhost"} {
		if _, ok := service.TokenForHost(ctx, host); ok {
			t.Errorf("%q served a status page", host)
		}
	}
	// Saving the page again keeps the domain with it; disabling stops it.
	page.Enabled = false
	if _, err := service.SaveStatusPage(ctx, page, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := service.TokenForHost(ctx, "status.example.com"); ok {
		t.Fatal("a disabled page is still served on its domain")
	}
	page.Enabled, page.Domain = true, ""
	if _, err := service.SaveStatusPage(ctx, page, false); err != nil {
		t.Fatal(err)
	}
	if _, ok := service.TokenForHost(ctx, "status.example.com"); ok {
		t.Fatal("a removed domain is still served")
	}
}
