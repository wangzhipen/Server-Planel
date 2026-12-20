package market

import "github.com/dapenginfo/server-panel-v4/internal/logship"

// Stacks install several market apps in order and then wire them together
// (an Nginx site in front of PHP-FPM, Tomcat or a demo app). Components
// already installed through the market are reused, never reinstalled.
//
// Glue scripts run after every component is in place. They read component
// install records with rec <app> <key> and serve the site from
// DataRoot/www/<stack> on a free port starting at 8090.

// stackSite writes an Nginx server for the stack into the market Nginx's
// conf.d and reloads it. $SITE_BODY is the server's location block.
const stackSite = `NGX_DIR=$(rec nginx dir); NGX_SVC=$(rec nginx service)
[ -x "$NGX_DIR/sbin/nginx" ] || fail "找不到面板安装的 Nginx / the market Nginx is missing"
CONF="$NGX_DIR/conf/nginx.conf"; mkdir -p "$NGX_DIR/conf/conf.d"
grep -q 'include conf.d/\*.conf;' "$CONF" || sed -i '/^http {/a\    include conf.d/*.conf;' "$CONF"
SITE="$DATAROOT/www/$APP"; mkdir -p "$SITE"; chmod 755 "$DATAROOT" "$DATAROOT/www" "$SITE"
PORT=$(sed -n 's/^ *listen *\([0-9]*\);.*/\1/p' "$NGX_DIR/conf/conf.d/$APP.conf" 2>/dev/null | head -n1); [ -n "$PORT" ] || PORT=$(free_port 8090)
`

const stackReload = `"$NGX_DIR/sbin/nginx" -t >>"$WORK/glue.log" 2>&1 || { cat "$WORK/glue.log"; fail "Nginx 配置检查失败 / nginx -t failed"; }
if [ $HAS_SYSTEMD = 1 ] && [ -n "$NGX_SVC" ]; then systemctl reload "$NGX_SVC" || systemctl restart "$NGX_SVC"; else "$NGX_DIR/sbin/nginx" -s reload; fi
command -v getenforce >/dev/null 2>&1 && [ "$(getenforce)" = Enforcing ] && { chcon -R -t httpd_sys_content_t "$SITE" 2>/dev/null; setsebool -P httpd_can_network_connect 1 2>/dev/null; }
wait_port "$PORT" 30 || fail "站点端口 $PORT 未监听 / the site port is not listening"
i=0; CODE=000; while [ $i -lt 60 ]; do CODE=$(curl -s -o "$WORK/home.html" -w '%{http_code}' "http://127.0.0.1:$PORT/" 2>/dev/null); [ "$CODE" = 200 ] && break; sleep 2; i=$((i+2)); done
[ "$CODE" = 200 ] || { tail -n 20 "$NGX_DIR/logs/error.log" 2>/dev/null; fail "站点没有正常响应（HTTP $CODE） / the site did not answer (HTTP $CODE)"; }
info "site answers on http://127.0.0.1:$PORT/"
result url "http://{host}:$PORT/"; result site "$SITE"; result config "$NGX_DIR/conf/conf.d/$APP.conf"
`

// stackProxy fronts an app listening on $UP (127.0.0.1) with the stack site.
const stackProxy = stackSite + `cat > "$NGX_DIR/conf/conf.d/$APP.conf" <<SPEOF
server {
    listen $PORT;
    server_name _;
    client_max_body_size 50m;
    location / {
        proxy_pass http://127.0.0.1:$UP;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_http_version 1.1;
        proxy_set_header Upgrade \$http_upgrade;
        proxy_set_header Connection "upgrade";
    }
}
SPEOF
` + stackReload

// demoUnit runs the stack's sample app ($DEMO_EXEC) as sp-stack-<app>.
const demoUnit = `UP=$(sed -n 's/^SP_UP=//p' "$SITE/.port" 2>/dev/null); [ -n "$UP" ] || UP=$(free_port 18090); echo "SP_UP=$UP" > "$SITE/.port"
ensure_user spapp
cat > "/etc/systemd/system/sp-stack-$APP.service" <<SPEOF
[Unit]
Description=Server Panel $APP sample app
After=network.target
[Service]
User=spapp
WorkingDirectory=$SITE
Environment=PORT=$UP
ExecStart=$DEMO_EXEC
Restart=on-failure
[Install]
WantedBy=multi-user.target
SPEOF
systemctl daemon-reload; systemctl enable "sp-stack-$APP" >/dev/null 2>&1; systemctl restart "sp-stack-$APP"
wait_port "$UP" 60 || { journalctl -u "sp-stack-$APP" -n 30 --no-pager; fail "示例应用没有启动 / the sample app did not start"; }
SERVICES="sp-stack-$APP"
`

