package appcenter

import (
	"context"
	"sort"
	"strings"
)

// TemplateRepository is the read-only seam consumed by the Application
// Center. Official templates are immutable and are supplied by this registry.
type TemplateRepository interface {
	List(context.Context, string, string) ([]AppTemplate, error)
	Get(context.Context, string) (AppTemplate, error)
}

type officialTemplateRepository struct {
	items map[string]AppTemplate
}

// NewOfficialTemplateRepository returns the trusted, built-in V8 application catalog.
func NewOfficialTemplateRepository() TemplateRepository {
	items := []AppTemplate{nginxTemplate(), redisTemplate(), postgresTemplate()}
	result := make(map[string]AppTemplate, len(items))
	for _, item := range items {
		if err := item.Validate(); err != nil {
			panic("invalid built-in application template: " + item.ID)
		}
		result[item.ID] = cloneTemplate(item)
	}
	return &officialTemplateRepository{items: result}
}

func (r *officialTemplateRepository) List(_ context.Context, query, category string) ([]AppTemplate, error) {
	query, category = strings.ToLower(strings.TrimSpace(query)), strings.ToLower(strings.TrimSpace(category))
	result := make([]AppTemplate, 0, len(r.items))
	for _, item := range r.items {
		text := strings.ToLower(strings.Join([]string{item.ID, item.Slug, item.Name, item.Description, item.Publisher}, " "))
		if query != "" && !strings.Contains(text, query) {
			continue
		}
		if category != "" && strings.ToLower(item.Category) != category {
			continue
		}
		result = append(result, cloneTemplate(item))
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Name < result[j].Name })
	return result, nil
}

func (r *officialTemplateRepository) Get(_ context.Context, id string) (AppTemplate, error) {
	item, ok := r.items[strings.ToLower(strings.TrimSpace(id))]
	if !ok {
		return AppTemplate{}, ErrTemplateNotFound
	}
	return cloneTemplate(item), nil
}

func nginxTemplate() AppTemplate {
	return AppTemplate{
		ID: "nginx", Slug: "nginx", Name: "Nginx", Description: "高性能 Web 服务器与反向代理。", Category: "web", Icon: "nginx", Publisher: "Nginx, Inc.", Official: true,
		RuntimeType: "docker-compose", Architecture: []string{"amd64", "arm64"}, SupportedOS: []string{"ubuntu", "debian", "centos"}, RequiredCapabilities: []string{"docker_management", "docker_compose"},
		MinimumResources: ResourceRequirements{CPU: "1 core", Memory: "256 MiB", Disk: "512 MiB"},
		Ports:            []PortSpec{{Name: "http", Protocol: "tcp", ContainerPort: 80, DefaultPort: 8080, Mutable: true, Description: "HTTP 服务端口"}},
		Volumes:          []VolumeSpec{{Name: "html", ContainerPath: "/usr/share/nginx/html", DefaultPath: "/opt/server-panel/apps/nginx/html", AllowedRoots: []string{"/opt/server-panel/apps"}, Persistent: true, Mutable: true, BrokerProjectSource: "files"}},
		HealthCheck:      HealthCheckSpec{Type: "http", Path: "/", Port: 80, Service: "nginx", Interval: 30},
		BackupSpec:       BackupSpec{IncludeCompose: true, IncludeConfiguration: true, VolumeNames: []string{"html"}, RequiresQuiesce: true},
		Versions:         []AppTemplateVersion{{Version: "1.27.1", ReleaseNotes: "稳定版 Nginx 镜像。", DeploymentID: "app-nginx"}},
		Deployment:       DeploymentSpec{ManifestID: "app-nginx", ComposeFile: "deployments/app-nginx/compose.yaml", Labels: map[string]string{"com.serverpanel.managed-by": "server-panel", "com.serverpanel.template-id": "nginx", "com.serverpanel.template-version": "1.27.1"}, ProjectPrefix: "panel-nginx"},
		UpgradePolicy:    "backup-before-upgrade", UninstallPolicy: "retain-data-by-default",
	}
}

