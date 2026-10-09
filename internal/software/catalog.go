// Package software owns the allowlisted software catalog and deployment plans.
package software

import (
	"errors"
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

var (
	ErrUnsupportedSoftware = errors.New("software is unsupported")
	ErrInvalidVersion      = errors.New("software version is invalid")
	ErrInvalidTargetDir    = errors.New("software target directory is invalid")
	ErrUnsupportedTarget   = errors.New("software target directory is unsupported for this executor")
)

const DefaultTargetDir = "/opt/server-panel/software"

type Software struct {
	ID             string              `json:"id"`
	Name           string              `json:"name"`
	DisplayName    string              `json:"displayName"`
	Aliases        []string            `json:"aliases"`
	Icon           string              `json:"icon"`
	Category       string              `json:"category"`
	Description    string              `json:"description"`
	DefaultVersion string              `json:"defaultVersion"`
	LatestVersion  string              `json:"latestVersion"`
	Versions       []string            `json:"versions"`
	Service        string              `json:"service"`
	Website        string              `json:"website"`
	Artifacts      map[string]Artifact `json:"artifacts,omitempty"`
	SupportedOS    []string            `json:"supportedOs"`
	OSVersions     []string            `json:"supportedOsVersions"`
	SupportedArch  []string            `json:"supportedArch"`
	InstallMethod  string              `json:"installMethod"`
	Repository     string              `json:"repository"`
	Dependencies   []string            `json:"dependencies"`
	Ports          []int               `json:"ports"`
	ConfigPaths    []string            `json:"configPaths"`
	LogPaths       []string            `json:"logPaths"`
	Detect         string              `json:"detect"`
	Install        string              `json:"install"`
	Upgrade        string              `json:"upgrade"`
	Uninstall      string              `json:"uninstall"`
	Start          string              `json:"start"`
	Stop           string              `json:"stop"`
	Restart        string              `json:"restart"`
	Verify         string              `json:"verify"`
	HealthCheck    string              `json:"healthCheck"`
	// Tags and platform metadata are server-owned discovery fields. Installable
	// is derived from the executor allowlist and prevents the UI from offering
	// catalog-only entries as executable deployments.
	Tags             []string `json:"tags"`
	Platforms        []string `json:"platforms"`
	Architectures    []string `json:"architectures"`
	Installable      bool     `json:"installable"`
	Availability     string   `json:"availability"`
	InstallAdapter   string   `json:"installAdapter,omitempty"`
	UpgradeAdapter   string   `json:"upgradeAdapter,omitempty"`
	UninstallAdapter string   `json:"uninstallAdapter,omitempty"`
}

// Artifact is a fully pinned, non-shell installation description. Executors
// must reject artifacts without an HTTPS source and a verified SHA256.
type Artifact struct {
	SupportedOS     []string `json:"supportedOs"`
	SupportedArch   []string `json:"supportedArch"`
	InstallMethod   string   `json:"installMethod"`
	ArtifactURL     string   `json:"artifactUrl"`
	SHA256          string   `json:"sha256"`
	Steps           []string `json:"steps"`
	ServiceName     string   `json:"serviceName"`
	ConfigPath      string   `json:"configPath"`
	LogPath         string   `json:"logPath"`
	VersionCommand  string   `json:"versionCommand"`
	HealthCheck     string   `json:"healthCheck"`
	UninstallMethod string   `json:"uninstallMethod"`
	SourceDirectory string   `json:"sourceDirectory,omitempty"`
	BinaryPath      string   `json:"binaryPath,omitempty"`
	ConfigureFlags  []string `json:"configureFlags,omitempty"`
	DefaultConfig   string   `json:"defaultConfig,omitempty"`
	Ports           []int    `json:"ports,omitempty"`
	ConfigTest      bool     `json:"configTest,omitempty"`
}

type Bundle struct {
	ID           string              `json:"id"`
	Name         string              `json:"name"`
	Category     string              `json:"category"`
	Description  string              `json:"description"`
	Versions     []string            `json:"versions"`
	Components   []string            `json:"components"`
	HealthChecks []string            `json:"healthChecks"`
	InstallMode  string              `json:"installMode"`
	Source       string              `json:"source"`
	Profiles     map[string][]string `json:"profiles"`
	Requires     []string            `json:"requires"`
}

type PlanStep struct {
	Order    int    `json:"order"`
	Software string `json:"softwareId"`
	Version  string `json:"version"`
	Action   string `json:"action"`
}

type Plan struct {
	BundleID     string     `json:"bundleId"`
	Name         string     `json:"name"`
	Version      string     `json:"version"`
	TargetDir    string     `json:"targetDir"`
	Steps        []PlanStep `json:"steps"`
	HealthChecks []string   `json:"healthChecks"`
	Source       string     `json:"source"`
	InstallMode  string     `json:"installMode"`
	Requires     []string   `json:"requires"`
}

var catalog = []Software{
	{ID: "apache", Name: "Apache HTTP Server", Icon: "web", Category: "Web 服务", Description: "成熟稳定的开源 Web 服务器，适用于 LAMP/LAPP 架构。", DefaultVersion: "system", Versions: []string{"system", "2.4"}, Service: "httpd", Website: "https://httpd.apache.org/"},
	{ID: "php", Name: "PHP", Icon: "runtime", Category: "运行环境", Description: "常用 Web 开发运行环境，包含 CLI、FPM 与数据库扩展。", DefaultVersion: "system", Versions: []string{"system", "8.5", "8.4", "8.3", "8.2", "7.4"}, Service: "php-fpm", Website: "https://www.php.net/"},
	{ID: "java", Name: "OpenJDK", Icon: "runtime", Category: "运行环境", Description: "OpenJDK 长期支持版本，适用于 Java 服务端应用。", DefaultVersion: "system", Versions: []string{"system", "25", "24", "21", "17", "11", "8"}, Website: "https://openjdk.org/"},
	{ID: "python", Name: "Python", Icon: "runtime", Category: "运行环境", Description: "Python 解释器、pip 与虚拟环境支持。", DefaultVersion: "system", Versions: []string{"system", "3.14", "3.13", "3.12", "3.11", "3.10"}, Website: "https://www.python.org/"},
	{ID: "nodejs", Name: "Node.js", Icon: "runtime", Category: "运行环境", Description: "Node.js JavaScript 运行时与 npm。", DefaultVersion: "system", Versions: []string{"system", "26", "24", "22", "20", "18"}, Website: "https://nodejs.org/"},
	{ID: "nginx", Name: "Nginx", Icon: "web", Category: "Web 服务", Description: "高性能 Web 服务器与反向代理。", DefaultVersion: "system", LatestVersion: "1.20.1", Versions: []string{"system", "1.20.1", "1.21", "1.22", "1.24"}, Service: "nginx", Website: "https://nginx.org/", Artifacts: map[string]Artifact{"1.20.1": {SupportedOS: []string{"debian", "ubuntu", "centos", "centos7", "rhel7", "rhel8", "rocky8", "rocky9", "almalinux8", "almalinux9"}, SupportedArch: []string{"amd64", "x86_64", "arm64", "aarch64"}, InstallMethod: "source-tarball", ArtifactURL: "https://nginx.org/download/nginx-1.20.1.tar.gz", SHA256: "e462e11533d5c30baa05df7652160ff5979591d291736cfa5edb9fd2edb48c49", Steps: []string{"download pinned tarball", "verify sha256", "build with server-owned flags", "install to the managed prefix", "write managed service unit", "enable and start after verification"}, ServiceName: "nginx", ConfigPath: "/etc/nginx/nginx.conf", LogPath: "/var/log/nginx", VersionCommand: "nginx -v", HealthCheck: "system.active+port+http", UninstallMethod: "remove managed prefix and service unit", SourceDirectory: "nginx-1.20.1", BinaryPath: "nginx", ConfigureFlags: []string{"--sbin-path=/opt/server-panel/software/nginx/1.20.1/sbin/nginx", "--conf-path=/etc/nginx/nginx.conf", "--pid-path=/run/nginx.pid", "--lock-path=/var/lock/nginx.lock", "--error-log-path=/var/log/nginx/error.log", "--http-log-path=/var/log/nginx/access.log", "--with-http_ssl_module", "--with-http_stub_status_module"}, DefaultConfig: "events {} http { server { listen 80; location / { return 200 'server-panel nginx'; } } }\n", Ports: []int{80, 443}, ConfigTest: true}}},
	{ID: "openresty", Name: "OpenResty", Icon: "web", Category: "Web 服务", Description: "基于 Nginx 与 LuaJIT 的可编程 Web 平台。", DefaultVersion: "system", Versions: []string{"system", "1.27.1.2", "1.25.3.1"}, Service: "openresty", Website: "https://openresty.org/"},
	{ID: "tomcat", Name: "Apache Tomcat", Icon: "web", Category: "Web 服务", Description: "Jakarta Servlet、JSP 与 WebSocket 容器。", DefaultVersion: "system", Versions: []string{"system", "11.0", "10.1", "9.0", "8.5"}, Service: "tomcat", Website: "https://tomcat.apache.org/"},
	{ID: "mysql", Name: "MySQL", Icon: "database", Category: "数据库", Description: "主流开源关系型数据库。", DefaultVersion: "system", Versions: []string{"system", "9.7", "9.6", "9.5", "8.4", "8.0", "5.7"}, Service: "mysql", Website: "https://www.mysql.com/"},
	{ID: "mariadb", Name: "MariaDB", Icon: "database", Category: "数据库", Description: "兼容 MySQL 协议的开源数据库。", DefaultVersion: "system", Versions: []string{"system", "11.8", "11.4", "10.11"}, Service: "mariadb", Website: "https://mariadb.org/"},
	{ID: "postgresql", Name: "PostgreSQL", Icon: "database", Category: "数据库", Description: "功能完整的开源对象关系型数据库。", DefaultVersion: "system", Versions: []string{"system", "18", "17", "16", "15", "14"}, Service: "postgresql", Website: "https://www.postgresql.org/"},
	{ID: "mongodb", Name: "MongoDB", Icon: "database", Category: "数据库", Description: "面向文档的分布式数据库。", DefaultVersion: "system", Versions: []string{"system", "8.3", "8.2", "8.0", "7.0", "6.0"}, Service: "mongod", Website: "https://www.mongodb.com/"},
	{ID: "redis", Name: "Redis", Icon: "cache", Category: "缓存", Description: "高性能内存数据存储、缓存与消息代理。", DefaultVersion: "system", Versions: []string{"system", "8.8", "8.6", "8.4", "8.2", "8.0", "7.4", "7.2", "6.2"}, Service: "redis", Website: "https://redis.io/"},
	{ID: "memcached", Name: "Memcached", Icon: "cache", Category: "缓存", Description: "轻量级分布式内存对象缓存。", DefaultVersion: "system", Versions: []string{"system", "1.6", "1.5", "1.4"}, Service: "memcached", Website: "https://memcached.org/"},
	{ID: "rabbitmq", Name: "RabbitMQ", Icon: "queue", Category: "消息与中间件", Description: "支持 AMQP 的开源消息队列。", DefaultVersion: "system", Versions: []string{"system", "4.3", "4.2", "4.1", "4.0", "3.13"}, Service: "rabbitmq-server", Website: "https://www.rabbitmq.com/"},
	{ID: "kafka", Name: "Apache Kafka", Icon: "queue", Category: "消息与中间件", Description: "分布式事件流平台。", DefaultVersion: "system", Versions: []string{"system", "4.3", "4.2", "4.1", "4.0", "3.9"}, Website: "https://kafka.apache.org/"},
	{ID: "zookeeper", Name: "Apache ZooKeeper", Icon: "queue", Category: "消息与中间件", Description: "分布式协调与配置服务。", DefaultVersion: "system", Versions: []string{"system", "3.9", "3.8", "3.7"}, Website: "https://zookeeper.apache.org/"},
	{ID: "elasticsearch", Name: "Elasticsearch", Icon: "search", Category: "搜索与分析", Description: "分布式搜索与分析引擎。", DefaultVersion: "system", Versions: []string{"system", "9.5", "9.4", "9.0", "8.17", "7.17"}, Service: "elasticsearch", Website: "https://www.elastic.co/elasticsearch"},
	{ID: "docker", Name: "Docker Engine", Icon: "container", Category: "基础工具", Description: "容器运行时与构建工具。", DefaultVersion: "system", Versions: []string{"system", "28", "27", "26", "25", "24"}, Service: "docker", Website: "https://www.docker.com/"},
	{ID: "go", Name: "Go", Icon: "runtime", Category: "运行环境", Description: "Go 编译器与工具链。", DefaultVersion: "system", Versions: []string{"system", "1.25", "1.24", "1.23"}, Website: "https://go.dev/"},
	{ID: "bun", Name: "Bun", Icon: "runtime", Category: "运行环境", Description: "JavaScript 与 TypeScript 运行时工具链。", DefaultVersion: "system", Versions: []string{"system", "1.2", "1.1"}, Website: "https://bun.sh/"},
	{ID: brokerSoftwareID, Name: "Panel Docker broker", Icon: "container", Category: "System tools", Description: "Opt-in restricted Docker socket for the SSH account. Only the supported bounded Panel-owned container profile can be modified; other containers remain read-only.", DefaultVersion: "system", Versions: []string{"system"}},
	{ID: "acl", Name: "POSIX ACL", Icon: "tool", Category: "System tools", Description: "Scoped file access permissions for managed websites.", DefaultVersion: "system", Versions: []string{"system"}},
	{ID: "git", Name: "Git", Icon: "tool", Category: "基础工具", Description: "分布式版本控制工具。", DefaultVersion: "system", Versions: []string{"system", "2.51", "2.50"}, Website: "https://git-scm.com/"},
	{ID: "docker-compose", Name: "Docker Compose", Icon: "container", Category: "基础工具", Description: "Docker Compose 编排工具；固定官方 V2 可独立安装而不覆盖系统版本。", DefaultVersion: "system", LatestVersion: ManagedComposeVersion, Versions: []string{"system", ManagedComposeVersion, "2.39", "2.38"}, Website: "https://docs.docker.com/compose/", Artifacts: map[string]Artifact{ManagedComposeVersion: managedComposeArtifact()}},
	{ID: "supervisor", Name: "Supervisor", Icon: "tool", Category: "基础工具", Description: "进程守护与管理工具。", DefaultVersion: "system", Versions: []string{"system", "4.2"}, Service: "supervisord", Website: "http://supervisord.org/"},
	{ID: "pm2", Name: "PM2", Icon: "tool", Category: "基础工具", Description: "Node.js 进程管理器。", DefaultVersion: "system", Versions: []string{"system", "6.0", "5.4"}, Service: "pm2", Website: "https://pm2.keymetrics.io/"},
	{ID: "node-exporter", Name: "Node Exporter", Icon: "monitoring", Category: "监控", Description: "Prometheus 主机指标采集器。", DefaultVersion: "system", Versions: []string{"system", "1.10", "1.9"}, Service: "node_exporter", Website: "https://prometheus.io/docs/guides/node-exporter/"},
	{ID: "prometheus", Name: "Prometheus", Icon: "monitoring", Category: "监控", Description: "指标采集与时序数据库。", DefaultVersion: "system", Versions: []string{"system", "3.5", "3.4"}, Service: "prometheus", Website: "https://prometheus.io/"},
	{ID: "grafana", Name: "Grafana", Icon: "monitoring", Category: "监控", Description: "指标可视化与告警平台。", DefaultVersion: "system", Versions: []string{"system", "12.1", "11.6"}, Service: "grafana-server", Website: "https://grafana.com/"},
}

func init() {
	// Every software entry has a server-owned package/artifact adapter in the
	// executor allowlist. Discovery-only offerings (for example future cloud
	// marketplace entries) must be added outside this map and remain blocked by
	// Service.newTask.
	for index := range catalog {
		item := &catalog[index]
		item.DisplayName = item.Name
		item.Aliases = catalogAliases(item.ID, item.Name)
		if item.LatestVersion == "" {
			item.LatestVersion = item.DefaultVersion
		}
		item.SupportedOS = []string{"linux", "windows"}
		item.OSVersions = []string{"all-supported-releases"}
		item.SupportedArch = []string{"amd64", "x86_64", "arm64", "aarch64"}
		item.Platforms = append([]string(nil), item.SupportedOS...)
		if item.ID == "acl" || item.ID == brokerSoftwareID {
			item.SupportedOS = []string{"linux"}
			item.Platforms = []string{"linux"}
		}
		if item.ID == brokerSoftwareID {
			item.SupportedArch = []string{"amd64", "x86_64"}
		}
		item.Architectures = append([]string(nil), item.SupportedArch...)
		item.Tags = catalogTags(item)
		adapter, registered := PackageAdapterFor(item.ID)
		item.Installable = registered && containsString(adapter.Operations, "install") && len(adapter.HealthChecks) > 0
		if item.Installable {
			item.Availability = "INSTALLABLE"
		} else {
			item.Availability = "CATALOG_ONLY"
		}
		item.InstallMethod = "system-package"
		item.Repository = item.Website
		item.Dependencies = []string{}
		item.ConfigPaths = []string{}
		item.LogPaths = []string{}
		item.Detect = "catalog.detect"
		item.Install = "catalog.install"
		item.Upgrade = "catalog.upgrade"
		item.Uninstall = "catalog.uninstall"
		item.Start = "catalog.start"
		item.Stop = "catalog.stop"
		item.Restart = "catalog.restart"
		item.Verify = "catalog.verify"
		item.HealthCheck = "service.status"
		if item.Installable {
			item.InstallAdapter, item.UpgradeAdapter, item.UninstallAdapter = "v8.software.install", "v8.software.upgrade", "v8.software.uninstall"
		}
	}
	services := map[string]string{
		"apache": "httpd", "php": "php-fpm", "java": "", "python": "", "nodejs": "", "nginx": "nginx", "openresty": "openresty", "tomcat": "tomcat",
		"mysql": "mysql", "mariadb": "mariadb", "postgresql": "postgresql", "mongodb": "mongod", "redis": "redis", "memcached": "memcached", "rabbitmq": "rabbitmq-server", "kafka": "kafka", "zookeeper": "zookeeper", "elasticsearch": "elasticsearch", "docker": "docker", "supervisor": "supervisord", "pm2": "pm2", "node-exporter": "node_exporter", "prometheus": "prometheus", "grafana": "grafana-server",
	}
	ports := map[string][]int{"nginx": {80, 443}, "openresty": {80, 443}, "apache": {80, 443}, "tomcat": {8080}, "mysql": {3306}, "mariadb": {3306}, "postgresql": {5432}, "mongodb": {27017}, "redis": {6379}, "memcached": {11211}, "rabbitmq": {5672, 15672}, "kafka": {9092}, "zookeeper": {2181}, "elasticsearch": {9200, 9300}, "docker": {2375}, "node-exporter": {9100}, "prometheus": {9090}, "grafana": {3000}}
	configs := map[string][]string{"nginx": {"/etc/nginx/nginx.conf"}, "apache": {"/etc/httpd/conf/httpd.conf", "/etc/apache2/apache2.conf"}, "php": {"/etc/php"}, "mysql": {"/etc/my.cnf", "/etc/mysql"}, "postgresql": {"/etc/postgresql"}, "redis": {"/etc/redis/redis.conf"}, "docker": {"/etc/docker/daemon.json"}}
	logs := map[string][]string{"nginx": {"/var/log/nginx"}, "apache": {"/var/log/httpd", "/var/log/apache2"}, "mysql": {"/var/log/mysql"}, "postgresql": {"/var/log/postgresql"}, "redis": {"/var/log/redis"}, "docker": {"/var/log/docker"}}
	dependencies := map[string][]string{brokerSoftwareID: {"docker"}, "docker-compose": {"docker"}, "pm2": {"nodejs"}, "prometheus": {"node-exporter"}}
	for index := range catalog {
		item := &catalog[index]
		if service, ok := services[item.ID]; ok {
			item.Service = service
		}
		item.Ports = append([]int(nil), ports[item.ID]...)
		item.ConfigPaths = append([]string(nil), configs[item.ID]...)
		item.LogPaths = append([]string(nil), logs[item.ID]...)
		item.Dependencies = append([]string(nil), dependencies[item.ID]...)
		item.Tags = catalogTags(item)
		if item.ID == brokerSoftwareID {
			item.InstallMethod = "verified-release-component"
			item.HealthCheck = "broker.authenticated-status"
		}
		if item.ID == "nginx" {
			item.InstallMethod = "catalog-artifact-or-system-package"
			item.HealthCheck = "system.active+port+http"
		}
	}
}

func catalogAliases(id, name string) []string {
	aliases := []string{strings.ToLower(strings.TrimSpace(id)), strings.ToLower(strings.TrimSpace(name))}
	if id == "apache" {
		aliases = append(aliases, "apache2", "httpd")
	}
	if id == "postgresql" {
		aliases = append(aliases, "postgres", "pgsql")
	}
	if id == "nodejs" {
		aliases = append(aliases, "node", "npm")
	}
	if id == "docker-compose" {
		aliases = append(aliases, "compose")
	}
	seen := map[string]struct{}{}
	result := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		if alias == "" {
			continue
		}
		if _, ok := seen[alias]; ok {
			continue
		}
		seen[alias] = struct{}{}
		result = append(result, alias)
	}
	return result
}

