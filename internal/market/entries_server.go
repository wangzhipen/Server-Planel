package market

import "regexp"

const nginxBuildDeps = "gcc make pcre-devel zlib-devel openssl-devel"
const nginxBuildDepsDeb = "build-essential libpcre2-dev zlib1g-dev libssl-dev"

func nginxLikePost(conf string) string {
	return `PORT=$(free_port 80)
sed -i "s/listen       80;/listen       $PORT;/" "` + conf + `"
[ "$PORT" = 80 ] || info "port 80 is in use; listening on $PORT"`
}

var serverEntries = []Entry{
	// ---------------------------------------------------------------- web
	{
		ID: "nginx", Name: "Nginx", Category: "web", Kind: KindSource, Website: "https://nginx.org/",
		Summary: "从 nginx.org 官方源码编译（SSL、HTTP/2、stream、status 模块），独立目录安装，不影响系统 Nginx。", SummaryEn: "Built from nginx.org source with SSL, HTTP/2, stream and status modules, in its own prefix.",
		Sources: []string{"nginx.org"}, Verified: "none", Req: Req{MinDiskMB: 300}, Ports: []int{80},
		Lines: []Line{
			{ID: "1.24", EOL: true, Fallback: []string{"1.24.0"}},
			{ID: "1.26", LTS: true, Fallback: []string{"1.26.3", "1.26.2"}},
			{ID: "1.28", LTS: true, Fallback: []string{"1.28.0"}},
			{ID: "1.30", Fallback: []string{"1.30.2"}},
			{ID: "1.31", Fallback: []string{"1.31.6"}},
		},
		discover: discovery{URL: "https://nginx.org/download/", Pattern: `nginx-(\d+\.\d+\.\d+)\.tar\.gz"`, Keep: 3, AutoLine: 2, MaxLines: 3},
		recipe: recipe{
			Select: `FILE=nginx-$V.tar.gz; URLS="https://mirrors.huaweicloud.com/nginx/$FILE https://nginx.org/download/$FILE"; SUMKIND=none; FORMAT=tgz; STRIP=1`,
			Deps:   map[string]string{"rhel": nginxBuildDeps, "debian": nginxBuildDepsDeb},
			Build: `quiet ./configure --prefix="$PREFIX" --with-threads --with-http_ssl_module --with-http_v2_module --with-http_realip_module --with-http_stub_status_module --with-http_gzip_static_module --with-stream --with-stream_ssl_module
quiet make -j"$NPROC"
quiet make install`,
			Post:    nginxLikePost("$PREFIX/conf/nginx.conf") + "\nquiet \"$PREFIX/sbin/nginx\" -t",
			Units:   []Unit{{Exec: `$PREFIX/sbin/nginx -g 'daemon off;'`, User: "root", Extra: []string{"ExecReload=$PREFIX/sbin/nginx -s reload"}}},
			Port:    true,
			Version: `"$PREFIX/sbin/nginx" -v 2>&1`,
			Results: []string{`result bin "$PREFIX/sbin/nginx"`, `result config "$PREFIX/conf/nginx.conf"`, `result logs "$PREFIX/logs"`, `result url "http://{host}:$PORT/"`},
		},
	},
	{
		ID: "openresty", Name: "OpenResty", Category: "web", Kind: KindSource, Website: "https://openresty.org/",
		Summary: "Nginx + LuaJIT 可编程 Web 平台，官方源码编译。", SummaryEn: "Nginx with LuaJIT, built from official source.",
		Sources: []string{"openresty.org"}, Verified: "none", Req: Req{MinDiskMB: 500}, Ports: []int{80},
		Lines: []Line{
			{ID: "1.21", EOL: true, Fallback: []string{"1.21.4.3"}},
			{ID: "1.25", Fallback: []string{"1.25.3.2"}},
			{ID: "1.27", LTS: true, Fallback: []string{"1.27.1.2"}},
			{ID: "1.29", Fallback: []string{"1.29.2.5"}},
		},
		discover: discovery{URL: "https://openresty.org/en/download.html", Pattern: `openresty-(\d+\.\d+\.\d+\.\d+)\.tar\.gz`, Keep: 2, AutoLine: 2, MaxLines: 2},
		recipe: recipe{
			Select: `FILE=openresty-$V.tar.gz; URLS="https://mirrors.huaweicloud.com/openresty/v$V/$FILE https://openresty.org/download/$FILE"; SUMKIND=none; FORMAT=tgz; STRIP=1`,
			Deps:   map[string]string{"rhel": nginxBuildDeps + " perl", "debian": nginxBuildDepsDeb + " perl"},
			Build: `quiet ./configure --prefix="$PREFIX" -j"$NPROC" --with-http_v2_module --with-http_stub_status_module --with-stream
quiet make -j"$NPROC"
quiet make install`,
			Post:    nginxLikePost("$PREFIX/nginx/conf/nginx.conf"),
			Units:   []Unit{{Exec: `$PREFIX/nginx/sbin/nginx -g 'daemon off;'`, User: "root", Extra: []string{"ExecReload=$PREFIX/nginx/sbin/nginx -s reload"}}},
			Port:    true,
			Version: `"$PREFIX/bin/openresty" -v 2>&1`,
			Results: []string{`result bin "$PREFIX/bin/openresty"`, `result config "$PREFIX/nginx/conf/nginx.conf"`, `result url "http://{host}:$PORT/"`},
		},
	},
	{
		ID: "tengine", Name: "Tengine", Category: "web", Kind: KindSource, Website: "https://tengine.taobao.org/",
		Summary: "淘宝开源的 Nginx 增强版，官方源码编译。", SummaryEn: "Taobao's enhanced Nginx, built from official source.",
		Sources: []string{"tengine.taobao.org"}, Verified: "none", Req: Req{MinDiskMB: 300}, Ports: []int{80},
		Lines: []Line{
			{ID: "2.3", EOL: true, Fallback: []string{"2.3.4"}},
			{ID: "2.4", Fallback: []string{"2.4.1"}},
			{ID: "3.1", Fallback: []string{"3.1.0"}},
		},
		discover: discovery{URL: "https://tengine.taobao.org/download.html", Pattern: `tengine-(\d+\.\d+\.\d+)\.tar\.gz`, Keep: 2, AutoLine: 2, MaxLines: 2},
		recipe: recipe{
			Select: `FILE=tengine-$V.tar.gz; URLS="https://tengine.taobao.org/download/$FILE"; SUMKIND=none; FORMAT=tgz; STRIP=1`,
			Deps:   map[string]string{"rhel": nginxBuildDeps, "debian": nginxBuildDepsDeb},
			Build: `quiet ./configure --prefix="$PREFIX" --with-http_ssl_module --with-http_v2_module --with-http_stub_status_module
quiet make -j"$NPROC"
quiet make install`,
			Post:    nginxLikePost("$PREFIX/conf/nginx.conf"),
			Units:   []Unit{{Exec: `$PREFIX/sbin/nginx -g 'daemon off;'`, User: "root", Extra: []string{"ExecReload=$PREFIX/sbin/nginx -s reload"}}},
			Port:    true,
			Version: `"$PREFIX/sbin/nginx" -v 2>&1`,
			Results: []string{`result config "$PREFIX/conf/nginx.conf"`, `result url "http://{host}:$PORT/"`},
		},
	},
	{
		ID: "haproxy", Name: "HAProxy", Category: "web", Kind: KindSource, Website: "https://www.haproxy.org/",
		Summary: "高性能 TCP/HTTP 负载均衡器，官方源码编译（OpenSSL、PCRE、zlib），附带本机统计页。", SummaryEn: "TCP/HTTP load balancer built from source with OpenSSL, PCRE and zlib, plus a local stats page.",
		Sources: []string{"www.haproxy.org"}, Verified: "HAProxy SHA-256", Req: Req{MinDiskMB: 200}, Ports: []int{8404},
		Lines: []Line{
			{ID: "2.6", EOL: true, Fallback: []string{"2.6.19"}},
			{ID: "2.8", LTS: true, Fallback: []string{"2.8.13", "2.8.12"}},
			{ID: "3.0", LTS: true, Fallback: []string{"3.0.29", "3.0.8"}},
			{ID: "3.2", LTS: true, Fallback: []string{"3.2.6"}},
		},
		discover: discovery{URL: "https://www.haproxy.org/download/$LINE/src/", PerLine: true, Pattern: `haproxy-(\d+\.\d+\.\d+)\.tar\.gz"`, Keep: 3},
		recipe: recipe{
			Select: `FILE=haproxy-$V.tar.gz; URLS="https://mirrors.huaweicloud.com/haproxy/$LINE/src/$FILE https://www.haproxy.org/download/$LINE/src/$FILE"; SUMS="https://mirrors.huaweicloud.com/haproxy/$LINE/src/$FILE.sha256 https://www.haproxy.org/download/$LINE/src/$FILE.sha256"; SUMKIND=file; FORMAT=tgz; STRIP=1`,
			Deps:   map[string]string{"rhel": "gcc make pcre-devel openssl-devel zlib-devel", "debian": "build-essential libpcre2-dev libssl-dev zlib1g-dev"},
			Build: `PCRE=USE_PCRE=1; [ "$FAMILY" = debian ] && PCRE=USE_PCRE2=1
quiet make -j"$NPROC" TARGET=linux-glibc USE_OPENSSL=1 USE_ZLIB=1 $PCRE
quiet make install PREFIX="$PREFIX"`,
			Post: `PORT=$(free_port 8404); mkdir -p "$PREFIX/etc"
cat > "$PREFIX/etc/haproxy.cfg" <<SPEOF
global
    maxconn 4096
defaults
    mode http
    timeout connect 5s
    timeout client 30s
    timeout server 30s
frontend stats
    bind 127.0.0.1:$PORT
    stats enable
    stats uri /stats
SPEOF
quiet "$PREFIX/sbin/haproxy" -c -f "$PREFIX/etc/haproxy.cfg"`,
			Units:   []Unit{{Exec: `$PREFIX/sbin/haproxy -W -f $PREFIX/etc/haproxy.cfg`, User: "root", Extra: []string{`ExecReload=/bin/kill -USR2 \$MAINPID`}}},
			Port:    true,
			Version: `"$PREFIX/sbin/haproxy" -v | head -n1`,
			Results: []string{`result config "$PREFIX/etc/haproxy.cfg"`, `result url "http://127.0.0.1:$PORT/stats"`},
		},
	},
	{
		ID: "caddy", Name: "Caddy", Category: "web", Kind: KindBinary, Website: "https://caddyserver.com/",
		Summary: "自动 HTTPS 的现代 Web 服务器（官方构建，最新版）。", SummaryEn: "Modern web server with automatic HTTPS (official latest build).",
		Sources: []string{"caddyserver.com"}, Verified: "none", Req: Req{Arch: amdArm}, Ports: []int{2015},
		Lines: []Line{{ID: "latest", Label: "最新 / latest", Fallback: []string{"latest"}}},
		recipe: recipe{
			Select: `URLS="https://caddyserver.com/api/download?os=linux&arch=$A"; FILE=caddy; SUMKIND=none; FORMAT=raw; RAWNAME=caddy`,
			Post: `ensure_user caddy "$DATA"; mkdir -p "$PREFIX/etc" "$DATA"; chown caddy "$DATA"; PORT=$(free_port 2015)
printf ':%s {\n\trespond "Server Panel Caddy is running"\n}\n' "$PORT" > "$PREFIX/etc/Caddyfile"`,
			Units:   []Unit{{Exec: `$PREFIX/bin/caddy run --config $PREFIX/etc/Caddyfile --adapter caddyfile`, User: "caddy", Env: []string{"XDG_DATA_HOME=$DATA", "XDG_CONFIG_HOME=$DATA", "HOME=$DATA"}, Extra: []string{"AmbientCapabilities=CAP_NET_BIND_SERVICE"}}},
			Bins:    []string{"bin/caddy"},
			Port:    true,
			Version: `"$PREFIX/bin/caddy" version`,
			Results: []string{`result config "$PREFIX/etc/Caddyfile"`, `result url "http://{host}:$PORT/"`},
		},
	},
	{
		ID: "tomcat", Name: "Apache Tomcat", Category: "web", Kind: KindBinary, Website: "https://tomcat.apache.org/",
		Summary: "Java Servlet/JSP 容器；自动选择满足版本要求的 JDK（9 需 Java 8+，10.1 需 11+，11 需 17+）。", SummaryEn: "Java Servlet/JSP container; picks a JDK that meets its requirement (9: Java 8+, 10.1: 11+, 11: 17+).",
		Sources: apacheSources, Verified: "Apache SHA-512", Req: Req{MinMemoryMB: 512, MinDiskMB: 100}, Ports: []int{8080},
		Lines: []Line{
			{ID: "8.5", EOL: true, Req: Req{Java: 8}, Fallback: []string{"8.5.100"}},
			{ID: "9", Req: Req{Java: 8}, Fallback: []string{"9.0.122", "9.0.98"}},
			{ID: "10", Label: "10.1", Req: Req{Java: 11}, Fallback: []string{"10.1.60", "10.1.34"}},
			{ID: "11", Req: Req{Java: 17}, Fallback: []string{"11.0.26", "11.0.4"}},
		},
		discover: discovery{URL: "https://mirrors.aliyun.com/apache/tomcat/tomcat-$LINE/", PerLine: true, Pattern: `"v(\d+\.\d+\.\d+)/"`, Keep: 3},
		recipe: recipe{
			Select: `TDIR=tomcat-$LINE; [ "$LINE" = 8.5 ] && TDIR=tomcat-8
URLS="https://mirrors.aliyun.com/apache/tomcat/$TDIR/v$V/bin/apache-tomcat-$V.tar.gz https://dlcdn.apache.org/tomcat/$TDIR/v$V/bin/apache-tomcat-$V.tar.gz https://archive.apache.org/dist/tomcat/$TDIR/v$V/bin/apache-tomcat-$V.tar.gz"
SUMS="https://dlcdn.apache.org/tomcat/$TDIR/v$V/bin/apache-tomcat-$V.tar.gz.sha512 https://downloads.apache.org/tomcat/$TDIR/v$V/bin/apache-tomcat-$V.tar.gz.sha512 https://archive.apache.org/dist/tomcat/$TDIR/v$V/bin/apache-tomcat-$V.tar.gz.sha512"
SUMKIND=file; FORMAT=tgz; STRIP=1`,
			Post: `ensure_user tomcat; PORT=$(free_port 8080)
sed -i -e "s/port=\"8080\"/port=\"$PORT\"/" -e 's/<Server port="8005"/<Server port="-1"/' "$PREFIX/conf/server.xml"
chown -R tomcat "$PREFIX/logs" "$PREFIX/temp" "$PREFIX/work" "$PREFIX/webapps" "$PREFIX/conf"`,
			Units:   []Unit{{Exec: `$PREFIX/bin/catalina.sh run`, User: "tomcat", Env: []string{"JAVA_HOME=$JAVA_HOME", "CATALINA_HOME=$PREFIX", "CATALINA_OPTS=-Xms128m -Xmx512m"}}},
			Port:    true,
			Version: `JAVA_HOME="$JAVA_HOME" "$PREFIX/bin/version.sh" 2>/dev/null | grep 'Server number'`,
			Results: []string{`result config "$PREFIX/conf/server.xml"`, `result logs "$PREFIX/logs"`, `result url "http://{host}:$PORT/"`},
		},
	},
	// ----------------------------------------------------------- database
	{
		ID: "mysql", Name: "MySQL", Category: "database", Kind: KindBinary, Website: "https://www.mysql.com/",
		Summary: "MySQL 官方通用二进制（glibc 2.17），独立数据目录，root 随机密码保存在安装目录。", SummaryEn: "Official MySQL generic binaries (glibc 2.17) with its own data directory; a random root password is saved in the install directory.",
		Sources: []string{"dev.mysql.com"}, Verified: "none", Req: Req{Arch: amdArm, MinGlibc: "2.17", MinMemoryMB: 1024, MinDiskMB: 2500}, Ports: []int{3306},
		Lines: []Line{
			{ID: "5.7", EOL: true, Req: Req{Arch: []string{"amd64"}}, Fallback: []string{"5.7.44"}},
			{ID: "8.0", EOL: true, Fallback: []string{"8.0.43", "8.0.40"}},
			{ID: "8.4", LTS: true, Fallback: []string{"8.4.6", "8.4.3"}},
			{ID: "9.4", Fallback: []string{"9.4.0"}},
		},
		recipe: recipe{
			Select: `if [ "$LINE" = 5.7 ]; then
  FILE=mysql-$V-linux-glibc2.12-$M.tar.gz; FORMAT=tgz
else
  FILE=mysql-$V-linux-glibc2.17-$M.tar.xz; FORMAT=txz
fi
URLS="https://dev.mysql.com/get/Downloads/MySQL-$LINE/$FILE https://cdn.mysql.com/archives/mysql-$LINE/$FILE https://mirrors.huaweicloud.com/mysql/Downloads/MySQL-$LINE/$FILE"; SUMKIND=none; STRIP=1`,
			Deps:   map[string]string{"rhel": "libaio numactl-libs", "debian": "libnuma1"},
			Post: `[ "$FAMILY" = rhel ] && [ "${ELV:-7}" -ge 8 ] && pkg_try ncurses-compat-libs
[ "$FAMILY" = debian ] && { pkg_try libaio1 || pkg_try libaio1t64; }
ensure_user mysql; PORT=$(free_port 3306); mkdir -p "$DATA"; chown mysql:mysql "$DATA"
cat > "$PREFIX/my.cnf" <<SPEOF
[mysqld]
basedir=$PREFIX
datadir=$DATA
port=$PORT
socket=/tmp/mysql-$PORT.sock
mysqlx=OFF
bind-address=127.0.0.1
log-error=$DATA/mysqld.log
pid-file=$DATA/mysqld.pid
character-set-server=utf8mb4
[client]
socket=/tmp/mysql-$PORT.sock
port=$PORT
SPEOF
if [ -z "$(ls -A "$DATA" 2>/dev/null)" ]; then quiet "$PREFIX/bin/mysqld" --defaults-file="$PREFIX/my.cnf" --initialize-insecure --user=mysql; NEWDB=1; else info "reusing data directory $DATA"; NEWDB=0; fi`,
			Units:      []Unit{{Exec: `$PREFIX/bin/mysqld --defaults-file=$PREFIX/my.cnf`, User: "mysql"}},
			AfterStart: `if [ "$NEWDB" = 1 ]; then PW=$(gen_password); "$PREFIX/bin/mysql" --defaults-file="$PREFIX/my.cnf" -uroot -e "ALTER USER 'root'@'localhost' IDENTIFIED BY '$PW';" && { umask 077; printf '%s\n' "$PW" > "$PREFIX/.root-password"; umask 022; info "root password saved to $PREFIX/.root-password"; }; fi`,
			Port:       true,
			Version:    `"$PREFIX/bin/mysqld" --version`,
			Results:    []string{`result config "$PREFIX/my.cnf"`, `result secret "$PREFIX/.root-password"`, `result connect "$PREFIX/bin/mysql --defaults-file=$PREFIX/my.cnf -uroot -p"`},
		},
	},
	{
		ID: "mariadb", Name: "MariaDB", Category: "database", Kind: KindBinary, Website: "https://mariadb.org/",
		Summary: "MariaDB 官方二进制（清华镜像），root 通过本机 socket 认证。", SummaryEn: "Official MariaDB binaries (TUNA mirror); root authenticates over the local socket.",
		Sources: []string{"mirrors.tuna.tsinghua.edu.cn", "mirrors.aliyun.com"}, Verified: "sha256sums.txt", Req: Req{Arch: []string{"amd64", "arm64"}, MinMemoryMB: 1024, MinDiskMB: 2000}, Ports: []int{3306},
		Lines: []Line{
			{ID: "10.5", EOL: true, Fallback: []string{"10.5.27"}},
			{ID: "10.6", LTS: true, Fallback: []string{"10.6.28", "10.6.20"}},
			{ID: "10.11", LTS: true, Fallback: []string{"10.11.19", "10.11.11"}},
			{ID: "11.4", LTS: true, Fallback: []string{"11.4.13", "11.4.5"}},
			{ID: "11.8", LTS: true, Fallback: []string{"11.8.9"}},
		},
		discover: discovery{URL: "https://mirrors.tuna.tsinghua.edu.cn/mariadb/", Pattern: `"mariadb-(\d+\.\d+\.\d+)/"`, Keep: 3, AutoLine: 2, MaxLines: 3},
		recipe: recipe{
			Select: `B=https://mirrors.tuna.tsinghua.edu.cn/mariadb/mariadb-$V/bintar-linux-systemd-$M; FILE=mariadb-$V-linux-systemd-$M.tar.gz; A=https://mirrors.aliyun.com/mariadb/mariadb-$V/bintar-linux-systemd-$M; URLS="$B/$FILE $A/$FILE"; SUMS="$B/sha256sums.txt $A/sha256sums.txt"; SUMKIND=sums; FORMAT=tgz; STRIP=1`,
			Deps:   map[string]string{"rhel": "libaio numactl-libs", "debian": "libnuma1"},
			Post: `[ "$FAMILY" = rhel ] && [ "${ELV:-7}" -ge 8 ] && pkg_try ncurses-compat-libs
[ "$FAMILY" = debian ] && { pkg_try libaio1 || pkg_try libaio1t64; }
ensure_user mysql; PORT=$(free_port 3306); mkdir -p "$DATA"; chown mysql:mysql "$DATA"
cat > "$PREFIX/my.cnf" <<SPEOF
[mysqld]
basedir=$PREFIX
datadir=$DATA
port=$PORT
socket=/tmp/mariadb-$PORT.sock
bind-address=127.0.0.1
log-error=$DATA/mariadb.log
pid-file=$DATA/mariadb.pid
character-set-server=utf8mb4
[client]
socket=/tmp/mariadb-$PORT.sock
port=$PORT
SPEOF
if [ -z "$(ls -A "$DATA" 2>/dev/null)" ]; then INIT="$PREFIX/scripts/mariadb-install-db"; [ -x "$INIT" ] || INIT="$PREFIX/scripts/mysql_install_db"; quiet "$INIT" --defaults-file="$PREFIX/my.cnf" --basedir="$PREFIX" --datadir="$DATA" --user=mysql; else info "reusing data directory $DATA"; fi
MDBD="$PREFIX/bin/mariadbd"; [ -x "$MDBD" ] || MDBD="$PREFIX/bin/mysqld"`,
			Units:   []Unit{{Exec: `$MDBD --defaults-file=$PREFIX/my.cnf`, User: "mysql"}},
			Port:    true,
			Version: `"$MDBD" --version`,
			Results: []string{`result config "$PREFIX/my.cnf"`, `result connect "sudo $PREFIX/bin/mariadb --defaults-file=$PREFIX/my.cnf -uroot"`},
		},
	},
	{
		ID: "postgresql", Name: "PostgreSQL", Category: "database", Kind: KindSource, Website: "https://www.postgresql.org/",
		Summary: "从官方源码编译的 PostgreSQL，独立数据目录与服务，可与其他版本并存。", SummaryEn: "PostgreSQL built from official source with its own data directory and service; versions coexist.",
		Sources: []string{"mirrors.aliyun.com", "ftp.postgresql.org"}, Verified: "PostgreSQL SHA-256", Req: Req{MinMemoryMB: 512, MinDiskMB: 1500}, Ports: []int{5432},
		Lines: []Line{
			{ID: "13", EOL: true, Fallback: []string{"13.21"}},
			{ID: "14", Fallback: []string{"14.18", "14.15"}},
			{ID: "15", Fallback: []string{"15.13", "15.10"}},
			{ID: "16", LTS: true, Fallback: []string{"16.9", "16.6"}},
			{ID: "17", LTS: true, Fallback: []string{"17.6", "17.4"}},
			{ID: "18", Fallback: []string{"18.6"}},
		},
		discover: discovery{URL: "https://mirrors.aliyun.com/postgresql/source/", Pattern: `"v(\d+\.\d+)/"`, Keep: 3},
		recipe: recipe{
			Select: `FILE=postgresql-$V.tar.bz2; URLS="https://mirrors.aliyun.com/postgresql/source/v$V/$FILE https://ftp.postgresql.org/pub/source/v$V/$FILE"; SUMS="https://mirrors.aliyun.com/postgresql/source/v$V/$FILE.sha256 https://ftp.postgresql.org/pub/source/v$V/$FILE.sha256"; SUMKIND=file; FORMAT=tbz; STRIP=1`,
			Deps:   map[string]string{"rhel": "gcc make readline-devel zlib-devel libicu-devel bison flex perl bzip2 pkgconfig", "debian": "build-essential libreadline-dev zlib1g-dev libicu-dev bison flex perl pkg-config bzip2"},
			Build: `quiet ./configure --prefix="$PREFIX"
quiet make -j"$NPROC"
quiet make install`,
			Post: `ensure_user postgres "$DATAROOT/postgresql"; PORT=$(free_port 5432); mkdir -p "$DATA"; chown postgres "$DATA"; chmod 700 "$DATA"
if [ ! -f "$DATA/PG_VERSION" ]; then quiet su postgres -s /bin/sh -c "'$PREFIX/bin/initdb' -D '$DATA' -U postgres -E UTF8 --auth-local=peer --auth-host=scram-sha-256"; else info "reusing data directory $DATA"; fi
cat >> "$DATA/postgresql.conf" <<SPEOF
# --- server-panel ---
port = $PORT
listen_addresses = '127.0.0.1'
unix_socket_directories = '/tmp'
SPEOF`,
			Units:   []Unit{{Exec: `$PREFIX/bin/postgres -D $DATA`, User: "postgres"}},
			Port:    true,
			Version: `"$PREFIX/bin/postgres" --version`,
			Results: []string{`result config "$DATA/postgresql.conf"`, `result connect "sudo -u postgres $PREFIX/bin/psql -h /tmp -p $PORT"`},
		},
	},
	{
		ID: "mongodb", Name: "MongoDB", Category: "database", Kind: KindPackage, Website: "https://www.mongodb.com/",
		Summary: "MongoDB 社区版官方仓库（阿里云镜像）；8.0 起需要 RHEL 8+。", SummaryEn: "MongoDB Community from the official repository (Aliyun mirror); 8.0+ needs RHEL 8+.",
		Sources: []string{"mirrors.aliyun.com"}, Verified: "repository", Req: Req{Arch: []string{"amd64", "arm64"}, Families: []string{"rhel"}, MinMemoryMB: 1024, MinDiskMB: 1500, AVX: true}, Ports: []int{27017},
		Lines: []Line{
			{ID: "5.0", EOL: true, Fallback: []string{"5.0"}},
			{ID: "6.0", EOL: true, Fallback: []string{"6.0"}},
			{ID: "7.0", Fallback: []string{"7.0"}},
			{ID: "8.0", Req: Req{MinEL: 8}, Fallback: []string{"8.0"}},
		},
		recipe: recipe{
			Repo: `cat > "/etc/yum.repos.d/mongodb-org-$LINE.repo" <<SPEOF
[mongodb-org-$LINE]
name=MongoDB $LINE (Aliyun mirror)
baseurl=https://mirrors.aliyun.com/mongodb/yum/redhat/${EL:-$ELV}/mongodb-org/$LINE/$M/
gpgcheck=0
enabled=1
SPEOF`,
			Packages: map[string]string{"rhel": "mongodb-org"},
			Query:    map[string]string{"rhel": "mongodb-org-server"},
			Units:    []Unit{{Name: "mongod"}},
			Post:     `PORT=27017`,
			Port:     true,
			Version:  `mongod --version | head -n1`,
			Bin:      "mongod",
			Results:  []string{`result config "/etc/mongod.conf"`, `result data "/var/lib/mongo"`, `result connect "mongosh --port $PORT"`},
		},
	},
	// --------------------------------------------------------------- cache
	{
		ID: "redis", Name: "Redis", Category: "cache", Kind: KindSource, Website: "https://redis.io/",
		Summary: "从官方源码编译；6.0 起需要 gcc 5+，CentOS 7 会自动使用已安装的 devtoolset；随机访问密码。", SummaryEn: "Built from official source; 6.0+ needs gcc 5+ (CentOS 7 uses an installed devtoolset); random password.",
		Sources: []string{"download.redis.io"}, Verified: "none", Req: Req{MinDiskMB: 300}, Ports: []int{6379},
		Lines: []Line{
			{ID: "6.2", EOL: true, Req: Req{Gcc: 5}, Fallback: []string{"6.2.17", "6.2.16"}},
			{ID: "7.0", EOL: true, Req: Req{Gcc: 5}, Fallback: []string{"7.0.15"}},
			{ID: "7.2", LTS: true, Req: Req{Gcc: 5}, Fallback: []string{"7.2.16", "7.2.7"}},
			{ID: "7.4", LTS: true, Req: Req{Gcc: 5}, Fallback: []string{"7.4.11", "7.4.2"}},
			{ID: "8.6", Req: Req{Gcc: 5}, Fallback: []string{"8.6.7"}},
			{ID: "8.8", Req: Req{Gcc: 5}, Fallback: []string{"8.8.3"}},
			{ID: "8.10", Req: Req{Gcc: 5}, Fallback: []string{"8.10.2"}},
		},
		discover: discovery{URL: "https://download.redis.io/releases/", Pattern: `redis-(\d+\.\d+\.\d+)\.tar\.gz"`, Keep: 3, AutoLine: 2, MaxLines: 2, MinLine: "7.2"},
		recipe: recipe{
			Select: `FILE=redis-$V.tar.gz; URLS="https://mirrors.huaweicloud.com/redis/$FILE https://download.redis.io/releases/$FILE"; SUMKIND=none; FORMAT=tgz; STRIP=1`,
			Deps:   map[string]string{"rhel": "gcc make", "debian": "build-essential pkg-config"},
			Build: `quiet make -j"$NPROC"
quiet make PREFIX="$PREFIX" install
mkdir -p "$PREFIX/etc"; cp redis.conf "$PREFIX/etc/redis.conf"`,
			Post: `ensure_user redis; PORT=$(free_port 6379); mkdir -p "$DATA"; chown redis "$DATA"; PW=$(gen_password)
cat >> "$PREFIX/etc/redis.conf" <<SPEOF
# --- server-panel ---
bind 127.0.0.1
port $PORT
daemonize no
dir $DATA
logfile ""
requirepass $PW
SPEOF
chgrp redis "$PREFIX/etc/redis.conf"; chmod 640 "$PREFIX/etc/redis.conf"
umask 077; printf '%s\n' "$PW" > "$PREFIX/.password"; umask 022`,
			Units:   []Unit{{Exec: `$PREFIX/bin/redis-server $PREFIX/etc/redis.conf`, User: "redis"}},
			Bins:    []string{"bin/redis-cli"},
			Port:    true,
			Version: `"$PREFIX/bin/redis-server" --version`,
			Results: []string{`result config "$PREFIX/etc/redis.conf"`, `result secret "$PREFIX/.password"`, `result connect "redis-cli -p $PORT -a \"\$(cat $PREFIX/.password)\""`},
		},
	},
	{
		ID: "memcached", Name: "Memcached", Category: "cache", Kind: KindSource, Website: "https://memcached.org/",
		Summary: "轻量分布式内存缓存，官方源码编译，仅监听本机。", SummaryEn: "Lightweight memory cache built from source, listening on localhost.",
		Sources: []string{"memcached.org"}, Verified: "SHA-1", Req: Req{MinDiskMB: 50}, Ports: []int{11211},
		Lines: []Line{
			{ID: "1.5", EOL: true, Fallback: []string{"1.5.22"}},
			{ID: "1.6", Fallback: []string{"1.6.45", "1.6.38", "1.6.29"}},
		},
		discover: discovery{URL: "https://memcached.org/", Pattern: `memcached-(\d+\.\d+\.\d+)\.tar\.gz`, Keep: 3, AutoLine: 2, MaxLines: 1},
		recipe: recipe{
			Select: `FILE=memcached-$V.tar.gz; URLS="https://mirrors.huaweicloud.com/memcached/$FILE https://memcached.org/files/$FILE"; SUMS="https://memcached.org/files/$FILE.sha1"; SUMKIND=file; FORMAT=tgz; STRIP=1`,
			Deps:   map[string]string{"rhel": "gcc make libevent-devel", "debian": "build-essential libevent-dev"},
			Build: `quiet ./configure --prefix="$PREFIX"
quiet make -j"$NPROC"
quiet make install`,
			Post:    `ensure_user memcached; PORT=$(free_port 11211)`,
			Units:   []Unit{{Exec: `$PREFIX/bin/memcached -l 127.0.0.1 -p $PORT -m 128 -c 1024`, User: "memcached"}},
			Port:    true,
			Version: `"$PREFIX/bin/memcached" -V`,
		},
	},
	// ------------------------------------------------------------------ mq
	{
		ID: "kafka", Name: "Apache Kafka", Category: "mq", Kind: KindBinary, Website: "https://kafka.apache.org/",
		Summary: "KRaft 单节点模式（无需 ZooKeeper）；3.9 需 Java 11+，4.x 需 Java 17+。", SummaryEn: "Single-node KRaft mode (no ZooKeeper); 3.9 needs Java 11+, 4.x needs Java 17+.",
		Sources: apacheSources, Verified: "Apache SHA-512", Req: Req{MinMemoryMB: 1024, MinDiskMB: 500}, Ports: []int{9092},
		Lines: []Line{
			{ID: "3.7", EOL: true, Req: Req{Java: 11}, Fallback: []string{"3.7.2"}},
			{ID: "3.8", Req: Req{Java: 11}, Fallback: []string{"3.8.1"}},
			{ID: "3.9", LTS: true, Req: Req{Java: 11}, Fallback: []string{"3.9.1", "3.9.0"}},
			{ID: "4.1", Req: Req{Java: 17}, Fallback: []string{"4.1.2"}},
			{ID: "4.2", Req: Req{Java: 17}, Fallback: []string{"4.2.2"}},
			{ID: "4.3", Req: Req{Java: 17}, Fallback: []string{"4.3.1"}},
		},
		discover: discovery{URL: "https://mirrors.aliyun.com/apache/kafka/", Pattern: `"(\d+\.\d+\.\d+)/"`, Keep: 2, AutoLine: 2, MaxLines: 2},
		recipe: recipe{
			Select: apacheSelect("kafka/$V/kafka_2.13-$V.tgz", "tgz"),
			Post: `ensure_user kafka; PORT=$(free_port 9092); CPORT=$(free_port $((PORT+1))); mkdir -p "$DATA" "$PREFIX/logs"
CFG="$PREFIX/config/server.properties"; [ -f "$PREFIX/config/kraft/server.properties" ] && CFG="$PREFIX/config/kraft/server.properties"
sed -i -e "s#^log.dirs=.*#log.dirs=$DATA#" -e "s#^listeners=.*#listeners=PLAINTEXT://127.0.0.1:$PORT,CONTROLLER://127.0.0.1:$CPORT#" -e "s#^advertised.listeners=.*#advertised.listeners=PLAINTEXT://127.0.0.1:$PORT,CONTROLLER://127.0.0.1:$CPORT#" -e "s#^controller.quorum.voters=.*#controller.quorum.voters=1@127.0.0.1:$CPORT#" -e "s#^controller.quorum.bootstrap.servers=.*#controller.quorum.bootstrap.servers=127.0.0.1:$CPORT#" "$CFG"
if [ ! -f "$DATA/meta.properties" ]; then export JAVA_HOME; CID=$("$PREFIX/bin/kafka-storage.sh" random-uuid 2>/dev/null | tail -n1)
  "$PREFIX/bin/kafka-storage.sh" format -t "$CID" -c "$CFG" --standalone >>"$WORK/build.log" 2>&1 || quiet "$PREFIX/bin/kafka-storage.sh" format -t "$CID" -c "$CFG"; fi
chown -R kafka "$DATA" "$PREFIX/logs"`,
			Units:   []Unit{{Exec: `$PREFIX/bin/kafka-server-start.sh $CFG`, User: "kafka", Env: []string{"JAVA_HOME=$JAVA_HOME", "KAFKA_HEAP_OPTS=-Xmx512M -Xms512M", "LOG_DIR=$PREFIX/logs"}}},
			Port:    true,
			Wait:    120,
			Version: `ls "$PREFIX"/libs/kafka_2.13-*.jar 2>/dev/null | grep -v -e sources -e javadoc -e test | head -n1 | sed 's#.*/kafka_2.13-##; s#\.jar$##'`,
			Results: []string{`result config "$CFG"`, `result connect "$PREFIX/bin/kafka-topics.sh --bootstrap-server 127.0.0.1:$PORT --list"`},
		},
	},
	{
		ID: "zookeeper", Name: "Apache ZooKeeper", Category: "mq", Kind: KindBinary, Website: "https://zookeeper.apache.org/",
		Summary: "分布式协调服务，单机模式，仅监听本机。", SummaryEn: "Distributed coordination service in standalone mode on localhost.",
		Sources: apacheSources, Verified: "Apache SHA-512", Req: Req{Java: 8, MinMemoryMB: 512, MinDiskMB: 100}, Ports: []int{2181},
		Lines: []Line{
			{ID: "3.7", EOL: true, Fallback: []string{"3.7.2"}},
			{ID: "3.8", Fallback: []string{"3.8.7", "3.8.4"}},
			{ID: "3.9", Fallback: []string{"3.9.6", "3.9.3"}},
		},
		discover: discovery{URL: "https://mirrors.aliyun.com/apache/zookeeper/", Pattern: `zookeeper-(\d+\.\d+\.\d+)/"`, Keep: 2, AutoLine: 2, MaxLines: 3},
		recipe: recipe{
			Select: apacheSelect("zookeeper/zookeeper-$V/apache-zookeeper-$V-bin.tar.gz", "tgz"),
			Post: `ensure_user zookeeper; PORT=$(free_port 2181); mkdir -p "$DATA" "$PREFIX/logs"
cat > "$PREFIX/conf/zoo.cfg" <<SPEOF
tickTime=2000
initLimit=10
syncLimit=5
dataDir=$DATA
clientPort=$PORT
clientPortAddress=127.0.0.1
admin.enableServer=false
4lw.commands.whitelist=srvr,ruok,mntr
SPEOF
chown -R zookeeper "$DATA" "$PREFIX/logs"`,
			Units:   []Unit{{Exec: `$PREFIX/bin/zkServer.sh start-foreground`, User: "zookeeper", Env: []string{"JAVA_HOME=$JAVA_HOME", "ZOO_LOG_DIR=$PREFIX/logs"}}},
			Port:    true,
			Version: `ls "$PREFIX"/lib/zookeeper-[0-9]*.jar | head -n1 | sed 's#.*/zookeeper-##; s#\.jar$##'`,
			Results: []string{`result config "$PREFIX/conf/zoo.cfg"`, `result connect "$PREFIX/bin/zkCli.sh -server 127.0.0.1:$PORT"`},
		},
	},
	{
		ID: "rocketmq", Name: "Apache RocketMQ", Category: "mq", Kind: KindBinary, Website: "https://rocketmq.apache.org/",
		Summary: "NameServer + Broker 两个服务，堆内存已调小以适配小内存主机。", SummaryEn: "NameServer and Broker services with heap sizes reduced for small hosts.",
		Sources: apacheSources, Verified: "Apache SHA-512", Req: Req{Java: 8, MinMemoryMB: 2048, MinDiskMB: 500}, Ports: []int{9876, 10911},
		Lines: []Line{
			{ID: "4.9", EOL: true, Fallback: []string{"4.9.7"}},
			{ID: "5", Fallback: []string{"5.5.1", "5.3.2", "5.3.1"}},
		},
		discover: discovery{URL: "https://mirrors.aliyun.com/apache/rocketmq/", Pattern: `"([45]\.\d+\.\d+)/"`, Keep: 3, AutoLine: 1, MaxLines: 2},
		recipe: recipe{
			Select: apacheSelect("rocketmq/$V/rocketmq-all-$V-bin-release.zip", "zip"),
			Post: `ensure_user rocketmq "$DATA"; PORT=$(free_port 9876); BPORT=$(free_port 10911); mkdir -p "$DATA"; chown rocketmq "$DATA"
sed -i -E 's/-Xms[0-9]+[gm] -Xmx[0-9]+[gm]( -Xmn[0-9]+[gm])?/-Xms256m -Xmx256m -Xmn128m/' "$PREFIX/bin/runserver.sh" "$PREFIX/bin/runbroker.sh"
cat >> "$PREFIX/conf/broker.conf" <<SPEOF
namesrvAddr=127.0.0.1:$PORT
brokerIP1=127.0.0.1
listenPort=$BPORT
storePathRootDir=$DATA/store
SPEOF`,
			Units: []Unit{
				{Suffix: "namesrv", Exec: `$PREFIX/bin/mqnamesrv`, User: "rocketmq", Env: []string{"JAVA_HOME=$JAVA_HOME", "ROCKETMQ_HOME=$PREFIX", "HOME=$DATA"}},
				{Suffix: "broker", Exec: `$PREFIX/bin/mqbroker -n 127.0.0.1:$PORT -c $PREFIX/conf/broker.conf`, User: "rocketmq", Env: []string{"JAVA_HOME=$JAVA_HOME", "ROCKETMQ_HOME=$PREFIX", "HOME=$DATA"}},
			},
			Port:    true,
			Wait:    120,
			Version: `echo "$V"`,
			Results: []string{`result config "$PREFIX/conf/broker.conf"`, `result connect "NameServer 127.0.0.1:$PORT, Broker 127.0.0.1:$BPORT"`},
		},
	},
	{
		ID: "activemq", Name: "Apache ActiveMQ", Category: "mq", Kind: KindBinary, Website: "https://activemq.apache.org/",
		Summary: "经典 JMS 消息代理（仅启用 OpenWire），Web 控制台仅监听本机。", SummaryEn: "Classic JMS broker (OpenWire only); the web console listens on localhost.",
		Sources: apacheSources, Verified: "Apache SHA-512", Req: Req{MinMemoryMB: 1024, MinDiskMB: 200}, Ports: []int{61616, 8161},
		Lines: []Line{
			{ID: "5", Req: Req{Java: 11}, Fallback: []string{"5.19.11"}},
			{ID: "6", Req: Req{Java: 17}, Fallback: []string{"6.3.2"}},
		},
		discover: discovery{URL: "https://mirrors.aliyun.com/apache/activemq/", Pattern: `"([56]\.\d+\.\d+)/"`, Keep: 1, AutoLine: 1, MaxLines: 2},
		recipe: recipe{
			Select: apacheSelect("activemq/$V/apache-activemq-$V-bin.tar.gz", "tgz"),
			Post: `ensure_user activemq; PORT=$(free_port 61616); WPORT=$(free_port 8161)
sed -i -e '/name="\(amqp\|stomp\|mqtt\|ws\)"/d' -e "s#0.0.0.0:61616#127.0.0.1:$PORT#" "$PREFIX/conf/activemq.xml"
sed -i "s#<property name=\"port\" value=\"8161\"/>#<property name=\"port\" value=\"$WPORT\"/>#" "$PREFIX/conf/jetty.xml"
chown -R activemq "$PREFIX/data" "$PREFIX/conf"`,
			Units:   []Unit{{Exec: `$PREFIX/bin/activemq console`, User: "activemq", Env: []string{"JAVA_HOME=$JAVA_HOME", "ACTIVEMQ_OPTS_MEMORY=-Xms128M -Xmx512M"}}},
			Port:    true,
			Wait:    120,
			Version: `echo "$V"`,
			Results: []string{`result config "$PREFIX/conf/activemq.xml"`, `result url "http://127.0.0.1:$WPORT/admin"`, `result note "Web 控制台默认账号 admin/admin，请立即修改 conf/users.properties"`, `result noteEn "The web console defaults to admin/admin; change conf/users.properties"`},
		},
	},
	// -------------------------------------------------------------- search
	{
		ID: "elasticsearch", Name: "Elasticsearch", Category: "search", Kind: KindBinary, Website: "https://www.elastic.co/elasticsearch",
		Summary: "自带 JDK 的官方发行版，单节点模式，仅监听本机，自动设置 vm.max_map_count。", SummaryEn: "Official distribution with bundled JDK, single-node, localhost only; vm.max_map_count is set automatically.",
		Sources: []string{"repo.huaweicloud.com", "artifacts.elastic.co"}, Verified: "Elastic SHA-512", Req: Req{Arch: amdArm, MinMemoryMB: 2048, MinDiskMB: 2500}, Ports: []int{9200},
		Lines: []Line{
			{ID: "7", EOL: true, Fallback: []string{"7.17.26", "7.15.1"}},
			{ID: "8", LTS: true, Fallback: []string{"8.17.2", "8.9.2"}},
			{ID: "9", Fallback: []string{"9.2.3"}},
		},
		discover: discovery{URL: "https://repo.huaweicloud.com/elasticsearch/", Pattern: `"(\d+\.\d+\.\d+)/"`, Keep: 2, AutoLine: 1, MaxLines: 3, MinLine: "7"},
		recipe: recipe{
			Select: `B=https://repo.huaweicloud.com/elasticsearch/$V; E=https://artifacts.elastic.co/downloads/elasticsearch; FILE=elasticsearch-$V-linux-$M.tar.gz
URLS="$B/$FILE $E/$FILE"; SUMS="$B/$FILE.sha512 $E/$FILE.sha512"; SUMKIND=file; FORMAT=tgz; STRIP=1`,
			Post: `ensure_user elasticsearch; PORT=$(free_port 9200); TPORT=$(free_port 9300); mkdir -p "$DATA/data" "$DATA/logs" "$PREFIX/config/jvm.options.d"
sysctl -w vm.max_map_count=262144 >/dev/null 2>&1; echo 'vm.max_map_count=262144' > /etc/sysctl.d/99-server-panel-elasticsearch.conf
cat >> "$PREFIX/config/elasticsearch.yml" <<SPEOF
# --- server-panel ---
cluster.name: server-panel
path.data: $DATA/data
path.logs: $DATA/logs
network.host: 127.0.0.1
http.port: $PORT
transport.port: $TPORT
discovery.type: single-node
xpack.security.enabled: false
SPEOF
printf -- '-Xms512m\n-Xmx512m\n' > "$PREFIX/config/jvm.options.d/server-panel-heap.options"
chown -R elasticsearch "$PREFIX" "$DATA"`,
			Units:   []Unit{{Exec: `$PREFIX/bin/elasticsearch`, User: "elasticsearch", Extra: []string{"LimitNPROC=4096", "LimitMEMLOCK=infinity", "TimeoutStartSec=300"}}},
			Port:    true,
			Wait:    180,
			Version: `curl -s "http://127.0.0.1:$PORT" | grep -m1 '"number"' | tr -d ' ",' | sed 's/number://'`,
			Results: []string{`result config "$PREFIX/config/elasticsearch.yml"`, `result url "http://127.0.0.1:$PORT/"`, `result note "已关闭 X-Pack 安全认证且仅监听 127.0.0.1；开放到网络前请启用认证"`, `result noteEn "X-Pack security is off and it listens on 127.0.0.1 only; enable security before exposing it"`},
		},
	},
	// ---------------------------------------------------------- monitoring
	{
		ID: "prometheus", Name: "Prometheus", Category: "monitoring", Kind: KindBinary, Website: "https://prometheus.io/",
		Summary: "时序数据库与指标采集（清华镜像最新版），仅监听本机。", SummaryEn: "Metrics collection and TSDB (latest release from the TUNA mirror), localhost only.",
		Sources: []string{"mirrors.tuna.tsinghua.edu.cn", "github.com"}, Verified: "sha256sums.txt", Req: Req{Arch: amdArm, MinMemoryMB: 512, MinDiskMB: 500}, Ports: []int{9090},
		Lines: []Line{
			{ID: "2.55", LTS: true, Fallback: []string{"2.55.1"}},
			{ID: "3", Fallback: []string{"3.13.4", "3.2.1"}},
		},
		discover: discovery{URL: "https://mirrors.tuna.tsinghua.edu.cn/github-release/prometheus/prometheus/LatestRelease/", Pattern: `prometheus-(\d+\.\d+\.\d+)\.linux-amd64\.tar\.gz`, Keep: 2, AutoLine: 1, MaxLines: 2},
		recipe: recipe{
			Select: `B=https://mirrors.tuna.tsinghua.edu.cn/github-release/prometheus/prometheus/LatestRelease; G=https://github.com/prometheus/prometheus/releases/download/v$V; FILE=prometheus-$V.linux-$A.tar.gz; URLS="$B/$FILE $G/$FILE"; SUMS="$B/sha256sums.txt $G/sha256sums.txt"; SUMKIND=sums; FORMAT=tgz; STRIP=1`,
			Post: `ensure_user prometheus; PORT=$(free_port 9090); mkdir -p "$DATA"; chown prometheus "$DATA"
sed -i "s/localhost:9090/localhost:$PORT/" "$PREFIX/prometheus.yml"`,
			Units:   []Unit{{Exec: `$PREFIX/prometheus --config.file=$PREFIX/prometheus.yml --storage.tsdb.path=$DATA --web.listen-address=127.0.0.1:$PORT`, User: "prometheus"}},
			Port:    true,
			Version: `"$PREFIX/prometheus" --version 2>&1 | head -n1`,
			Results: []string{`result config "$PREFIX/prometheus.yml"`, `result url "http://127.0.0.1:$PORT/"`},
		},
	},
	{
		ID: "grafana", Name: "Grafana", Category: "monitoring", Kind: KindBinary, Website: "https://grafana.com/",
		Summary: "指标可视化与告警平台，默认账号 admin/admin（首次登录强制修改）。", SummaryEn: "Dashboards and alerting; first login is admin/admin and must be changed.",
		Sources: []string{"dl.grafana.com"}, Verified: "Grafana SHA-256", Req: Req{Arch: amdArm, MinMemoryMB: 512, MinDiskMB: 600}, Ports: []int{3000},
		Lines: []Line{
			{ID: "10", EOL: true, Fallback: []string{"10.4.15"}},
			{ID: "11", LTS: true, Fallback: []string{"11.5.2", "11.4.0"}},
			{ID: "12", Fallback: []string{"12.1.0"}},
		},
		discover: discovery{URL: "https://grafana.com/api/grafana/versions", Pattern: `"version":"(\d+\.\d+\.\d+)"`, Keep: 3, AutoLine: 1, MaxLines: 3},
		recipe: recipe{
			Select: `FILE=grafana-$V.linux-$A.tar.gz; URLS="https://dl.grafana.com/oss/release/$FILE"; SUMS="https://dl.grafana.com/oss/release/$FILE.sha256"; SUMKIND=file; FORMAT=tgz; STRIP=1`,
			Post: `ensure_user grafana; PORT=$(free_port 3000); mkdir -p "$DATA/log" "$DATA/plugins"
cat > "$PREFIX/conf/custom.ini" <<SPEOF
[server]
http_port = $PORT
[paths]
data = $DATA
logs = $DATA/log
plugins = $DATA/plugins
SPEOF
chown -R grafana "$DATA"
GEXEC="$PREFIX/bin/grafana server"; [ -x "$PREFIX/bin/grafana" ] || GEXEC="$PREFIX/bin/grafana-server"`,
			Units:   []Unit{{Exec: `$GEXEC --homepath $PREFIX --config $PREFIX/conf/custom.ini`, User: "grafana", WorkDir: "$PREFIX"}},
			Port:    true,
			Wait:    90,
			Version: `"$PREFIX/bin/grafana" --version 2>/dev/null || "$PREFIX/bin/grafana-server" -v`,
			Results: []string{`result config "$PREFIX/conf/custom.ini"`, `result url "http://{host}:$PORT/"`, `result note "默认账号 admin / admin，首次登录需修改密码"`, `result noteEn "Default login admin / admin; change it at first login"`},
		},
	},
	// -------------------------------------------------------------- devops
	{
		ID: "jenkins", Name: "Jenkins", Category: "devops", Kind: KindBinary, Website: "https://www.jenkins.io/",
		Summary: "Jenkins LTS（清华镜像），需要 Java 21+；初始管理员密码文件会在结果中给出。", SummaryEn: "Jenkins LTS (TUNA mirror), needs Java 21+; the initial admin password file is listed in the result.",
		Sources: []string{"mirrors.tuna.tsinghua.edu.cn"}, Verified: "Jenkins SHA-256", Req: Req{Java: 21, MinMemoryMB: 1024, MinDiskMB: 1000}, Ports: []int{8080},
		Lines:     []Line{{ID: "lts", Label: "LTS", Fallback: []string{"2.580.1"}}},
		discover:  discovery{URL: "https://mirrors.tuna.tsinghua.edu.cn/jenkins/war-stable/", Pattern: `"(\d+\.\d+\.\d+)/"`, Keep: 3, LineOf: func(string) string { return "lts" }},
		versionRE: regexp.MustCompile(`^\d+\.\d+\.\d+$`),
		recipe: recipe{
			Select: `B=https://mirrors.tuna.tsinghua.edu.cn/jenkins/war-stable/$V; FILE=jenkins.war; URLS="$B/jenkins.war https://get.jenkins.io/war-stable/$V/jenkins.war"; SUMS="$B/jenkins.war.sha256"; SUMKIND=file; FORMAT=war`,
			Post:   `ensure_user jenkins "$DATA"; PORT=$(free_port 8080); mkdir -p "$DATA"; chown jenkins "$DATA"`,
			Units:  []Unit{{Exec: `$JAVA_HOME/bin/java -Xmx512m -Djava.awt.headless=true -jar $PREFIX/lib/jenkins.war --httpPort=$PORT`, User: "jenkins", Env: []string{"JENKINS_HOME=$DATA"}}},
			Port:   true,
			Wait:   240,
			AfterStart: `i=0; while [ $i -lt 60 ] && [ ! -f "$DATA/secrets/initialAdminPassword" ]; do sleep 2; i=$((i+1)); done
[ -f "$DATA/secrets/initialAdminPassword" ] && result secret "$DATA/secrets/initialAdminPassword"`,
			Version: `unzip -p "$PREFIX/lib/jenkins.war" META-INF/MANIFEST.MF 2>/dev/null | grep -m1 Jenkins-Version | tr -d '\r' || echo "$V"`,
			Results: []string{`result url "http://{host}:$PORT/"`},
		},
	},
	{
		ID: "gitea", Name: "Gitea", Category: "devops", Kind: KindBinary, Website: "https://about.gitea.com/",
		Summary: "轻量自托管 Git 服务（SQLite），安装后在浏览器完成初始化向导。", SummaryEn: "Lightweight self-hosted Git (SQLite); finish the setup wizard in the browser.",
		Sources: []string{"dl.gitea.com"}, Verified: "Gitea SHA-256", Req: Req{Arch: amdArm, MinMemoryMB: 512, MinDiskMB: 300}, Ports: []int{3000},
		Lines: []Line{
			{ID: "1.21", EOL: true, Fallback: []string{"1.21.11"}},
			{ID: "1.22", Fallback: []string{"1.22.6"}},
			{ID: "1.23", LTS: true, Fallback: []string{"1.23.4"}},
			{ID: "1.27", Fallback: []string{"1.27.3"}},
		},
		discover: discovery{URL: "https://dl.gitea.com/gitea/", Pattern: `(\d+\.\d+\.\d+)/"`, Keep: 2, AutoLine: 2, MaxLines: 3},
		recipe: recipe{
			Select: `B=https://dl.gitea.com/gitea/$V; H=https://mirrors.huaweicloud.com/gitea/$V; FILE=gitea-$V-linux-$A.xz; URLS="$H/$FILE $B/$FILE"; SUMS="$B/$FILE.sha256 $H/$FILE.sha256"; SUMKIND=file; FORMAT=xz; RAWNAME=gitea`,
			Deps:   map[string]string{"rhel": "git", "debian": "git"},
			Post: `id git >/dev/null 2>&1 || useradd --system --home-dir "$DATA" --shell /bin/bash git
PORT=$(free_port 3000); mkdir -p "$DATA/custom/conf" "$DATA/data"
[ -f "$DATA/custom/conf/app.ini" ] || cat > "$DATA/custom/conf/app.ini" <<SPEOF
[server]
HTTP_PORT = $PORT
[database]
DB_TYPE = sqlite3
PATH = $DATA/data/gitea.db
[security]
INSTALL_LOCK = false
SPEOF
chown -R git "$DATA"`,
			Units:   []Unit{{Exec: `$PREFIX/bin/gitea web --config $DATA/custom/conf/app.ini`, User: "git", WorkDir: "$DATA", Env: []string{"GITEA_WORK_DIR=$DATA", "HOME=$DATA", "USER=git"}}},
			Port:    true,
			Version: `"$PREFIX/bin/gitea" --version`,
			Results: []string{`result config "$DATA/custom/conf/app.ini"`, `result url "http://{host}:$PORT/"`},
		},
	},
	{
		ID: "consul", Name: "Consul", Category: "devops", Kind: KindBinary, Website: "https://www.consul.io/",
		Summary: "服务发现与配置中心，单节点 server 模式，UI 仅监听本机。", SummaryEn: "Service discovery and configuration; single-node server with the UI on localhost.",
		Sources: []string{"releases.hashicorp.com"}, Verified: "SHA256SUMS", Req: Req{Arch: amdArm, MinMemoryMB: 256, MinDiskMB: 300}, Ports: []int{8500},
		Lines: []Line{
			{ID: "1.18", EOL: true, Fallback: []string{"1.18.6"}},
			{ID: "1.20", LTS: true, Fallback: []string{"1.20.4"}},
			{ID: "2.0", Fallback: []string{"2.0.4"}},
		},
		discover: discovery{URL: "https://releases.hashicorp.com/consul/", Pattern: `consul_(\d+\.\d+\.\d+)<`, Keep: 2, AutoLine: 2, MaxLines: 3},
		recipe: recipe{
			Select:  `B=https://releases.hashicorp.com/consul/$V; H=https://mirrors.huaweicloud.com/hashicorp/consul/$V; FILE=consul_${V}_linux_$A.zip; URLS="$H/$FILE $B/$FILE"; SUMS="$B/consul_${V}_SHA256SUMS $H/consul_${V}_SHA256SUMS"; SUMKIND=sums; FORMAT=zip; STRIP=0`,
			Post:    `mkdir -p "$PREFIX/bin"; mv "$PREFIX/consul" "$PREFIX/bin/consul"; ensure_user consul; PORT=$(free_port 8500); mkdir -p "$DATA"; chown consul "$DATA"`,
			Units:   []Unit{{Exec: `$PREFIX/bin/consul agent -server -bootstrap-expect=1 -ui -data-dir=$DATA -bind=127.0.0.1 -client=127.0.0.1 -http-port=$PORT -dns-port=-1`, User: "consul", Extra: []string{"KillSignal=SIGINT"}}},
			Bins:    []string{"bin/consul"},
			Port:    true,
			Version: `"$PREFIX/bin/consul" version | head -n1`,
			Results: []string{`result url "http://127.0.0.1:$PORT/ui/"`},
		},
	},
	// ------------------------------------------------------------- storage
	{
		ID: "minio", Name: "MinIO", Category: "storage", Kind: KindBinary, Website: "https://min.io/",
		Summary: "S3 兼容对象存储（MinIO 中国镜像最新版），管理员凭据随机生成并保存在环境文件。", SummaryEn: "S3-compatible object storage (latest from the MinIO China mirror); random admin credentials in an env file.",
		Sources: []string{"dl.minio.org.cn"}, Verified: "sha256sum", Req: Req{Arch: amdArm, MinMemoryMB: 512, MinDiskMB: 500}, Ports: []int{9000, 9001},
		Lines: []Line{{ID: "latest", Label: "最新 / latest", Fallback: []string{"latest"}}},
		recipe: recipe{
			Select: `B=https://dl.minio.org.cn/server/minio/release/linux-$A; FILE=minio; URLS="$B/minio"; SUMS="$B/minio.sha256sum"; SUMKIND=file; FORMAT=raw; RAWNAME=minio`,
			Post: `ensure_user minio; PORT=$(free_port 9000); CPORT=$(free_port $((PORT+1))); mkdir -p "$DATA"; chown minio "$DATA"
if [ ! -f "$PREFIX/minio.env" ]; then umask 027; printf 'MINIO_ROOT_USER=admin\nMINIO_ROOT_PASSWORD=%s\n' "$(gen_password)" > "$PREFIX/minio.env"; umask 022; chgrp minio "$PREFIX/minio.env"; fi`,
			Units:   []Unit{{Exec: `$PREFIX/bin/minio server $DATA --address :$PORT --console-address :$CPORT`, User: "minio", Extra: []string{"EnvironmentFile=$PREFIX/minio.env"}}},
			Bins:    []string{"bin/minio"},
			Port:    true,
			Version: `"$PREFIX/bin/minio" --version | head -n1`,
			Results: []string{`result url "http://{host}:$CPORT/"`, `result secret "$PREFIX/minio.env"`, `result connect "S3 API http://{host}:$PORT"`},
		},
	},
	// ------------------------------------------------------ extended OSS
	{
		ID: "valkey", Name: "Valkey", Category: "cache", Kind: KindSource, Website: "https://valkey.io/",
		Summary: "Linux 基金会主导的开源 Redis 分支，协议与生态完全兼容，源码编译并自动生成访问密码。", SummaryEn: "Linux Foundation open-source Redis fork, drop-in compatible, built from source with a random password.",
		Sources: []string{"github.com"}, Verified: "none", Req: Req{MinDiskMB: 350}, Ports: []int{6379},
		Lines: []Line{
			{ID: "7.2", LTS: true, Req: Req{Gcc: 5}, Fallback: []string{"7.2.8"}},
			{ID: "8.0", LTS: true, Req: Req{Gcc: 5}, Fallback: []string{"8.0.3", "8.0.2"}},
			{ID: "8.1", Req: Req{Gcc: 5}, Fallback: []string{"8.1.1"}},
		},
		recipe: recipe{
			Select: `FILE=valkey-$V.tar.gz; URLS="https://github.com/valkey-io/valkey/archive/refs/tags/$V.tar.gz"; SUMKIND=none; FORMAT=tgz; STRIP=1`,
			Deps:   map[string]string{"rhel": "gcc make", "debian": "build-essential pkg-config"},
			Build: `quiet make -j"$NPROC"
quiet make PREFIX="$PREFIX" install
mkdir -p "$PREFIX/etc"; cp valkey.conf "$PREFIX/etc/valkey.conf"`,
			Post: `ensure_user valkey; PORT=$(free_port 6379); mkdir -p "$DATA"; chown valkey "$DATA"; PW=$(gen_password)
cat >> "$PREFIX/etc/valkey.conf" <<SPEOF
# --- server-panel ---
bind 127.0.0.1
port $PORT
daemonize no
dir $DATA
logfile ""
requirepass $PW
SPEOF
chgrp valkey "$PREFIX/etc/valkey.conf"; chmod 640 "$PREFIX/etc/valkey.conf"
umask 077; printf '%s\n' "$PW" > "$PREFIX/.password"; umask 022`,
			Units:   []Unit{{Exec: `$PREFIX/bin/valkey-server $PREFIX/etc/valkey.conf`, User: "valkey"}},
			Bins:    []string{"bin/valkey-cli"},
			Port:    true,
			Version: `"$PREFIX/bin/valkey-server" --version`,
			Results: []string{`result config "$PREFIX/etc/valkey.conf"`, `result secret "$PREFIX/.password"`, `result connect "valkey-cli -p $PORT -a \"\$(cat $PREFIX/.password)\""`},
		},
	},
	{
		ID: "traefik", Name: "Traefik", Category: "web", Kind: KindBinary, Website: "https://traefik.io/",
		Summary: "云原生反向代理与边缘路由，支持自动 TLS、动态配置与本地 Dashboard。", SummaryEn: "Cloud-native reverse proxy and edge router with automatic TLS and local dashboard.",
		Sources: []string{"github.com"}, Verified: "checksums.txt", Req: Req{Arch: amdArm, MinDiskMB: 200}, Ports: []int{8080},
		Lines: []Line{
			{ID: "2.11", LTS: true, Fallback: []string{"2.11.21"}},
			{ID: "3.2", Fallback: []string{"3.2.6"}},
			{ID: "3.3", Fallback: []string{"3.3.4"}},
		},
		recipe: recipe{
			Select: `G=https://github.com/traefik/traefik/releases/download/v$V; FILE=traefik_v${V}_linux_$A.tar.gz; URLS="$G/$FILE"; SUMS="$G/traefik_v${V}_checksums.txt"; SUMKIND=sums; FORMAT=tgz; STRIP=0`,
			Post: `mkdir -p "$PREFIX/bin" "$PREFIX/etc"; [ -f "$PREFIX/traefik" ] && mv "$PREFIX/traefik" "$PREFIX/bin/traefik"
ensure_user traefik; PORT=$(free_port 8080)
cat > "$PREFIX/etc/traefik.yml" <<SPEOF
api:
  dashboard: true
  insecure: true
entryPoints:
  traefik:
    address: "127.0.0.1:$PORT"
SPEOF`,
			Units:   []Unit{{Exec: `$PREFIX/bin/traefik --configFile=$PREFIX/etc/traefik.yml`, User: "traefik"}},
			Bins:    []string{"bin/traefik"},
			Port:    true,
			Version: `"$PREFIX/bin/traefik" version | head -n1`,
			Results: []string{`result config "$PREFIX/etc/traefik.yml"`, `result url "http://127.0.0.1:$PORT/dashboard/"`},
		},
	},
	{
		ID: "nats", Name: "NATS Server", Category: "mq", Kind: KindBinary, Website: "https://nats.io/",
		Summary: "云原生超轻量高性能消息系统（内置 JetStream 持久化与 HTTP 监控端口）。", SummaryEn: "Lightweight, high-performance cloud-native messaging system with JetStream enabled.",
		Sources: []string{"github.com"}, Verified: "SHA256SUMS", Req: Req{Arch: amdArm, MinDiskMB: 150}, Ports: []int{4222, 8222},
		Lines: []Line{
			{ID: "2.9", EOL: true, Fallback: []string{"2.9.25"}},
			{ID: "2.10", LTS: true, Fallback: []string{"2.10.26"}},
			{ID: "2.11", Fallback: []string{"2.11.1"}},
		},
		recipe: recipe{
			Select: `G=https://github.com/nats-io/nats-server/releases/download/v$V; FILE=nats-server-v$V-linux-$A.tar.gz; URLS="$G/$FILE"; SUMS="$G/SHA256SUMS"; SUMKIND=sums; FORMAT=tgz; STRIP=1`,
			Post: `mkdir -p "$PREFIX/bin" "$PREFIX/etc"; [ -f "$PREFIX/nats-server" ] && mv "$PREFIX/nats-server" "$PREFIX/bin/nats-server"
ensure_user nats; PORT=$(free_port 4222); MPORT=$(free_port 8222); mkdir -p "$DATA"; chown nats "$DATA"
cat > "$PREFIX/etc/nats.conf" <<SPEOF
listen: 127.0.0.1:$PORT
http: 127.0.0.1:$MPORT
jetstream {
  store_dir: "$DATA"
}
SPEOF`,
			Units:   []Unit{{Exec: `$PREFIX/bin/nats-server -c $PREFIX/etc/nats.conf`, User: "nats"}},
			Bins:    []string{"bin/nats-server"},
			Port:    true,
			Version: `"$PREFIX/bin/nats-server" -v`,
			Results: []string{`result config "$PREFIX/etc/nats.conf"`, `result url "http://127.0.0.1:$MPORT/"`, `result connect "nats://127.0.0.1:$PORT"`},
		},
	},
	{
		ID: "etcd", Name: "etcd", Category: "database", Kind: KindBinary, Website: "https://etcd.io/",
		Summary: "高可用分布式键值存储（Kubernetes 核心组件），单节点模式仅监听本机。", SummaryEn: "Distributed reliable key-value store (backing Kubernetes), standalone on localhost.",
		Sources: []string{"github.com"}, Verified: "SHA256SUMS", Req: Req{Arch: amdArm, MinMemoryMB: 256, MinDiskMB: 300}, Ports: []int{2379},
		Lines: []Line{
			{ID: "3.4", EOL: true, Fallback: []string{"3.4.35"}},
			{ID: "3.5", LTS: true, Fallback: []string{"3.5.19", "3.5.17"}},
			{ID: "3.6", Fallback: []string{"3.6.0"}},
		},
		recipe: recipe{
			Select: `G=https://github.com/etcd-io/etcd/releases/download/v$V; FILE=etcd-v$V-linux-$A.tar.gz; URLS="$G/$FILE"; SUMS="$G/SHA256SUMS"; SUMKIND=sums; FORMAT=tgz; STRIP=1`,
			Post: `mkdir -p "$PREFIX/bin"; for b in etcd etcdctl etcdutl; do [ -f "$PREFIX/$b" ] && mv "$PREFIX/$b" "$PREFIX/bin/$b"; done
ensure_user etcd; PORT=$(free_port 2379); PPORT=$(free_port $((PORT+1))); mkdir -p "$DATA"; chown etcd "$DATA"`,
			Units:   []Unit{{Exec: `$PREFIX/bin/etcd --name sp-node --data-dir $DATA --listen-client-urls http://127.0.0.1:$PORT --advertise-client-urls http://127.0.0.1:$PORT --listen-peer-urls http://127.0.0.1:$PPORT`, User: "etcd"}},
			Bins:    []string{"bin/etcd", "bin/etcdctl"},
			Port:    true,
			Version: `"$PREFIX/bin/etcd" --version | head -n1`,
			Results: []string{`result connect "$PREFIX/bin/etcdctl --endpoints=http://127.0.0.1:$PORT endpoint health"`},
		},
	},
	{
		ID: "victoriametrics", Name: "VictoriaMetrics", Category: "monitoring", Kind: KindBinary, Website: "https://victoriametrics.com/",
		Summary: "超高性能、低内存占用的开源时序数据库，完全兼容 Prometheus 查询与远程写入。", SummaryEn: "Fast, low-memory open-source time-series database compatible with Prometheus.",
		Sources: []string{"github.com"}, Verified: "checksums", Req: Req{Arch: amdArm, MinMemoryMB: 256, MinDiskMB: 500}, Ports: []int{8428},
		Lines: []Line{
			{ID: "1.102", LTS: true, Fallback: []string{"1.102.12"}},
			{ID: "1.110", Fallback: []string{"1.110.0"}},
			{ID: "1.114", Fallback: []string{"1.114.0"}},
		},
		recipe: recipe{
			Select: `G=https://github.com/VictoriaMetrics/VictoriaMetrics/releases/download/v$V; FILE=victoria-metrics-linux-$A-v$V.tar.gz; URLS="$G/$FILE"; SUMS="$G/victoria-metrics-linux-$A-v${V}_checksums.txt"; SUMKIND=sums; FORMAT=tgz; STRIP=0`,
			Post: `mkdir -p "$PREFIX/bin"; [ -f "$PREFIX/victoria-metrics-prod" ] && mv "$PREFIX/victoria-metrics-prod" "$PREFIX/bin/victoria-metrics-prod"
ensure_user victoriametrics; PORT=$(free_port 8428); mkdir -p "$DATA"; chown victoriametrics "$DATA"`,
			Units:   []Unit{{Exec: `$PREFIX/bin/victoria-metrics-prod -storageDataPath=$DATA -httpListenAddr=127.0.0.1:$PORT`, User: "victoriametrics"}},
			Bins:    []string{"bin/victoria-metrics-prod"},
			Port:    true,
			Version: `"$PREFIX/bin/victoria-metrics-prod" --version | head -n1`,
			Results: []string{`result url "http://127.0.0.1:$PORT/vmui"`},
		},
	},
	{
		ID: "alertmanager", Name: "Alertmanager", Category: "monitoring", Kind: KindBinary, Website: "https://prometheus.io/docs/alerting/latest/alertmanager/",
		Summary: "Prometheus 生态告警去重、分组与多通道通知路由器，仅监听本机。", SummaryEn: "Alert deduplication, grouping and notification router for Prometheus, localhost only.",
		Sources: []string{"github.com"}, Verified: "sha256sums.txt", Req: Req{Arch: amdArm, MinMemoryMB: 128, MinDiskMB: 200}, Ports: []int{9093},
		Lines: []Line{
			{ID: "0.26", EOL: true, Fallback: []string{"0.26.0"}},
			{ID: "0.27", Fallback: []string{"0.27.0"}},
			{ID: "0.28", Fallback: []string{"0.28.1"}},
		},
		recipe: recipe{
			Select: `G=https://github.com/prometheus/alertmanager/releases/download/v$V; FILE=alertmanager-$V.linux-$A.tar.gz; URLS="$G/$FILE"; SUMS="$G/sha256sums.txt"; SUMKIND=sums; FORMAT=tgz; STRIP=1`,
			Post: `ensure_user alertmanager; PORT=$(free_port 9093); mkdir -p "$DATA"; chown alertmanager "$DATA"`,
			Units:   []Unit{{Exec: `$PREFIX/alertmanager --config.file=$PREFIX/alertmanager.yml --storage.path=$DATA --web.listen-address=127.0.0.1:$PORT`, User: "alertmanager"}},
			Port:    true,
			Version: `"$PREFIX/alertmanager" --version 2>&1 | head -n1`,
			Results: []string{`result config "$PREFIX/alertmanager.yml"`, `result url "http://127.0.0.1:$PORT/"`},
		},
	},
	{
		ID: "meilisearch", Name: "Meilisearch", Category: "search", Kind: KindBinary, Website: "https://www.meilisearch.com/",
		Summary: "Rust 编写的毫秒级开源全文搜索引擎，容错拼写检索，自动生成 Master Key。", SummaryEn: "Lightning-fast, typo-tolerant open-source full-text search engine in Rust with auto-generated master key.",
		Sources: []string{"github.com"}, Verified: "none", Req: Req{Arch: amdArm, MinMemoryMB: 512, MinDiskMB: 500}, Ports: []int{7700},
		Lines: []Line{
			{ID: "1.10", Fallback: []string{"1.10.3"}},
			{ID: "1.12", LTS: true, Fallback: []string{"1.12.8"}},
			{ID: "1.13", Fallback: []string{"1.13.3"}},
		},
		recipe: recipe{
			Select: `MA=$A; [ "$A" = arm64 ] && MA=aarch64; FILE=meilisearch-linux-$MA; URLS="https://github.com/meilisearch/meilisearch/releases/download/v$V/$FILE"; SUMKIND=none; FORMAT=raw; RAWNAME=meilisearch`,
			Post: `ensure_user meilisearch; PORT=$(free_port 7700); mkdir -p "$DATA"; chown meilisearch "$DATA"
if [ ! -f "$PREFIX/meilisearch.env" ]; then umask 027; printf 'MEILI_MASTER_KEY=%s\nMEILI_ENV=production\n' "$(gen_password)" > "$PREFIX/meilisearch.env"; umask 022; chgrp meilisearch "$PREFIX/meilisearch.env"; fi`,
			Units:   []Unit{{Exec: `$PREFIX/bin/meilisearch --http-addr 127.0.0.1:$PORT --db-path $DATA`, User: "meilisearch", Extra: []string{"EnvironmentFile=$PREFIX/meilisearch.env"}}},
			Bins:    []string{"bin/meilisearch"},
			Port:    true,
			Version: `"$PREFIX/bin/meilisearch" --version`,
			Results: []string{`result url "http://127.0.0.1:$PORT/"`, `result secret "$PREFIX/meilisearch.env"`},
		},
	},
	{
		ID: "vault", Name: "HashiCorp Vault", Category: "security", Kind: KindBinary, Website: "https://www.vaultproject.io/",
		Summary: "企业级密钥管理、动态凭据与加密服务，内置文件存储与本地 Web UI。", SummaryEn: "Secrets management, dynamic credentials and encryption with local file backend and Web UI.",
		Sources: []string{"releases.hashicorp.com", "mirrors.huaweicloud.com"}, Verified: "SHA256SUMS", Req: Req{Arch: amdArm, MinMemoryMB: 256, MinDiskMB: 300}, Ports: []int{8200},
		Lines: []Line{
			{ID: "1.16", EOL: true, Fallback: []string{"1.16.3"}},
			{ID: "1.17", Fallback: []string{"1.17.6"}},
			{ID: "1.18", LTS: true, Fallback: []string{"1.18.5"}},
			{ID: "1.19", Fallback: []string{"1.19.0"}},
		},
		discover: discovery{URL: "https://releases.hashicorp.com/vault/", Pattern: `vault_(\d+\.\d+\.\d+)<`, Keep: 2, AutoLine: 2, MaxLines: 3},
		recipe: recipe{
			Select: `B=https://releases.hashicorp.com/vault/$V; H=https://mirrors.huaweicloud.com/hashicorp/vault/$V; FILE=vault_${V}_linux_$A.zip; URLS="$H/$FILE $B/$FILE"; SUMS="$B/vault_${V}_SHA256SUMS $H/vault_${V}_SHA256SUMS"; SUMKIND=sums; FORMAT=zip; STRIP=0`,
			Post: `mkdir -p "$PREFIX/bin" "$PREFIX/etc"; [ -f "$PREFIX/vault" ] && mv "$PREFIX/vault" "$PREFIX/bin/vault"
ensure_user vault; PORT=$(free_port 8200); mkdir -p "$DATA"; chown vault "$DATA"
cat > "$PREFIX/etc/vault.hcl" <<SPEOF
ui = true
disable_mlock = true
storage "file" {
  path = "$DATA"
}
listener "tcp" {
  address = "127.0.0.1:$PORT"
  tls_disable = 1
}
SPEOF`,
			Units:   []Unit{{Exec: `$PREFIX/bin/vault server -config=$PREFIX/etc/vault.hcl`, User: "vault"}},
			Bins:    []string{"bin/vault"},
			Port:    true,
			Version: `"$PREFIX/bin/vault" version | head -n1`,
			Results: []string{`result config "$PREFIX/etc/vault.hcl"`, `result url "http://127.0.0.1:$PORT/ui"`},
		},
	},
	{
		ID: "frp", Name: "frp (frps)", Category: "network", Kind: KindBinary, Website: "https://github.com/fatedier/frp",
		Summary: "高性能开源内网穿透服务端（frps），自动生成认证 Token 与配置文件。", SummaryEn: "Fast reverse proxy server (frps) for exposing local services behind NAT, with generated auth token.",
		Sources: []string{"github.com"}, Verified: "none", Req: Req{Arch: amdArm, MinDiskMB: 100}, Ports: []int{7000},
		Lines: []Line{
			{ID: "0.58", Fallback: []string{"0.58.1"}},
			{ID: "0.60", Fallback: []string{"0.60.0"}},
			{ID: "0.61", Fallback: []string{"0.61.2"}},
		},
		recipe: recipe{
			Select: `G=https://github.com/fatedier/frp/releases/download/v$V; FILE=frp_${V}_linux_$A.tar.gz; URLS="$G/$FILE"; SUMKIND=none; FORMAT=tgz; STRIP=1`,
			Post: `mkdir -p "$PREFIX/bin" "$PREFIX/etc"; for b in frps frpc; do [ -f "$PREFIX/$b" ] && mv "$PREFIX/$b" "$PREFIX/bin/$b"; done
ensure_user frp; PORT=$(free_port 7000); TOK=$(gen_password)
cat > "$PREFIX/etc/frps.toml" <<SPEOF
bindPort = $PORT
auth.method = "token"
auth.token = "$TOK"
SPEOF
chgrp frp "$PREFIX/etc/frps.toml"; chmod 640 "$PREFIX/etc/frps.toml"`,
			Units:   []Unit{{Exec: `$PREFIX/bin/frps -c $PREFIX/etc/frps.toml`, User: "frp"}},
			Bins:    []string{"bin/frps", "bin/frpc"},
			Port:    true,
			Version: `"$PREFIX/bin/frps" --version`,
			Results: []string{`result config "$PREFIX/etc/frps.toml"`, `result secret "$PREFIX/etc/frps.toml"`},
		},
	},
}
