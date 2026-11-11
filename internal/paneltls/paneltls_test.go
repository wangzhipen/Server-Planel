package paneltls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestManagerGeneratesAndPrefersCustom(t *testing.T) {
	dir := t.TempDir()
	m, err := New(dir, 8443)
	if err != nil {
		t.Fatal(err)
	}
	info := m.Info()
	if info.Source != "generated" || !info.SelfSigned || info.Fingerprint == "" || !strings.Contains(info.PEM, "BEGIN CERTIFICATE") {
		t.Fatalf("generated info = %+v", info)
	}
	if !m.NeedsPinning("https://127.0.0.1:8443") {
		t.Fatal("a self-signed certificate must be pinned")
	}
	// The installation certificate wins over the generated one.
	other := t.TempDir()
	if err := generate(filepath.Join(other, "c.crt"), filepath.Join(other, "c.key")); err != nil {
		t.Fatal(err)
	}
	certPEM, _ := os.ReadFile(filepath.Join(other, "c.crt"))
	keyPEM, _ := os.ReadFile(filepath.Join(other, "c.key"))
	if _, err := m.SetCustom("not a cert", string(keyPEM)); err == nil {
		t.Fatal("invalid certificate accepted")
	}
	custom, err := m.SetCustom(string(certPEM), string(keyPEM))
	if err != nil || custom.Source != "custom" || custom.Fingerprint == info.Fingerprint {
		t.Fatalf("custom = %+v, %v", custom, err)
	}
	served, _ := m.GetCertificate(&tls.ClientHelloInfo{})
	if served == nil {
		t.Fatal("no certificate served")
	}
	back, err := m.ClearCustom()
	if err != nil || back.Fingerprint != info.Fingerprint {
		t.Fatalf("clear = %+v, %v", back, err)
	}
}

func TestGateRedirectsBrowsersAndKeepsAgents(t *testing.T) {
	m, err := New(t.TempDir(), 8443)
	if err != nil {
		t.Fatal(err)
	}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusTeapot) })
	remote := "203.0.113.5"
	gate := m.Gate(next, func(*http.Request) string { return remote }, func(r *http.Request) bool { return false })
	do := func(method, path string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, "http://panel.example:8080"+path, nil)
		recorder := httptest.NewRecorder()
		gate.ServeHTTP(recorder, request)
		return recorder
	}
	if got := do("GET", "/app/hosts?x=1"); got.Code != http.StatusPermanentRedirect || got.Header().Get("Location") != "https://panel.example:8443/app/hosts?x=1" {
		t.Fatalf("browser redirect = %d %s", got.Code, got.Header().Get("Location"))
	}
	if got := do("POST", "/api/v8/hosts"); got.Code != http.StatusForbidden {
		t.Fatalf("plain API write = %d", got.Code)
	}
	for _, path := range []string{"/agent/v8/heartbeat", "/agent/linux/install.sh", "/api/v8/agent/windows/bootstrap.ps1", "/health"} {
		if got := do("POST", path); got.Code != http.StatusTeapot {
			t.Fatalf("%s = %d", path, got.Code)
		}
	}
	_ = m.SaveSettings(Settings{RedirectBrowsers: true, BlockAgentHTTP: true})
	if got := do("POST", "/agent/v8/heartbeat"); got.Code != http.StatusForbidden {
		t.Fatalf("blocked agent = %d", got.Code)
	}
	if got := do("GET", "/agent/linux/install.sh"); got.Code != http.StatusTeapot {
		t.Fatalf("installer must stay reachable: %d", got.Code)
	}
	remote = "127.0.0.1"
	if got := do("POST", "/agent/v8/heartbeat"); got.Code != http.StatusTeapot {
		t.Fatalf("local agent = %d", got.Code)
	}
}