func catalogTags(item *Software) []string {
	tags := []string{strings.ToLower(strings.TrimSpace(item.Category)), strings.ToLower(strings.TrimSpace(item.Icon))}
	if item.Service != "" {
		tags = append(tags, "service")
	}
	if len(item.Artifacts) > 0 {
		tags = append(tags, "artifact")
	}
	seen := map[string]struct{}{}
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		if tag != "" {
			if _, ok := seen[tag]; !ok {
				seen[tag] = struct{}{}
				out = append(out, tag)
			}
		}
	}
	return out
}

var bundles = []Bundle{
	{ID: "lnmp", Name: "LNMP", Category: "架构方案", Description: "Nginx、PHP 与 MySQL 的常用生产 Web 栈。", Versions: []string{"stable", "common-lts", "custom"}, Components: []string{"nginx", "php", "mysql"}, HealthChecks: []string{"Nginx 配置与服务", "PHP 运行时与 FPM", "MySQL 服务就绪"}, InstallMode: "sequential", Source: "发行版包或受控官方源", Profiles: map[string][]string{"stable": {"system", "system", "system"}, "common-lts": {"1.24", "8.2", "8.0"}}},
	{ID: "lamp", Name: "LAMP", Category: "架构方案", Description: "Apache、PHP 与 MySQL 的经典 Web 栈。", Versions: []string{"stable", "common-lts", "custom"}, Components: []string{"apache", "php", "mysql"}, HealthChecks: []string{"Apache 配置与服务", "PHP 运行时与 FPM", "MySQL 服务就绪"}, InstallMode: "sequential", Source: "发行版包或受控官方源", Profiles: map[string][]string{"stable": {"system", "system", "system"}, "common-lts": {"2.4", "8.2", "8.0"}}},
	{ID: "lapp", Name: "LAPP", Category: "架构方案", Description: "Apache、PHP 与 PostgreSQL 的 Web 栈。", Versions: []string{"stable", "common-lts", "custom"}, Components: []string{"apache", "php", "postgresql"}, HealthChecks: []string{"Apache 配置与服务", "PHP 运行时与 FPM", "PostgreSQL 服务就绪"}, InstallMode: "sequential", Source: "发行版包或受控官方源", Profiles: map[string][]string{"stable": {"system", "system", "system"}, "common-lts": {"2.4", "8.2", "16"}}},
	{ID: "lntp", Name: "LNTP", Category: "架构方案", Description: "Nginx、Tomcat 与 PostgreSQL 的 Java Web 栈。", Versions: []string{"stable", "common-lts", "custom"}, Components: []string{"nginx", "tomcat", "postgresql"}, HealthChecks: []string{"Nginx 配置与服务", "Tomcat 托管服务", "PostgreSQL 服务就绪"}, InstallMode: "sequential", Source: "发行版包或受控官方源", Profiles: map[string][]string{"stable": {"system", "system", "system"}, "common-lts": {"1.24", "10.1", "16"}}},
	{ID: "latp", Name: "LATP", Category: "架构方案", Description: "Apache、Tomcat 与 PostgreSQL 的 Java Web 栈。", Versions: []string{"stable", "common-lts", "custom"}, Components: []string{"apache", "tomcat", "postgresql"}, HealthChecks: []string{"Apache 配置与服务", "Tomcat 托管服务", "PostgreSQL 服务就绪"}, InstallMode: "sequential", Source: "发行版包或受控官方源", Profiles: map[string][]string{"stable": {"system", "system", "system"}, "common-lts": {"2.4", "10.1", "16"}}},
	{ID: "k3s-single", Name: "K8s 单节点（K3s）", Category: "云原生", Description: "基于 K3s 的受控单节点部署。", Versions: []string{"v1.36.1+k3s1", "v1.35.5+k3s1"}, HealthChecks: []string{"k3s kubectl get nodes", "systemctl is-active k3s"}, InstallMode: "official-installer", Source: "K3s 官方安装器", Requires: []string{"root", "systemd", "至少 2 CPU / 2GB 内存", "禁用 swap"}},
}

