package sitessl

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"
)

func TestIssueLocalSignsAKeyMadeHere(t *testing.T) {
	s := newTestService(t)
	var method string
	s.ACME = func(_ context.Context, names []string, csrDER []byte, how string, _ func(context.Context, []Answer) error) ([][]byte, error) {
		method = how
		csr, err := x509.ParseCertificateRequest(csrDER)
		if err != nil || csr.CheckSignature() != nil || len(csr.DNSNames) != 1 || csr.DNSNames[0] != "panel.example.com" || names[0] != "panel.example.com" {
			return nil, errors.New("bad CSR")
		}
		caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		template := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: names[0]}, DNSNames: names, NotBefore: time.Now(), NotAfter: time.Now().Add(90 * 24 * time.Hour)}
		parent := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "fake LE"}}
		der, err := x509.CreateCertificate(rand.Reader, template, parent, csr.PublicKey, caKey)
		return [][]byte{der}, err
	}
	certPEM, keyPEM, err := s.IssueLocal(context.Background(), "Panel.Example.com", "dns-1")
	if err != nil {
		t.Fatal(err)
	}
	if method != "dns-01" {
		t.Fatalf("the panel must prove its name with DNS-01, used %q", method)
	}
	if _, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM)); err != nil {
		t.Fatalf("certificate and key do not match: %v", err)
	}
}

func TestIssueLocalNeedsADNSAccountAndAValidName(t *testing.T) {
	s := newTestService(t)
	s.ACME = func(context.Context, []string, []byte, string, func(context.Context, []Answer) error) ([][]byte, error) {
		t.Fatal("no order may start")
		return nil, nil
	}
	if _, _, err := s.IssueLocal(context.Background(), "panel.example.com", " "); err == nil || !strings.Contains(err.Error(), "DNS") {
		t.Fatalf("missing DNS account: %v", err)
	}
	if _, _, err := s.IssueLocal(context.Background(), "not a domain", "dns-1"); err == nil {
		t.Fatal("an invalid domain must be refused")
	}
}

func TestIssueLocalReportsACMEFailure(t *testing.T) {
	s := newTestService(t)
	s.ACME = func(context.Context, []string, []byte, string, func(context.Context, []Answer) error) ([][]byte, error) {
		return nil, errors.New("urn:ietf:params:acme:error:rateLimited: too many certificates")
	}
	if _, _, err := s.IssueLocal(context.Background(), "panel.example.com", "dns-1"); err == nil {
		t.Fatal("an ACME failure must come back as an error")
	}
}
