package market

import (
	"context"
	"io"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
)

// SourceProbe reports the live download reachability and response latency of a
// software download source, mirror, or container registry mirror.
type SourceProbe struct {
	ID            string    `json:"id"`
	Host          string    `json:"host"`
	Name          string    `json:"name"`
	NameEn        string    `json:"nameEn"`
	Category      string    `json:"category"` // mirror | upstream | registry
	ProbeURL      string    `json:"probeUrl"`
	Status        string    `json:"status"` // ok | slow | unreachable
	Downloadable  bool      `json:"downloadable"`
	HTTPStatus    int       `json:"httpStatus"`
	LatencyMs     int64     `json:"latencyMs"`
	CheckedAt     time.Time `json:"checkedAt"`
	Error         string    `json:"error,omitempty"`
	Apps          []string  `json:"apps,omitempty"`
	AppNames      []string  `json:"appNames,omitempty"`
	AppCount      int       `json:"appCount"`
	HostReachable *bool     `json:"hostReachable,omitempty"`
}

type SourceMonitorSummary struct {
	Total        int   `json:"total"`
	OK           int   `json:"ok"`
	Slow         int   `json:"slow"`
	Unreachable  int   `json:"unreachable"`
	AvgLatencyMs int64 `json:"avgLatencyMs"`
}

type SourceMonitorReport struct {
	Sources   []SourceProbe        `json:"sources"`
	Summary   SourceMonitorSummary `json:"summary"`
	CheckedAt time.Time            `json:"checkedAt"`
	HostID    string               `json:"hostId,omitempty"`
}

type sourceTarget struct {
	Host     string
	Name     string
	NameEn   string
	Category string
	ProbeURL string
	Apps     []string
	AppNames []string
}

type sourceMeta struct {
	Name     string
	NameEn   string
	Category string
	ProbeURL string
}

