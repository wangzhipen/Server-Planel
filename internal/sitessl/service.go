// Package sitessl gives panel-managed nginx sites HTTPS: certificates from
// Let's Encrypt (ACME HTTP-01, renewed automatically) or uploaded by the
// user. The panel speaks ACME itself; the private key is generated on the
// host and never leaves it (uploads excepted, which the user provides).
package sitessl

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/dnsprovider"
	"github.com/dapenginfo/server-panel-v4/internal/netguard"
	"golang.org/x/crypto/acme"
)

var (
	ErrInvalid     = errors.New("invalid certificate request")
	ErrNotFound    = errors.New("certificate not found")
	ErrBusy        = errors.New("a certificate operation is already running for this site")
	ErrUnavailable = errors.New("site certificates are unavailable")
)

// reqError carries a message meant for the user and still matches ErrInvalid.
type reqError struct{ msg string }

func (e *reqError) Error() string        { return e.msg }
func (e *reqError) Is(target error) bool { return target == ErrInvalid }

func invalid(format string, args ...any) error { return &reqError{fmt.Sprintf(format, args...)} }

const (
	renewBefore  = 30 * 24 * time.Hour
	retryAfter   = 12 * time.Hour
	warnBefore   = 14 * 24 * time.Hour
	issueTimeout = 6 * time.Minute
	chunkSize    = 4000
)

// Options are the HTTPS behaviours of one site.
type Options struct {
	ForceHTTPS bool `json:"forceHttps"`
	HSTS       bool `json:"hsts"`
	AutoRenew  bool `json:"autoRenew"`
	// DNSAccount validates through that DNS account (DNS-01) instead of
	// HTTP on port 80; Wildcard adds *.<domain>, which needs DNS-01.
	DNSAccount string `json:"dnsAccount,omitempty"`
	Wildcard   bool   `json:"wildcard,omitempty"`
}

// Cert is the panel's record of one site's certificate.
type Cert struct {
	ID         string   `json:"id"`
	HostID     string   `json:"hostId"`
	Domain     string   `json:"domain"`
	Names      []string `json:"names"`
	Source     string   `json:"source"` // letsencrypt | upload | copy
	State      string   `json:"state"`  // issuing | active | failed
	Step       string   `json:"step,omitempty"`
	Issuer     string   `json:"issuer,omitempty"`
	NotBefore  string   `json:"notBefore,omitempty"`
	NotAfter   string   `json:"notAfter,omitempty"`
	ForceHTTPS bool     `json:"forceHttps"`
	HSTS       bool     `json:"hsts"`
	AutoRenew  bool     `json:"autoRenew"`
	DNSAccount string   `json:"dnsAccount,omitempty"`
	Wildcard   bool     `json:"wildcard,omitempty"`
	// CopyOf is the certificate this one was copied from; CopiedTo lists
	// the copies to refresh after a renewal.
	CopyOf      string   `json:"copyOf,omitempty"`
	CopiedTo    []string `json:"copiedTo,omitempty"`
	LastError   string   `json:"lastError,omitempty"`
	LastAttempt string   `json:"lastAttempt,omitempty"`
	RenewedAt   string   `json:"renewedAt,omitempty"`
	WarnedAt    string   `json:"warnedAt,omitempty"`
	Warnings    []string `json:"warnings,omitempty"`
	UpdatedAt   string   `json:"updatedAt,omitempty"`
}

func (c Cert) options() Options {
	return Options{ForceHTTPS: c.ForceHTTPS, HSTS: c.HSTS, AutoRenew: c.AutoRenew, DNSAccount: c.DNSAccount, Wildcard: c.Wildcard}
}

// Site is what the host reports about a panel-managed site.
type Site struct {
	State        string `json:"state"` // enabled | disabled | missing
	NginxVersion string `json:"nginxVersion,omitempty"`
	NginxMissing bool   `json:"nginxMissing,omitempty"`
	// Apache is the running Apache unit on a host without nginx.
	Apache        string   `json:"apache,omitempty"`
	Names         []string `json:"names"`
	Port          int      `json:"port"`
	HTTPS         bool     `json:"https"`
	CertNotBefore string   `json:"certNotBefore,omitempty"`
	CertNotAfter  string   `json:"certNotAfter,omitempty"`
	CertIssuer    string   `json:"certIssuer,omitempty"`
}

// Runner runs a shell script on a managed host (Agent or SSH).
type Runner func(ctx context.Context, hostID, script string, timeout time.Duration) (string, int, error)

// Answer is one challenge response: for HTTP-01 the token and its key
// authorization, for DNS-01 the name and its TXT value.
type Answer struct {
	Name  string
	Token string
	Value string
}

// Issuer obtains a certificate chain (DER, leaf first) for a CSR, with the
// "http-01" or "dns-01" method. publish must make the answers reachable
// before validation starts.
type Issuer func(ctx context.Context, names []string, csr []byte, method string, publish func(context.Context, []Answer) error) ([][]byte, error)