const demoUnglue = `systemctl disable --now "sp-stack-$APP" >/dev/null 2>&1; rm -f "/etc/systemd/system/sp-stack-$APP.service"; systemctl daemon-reload 2>/dev/null`

const siteUnglue = `NGX_DIR=$(rec nginx dir); NGX_SVC=$(rec nginx service)
if [ -n "$NGX_DIR" ] && [ -f "$NGX_DIR/conf/conf.d/$APP.conf" ]; then rm -f "$NGX_DIR/conf/conf.d/$APP.conf"; "$NGX_DIR/sbin/nginx" -t >/dev/null 2>&1 && { systemctl reload "$NGX_SVC" 2>/dev/null || true; }; info "removed the $APP site"; fi`

func stackEntry(id, name, zh, en string, components []Component, glue, unglue string, notesZh, notesEn []string, req Req) Entry {
	return Entry{
		ID: id, Name: name, Category: "stack", Kind: KindStack, Summary: zh, SummaryEn: en,
		Lines: []Line{{ID: "1", Label: "推荐组合 / recommended", Fallback: []string{"1"}}}, Ports: []int{8090},
		Components: components, Req: req, Verified: "per component", NotesZh: notesZh, NotesEn: notesEn, Since: ProbeVersion, Web: true,
		recipe: recipe{Glue: glue, Unglue: unglue},
	}
}