var knownSourceMeta = map[string]sourceMeta{
	"mirrors.huaweicloud.com":     {Name: "华为云开源镜像", NameEn: "Huawei Cloud Mirror", Category: "mirror", ProbeURL: "https://mirrors.huaweicloud.com/nginx/"},
	"repo.huaweicloud.com":        {Name: "华为云仓库镜像", NameEn: "Huawei Cloud Repo", Category: "mirror", ProbeURL: "https://repo.huaweicloud.com/elasticsearch/"},
	"mirrors.aliyun.com":          {Name: "阿里云开源镜像", NameEn: "Aliyun Mirror", Category: "mirror", ProbeURL: "https://mirrors.aliyun.com/apache/"},
	"mirrors.tuna.tsinghua.edu.cn": {Name: "清华大学 TUNA 镜像", NameEn: "Tsinghua TUNA Mirror", Category: "mirror", ProbeURL: "https://mirrors.tuna.tsinghua.edu.cn/mariadb/"},
	"registry.npmmirror.com":      {Name: "淘宝 npmmirror 二进制镜像", NameEn: "npmmirror Binary Mirror", Category: "mirror", ProbeURL: "https://registry.npmmirror.com/-/binary/node/index.json"},
	"mirrors.cloud.tencent.com":   {Name: "腾讯云开源镜像", NameEn: "Tencent Cloud Mirror", Category: "mirror", ProbeURL: "https://mirrors.cloud.tencent.com/gradle/"},
	"mirrors.nju.edu.cn":          {Name: "南京大学镜像站", NameEn: "NJU Mirror", Category: "mirror", ProbeURL: "https://mirrors.nju.edu.cn/adoptium/"},
	"mirrors.ustc.edu.cn":         {Name: "中科大开源镜像", NameEn: "USTC Mirror", Category: "mirror", ProbeURL: "https://mirrors.ustc.edu.cn/rust-static/rustup/rustup-init.sh"},
	"rsproxy.cn":                  {Name: "字节跳动 Rust 镜像", NameEn: "rsproxy.cn Rust Mirror", Category: "mirror", ProbeURL: "https://rsproxy.cn/rustup-init.sh"},
	"rancher-mirror.rancher.cn":   {Name: "Rancher 中国镜像 (K3s)", NameEn: "Rancher China Mirror (K3s)", Category: "mirror", ProbeURL: "https://rancher-mirror.rancher.cn/k3s/channels/stable"},
	"dl.minio.org.cn":             {Name: "MinIO 中国镜像", NameEn: "MinIO China Mirror", Category: "mirror", ProbeURL: "https://dl.minio.org.cn/server/minio/release/linux-amd64/minio.sha256sum"},
	"golang.google.cn":            {Name: "Go 中国官方镜像", NameEn: "Go China Official", Category: "mirror", ProbeURL: "https://golang.google.cn/dl/"},
	"maven.aliyun.com":            {Name: "阿里云 Maven 镜像", NameEn: "Aliyun Maven Mirror", Category: "mirror", ProbeURL: "https://maven.aliyun.com/repository/public/"},
	"docker.m.daocloud.io":        {Name: "DaoCloud Docker 镜像加速", NameEn: "DaoCloud Docker Registry", Category: "registry", ProbeURL: "https://docker.m.daocloud.io/v2/"},
	"mirror.ccs.tencentyun.com":   {Name: "腾讯云 Docker 镜像加速", NameEn: "Tencent Docker Registry", Category: "registry", ProbeURL: "https://mirror.ccs.tencentyun.com/v2/"},
	"dockerproxy.net":             {Name: "DockerProxy 公共加速", NameEn: "DockerProxy Registry", Category: "registry", ProbeURL: "https://dockerproxy.net/v2/"},
	"ghcr.m.daocloud.io":          {Name: "DaoCloud GHCR 镜像加速", NameEn: "DaoCloud GHCR Mirror", Category: "registry", ProbeURL: "https://ghcr.m.daocloud.io/v2/"},
	"nginx.org":                   {Name: "Nginx 官方源", NameEn: "Nginx Official", Category: "upstream", ProbeURL: "https://nginx.org/download/"},
	"openresty.org":               {Name: "OpenResty 官方源", NameEn: "OpenResty Official", Category: "upstream", ProbeURL: "https://openresty.org/en/download.html"},
	"tengine.taobao.org":          {Name: "Tengine 官方源", NameEn: "Tengine Official", Category: "upstream", ProbeURL: "https://tengine.taobao.org/download.html"},
	"www.haproxy.org":             {Name: "HAProxy 官方源", NameEn: "HAProxy Official", Category: "upstream", ProbeURL: "https://www.haproxy.org/download/3.0/src/"},
	"caddyserver.com":             {Name: "Caddy 官方源", NameEn: "Caddy Official", Category: "upstream", ProbeURL: "https://caddyserver.com/"},
	"dlcdn.apache.org":            {Name: "Apache 官方 CDN", NameEn: "Apache Official CDN", Category: "upstream", ProbeURL: "https://dlcdn.apache.org/"},
	"archive.apache.org":          {Name: "Apache 历史归档库", NameEn: "Apache Archive", Category: "upstream", ProbeURL: "https://archive.apache.org/dist/"},
	"dev.mysql.com":               {Name: "MySQL 官方下载源", NameEn: "MySQL Official", Category: "upstream", ProbeURL: "https://dev.mysql.com/"},
	"cdn.mysql.com":               {Name: "MySQL 历史归档 CDN", NameEn: "MySQL Archive CDN", Category: "upstream", ProbeURL: "https://cdn.mysql.com/"},
	"ftp.postgresql.org":          {Name: "PostgreSQL 官方源码源", NameEn: "PostgreSQL Official", Category: "upstream", ProbeURL: "https://ftp.postgresql.org/pub/source/"},
	"download.redis.io":           {Name: "Redis 官方发布源", NameEn: "Redis Releases", Category: "upstream", ProbeURL: "https://download.redis.io/releases/"},
	"memcached.org":               {Name: "Memcached 官方源", NameEn: "Memcached Official", Category: "upstream", ProbeURL: "https://memcached.org/"},
	"artifacts.elastic.co":        {Name: "Elastic 官方源", NameEn: "Elastic Artifacts", Category: "upstream", ProbeURL: "https://artifacts.elastic.co/"},
	"dl.grafana.com":              {Name: "Grafana 官方下载源", NameEn: "Grafana Releases", Category: "upstream", ProbeURL: "https://dl.grafana.com/"},
	"dl.gitea.com":                {Name: "Gitea 官方下载源", NameEn: "Gitea Releases", Category: "upstream", ProbeURL: "https://dl.gitea.com/gitea/"},
	"releases.hashicorp.com":      {Name: "HashiCorp 官方发布源", NameEn: "HashiCorp Releases", Category: "upstream", ProbeURL: "https://releases.hashicorp.com/consul/"},
	"github.com":                  {Name: "GitHub Releases", NameEn: "GitHub Releases", Category: "upstream", ProbeURL: "https://github.com/"},
	"ziglang.org":                 {Name: "Zig 官方下载源", NameEn: "Zig Official", Category: "upstream", ProbeURL: "https://ziglang.org/download/index.json"},
	"cache.ruby-lang.org":         {Name: "Ruby 官方源码源", NameEn: "Ruby Official", Category: "upstream", ProbeURL: "https://cache.ruby-lang.org/pub/ruby/"},
	"services.gradle.org":         {Name: "Gradle 官方分发源", NameEn: "Gradle Distributions", Category: "upstream", ProbeURL: "https://services.gradle.org/distributions/"},
	"builds.dotnet.microsoft.com": {Name: "Microsoft .NET 官方源", NameEn: "Microsoft .NET Builds", Category: "upstream", ProbeURL: "https://builds.dotnet.microsoft.com/dotnet/scripts/v1/dotnet-install.sh"},
	"download.docker.com":         {Name: "Docker 官方软件源", NameEn: "Docker Official Repo", Category: "upstream", ProbeURL: "https://download.docker.com/linux/ubuntu/gpg"},
	"get.jenkins.io":              {Name: "Jenkins 官方源", NameEn: "Jenkins Official", Category: "upstream", ProbeURL: "https://get.jenkins.io/war-stable/"},
	"api.adoptium.net":            {Name: "Adoptium JDK API", NameEn: "Adoptium JDK API", Category: "upstream", ProbeURL: "https://api.adoptium.net/v3/info/available_releases"},
}