func ListCatalog() []Software { return append([]Software(nil), catalog...) }
func ListBundles() []Bundle   { return append([]Bundle(nil), bundles...) }

type CatalogFilter struct {
	Query, Category, Tag, Platform, Architecture, Availability string
	Page, PageSize                                             int
}

type CatalogResult struct {
	Items    []Software `json:"software"`
	Total    int        `json:"total"`
	Page     int        `json:"page"`
	PageSize int        `json:"pageSize"`
}

func SearchCatalog(filter CatalogFilter) CatalogResult {
	page, pageSize := filter.Page, filter.PageSize
	if page < 1 {
		page = 1
	}
	if pageSize < 1 {
		pageSize = 24
	}
	if pageSize > 100 {
		pageSize = 100
	}
	query := strings.ToLower(strings.TrimSpace(filter.Query))
	category := strings.ToLower(strings.TrimSpace(filter.Category))
	tag := strings.ToLower(strings.TrimSpace(filter.Tag))
	platform := strings.ToLower(strings.TrimSpace(filter.Platform))
	arch := strings.ToLower(strings.TrimSpace(filter.Architecture))
	availability := strings.ToUpper(strings.TrimSpace(filter.Availability))
	items := make([]Software, 0)
	for _, item := range catalog {
		searchText := strings.ToLower(strings.Join(append([]string{item.ID, item.Name, item.Description, item.Category}, item.Aliases...), " "))
		if query != "" && !strings.Contains(searchText, query) {
			continue
		}
		if category != "" && strings.ToLower(item.Category) != category {
			continue
		}
		if tag != "" && !containsString(item.Tags, tag) {
			continue
		}
		if platform != "" && !containsStringFold(item.Platforms, platform) {
			continue
		}
		if arch != "" && !containsStringFold(item.Architectures, arch) {
			continue
		}
		if availability != "" && !strings.EqualFold(item.Availability, availability) {
			continue
		}
		items = append(items, item)
	}
	total := len(items)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}
	end := start + pageSize
	if end > total {
		end = total
	}
	return CatalogResult{Items: items[start:end], Total: total, Page: page, PageSize: pageSize}
}

