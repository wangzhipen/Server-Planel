package sitessl

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	_ "modernc.org/sqlite"
)

func newTestService(t *testing.T) *Service {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "ssl.db"))
	if err != nil {
		t.Fatal(err)
	}
	// One connection: the issuing goroutine and the test take turns instead of
	// failing with SQLITE_BUSY on a loaded machine.
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { db.Close() })
	store, err := NewStore(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	s := NewService(store)
	s.ReachTLS = func(context.Context, string) bool { return true }
	s.Reach = func(context.Context, string, string) bool { return false }
	return s
}

// decode unwraps asRoot so a fake host can look at the real script.
func decode(t *testing.T, command string) string {
	start := strings.Index(command, "printf '%s' '") + len("printf '%s' '")
	end := strings.Index(command[start:], "'")
	data, err := base64.StdEncoding.DecodeString(command[start : start+end])
	if err != nil {
		t.Fatalf("not an asRoot script: %v", err)
	}
	return string(data)
}

type fakeHost struct {
	mu      sync.Mutex
	scripts []string
	inspect string
	csr     string
	reach   string
}

func (h *fakeHost) runner(t *testing.T) Runner {
	return func(_ context.Context, _ string, command string, _ time.Duration) (string, int, error) {
		script := decode(t, command)
		h.mu.Lock()
		h.scripts = append(h.scripts, script)
		h.mu.Unlock()
		switch {
		case strings.Contains(script, `echo "site enabled"`):
			return h.inspect, 0, nil
		case strings.Contains(script, "openssl req -new"):
			return h.csr, 0, nil
		case strings.Contains(script, "__READY__"):
			return h.reach + "__READY__\n", 0, nil
		case strings.Contains(script, "mktemp -d /tmp/sp-ssl"):
			return "/tmp/sp-ssl.AbC123xy\n", 0, nil
		case strings.Contains(script, ".b64 && echo __OK__"):
			return "__OK__\n", 0, nil
		case strings.Contains(script, "__INSTALLED__"):
			return "__INSTALLED__\n", 0, nil
		case strings.Contains(script, "__REMOVED__"):
			return "__REMOVED__\n", 0, nil
		}
		return "", 0, nil
	}
}

func (h *fakeHost) find(fragment string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, script := range h.scripts {
		if strings.Contains(script, fragment) {
			return script
		}
	}
	return ""
}

const enabledSite = "site enabled\nnginx 1.20.1\nnames example.com www.example.com\nport 80\n"

func selfSigned(t *testing.T, names []string, notAfter time.Time) (string, string, *ecdsa.PrivateKey) {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{SerialNumber: big.NewInt(7), Subject: pkix.Name{CommonName: names[0], Organization: []string{"Test CA"}}, DNSNames: names, NotBefore: time.Now().Add(-time.Hour), NotAfter: notAfter}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, _ := x509.MarshalECPrivateKey(key)
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})), string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER})), key
}

func TestNamesAndSiteChecks(t *testing.T) {
	for name, want := range map[string]bool{"example.com": true, "a.b-c.cn": true, "localhost": false, "1.2.3.4": false, "*.example.com": false, "ex ample.com": false, "-a.com": false} {
		if validName(name) != want {
			t.Errorf("validName(%q) = %v", name, !want)
		}
	}
	site := parseInspect(enabledSite + "ssl on\ncert notAfter=Jan  5 10:00:00 2027 GMT\ncert issuer=C = US, O = Let's Encrypt, CN = E6\n")
	if site.State != "enabled" || site.Port != 80 || !site.HTTPS || site.NginxVersion != "1.20.1" || len(site.Names) != 2 || site.CertNotAfter != "2027-01-05T10:00:00Z" || site.CertIssuer != "Let's Encrypt" {
		t.Fatalf("parse: %+v", site)
	}
	names, err := checkSite(site, "www.example.com", true)
	if err != nil || names[0] != "www.example.com" || len(names) != 2 {
		t.Fatalf("names %v %v", names, err)
	}
	if _, err := checkSite(Site{State: "enabled", Port: 8080}, "example.com", true); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "80") {
		t.Fatalf("port 8080 must need port 80 for Let's Encrypt: %v", err)
	}
	if _, err := checkSite(Site{State: "enabled", Port: 8080}, "example.com", false); err != nil {
		t.Fatalf("uploads work on any port but 443: %v", err)
	}
	if _, err := checkSite(Site{State: "disabled", Port: 80}, "example.com", false); !errors.Is(err, ErrInvalid) {
		t.Fatal("disabled site must be refused")
	}
}