var registryMirrors = []string{
	"docker.m.daocloud.io",
	"mirror.ccs.tencentyun.com",
	"dockerproxy.net",
	"ghcr.m.daocloud.io",
}

// SourceTargets builds the deduplicated list of download sources, mirrors, and
// container registry mirrors backed by the software catalog.
func SourceTargets() []sourceTarget {
	appsByHost := map[string][]Entry{}
	dockerApps := []Entry{}
	for _, entry := range catalog {
		if entry.Kind == KindCompose {
			dockerApps = append(dockerApps, entry)
		}
		for _, host := range entry.DownloadHosts() {
			appsByHost[host] = append(appsByHost[host], entry)
		}
	}
	// Skip non-download hosts like example/test or generic info sites.
	ignore := map[string]bool{
		"www.baidu.com": true,
		"rubygems.org":  true,
		"dot.net":       true,
		"get.k3s.io":    true,
		"downloads.apache.org": true,
	}

	hosts := map[string]bool{}
	for host := range appsByHost {
		if !ignore[host] {
			hosts[host] = true
		}
	}
	for _, mirror := range registryMirrors {
		hosts[mirror] = true
	}

	targets := make([]sourceTarget, 0, len(hosts))
	for host := range hosts {
		meta, ok := knownSourceMeta[host]
		if !ok {
			meta = sourceMeta{
				Name:     host,
				NameEn:   host,
				Category: "upstream",
				ProbeURL: "https://" + host + "/",
			}
		}
		entries := appsByHost[host]
		if meta.Category == "registry" && len(entries) == 0 {
			entries = dockerApps
		}
		appIDs := make([]string, 0, len(entries))
		appNames := make([]string, 0, len(entries))
		seenApp := map[string]bool{}
		for _, entry := range entries {
			if seenApp[entry.ID] {
				continue
			}
			seenApp[entry.ID] = true
			appIDs = append(appIDs, entry.ID)
			appNames = append(appNames, entry.Name)
		}
		sort.Strings(appIDs)
		sort.Strings(appNames)
		targets = append(targets, sourceTarget{
			Host:     host,
			Name:     meta.Name,
			NameEn:   meta.NameEn,
			Category: meta.Category,
			ProbeURL: meta.ProbeURL,
			Apps:     appIDs,
			AppNames: appNames,
		})
	}
	catOrder := map[string]int{"mirror": 0, "registry": 1, "upstream": 2}
	sort.Slice(targets, func(i, j int) bool {
		ci, cj := catOrder[targets[i].Category], catOrder[targets[j].Category]
		if ci != cj {
			return ci < cj
		}
		if len(targets[i].Apps) != len(targets[j].Apps) {
			return len(targets[i].Apps) > len(targets[j].Apps)
		}
		return targets[i].Host < targets[j].Host
	})
	return targets
}

