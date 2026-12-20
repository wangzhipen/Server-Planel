package market

import "strings"

// Docker apps run as a Compose project "sp-<app>" from
// AppsRoot/<app>/<tag> with their data under DataRoot/<app>/<tag>. The
// Compose file reads every host-specific value from .env:
//
//	SP_HUB / SP_GHCR  registry prefix (a mirror when Docker Hub is blocked)
//	SP_PORT1..        host ports, the first free one from each default
//	SP_PW1..          generated passwords, kept across reinstalls
//	SP_DATA, SP_TZ    data directory and time zone
type composePort struct {
	Default int
	Zh, En  string
	// Web ports are probed over HTTP and shown as links.
	Web bool
}

type composeSpec struct {
	YAML    string
	Ports   []composePort
	Secrets int
	// Owners: data subdirectory -> uid:gid the image runs as.
	Owners map[string]string
	// Prepare runs before the project starts (sysctl and the like); After
	// runs once it is healthy (copying an initial password into the
	// credentials file).
	Prepare, After string
	// Creds are the lines of credentials.txt; $SP_* are expanded.
	Creds []string
	// Path is appended to the web URL.
	Path string
	Wait int
}

type dockerApp struct {
	id, name, tag, tags, zh, en, site string
	mem, disk                         int
	images                            []string
	arch                              []string
	spec                              composeSpec
	notesZh, notesEn                  []string
	avx                               bool
}

func (d dockerApp) entry() Entry {
	ports := make([]int, 0, len(d.spec.Ports))
	for _, p := range d.spec.Ports {
		ports = append(ports, p.Default)
	}
	arch := d.arch
	if len(arch) == 0 {
		arch = amdArm
	}
	disk := d.disk
	if disk == 0 {
		disk = 1024
	}
	spec := d.spec
	return Entry{
		ID: d.id, Name: d.name, Category: "docker", Kind: KindCompose, Summary: d.zh, SummaryEn: d.en, Website: d.site,
		Lines: []Line{{ID: d.tag, Fallback: []string{d.tag}}}, Ports: ports, Tags: strings.Fields(d.tags),
		Req: Req{Arch: arch, MinMemoryMB: d.mem, MinDiskMB: disk, AVX: d.avx}, Verified: "image digest", Images: d.images,
		NotesZh: d.notesZh, NotesEn: d.notesEn, Since: ProbeVersion,
		Web: len(spec.Ports) > 0 && spec.Ports[0].Web, URLPath: spec.Path,
		recipe: recipe{compose: &spec, Wait: spec.Wait},
	}
}

// Docker app sub-categories (Entry.Tags[0]).
var DockerGroups = []Category{
	{"site", "建站与博客", "Websites"},
	{"db", "数据库与中间件", "Databases & middleware"},
	{"dev", "开发与运维", "Dev & ops"},
	{"monitor", "监控与可视化", "Monitoring"},
	{"tool", "效率工具", "Productivity"},
	{"ai", "AI 应用", "AI"},
	{"media", "文件与媒体", "Files & media"},
}

const tz = "      TZ: ${SP_TZ}\n"