type Service struct {
	Store  *Store
	Runner Runner
	// Seal and Open protect the ACME account key at rest.
	Seal func(string) (string, error)
	Open func(string) (string, error)
	// Notify sends a renewal failure or expiry warning.
	Notify   func(level, title, text string)
	HostName func(hostID string) string
	// DirectoryURL overrides the Let's Encrypt production directory.
	DirectoryURL string
	// ACME, Reach and ReachTLS are replaceable for tests.
	ACME     Issuer
	Reach    func(ctx context.Context, url, want string) bool
	ReachTLS func(ctx context.Context, name string) bool
	// NewDNS and WaitDNS are replaceable for tests.
	NewDNS  func(dnsprovider.Credentials) DNSClient
	WaitDNS func(ctx context.Context, want map[string][]string) error
	now     func() time.Time

	mu      sync.Mutex
	running map[string]bool
	client  *acme.Client
}

func NewService(store *Store) *Service {
	s := &Service{Store: store, now: time.Now, running: map[string]bool{}}
	s.ACME = s.letsEncrypt
	s.Reach = reachHTTP
	s.ReachTLS = reachTLS
	return s
}

func certID(hostID, domain string) string { return hostID + "|" + domain }

func stamp(at time.Time) string { return at.UTC().Format(time.RFC3339) }

func parseStamp(value string) time.Time {
	at, _ := time.Parse(time.RFC3339, value)
	return at
}

func (s *Service) ready() error {
	if s == nil || s.Store == nil || s.Runner == nil {
		return ErrUnavailable
	}
	return nil
}

func normalizeDomain(domain string) (string, error) {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if !validName(domain) {
		return "", invalid("域名无效：%s", domain)
	}
	return domain, nil
}

// run executes a script as root and turns "__FAILED__ reason" into an error.
func (s *Service) run(ctx context.Context, hostID, script string, timeout time.Duration) (string, error) {
	output, _, err := s.Runner(ctx, hostID, asRoot(script), timeout)
	if err != nil {
		return output, fmt.Errorf("主机执行失败：%w", err)
	}
	if index := strings.Index(output, "__FAILED__"); index >= 0 {
		reason := strings.TrimSpace(strings.SplitN(output[index+len("__FAILED__"):], "\n", 2)[0])
		return output, errors.New(failureText(reason))
	}
	return output, nil
}

func failureText(reason string) string {
	switch {
	case strings.HasPrefix(reason, "site is not enabled"):
		return "网站未启用，或不是由面板创建的网站"
	case strings.HasPrefix(reason, "nginx not found"):
		return "这台主机没有安装 Nginx"
	case strings.HasPrefix(reason, "openssl not found"):
		return "这台主机缺少 openssl，请先在软件管理中安装"
	case strings.HasPrefix(reason, "certificate and key do not match"):
		return "证书与私钥不匹配，已恢复原配置"
	case strings.HasPrefix(reason, "nginx -t:"):
		return "Nginx 配置校验失败，已恢复原配置：" + strings.TrimSpace(strings.TrimPrefix(reason, "nginx -t:"))
	case strings.HasPrefix(reason, "nginx rejected"):
		return "Nginx 拒绝了这次修改，已恢复原配置"
	case strings.HasPrefix(reason, "no certificate on the host"):
		return "主机上找不到这个网站的证书文件，请重新申请或上传"
	}
	return "主机操作失败：" + reason
}

// Inspect reads the site and its live certificate from the host.
func (s *Service) Inspect(ctx context.Context, hostID, domain string) (Site, error) {
	if err := s.ready(); err != nil {
		return Site{}, err
	}
	domain, err := normalizeDomain(domain)
	if err != nil {
		return Site{}, err
	}
	output, err := s.run(ctx, hostID, inspectScript(slugOf(domain)), 30*time.Second)
	if err != nil {
		return Site{}, err
	}
	return parseInspect(output), nil
}

func parseInspect(output string) Site {
	site := Site{State: "missing", Names: []string{}}
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), " ")
		value = strings.TrimSpace(value)
		switch key {
		case "site":
			site.State = value
		case "nginx":
			if value == "missing" {
				site.NginxMissing = true
			} else {
				site.NginxVersion = value
			}
		case "apache":
			site.Apache = value
		case "names":
			for _, name := range strings.Fields(value) {
				name = strings.ToLower(name)
				if name != "_" {
					site.Names = append(site.Names, name)
				}
			}
		case "port":
			site.Port, _ = strconv.Atoi(value)
		case "ssl":
			site.HTTPS = value == "on"
		case "cert":
			field, data, _ := strings.Cut(value, "=")
			switch field {
			case "notAfter", "notBefore":
				if at, err := time.Parse("Jan _2 15:04:05 2006 MST", strings.Join(strings.Fields(data), " ")); err == nil {
					if field == "notAfter" {
						site.CertNotAfter = stamp(at)
					} else {
						site.CertNotBefore = stamp(at)
					}
				} else if at, err := time.Parse("Jan 2 15:04:05 2006 MST", strings.Join(strings.Fields(data), " ")); err == nil {
					if field == "notAfter" {
						site.CertNotAfter = stamp(at)
					} else {
						site.CertNotBefore = stamp(at)
					}
				}
			case "issuer":
				site.CertIssuer = issuerName(data)
			}
		}
	}
	return site
}