func TestSSLConfFollowsNginxVersionAndOptions(t *testing.T) {
	modern := sslConf("example-com", "1.26.2", Options{ForceHTTPS: true, HSTS: true})
	if !strings.Contains(modern, "listen 443 ssl;\nhttp2 on;") || !strings.Contains(modern, "return 301 https://") || !strings.Contains(modern, "acme-challenge") || !strings.Contains(modern, "Strict-Transport-Security") {
		t.Fatalf("modern conf:\n%s", modern)
	}
	old := sslConf("example-com", "1.20.1", Options{})
	if !strings.Contains(old, "listen 443 ssl http2;") || strings.Contains(old, "http2 on") || strings.Contains(old, "return 301") || strings.Contains(old, "Strict-Transport") {
		t.Fatalf("old conf:\n%s", old)
	}
}

// TestScriptsParse runs every host script through sh -n when a shell exists.
func TestScriptsParse(t *testing.T) {
	shell, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no sh")
	}
	challenge, err := challengeScript("example-com", []string{"example.com"}, map[string]string{"tok_en-123456": "tok_en-123456.thumbprint_x"}, "abcdef0123456789", "fedcba9876543210")
	if err != nil {
		t.Fatal(err)
	}
	csr, _ := csrScript("example-com", []string{"example.com", "www.example.com"})
	install, _ := installScript("example-com", "/tmp/sp-ssl.AbC123xy", "new", sslConf("example-com", "1.26.0", Options{ForceHTTPS: true}))
	upload, _ := installScript("example-com", "/tmp/sp-ssl.AbC123xy", "stage", sslConf("example-com", "1.20.0", Options{}))
	stage, _ := stageScript("/tmp/sp-ssl.AbC123xy", "chain", "QUJD", true)
	for name, script := range map[string]string{"inspect": inspectScript("example-com"), "challenge": challenge, "cleanup": cleanupChallengeScript([]string{"tok_en-123456"}), "csr": csr, "install": install, "upload": upload, "conf": confScript("example-com", "listen 443 ssl;"), "remove": removeScript("example-com"), "stage": stage} {
		file := filepath.Join(t.TempDir(), name+".sh")
		if err := os.WriteFile(file, []byte(script), 0o600); err != nil {
			t.Fatal(err)
		}
		if output, err := exec.Command(shell, "-n", file).CombinedOutput(); err != nil {
			t.Errorf("%s does not parse: %v %s\n%s", name, err, output, script)
		}
	}
	if !strings.Contains(challenge, "printf '%s' 'tok_en-123456.thumbprint_x' > \"$A/tok_en-123456\"") {
		t.Fatalf("challenge answer missing:\n%s", challenge)
	}
	if _, err := challengeScript("example-com", []string{"example.com"}, map[string]string{"bad token'": "x"}, "abcdef0123456789", "fedcba9876543210"); !errors.Is(err, ErrInvalid) {
		t.Fatal("unsafe token must be refused")
	}
	if _, err := stageScript("/tmp/../etc", "chain", "QUJD", true); !errors.Is(err, ErrInvalid) {
		t.Fatal("stage dir must be validated")
	}
}

