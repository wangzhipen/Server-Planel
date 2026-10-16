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