// issuerName keeps the readable part of an openssl issuer line.
func issuerName(value string) string {
	value = strings.TrimSpace(value)
	if strings.HasPrefix(value, "/") {
		// Older openssl prints "/C=US/O=Let's Encrypt/CN=R3".
		value = strings.Join(strings.Split(strings.TrimPrefix(value, "/"), "/"), ",")
	}
	for _, part := range strings.Split(value, ",") {
		key, data, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.TrimSpace(key) == "O" {
			return strings.TrimSpace(data)
		}
	}
	for _, part := range strings.Split(value, ",") {
		key, data, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok && strings.TrimSpace(key) == "CN" {
			return strings.TrimSpace(data)
		}
	}
	return strings.TrimSpace(value)
}

// List returns the certificates the panel manages on a host ("" = all).
func (s *Service) List(ctx context.Context, hostID string) ([]Cert, error) {
	if s == nil || s.Store == nil {
		return nil, ErrUnavailable
	}
	if hostID == "" {
		return s.Store.All(ctx)
	}
	return s.Store.ForHost(ctx, hostID)
}

func (s *Service) claim(id string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running[id] {
		return false
	}
	s.running[id] = true
	return true
}

func (s *Service) release(id string) {
	s.mu.Lock()
	delete(s.running, id)
	s.mu.Unlock()
}

// checkSite validates that the site can carry HTTPS and returns its names.
// certNames checks the site for the chosen validation and returns the names
// to request: the site's names, plus *.<domain> for a wildcard (without a
// leading www.).
func (s *Service) certNames(ctx context.Context, site Site, domain string, options Options) ([]string, error) {
	if options.Wildcard && options.DNSAccount == "" {
		return nil, invalid("通配符证书需要通过 DNS 验证，请选择 DNS 账号")
	}
	if options.DNSAccount != "" {
		if _, err := s.accountClient(ctx, options.DNSAccount); err != nil {
			return nil, err
		}
	}
	names, err := checkSite(site, domain, options.DNSAccount == "")
	if err != nil || !options.Wildcard {
		return names, err
	}
	wildcard := "*." + strings.TrimPrefix(domain, "www.")
	for _, name := range names {
		if name == wildcard {
			return names, nil
		}
	}
	return append(names, wildcard), nil
}

func checkSite(site Site, domain string, needHTTP bool) ([]string, error) {
	if site.NginxMissing && site.Apache != "" {
		return nil, invalid("这台主机的网站由 Apache（%s）提供，占用 80/443 端口；面板的网站与证书功能基于 Nginx，不会在 Apache 旁边再装一套。请在 Apache 里配置证书，或先把网站迁到 Nginx", site.Apache)
	}
	if site.NginxMissing {
		return nil, invalid("这台主机没有安装 Nginx")
	}
	if site.State != "enabled" {
		return nil, invalid("网站 %s 未启用或不是面板创建的网站，请先在网站列表中启用", domain)
	}
	if site.Port == 443 {
		return nil, invalid("网站当前直接监听 443 端口，请先把监听端口改回 80 再开启 HTTPS")
	}
	if needHTTP && site.Port != 80 {
		return nil, invalid("Let's Encrypt 需要通过 80 端口验证域名，网站当前监听 %d；请把端口改为 80，或上传已有证书", site.Port)
	}
	names := []string{}
	for _, name := range site.Names {
		if !validName(name) {
			return nil, invalid("server_name 里的 %s 不是可申请证书的公网域名", name)
		}
		names = append(names, name)
	}
	if len(names) == 0 {
		names = []string{domain}
	}
	if names[0] != domain {
		for i, name := range names {
			if name == domain {
				names[0], names[i] = names[i], names[0]
			}
		}
	}
	return names, nil
}

// Request starts a Let's Encrypt issuance in the background.
func (s *Service) Request(ctx context.Context, hostID, domain string, options Options) (Cert, error) {
	if err := s.ready(); err != nil {
		return Cert{}, err
	}
	domain, err := normalizeDomain(domain)
	if err != nil {
		return Cert{}, err
	}
	id := certID(hostID, domain)
	if !s.claim(id) {
		return Cert{}, ErrBusy
	}
	site, err := s.Inspect(ctx, hostID, domain)
	if err != nil {
		s.release(id)
		return Cert{}, err
	}
	names, err := s.certNames(ctx, site, domain, options)
	if err != nil {
		s.release(id)
		return Cert{}, err
	}
	cert, err := s.Store.Get(ctx, id)
	if err != nil {
		cert = Cert{ID: id, HostID: hostID, Domain: domain}
	}
	cert.Names, cert.State, cert.Step, cert.LastError, cert.Warnings = names, "issuing", "准备", "", nil
	cert.ForceHTTPS, cert.HSTS, cert.AutoRenew = options.ForceHTTPS, options.HSTS, options.AutoRenew
	cert.DNSAccount, cert.Wildcard = options.DNSAccount, options.Wildcard
	cert.LastAttempt, cert.UpdatedAt = stamp(s.now()), stamp(s.now())
	if err := s.Store.Save(ctx, cert); err != nil {
		s.release(id)
		return Cert{}, err
	}
	go func() {
		defer s.release(id)
		background, cancel := context.WithTimeout(context.Background(), issueTimeout)
		defer cancel()
		s.issue(background, cert, site.NginxVersion, false)
	}()
	return cert, nil
}

