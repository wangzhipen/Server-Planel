package security

import (
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/netguard"
)

// External Attack Surface Scan (design O5): inspects a host's public IP or
// domain from the outside perspective — open high-risk ports, TLS certificate
// health, and accidentally exposed sensitive web paths (/.git/HEAD, /.env,
// /actuator/env, /metrics, etc.) — returning a 0-100 posture score.

var surfaceTargetRe = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,253}$`)

type ExternalSurfaceInput struct {
	Target        string `json:"target"` // public IP or domain
	CheckWebPaths bool   `json:"checkWebPaths"`
	AllowLoopback bool   `json:"-"` // tests only
}

type SurfacePortFinding struct {
	Port     int    `json:"port"`
	Service  string `json:"service"`
	Open     bool   `json:"open"`
	Severity string `json:"severity"` // high | medium | low | info
	NoteZh   string `json:"noteZh"`
	NoteEn   string `json:"noteEn"`
}

type SurfacePathFinding struct {
	Path       string `json:"path"`
	StatusCode int    `json:"statusCode"`
	Exposed    bool   `json:"exposed"`
	Severity   string `json:"severity"`
	NoteZh     string `json:"noteZh"`
	NoteEn     string `json:"noteEn"`
}

type SurfaceTLSInfo struct {
	Checked  bool   `json:"checked"`
	Valid    bool   `json:"valid"`
	Subject  string `json:"subject,omitempty"`
	Issuer   string `json:"issuer,omitempty"`
	NotAfter string `json:"notAfter,omitempty"`
	DaysLeft int    `json:"daysLeft,omitempty"`
	Version  string `json:"version,omitempty"`
	Error    string `json:"error,omitempty"`
}

type ExternalSurfaceReport struct {
	Target         string               `json:"target"`
	Score          int                  `json:"score"` // 0..100
	HighRiskCount  int                  `json:"highRiskCount"`
	ScannedAt      time.Time            `json:"scannedAt"`
	Ports          []SurfacePortFinding `json:"ports"`
	TLS            SurfaceTLSInfo       `json:"tls"`
	SensitivePaths []SurfacePathFinding `json:"sensitivePaths"`
}

type surfacePortSpec struct {
	port     int
	service  string
	severity string
	zh       string
	en       string
}

var defaultSurfacePorts = []surfacePortSpec{
	{22, "SSH", "low", "SSH 端口公网开放，建议启用密钥登录并配合 Fail2ban。", "SSH exposed publicly; use key auth and Fail2ban."},
	{80, "HTTP", "info", "HTTP 端口开放，建议强制跳转 HTTPS。", "HTTP open; redirect to HTTPS."},
	{443, "HTTPS", "info", "HTTPS 端口开放。", "HTTPS open."},
	{2375, "Docker API (Unauth)", "high", "高危：Docker 非加密 API (2375) 暴露公网，可直接接管宿主机！", "CRITICAL: Unauthenticated Docker daemon API (2375) exposed!"},
	{3306, "MySQL", "high", "高危：MySQL 3306 端口暴露公网，建议仅绑定内网或通过端口转发访问。", "HIGH: MySQL 3306 exposed publicly; restrict to private network."},
	{5432, "PostgreSQL", "high", "高危：PostgreSQL 5432 端口暴露公网，建议防火墙封禁公网访问。", "HIGH: PostgreSQL 5432 exposed publicly; block public ingress."},
	{6379, "Redis", "high", "高危：Redis 6379 端口暴露公网，极易被未授权写入或挖矿！", "CRITICAL: Redis 6379 exposed publicly; high risk of takeover."},
	{6443, "Kubernetes API", "medium", "K8s API Server 6443 公网可达，建议限制源 IP 白名单。", "Kubernetes API 6443 publicly reachable; restrict source CIDRs."},
	{9200, "Elasticsearch", "high", "高危：Elasticsearch 9200 暴露公网，存在数据泄露风险。", "HIGH: Elasticsearch 9200 exposed publicly."},
	{27017, "MongoDB", "high", "高危：MongoDB 27017 暴露公网，存在勒索与拖库风险。", "HIGH: MongoDB 27017 exposed publicly."},
}

var sensitiveProbePaths = []struct {
	path      string
	signature string
	zh        string
	en        string
}{
	{"/.git/HEAD", "ref:", "公网可访问 /.git/HEAD，存在源码泄露风险！", "Public /.git/HEAD exposes Git repository metadata!"},
	{"/.env", "=", "公网可访问 /.env，可能泄露数据库密码与密钥！", "Public /.env may leak secrets and credentials!"},
	{"/phpinfo.php", "php version", "公网可访问 /phpinfo.php，泄露服务器环境信息。", "Public /phpinfo.php leaks server environment details."},
	{"/actuator/env", "propertySources", "公网可访问 Spring Actuator /actuator/env，存在配置泄露风险！", "Public Spring /actuator/env leaks runtime configuration!"},
	{"/metrics", "# HELP", "公网可访问 Prometheus /metrics，泄露内部监控指标。", "Public /metrics exposes internal Prometheus telemetry."},
}

// ScanExternalSurface performs a bounded external-perspective security audit.
func ScanExternalSurface(ctx context.Context, in ExternalSurfaceInput) (ExternalSurfaceReport, error) {
	target := strings.TrimSpace(in.Target)
	target = strings.TrimPrefix(strings.TrimPrefix(target, "https://"), "http://")
	if idx := strings.Index(target, "/"); idx > 0 {
		target = target[:idx]
	}
	if !surfaceTargetRe.MatchString(target) {
		return ExternalSurfaceReport{}, errors.New("invalid target host or domain")
	}
	if !in.AllowLoopback {
		if ip := net.ParseIP(target); ip != nil && (ip.IsLoopback() || ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
			return ExternalSurfaceReport{}, errors.New("loopback and link-local targets are not allowed for external surface scans")
		}
	}

	report := ExternalSurfaceReport{
		Target:         target,
		Score:          100,
		ScannedAt:      time.Now().UTC(),
		Ports:          []SurfacePortFinding{},
		SensitivePaths: []SurfacePathFinding{},
	}

	// 1. Concurrent bounded TCP port scan
	var mu sync.Mutex
	var wg sync.WaitGroup
	open443 := false
	open80 := false
	for _, spec := range defaultSurfacePorts {
		sp := spec
		wg.Add(1)
		go func() {
			defer wg.Done()
			d := netguard.Dialer(2200*time.Millisecond, in.AllowLoopback)
			conn, err := d.DialContext(ctx, "tcp", net.JoinHostPort(target, strconv.Itoa(sp.port)))
			if err != nil {
				return
			}
			_ = conn.Close()
			mu.Lock()
			defer mu.Unlock()
			if sp.port == 443 {
				open443 = true
			}
			if sp.port == 80 {
				open80 = true
			}
			report.Ports = append(report.Ports, SurfacePortFinding{
				Port: sp.port, Service: sp.service, Open: true, Severity: sp.severity, NoteZh: sp.zh, NoteEn: sp.en,
			})
		}()
	}
	wg.Wait()
	sort.Slice(report.Ports, func(i, j int) bool { return report.Ports[i].Port < report.Ports[j].Port })

	// 2. TLS inspection if 443 is open
	if open443 {
		report.TLS = probeExternalTLS(ctx, target, 443, in.AllowLoopback)
		if !report.TLS.Valid {
			report.Score -= 15
		} else if report.TLS.DaysLeft < 14 {
			report.Score -= 10
		}
	}

	// 3. Sensitive web path probe (optional, enabled when 80 or 443 open)
	if in.CheckWebPaths && (open443 || open80) {
		scheme := "http"
		if open443 {
			scheme = "https"
		}
		report.SensitivePaths = probeSensitivePaths(ctx, scheme+"://"+target, in.AllowLoopback)
	}

	// 4. Compute score & high-risk count
	for _, p := range report.Ports {
		switch p.Severity {
		case "high":
			report.HighRiskCount++
			report.Score -= 25
		case "medium":
			report.Score -= 10
		case "low":
			report.Score -= 3
		}
	}
	for _, sp := range report.SensitivePaths {
		if sp.Exposed {
			report.HighRiskCount++
			report.Score -= 20
		}
	}
	if report.Score < 0 {
		report.Score = 0
	}
	return report, nil
}

func probeExternalTLS(ctx context.Context, target string, port int, allowPrivate bool) SurfaceTLSInfo {
	info := SurfaceTLSInfo{Checked: true}
	dialer := &tls.Dialer{
		NetDialer: netguard.Dialer(4*time.Second, allowPrivate),
		Config: &tls.Config{
			ServerName: target,
			MinVersion: tls.VersionTLS10,
		},
	}
	rawConn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(target, strconv.Itoa(port)))
	if err != nil {
		info.Error = err.Error()
		return info
	}
	conn := rawConn.(*tls.Conn)
	defer conn.Close()
	state := conn.ConnectionState()
	info.Valid = true
	switch state.Version {
	case tls.VersionTLS13:
		info.Version = "TLS 1.3"
	case tls.VersionTLS12:
		info.Version = "TLS 1.2"
	default:
		info.Version = "TLS <1.2 (weak)"
		info.Valid = false
	}
	if len(state.PeerCertificates) > 0 {
		cert := state.PeerCertificates[0]
		info.Subject = cert.Subject.CommonName
		info.Issuer = cert.Issuer.CommonName
		info.NotAfter = cert.NotAfter.UTC().Format(time.RFC3339)
		info.DaysLeft = int(time.Until(cert.NotAfter).Hours() / 24)
		if info.DaysLeft < 0 {
			info.Valid = false
		}
	}
	return info
}

func probeSensitivePaths(ctx context.Context, baseURL string, allowPrivate bool) []SurfacePathFinding {
	tr := &http.Transport{
		DialContext:         netguard.Dialer(4*time.Second, allowPrivate).DialContext,
		TLSHandshakeTimeout: 4 * time.Second,
		// Only public paths are read and nothing is sent: a self-signed or
		// expired certificate (reported by the TLS check) must not hide an
		// exposed /.env.
		TLSClientConfig: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // read-only exposure probe
	}
	defer tr.CloseIdleConnections()
	client := &http.Client{
		Timeout:   4 * time.Second,
		Transport: tr,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	out := make([]SurfacePathFinding, 0, len(sensitiveProbePaths))
	for _, item := range sensitiveProbePaths {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, baseURL+item.path, nil)
		if err != nil {
			continue
		}
		resp, err := client.Do(req)
		if err != nil {
			continue
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = resp.Body.Close()
		exposed := resp.StatusCode == http.StatusOK && pathExposed(item.path, item.signature, resp.Header.Get("Content-Type"), string(body))
		if exposed {
			out = append(out, SurfacePathFinding{
				Path:       item.path,
				StatusCode: resp.StatusCode,
				Exposed:    true,
				Severity:   "high",
				NoteZh:     item.zh,
				NoteEn:     item.en,
			})
		}
	}
	return out
}

var envLine = regexp.MustCompile(`(?m)^(export[ \t]+)?[A-Za-z_][A-Za-z0-9_]*=`)

// pathExposed says whether a 200 answer is the sensitive file itself, not a
// page every path returns (a single-page app's index.html).
func pathExposed(path, signature, contentType, body string) bool {
	trimmed := strings.TrimSpace(body)
	if path != "/phpinfo.php" && (strings.Contains(strings.ToLower(contentType), "html") || strings.HasPrefix(trimmed, "<")) {
		return false
	}
	switch path {
	case "/.env":
		return envLine.MatchString(body)
	case "/.git/HEAD":
		return strings.HasPrefix(trimmed, "ref:") || regexp.MustCompile(`^[0-9a-f]{40}$`).MatchString(trimmed)
	}
	return strings.Contains(strings.ToLower(body), strings.ToLower(signature))
}

// BuildSecurityComplianceMarkdown renders a concise, client-ready Markdown
// security summary combining external surface and fleet/K8s posture.
func BuildSecurityComplianceMarkdown(target string, surface *ExternalSurfaceReport, k8sSummary map[string]any) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# 安全中心综合体检报告\n\n- **生成时间**：`%s`\n", time.Now().UTC().Format(time.RFC3339))
	if surface != nil {
		fmt.Fprintf(&b, "\n## 1. 外部视角攻击面体检（`%s`）\n- **外网安全评分**：%d / 100（高危项：%d）\n", target, surface.Score, surface.HighRiskCount)
		for _, p := range surface.Ports {
			fmt.Fprintf(&b, "- 端口 `%d/%s` [%s]：%s\n", p.Port, p.Service, p.Severity, p.NoteZh)
		}
		for _, sp := range surface.SensitivePaths {
			if sp.Exposed {
				fmt.Fprintf(&b, "- 敏感路径 `%s` (HTTP %d)：%s\n", sp.Path, sp.StatusCode, sp.NoteZh)
			}
		}
	}
	if len(k8sSummary) > 0 {
		b.WriteString("\n## 2. Kubernetes 与容器安全态势\n")
		for k, v := range k8sSummary {
			fmt.Fprintf(&b, "- **%s**：%v\n", k, v)
		}
	}
	return b.String()
}
