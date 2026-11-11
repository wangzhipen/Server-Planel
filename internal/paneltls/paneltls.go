// Package paneltls serves the panel over HTTPS by itself, so the panel is
// encrypted without depending on a reverse proxy.
//
// The certificate comes from, in order:
//
//	<dir>/custom.crt + custom.key   an administrator's certificate (uploaded)
//	<dir>/panel.crt  + panel.key    the installation certificate (upgrade.sh
//	                                seeds it from /etc/server-panel/tls-*.pem,
//	                                which Agents already trust for the Relay)
//	generated                       a self-signed certificate for this host
//
// Files are re-read when they change, so a new certificate needs no restart.
// The plain-HTTP listener keeps serving Agents that still use it and sends
// browsers to HTTPS (see Gate).
package paneltls

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Settings are the administrator's HTTPS choices.
type Settings struct {
	// RedirectBrowsers sends browsers on plain HTTP to HTTPS (default on).
	RedirectBrowsers bool `json:"redirectBrowsers"`
	// BlockAgentHTTP rejects Agents that still report over plain HTTP.
	BlockAgentHTTP bool `json:"blockAgentHttp"`
	// ACMEDomain and ACMEAccount keep a Let's Encrypt certificate renewed:
	// the panel's domain and the DNS account that proves it.
	ACMEDomain  string `json:"acmeDomain,omitempty"`
	ACMEAccount string `json:"acmeAccount,omitempty"`
}

// Info describes the certificate in use.
type Info struct {
	Source      string    `json:"source"` // custom | installation | generated
	Subject     string    `json:"subject"`
	Names       []string  `json:"names"`
	NotAfter    time.Time `json:"notAfter"`
	Fingerprint string    `json:"fingerprint"` // SHA-256 of the certificate, hex with colons
	SelfSigned  bool      `json:"selfSigned"`  // not trusted by browsers: self-signed, or made by the panel or its installer
	PEM         string    `json:"pem"`         // public certificate chain
}

// Manager loads and serves the panel certificate.
type Manager struct {
	Dir  string
	Port int

	mu   sync.Mutex
	cert *tls.Certificate
	info Info
	// fallback is the panel's own certificate while a custom one is in use.
	// Agents reach the panel by IP and trust (pin) the panel's own
	// certificate, so a purchased domain certificate must not replace it for
	// them: it is served only to clients that ask for one of its names.
	fallback  *tls.Certificate
	loadedAt  map[string]time.Time
	checkedAt time.Time
	settings  Settings
}

var ErrInvalid = errors.New("invalid certificate")

func New(dir string, port int) (*Manager, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	m := &Manager{Dir: dir, Port: port, settings: Settings{RedirectBrowsers: true}}
	if raw, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil {
		_ = json.Unmarshal(raw, &m.settings)
	}
	if err := m.reload(true); err != nil {
		return nil, err
	}
	return m, nil
}

func (m *Manager) path(name string) string { return filepath.Join(m.Dir, name) }

// candidates returns the certificate/key pairs in order of preference.
func (m *Manager) candidates() [][3]string {
	return [][3]string{{"custom", m.path("custom.crt"), m.path("custom.key")}, {"installation", m.path("panel.crt"), m.path("panel.key")}, {"generated", m.path("generated.crt"), m.path("generated.key")}}
}

func modTime(path string) time.Time {
	if info, err := os.Stat(path); err == nil {
		return info.ModTime()
	}
	return time.Time{}
}