func (s *Service) step(ctx context.Context, cert *Cert, step string) {
	cert.Step, cert.UpdatedAt = step, stamp(s.now())
	_ = s.Store.Save(ctx, *cert)
}

// issue runs one ACME order end to end and records the outcome.
func (s *Service) issue(ctx context.Context, cert Cert, nginxVersion string, renewal bool) {
	slug := slugOf(cert.Domain)
	tokens := []string{}
	removeDNS := func() {}
	err := func() error {
		s.step(ctx, &cert, "生成密钥")
		script, err := csrScript(slug, cert.Names)
		if err != nil {
			return err
		}
		output, err := s.run(ctx, cert.HostID, script, 60*time.Second)
		if err != nil {
			return err
		}
		start := strings.Index(output, "-----BEGIN CERTIFICATE REQUEST-----")
		if start < 0 {
			return errors.New("主机没有生成证书请求（CSR）")
		}
		block, _ := pem.Decode([]byte(output[start:]))
		if block == nil {
			return errors.New("主机没有生成证书请求（CSR）")
		}
		csr, err := x509.ParseCertificateRequest(block.Bytes)
		if err != nil || csr.CheckSignature() != nil {
			return errors.New("主机生成的证书请求无效")
		}
		s.step(ctx, &cert, "验证域名")
		method := "http-01"
		if cert.DNSAccount != "" {
			method = "dns-01"
		}
		publish := func(ctx context.Context, answers []Answer) error {
			if method == "dns-01" {
				s.step(ctx, &cert, "等待 DNS 记录生效")
				cleanup, err := s.publishDNS(ctx, cert.DNSAccount, answers)
				removeDNS = cleanup
				return err
			}
			byToken := map[string]string{}
			for _, answer := range answers {
				tokens = append(tokens, answer.Token)
				byToken[answer.Token] = answer.Value
			}
			return s.publish(ctx, cert, byToken)
		}
		chain, err := s.ACME(ctx, cert.Names, block.Bytes, method, publish)
		if err != nil {
			return err
		}
		s.step(ctx, &cert, "安装证书")
		var pemChain strings.Builder
		for _, der := range chain {
			_ = pem.Encode(&pemChain, &pem.Block{Type: "CERTIFICATE", Bytes: der})
		}
		leaf, err := x509.ParseCertificate(chain[0])
		if err != nil {
			return errors.New("签发的证书无法解析")
		}
		if err := s.install(ctx, cert, nginxVersion, []byte(pemChain.String()), nil); err != nil {
			return err
		}
		cert.Source, cert.Issuer = "letsencrypt", leafIssuer(leaf)
		cert.NotBefore, cert.NotAfter = stamp(leaf.NotBefore), stamp(leaf.NotAfter)
		cert.RenewedAt, cert.WarnedAt = stamp(s.now()), ""
		return nil
	}()
	removeDNS()
	if len(tokens) > 0 {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		_, _ = s.run(cleanup, cert.HostID, cleanupChallengeScript(tokens), 30*time.Second)
		cancel()
	}
	cert.Step, cert.UpdatedAt, cert.LastAttempt = "", stamp(s.now()), stamp(s.now())
	if err != nil {
		cert.LastError = acmeText(err)
		if cert.NotAfter != "" {
			cert.State = "active"
		} else {
			cert.State = "failed"
		}
		if renewal && s.Notify != nil {
			s.Notify("warning", "证书续期失败："+cert.Domain, fmt.Sprintf("主机：%s\n域名：%s\n原因：%s\n当前证书到期：%s", s.hostName(cert.HostID), strings.Join(cert.Names, ", "), cert.LastError, displayTime(cert.NotAfter)))
		}
	} else {
		cert.State, cert.LastError = "active", ""
		cert.Warnings = s.reachWarnings(ctx, cert.Names)
		if renewal && s.Notify != nil {
			s.Notify("info", "证书已自动续期："+cert.Domain, fmt.Sprintf("主机：%s\n新证书到期：%s", s.hostName(cert.HostID), displayTime(cert.NotAfter)))
		}
	}
	saveCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if saveErr := s.Store.Save(saveCtx, cert); saveErr != nil {
		log.Printf("site ssl: save %s: %v", cert.ID, saveErr)
	}
	if err == nil {
		if latest, getErr := s.Store.Get(saveCtx, cert.ID); getErr == nil && len(latest.CopiedTo) > 0 {
			syncCtx, cancelSync := context.WithTimeout(context.Background(), 5*time.Minute)
			defer cancelSync()
			s.syncCopies(syncCtx, latest)
		}
	}
}

func displayTime(value string) string {
	at := parseStamp(value)
	if at.IsZero() {
		return "—"
	}
	return at.Local().Format("2006-01-02 15:04")
}