var stackEntries = []Entry{
	stackEntry("lnmp", "LNMP", "Linux + Nginx + MySQL + PHP 一键部署：装好后自动配置 PHP 站点，打开即可看到环境探针页面。",
		"Linux + Nginx + MySQL + PHP in one go, wired into a PHP site with a status page.",
		[]Component{{"nginx", "1.31", "Web 服务器", "Web server"}, {"mysql", "8.4", "数据库", "Database"}, {"php", "8.3", "PHP 运行环境（PHP-FPM）", "PHP runtime (PHP-FPM)"}},
		stackSite+`PHP_PORT=$(rec php port); PHP_LINE=$(rec php line); MY_PORT=$(rec mysql port)
if [ -n "$PHP_PORT" ]; then FPM="127.0.0.1:$PHP_PORT"; else FPM="unix:/run/php/php$PHP_LINE-fpm.sock"; fi
cat > "$SITE/index.php" <<'SPEOF'
<?php $ok = function ($v) { return $v ? '<b style="color:#2f7d4f">✓</b>' : '<b style="color:#b3402f">✗</b>'; }; ?>
<!doctype html><html lang="zh"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>LNMP 已就绪</title>
<style>body{font:15px/1.6 system-ui,sans-serif;max-width:720px;margin:40px auto;padding:0 16px;color:#222}td{padding:4px 12px;border-bottom:1px solid #eee}</style></head><body>
<h1>LNMP 环境已就绪</h1><p>把网站文件放到 <code><?= htmlspecialchars(__DIR__) ?></code>，删除本页即可。</p>
<table><tr><td>PHP</td><td><?= PHP_VERSION ?> (<?= php_sapi_name() ?>)</td></tr>
<tr><td>mysqli / pdo_mysql</td><td><?= $ok(extension_loaded('mysqli')) ?> <?= $ok(extension_loaded('pdo_mysql')) ?></td></tr>
<tr><td>MySQL</td><td>127.0.0.1:__MYPORT__</td></tr>
<tr><td>mbstring / gd / opcache</td><td><?= $ok(extension_loaded('mbstring')) ?> <?= $ok(extension_loaded('gd')) ?> <?= $ok(extension_loaded('Zend OPcache')) ?></td></tr>
<tr><td>Server</td><td><?= htmlspecialchars($_SERVER['SERVER_SOFTWARE'] ?? '') ?></td></tr></table></body></html>
SPEOF
sed -i "s/__MYPORT__/$MY_PORT/" "$SITE/index.php"; chmod 644 "$SITE/index.php"
cat > "$NGX_DIR/conf/conf.d/$APP.conf" <<SPEOF
server {
    listen $PORT;
    server_name _;
    root $SITE;
    index index.php index.html;
    client_max_body_size 50m;
    location / { try_files \$uri \$uri/ /index.php?\$query_string; }
    location ~ \.php\$ {
        fastcgi_pass $FPM;
        fastcgi_index index.php;
        fastcgi_param SCRIPT_FILENAME \$document_root\$fastcgi_script_name;
        include fastcgi_params;
    }
}
SPEOF
`+stackReload+`grep -q '<?php' "$WORK/home.html" && fail "PHP 没有被正确执行 / PHP did not run"
result connect "mysql -h 127.0.0.1 -P $MY_PORT -uroot -p"`,
		siteUnglue,
		[]string{"网站根目录：/opt/server-panel/data/www/lnmp，上传程序后直接访问。", "MySQL root 密码保存在 MySQL 安装目录的 .root-password 文件中。", "绑定域名：在「网站」模块添加站点并反向代理到本站点端口。"},
		[]string{"Site root: /opt/server-panel/data/www/lnmp.", "The MySQL root password is in .root-password in the MySQL install directory.", "To use a domain, add a site in Websites and proxy it here."},
		Req{Families: []string{"rhel", "ubuntu"}, MinMemoryMB: 1024, MinDiskMB: 4000}),
	stackEntry("lntp", "LNTP", "Linux + Nginx + Tomcat + PostgreSQL（含 JDK 17）一键部署：Nginx 反向代理到 Tomcat，适合 Java Web 项目。",
		"Linux + Nginx + Tomcat + PostgreSQL (with JDK 17): Nginx proxies Tomcat for Java web apps.",
		[]Component{{"nginx", "1.31", "Web 服务器 / 反向代理", "Web server / proxy"}, {"jdk", "17", "Java 运行环境", "Java runtime"}, {"tomcat", "10", "Java Web 容器", "Servlet container"}, {"postgresql", "17", "数据库", "Database"}},
		`UP=$(rec tomcat port); [ -n "$UP" ] || fail "找不到 Tomcat 端口 / Tomcat port unknown"
`+stackProxy+`result webapps "$(rec tomcat dir)/webapps"`,
		siteUnglue,
		[]string{"把 war 包放进 Tomcat 的 webapps 目录即可自动部署。", "PostgreSQL 的连接方式见安装结果中的 postgresql 一项。"},
		[]string{"Drop a .war into Tomcat's webapps directory to deploy it.", "See the postgresql results for the database connection."},
		Req{MinMemoryMB: 2048, MinDiskMB: 5000}),
	stackEntry("lnmg", "LNMG", "Linux + Nginx + MySQL + Go 一键部署：附带一个可运行的 Go 示例服务，Nginx 反向代理到它。",
		"Linux + Nginx + MySQL + Go with a running sample Go service behind Nginx.",
		[]Component{{"nginx", "1.31", "Web 服务器 / 反向代理", "Web server / proxy"}, {"mysql", "8.4", "数据库", "Database"}, {"go", "1.25", "Go 编译环境", "Go toolchain"}},
		stackSite+`GO="$BASE/go/current/bin/go"; [ -x "$GO" ] || fail "找不到 Go / Go is missing"
mkdir -p "$SITE/app"; [ -f "$SITE/app/main.go" ] || cat > "$SITE/app/main.go" <<'SPEOF'
package main

import (
    "fmt"
    "net/http"
    "os"
    "runtime"
)

func main() {
    http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
        w.Header().Set("Content-Type", "text/html; charset=utf-8")
        fmt.Fprintf(w, "<h1>LNMG 环境已就绪</h1><p>Go %s 示例服务正在运行，源码在 %s。</p>", runtime.Version(), "__DIR__")
    })
    http.ListenAndServe("127.0.0.1:"+os.Getenv("PORT"), nil)
}
SPEOF
sed -i "s#__DIR__#$SITE/app/main.go#" "$SITE/app/main.go"
[ -f "$SITE/app/go.mod" ] || printf 'module lnmg\n\ngo 1.21\n' > "$SITE/app/go.mod"
( cd "$SITE/app" && HOME="$WORK" GOCACHE="$WORK/gocache" GOPROXY=https://goproxy.cn,direct "$GO" build -o "$SITE/app/server" . ) >>"$WORK/glue.log" 2>&1 || { cat "$WORK/glue.log"; fail "示例程序编译失败 / the sample did not build"; }
chmod 755 "$SITE/app" "$SITE/app/server"
DEMO_EXEC="$SITE/app/server"
`+demoUnit+`cat > "$NGX_DIR/conf/conf.d/$APP.conf" <<SPEOF
server {
    listen $PORT;
    server_name _;
    location / { proxy_pass http://127.0.0.1:$UP; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$remote_addr; }
}
SPEOF
`+stackReload+`result app "$SITE/app"; result service "sp-stack-$APP"`,
		demoUnglue+"\n"+siteUnglue,
		[]string{"示例源码在 /opt/server-panel/data/www/lnmg/app，修改后执行 go build 并重启 sp-stack-lnmg 服务。"},
		[]string{"The sample is in /opt/server-panel/data/www/lnmg/app; rebuild it and restart sp-stack-lnmg."},
		Req{MinMemoryMB: 1024, MinDiskMB: 4000}),
	stackEntry("node-stack", "Node.js 全栈", "Nginx + Node.js 22 + MongoDB 一键部署，附带一个 Node.js 示例服务，Nginx 反向代理到它。",
		"Nginx + Node.js 22 + MongoDB with a sample Node.js service behind Nginx.",
		[]Component{{"nginx", "1.31", "Web 服务器 / 反向代理", "Web server / proxy"}, {"nodejs", "22", "Node.js 运行环境", "Node.js runtime"}, {"mongodb", "7.0", "数据库", "Database"}},
		stackSite+`NODE="$BASE/nodejs/current/bin/node"; [ -x "$NODE" ] || fail "找不到 Node.js / Node.js is missing"
mkdir -p "$SITE/app"; [ -f "$SITE/app/server.js" ] || cat > "$SITE/app/server.js" <<'SPEOF'
const http = require("http");
http.createServer((req, res) => {
  res.writeHead(200, { "Content-Type": "text/html; charset=utf-8" });
  res.end("<h1>Node.js 环境已就绪</h1><p>Node " + process.version + " 示例服务正在运行，源码在 " + __filename + "。</p>");
}).listen(Number(process.env.PORT), "127.0.0.1");
SPEOF
chmod 755 "$SITE/app"; DEMO_EXEC="$NODE $SITE/app/server.js"
`+demoUnit+`cat > "$NGX_DIR/conf/conf.d/$APP.conf" <<SPEOF
server {
    listen $PORT;
    server_name _;
    location / { proxy_pass http://127.0.0.1:$UP; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$remote_addr; proxy_http_version 1.1; proxy_set_header Upgrade \$http_upgrade; proxy_set_header Connection "upgrade"; }
}
SPEOF
`+stackReload+`result app "$SITE/app"; result service "sp-stack-$APP"`,
		demoUnglue+"\n"+siteUnglue,
		[]string{"示例源码在 /opt/server-panel/data/www/node-stack/app，可替换为你的项目后重启 sp-stack-node-stack 服务。"},
		[]string{"The sample is in /opt/server-panel/data/www/node-stack/app; replace it and restart sp-stack-node-stack."},
		Req{MinMemoryMB: 1536, MinDiskMB: 4000}),
	stackEntry("python-stack", "Python Web 栈", "Nginx + Python 3.12 + PostgreSQL 一键部署，附带一个 Python 示例服务，Nginx 反向代理到它。",
		"Nginx + Python 3.12 + PostgreSQL with a sample Python service behind Nginx.",
		[]Component{{"nginx", "1.31", "Web 服务器 / 反向代理", "Web server / proxy"}, {"python", "3.12", "Python 运行环境", "Python runtime"}, {"postgresql", "17", "数据库", "Database"}},
		stackSite+`PY="$BASE/python/current/bin/python3"; [ -x "$PY" ] || fail "找不到 Python / Python is missing"
mkdir -p "$SITE/app"; [ -f "$SITE/app/app.py" ] || cat > "$SITE/app/app.py" <<'SPEOF'
import os, sys
from http.server import BaseHTTPRequestHandler, HTTPServer

class Handler(BaseHTTPRequestHandler):
    def do_GET(self):
        body = ("<h1>Python 环境已就绪</h1><p>Python %s 示例服务正在运行，源码在 %s。</p>" % (sys.version.split()[0], __file__)).encode()
        self.send_response(200)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

HTTPServer(("127.0.0.1", int(os.environ["PORT"])), Handler).serve_forever()
SPEOF
chmod 755 "$SITE/app"; DEMO_EXEC="$PY $SITE/app/app.py"
`+demoUnit+`cat > "$NGX_DIR/conf/conf.d/$APP.conf" <<SPEOF
server {
    listen $PORT;
    server_name _;
    location / { proxy_pass http://127.0.0.1:$UP; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$remote_addr; }
}
SPEOF
`+stackReload+`result app "$SITE/app"; result service "sp-stack-$APP"`,
		demoUnglue+"\n"+siteUnglue,
		[]string{"示例源码在 /opt/server-panel/data/www/python-stack/app，可换成 Flask / Django（用 gunicorn 启动）。"},
		[]string{"The sample is in /opt/server-panel/data/www/python-stack/app; swap in Flask or Django with gunicorn."},
		Req{MinMemoryMB: 1024, MinDiskMB: 5000}),
	stackEntry("java-stack", "Java（Spring Boot）栈", "Nginx + JDK 21 + MySQL 一键部署，附带一个 Java 示例服务，适合运行 Spring Boot 可执行 jar。",
		"Nginx + JDK 21 + MySQL with a sample Java service, ready for Spring Boot jars.",
		[]Component{{"nginx", "1.31", "Web 服务器 / 反向代理", "Web server / proxy"}, {"jdk", "21", "Java 运行环境", "Java runtime"}, {"mysql", "8.4", "数据库", "Database"}},
		stackSite+`find_java 21 || fail "找不到 JDK 21 / JDK 21 is missing"
mkdir -p "$SITE/app"; [ -f "$SITE/app/App.java" ] || cat > "$SITE/app/App.java" <<'SPEOF'
import com.sun.net.httpserver.HttpServer;
import java.net.InetSocketAddress;
import java.nio.charset.StandardCharsets;

public class App {
    public static void main(String[] args) throws Exception {
        HttpServer server = HttpServer.create(new InetSocketAddress("127.0.0.1", Integer.parseInt(System.getenv("PORT"))), 0);
        server.createContext("/", exchange -> {
            byte[] body = ("<h1>Java 环境已就绪</h1><p>Java " + System.getProperty("java.version") + " 示例服务正在运行。部署 Spring Boot：java -jar app.jar --server.port=$PORT</p>").getBytes(StandardCharsets.UTF_8);
            exchange.getResponseHeaders().set("Content-Type", "text/html; charset=utf-8");
            exchange.sendResponseHeaders(200, body.length);
            exchange.getResponseBody().write(body);
            exchange.close();
        });
        server.start();
    }
}
SPEOF
chmod 755 "$SITE/app"; DEMO_EXEC="$JAVA_HOME/bin/java $SITE/app/App.java"
`+demoUnit+`cat > "$NGX_DIR/conf/conf.d/$APP.conf" <<SPEOF
server {
    listen $PORT;
    server_name _;
    client_max_body_size 50m;
    location / { proxy_pass http://127.0.0.1:$UP; proxy_set_header Host \$host; proxy_set_header X-Real-IP \$remote_addr; proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for; }
}
SPEOF
`+stackReload+`result app "$SITE/app"; result service "sp-stack-$APP"`,
		demoUnglue+"\n"+siteUnglue,
		[]string{"把 Spring Boot jar 放到 /opt/server-panel/data/www/java-stack/app，并把 sp-stack-java-stack 服务的启动命令改成 java -jar。"},
		[]string{"Put your Spring Boot jar in /opt/server-panel/data/www/java-stack/app and point sp-stack-java-stack at java -jar."},
		Req{MinMemoryMB: 2048, MinDiskMB: 4000}),
}