func containsString(values []string, value string) bool {
	for _, item := range values {
		if item == value {
			return true
		}
	}
	return false
}
func containsStringFold(values []string, value string) bool {
	for _, item := range values {
		if strings.EqualFold(item, value) {
			return true
		}
	}
	return false
}

func GetSoftware(id string) (Software, bool) {
	for _, item := range catalog {
		if item.ID == strings.ToLower(strings.TrimSpace(id)) {
			return item, true
		}
	}
	return Software{}, false
}

func ValidateTargetDir(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		value = DefaultTargetDir
	}
	// Deployment targets are paths on the remote host, which may be Linux even
	// when the panel itself runs on Windows. Accept POSIX absolute paths in
	// addition to native absolute paths and normalize with the remote-neutral
	// slash semantics.
	if len(value) > 1024 || (!filepath.IsAbs(value) && !path.IsAbs(value)) || strings.Contains(value, "\x00") {
		return "", ErrInvalidTargetDir
	}
	clean := path.Clean(strings.ReplaceAll(value, "\\", "/"))
	if clean == "." || clean == ".." {
		return "", ErrInvalidTargetDir
	}
	return clean, nil
}

func BuildBundlePlan(bundleID, version string, componentVersions map[string]string, targetDir string) (Plan, error) {
	var bundle Bundle
	for _, candidate := range bundles {
		if candidate.ID == strings.TrimSpace(bundleID) {
			bundle = candidate
			break
		}
	}
	if bundle.ID == "" {
		return Plan{}, ErrUnsupportedSoftware
	}
	version = strings.TrimSpace(version)
	if version == "" {
		version = bundle.Versions[0]
	}
	validVersion := false
	for _, candidate := range bundle.Versions {
		if candidate == version {
			validVersion = true
			break
		}
	}
	if !validVersion {
		return Plan{}, ErrInvalidVersion
	}
	dir, err := ValidateTargetDir(targetDir)
	if err != nil {
		return Plan{}, err
	}
	profile := bundle.Profiles[version]
	plan := Plan{BundleID: bundle.ID, Name: bundle.Name, Version: version, TargetDir: dir, HealthChecks: append([]string(nil), bundle.HealthChecks...), Source: bundle.Source, InstallMode: bundle.InstallMode, Requires: append([]string(nil), bundle.Requires...)}
	for index, id := range bundle.Components {
		item, ok := GetSoftware(id)
		if !ok {
			return Plan{}, fmt.Errorf("%w: %s", ErrUnsupportedSoftware, id)
		}
		selected := "system"
		if version != "custom" && index < len(profile) {
			selected = profile[index]
		} else if version == "custom" {
			selected = strings.TrimSpace(componentVersions[id])
			if selected == "" {
				selected = item.DefaultVersion
			}
		}
		found := false
		for _, candidate := range item.Versions {
			if candidate == selected {
				found = true
				break
			}
		}
		if !found {
			return Plan{}, fmt.Errorf("%w: %s %s", ErrInvalidVersion, id, selected)
		}
		plan.Steps = append(plan.Steps, PlanStep{Order: index + 1, Software: id, Version: selected, Action: "install"})
	}
	return plan, nil
}