func (s *Service) hostName(hostID string) string {
	if s.HostName != nil {
		if name := s.HostName(hostID); name != "" {
			return name
		}
	}
	return hostID
}

func leafIssuer(leaf *x509.Certificate) string {
	if len(leaf.Issuer.Organization) > 0 {
		return leaf.Issuer.Organization[0]
	}
	return leaf.Issuer.CommonName
}

// publish writes the answers and confirms each name reaches this host, from
// the host itself and, failing that, from the panel. Failing both stops the
// order before Let's Encrypt counts a failed validation.
func (s *Service) publish(ctx context.Context, cert Cert, answers map[string]string) error {
	probeToken, probeValue := randomToken(), randomToken()
	script, err := challengeScript(slugOf(cert.Domain), cert.Names, answers, probeToken, probeValue)
	if err != nil {
		return err
	}
	output, err := s.run(ctx, cert.HostID, script, 90*time.Second)
	if err != nil {
		return err
	}
	defer func() {
		_, _ = s.run(context.Background(), cert.HostID, cleanupChallengeScript([]string{probeToken}), 20*time.Second)
	}()
	failed := []string{}
	for _, name := range cert.Names {
		if strings.Contains(output, "reach "+name+" ok") {
			continue
		}
		if s.Reach != nil && s.Reach(ctx, "http://"+name+challengePath+probeToken, probeValue) {
			continue
		}
		failed = append(failed, name)
	}
	if len(failed) > 0 {
		return invalid("无法通过 http://%s 访问到这台服务器。请确认域名已解析到这台主机的公网 IP，且云服务器安全组和防火墙放行了 80 端口；修正后再申请", strings.Join(failed, "、http://"))
	}
	return nil
}

func randomToken() string {
	buf := make([]byte, 16)
	_, _ = rand.Read(buf)
	return hex.EncodeToString(buf)
}

func reachHTTP(ctx context.Context, url, want string) bool {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return false
	}
	transport := &http.Transport{DialContext: netguard.Dialer(6*time.Second, true).DialContext, DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := client.Do(request)
	if err != nil {
		return false
	}
	defer response.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(response.Body, 256))
	return response.StatusCode == http.StatusOK && strings.TrimSpace(string(body)) == want
}

func reachTLS(ctx context.Context, name string) bool {
	dialer := &tls.Dialer{NetDialer: netguard.Dialer(6*time.Second, true), Config: &tls.Config{ServerName: name}}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(name, "443"))
	if err != nil {
		return false
	}
	_ = conn.Close()
	return true
}

func (s *Service) reachWarnings(ctx context.Context, names []string) []string {
	if s.ReachTLS == nil {
		return nil
	}
	warnings := []string{}
	for _, name := range names {
		if !s.ReachTLS(ctx, name) {
			warnings = append(warnings, fmt.Sprintf("证书已安装，但面板暂时无法访问 https://%s。请确认云服务器安全组和防火墙放行了 443 端口", name))
		}
	}
	return warnings
}

// install stages the chain (and an uploaded key) on the host and switches
// the site to HTTPS. key == nil uses the key csrScript generated.
func (s *Service) install(ctx context.Context, cert Cert, nginxVersion string, chain, key []byte) error {
	output, err := s.run(ctx, cert.HostID, `umask 077; mktemp -d /tmp/sp-ssl.XXXXXXXX`, 20*time.Second)
	if err != nil {
		return err
	}
	stage := strings.TrimSpace(output)
	if !stagePattern.MatchString(stage) {
		return errors.New("主机无法创建临时目录")
	}
	files := []struct {
		name string
		data []byte
	}{{"chain", chain}}
	if key != nil {
		files = append(files, struct {
			name string
			data []byte
		}{"key", key})
	}
	for _, file := range files {
		encoded := base64.StdEncoding.EncodeToString(file.data)
		for start := 0; start < len(encoded); start += chunkSize {
			script, err := stageScript(stage, file.name, encoded[start:min(start+chunkSize, len(encoded))], start == 0)
			if err != nil {
				return err
			}
			if output, err := s.run(ctx, cert.HostID, script, 30*time.Second); err != nil || !strings.Contains(output, "__OK__") {
				_, _ = s.run(ctx, cert.HostID, "rm -rf "+stage, 20*time.Second)
				return errors.New("证书上传到主机失败")
			}
		}
	}
	keyFrom := "new"
	if key != nil {
		keyFrom = "stage"
	}
	script, err := installScript(slugOf(cert.Domain), stage, keyFrom, sslConf(slugOf(cert.Domain), nginxVersion, cert.options()))
	if err != nil {
		return err
	}
	output, err = s.run(ctx, cert.HostID, script, 90*time.Second)
	if err != nil {
		return err
	}
	if !strings.Contains(output, "__INSTALLED__") {
		return errors.New("证书安装没有完成")
	}
	return nil
}