// reload loads the best available pair when files changed (or force).
func (m *Manager) reload(force bool) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if !force && m.cert != nil && time.Since(m.checkedAt) < 5*time.Second {
		return nil
	}
	m.checkedAt = time.Now()
	stamps := map[string]time.Time{}
	for _, candidate := range m.candidates() {
		stamps[candidate[1]] = modTime(candidate[1])
		stamps[candidate[2]] = modTime(candidate[2])
	}
	if !force && m.cert != nil && sameStamps(stamps, m.loadedAt) {
		return nil
	}
	var primary *tls.Certificate
	var primaryInfo Info
	for _, candidate := range m.candidates() {
		pair, err := tls.LoadX509KeyPair(candidate[1], candidate[2])
		if err != nil {
			continue
		}
		info, err := describe(pair, candidate[0])
		if err != nil {
			continue
		}
		if primary == nil {
			primary, primaryInfo = &pair, info
			m.fallback = nil
			if candidate[0] == "custom" {
				// Keep looking: the panel's own certificate stays the answer
				// for connections that do not name the custom one's host.
				continue
			}
			break
		}
		m.fallback = &pair
		break
	}
	if primary != nil {
		m.cert, m.info, m.loadedAt = primary, primaryInfo, stamps
		return nil
	}
	// Nothing usable: create a self-signed certificate for this host.
	if err := generate(m.path("generated.crt"), m.path("generated.key")); err != nil {
		return err
	}
	pair, err := tls.LoadX509KeyPair(m.path("generated.crt"), m.path("generated.key"))
	if err != nil {
		return err
	}
	info, err := describe(pair, "generated")
	if err != nil {
		return err
	}
	stamps[m.path("generated.crt")], stamps[m.path("generated.key")] = modTime(m.path("generated.crt")), modTime(m.path("generated.key"))
	m.cert, m.info, m.loadedAt, m.fallback = &pair, info, stamps, nil
	return nil
}

func sameStamps(a, b map[string]time.Time) bool {
	if len(a) != len(b) {
		return false
	}
	for key, value := range a {
		if !b[key].Equal(value) {
			return false
		}
	}
	return true
}

func describe(pair tls.Certificate, source string) (Info, error) {
	if len(pair.Certificate) == 0 {
		return Info{}, ErrInvalid
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return Info{}, err
	}
	names := append([]string{}, leaf.DNSNames...)
	for _, ip := range leaf.IPAddresses {
		names = append(names, ip.String())
	}
	sum := sha256.Sum256(leaf.Raw)
	hexed := strings.ToUpper(hex.EncodeToString(sum[:]))
	var parts []string
	for i := 0; i < len(hexed); i += 2 {
		parts = append(parts, hexed[i:i+2])
	}
	var chain strings.Builder
	for _, der := range pair.Certificate {
		_ = pem.Encode(&chain, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	// The panel's own certificates (the installation one, signed by the
	// installer's private CA, and the generated one) are never trusted by
	// browsers, whatever the shape of their chain: count them as self-signed
	// so they get no HSTS and the settings page explains the warning.
	selfSigned := source != "custom" || (leaf.Subject.String() == leaf.Issuer.String() && leaf.CheckSignatureFrom(leaf) == nil)
	return Info{Source: source, Subject: leaf.Subject.CommonName, Names: names, NotAfter: leaf.NotAfter, Fingerprint: strings.Join(parts, ":"), SelfSigned: selfSigned, PEM: chain.String()}, nil
}

// generate writes a 10-year self-signed ECDSA certificate for this host's
// name and addresses.
func generate(certPath, keyPath string) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	serial, _ := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 120))
	hostname, _ := os.Hostname()
	template := &x509.Certificate{
		SerialNumber:          serial,
		Subject:               pkix.Name{CommonName: firstNonEmpty(hostname, "server-panel"), Organization: []string{"Server Panel"}},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().AddDate(10, 0, 0),
		KeyUsage:              x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		BasicConstraintsValid: true,
		IsCA:                  true,
	}
	if hostname != "" {
		template.DNSNames = append(template.DNSNames, hostname)
	}
	template.DNSNames = append(template.DNSNames, "localhost")
	for _, extra := range strings.FieldsFunc(os.Getenv("PANEL_PUBLIC_HOSTS"), func(r rune) bool { return r == ',' || r == ' ' }) {
		if ip := net.ParseIP(extra); ip != nil {
			template.IPAddresses = append(template.IPAddresses, ip)
		} else {
			template.DNSNames = append(template.DNSNames, extra)
		}
	}
	if addresses, err := net.InterfaceAddrs(); err == nil {
		for _, address := range addresses {
			if network, ok := address.(*net.IPNet); ok && !network.IP.IsLinkLocalUnicast() {
				template.IPAddresses = append(template.IPAddresses, network.IP)
			}
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		return err
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return err
	}
	if err := writeFile(keyPath, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0o600); err != nil {
		return err
	}
	return writeFile(certPath, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), 0o644)
}

