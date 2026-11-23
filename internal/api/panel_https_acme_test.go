package api

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/paneltls"
)

// trustedPair makes a CA-signed (not self-signed) certificate for name that
// expires after life.
func trustedPair(t *testing.T, name string, life time.Duration) (string, string) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	ca := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(365 * 24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, ca, ca, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	caCert, _ := x509.ParseCertificate(caDER)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leaf := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(life), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, leaf, caCert, &key.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})) + string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
	return certPEM, string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
}

type notes struct {
	mu    sync.Mutex
	items []string
}

func (n *notes) add(_, title, text string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.items = append(n.items, title+" | "+text)
}

func (n *notes) list() []string {
	n.mu.Lock()
	defer n.mu.Unlock()
	return append([]string(nil), n.items...)
}

func newHTTPSHandler(t *testing.T) (*PanelHTTPSHandler, *notes) {
	t.Helper()
	manager, err := paneltls.New(t.TempDir(), 8443)
	if err != nil {
		t.Fatal(err)
	}
	sent := &notes{}
	return &PanelHTTPSHandler{TLS: manager, Notify: sent.add}, sent
}

func waitIdle(t *testing.T, h *PanelHTTPSHandler) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		h.acme.mu.Lock()
		busy := h.acme.issuing
		h.acme.mu.Unlock()
		if !busy {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the certificate request never finished")
}

func TestCertificateCheckLeavesSelfSignedAlone(t *testing.T) {
	h, sent := newHTTPSHandler(t)
	h.Issue = func(context.Context, string, string) (string, string, error) {
		t.Fatal("a self-signed certificate must not be renewed")
		return "", "", nil
	}
	h.CheckCertificate(time.Now().Add(20 * 365 * 24 * time.Hour))
	if len(sent.list()) != 0 {
		t.Fatalf("warnings for a self-signed certificate: %v", sent.list())
	}
}

func TestCertificateCheckWarnsOncePerThreshold(t *testing.T) {
	h, sent := newHTTPSHandler(t)
	certPEM, keyPEM := trustedPair(t, "panel.example.com", 60*24*time.Hour)
	if _, err := h.TLS.SetCustom(certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	h.CheckCertificate(now) // 60 days left: nothing
	if len(sent.list()) != 0 {
		t.Fatalf("warned too early: %v", sent.list())
	}
	h.CheckCertificate(now.Add(35 * 24 * time.Hour)) // about 25 days left
	h.CheckCertificate(now.Add(36 * 24 * time.Hour)) // same threshold: no repeat
	if got := sent.list(); len(got) != 1 || !strings.Contains(got[0], "Settings") {
		t.Fatalf("want one warning that says where to replace it, got %v", got)
	}
	h.CheckCertificate(now.Add(55 * 24 * time.Hour)) // about 5 days left
	if got := sent.list(); len(got) != 2 {
		t.Fatalf("want a second warning at the 7-day threshold, got %v", got)
	}
}

func TestCertificateCheckRenewsLetsEncrypt(t *testing.T) {
	h, sent := newHTTPSHandler(t)
	oldPEM, oldKey := trustedPair(t, "panel.example.com", 20*24*time.Hour)
	if _, err := h.TLS.SetCustom(oldPEM, oldKey); err != nil {
		t.Fatal(err)
	}
	settings := h.TLS.Settings()
	settings.ACMEDomain, settings.ACMEAccount = "panel.example.com", "dns-1"
	if err := h.TLS.SaveSettings(settings); err != nil {
		t.Fatal(err)
	}
	newPEM, newKey := trustedPair(t, "panel.example.com", 90*24*time.Hour)
	var asked []string
	h.Issue = func(_ context.Context, domain, account string) (string, string, error) {
		asked = append(asked, domain+"/"+account)
		return newPEM, newKey, nil
	}
	h.CheckCertificate(time.Now())
	waitIdle(t, h)
	if len(asked) != 1 || asked[0] != "panel.example.com/dns-1" {
		t.Fatalf("renewal asked for %v", asked)
	}
	if left := time.Until(h.TLS.Info().NotAfter); left < 80*24*time.Hour {
		t.Fatalf("the renewed certificate is not in use (expires in %v)", left)
	}
	if got := sent.list(); len(got) != 1 || !strings.Contains(got[0], "Renewal is running") {
		t.Fatalf("want one note that renewal is running, got %v", got)
	}
}

func TestFailedRequestKeepsCertificateAndReports(t *testing.T) {
	h, sent := newHTTPSHandler(t)
	before := h.TLS.Info().Fingerprint
	h.Issue = func(context.Context, string, string) (string, string, error) {
		return "", "", errors.New("DNS record never appeared")
	}
	if !h.startACME("panel.example.com", "dns-1", true) {
		t.Fatal("the first request must start")
	}
	waitIdle(t, h)
	if h.TLS.Info().Fingerprint != before {
		t.Fatal("a failed request must keep the certificate in use")
	}
	if h.TLS.Settings().ACMEDomain != "" {
		t.Fatal("a failed first request must not turn renewal on")
	}
	view := h.acmeView()
	if !strings.Contains(view["lastError"].(string), "DNS record") {
		t.Fatalf("the page must show the error, got %v", view)
	}
	// The notice goes out just after the request is marked finished.
	got := sent.list()
	for deadline := time.Now().Add(2 * time.Second); len(got) == 0 && time.Now().Before(deadline); got = sent.list() {
		time.Sleep(10 * time.Millisecond)
	}
	if len(got) != 1 || !strings.Contains(got[0], "DNS record") {
		t.Fatalf("want a failure notice, got %v", got)
	}
}

func TestOnlyOneRequestAtATime(t *testing.T) {
	h, _ := newHTTPSHandler(t)
	release := make(chan struct{})
	h.Issue = func(context.Context, string, string) (string, string, error) {
		<-release
		return "", "", errors.New("stopped")
	}
	if !h.startACME("panel.example.com", "dns-1", true) {
		t.Fatal("the first request must start")
	}
	if h.startACME("panel.example.com", "dns-1", true) {
		t.Fatal("a second request must wait for the first")
	}
	close(release)
	waitIdle(t, h)
}

func TestIssuedCertificateMustMatch(t *testing.T) {
	h, _ := newHTTPSHandler(t)
	h.Issue = func(context.Context, string, string) (string, string, error) {
		return "not a certificate", "not a key", nil
	}
	h.startACME("panel.example.com", "dns-1", true)
	waitIdle(t, h)
	if h.acmeView()["lastError"] == "" || h.TLS.Settings().ACMEDomain != "" {
		t.Fatal("a broken certificate must be refused and renewal left off")
	}
}