// SourceMonitor probes catalog download sources concurrently and caches results
// for TTL so real-time monitoring stays responsive without overloading mirrors.
type SourceMonitor struct {
	Client      *http.Client
	TTL         time.Duration
	Concurrency int
	SlowAfter   time.Duration
	Targets     []sourceTarget // optional override for tests

	mu     sync.Mutex
	cached SourceMonitorReport
	has    bool
}

func NewSourceMonitor() *SourceMonitor {
	return &SourceMonitor{
		Client: &http.Client{
			Timeout: 8 * time.Second,
			CheckRedirect: func(req *http.Request, via []*http.Request) error {
				if len(via) >= 5 {
					return http.ErrUseLastResponse
				}
				return nil
			},
		},
		TTL:         60 * time.Second,
		Concurrency: 10,
		SlowAfter:   1500 * time.Millisecond,
	}
}

// Check returns a cached report if fresh, or probes all download sources live.
func (m *SourceMonitor) Check(ctx context.Context, refresh bool) SourceMonitorReport {
	ttl := m.TTL
	if ttl <= 0 {
		ttl = 60 * time.Second
	}
	m.mu.Lock()
	if m.has && !refresh && time.Since(m.cached.CheckedAt) < ttl {
		report := cloneSourceReport(m.cached)
		m.mu.Unlock()
		return report
	}
	m.mu.Unlock()

	report := m.probeAll(ctx)
	m.mu.Lock()
	m.cached = cloneSourceReport(report)
	m.has = true
	m.mu.Unlock()
	return report
}

func (m *SourceMonitor) probeAll(ctx context.Context) SourceMonitorReport {
	targets := m.Targets
	if len(targets) == 0 {
		targets = SourceTargets()
	}
	concurrency := m.Concurrency
	if concurrency <= 0 {
		concurrency = 10
	}
	results := make([]SourceProbe, len(targets))
	sem := make(chan struct{}, concurrency)
	var wg sync.WaitGroup
	for i, target := range targets {
		wg.Add(1)
		go func(idx int, t sourceTarget) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			results[idx] = m.probeOne(ctx, t)
		}(i, target)
	}
	wg.Wait()

	now := time.Now()
	summary := SummarizeSourceProbes(results)
	return SourceMonitorReport{
		Sources:   results,
		Summary:   summary,
		CheckedAt: now,
	}
}