// Upload installs a certificate the user already has.
func (s *Service) Upload(ctx context.Context, hostID, domain, certPEM, keyPEM string, options Options) (Cert, error) {
	if err := s.ready(); err != nil {
		return Cert{}, err
	}
	domain, err := normalizeDomain(domain)
	if err != nil {
		return Cert{}, err
	}
	certPEM, keyPEM = strings.TrimSpace(certPEM)+"\n", strings.TrimSpace(keyPEM)+"\n"
	if len(certPEM) > 64<<10 || len(keyPEM) > 16<<10 {
		return Cert{}, invalid("证书或私钥内容过大")
	}
	pair, err := tls.X509KeyPair([]byte(certPEM), []byte(keyPEM))
	if err != nil {
		return Cert{}, invalid("证书和私钥无法配对使用，请确认是 PEM 格式（-----BEGIN CERTIFICATE----- / -----BEGIN … PRIVATE KEY-----）且相互匹配")
	}
	leaf, err := x509.ParseCertificate(pair.Certificate[0])
	if err != nil {
		return Cert{}, invalid("证书无法解析")
	}
	if leaf.VerifyHostname(domain) != nil {
		if len(leaf.DNSNames) == 0 {
			return Cert{}, invalid("这张证书没有写入备用域名（SAN），浏览器不会信任它。请重新签发，把 %s 写入 SAN", domain)
		}
		return Cert{}, invalid("证书不包含域名 %s（证书域名：%s）", domain, strings.Join(leaf.DNSNames, ", "))
	}
	if s.now().After(leaf.NotAfter) {
		return Cert{}, invalid("证书已于 %s 过期", leaf.NotAfter.Local().Format("2006-01-02"))
	}
	id := certID(hostID, domain)
	if !s.claim(id) {
		return Cert{}, ErrBusy
	}
	defer s.release(id)
	site, err := s.Inspect(ctx, hostID, domain)
	if err != nil {
		return Cert{}, err
	}
	names, err := checkSite(site, domain, false)
	if err != nil {
		return Cert{}, err
	}
	cert, err := s.Store.Get(ctx, id)
	if err != nil {
		cert = Cert{ID: id, HostID: hostID, Domain: domain}
	}
	cert.Names = names
	cert.ForceHTTPS, cert.HSTS, cert.AutoRenew = options.ForceHTTPS, options.HSTS, false
	cert.DNSAccount, cert.Wildcard, cert.CopyOf = "", false, ""
	if err := s.install(ctx, cert, site.NginxVersion, []byte(certPEM), []byte(keyPEM)); err != nil {
		return Cert{}, err
	}
	now := s.now()
	cert.Source, cert.State, cert.Step, cert.LastError = "upload", "active", "", ""
	cert.Issuer, cert.NotBefore, cert.NotAfter = leafIssuer(leaf), stamp(leaf.NotBefore), stamp(leaf.NotAfter)
	cert.RenewedAt, cert.LastAttempt, cert.UpdatedAt, cert.WarnedAt = stamp(now), stamp(now), stamp(now), ""
	cert.Warnings = s.reachWarnings(ctx, names)
	return cert, s.Store.Save(ctx, cert)
}

// SetOptions changes force-HTTPS, HSTS and auto-renew of an installed cert.
func (s *Service) SetOptions(ctx context.Context, id string, options Options) (Cert, error) {
	if err := s.ready(); err != nil {
		return Cert{}, err
	}
	cert, err := s.Store.Get(ctx, id)
	if err != nil {
		return Cert{}, err
	}
	if cert.NotAfter == "" {
		return Cert{}, invalid("这个网站还没有可用的证书")
	}
	if !s.claim(id) {
		return Cert{}, ErrBusy
	}
	defer s.release(id)
	options.DNSAccount, options.Wildcard = cert.DNSAccount, cert.Wildcard
	if options.AutoRenew && cert.Source != "letsencrypt" {
		options.AutoRenew = false
	}
	if options.ForceHTTPS != cert.ForceHTTPS || options.HSTS != cert.HSTS {
		site, err := s.Inspect(ctx, cert.HostID, cert.Domain)
		if err != nil {
			return Cert{}, err
		}
		if _, err := checkSite(site, cert.Domain, false); err != nil {
			return Cert{}, err
		}
		next := cert
		next.ForceHTTPS, next.HSTS = options.ForceHTTPS, options.HSTS
		output, err := s.run(ctx, cert.HostID, confScript(slugOf(cert.Domain), sslConf(slugOf(cert.Domain), site.NginxVersion, next.options())), 60*time.Second)
		if err != nil {
			return Cert{}, err
		}
		if !strings.Contains(output, "__INSTALLED__") {
			return Cert{}, errors.New("配置没有生效")
		}
	}
	cert.ForceHTTPS, cert.HSTS, cert.AutoRenew, cert.UpdatedAt = options.ForceHTTPS, options.HSTS, options.AutoRenew, stamp(s.now())
	return cert, s.Store.Save(ctx, cert)
}