var dockerApps = []dockerApp{
	// ------------------------------------------------------------ websites
	{id: "wordpress", name: "WordPress", tag: "6", tags: "site", mem: 1024, site: "https://wordpress.org/",
		zh: "全球最流行的建站与博客系统，自带 MySQL 数据库，打开网址按向导完成安装。", en: "The most popular CMS and blog, with its own MySQL database; finish setup in the browser.",
		images: []string{"wordpress:6-apache", "mysql:8.4"},
		spec: composeSpec{Ports: []composePort{{8080, "网站", "Website", true}}, Secrets: 1, Wait: 240, YAML: `services:
  db:
    image: ${SP_HUB}library/mysql:8.4
    restart: unless-stopped
    environment:
      MYSQL_ROOT_PASSWORD: ${SP_PW1}
      MYSQL_DATABASE: wordpress
` + tz + `    volumes:
      - ${SP_DATA}/mysql:/var/lib/mysql
  wordpress:
    image: ${SP_HUB}library/wordpress:6-apache
    restart: unless-stopped
    depends_on: [db]
    ports:
      - "${SP_PORT1}:80"
    environment:
      WORDPRESS_DB_HOST: db
      WORDPRESS_DB_USER: root
      WORDPRESS_DB_PASSWORD: ${SP_PW1}
      WORDPRESS_DB_NAME: wordpress
` + tz + `    volumes:
      - ${SP_DATA}/html:/var/www/html
`, Creds: []string{"MySQL root 密码 / password: ${SP_PW1}"}},
		notesZh: []string{"打开访问地址，选择语言并创建管理员账号即可开始写作。", "绑定域名：在「网站」模块添加站点并反向代理到这个端口。"},
		notesEn: []string{"Open the URL, pick a language and create the admin account.", "To use a domain, add a site in Websites and proxy it to this port."}},
	{id: "halo", name: "Halo", tag: "2.20", tags: "site", mem: 1024, site: "https://www.halo.run/",
		zh: "国产开源建站工具，主题与插件丰富，适合个人博客和企业官网。", en: "Open-source website builder from China with themes and plugins.",
		images: []string{"halohub/halo:2.20"},
		spec: composeSpec{Ports: []composePort{{8090, "网站", "Website", true}}, Wait: 240, YAML: `services:
  halo:
    image: ${SP_HUB}halohub/halo:2.20
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:8090"
    environment:
` + tz + `    volumes:
      - ${SP_DATA}/halo:/root/.halo2
`, Path: "/console"},
		notesZh: []string{"首次访问 /console 创建管理员账号。"}, notesEn: []string{"Open /console to create the admin account."}},
	{id: "nextcloud", name: "Nextcloud", tag: "30", tags: "site media", mem: 1024, disk: 2048, site: "https://nextcloud.com/",
		zh: "私有网盘与协作平台（文件同步、日历、通讯录、在线文档）。", en: "Private cloud drive and collaboration (files, calendar, contacts, office).",
		images: []string{"nextcloud:30-apache"},
		spec: composeSpec{Ports: []composePort{{8081, "网页", "Web", true}}, Wait: 240, YAML: `services:
  nextcloud:
    image: ${SP_HUB}library/nextcloud:30-apache
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:80"
    environment:
` + tz + `    volumes:
      - ${SP_DATA}/html:/var/www/html
`},
		notesZh: []string{"首次访问时创建管理员账号，数据库可直接选 SQLite（个人使用足够）。"}, notesEn: []string{"Create the admin account on first visit; SQLite is fine for personal use."}},
	{id: "wikijs", name: "Wiki.js", tag: "2", tags: "site tool", mem: 512, site: "https://js.wiki/",
		zh: "现代化的知识库 / Wiki 系统，Markdown 编辑，内置 SQLite。", en: "Modern wiki with Markdown editing and built-in SQLite.",
		images: []string{"requarks/wiki:2"},
		spec: composeSpec{Ports: []composePort{{3002, "网页", "Web", true}}, Owners: map[string]string{"db": "1000:1000"}, Wait: 180, YAML: `services:
  wiki:
    image: ${SP_HUB}requarks/wiki:2
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:3000"
    environment:
      DB_TYPE: sqlite
      DB_FILEPATH: /wiki/db/wiki.sqlite
` + tz + `    volumes:
      - ${SP_DATA}/db:/wiki/db
`},
		notesZh: []string{"首次访问创建管理员账号。"}, notesEn: []string{"Create the admin account on first visit."}},
	{id: "nginx-proxy-manager", name: "Nginx Proxy Manager", tag: "2", tags: "site dev", mem: 512, site: "https://nginxproxymanager.com/",
		zh: "图形化的反向代理与免费 SSL 证书管理（Let's Encrypt）。", en: "Reverse proxy with a web UI and free Let's Encrypt certificates.",
		images: []string{"jc21/nginx-proxy-manager:2"},
		spec: composeSpec{Ports: []composePort{{81, "管理后台", "Admin", true}, {80, "HTTP 入口", "HTTP", false}, {443, "HTTPS 入口", "HTTPS", false}}, Wait: 240, YAML: `services:
  npm:
    image: ${SP_HUB}jc21/nginx-proxy-manager:2
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:81"
      - "${SP_PORT2}:80"
      - "${SP_PORT3}:443"
    environment:
` + tz + `    volumes:
      - ${SP_DATA}/data:/data
      - ${SP_DATA}/letsencrypt:/etc/letsencrypt
`, Creds: []string{"初始账号 / initial login: admin@example.com / changeme（首次登录后会要求修改）"}},
		notesZh: []string{"80/443 已被占用时会改用其他端口，此时它不能直接作为网站入口，需要先停用占用 80/443 的服务。"},
		notesEn: []string{"If 80/443 are taken other ports are used, and it cannot be the site entry until those are freed."}},
	// ----------------------------------------------------- databases & mq
	{id: "mysql-docker", name: "MySQL (Docker)", tag: "8.4", tags: "db", mem: 1024, disk: 2048, site: "https://www.mysql.com/",
		zh: "容器版 MySQL 8.4 LTS，root 随机密码，数据保存在宿主机目录。", en: "MySQL 8.4 LTS in a container with a random root password.",
		images: []string{"mysql:8.4"},
		spec: composeSpec{Ports: []composePort{{3306, "MySQL", "MySQL", false}}, Secrets: 1, Wait: 180, YAML: `services:
  mysql:
    image: ${SP_HUB}library/mysql:8.4
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:3306"
    environment:
      MYSQL_ROOT_PASSWORD: ${SP_PW1}
` + tz + `    volumes:
      - ${SP_DATA}/mysql:/var/lib/mysql
`, Creds: []string{"用户 / user: root", "密码 / password: ${SP_PW1}", "连接 / connect: mysql -h 127.0.0.1 -P ${SP_PORT1} -uroot -p"}},
		notesZh: []string{"端口对公网开放时请在云安全组中限制来源 IP。"}, notesEn: []string{"Restrict the source IPs in your cloud security group if the port is public."}},
	{id: "mariadb-docker", name: "MariaDB (Docker)", tag: "11.4", tags: "db", mem: 512, disk: 2048, site: "https://mariadb.org/",
		zh: "容器版 MariaDB 11.4 LTS，兼容 MySQL。", en: "MariaDB 11.4 LTS in a container, MySQL compatible.",
		images: []string{"mariadb:11.4"},
		spec: composeSpec{Ports: []composePort{{3307, "MariaDB", "MariaDB", false}}, Secrets: 1, Wait: 180, YAML: `services:
  mariadb:
    image: ${SP_HUB}library/mariadb:11.4
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:3306"
    environment:
      MARIADB_ROOT_PASSWORD: ${SP_PW1}
` + tz + `    volumes:
      - ${SP_DATA}/mysql:/var/lib/mysql
`, Creds: []string{"用户 / user: root", "密码 / password: ${SP_PW1}"}}},
	{id: "postgres-docker", name: "PostgreSQL (Docker)", tag: "16", tags: "db", mem: 512, disk: 2048, site: "https://www.postgresql.org/",
		zh: "容器版 PostgreSQL 16，postgres 用户随机密码。", en: "PostgreSQL 16 in a container with a random password.",
		images: []string{"postgres:16"},
		spec: composeSpec{Ports: []composePort{{5433, "PostgreSQL", "PostgreSQL", false}}, Secrets: 1, Wait: 180, YAML: `services:
  postgres:
    image: ${SP_HUB}library/postgres:16
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:5432"
    environment:
      POSTGRES_PASSWORD: ${SP_PW1}
` + tz + `    volumes:
      - ${SP_DATA}/pgdata:/var/lib/postgresql/data
`, Creds: []string{"用户 / user: postgres", "密码 / password: ${SP_PW1}", "连接 / connect: psql -h 127.0.0.1 -p ${SP_PORT1} -U postgres"}}},
	{id: "redis-docker", name: "Redis (Docker)", tag: "7.4", tags: "db", mem: 256, site: "https://redis.io/",
		zh: "容器版 Redis 7.4，开启持久化和密码认证。", en: "Redis 7.4 in a container with persistence and a password.",
		images: []string{"redis:7.4"},
		spec: composeSpec{Ports: []composePort{{6380, "Redis", "Redis", false}}, Secrets: 1, Wait: 90, YAML: `services:
  redis:
    image: ${SP_HUB}library/redis:7.4
    restart: unless-stopped
    command: ["redis-server", "--appendonly", "yes", "--requirepass", "${SP_PW1}"]
    ports:
      - "${SP_PORT1}:6379"
    volumes:
      - ${SP_DATA}/data:/data
`, Creds: []string{"密码 / password: ${SP_PW1}", "连接 / connect: redis-cli -p ${SP_PORT1} -a <password>"}}},
	{id: "mongo-docker", name: "MongoDB (Docker)", tag: "7", tags: "db", mem: 1024, disk: 2048, avx: true, site: "https://www.mongodb.com/",
		zh: "容器版 MongoDB 7，root 用户随机密码（需要 CPU 支持 AVX 指令集）。", en: "MongoDB 7 in a container with a random root password (needs AVX).",
		images: []string{"mongo:7"},
		spec: composeSpec{Ports: []composePort{{27018, "MongoDB", "MongoDB", false}}, Secrets: 1, Wait: 180, YAML: `services:
  mongo:
    image: ${SP_HUB}library/mongo:7
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:27017"
    environment:
      MONGO_INITDB_ROOT_USERNAME: root
      MONGO_INITDB_ROOT_PASSWORD: ${SP_PW1}
` + tz + `    volumes:
      - ${SP_DATA}/db:/data/db
`, Creds: []string{"用户 / user: root", "密码 / password: ${SP_PW1}", "连接 / connect: mongodb://root:<password>@127.0.0.1:${SP_PORT1}/"}}},
	{id: "rabbitmq-docker", name: "RabbitMQ (Docker)", tag: "3.13", tags: "db", mem: 512, site: "https://www.rabbitmq.com/",
		zh: "容器版 RabbitMQ 3.13，带网页管理后台。", en: "RabbitMQ 3.13 in a container with the management UI.",
		images: []string{"rabbitmq:3.13-management"},
		spec: composeSpec{Ports: []composePort{{15672, "管理后台", "Management UI", true}, {5672, "AMQP", "AMQP", false}}, Secrets: 1, Wait: 180, YAML: `services:
  rabbitmq:
    image: ${SP_HUB}library/rabbitmq:3.13-management
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:15672"
      - "${SP_PORT2}:5672"
    environment:
      RABBITMQ_DEFAULT_USER: admin
      RABBITMQ_DEFAULT_PASS: ${SP_PW1}
` + tz + `    volumes:
      - ${SP_DATA}/data:/var/lib/rabbitmq
`, Creds: []string{"用户 / user: admin", "密码 / password: ${SP_PW1}"}}},
	{id: "kafka-docker", name: "Kafka (Docker)", tag: "3.9.0", tags: "db", mem: 1024, site: "https://kafka.apache.org/",
		zh: "Apache Kafka 单节点（KRaft 模式，无需 ZooKeeper）。", en: "Single-node Apache Kafka in KRaft mode (no ZooKeeper).",
		images: []string{"apache/kafka:3.9.0"},
		spec: composeSpec{Ports: []composePort{{9092, "Kafka", "Kafka", false}}, Wait: 180, YAML: `services:
  kafka:
    image: ${SP_HUB}apache/kafka:3.9.0
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:9092"
`},
		notesZh: []string{"默认只适合本机访问（advertised listener 为 localhost），跨主机使用需修改监听配置。"}, notesEn: []string{"Advertises localhost; change the listeners for remote clients."}},
	{id: "minio-docker", name: "MinIO (Docker)", tag: "latest", tags: "db media", mem: 512, disk: 2048, site: "https://min.io/",
		zh: "兼容 S3 的对象存储，带网页控制台。", en: "S3-compatible object storage with a web console.",
		images: []string{"minio/minio:latest"},
		spec: composeSpec{Ports: []composePort{{9001, "控制台", "Console", true}, {9000, "S3 API", "S3 API", false}}, Secrets: 1, Wait: 120, YAML: `services:
  minio:
    image: ${SP_HUB}minio/minio:latest
    restart: unless-stopped
    command: ["server", "/data", "--console-address", ":9001"]
    ports:
      - "${SP_PORT1}:9001"
      - "${SP_PORT2}:9000"
    environment:
      MINIO_ROOT_USER: admin
      MINIO_ROOT_PASSWORD: ${SP_PW1}
` + tz + `    volumes:
      - ${SP_DATA}/data:/data
`, Creds: []string{"用户 / user: admin", "密码 / password: ${SP_PW1}"}}},
	{id: "memcached-docker", name: "Memcached (Docker)", tag: "1.6", tags: "db", mem: 128, site: "https://memcached.org/",
		zh: "容器版 Memcached 内存缓存。", en: "Memcached in a container.",
		images: []string{"memcached:1.6"},
		spec: composeSpec{Ports: []composePort{{11212, "Memcached", "Memcached", false}}, Wait: 60, YAML: `services:
  memcached:
    image: ${SP_HUB}library/memcached:1.6
    restart: unless-stopped
    command: ["memcached", "-m", "128"]
    ports:
      - "${SP_PORT1}:11211"
`}},
	{id: "elasticsearch-docker", name: "Elasticsearch (Docker)", tag: "8.15.3", tags: "db", mem: 2048, disk: 4096, site: "https://www.elastic.co/",
		zh: "单节点 Elasticsearch 8，开启安全认证（elastic 用户随机密码），堆内存 512 MB。", en: "Single-node Elasticsearch 8 with security on and a 512 MB heap.",
		images: []string{"elasticsearch:8.15.3"},
		spec: composeSpec{Ports: []composePort{{9200, "HTTP API", "HTTP API", false}}, Secrets: 1, Owners: map[string]string{"data": "1000:0"}, Wait: 300,
			Prepare: `cur=$(sysctl -n vm.max_map_count 2>/dev/null || echo 0); if [ "$cur" -lt 262144 ]; then sysctl -w vm.max_map_count=262144 >/dev/null && echo 'vm.max_map_count=262144' > /etc/sysctl.d/99-sp-elasticsearch.conf; info "vm.max_map_count set to 262144"; fi`,
			YAML: `services:
  elasticsearch:
    image: ${SP_HUB}library/elasticsearch:8.15.3
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:9200"
    environment:
      discovery.type: single-node
      ES_JAVA_OPTS: -Xms512m -Xmx512m
      ELASTIC_PASSWORD: ${SP_PW1}
      xpack.security.http.ssl.enabled: "false"
` + tz + `    volumes:
      - ${SP_DATA}/data:/usr/share/elasticsearch/data
`, Creds: []string{"用户 / user: elastic", "密码 / password: ${SP_PW1}", "测试 / test: curl -u elastic:<password> http://127.0.0.1:${SP_PORT1}/"}}},
	{id: "clickhouse", name: "ClickHouse", tag: "24.8", tags: "db", mem: 1024, disk: 2048, site: "https://clickhouse.com/",
		zh: "高性能列式分析数据库（OLAP）。", en: "Fast column-oriented analytics database (OLAP).",
		images: []string{"clickhouse/clickhouse-server:24.8"},
		spec: composeSpec{Ports: []composePort{{8123, "HTTP 接口", "HTTP", true}, {9004, "原生协议", "Native", false}}, Secrets: 1, Wait: 180, YAML: `services:
  clickhouse:
    image: ${SP_HUB}clickhouse/clickhouse-server:24.8
    restart: unless-stopped
    ulimits:
      nofile: {soft: 262144, hard: 262144}
    ports:
      - "${SP_PORT1}:8123"
      - "${SP_PORT2}:9000"
    environment:
      CLICKHOUSE_USER: admin
      CLICKHOUSE_PASSWORD: ${SP_PW1}
` + tz + `    volumes:
      - ${SP_DATA}/data:/var/lib/clickhouse
`, Path: "/play", Creds: []string{"用户 / user: admin", "密码 / password: ${SP_PW1}"}}},
	{id: "nacos", name: "Nacos", tag: "v2.4.3", tags: "db dev", mem: 1536, site: "https://nacos.io/",
		zh: "阿里开源的服务注册与配置中心（单机模式，开启鉴权）。", en: "Alibaba's service registry and config center (standalone, auth on).",
		images: []string{"nacos/nacos-server:v2.4.3"},
		spec: composeSpec{Ports: []composePort{{8848, "控制台", "Console", true}, {9848, "gRPC", "gRPC", false}}, Secrets: 2, Wait: 300, YAML: `services:
  nacos:
    image: ${SP_HUB}nacos/nacos-server:v2.4.3
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:8848"
      - "${SP_PORT2}:9848"
    environment:
      MODE: standalone
      NACOS_AUTH_ENABLE: "true"
      NACOS_AUTH_TOKEN: ${SP_TOKEN}
      NACOS_AUTH_IDENTITY_KEY: serverIdentity
      NACOS_AUTH_IDENTITY_VALUE: ${SP_PW2}
      JVM_XMS: 512m
      JVM_XMX: 512m
` + tz + `    volumes:
      - ${SP_DATA}/data:/home/nacos/data
`, Path: "/nacos/", Creds: []string{"初始账号 / login: nacos，首次登录时设置密码 / set the password on first login"}}},
	// ---------------------------------------------------------- dev & ops
	{id: "portainer", name: "Portainer CE", tag: "2.21.5", tags: "dev", mem: 256, site: "https://www.portainer.io/",
		zh: "图形化管理 Docker 容器、镜像、网络和数据卷。", en: "Manage Docker containers, images, networks and volumes in the browser.",
		images: []string{"portainer/portainer-ce:2.21.5"},
		spec: composeSpec{Ports: []composePort{{9000, "网页", "Web", true}}, Wait: 120, YAML: `services:
  portainer:
    image: ${SP_HUB}portainer/portainer-ce:2.21.5
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:9000"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock
      - ${SP_DATA}/data:/data
`},
		notesZh: []string{"安装后 5 分钟内打开网页创建管理员，超时需在已安装列表里重启它。"}, notesEn: []string{"Create the admin within 5 minutes of install, or restart it."}},
	{id: "gitea-docker", name: "Gitea (Docker)", tag: "1.22", tags: "dev", mem: 512, site: "https://about.gitea.com/",
		zh: "轻量自建 Git 代码托管（类似 GitHub），内置 SQLite。", en: "Lightweight self-hosted Git service with built-in SQLite.",
		images: []string{"gitea/gitea:1.22"},
		spec: composeSpec{Ports: []composePort{{3001, "网页", "Web", true}, {2222, "Git SSH", "Git SSH", false}}, Wait: 180, YAML: `services:
  gitea:
    image: ${SP_HUB}gitea/gitea:1.22
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:3000"
      - "${SP_PORT2}:22"
    environment:
      USER_UID: "1000"
      USER_GID: "1000"
` + tz + `    volumes:
      - ${SP_DATA}/data:/data
`},
		notesZh: []string{"首次访问完成安装向导，数据库选 SQLite3 即可；SSH 克隆端口见下方。"}, notesEn: []string{"Finish the setup wizard (SQLite3 is fine); the SSH clone port is below."}},
	{id: "gitlab", name: "GitLab CE", tag: "17.5.2-ce.0", tags: "dev", mem: 4096, disk: 10240, site: "https://about.gitlab.com/",
		zh: "完整的代码托管与 CI/CD 平台（资源占用大，建议 4 GB 以上内存）。", en: "Full code hosting and CI/CD platform (needs 4 GB+ memory).",
		images: []string{"gitlab/gitlab-ce:17.5.2-ce.0"},
		spec: composeSpec{Ports: []composePort{{8929, "网页", "Web", true}, {2224, "Git SSH", "Git SSH", false}}, Wait: 900, YAML: `services:
  gitlab:
    image: ${SP_HUB}gitlab/gitlab-ce:17.5.2-ce.0
    restart: unless-stopped
    shm_size: 256m
    ports:
      - "${SP_PORT1}:80"
      - "${SP_PORT2}:22"
    environment:
` + tz + `    volumes:
      - ${SP_DATA}/config:/etc/gitlab
      - ${SP_DATA}/logs:/var/log/gitlab
      - ${SP_DATA}/data:/var/opt/gitlab
`, After: `i=0; while [ $i -lt 120 ] && [ ! -s "$SP_DATA/config/initial_root_password" ]; do sleep 5; i=$((i+5)); done
P=$(sed -n 's/^Password: //p' "$SP_DATA/config/initial_root_password" 2>/dev/null); [ -n "$P" ] && cred "root 初始密码 / initial root password: $P"`,
			Creds: []string{"用户 / user: root"}},
		notesZh: []string{"首次启动需要 3~5 分钟初始化，期间网页可能显示 502。"}, notesEn: []string{"The first start takes 3-5 minutes; expect 502 meanwhile."}},
	{id: "jenkins-docker", name: "Jenkins (Docker)", tag: "lts-jdk17", tags: "dev", mem: 1024, disk: 2048, site: "https://www.jenkins.io/",
		zh: "经典的持续集成 / 持续部署（CI/CD）服务器。", en: "The classic CI/CD automation server.",
		images: []string{"jenkins/jenkins:lts-jdk17"},
		spec: composeSpec{Ports: []composePort{{8082, "网页", "Web", true}, {50000, "Agent 端口", "Agent port", false}}, Owners: map[string]string{"home": "1000:1000"}, Wait: 300, YAML: `services:
  jenkins:
    image: ${SP_HUB}jenkins/jenkins:lts-jdk17
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:8080"
      - "${SP_PORT2}:50000"
    environment:
` + tz + `    volumes:
      - ${SP_DATA}/home:/var/jenkins_home
`, After: `i=0; while [ $i -lt 120 ] && [ ! -s "$SP_DATA/home/secrets/initialAdminPassword" ]; do sleep 3; i=$((i+3)); done
P=$(cat "$SP_DATA/home/secrets/initialAdminPassword" 2>/dev/null); [ -n "$P" ] && cred "解锁密码 / unlock password: $P"`},
		notesZh: []string{"首次访问用凭据文件里的解锁密码解锁，然后安装推荐插件。"}, notesEn: []string{"Unlock with the password in the credentials file, then install the suggested plugins."}},
	{id: "registry", name: "Docker Registry", tag: "2", tags: "dev", mem: 128, disk: 2048, site: "https://distribution.github.io/distribution/",
		zh: "私有 Docker 镜像仓库。", en: "Private Docker image registry.",
		images: []string{"registry:2"},
		spec: composeSpec{Ports: []composePort{{5000, "仓库 API", "Registry API", false}}, Wait: 60, YAML: `services:
  registry:
    image: ${SP_HUB}library/registry:2
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:5000"
    volumes:
      - ${SP_DATA}/data:/var/lib/registry
`},
		notesZh: []string{"没有 HTTPS 时，客户端需要把地址加入 Docker 的 insecure-registries。"}, notesEn: []string{"Without HTTPS, add it to the clients' insecure-registries."}},
	{id: "nexus3", name: "Nexus Repository", tag: "3.73.0", tags: "dev", mem: 2048, disk: 4096, site: "https://www.sonatype.com/products/sonatype-nexus-repository",
		zh: "Maven / npm / Docker 等制品私服。", en: "Artifact repository for Maven, npm, Docker and more.",
		images: []string{"sonatype/nexus3:3.73.0"},
		spec: composeSpec{Ports: []composePort{{8083, "网页", "Web", true}}, Owners: map[string]string{"data": "200:200"}, Wait: 600, YAML: `services:
  nexus:
    image: ${SP_HUB}sonatype/nexus3:3.73.0
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:8081"
    environment:
      INSTALL4J_ADD_VM_PARAMS: -Xms512m -Xmx1024m -XX:MaxDirectMemorySize=1024m
    volumes:
      - ${SP_DATA}/data:/nexus-data
`, After: `i=0; while [ $i -lt 180 ] && [ ! -s "$SP_DATA/data/admin.password" ]; do sleep 5; i=$((i+5)); done
P=$(cat "$SP_DATA/data/admin.password" 2>/dev/null); [ -n "$P" ] && cred "admin 初始密码 / initial admin password: $P"`, Creds: []string{"用户 / user: admin"}}},
	{id: "code-server", name: "code-server", tag: "4.96.2", tags: "dev", mem: 1024, site: "https://coder.com/",
		zh: "浏览器里的 VS Code，随时随地写代码。", en: "VS Code in the browser.",
		images: []string{"codercom/code-server:4.96.2"},
		spec: composeSpec{Ports: []composePort{{8443, "网页", "Web", true}}, Secrets: 1, Owners: map[string]string{"home": "1000:1000"}, Wait: 120, YAML: `services:
  code:
    image: ${SP_HUB}codercom/code-server:4.96.2
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:8080"
    environment:
      PASSWORD: ${SP_PW1}
` + tz + `    volumes:
      - ${SP_DATA}/home:/home/coder
`, Creds: []string{"登录密码 / password: ${SP_PW1}"}}},
	// --------------------------------------------------------- monitoring
	{id: "uptime-kuma", name: "Uptime Kuma", tag: "1", tags: "monitor", mem: 256, site: "https://uptime.kuma.pet/",
		zh: "好看又好用的网站 / 端口可用性监控，支持多种告警通知。", en: "Beautiful uptime monitoring for sites and ports with many notifiers.",
		images: []string{"louislam/uptime-kuma:1"},
		spec: composeSpec{Ports: []composePort{{3003, "网页", "Web", true}}, Wait: 120, YAML: `services:
  kuma:
    image: ${SP_HUB}louislam/uptime-kuma:1
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:3001"
    environment:
` + tz + `    volumes:
      - ${SP_DATA}/data:/app/data
`},
		notesZh: []string{"首次访问创建管理员账号。"}, notesEn: []string{"Create the admin account on first visit."}},
	{id: "grafana-docker", name: "Grafana (Docker)", tag: "11.3.0", tags: "monitor", mem: 256, site: "https://grafana.com/",
		zh: "可视化仪表盘，支持 Prometheus、MySQL 等数据源。", en: "Dashboards for Prometheus, MySQL and more.",
		images: []string{"grafana/grafana:11.3.0"},
		spec: composeSpec{Ports: []composePort{{3004, "网页", "Web", true}}, Secrets: 1, Owners: map[string]string{"data": "472:0"}, Wait: 120, YAML: `services:
  grafana:
    image: ${SP_HUB}grafana/grafana:11.3.0
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:3000"
    environment:
      GF_SECURITY_ADMIN_PASSWORD: ${SP_PW1}
` + tz + `    volumes:
      - ${SP_DATA}/data:/var/lib/grafana
`, Creds: []string{"用户 / user: admin", "密码 / password: ${SP_PW1}"}}},
	{id: "prometheus-docker", name: "Prometheus (Docker)", tag: "v2.55.1", tags: "monitor", mem: 512, disk: 2048, site: "https://prometheus.io/",
		zh: "时序数据库与监控系统，保留 15 天数据。", en: "Time-series monitoring, keeping 15 days of data.",
		images: []string{"prom/prometheus:v2.55.1"},
		spec: composeSpec{Ports: []composePort{{9091, "网页", "Web", true}}, Owners: map[string]string{"data": "65534:65534"}, Wait: 120, YAML: `services:
  prometheus:
    image: ${SP_HUB}prom/prometheus:v2.55.1
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:9090"
    volumes:
      - ${SP_DATA}/data:/prometheus
`}},
	// --------------------------------------------------------------- tools
	{id: "vaultwarden", name: "Vaultwarden", tag: "1.32.7", tags: "tool", mem: 128, site: "https://github.com/dani-garcia/vaultwarden",
		zh: "轻量版 Bitwarden 密码管理器服务端，可用官方客户端连接。", en: "Lightweight Bitwarden-compatible password manager server.",
		images: []string{"vaultwarden/server:1.32.7"},
		spec: composeSpec{Ports: []composePort{{8084, "网页", "Web", true}}, Secrets: 1, Wait: 90, YAML: `services:
  vaultwarden:
    image: ${SP_HUB}vaultwarden/server:1.32.7
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:80"
    environment:
      ADMIN_TOKEN: ${SP_PW1}
` + tz + `    volumes:
      - ${SP_DATA}/data:/data
`, Creds: []string{"管理后台 /admin 令牌 / admin token: ${SP_PW1}"}},
		notesZh: []string{"浏览器要求 HTTPS 才能使用网页版：请在「网站」中绑定域名并开启 SSL 后反向代理到这个端口。"}, notesEn: []string{"The web vault needs HTTPS: bind a domain with SSL in Websites and proxy it here."}},
	{id: "memos", name: "Memos", tag: "stable", tags: "tool", mem: 128, site: "https://www.usememos.com/",
		zh: "轻量的笔记 / 备忘录服务，类似私有版的 Flomo。", en: "Lightweight self-hosted notes.",
		images: []string{"neosmemo/memos:stable"},
		spec: composeSpec{Ports: []composePort{{5230, "网页", "Web", true}}, Wait: 90, YAML: `services:
  memos:
    image: ${SP_HUB}neosmemo/memos:stable
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:5230"
    volumes:
      - ${SP_DATA}/data:/var/opt/memos
`}},
	{id: "n8n", name: "n8n", tag: "1.70.3", tags: "tool ai", mem: 512, site: "https://n8n.io/",
		zh: "可视化工作流自动化工具，可连接数百种服务和 AI 模型。", en: "Visual workflow automation connecting hundreds of services and AI models.",
		images: []string{"n8nio/n8n:1.70.3"},
		spec: composeSpec{Ports: []composePort{{5678, "网页", "Web", true}}, Owners: map[string]string{"data": "1000:1000"}, Wait: 180, YAML: `services:
  n8n:
    image: ${SP_HUB}n8nio/n8n:1.70.3
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:5678"
    environment:
      N8N_SECURE_COOKIE: "false"
      GENERIC_TIMEZONE: ${SP_TZ}
` + tz + `    volumes:
      - ${SP_DATA}/data:/home/node/.n8n
`}},
	{id: "it-tools", name: "IT Tools", tag: "latest", tags: "tool", mem: 64, site: "https://it-tools.tech/",
		zh: "开发者常用小工具合集（编码转换、加解密、生成器等）。", en: "Handy tools for developers (encoders, crypto, generators).",
		images: []string{"corentinth/it-tools:latest"},
		spec: composeSpec{Ports: []composePort{{8085, "网页", "Web", true}}, Wait: 60, YAML: `services:
  it-tools:
    image: ${SP_HUB}corentinth/it-tools:latest
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:80"
`}},
	{id: "excalidraw", name: "Excalidraw", tag: "latest", tags: "tool", mem: 64, site: "https://excalidraw.com/",
		zh: "手绘风格的在线白板，画架构图、流程图很方便。", en: "Hand-drawn style whiteboard for diagrams.",
		images: []string{"excalidraw/excalidraw:latest"},
		spec: composeSpec{Ports: []composePort{{8086, "网页", "Web", true}}, Wait: 60, YAML: `services:
  excalidraw:
    image: ${SP_HUB}excalidraw/excalidraw:latest
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:80"
`}},
	{id: "phpmyadmin", name: "phpMyAdmin", tag: "5", tags: "tool db", mem: 128, site: "https://www.phpmyadmin.net/",
		zh: "网页版 MySQL / MariaDB 管理工具，可连接任意地址的数据库。", en: "Web MySQL/MariaDB admin that connects to any server.",
		images: []string{"phpmyadmin:5"},
		spec: composeSpec{Ports: []composePort{{8087, "网页", "Web", true}}, Wait: 60, YAML: `services:
  phpmyadmin:
    image: ${SP_HUB}library/phpmyadmin:5
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:80"
    environment:
      PMA_ARBITRARY: "1"
    extra_hosts:
      - "host.docker.internal:host-gateway"
`},
		notesZh: []string{"连接本机数据库时，服务器地址填 host.docker.internal 和对应端口。"}, notesEn: []string{"For databases on this host use host.docker.internal and the port."}},
	{id: "adminer", name: "Adminer", tag: "4", tags: "tool db", mem: 64, site: "https://www.adminer.org/",
		zh: "单文件数据库管理工具，支持 MySQL、PostgreSQL、SQLite 等。", en: "Single-file database admin for MySQL, PostgreSQL, SQLite and more.",
		images: []string{"adminer:4"},
		spec: composeSpec{Ports: []composePort{{8088, "网页", "Web", true}}, Wait: 60, YAML: `services:
  adminer:
    image: ${SP_HUB}library/adminer:4
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:8080"
    extra_hosts:
      - "host.docker.internal:host-gateway"
`}},
	// ------------------------------------------------------------------ AI
	{id: "open-webui", name: "Open WebUI", tag: "main", tags: "ai", mem: 2048, disk: 6144, site: "https://openwebui.com/",
		zh: "类 ChatGPT 的网页对话界面，可连接 Ollama 或任意 OpenAI 兼容接口（镜像较大，约 4 GB）。", en: "ChatGPT-style web UI for Ollama or any OpenAI-compatible API (large image, ~4 GB).",
		images: []string{"ghcr.io/open-webui/open-webui:main"},
		spec: composeSpec{Ports: []composePort{{3005, "网页", "Web", true}}, Wait: 600, YAML: `services:
  open-webui:
    image: ${SP_GHCR}open-webui/open-webui:main
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:8080"
    environment:
      OLLAMA_BASE_URL: http://host.docker.internal:11434
      HF_ENDPOINT: https://hf-mirror.com
` + tz + `    extra_hosts:
      - "host.docker.internal:host-gateway"
    volumes:
      - ${SP_DATA}/data:/app/backend/data
`},
		notesZh: []string{"首次访问注册的第一个账号就是管理员。", "已安装 Ollama 时会自动连接本机的 11434 端口。"}, notesEn: []string{"The first account registered becomes the admin.", "Connects to Ollama on port 11434 when installed."}},
	{id: "ollama", name: "Ollama", tag: "latest", tags: "ai", mem: 4096, disk: 10240, site: "https://ollama.com/",
		zh: "本地运行开源大模型（Qwen、DeepSeek、Llama 等），纯 CPU 也能跑小模型。", en: "Run open models (Qwen, DeepSeek, Llama) locally; small ones run on CPU.",
		images: []string{"ollama/ollama:latest"},
		spec: composeSpec{Ports: []composePort{{11434, "API", "API", false}}, Wait: 120, YAML: `services:
  ollama:
    image: ${SP_HUB}ollama/ollama:latest
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:11434"
    volumes:
      - ${SP_DATA}/models:/root/.ollama
`},
		notesZh: []string{"下载模型：在终端执行 docker exec -it $(docker ps -qf name=sp-ollama) ollama pull qwen2.5:1.5b", "API 默认无鉴权，请勿对公网开放端口。"},
		notesEn: []string{"Pull a model: docker exec -it $(docker ps -qf name=sp-ollama) ollama pull qwen2.5:1.5b", "The API has no auth; keep the port private."}},
	{id: "lobe-chat", name: "LobeChat", tag: "latest", tags: "ai", mem: 512, site: "https://lobehub.com/",
		zh: "开源 AI 对话应用，支持多家大模型、插件和知识库。", en: "Open-source AI chat app with many model providers and plugins.",
		images: []string{"lobehub/lobe-chat:latest"},
		spec: composeSpec{Ports: []composePort{{3210, "网页", "Web", true}}, Secrets: 1, Wait: 120, YAML: `services:
  lobe-chat:
    image: ${SP_HUB}lobehub/lobe-chat:latest
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:3210"
    environment:
      ACCESS_CODE: ${SP_PW1}
`, Creds: []string{"访问密码 / access code: ${SP_PW1}"}},
		notesZh: []string{"在设置里填入你的模型服务 API Key 后即可对话。"}, notesEn: []string{"Add a model provider's API key in settings to start chatting."}},
	// ---------------------------------------------------------------- media
	{id: "jellyfin", name: "Jellyfin", tag: "10.10.3", tags: "media", mem: 1024, disk: 2048, site: "https://jellyfin.org/",
		zh: "开源家庭影音服务器，在浏览器和电视上看自己的影片。", en: "Open-source media server for your own films and shows.",
		images: []string{"jellyfin/jellyfin:10.10.3"},
		spec: composeSpec{Ports: []composePort{{8096, "网页", "Web", true}}, Wait: 180, YAML: `services:
  jellyfin:
    image: ${SP_HUB}jellyfin/jellyfin:10.10.3
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:8096"
    environment:
` + tz + `    volumes:
      - ${SP_DATA}/config:/config
      - ${SP_DATA}/cache:/cache
      - ${SP_DATA}/media:/media
`},
		notesZh: []string{"把影片放到数据目录下的 media 文件夹，然后在向导里添加媒体库 /media。"}, notesEn: []string{"Put media under the data directory's media folder and add /media as a library."}},
	{id: "syncthing", name: "Syncthing", tag: "1.28", tags: "media tool", mem: 256, site: "https://syncthing.net/",
		zh: "点对点文件同步，多台设备之间自动同步文件夹。", en: "Peer-to-peer folder sync between devices.",
		images: []string{"syncthing/syncthing:1.28"},
		spec: composeSpec{Ports: []composePort{{8384, "网页", "Web", true}, {22000, "同步端口", "Sync port", false}}, Owners: map[string]string{"data": "1000:1000"}, Wait: 90, YAML: `services:
  syncthing:
    image: ${SP_HUB}syncthing/syncthing:1.28
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:8384"
      - "${SP_PORT2}:22000"
    environment:
      PUID: "1000"
      PGID: "1000"
` + tz + `    volumes:
      - ${SP_DATA}/data:/var/syncthing
`},
		notesZh: []string{"打开网页后请先在「设置 → GUI」里设置登录用户名和密码。"}, notesEn: []string{"Set a GUI user and password under Settings → GUI first."}},
	// -------------------------------------------------------- popular v1.2 templates
	{id: "one-api", name: "One API", tag: "latest", tags: "ai tool", mem: 256, site: "https://github.com/songquanpeng/one-api",
		zh: "大模型接口统一分发与计费网关，兼容 OpenAI / Claude / Gemini / DeepSeek。", en: "Unified LLM API gateway and quota manager compatible with OpenAI, Claude, Gemini and DeepSeek.",
		images: []string{"justsong/one-api:latest"},
		spec: composeSpec{Ports: []composePort{{3006, "控制台", "Console", true}}, Wait: 90, YAML: `services:
  one-api:
    image: ${SP_HUB}justsong/one-api:latest
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:3000"
    environment:
` + tz + `    volumes:
      - ${SP_DATA}/data:/data
`, Creds: []string{"初始账号 / login: root", "初始密码 / password: 123456（首次登录后请立即修改 / change immediately after login）"}},
		notesZh: []string{"内置 SQLite 开箱即用；高并发场景可在环境变量里配置 SQL_DSN 连接外部 MySQL/PostgreSQL。"},
		notesEn: []string{"Uses embedded SQLite out of the box; set SQL_DSN for high-concurrency MySQL/PostgreSQL."}},
	{id: "umami", name: "Umami Analytics", tag: "postgresql-latest", tags: "monitor site", mem: 512, site: "https://umami.is/",
		zh: "轻量开源、注重隐私的网站访问统计分析（免 Cookie，自带 PostgreSQL）。", en: "Lightweight, privacy-focused open-source web analytics with bundled PostgreSQL.",
		images: []string{"ghcr.io/umami-software/umami:postgresql-latest", "postgres:16-alpine"},
		spec: composeSpec{Ports: []composePort{{3007, "网页", "Web", true}}, Secrets: 2, Wait: 180, YAML: `services:
  umami:
    image: ${SP_GHCR}umami-software/umami:postgresql-latest
    restart: unless-stopped
    depends_on:
      db: {condition: service_healthy}
    ports:
      - "${SP_PORT1}:3000"
    environment:
      DATABASE_URL: postgresql://umami:${SP_PW1}@db:5432/umami
      DATABASE_TYPE: postgresql
      APP_SECRET: ${SP_PW2}
` + tz + `  db:
    image: ${SP_HUB}postgres:16-alpine
    restart: unless-stopped
    environment:
      POSTGRES_DB: umami
      POSTGRES_USER: umami
      POSTGRES_PASSWORD: ${SP_PW1}
    volumes:
      - ${SP_DATA}/db:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U umami -d umami"]
      interval: 5s
      timeout: 5s
      retries: 12
`, Creds: []string{"初始账号 / login: admin", "初始密码 / password: umami（首次登录后请立即修改 / change immediately after login）"}}},
	{id: "metabase", name: "Metabase", tag: "latest", tags: "monitor db", mem: 1024, disk: 1024, site: "https://www.metabase.com/",
		zh: "开源 BI 数据看板与 SQL 自助分析工具，支持直连 MySQL / PostgreSQL / ClickHouse。", en: "Open-source BI dashboard and SQL analytics connecting to MySQL, PostgreSQL and ClickHouse.",
		images: []string{"metabase/metabase:latest"},
		spec: composeSpec{Ports: []composePort{{3008, "网页", "Web", true}}, Wait: 240, YAML: `services:
  metabase:
    image: ${SP_HUB}metabase/metabase:latest
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:3000"
    environment:
      MB_DB_FILE: /metabase-data/metabase.db
      JAVA_OPTS: "-Xmx768m"
` + tz + `    volumes:
      - ${SP_DATA}/data:/metabase-data
`},
		notesZh: []string{"首次启动约需 1~2 分钟初始化数据库，就绪后打开网页完成管理员注册。"},
		notesEn: []string{"First boot takes 1-2 minutes to initialize; then complete admin setup in the browser."}},
	{id: "alist", name: "AList", tag: "latest", tags: "tool media", mem: 256, site: "https://alist.nn.ci/",
		zh: "多网盘与对象存储统一文件列表，支持 WebDAV、直链与在线预览。", en: "Unified file list across cloud drives and S3 storage with WebDAV and preview.",
		images: []string{"xhofe/alist:latest"},
		spec: composeSpec{Ports: []composePort{{5244, "网页", "Web", true}}, Wait: 90, YAML: `services:
  alist:
    image: ${SP_HUB}xhofe/alist:latest
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:5244"
    environment:
      PUID: "0"
      PGID: "0"
      UMASK: "022"
` + tz + `    volumes:
      - ${SP_DATA}/data:/opt/alist/data
`},
		notesZh: []string{"安装后在容器终端执行 docker exec -it $(docker ps -qf name=sp-alist) ./alist admin random 查看初始密码。"},
		notesEn: []string{"Run docker exec -it $(docker ps -qf name=sp-alist) ./alist admin random to view the initial admin password."}},
	{id: "dozzle", name: "Dozzle", tag: "latest", tags: "monitor dev", mem: 128, site: "https://dozzle.dev/",
		zh: "超轻量 Docker 容器实时日志浏览器，极低内存占用，支持多容器搜索过滤。", en: "Ultra-lightweight real-time Docker container log viewer with live search and filtering.",
		images: []string{"amir20/dozzle:latest"},
		spec: composeSpec{Ports: []composePort{{8089, "网页", "Web", true}}, Wait: 60, YAML: `services:
  dozzle:
    image: ${SP_HUB}amir20/dozzle:latest
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:8080"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
`},
		notesZh: []string{"以只读方式挂载 docker.sock；如对外网开放建议配合反代加 Basic Auth 鉴权。"},
		notesEn: []string{"Mounts docker.sock read-only; place behind reverse proxy authentication if exposed publicly."}},
	{id: "caddy-docker", name: "Caddy", tag: "2-alpine", tags: "site dev", mem: 128, site: "https://caddyserver.com/",
		zh: "现代 Web 服务器与自动 HTTPS 反向代理，配置简洁。", en: "Modern web server and automatic HTTPS reverse proxy with simple Caddyfile syntax.",
		images: []string{"caddy:2-alpine"},
		spec: composeSpec{Ports: []composePort{{8091, "HTTP", "HTTP", true}}, Wait: 60, YAML: `services:
  caddy:
    image: ${SP_HUB}caddy:2-alpine
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:80"
    volumes:
      - ${SP_DATA}/site:/usr/share/caddy
      - ${SP_DATA}/data:/data
      - ${SP_DATA}/config:/config
`},
		notesZh: []string{"将静态文件放入数据目录的 site 文件夹即可访问；如需自定义 Caddyfile 可挂载至 /etc/caddy/Caddyfile。"},
		notesEn: []string{"Place static files in the data directory's site folder; mount /etc/caddy/Caddyfile for custom proxy rules."}},
	// -------------------------------------------------------- extended open-source apps
	{id: "valkey-docker", name: "Valkey (Docker)", tag: "8-alpine", tags: "db", mem: 256, site: "https://valkey.io/",
		zh: "Linux 基金会开源 Redis 兼容内存数据库，默认开启 AOF 持久化与访问密码。", en: "Linux Foundation open-source Redis-compatible in-memory store with AOF persistence and password auth.",
		images: []string{"valkey/valkey:8-alpine"},
		spec: composeSpec{Ports: []composePort{{6381, "Valkey", "Valkey", false}}, Secrets: 1, Wait: 90, YAML: `services:
  valkey:
    image: ${SP_HUB}valkey/valkey:8-alpine
    restart: unless-stopped
    command: ["valkey-server", "--appendonly", "yes", "--requirepass", "${SP_PW1}"]
    ports:
      - "${SP_PORT1}:6379"
    volumes:
      - ${SP_DATA}/data:/data
`, Creds: []string{"密码 / password: ${SP_PW1}", "连接 / connect: redis-cli -p ${SP_PORT1} -a <password>"}}},
	{id: "meilisearch-docker", name: "Meilisearch (Docker)", tag: "v1.13", tags: "db", mem: 512, site: "https://www.meilisearch.com/",
		zh: "毫秒级开源全文搜索引擎，支持中文分词与容错拼写检索。", en: "Lightning-fast open-source full-text search engine with typo tolerance.",
		images: []string{"getmeili/meilisearch:v1.13"},
		spec: composeSpec{Ports: []composePort{{7700, "HTTP API", "HTTP API", true}}, Secrets: 1, Wait: 120, YAML: `services:
  meilisearch:
    image: ${SP_HUB}getmeili/meilisearch:v1.13
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:7700"
    environment:
      MEILI_MASTER_KEY: ${SP_PW1}
      MEILI_ENV: production
` + tz + `    volumes:
      - ${SP_DATA}/data:/meili_data
`, Creds: []string{"Master Key: ${SP_PW1}"}}},
	{id: "loki-docker", name: "Grafana Loki", tag: "3.4.2", tags: "monitor", mem: 512, disk: 2048, site: "https://grafana.com/oss/loki/",
		zh: "云原生轻量级日志聚合系统，可无缝对接 Grafana 与 Promtail。", en: "Cloud-native lightweight log aggregation system designed for Grafana.",
		images: []string{"grafana/loki:3.4.2"},
		spec: composeSpec{Ports: []composePort{{3100, "Loki API", "Loki API", false}}, Wait: 120, YAML: `services:
  loki:
    image: ${SP_HUB}grafana/loki:3.4.2
    restart: unless-stopped
    command: -config.file=/etc/loki/local-config.yaml
    ports:
      - "${SP_PORT1}:3100"
    volumes:
      - ${SP_DATA}/data:/loki
`},
		notesZh: []string{"在 Grafana 中添加 Loki 数据源：http://127.0.0.1:端口。"},
		notesEn: []string{"Add http://127.0.0.1:<port> as a Loki data source in Grafana."}},
	{id: "jaeger", name: "Jaeger Tracing", tag: "1.64", tags: "monitor dev", mem: 512, site: "https://www.jaegertracing.io/",
		zh: "CNCF 毕业的分布式链路追踪平台（All-in-One，支持 OpenTelemetry OTLP）。", en: "CNCF distributed tracing platform (all-in-one with OpenTelemetry OTLP support).",
		images: []string{"jaegertracing/all-in-one:1.64"},
		spec: composeSpec{Ports: []composePort{{16686, "Web UI", "Web UI", true}, {4318, "OTLP HTTP", "OTLP HTTP", false}}, Wait: 90, YAML: `services:
  jaeger:
    image: ${SP_HUB}jaegertracing/all-in-one:1.64
    restart: unless-stopped
    environment:
      COLLECTOR_OTLP_ENABLED: "true"
    ports:
      - "${SP_PORT1}:16686"
      - "${SP_PORT2}:4318"
`}},
	{id: "traefik-docker", name: "Traefik (Docker)", tag: "v3.3", tags: "site dev", mem: 128, site: "https://traefik.io/",
		zh: "云原生动态反向代理与容器服务自动发现路由，带可视化仪表盘。", en: "Cloud-native reverse proxy with Docker service discovery and web dashboard.",
		images: []string{"traefik:v3.3"},
		spec: composeSpec{Ports: []composePort{{8092, "Dashboard", "Dashboard", true}, {8093, "HTTP 入口", "HTTP", false}}, Wait: 90, YAML: `services:
  traefik:
    image: ${SP_HUB}library/traefik:v3.3
    restart: unless-stopped
    command:
      - "--api.insecure=true"
      - "--providers.docker=true"
      - "--providers.docker.exposedbydefault=false"
      - "--entrypoints.web.address=:80"
    ports:
      - "${SP_PORT1}:8080"
      - "${SP_PORT2}:80"
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
`, Path: "/dashboard/"}},
	{id: "ghost", name: "Ghost", tag: "5-alpine", tags: "site", mem: 512, site: "https://ghost.org/",
		zh: "开源现代内容发布与独立博客平台，界面优雅、自带 SQLite 与会员订阅能力。", en: "Modern open-source publishing and blog platform with built-in SQLite.",
		images: []string{"ghost:5-alpine"},
		spec: composeSpec{Ports: []composePort{{2368, "博客", "Blog", true}}, Wait: 180, YAML: `services:
  ghost:
    image: ${SP_HUB}library/ghost:5-alpine
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:2368"
    environment:
      NODE_ENV: development
` + tz + `    volumes:
      - ${SP_DATA}/content:/var/lib/ghost/content
`},
		notesZh: []string{"打开 /ghost 完成站点初始化并创建管理员账号；绑定正式域名后可在 .env 中设置 url 环境变量。"},
		notesEn: []string{"Open /ghost to finish setup; set the url environment variable when binding a domain."}},
	{id: "stirling-pdf", name: "Stirling PDF", tag: "latest", tags: "tool", mem: 512, disk: 1536, site: "https://stirlingpdf.com/",
		zh: "高星开源私有化 PDF 全能工具箱（合并、拆分、压缩、OCR、格式转换）。", en: "Popular self-hosted all-in-one PDF toolkit for merging, splitting, OCR and conversions.",
		images: []string{"frooodle/s-pdf:latest"},
		spec: composeSpec{Ports: []composePort{{8094, "网页", "Web", true}}, Wait: 180, YAML: `services:
  stirling-pdf:
    image: ${SP_HUB}frooodle/s-pdf:latest
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:8080"
    environment:
      DOCKER_ENABLE_SECURITY: "false"
` + tz + `    volumes:
      - ${SP_DATA}/configs:/configs
`}},
	{id: "filebrowser", name: "FileBrowser", tag: "latest", tags: "media tool", mem: 128, site: "https://filebrowser.org/",
		zh: "轻量级自托管 Web 文件管理器，支持在线上传、分享链接与多用户权限。", en: "Lightweight self-hosted web file manager with uploads, sharing and multi-user permissions.",
		images: []string{"filebrowser/filebrowser:latest"},
		spec: composeSpec{Ports: []composePort{{8095, "网页", "Web", true}}, Wait: 90, YAML: `services:
  filebrowser:
    image: ${SP_HUB}filebrowser/filebrowser:latest
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:80"
    volumes:
      - ${SP_DATA}/srv:/srv
      - ${SP_DATA}/db:/database
      - ${SP_DATA}/config:/config
`},
		notesZh: []string{"默认管理员账号 admin / admin（首次登录后请立即在设置中修改密码）。"},
		notesEn: []string{"Default login is admin / admin; change the password immediately after first sign-in."}},
	{id: "anythingllm", name: "AnythingLLM", tag: "latest", tags: "ai", mem: 1024, disk: 3072, site: "https://anythingllm.com/",
		zh: "开源全栈私有知识库与 AI Agent 工作台，支持文档 RAG 与 Ollama / OpenAI 模型。", en: "Open-source private RAG knowledge base and AI workspace supporting Ollama and OpenAI.",
		images: []string{"mintplexlabs/anythingllm:latest"},
		spec: composeSpec{Ports: []composePort{{3009, "网页", "Web", true}}, Wait: 240, YAML: `services:
  anythingllm:
    image: ${SP_HUB}mintplexlabs/anythingllm:latest
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:3001"
    environment:
      STORAGE_DIR: /app/server/storage
` + tz + `    extra_hosts:
      - "host.docker.internal:host-gateway"
    volumes:
      - ${SP_DATA}/storage:/app/server/storage
`}},
	{id: "sonarqube", name: "SonarQube CE", tag: "lts-community", tags: "dev", mem: 2048, disk: 4096, site: "https://www.sonarsource.com/products/sonarqube/",
		zh: "开源代码质量检测与静态安全扫描平台（社区 LTS 版）。", en: "Open-source code quality and static security analysis platform (Community LTS).",
		images: []string{"sonarqube:lts-community"},
		spec: composeSpec{Ports: []composePort{{9002, "网页", "Web", true}}, Wait: 360,
			Prepare: `cur=$(sysctl -n vm.max_map_count 2>/dev/null || echo 0); if [ "$cur" -lt 262144 ]; then sysctl -w vm.max_map_count=262144 >/dev/null && echo 'vm.max_map_count=262144' > /etc/sysctl.d/99-sp-sonarqube.conf; info "vm.max_map_count set to 262144"; fi`,
			YAML: `services:
  sonarqube:
    image: ${SP_HUB}library/sonarqube:lts-community
    restart: unless-stopped
    ports:
      - "${SP_PORT1}:9000"
    volumes:
      - ${SP_DATA}/data:/opt/sonarqube/data
      - ${SP_DATA}/extensions:/opt/sonarqube/extensions
      - ${SP_DATA}/logs:/opt/sonarqube/logs
`, Creds: []string{"初始账号 / initial login: admin / admin（首次登录后强制修改）"}}},
	{id: "rustdesk-server", name: "RustDesk Server", tag: "latest", tags: "dev tool", mem: 256, site: "https://rustdesk.com/",
		zh: "开源自建远程桌面中继与信令服务（hbbs + hbbr），低延迟私有化部署。", en: "Self-hosted open-source remote desktop signaling and relay server (hbbs + hbbr).",
		images: []string{"rustdesk/rustdesk-server:latest"},
		spec: composeSpec{Ports: []composePort{{21116, "ID/信令端口", "ID/Signal", false}, {21117, "中继端口", "Relay", false}}, Wait: 90, YAML: `services:
  hbbs:
    image: ${SP_HUB}rustdesk/rustdesk-server:latest
    restart: unless-stopped
    command: hbbs
    ports:
      - "${SP_PORT1}:21116"
      - "${SP_PORT1}:21116/udp"
      - "21115:21115"
    volumes:
      - ${SP_DATA}/data:/root
  hbbr:
    image: ${SP_HUB}rustdesk/rustdesk-server:latest
    restart: unless-stopped
    command: hbbr
    ports:
      - "${SP_PORT2}:21117"
    volumes:
      - ${SP_DATA}/data:/root
`},
		notesZh: []string{"公钥位于数据目录 data/id_ed25519.pub，在客户端填写本机 IP 与公钥即可连接。"},
		notesEn: []string{"Read the public key from data/id_ed25519.pub and enter it with this host IP in RustDesk clients."}},
}

func dockerEntries() []Entry {
	out := make([]Entry, 0, len(dockerApps))
	for _, d := range dockerApps {
		out = append(out, d.entry())
	}
	return out
}
