package sitessl

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"strings"
)

// IssueLocal gets a Let's Encrypt certificate for the panel itself. The key
// is made here, not on a managed host, and the name is proved with DNS-01
// through one of the DNS accounts, because the panel seldom listens on port
// 80 or 443. It returns the chain and key as PEM.
func (s *Service) IssueLocal(ctx context.Context, domain, dnsAccount string) (string, string, error) {
	// No managed host is involved, so no Runner is needed.
	if s == nil || s.Store == nil {
		return "", "", ErrUnavailable
	}
	domain, err := normalizeDomain(domain)
	if err != nil {
		return "", "", err
	}
	if strings.TrimSpace(dnsAccount) == "" {
		return "", "", errors.New("选择一个 DNS 账号，用 DNS 验证申请面板证书 / choose a DNS account for DNS validation")
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return "", "", err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{Subject: pkix.Name{CommonName: domain}, DNSNames: []string{domain}}, key)
	if err != nil {
		return "", "", err
	}
	removeDNS := func() {}
	defer func() { removeDNS() }()
	publish := func(ctx context.Context, answers []Answer) error {
		cleanup, err := s.publishDNS(ctx, dnsAccount, answers)
		removeDNS = cleanup
		return err
	}
	chain, err := s.ACME(ctx, []string{domain}, csr, "dns-01", publish)
	if err != nil {
		return "", "", errors.New(acmeText(err))
	}
	var certPEM strings.Builder
	for _, der := range chain {
		_ = pem.Encode(&certPEM, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	der, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return "", "", err
	}
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der})
	return certPEM.String(), string(keyPEM), nil
}