func redisTemplate() AppTemplate {
	return AppTemplate{
		ID: "redis", Slug: "redis", Name: "Redis", Description: "高性能内存数据结构服务器，支持持久化。", Category: "cache", Icon: "redis", Publisher: "Redis Ltd.", Official: true,
		RuntimeType: "docker-compose", Architecture: []string{"amd64", "arm64"}, SupportedOS: []string{"ubuntu", "debian", "centos"}, RequiredCapabilities: []string{"docker_management", "docker_compose"},
		MinimumResources: ResourceRequirements{CPU: "1 core", Memory: "512 MiB", Disk: "1 GiB"},
		Ports:            []PortSpec{{Name: "redis", Protocol: "tcp", ContainerPort: 6379, DefaultPort: 16379, Mutable: true, Description: "Redis 服务端口"}},
		Volumes:          []VolumeSpec{{Name: "data", ContainerPath: "/data", DefaultPath: "/opt/server-panel/apps/redis/data", AllowedRoots: []string{"/opt/server-panel/apps"}, Persistent: true, Mutable: true}},
		Secrets:          []ConfigField{{Key: "password", Label: "Redis 密码", Description: "连接 Redis 时使用的密码。", Type: "password", Required: true, Mutable: true}},
		HealthCheck:      HealthCheckSpec{Type: "tcp", Port: 6379, Service: "redis", Interval: 30},
		BackupSpec:       BackupSpec{IncludeCompose: true, IncludeConfiguration: true, VolumeNames: []string{"data"}, RequiresQuiesce: true},
		Versions:         []AppTemplateVersion{{Version: "7.4", ReleaseNotes: "稳定版 Redis 镜像。", DeploymentID: "app-redis"}},
		Deployment:       DeploymentSpec{ManifestID: "app-redis", ComposeFile: "deployments/app-redis/compose.yaml", Labels: map[string]string{"com.serverpanel.managed-by": "server-panel", "com.serverpanel.template-id": "redis", "com.serverpanel.template-version": "7.4"}, ProjectPrefix: "panel-redis"},
		UpgradePolicy:    "backup-before-upgrade", UninstallPolicy: "retain-data-by-default",
	}
}

func postgresTemplate() AppTemplate {
	return AppTemplate{
		ID: "postgresql", Slug: "postgresql", Name: "PostgreSQL", Description: "可靠的开源关系型数据库。", Category: "database", Icon: "postgresql", Publisher: "PostgreSQL Global Development Group", Official: true,
		RuntimeType: "docker-compose", Architecture: []string{"amd64", "arm64"}, SupportedOS: []string{"ubuntu", "debian", "centos"}, RequiredCapabilities: []string{"docker_management", "docker_compose"},
		MinimumResources: ResourceRequirements{CPU: "1 core", Memory: "1 GiB", Disk: "2 GiB"},
		Ports:            []PortSpec{{Name: "postgres", Protocol: "tcp", ContainerPort: 5432, DefaultPort: 15432, Mutable: true, Description: "PostgreSQL 服务端口"}},
		Volumes:          []VolumeSpec{{Name: "data", ContainerPath: "/var/lib/postgresql/data", DefaultPath: "/opt/server-panel/apps/postgresql/data", AllowedRoots: []string{"/opt/server-panel/apps"}, Persistent: true, Mutable: true}},
		Variables:        []ConfigField{{Key: "database", Label: "数据库名", Description: "初始化数据库名称。", Type: "string", Required: true, Mutable: true, Default: "app"}, {Key: "user", Label: "数据库用户", Description: "初始化数据库用户。", Type: "string", Required: true, Mutable: true, Default: "app"}},
		Secrets:          []ConfigField{{Key: "password", Label: "数据库密码", Description: "数据库初始密码。", Type: "password", Required: true, Mutable: true}},
		HealthCheck:      HealthCheckSpec{Type: "tcp", Port: 5432, Service: "postgres", Interval: 30},
		BackupSpec:       BackupSpec{IncludeCompose: true, IncludeConfiguration: true, VolumeNames: []string{"data"}, RequiresQuiesce: true},
		Versions:         []AppTemplateVersion{{Version: "16", ReleaseNotes: "稳定版 PostgreSQL 镜像。", DeploymentID: "app-postgresql"}},
		Deployment:       DeploymentSpec{ManifestID: "app-postgresql", ComposeFile: "deployments/app-postgresql/compose.yaml", Labels: map[string]string{"com.serverpanel.managed-by": "server-panel", "com.serverpanel.template-id": "postgresql", "com.serverpanel.template-version": "16"}, ProjectPrefix: "panel-postgresql"},
		UpgradePolicy:    "backup-before-upgrade", UninstallPolicy: "retain-data-by-default",
	}
}