func TestTransportsSnapshot(t *testing.T) {
	var transports Transports
	transports.Observe("a", true)
	transports.Observe("b", false)
	snapshot := transports.Snapshot()
	if snapshot["a"] != "https" || snapshot["b"] != "http" || len(snapshot) != 2 {
		t.Fatalf("snapshot = %v", snapshot)
	}
}

func TestCustomCertificateOnlyForItsNames(t *testing.T) {
	m, err := New(t.TempDir(), 8443)
	if err != nil {
		t.Fatal(err)
	}
	own := m.Info()
	certPEM, keyPEM := domainCertificate(t, "panel.example.com")
	if _, err := m.SetCustom(certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
	byName, _ := m.GetCertificate(&tls.ClientHelloInfo{ServerName: "panel.example.com"})
	byIP, _ := m.GetCertificate(&tls.ClientHelloInfo{})
	if byName == nil || byIP == nil || byName == byIP {
		t.Fatal("the custom certificate must only answer for its own name")
	}
	pinned, _ := m.PinFor("https://203.0.113.9:8443")
	if pinned != own.PEM {
		t.Fatal("Agents reaching the panel by IP must keep pinning the panel's own certificate")
	}
	if domain, _ := m.PinFor("https://panel.example.com:8443"); domain == own.PEM {
		t.Fatal("the domain must pin the custom certificate")
	}
}

func domainCertificate(t *testing.T, name string) (string, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
}

// caSignedPair returns a leaf for name signed by a fresh private CA, with the
// CA in the chain, like the installer's certificate.
func caSignedPair(t *testing.T, name string) (string, string) {
	t.Helper()
	caKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	caTemplate := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "Server Panel CA"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign}
	caDER, err := x509.CreateCertificate(rand.Reader, caTemplate, caTemplate, &caKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(caDER)
	leafKey, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	leafTemplate := &x509.Certificate{SerialNumber: big.NewInt(2), Subject: pkix.Name{CommonName: name}, DNSNames: []string{name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(24 * time.Hour), ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	leafDER, err := x509.CreateCertificate(rand.Reader, leafTemplate, ca, &leafKey.PublicKey, caKey)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(leafKey)
	chain := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: leafDER})) + string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: caDER}))
	return chain, string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}))
}

// The installer's certificate is signed by its own CA, so it is not
// self-signed in form, but no browser trusts it: it must never get HSTS,
// which would take away the browser's "continue anyway".
func TestInstallationCertificateGetsNoHSTS(t *testing.T) {
	dir := t.TempDir()
	certPEM, keyPEM := caSignedPair(t, "panel.example")
	if err := os.WriteFile(filepath.Join(dir, "panel.crt"), []byte(certPEM), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "panel.key"), []byte(keyPEM), 0o600); err != nil {
		t.Fatal(err)
	}
	m, err := New(dir, 8443)
	if err != nil {
		t.Fatal(err)
	}
	if info := m.Info(); info.Source != "installation" || !info.SelfSigned {
		t.Fatalf("installation certificate: %+v", info)
	}
	_ = m.SaveSettings(Settings{RedirectBrowsers: true})
	hsts := func() string {
		request := httptest.NewRequest("GET", "https://panel.example:8443/", nil)
		request.TLS = &tls.ConnectionState{}
		recorder := httptest.NewRecorder()
		m.Strict(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).ServeHTTP(recorder, request)
		return recorder.Header().Get("Strict-Transport-Security")
	}
	if got := hsts(); got != "" {
		t.Fatalf("HSTS with the installation certificate: %q", got)
	}
	// The same CA-signed chain uploaded by an administrator is taken at its
	// word: their browsers may trust their own CA.
	if _, err := m.SetCustom(certPEM, keyPEM); err != nil {
		t.Fatal(err)
	}
	if info := m.Info(); info.Source != "custom" || info.SelfSigned {
		t.Fatalf("custom certificate: %+v", info)
	}
	if got := hsts(); got == "" {
		t.Fatal("no HSTS with an administrator's certificate")
	}
}