// cloudEntries: Kubernetes and its tools.
var cloudEntries = []Entry{
	{
		ID: "k3s", Name: "Kubernetes (K3s)", Category: "cloud", Kind: KindInstaller, Website: "https://k3s.io/",
		Summary:   "一键部署单节点 Kubernetes：K3s 是 CNCF 认证的轻量发行版，使用国内镜像安装，自带 kubectl、containerd 和 Helm。",
		SummaryEn: "Single-node Kubernetes with K3s, a CNCF-certified lightweight distribution, installed from China mirrors with kubectl, containerd and Helm.",
		Sources:   []string{"rancher-mirror.rancher.cn"}, Verified: "K3s installer (sha256)", Ports: []int{6443}, Since: ProbeVersion,
		Req: Req{Arch: amdArm, MinKernel: "3.10", MinMemoryMB: 1536, MinDiskMB: 6000, MinCPUs: 1},
		Lines: []Line{
			{ID: "v1.34", Label: "1.34", Fallback: []string{"v1.34"}},
			{ID: "v1.35", Label: "1.35", Fallback: []string{"v1.35"}},
			{ID: "v1.36", Label: "1.36", Fallback: []string{"v1.36"}},
		},
		NotesZh: []string{"root 账号可直接使用 kubectl（kubeconfig：/etc/rancher/k3s/k3s.yaml，权限 600，只有 root 可读）。", "80/443 被占用时会关闭内置的 Traefik 入口和负载均衡，避免与现有网站冲突。", "镜像拉取会经过这些加速服务：docker.m.daocloud.io、第三方公共代理 dockerproxy.net（Docker Hub 镜像），ghcr.m.daocloud.io 等（写在 /etc/rancher/k3s/registries.yaml）；主机上已有这个文件时保持不变，想用自己的镜像源可先写好它。"},
		NotesEn: []string{"kubectl works for root right away (kubeconfig: /etc/rancher/k3s/k3s.yaml, mode 600, root only).", "If 80/443 are taken, the bundled Traefik ingress and load balancer are disabled.", "Image pulls go through these mirrors: docker.m.daocloud.io and the third-party public proxy dockerproxy.net (Docker Hub images), ghcr.m.daocloud.io and others (in /etc/rancher/k3s/registries.yaml); an existing file on the host is kept, so write your own first to use your own mirrors."},
		recipe: recipe{
			Install: `stage downloading
need_tool curl curl
# A wrong clock makes every registry certificate "not yet valid" or
# "expired" and no pod can start: compare with a web server's Date header
# (read without verifying, since that is what is in doubt) and turn on
# time sync when it is off by more than ten minutes.
WEB=$(curl -ksI -m 10 https://rancher-mirror.rancher.cn/ 2>/dev/null | tr -d '\r' | awk -F': ' 'tolower($1)=="date"{print $2; exit}')
[ -n "$WEB" ] || WEB=$(curl -ksI -m 10 https://www.baidu.com/ 2>/dev/null | tr -d '\r' | awk -F': ' 'tolower($1)=="date"{print $2; exit}')
# No answer: nothing to compare with (date -d "" would be midnight today).
REAL=0; [ -z "$WEB" ] || REAL=$(date -u -d "$WEB" +%s 2>/dev/null || echo 0)
skew() { S=$((REAL - $(date -u +%s))); [ "$S" -lt 0 ] && S=$((-S)); echo "$S"; }
if [ "$REAL" -gt 0 ] && [ "$(skew)" -gt 600 ]; then
  info "the system clock is off by $(skew)s ($(date)); turning on time sync"
  timedatectl set-ntp true >/dev/null 2>&1
  systemctl enable --now chronyd >/dev/null 2>&1 || systemctl enable --now systemd-timesyncd >/dev/null 2>&1
  for _ in 1 2 3 4 5 6; do chronyc makestep >/dev/null 2>&1; sleep 5; REAL=$((REAL + 5)); [ "$(skew)" -le 600 ] && break; done
  [ "$(skew)" -gt 600 ] && fail "系统时间与实际相差 $(skew) 秒，镜像仓库的 HTTPS 证书会校验失败；请先校准时间（timedatectl set-ntp true） / the clock is off by $(skew)s; fix it first"
  info "the system clock is now $(date)"
fi
[ -x /usr/local/bin/k3s ] && info "K3s is already installed: $(/usr/local/bin/k3s --version | head -n1); it will be upgraded or reconfigured"
port_used 6443 && [ ! -x /usr/local/bin/k3s ] && fail "6443 端口已被占用（可能已有其他 Kubernetes） / port 6443 is in use"
# Kubernetes 1.35 kubelets refuse to run on cgroup v1 (RHEL/Rocky 8,
# CentOS 7): the service would never start, so stop before installing.
if [ "$(stat -fc %T /sys/fs/cgroup 2>/dev/null)" != cgroup2fs ] && [ "$(echo "$V" | cut -d. -f2 | tr -cd 0-9)" -ge 35 ] 2>/dev/null; then
  fail "这台主机使用 cgroup v1，Kubernetes 1.35 起不再支持；请选择 1.34，或先切换到 cgroup v2（内核参数加 systemd.unified_cgroup_hierarchy=1 后重启，RHEL/Rocky 8 用 grubby --update-kernel=ALL --args=systemd.unified_cgroup_hierarchy=1） / this host uses cgroup v1, which Kubernetes 1.35+ no longer runs on; pick 1.34 or switch the host to cgroup v2"
fi
fetch "$PREFIX/k3s-install.sh" https://rancher-mirror.rancher.cn/k3s/k3s-install.sh https://get.k3s.io || fail "无法下载 K3s 安装脚本 / cannot download the K3s installer"
mkdir -p /etc/rancher/k3s
[ -f /etc/rancher/k3s/registries.yaml ] || cat > /etc/rancher/k3s/registries.yaml <<'SPEOF'
mirrors:
  docker.io:
    endpoint:
      - "https://docker.m.daocloud.io"
      - "https://dockerproxy.net"
  ghcr.io:
    endpoint:
      - "https://ghcr.m.daocloud.io"
  registry.k8s.io:
    endpoint:
      - "https://k8s.m.daocloud.io"
  quay.io:
    endpoint:
      - "https://quay.m.daocloud.io"
SPEOF
EXTRA=""; if [ ! -x /usr/local/bin/k3s ] && { port_used 80 || port_used 443; }; then EXTRA="--disable traefik --disable servicelb"; info "80/443 are in use: Traefik and the service load balancer are disabled"; fi
# firewalld (on by default on RHEL/Rocky) drops pods reaching the node,
# such as metrics-server scraping the kubelet: trust K3s's pod and service
# networks as its documentation asks, and open the API and node ports.
if systemctl is-active -q firewalld 2>/dev/null; then
  info "firewalld is on: trusting the K3s pod and service networks and opening 6443/tcp"
  firewall-cmd -q --permanent --zone=trusted --add-source=10.42.0.0/16 --add-source=10.43.0.0/16
  firewall-cmd -q --permanent --add-port=6443/tcp --add-port=10250/tcp --add-port=8472/udp
  firewall-cmd -q --reload
fi
# Kubernetes API audit log (log audit LA6): writes, Secret and RBAC reads
# and exec, read by the node Agent.
` + logship.K8sAuditEnableScript() + `
stage installing
info "installing K3s channel $V (this takes a few minutes)"
# The China mirrors when they answer, the project's own sources (GitHub,
# docker.io) when they do not (abroad, or behind some proxies).
if [ "$(curl -s -o /dev/null -m 10 -w '%{http_code}' https://rancher-mirror.rancher.cn/k3s/channels/stable 2>/dev/null)" = 200 ]; then export INSTALL_K3S_MIRROR=cn; else unset INSTALL_K3S_MIRROR; info "the China mirror does not answer: installing from GitHub"; fi
REG=""; [ "$(curl -s -o /dev/null -m 10 -w '%{http_code}' https://registry.cn-hangzhou.aliyuncs.com/v2/ 2>/dev/null)" != 000 ] && REG="--system-default-registry=registry.cn-hangzhou.aliyuncs.com"
export INSTALL_K3S_CHANNEL="$V" INSTALL_K3S_SKIP_SELINUX_RPM=true INSTALL_K3S_SELINUX_WARN=true INSTALL_K3S_EXEC="server --write-kubeconfig-mode 600 $REG $EXTRA"
quiet sh "$PREFIX/k3s-install.sh"
step "等待节点就绪 / waiting for the node"
info "waiting for the node to become Ready (up to 5 minutes)"
i=0; while [ $i -lt 300 ]; do /usr/local/bin/k3s kubectl get nodes 2>/dev/null | grep -q ' Ready' && break; sleep 5; i=$((i+5)); done
/usr/local/bin/k3s kubectl get nodes -o wide || true
/usr/local/bin/k3s kubectl get nodes 2>/dev/null | grep -q ' Ready' || { journalctl -u k3s -n 40 --no-pager; fail "节点没有在 5 分钟内就绪 / the node did not become Ready"; }
step "等待系统组件就绪 / waiting for system components"
i=0; while [ $i -lt 240 ]; do P=$(/usr/local/bin/k3s kubectl get pods -n kube-system --no-headers 2>/dev/null); echo "$P" | grep -q 'coredns.* 1/1 *Running' && ! echo "$P" | grep -v -q -E ' (Running|Completed) ' && break; sleep 5; i=$((i+5)); done
info "kube-system pods:"; /usr/local/bin/k3s kubectl get pods -n kube-system 2>/dev/null | head -n 12
B=$(/usr/local/bin/k3s kubectl get pods -n kube-system --no-headers 2>/dev/null | grep -v -E ' (Running|Completed) ')
if [ -n "$B" ]; then warn "这些系统组件还没有正常运行（集群里的负载可能显示不可用） / these system pods are not running yet:"; echo "$B"; /usr/local/bin/k3s kubectl get events -n kube-system --field-selector type=Warning 2>/dev/null | tail -n 8; fi
step "安装 Helm 与 kubectl 环境 / helm and kubectl"
if ! command -v helm >/dev/null 2>&1; then
  HV=3.21.4; HF="helm-v$HV-linux-$A.tar.gz"
  if fetch "$WORK/$HF" "https://mirrors.huaweicloud.com/helm/v$HV/$HF"; then tar -xzf "$WORK/$HF" -C "$WORK" && install -m 755 "$WORK/linux-$A/helm" /usr/local/bin/helm && info "helm $HV installed"; else warn "Helm 下载失败，可稍后在软件市场单独安装 / Helm download failed"; fi
fi
chmod 600 /etc/rancher/k3s/k3s.yaml 2>/dev/null || true
echo 'if [ "$(id -u)" = 0 ]; then export KUBECONFIG=/etc/rancher/k3s/k3s.yaml; fi' > /etc/profile.d/sp-k3s.sh
SERVICES=k3s; PORT=6443`,
			Uninstall: `[ -x /usr/local/bin/k3s-uninstall.sh ] && { info "running k3s-uninstall.sh"; /usr/local/bin/k3s-uninstall.sh >>"$WORK/uninstall.log" 2>&1 || warn "k3s-uninstall.sh reported an error"; }
rm -f /etc/profile.d/sp-k3s.sh`,
			Version: `/usr/local/bin/k3s --version | head -n1`,
			Results: []string{`result config "/etc/rancher/k3s/k3s.yaml"`, `result connect "kubectl get nodes"`, `command -v helm >/dev/null 2>&1 && result bin "$(command -v helm) (helm)"`},
		},
	},
	{
		ID: "helm", Name: "Helm", Category: "cloud", Kind: KindBinary, Website: "https://helm.sh/",
		Summary: "Kubernetes 包管理器（华为云镜像）。", SummaryEn: "The Kubernetes package manager (Huawei Cloud mirror).",
		Sources: []string{"mirrors.huaweicloud.com"}, Verified: "none", Req: Req{Arch: amdArm, MinDiskMB: 100}, Since: ProbeVersion,
		Lines: []Line{
			{ID: "3.14", EOL: true, Fallback: []string{"3.14.4"}},
			{ID: "3.16", Fallback: []string{"3.16.4"}},
			{ID: "3.17", LTS: true, Fallback: []string{"3.17.3"}},
			{ID: "3", Label: "3.21", Fallback: []string{"3.21.4"}},
		},
		recipe: recipe{
			Select:  `FILE=helm-v$V-linux-$A.tar.gz; URLS="https://mirrors.huaweicloud.com/helm/v$V/$FILE"; SUMKIND=none; FORMAT=tgz; STRIP=1`,
			Bins:    []string{"helm"},
			Version: `"$PREFIX/helm" version --short`,
		},
	},
}