func (m *SourceMonitor) probeOne(ctx context.Context, t sourceTarget) SourceProbe {
	client := m.Client
	if client == nil {
		client = &http.Client{Timeout: 8 * time.Second}
	}
	slowAfter := m.SlowAfter
	if slowAfter <= 0 {
		slowAfter = 1500 * time.Millisecond
	}
	probe := SourceProbe{
		ID:       t.Host,
		Host:     t.Host,
		Name:     t.Name,
		NameEn:   t.NameEn,
		Category: t.Category,
		ProbeURL: t.ProbeURL,
		Apps:     append([]string(nil), t.Apps...),
		AppNames: append([]string(nil), t.AppNames...),
		AppCount: len(t.Apps),
	}

	reqCtx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()

	start := time.Now()
	code, err := doProbeRequest(reqCtx, client, http.MethodHead, t.ProbeURL, false)
	// Some mirrors/CDNs reject HEAD with 403/405/501; verify with a 1-byte Range GET.
	if err == nil && (code == http.StatusMethodNotAllowed || code == http.StatusForbidden || code == http.StatusNotImplemented) {
		start = time.Now()
		code, err = doProbeRequest(reqCtx, client, http.MethodGet, t.ProbeURL, true)
	}
	elapsed := time.Since(start)
	probe.CheckedAt = time.Now()
	probe.LatencyMs = elapsed.Milliseconds()
	if probe.LatencyMs < 1 && err == nil {
		probe.LatencyMs = 1
	}
	probe.HTTPStatus = code

	if err != nil {
		probe.Status = "unreachable"
		probe.Downloadable = false
		probe.Error = trimProbeError(err.Error())
		return probe
	}

	ok := isDownloadableStatus(t.Category, code)
	probe.Downloadable = ok
	if !ok {
		probe.Status = "unreachable"
		probe.Error = "HTTP " + itoa(code)
		return probe
	}
	if elapsed >= slowAfter {
		probe.Status = "slow"
	} else {
		probe.Status = "ok"
	}
	return probe
}

func doProbeRequest(ctx context.Context, client *http.Client, method, url string, rangeByte bool) (int, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return 0, err
	}
	req.Header.Set("User-Agent", "ServerPanel-SourceMonitor/1.0")
	if rangeByte {
		req.Header.Set("Range", "bytes=0-0")
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	_, _ = io.CopyN(io.Discard, resp.Body, 256)
	_ = resp.Body.Close()
	return resp.StatusCode, nil
}

func isDownloadableStatus(category string, code int) bool {
	if code >= 200 && code < 400 {
		return true
	}
	// Docker Registry v2 API returns 401 Unauthorized when healthy & reachable.
	if category == "registry" && code == http.StatusUnauthorized {
		return true
	}
	return false
}

func trimProbeError(msg string) string {
	msg = strings.TrimSpace(msg)
	if len(msg) > 160 {
		return msg[:160] + "..."
	}
	return msg
}

func SummarizeSourceProbes(probes []SourceProbe) SourceMonitorSummary {
	summary := SourceMonitorSummary{Total: len(probes)}
	var latencySum int64
	var latencyCount int64
	for _, p := range probes {
		switch p.Status {
		case "ok":
			summary.OK++
			latencySum += p.LatencyMs
			latencyCount++
		case "slow":
			summary.Slow++
			latencySum += p.LatencyMs
			latencyCount++
		default:
			summary.Unreachable++
		}
	}
	if latencyCount > 0 {
		summary.AvgLatencyMs = latencySum / latencyCount
	}
	return summary
}

func cloneSourceReport(in SourceMonitorReport) SourceMonitorReport {
	out := in
	out.Sources = make([]SourceProbe, len(in.Sources))
	for i, s := range in.Sources {
		s.Apps = append([]string(nil), s.Apps...)
		s.AppNames = append([]string(nil), s.AppNames...)
		if s.HostReachable != nil {
			v := *s.HostReachable
			s.HostReachable = &v
		}
		out.Sources[i] = s
	}
	return out
}