func writeFile(path string, data []byte, mode os.FileMode) error {
	temp := path + ".tmp"
	if err := os.WriteFile(temp, data, mode); err != nil {
		return err
	}
	return os.Rename(temp, path)
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

// GetCertificate serves the current certificate, picking up file changes.
func (m *Manager) GetCertificate(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
	_ = m.reload(false)
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.fallback != nil && m.cert != nil && m.cert.Leaf != nil {
		if hello == nil || hello.ServerName == "" || m.cert.Leaf.VerifyHostname(hello.ServerName) != nil {
			return m.fallback, nil
		}
	}
	return m.cert, nil
}

// TLSConfig is the listener configuration.
func (m *Manager) TLSConfig() *tls.Config {
	return &tls.Config{MinVersion: tls.VersionTLS12, GetCertificate: m.GetCertificate, NextProtos: []string{"h2", "http/1.1"}}
}

func (m *Manager) Info() Info {
	_ = m.reload(false)
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.info
}

func (m *Manager) Settings() Settings {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.settings
}

func (m *Manager) SaveSettings(settings Settings) error {
	encoded, _ := json.MarshalIndent(settings, "", "  ")
	if err := writeFile(m.path("settings.json"), encoded, 0o600); err != nil {
		return err
	}
	m.mu.Lock()
	m.settings = settings
	m.mu.Unlock()
	return nil
}

// SetCustom installs an administrator's certificate chain and key after
// checking that they match and are currently valid.
func (m *Manager) SetCustom(certPEM, keyPEM string) (Info, error) {
	pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return Info{}, fmt.Errorf("%w: the certificate and private key do not form a valid pair (%v)", ErrInvalid, err)
	}
	info, err := describe(pair, "custom")
	if err != nil {
		return Info{}, fmt.Errorf("%w: %v", ErrInvalid, err)
	}
	if time.Now().After(info.NotAfter) {
		return Info{}, fmt.Errorf("%w: the certificate expired on %s", ErrInvalid, info.NotAfter.Format("2006-01-02"))
	}
	if err := writeFile(m.path("custom.key"), []byte(strings.TrimSpace(keyPEM)+"\n"), 0o600); err != nil {
		return Info{}, err
	}
	if err := writeFile(m.path("custom.crt"), []byte(strings.TrimSpace(certPEM)+"\n"), 0o644); err != nil {
		return Info{}, err
	}
	if err := m.reload(true); err != nil {
		return Info{}, err
	}
	return m.Info(), nil
}

// ClearCustom returns to the installation or generated certificate.
func (m *Manager) ClearCustom() (Info, error) {
	_ = os.Remove(m.path("custom.crt"))
	_ = os.Remove(m.path("custom.key"))
	if err := m.reload(true); err != nil {
		return Info{}, err
	}
	return m.Info(), nil
}

// NeedsPinning reports whether clients reaching panelURL cannot verify the
// certificate with the system trust store (self-signed or wrong name), so
// install commands must carry it.
func (m *Manager) NeedsPinning(panelURL string) bool {
	_, needed := m.PinFor(panelURL)
	return needed
}

// PinFor returns the certificate chain (PEM) a client reaching panelURL is
// served — the custom certificate only for one of its names, the panel's own
// otherwise — and whether that client must pin it because it does not
// verify against the system roots.
func (m *Manager) PinFor(panelURL string) (string, bool) {
	host := panelURL
	if parsed, err := url.Parse(panelURL); err == nil && parsed.Hostname() != "" {
		host = parsed.Hostname()
	}
	_ = m.reload(false)
	m.mu.Lock()
	cert := m.cert
	if m.fallback != nil && cert != nil && cert.Leaf != nil && (net.ParseIP(host) != nil || cert.Leaf.VerifyHostname(host) != nil) {
		cert = m.fallback
	}
	m.mu.Unlock()
	if cert == nil || len(cert.Certificate) == 0 {
		return "", true
	}
	var chain strings.Builder
	for _, der := range cert.Certificate {
		_ = pem.Encode(&chain, &pem.Block{Type: "CERTIFICATE", Bytes: der})
	}
	return chain.String(), verifiesFor(cert, host) != nil
}

func verifiesFor(cert *tls.Certificate, host string) error {
	leaf, err := x509.ParseCertificate(cert.Certificate[0])
	if err != nil {
		return err
	}
	intermediates := x509.NewCertPool()
	for _, der := range cert.Certificate[1:] {
		if parsed, err := x509.ParseCertificate(der); err == nil {
			intermediates.AddCert(parsed)
		}
	}
	_, err = leaf.Verify(x509.VerifyOptions{DNSName: host, Intermediates: intermediates})
	return err
}
