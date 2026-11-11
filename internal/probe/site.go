package probe

import (
	"context"
	"fmt"
	"net"
	"strconv"
	"strings"
)

// lookupSiteIP resolves a new site's domain; tests replace it.
var lookupSiteIP = func(ctx context.Context, host string) ([]net.IP, error) {
	return net.DefaultResolver.LookupIP(ctx, "ip", host)
}

// WatchSite adds a "site unavailable" HTTP check from the panel for a website
// that was just created (delivery plan 2.3), so a site is watched without
// anyone remembering to add a probe. It adds nothing, and says why, when the
// site already has a check, or when the panel could not reach it anyway: a
// domain that does not resolve yet, or one that only points at private
// addresses, would page someone about a site that was never public.
func (s *Service) WatchSite(ctx context.Context, domain string, port int) (Check, string, error) {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	if s == nil || s.Store == nil {
		return Check{}, "", ErrInvalid
	}
	if domain == "" || !hostnamePattern.MatchString(domain) || strings.HasPrefix(domain, "*") {
		return Check{}, "not a hostname", nil
	}
	checks, err := s.Store.Checks(ctx)
	if err != nil {
		return Check{}, "", err
	}
	for _, check := range checks {
		if strings.EqualFold(check.Site, domain) || strings.EqualFold(check.Spec.Host(), domain) {
			return Check{}, "already watched by " + check.Name, nil
		}
	}
	ips, err := lookupSiteIP(ctx, domain)
	if err != nil || len(ips) == 0 {
		return Check{}, "the domain does not resolve yet", nil
	}
	for _, ip := range ips {
		if err := blockedIP(ip, false); err != nil {
			return Check{}, "the domain points at a private address", nil
		}
	}
	target := "http://" + domain + "/"
	if port == 443 {
		target = "https://" + domain + "/"
	} else if port > 0 && port != 80 {
		target = "http://" + net.JoinHostPort(domain, strconv.Itoa(port)) + "/"
	}
	check := Check{
		Name: fmt.Sprintf("网站可用性 %s", domain), Spec: Spec{Kind: KindHTTP, Target: target},
		Nodes: []string{PanelNode}, Interval: 300, Enabled: true, Site: domain,
		// Three failed runs (15 minutes) before an incident: a site that
		// was just created is often still being set up.
		Rules: Rules{FailCount: 3, Notify: []string{"down", "recover", "cert"}, CertDays: 14},
	}
	saved, err := s.Save(ctx, check)
	return saved, "", err
}