// Renew re-runs issuance now (Let's Encrypt certificates only).
func (s *Service) Renew(ctx context.Context, id string) (Cert, error) {
	if err := s.ready(); err != nil {
		return Cert{}, err
	}
	cert, err := s.Store.Get(ctx, id)
	if err != nil {
		return Cert{}, err
	}
	if cert.Source == "upload" {
		return Cert{}, invalid("上传的证书不能自动续期，请上传新证书")
	}
	if cert.Source == "copy" {
		return Cert{}, invalid("这张证书复制自 %s，会在源证书续期后自动更新", cert.CopyOf)
	}
	return s.Request(ctx, cert.HostID, cert.Domain, cert.options())
}

// Remove turns HTTPS off for the site and forgets the record. The files on
// the host stay, so nothing the user uploaded is destroyed.
func (s *Service) Remove(ctx context.Context, id string) error {
	if err := s.ready(); err != nil {
		return err
	}
	cert, err := s.Store.Get(ctx, id)
	if err != nil {
		return err
	}
	if !s.claim(id) {
		return ErrBusy
	}
	defer s.release(id)
	if _, err := s.run(ctx, cert.HostID, removeScript(slugOf(cert.Domain)), 60*time.Second); err != nil {
		return err
	}
	// Copies keep working; they just stop following this certificate.
	for _, copyID := range cert.CopiedTo {
		if copyCert, err := s.Store.Get(ctx, copyID); err == nil && copyCert.CopyOf == id {
			copyCert.CopyOf, copyCert.Source = "", "upload"
			_ = s.Store.Save(ctx, copyCert)
		}
	}
	return s.Store.Delete(ctx, id)
}

// Start runs the renewal and expiry-warning loop.
func (s *Service) Start(ctx context.Context) {
	if s == nil || s.Store == nil {
		return
	}
	go func() {
		s.recoverInterrupted(ctx)
		timer := time.NewTimer(3 * time.Minute)
		defer timer.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-timer.C:
			}
			s.sweep(ctx)
			timer.Reset(time.Hour)
		}
	}()
}

// recoverInterrupted settles orders a panel restart cut off.
func (s *Service) recoverInterrupted(ctx context.Context) {
	certs, err := s.Store.All(ctx)
	if err != nil {
		return
	}
	for _, cert := range certs {
		if cert.State != "issuing" {
			continue
		}
		cert.Step, cert.LastError = "", "面板重启中断了签发，请重新申请"
		cert.State = "failed"
		if cert.NotAfter != "" {
			cert.State = "active"
		}
		_ = s.Store.Save(ctx, cert)
	}
}

// sweep renews Let's Encrypt certificates 30 days before expiry (retrying at
// most every 12 hours) and warns about uploaded ones two weeks ahead.
func (s *Service) sweep(ctx context.Context) {
	if s.Runner == nil {
		return
	}
	certs, err := s.Store.All(ctx)
	if err != nil {
		return
	}
	now := s.now()
	for _, cert := range certs {
		notAfter := parseStamp(cert.NotAfter)
		if cert.State == "issuing" || notAfter.IsZero() {
			continue
		}
		left := notAfter.Sub(now)
		if cert.Source == "letsencrypt" && cert.AutoRenew && left < renewBefore {
			if now.Sub(parseStamp(cert.LastAttempt)) < retryAfter || !s.claim(cert.ID) {
				continue
			}
			func() {
				defer s.release(cert.ID)
				runCtx, cancel := context.WithTimeout(ctx, issueTimeout)
				defer cancel()
				site, err := s.Inspect(runCtx, cert.HostID, cert.Domain)
				switch {
				case err == nil && site.State == "missing":
					// The site was deleted: nothing left to renew.
					_ = s.Store.Delete(runCtx, cert.ID)
					return
				case err == nil && site.State == "disabled":
					cert.LastAttempt = stamp(now)
					_ = s.Store.Save(runCtx, cert)
					return
				}
				if err == nil {
					var names []string
					if names, err = s.certNames(runCtx, site, cert.Domain, cert.options()); err == nil {
						cert.Names, cert.State, cert.LastAttempt = names, "issuing", stamp(now)
						_ = s.Store.Save(runCtx, cert)
						s.issue(runCtx, cert, site.NginxVersion, true)
						return
					}
				}
				cert.LastAttempt, cert.LastError = stamp(now), acmeText(err)
				_ = s.Store.Save(runCtx, cert)
				if s.Notify != nil {
					s.Notify("warning", "证书续期失败："+cert.Domain, fmt.Sprintf("主机：%s\n原因：%s\n当前证书到期：%s", s.hostName(cert.HostID), cert.LastError, displayTime(cert.NotAfter)))
				}
			}()
			continue
		}
		if left < warnBefore && now.Sub(parseStamp(cert.WarnedAt)) > 72*time.Hour && s.Notify != nil {
			days := int(left.Hours() / 24)
			title := fmt.Sprintf("证书 %d 天后到期：%s", days, cert.Domain)
			if left <= 0 {
				title = "证书已过期：" + cert.Domain
			}
			s.Notify("warning", title, fmt.Sprintf("主机：%s\n到期时间：%s\n来源：%s", s.hostName(cert.HostID), displayTime(cert.NotAfter), map[string]string{"upload": "手动上传，请上传新证书", "letsencrypt": "Let's Encrypt（未开启自动续期）", "copy": "复制自 " + cert.CopyOf + "，请检查源证书的续期"}[cert.Source]))
			cert.WarnedAt = stamp(now)
			_ = s.Store.Save(ctx, cert)
		}
	}
}

