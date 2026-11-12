package probe

import (
	"context"
	"fmt"
	"net"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Status pages on their own domain: a request whose Host is a page's
// domain gets that page at "/" and nothing else of the panel.

var domainLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)

// NormalizeStatusDomain lowercases a domain and checks it is a full host
// name (at least two labels, no port, no IP address); "" stays "".
func NormalizeStatusDomain(value string) (string, error) {
	domain := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), ".")
	if domain == "" {
		return "", nil
	}
	labels := strings.Split(domain, ".")
	if len(domain) > 253 || len(labels) < 2 || net.ParseIP(domain) != nil {
		return "", fmt.Errorf("%w: the domain must be a full host name such as status.example.com", ErrInvalid)
	}
	for _, label := range labels {
		if !domainLabel.MatchString(label) {
			return "", fmt.Errorf("%w: the domain must be a full host name such as status.example.com", ErrInvalid)
		}
	}
	return domain, nil
}

func (s *Service) checkStatusDomain(ctx context.Context, id, value string) (string, error) {
	domain, err := NormalizeStatusDomain(value)
	if err != nil || domain == "" {
		return domain, err
	}
	pages, err := s.Store.StatusPages(ctx)
	if err != nil {
		return "", err
	}
	for _, other := range pages {
		if other.ID != id && other.Domain == domain {
			return "", fmt.Errorf("%w: status page %q already uses %s", ErrInvalid, other.Title, domain)
		}
	}
	return domain, nil
}

// statusDomains maps enabled pages' domains to their tokens; it is read on
// every request, so it is kept in memory and refreshed every minute or
// right after a page changes.
type statusDomainIndex struct {
	sync.Mutex
	tokens map[string]string
	at     time.Time
}

var statusDomains = &statusDomainIndex{}

func (i *statusDomainIndex) forget() {
	i.Lock()
	i.tokens = nil
	i.Unlock()
}

// TokenForHost returns the token of the enabled status page served on a
// request's Host (with or without a port).
func (s *Service) TokenForHost(ctx context.Context, host string) (string, bool) {
	if s == nil || s.Store == nil {
		return "", false
	}
	name := strings.ToLower(strings.TrimSpace(host))
	if split, _, err := net.SplitHostPort(name); err == nil {
		name = split
	}
	name = strings.TrimSuffix(name, ".")
	if name == "" || net.ParseIP(strings.Trim(name, "[]")) != nil || !strings.Contains(name, ".") {
		return "", false
	}
	statusDomains.Lock()
	defer statusDomains.Unlock()
	if statusDomains.tokens == nil || time.Since(statusDomains.at) > time.Minute {
		tokens := map[string]string{}
		if s.Store.ensureStatusTable(ctx) == nil {
			if pages, err := s.Store.StatusPages(ctx); err == nil {
				for _, page := range pages {
					if page.Enabled && page.Domain != "" {
						tokens[page.Domain] = page.Token
					}
				}
			}
		}
		statusDomains.tokens, statusDomains.at = tokens, time.Now()
	}
	token, ok := statusDomains.tokens[name]
	return token, ok
}
