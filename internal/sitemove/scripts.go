package sitemove

import (
	"fmt"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
)

// Paths the website and certificate modules use (internal/operations,
// internal/sitessl).
const (
	confPrefix  = "/etc/nginx/conf.d/server-panel-"
	includeRoot = "/etc/nginx/server-panel.d"
	authRoot    = "/etc/nginx/server-panel-auth"
	sslRoot     = "/etc/nginx/server-panel-ssl"
)

// The nginx worker account: www-data on Debian, nginx on RHEL.
const workerLine = `worker=$(ps -C nginx -o user= 2>/dev/null | awk '$1 != "root" {print $1; exit}'); [ -n "$worker" ] || worker=$(id -un www-data 2>/dev/null || id -un nginx 2>/dev/null || echo root)
`

// PackScript makes the archive on the source and prints
// "__PACK__ <path> <bytes> <sha256>".
func PackScript(r Request) string {
	slug := Slug(r.Domain)
	q := shellquote.Quote
	return fmt.Sprintf(`umask 077
S=%[1]s; DB=%[2]s
C=%[3]s$S.conf; [ -f "$C" ] || C="$C.disabled"
[ -f "$C" ] || { echo "__FAILED__ 源主机上没有这个网站的配置"; exit 0; }
`+workerLine+`W=$(mktemp -d /var/tmp/sp-pack.XXXXXX) || { echo "__FAILED__ 无法创建临时目录"; exit 0; }
trap 'rm -rf "$W"' EXIT
cp -p "$C" "$W/site.conf"
echo "$S" > "$W/slug"; echo "$worker" > "$W/worker"
[ -d %[4]s/$S ] && tar -C %[4]s -czf "$W/include.tgz" "$S"
[ -f %[5]s/$S.htpasswd ] && cp -p %[5]s/$S.htpasswd "$W/htpasswd"
[ -d %[6]s/$S ] && tar -C %[6]s -czf "$W/ssl.tgz" "$S"
root=$(sed -n 's/^[[:space:]]*root[[:space:]][[:space:]]*\([^;]*\);.*/\1/p' "$C" | head -n 1)
if [ -n "$root" ] && [ -d "$root" ]; then
  need=$(du -sk -- "$root" | cut -f1); free=$(df -Pk /var/tmp | awk 'NR==2 {print $4}')
  [ "$free" -gt $((need * 2 + 102400)) ] || { echo "__FAILED__ 源主机 /var/tmp 空间不够打包网站（需要约 $((need * 2 / 1024)) MB）"; exit 0; }
  printf '%%s\n' "$root" > "$W/root"; stat -c %%U -- "$root" > "$W/owner"
  tar -C "$root" -czf "$W/root.tgz" . || { echo "__FAILED__ 打包网站文件失败"; exit 0; }
fi
if [ -n "$DB" ]; then
  command -v mysqldump >/dev/null 2>&1 || { echo "__FAILED__ 源主机没有 mysqldump"; exit 0; }
  mysql -N -e "SELECT 1" >/dev/null 2>&1 || { echo "__FAILED__ 源主机上无法以 root 免密码连接 MySQL（需要 socket 认证或 /root/.my.cnf）"; exit 0; }
  [ -n "$(mysql -N -e "SHOW DATABASES LIKE '$DB'")" ] || { echo "__FAILED__ 源主机上没有数据库 $DB"; exit 0; }
  mysqldump --single-transaction --routines --triggers --events --default-character-set=utf8mb4 "$DB" > "$W/db.sql" 2> "$W/dump.err" || { echo "__FAILED__ 导出数据库失败：$(tail -n 1 "$W/dump.err")"; exit 0; }
  gzip "$W/db.sql"
  echo "$DB" > "$W/db"
  for u in $(mysql -N -e "SELECT DISTINCT CONCAT(QUOTE(User),'@',QUOTE(Host)) FROM mysql.db WHERE Db='$DB' AND User NOT IN ('root','mysql.sys','mysql.session')" | tr -d '\r'); do
    { mysql -N -e "SHOW CREATE USER $u" 2>/dev/null; mysql -N -e "SHOW GRANTS FOR $u" 2>/dev/null; } | sed 's/$/;/' >> "$W/users.sql"
  done
fi
A=/var/tmp/sp-move-$S-$(date +%%s).tar
tar -C "$W" -cf "$A" . || { rm -f "$A"; echo "__FAILED__ 打包失败"; exit 0; }
echo "__PACK__ $A $(stat -c %%s "$A") $(sha256sum "$A" | cut -d' ' -f1)"
`, q(slug), q(r.Database), confPrefix, includeRoot, authRoot, sslRoot)
}

