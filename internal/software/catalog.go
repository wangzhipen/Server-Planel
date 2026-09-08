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
	ID             string   `json:"id"`
	Name           string   `json:"name"`
	Icon           string   `json:"icon"`
	Category       string   `json:"category"`
	Description    string   `json:"description"`
	DefaultVersion string   `json:"defaultVersion"`
	LatestVersion  string   `json:"latestVersion"`
	Versions       []string `json:"versions"`
	Service        string   `json:"service"`
	Website        string   `json:"website"`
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
	{ID: "nginx", Name: "Nginx", Icon: "web", Category: "Web 服务", Description: "高性能 Web 服务器与反向代理。", DefaultVersion: "system", Versions: []string{"system", "1.31", "1.30", "1.28", "1.26", "1.24"}, Service: "nginx", Website: "https://nginx.org/"},
	{ID: "tomcat", Name: "Apache Tomcat", Icon: "web", Category: "Web 服务", Description: "Jakarta Servlet、JSP 与 WebSocket 容器。", DefaultVersion: "system", Versions: []string{"system", "11.0", "10.1", "9.0", "8.5"}, Service: "tomcat", Website: "https://tomcat.apache.org/"},
	{ID: "mysql", Name: "MySQL", Icon: "database", Category: "数据库", Description: "主流开源关系型数据库。", DefaultVersion: "system", Versions: []string{"system", "9.7", "9.6", "9.5", "8.4", "8.0", "5.7"}, Service: "mysql", Website: "https://www.mysql.com/"},
	{ID: "postgresql", Name: "PostgreSQL", Icon: "database", Category: "数据库", Description: "功能完整的开源对象关系型数据库。", DefaultVersion: "system", Versions: []string{"system", "18", "17", "16", "15", "14"}, Service: "postgresql", Website: "https://www.postgresql.org/"},
	{ID: "mongodb", Name: "MongoDB", Icon: "database", Category: "数据库", Description: "面向文档的分布式数据库。", DefaultVersion: "system", Versions: []string{"system", "8.3", "8.2", "8.0", "7.0", "6.0"}, Service: "mongod", Website: "https://www.mongodb.com/"},
	{ID: "redis", Name: "Redis", Icon: "cache", Category: "缓存", Description: "高性能内存数据存储、缓存与消息代理。", DefaultVersion: "system", Versions: []string{"system", "8.8", "8.6", "8.4", "8.2", "8.0", "7.4", "7.2", "6.2"}, Service: "redis", Website: "https://redis.io/"},
	{ID: "memcached", Name: "Memcached", Icon: "cache", Category: "缓存", Description: "轻量级分布式内存对象缓存。", DefaultVersion: "system", Versions: []string{"system", "1.6", "1.5", "1.4"}, Service: "memcached", Website: "https://memcached.org/"},
	{ID: "rabbitmq", Name: "RabbitMQ", Icon: "queue", Category: "消息与中间件", Description: "支持 AMQP 的开源消息队列。", DefaultVersion: "system", Versions: []string{"system", "4.3", "4.2", "4.1", "4.0", "3.13"}, Service: "rabbitmq-server", Website: "https://www.rabbitmq.com/"},
	{ID: "kafka", Name: "Apache Kafka", Icon: "queue", Category: "消息与中间件", Description: "分布式事件流平台。", DefaultVersion: "system", Versions: []string{"system", "4.3", "4.2", "4.1", "4.0", "3.9"}, Website: "https://kafka.apache.org/"},
	{ID: "zookeeper", Name: "Apache ZooKeeper", Icon: "queue", Category: "消息与中间件", Description: "分布式协调与配置服务。", DefaultVersion: "system", Versions: []string{"system", "3.9", "3.8", "3.7"}, Website: "https://zookeeper.apache.org/"},
	{ID: "elasticsearch", Name: "Elasticsearch", Icon: "search", Category: "搜索与分析", Description: "分布式搜索与分析引擎。", DefaultVersion: "system", Versions: []string{"system", "9.5", "9.4", "9.0", "8.17", "7.17"}, Service: "elasticsearch", Website: "https://www.elastic.co/elasticsearch"},
	{ID: "docker", Name: "Docker Engine", Icon: "container", Category: "基础工具", Description: "容器运行时与构建工具。", DefaultVersion: "system", Versions: []string{"system", "28", "27", "26", "25", "24"}, Service: "docker", Website: "https://www.docker.com/"},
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

func GetSoftware(id string) (Software, bool) {
	for _, item := range catalog {
		if item.ID == strings.TrimSpace(id) {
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