func TestUploadInstallsMatchingCertificate(t *testing.T) {
	s := newTestService(t)
	host := &fakeHost{inspect: "site enabled\nnginx 1.26.0\nnames example.com\nport 80\n"}
	s.Runner = host.runner(t)
	certPEM, keyPEM, _ := selfSigned(t, []string{"example.com"}, time.Now().Add(90*24*time.Hour))
	cert, err := s.Upload(context.Background(), "h1", "Example.com", certPEM, keyPEM, Options{ForceHTTPS: true, AutoRenew: true})
	if err != nil {
		t.Fatal(err)
	}
	if cert.State != "active" || cert.Source != "upload" || cert.AutoRenew || !cert.ForceHTTPS || cert.Issuer != "Test CA" || cert.NotAfter == "" {
		t.Fatalf("cert %+v", cert)
	}
	install := host.find("__INSTALLED__")
	if !strings.Contains(install, `base64 -d "$T/key.b64" > "$K/key.pem"`) || !strings.Contains(install, "return 301") || !strings.Contains(install, "http2 on;") {
		t.Fatalf("install script:\n%s", install)
	}
	if host.find("key.b64 && echo __OK__") == "" {
		t.Fatal("key was not staged")
	}
	list, _ := s.List(context.Background(), "h1")
	if len(list) != 1 || list[0].ID != "h1|example.com" {
		t.Fatalf("list %+v", list)
	}

	_, otherKey, _ := selfSigned(t, []string{"example.com"}, time.Now().Add(time.Hour))
	if _, err := s.Upload(context.Background(), "h1", "example.com", certPEM, otherKey, Options{}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("mismatched key must be refused: %v", err)
	}
	wrongPEM, wrongKey, _ := selfSigned(t, []string{"other.com"}, time.Now().Add(time.Hour))
	if _, err := s.Upload(context.Background(), "h1", "example.com", wrongPEM, wrongKey, Options{}); !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "other.com") {
		t.Fatalf("certificate for another name must be refused: %v", err)
	}

	if err := s.Remove(context.Background(), "h1|example.com"); err != nil {
		t.Fatal(err)
	}
	if list, _ := s.List(context.Background(), "h1"); len(list) != 0 {
		t.Fatal("record not removed")
	}
}

func TestRequestRunsOrderAndStopsWhenDomainUnreachable(t *testing.T) {
	s := newTestService(t)
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	csrDER, _ := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{DNSNames: []string{"example.com", "www.example.com"}}, key)
	host := &fakeHost{inspect: enabledSite, csr: string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE REQUEST", Bytes: csrDER})), reach: "reach example.com ok\nreach www.example.com ok\n"}
	s.Runner = host.runner(t)
	leafPEM, _, _ := selfSigned(t, []string{"example.com", "www.example.com"}, time.Now().Add(90*24*time.Hour))
	block, _ := pem.Decode([]byte(leafPEM))
	s.ACME = func(ctx context.Context, names []string, csr []byte, method string, publish func(context.Context, []Answer) error) ([][]byte, error) {
		if len(names) != 2 || names[0] != "example.com" {
			t.Errorf("names %v", names)
		}
		if err := publish(ctx, []Answer{{Name: "example.com", Token: "tokenAAAA1111", Value: "tokenAAAA1111.thumb"}}); err != nil {
			return nil, err
		}
		return [][]byte{block.Bytes}, nil
	}
	cert, err := s.Request(context.Background(), "h1", "example.com", Options{AutoRenew: true})
	if err != nil || cert.State != "issuing" {
		t.Fatalf("request %+v %v", cert, err)
	}
	if _, err := s.Request(context.Background(), "h1", "example.com", Options{}); !errors.Is(err, ErrBusy) {
		t.Fatalf("second request while issuing must be refused: %v", err)
	}
	final := waitSettled(t, s, "h1|example.com")
	if final.State != "active" || final.Source != "letsencrypt" || !final.AutoRenew || final.NotAfter == "" || final.LastError != "" {
		t.Fatalf("final %+v", final)
	}
	if host.find(`mv -f "$K/new.key" "$K/key.pem"`) == "" || host.find("rm -f /var/www/.server-panel-acme/.well-known/acme-challenge/tokenAAAA1111") == "" {
		t.Fatal("install with the host key and token cleanup expected")
	}

	// Unreachable domain: the order stops before validation.
	host.reach = "reach example.com ok\nreach www.example.com fail\n"
	accepted := false
	s.ACME = func(ctx context.Context, names []string, csr []byte, method string, publish func(context.Context, []Answer) error) ([][]byte, error) {
		if err := publish(ctx, []Answer{{Name: "example.com", Token: "tokenBBBB2222", Value: "tokenBBBB2222.thumb"}}); err != nil {
			return nil, err
		}
		accepted = true
		return nil, errors.New("unreachable")
	}
	if _, err := s.Request(context.Background(), "h1", "example.com", Options{AutoRenew: true}); err != nil {
		t.Fatal(err)
	}
	final = waitSettled(t, s, "h1|example.com")
	if accepted || final.State != "active" || !strings.Contains(final.LastError, "www.example.com") || !strings.Contains(final.LastError, "80") {
		t.Fatalf("renewal failure must keep the working cert and explain: %+v accepted=%v", final, accepted)
	}
}