// UnpackScript installs the site on the target. Everything it placed is
// removed again when a step fails; a site that already exists there is
// never touched.
func UnpackScript(r Request, archive, sum string) string {
	q := shellquote.Quote
	return fmt.Sprintf(`umask 022
S=%[1]s; A=%[2]s; DB=%[3]s
[ -f "$A" ] || { echo "__FAILED__ 目标主机上没有收到网站包"; exit 0; }
[ "$(sha256sum "$A" | cut -d' ' -f1)" = %[4]s ] || { echo "__FAILED__ 网站包校验失败"; exit 0; }
command -v nginx >/dev/null 2>&1 || { echo "__FAILED__ 目标主机没有安装 nginx，请先在「软件」里安装"; exit 0; }
C=%[5]s$S.conf
[ -e "$C" ] || [ -e "$C.disabled" ] && { echo "__FAILED__ 目标主机上已有这个网站"; exit 0; }
`+workerLine+`W=$(mktemp -d /var/tmp/sp-unpack.XXXXXX) || { echo "__FAILED__ 无法创建临时目录"; exit 0; }
placed=""; madedb=""
undo() {
  for p in $placed; do rm -rf -- "$p"; done
  [ -z "$madedb" ] || mysql -e "DROP DATABASE `+"`$DB`"+`" 2>/dev/null
  nginx -t >/dev/null 2>&1 && { systemctl reload nginx 2>/dev/null || nginx -s reload; }
}
trap 'rm -rf "$W"' EXIT
tar -C "$W" -xf "$A" || { echo "__FAILED__ 解开网站包失败"; exit 0; }
[ "$(cat "$W/slug")" = "$S" ] || { echo "__FAILED__ 网站包不是这个网站的"; exit 0; }
root=""; [ -f "$W/root" ] && root=$(cat "$W/root")
if [ -n "$root" ]; then
  case "$root" in /*) ;; *) echo "__FAILED__ 网站目录不正确"; exit 0 ;; esac
  if [ -d "$root" ] && [ -n "$(ls -A -- "$root" 2>/dev/null)" ]; then echo "__FAILED__ 目标主机上的 $root 已存在且不是空目录"; exit 0; fi
  need=$(gzip -l "$W/root.tgz" | awk 'NR==2 {print int($2/1024)}'); free=$(df -Pk "$(dirname -- "$root")" 2>/dev/null | awk 'NR==2 {print $4}')
  [ -z "$free" ] || [ "$free" -gt $((need + 102400)) ] || { echo "__FAILED__ 目标主机空间不够（网站约 $((need / 1024)) MB）"; exit 0; }
fi
php=$(grep -m 1 -o 'fastcgi_pass unix:[^;]*' "$W/site.conf" | sed 's/^fastcgi_pass unix://')
if [ -n "$php" ] && [ ! -S "$php" ]; then
  sock=$(ls /run/php/php*-fpm.sock /run/php-fpm/www.sock /run/php-fpm/*.sock /var/run/php-fpm/*.sock 2>/dev/null | head -n 1)
  [ -n "$sock" ] || { echo "__FAILED__ 目标主机没有运行 PHP-FPM，请先在「软件」里安装 PHP"; exit 0; }
  sed -i "s#fastcgi_pass unix:[^;]*;#fastcgi_pass unix:$sock;#" "$W/site.conf"
  echo "__WARN__ 目标主机没有 $php，网站改用 $sock"
fi
if [ -f "$W/db.sql.gz" ]; then
  mysql -N -e "SELECT 1" >/dev/null 2>&1 || { echo "__FAILED__ 目标主机上无法以 root 免密码连接 MySQL（需要先安装 MySQL/MariaDB）"; exit 0; }
  [ -z "$(mysql -N -e "SHOW DATABASES LIKE '$DB'")" ] || { echo "__FAILED__ 目标主机上已有数据库 $DB"; exit 0; }
  mysql -e "CREATE DATABASE `+"`$DB`"+`" || { echo "__FAILED__ 无法创建数据库 $DB"; exit 0; }
  madedb=1
  if ! gzip -dc "$W/db.sql.gz" | mysql "$DB" 2> "$W/import.err"; then e=$(tail -n 1 "$W/import.err"); undo; echo "__FAILED__ 导入数据库失败：$e"; exit 0; fi
  if [ -s "$W/users.sql" ]; then
    mysql -f < "$W/users.sql" > "$W/users.err" 2>&1 || echo "__WARN__ 部分数据库账号没能建立，请在数据库页检查：$(tail -n 1 "$W/users.err")"
    mysql -e "FLUSH PRIVILEGES" 2>/dev/null
  fi
fi
if [ -n "$root" ]; then
  [ -d "$root" ] || placed="$placed $root"
  mkdir -p -- "$root" && tar -C "$root" -xzpf "$W/root.tgz" || { undo; echo "__FAILED__ 解开网站文件失败"; exit 0; }
  if [ "$(cat "$W/owner")" = "$(cat "$W/worker")" ] && [ "$worker" != root ]; then chown -R "$worker:" -- "$root"; fi
  command -v restorecon >/dev/null 2>&1 && restorecon -R -- "$root" >/dev/null 2>&1
fi
if [ -f "$W/include.tgz" ]; then placed="$placed %[6]s/$S"; mkdir -p %[6]s && tar -C %[6]s -xzpf "$W/include.tgz"; fi
if [ -f "$W/htpasswd" ]; then placed="$placed %[7]s/$S.htpasswd"; mkdir -p %[7]s && cp "$W/htpasswd" %[7]s/$S.htpasswd && chmod 644 %[7]s/$S.htpasswd; fi
ssl=""
if [ -f "$W/ssl.tgz" ]; then placed="$placed %[8]s/$S"; mkdir -p %[8]s && chmod 755 %[8]s && tar -C %[8]s -xzpf "$W/ssl.tgz" && ssl=1; fi
placed="$placed $C"; cp "$W/site.conf" "$C" && chmod 644 "$C"
command -v restorecon >/dev/null 2>&1 && restorecon -R %[6]s %[7]s %[8]s "$C" >/dev/null 2>&1
if ! nginx -t > "$W/nginx.err" 2>&1; then e=$(tail -n 2 "$W/nginx.err" | tr '\n' ' '); undo; echo "__FAILED__ nginx -t：$e"; exit 0; fi
if ! { systemctl reload nginx 2>/dev/null || nginx -s reload; }; then undo; echo "__FAILED__ nginx 重载失败"; exit 0; fi
[ -z "$ssl" ] || echo "__SSL__"
echo "__DONE__"
`, q(Slug(r.Domain)), q(archive), q(r.Database), q(sum), confPrefix, includeRoot, authRoot, sslRoot)
}

// DisableScript switches the source site off (its files stay).
func DisableScript(domain string) string {
	conf := shellquote.Quote(confPrefix + Slug(domain) + ".conf")
	return `C=` + conf + `; [ -f "$C" ] || exit 0
mv -- "$C" "$C.disabled" || { echo "__FAILED__ 无法停用源网站"; exit 0; }
if ! nginx -t >/dev/null 2>&1; then mv -- "$C.disabled" "$C"; echo "__FAILED__ 停用后 nginx 配置校验失败，已恢复"; exit 0; fi
systemctl reload nginx 2>/dev/null || nginx -s reload`
}

func init() {
	// The scripts are sent whole; none may contain a literal tab, which an
	// interactive shell on the host would take for completion.
	for _, script := range []string{PackScript(Request{Domain: "a.b"}), UnpackScript(Request{Domain: "a.b"}, "/var/tmp/x", "0"), DisableScript("a.b")} {
		if strings.ContainsRune(script, '\t') {
			panic("sitemove: tab in a script")
		}
	}
}
