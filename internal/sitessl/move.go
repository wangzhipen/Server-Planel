package sitessl

import (
	"context"
	"errors"
)

// Adopt takes over the certificate of a site that was moved to another host
// (internal/sitemove): the files arrived with the site; this records them
// for the target so they are shown, copied and renewed as before.
func (s *Service) Adopt(ctx context.Context, sourceHost, targetHost, domain string) error {
	if err := s.ready(); err != nil {
		return err
	}
	domain, err := normalizeDomain(domain)
	if err != nil {
		return err
	}
	source, err := s.Store.Get(ctx, certID(sourceHost, domain))
	if errors.Is(err, ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	chain, key, err := s.readPair(ctx, Cert{HostID: targetHost, Domain: domain})
	if err != nil {
		return err
	}
	cert, err := s.Upload(ctx, targetHost, domain, chain, key, Options{ForceHTTPS: source.ForceHTTPS, HSTS: source.HSTS})
	if err != nil {
		return err
	}
	// A certificate the panel renews keeps being renewed, now on the target.
	if source.CopyOf == "" {
		cert.Source, cert.AutoRenew, cert.DNSAccount, cert.Wildcard = source.Source, source.AutoRenew, source.DNSAccount, source.Wildcard
	}
	return s.Store.Save(ctx, cert)
}