// acmeText makes ACME failures readable.
func acmeText(err error) string {
	if err == nil {
		return ""
	}
	var reqErr *reqError
	if errors.As(err, &reqErr) {
		return reqErr.msg
	}
	var authz *acme.AuthorizationError
	if errors.As(err, &authz) && len(authz.Errors) > 0 {
		var detail strings.Builder
		for _, item := range authz.Errors {
			var problem *acme.Error
			if errors.As(item, &problem) {
				detail.WriteString(problem.Detail)
			} else {
				detail.WriteString(item.Error())
			}
			detail.WriteString("; ")
		}
		return "Let's Encrypt 验证域名失败：" + strings.TrimSuffix(detail.String(), "; ")
	}
	var problem *acme.Error
	if errors.As(err, &problem) {
		if strings.Contains(problem.ProblemType, "rateLimited") {
			return "Let's Encrypt 频率限制：" + problem.Detail + "（请稍后再试）"
		}
		return "Let's Encrypt：" + problem.Detail
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return "签发超时，请稍后重试"
	}
	return err.Error()
}

// acmeClient returns the panel's registered Let's Encrypt account.
func (s *Service) acmeClient(ctx context.Context) (*acme.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client != nil {
		return s.client, nil
	}
	directory := s.DirectoryURL
	if directory == "" {
		directory = acme.LetsEncryptURL
	}
	stored, err := s.Store.Setting(ctx, "acme_account_key")
	if err != nil {
		return nil, err
	}
	var key *ecdsa.PrivateKey
	if stored != "" {
		if s.Open != nil {
			if opened, err := s.Open(stored); err == nil {
				stored = opened
			}
		}
		if block, _ := pem.Decode([]byte(stored)); block != nil {
			key, _ = x509.ParseECPrivateKey(block.Bytes)
		}
	}
	fresh := key == nil
	if fresh {
		if key, err = ecdsa.GenerateKey(elliptic.P256(), rand.Reader); err != nil {
			return nil, err
		}
	}
	client := &acme.Client{Key: key, DirectoryURL: directory, UserAgent: "server-panel"}
	if _, err := client.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return nil, fmt.Errorf("Let's Encrypt 账户注册失败：%s", acmeText(err))
	}
	if fresh {
		der, err := x509.MarshalECPrivateKey(key)
		if err != nil {
			return nil, err
		}
		value := string(pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: der}))
		if s.Seal != nil {
			if sealed, err := s.Seal(value); err == nil {
				value = sealed
			}
		}
		if err := s.Store.SetSetting(ctx, "acme_account_key", value); err != nil {
			return nil, err
		}
	}
	s.client = client
	return client, nil
}

// letsEncrypt is the production Issuer.
func (s *Service) letsEncrypt(ctx context.Context, names []string, csr []byte, method string, publish func(context.Context, []Answer) error) ([][]byte, error) {
	client, err := s.acmeClient(ctx)
	if err != nil {
		return nil, err
	}
	order, err := client.AuthorizeOrder(ctx, acme.DomainIDs(names...))
	if err != nil {
		return nil, err
	}
	answers := []Answer{}
	type pending struct {
		url       string
		challenge *acme.Challenge
	}
	waiting := []pending{}
	for _, url := range order.AuthzURLs {
		authz, err := client.GetAuthorization(ctx, url)
		if err != nil {
			return nil, err
		}
		if authz.Status == acme.StatusValid {
			continue
		}
		var challenge *acme.Challenge
		for _, item := range authz.Challenges {
			if item.Type == method {
				challenge = item
			}
		}
		if challenge == nil {
			return nil, fmt.Errorf("Let's Encrypt 没有为 %s 提供 %s 验证方式", authz.Identifier.Value, method)
		}
		var answer string
		if method == "dns-01" {
			answer, err = client.DNS01ChallengeRecord(challenge.Token)
		} else {
			answer, err = client.HTTP01ChallengeResponse(challenge.Token)
		}
		if err != nil {
			return nil, err
		}
		answers = append(answers, Answer{Name: authz.Identifier.Value, Token: challenge.Token, Value: answer})
		waiting = append(waiting, pending{url, challenge})
	}
	if len(answers) > 0 {
		if err := publish(ctx, answers); err != nil {
			return nil, err
		}
	}
	for _, item := range waiting {
		if _, err := client.Accept(ctx, item.challenge); err != nil {
			return nil, err
		}
		if _, err := client.WaitAuthorization(ctx, item.url); err != nil {
			return nil, err
		}
	}
	if order, err = client.WaitOrder(ctx, order.URI); err != nil {
		return nil, err
	}
	chain, _, err := client.CreateOrderCert(ctx, order.FinalizeURL, csr, true)
	if err != nil {
		return nil, err
	}
	if len(chain) == 0 {
		return nil, errors.New("Let's Encrypt 没有返回证书")
	}
	return chain, nil
}