func waitSettled(t *testing.T, s *Service, id string) Cert {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		cert, err := s.Store.Get(context.Background(), id)
		if err == nil && cert.State != "issuing" {
			s.mu.Lock()
			busy := s.running[id]
			s.mu.Unlock()
			if !busy {
				return cert
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("issuance did not settle")
	return Cert{}
}

func TestSweepRenewsAndWarns(t *testing.T) {
	s := newTestService(t)
	host := &fakeHost{inspect: enabledSite}
	s.Runner = host.runner(t)
	notes := []string{}
	s.Notify = func(level, title, text string) { notes = append(notes, title) }
	issued := 0
	s.ACME = func(context.Context, []string, []byte, string, func(context.Context, []Answer) error) ([][]byte, error) {
		issued++
		return nil, errors.New("boom")
	}
	now := time.Now()
	soon := stamp(now.Add(10 * 24 * time.Hour))
	_ = s.Store.Save(context.Background(), Cert{ID: "h1|example.com", HostID: "h1", Domain: "example.com", Source: "letsencrypt", State: "active", AutoRenew: true, NotAfter: soon})
	_ = s.Store.Save(context.Background(), Cert{ID: "h1|up.example.com", HostID: "h1", Domain: "up.example.com", Source: "upload", State: "active", NotAfter: soon})
	_ = s.Store.Save(context.Background(), Cert{ID: "h1|far.example.com", HostID: "h1", Domain: "far.example.com", Source: "letsencrypt", State: "active", AutoRenew: true, NotAfter: stamp(now.Add(80 * 24 * time.Hour))})
	s.sweep(context.Background())
	renewing, _ := s.Store.Get(context.Background(), "h1|example.com")
	if renewing.LastAttempt == "" || renewing.LastError == "" || renewing.State != "active" {
		t.Fatalf("renewal attempt not recorded: %+v", renewing)
	}
	uploaded, _ := s.Store.Get(context.Background(), "h1|up.example.com")
	if uploaded.WarnedAt == "" {
		t.Fatal("uploaded certificate near expiry must warn")
	}
	if len(notes) != 2 {
		t.Fatalf("notes %v", notes)
	}
	// Within the retry window nothing runs again.
	notes = nil
	s.sweep(context.Background())
	if len(notes) != 0 {
		t.Fatalf("no repeat inside retry/warn windows: %v", notes)
	}
}

func TestSweepForgetsDeletedSites(t *testing.T) {
	s := newTestService(t)
	host := &fakeHost{inspect: "site missing\nnginx 1.20.1\n"}
	s.Runner = host.runner(t)
	s.Notify = func(level, title, text string) { t.Errorf("no notification for a deleted site: %s", title) }
	_ = s.Store.Save(context.Background(), Cert{ID: "h1|gone.example.com", HostID: "h1", Domain: "gone.example.com", Source: "letsencrypt", State: "active", AutoRenew: true, NotAfter: stamp(time.Now().Add(5 * 24 * time.Hour))})
	s.sweep(context.Background())
	if _, err := s.Store.Get(context.Background(), "h1|gone.example.com"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("record of a deleted site must be dropped: %v", err)
	}
}

// Audit 2026-12-05: an Apache host only heard "nginx is not installed".
func TestApacheHostIsNamed(t *testing.T) {
	site := parseInspect("site missing\nnginx missing\napache apache2\n")
	if site.Apache != "apache2" || !site.NginxMissing {
		t.Fatalf("%+v", site)
	}
	if _, err := checkSite(site, "example.com", true); err == nil || !strings.Contains(err.Error(), "Apache") {
		t.Fatalf("want an Apache answer, got %v", err)
	}
}
