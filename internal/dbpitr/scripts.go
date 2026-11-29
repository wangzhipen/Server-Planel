package dbpitr

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Host scripts. They are POSIX sh, contain no tab characters, print
// "@@NAME value" lines, and end with "@@OK" when complete; "@@FAILED" and
// "@@UNSUPPORTED" carry a reason for the page.

func quote(value string) string { return "'" + strings.ReplaceAll(value, "'", `'"'"'`) + "'" }

// secretFile is a script line writing data to $d/name with mode 0600.
func secretFile(name, data string) string {
	return "printf %s '" + base64.StdEncoding.EncodeToString([]byte(data)) + "' | base64 -d > \"$d/" + name + "\"\n"
}

func optionValue(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}

func mysqlOptions(user, password string) string {
	return "[client]\nuser=" + optionValue(user) + "\npassword=" + optionValue(password) + "\n"
}

func pgpass(user, password string) string {
	escape := strings.NewReplacer(`\`, `\\`, `:`, `\:`)
	return "*:*:*:" + escape.Replace(user) + ":" + escape.Replace(password) + "\n"
}

// login writes c's login into $d and defines q (one statement, rows tab or
// | separated), why (the database's complaint) and, for MySQL, LOGIN (the
// client options). dir is "" for a private temporary directory, or a
// directory that outlives the script (restore jobs).
func login(c Conn, dir string) string {
	var b strings.Builder
	b.WriteString("umask 077\n")
	if dir == "" {
		b.WriteString("d=$(mktemp -d /tmp/sp-pitr.XXXXXX) || { echo; echo '@@FAILED 无法创建临时目录'; exit 0; }\ntrap 'rm -rf \"$d\"' EXIT\n")
	} else {
		b.WriteString("d=" + quote(dir) + "\nmkdir -p \"$d\" || { echo; echo '@@FAILED 无法创建任务目录'; exit 0; }\n")
	}
	port := strconv.Itoa(c.Port)
	if c.postgres() {
		b.WriteString(secretFile("p", pgpass(c.User, c.Password)))
		b.WriteString("export PGPASSFILE=\"$d/p\"\n")
		b.WriteString("PSQL=$(command -v psql) || { echo; echo '@@UNSUPPORTED 主机上没有 psql 客户端'; exit 0; }\n")
		b.WriteString("q() { \"$PSQL\" --no-password --no-psqlrc -h 127.0.0.1 -p " + port + " -U " + quote(c.User) + " -d postgres -At -F '|' -c \"$1\" 2>\"$d/err\"; }\n")
		b.WriteString("qd() { \"$PSQL\" --no-password --no-psqlrc -h 127.0.0.1 -p " + port + " -U " + quote(c.User) + " -d \"$1\" -At -F '|' -c \"$2\" 2>\"$d/err\"; }\n")
	} else {
		b.WriteString(secretFile("c", mysqlOptions(c.User, c.Password)))
		b.WriteString("DBC=$(command -v mysql || command -v mariadb) || { echo; echo '@@UNSUPPORTED 主机上没有 mysql 客户端'; exit 0; }\n")
		b.WriteString("LOGIN=\"--defaults-extra-file=$d/c --protocol=tcp --host=127.0.0.1 --port=" + port + "\"\n")
		b.WriteString("q() { \"$DBC\" $LOGIN --connect-timeout=10 --batch --raw --skip-column-names -e \"$1\" 2>\"$d/err\"; }\n")
	}
	b.WriteString("why() { grep -v -i 'password on the command line' \"$d/err\" 2>/dev/null | head -n 3 | tr '\\n' ' ' | cut -c1-300; }\n")
	return b.String()
}

func prelude(c Conn) string {
	return login(c, "") + "q 'SELECT 1' >/dev/null || { printf '\\n@@FAILED 连不上本机数据库：%s\\n' \"$(why)\"; exit 0; }\n"
}

// Shared pieces.
const (
	freeBytes = `mkdir -p /var/lib/server-panel 2>/dev/null
printf '@@FREE %s\n' "$(df -Pk /var/lib/server-panel 2>/dev/null | awk 'NR==2{print $4*1024}')"
`
	mysqlDirUnit = `dir=
for x in /etc/mysql/mysql.conf.d /etc/mysql/mariadb.conf.d /etc/my.cnf.d /etc/mysql/conf.d; do
  if [ -d "$x" ]; then dir=$x; break; fi
done
unit=
for x in mysql mysqld mariadb; do
  if systemctl is-active --quiet "$x" 2>/dev/null; then unit=$x; break; fi
done
`
	pgUnit = `unit=
for u in $(systemctl list-units --type=service --state=active --no-legend 'postgresql*' 2>/dev/null | awk '{print $1}'); do
  case "$u" in *@*) unit=$u; break;; esac
  [ -n "$unit" ] || unit=$u
done
`
	// pgBin finds the server's own binaries for major version $major.
	pgBin = `bin=
for x in /usr/lib/postgresql/$major/bin /usr/pgsql-$major/bin /usr/bin /usr/local/bin; do
  if [ -x "$x/pg_ctl" ] && [ -x "$x/pg_basebackup" ]; then bin=$x; break; fi
done
`
	asPostgres = `as_pg() { if command -v runuser >/dev/null 2>&1; then runuser -u postgres -- "$@"; else su postgres -s /bin/sh -c "$*"; fi; }
`
)

// statusScript reads what preview and the page need.
func statusScript(c Conn) string {
	if c.postgres() {
		return prelude(c) + `printf '\n@@VER %s\n' "$(q "SELECT current_setting('server_version_num')||'|'||current_setting('wal_level')||'|'||current_setting('archive_mode')||'|'||current_setting('log_statement')||'|'||current_setting('data_directory')")"
printf '@@ARCHCMD %s\n' "$(q "SELECT current_setting('archive_command')")"
printf '@@ARCHTIMEOUT %s\n' "$(q "SELECT setting FROM pg_settings WHERE name = 'archive_timeout'")"
printf '@@PREFIX %s\n' "$(q "SELECT current_setting('log_line_prefix')")"
printf '@@SUPER %s\n' "$(q "SELECT rolsuper FROM pg_roles WHERE rolname = current_user")"
printf '@@SIZE %s\n' "$(q 'SELECT sum(pg_database_size(datname)) FROM pg_database')"
` + pgUnit + `printf '@@UNIT %s\n' "$unit"
ver=$(q "SELECT current_setting('server_version_num')")
major=$((ver / 10000))
` + pgBin + `printf '@@BIN %s\n' "$bin"
id postgres >/dev/null 2>&1 && echo '@@HAVE postgres'
printf '@@ARCHIVE %s\n' "$(du -sk ` + Root + `/postgresql 2>/dev/null | awk '{print $1*1024}')"
` + freeBytes + `echo '@@OK'
`
	}
	return prelude(c) + `printf '\n@@VER %s\n' "$(q "SELECT CONCAT_WS('|',VERSION(),@@server_id,@@log_bin,IFNULL(@@binlog_format,''),@@datadir)")"
printf '@@EXPIRESEC %s\n' "$(q 'SELECT @@binlog_expire_logs_seconds' 2>/dev/null)"
printf '@@EXPIREDAYS %s\n' "$(q 'SELECT @@expire_logs_days' 2>/dev/null)"
printf '@@ROWSQUERY %s\n' "$(q 'SELECT @@binlog_rows_query_log_events' 2>/dev/null)"
printf '@@ANNOTATE %s\n' "$(q 'SELECT @@binlog_annotate_row_events' 2>/dev/null)"
printf '@@SIZE %s\n' "$(q 'SELECT IFNULL(SUM(data_length+index_length),0) FROM information_schema.tables')"
` + mysqlDirUnit + `printf '@@DIR %s\n' "$dir"
printf '@@UNIT %s\n' "$unit"
if command -v mysqldump >/dev/null 2>&1 || command -v mariadb-dump >/dev/null 2>&1; then echo '@@HAVE dump'; fi
if command -v mysqlbinlog >/dev/null 2>&1 || command -v mariadb-binlog >/dev/null 2>&1; then echo '@@HAVE binlog'; fi
[ -n "$dir" ] && [ -f "$dir/zz-server-panel-pitr.cnf" ] && echo '@@OURS'
printf '@@ARCHIVE %s\n' "$(du -sk ` + Root + `/mysql 2>/dev/null | awk '{print $1*1024}')"
` + freeBytes + `echo '@@OK'
`
}

// MySQLConfigFile is the drop-in enabling writes.
const MySQLConfigFile = "zz-server-panel-pitr.cnf"

// restartMySQL restarts $unit after $f changed, putting back $d/old (or
// removing $f) when it does not come back.
const restartMySQL = `if ! systemctl restart "$unit"; then
  if [ -f "$d/old" ]; then cat "$d/old" > "$f"; else rm -f "$f"; fi
  systemctl restart "$unit"
  printf '\n@@FAILED 重启 %s 失败，已恢复原配置：%s\n' "$unit" "$(journalctl -u "$unit" -n 3 --no-pager 2>/dev/null | tr '\n' ' ' | cut -c1-300)"
  exit 0
fi
n=0
until q 'SELECT 1' >/dev/null; do
  n=$((n+1)); [ $n -gt 60 ] && { printf '\n@@FAILED %s 重启后 60 秒仍连不上\n' "$unit"; exit 0; }
  sleep 1
done
`

// mysqlEnableScript writes the drop-in and restarts (log_bin) or sets the
// dynamic settings now.
func mysqlEnableScript(c Conn, file string, restart bool, dynamic []string) string {
	var b strings.Builder
	b.WriteString(prelude(c) + mysqlDirUnit)
	b.WriteString("[ -n \"$dir\" ] || { echo; echo '@@UNSUPPORTED 找不到 MySQL 配置目录（/etc/mysql 或 /etc/my.cnf.d），数据库可能运行在容器里'; exit 0; }\n")
	b.WriteString("[ -n \"$unit\" ] || { echo; echo '@@UNSUPPORTED 数据库不是以系统服务运行（可能在容器里），无法自动修改配置'; exit 0; }\n")
	b.WriteString("f=\"$dir/" + MySQLConfigFile + "\"\n")
	b.WriteString(secretFile("new", file))
	b.WriteString("[ -f \"$f\" ] && cp -p \"$f\" \"$d/old\"\n")
	b.WriteString("cat \"$d/new\" > \"$f\" && chmod 644 \"$f\" || { echo; echo '@@FAILED 无法写入配置文件'; exit 0; }\n")
	if restart {
		b.WriteString(restartMySQL)
		b.WriteString("printf '\\n@@STEP 已写入 %s 并重启 %s\\n' \"$f\" \"$unit\"\n")
	} else {
		for _, statement := range dynamic {
			b.WriteString("q " + quote(statement) + " >/dev/null || printf '\\n@@WARN %s：%s\\n' " + quote(statement) + " \"$(why)\"\n")
		}
		b.WriteString("printf '\\n@@STEP 已写入 %s，设置已即时生效\\n' \"$f\"\n")
	}
	b.WriteString("mkdir -p " + Root + "/mysql/base && chmod 700 " + Root + " " + Root + "/mysql\n")
	b.WriteString("printf '@@FILE %s\\n' \"$f\"\necho '@@OK'\n")
	return b.String()
}

func mysqlDisableScript(c Conn, restart bool, dynamic []string) string {
	var b strings.Builder
	b.WriteString(prelude(c) + mysqlDirUnit)
	b.WriteString("if [ -n \"$dir\" ] && [ -f \"$dir/" + MySQLConfigFile + "\" ]; then\n  f=\"$dir/" + MySQLConfigFile + "\"\n  cp -p \"$f\" \"$d/old\"\n  rm -f \"$f\"\n")
	if restart {
		b.WriteString("  if [ -n \"$unit\" ]; then\n" + indent(restartMySQL, "    ") + "  fi\n")
	}
	b.WriteString("fi\n")
	for _, statement := range dynamic {
		b.WriteString("q " + quote(statement) + " >/dev/null || true\n")
	}
	b.WriteString("rm -rf " + Root + "/mysql\necho; echo '@@OK'\n")
	return b.String()
}

func indent(text, prefix string) string {
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	for i, line := range lines {
		lines[i] = prefix + line
	}
	return strings.Join(lines, "\n") + "\n"
}

// ArchiveCommand copies each finished WAL file into the archive, gzipped.
const ArchiveCommand = "gzip -c %p > " + Root + "/postgresql/wal/%f.gz.part && mv -f " + Root + "/postgresql/wal/%f.gz.part " + Root + "/postgresql/wal/%f.gz"

// restartPostgres restarts $unit, putting back $d/auto when it does not
// come back.
const restartPostgres = `if ! systemctl restart "$unit"; then
  [ -f "$d/auto" ] && cat "$d/auto" > "$dd/postgresql.auto.conf"
  systemctl restart "$unit"
  printf '\n@@FAILED 重启 %s 失败，已恢复原配置：%s\n' "$unit" "$(journalctl -u "$unit" -n 3 --no-pager 2>/dev/null | tr '\n' ' ' | cut -c1-300)"
  exit 0
fi
n=0
until q 'SELECT 1' >/dev/null; do
  n=$((n+1)); [ $n -gt 60 ] && { printf '\n@@FAILED %s 重启后 60 秒仍连不上\n' "$unit"; exit 0; }
  sleep 1
done
`

// postgresEnableScript runs ALTER SYSTEM for each setting, then restarts
// (wal_level, archive_mode) or reloads.
func postgresEnableScript(c Conn, statements []string, restart bool) string {
	var b strings.Builder
	b.WriteString(prelude(c) + pgUnit)
	b.WriteString("[ -n \"$unit\" ] || { echo; echo '@@UNSUPPORTED PostgreSQL 不是以系统服务运行（可能在容器里），无法自动修改配置'; exit 0; }\n")
	b.WriteString("id postgres >/dev/null 2>&1 || { echo; echo '@@UNSUPPORTED 主机上没有 postgres 系统账号'; exit 0; }\n")
	b.WriteString("mkdir -p " + Root + "/postgresql/wal " + Root + "/postgresql/base && chmod 700 " + Root + " && chown postgres " + Root + "/postgresql " + Root + "/postgresql/wal " + Root + "/postgresql/base && chmod 700 " + Root + "/postgresql " + Root + "/postgresql/wal || { echo; echo '@@FAILED 无法创建归档目录'; exit 0; }\n")
	b.WriteString("chmod 711 " + Root + "\n")
	b.WriteString("dd=$(q 'SHOW data_directory')\n[ -n \"$dd\" ] || { echo; echo '@@FAILED 读不到数据目录'; exit 0; }\n")
	b.WriteString("[ -f \"$dd/postgresql.auto.conf\" ] && cp -p \"$dd/postgresql.auto.conf\" \"$d/auto\"\n")
	for _, statement := range statements {
		b.WriteString("q " + quote(statement) + " >/dev/null || { [ -f \"$d/auto\" ] && cat \"$d/auto\" > \"$dd/postgresql.auto.conf\"; printf '\\n@@FAILED %s：%s\\n' " + quote(statement) + " \"$(why)\"; exit 0; }\n")
	}
	if restart {
		b.WriteString(restartPostgres)
		b.WriteString("printf '\\n@@STEP 已修改设置并重启 %s\\n' \"$unit\"\n")
	} else {
		b.WriteString("q 'SELECT pg_reload_conf()' >/dev/null\nprintf '\\n@@STEP 已修改设置并重新加载\\n'\n")
	}
	b.WriteString("printf '@@FILE %s\\n' \"$dd/postgresql.auto.conf\"\necho '@@OK'\n")
	return b.String()
}

func postgresDisableScript(c Conn, names []string, restart bool) string {
	var b strings.Builder
	b.WriteString(prelude(c) + pgUnit)
	b.WriteString("dd=$(q 'SHOW data_directory')\n[ -f \"$dd/postgresql.auto.conf\" ] && cp -p \"$dd/postgresql.auto.conf\" \"$d/auto\"\n")
	for _, name := range names {
		b.WriteString("q " + quote("ALTER SYSTEM RESET "+name) + " >/dev/null || true\n")
	}
	if restart {
		b.WriteString("if [ -n \"$unit\" ]; then\n" + indent(restartPostgres, "  ") + "fi\n")
	} else {
		b.WriteString("q 'SELECT pg_reload_conf()' >/dev/null\n")
	}
	b.WriteString("rm -rf " + Root + "/postgresql\necho; echo '@@OK'\n")
	return b.String()
}

// baseScript takes a base backup into Root/<engine>/base/<stamp>.
func baseScript(c Conn, stamp string) string {
	if c.postgres() {
		dir := Root + "/postgresql/base/" + stamp
		return prelude(c) + asPostgres + `ver=$(q "SELECT current_setting('server_version_num')")
major=$((ver / 10000))
` + pgBin + `[ -n "$bin" ] || { echo; echo '@@UNSUPPORTED 找不到 pg_basebackup（需要 PostgreSQL 服务端程序）'; exit 0; }
size=$(q 'SELECT sum(pg_database_size(datname)) FROM pg_database')
free=$(df -Pk /var/lib/server-panel 2>/dev/null | awk 'NR==2{print $4*1024}')
[ -n "$size" ] && [ -n "$free" ] && [ "$free" -lt "$size" ] && { printf '\n@@FAILED 磁盘空间不够：需要约 %s 字节，只剩 %s 字节\n' "$size" "$free"; exit 0; }
b=` + quote(dir) + `
mkdir -p "$b" && chown postgres "$b" && chmod 700 "$b" || { echo; echo '@@FAILED 无法创建备份目录'; exit 0; }
sock=$(q 'SHOW unix_socket_directories' | cut -d, -f1 | tr -d ' ')
if ! as_pg "$bin/pg_basebackup" -h "$sock" -p ` + strconv.Itoa(c.Port) + ` -D "$b" -Ft -z -X fetch -c fast -l server-panel-pitr 2>"$d/err"; then
  rm -rf "$b"; mkdir -p "$b"
  if ! "$bin/pg_basebackup" -h 127.0.0.1 -p ` + strconv.Itoa(c.Port) + ` -U ` + quote(c.User) + ` -w -D "$b" -Ft -z -X fetch -c fast -l server-panel-pitr 2>"$d/err"; then
    rm -rf "$b"; printf '\n@@FAILED pg_basebackup 失败：%s\n' "$(why)"; exit 0
  fi
  chown -R postgres "$b"
fi
wal=$(tar -xzOf "$b/base.tar.gz" backup_label 2>/dev/null | sed -n 's/.*(file \([0-9A-F]*\)).*/\1/p' | head -n 1)
printf '\n@@WAL %s\n' "$wal"
printf '@@BYTES %s\n' "$(du -sk "$b" | awk '{print $1*1024}')"
echo '@@OK'
`
	}
	dir := Root + "/mysql/base/" + stamp
	return prelude(c) + `DUMP=$(command -v mysqldump || command -v mariadb-dump) || { echo; echo '@@UNSUPPORTED 主机上没有 mysqldump'; exit 0; }
opt=--master-data=2
"$DUMP" --help 2>/dev/null | grep -q -- '--source-data' && opt=--source-data=2
size=$(q 'SELECT IFNULL(SUM(data_length+index_length),0) FROM information_schema.tables')
free=$(df -Pk /var/lib/server-panel 2>/dev/null | awk 'NR==2{print $4*1024}')
[ -n "$size" ] && [ -n "$free" ] && [ "$free" -lt "$size" ] && { printf '\n@@FAILED 磁盘空间不够：需要约 %s 字节，只剩 %s 字节\n' "$size" "$free"; exit 0; }
b=` + quote(dir) + `
mkdir -p "$b" && chmod 700 "$b" || { echo; echo '@@FAILED 无法创建备份目录'; exit 0; }
q "SELECT schema_name FROM information_schema.schemata WHERE schema_name NOT IN ('mysql','information_schema','performance_schema','sys') ORDER BY schema_name" > "$d/dbs" || { rm -rf "$b"; printf '\n@@FAILED 读不到数据库列表：%s\n' "$(why)"; exit 0; }
echo
n=0
while IFS= read -r db; do
  [ -n "$db" ] || continue
  case "$db" in *[!A-Za-z0-9_\$-]*) printf '@@SKIP %s\n' "$db"; continue;; esac
  n=$((n+1)); [ $n -gt 200 ] && break
  if ! "$DUMP" $LOGIN --single-transaction --routines --triggers --events --hex-blob $opt "$db" > "$b/$db.sql" 2>"$d/err"; then
    if grep -qiE 'FLUSH|RELOAD|1227|LOCK TABLES' "$d/err" && [ -n "$opt" ]; then
      opt=""
      if ! "$DUMP" $LOGIN --single-transaction --skip-lock-tables --routines --triggers --events --hex-blob "$db" > "$b/$db.sql" 2>"$d/err"; then
        rm -rf "$b"; printf '\n@@FAILED 导出 %s 失败：%s\n' "$db" "$(why)"; exit 0
      fi
    else
      rm -rf "$b"; printf '\n@@FAILED 导出 %s 失败：%s\n' "$db" "$(why)"; exit 0
    fi
  fi
  pos=$(head -c 65536 "$b/$db.sql" | sed -n "s/.*_LOG_FILE='\([^']*\)', *[A-Z_]*_LOG_POS=\([0-9]*\).*/\1 \2/p" | head -n 1)
  if [ -z "$pos" ]; then
    pos=$(q 'SHOW BINARY LOG STATUS' 2>/dev/null || q 'SHOW MASTER STATUS' 2>/dev/null || true)
    pos=$(printf '%s\n' "$pos" | awk 'NR==1{print $1" "$2}')
  fi
  gzip -f "$b/$db.sql" || { rm -rf "$b"; echo '@@FAILED 压缩失败'; exit 0; }
  printf '@@DB %s %s\n' "$db" "$pos"
done < "$d/dbs"
printf '@@BYTES %s\n' "$(du -sk "$b" | awk '{print $1*1024}')"
echo '@@OK'
`
}

// pruneScript removes bases not in keep and, for PostgreSQL, archived WAL
// older than oldest (the first WAL file the oldest kept base needs).
func pruneScript(engine string, keep []string, oldest string) string {
	base := Root + "/" + engine + "/base"
	var b strings.Builder
	b.WriteString("keep=" + quote(" "+strings.Join(keep, " ")+" ") + "\n")
	b.WriteString("if cd " + base + " 2>/dev/null; then\n  for x in *; do\n    [ -d \"$x\" ] || continue\n    case \"$keep\" in *\" $x \"*) ;; *) rm -rf \"./$x\";; esac\n  done\nfi\n")
	if engine == EnginePostgres && oldest != "" {
		b.WriteString("oldest=" + quote(oldest) + "\nw=" + Root + "/postgresql/wal\n")
		b.WriteString("ls \"$w\" 2>/dev/null | sort | while IFS= read -r f; do\n  case \"$f\" in *.history*) continue;; esac\n  n=${f%%.*}\n  expr \"$n\" \\< \"$oldest\" >/dev/null || break\n  rm -f \"$w/$f\"\ndone\n")
	}
	b.WriteString("printf '\\n@@ARCHIVE %s\\n' \"$(du -sk " + Root + "/" + engine + " 2>/dev/null | awk '{print $1*1024}')\"\necho '@@OK'\n")
	return b.String()
}

// mysqlScanAwk turns mysqlbinlog -vv output into @@DDL and @@ROWS lines.
const mysqlScanAwk = `BEGIN { bt = sprintf("%c", 96); rows = 0 }
function flush() {
  if (rows >= BULK || (rows >= NOWHERE && nowhere)) {
    gsub(/[|]/, " ", query)
    printf "@@ROWS|%s|%s|%s|%d|%s\n", ts, thread, tbl, rows, substr(query, 1, 300)
  }
  rows = 0; tbl = ""; query = ""; nowhere = 0
}
/^#[0-9][0-9][0-9][0-9][0-9][0-9] / {
  if ($0 ~ /Xid = / || $0 ~ /Rotate/) flush()
  d = substr($1, 2); t = $2; if (length(t) == 7) t = "0" t
  ts = "20" substr(d, 1, 2) "-" substr(d, 3, 2) "-" substr(d, 5, 2) "T" t "Z"
  if (match($0, /thread_id=[0-9]+/)) thread = substr($0, RSTART + 10, RLENGTH - 10)
  rq = ($0 ~ /Rows_query/)
  next
}
rq && /^# / { query = substr($0, 3); rq = 0; u = toupper(query); nowhere = (u ~ /^[ ]*DELETE[ ]/ && u !~ /[ ]WHERE[ ]/); next }
/^#Q> / { query = substr($0, 5); u = toupper(query); nowhere = (u ~ /^[ ]*DELETE[ ]/ && u !~ /[ ]WHERE[ ]/); next }
/^use / { db = $0; sub(/^use /, "", db); gsub(bt, "", db); sub(/\/\*.*$/, "", db); next }
/^SET TIMESTAMP=/ { e = $0; sub(/^SET TIMESTAMP=/, "", e); sub(/[^0-9.].*$/, "", e); if (e != "") ts = "@" e; next }
/^### DELETE FROM / { x = $4; gsub(bt, "", x); if (x != tbl && rows > 0) flush(); tbl = x; rows++; next }
/^COMMIT/ { flush(); next }
{
  u = toupper($0)
  if (u ~ /^(DROP|TRUNCATE)[ ]/ && u !~ /^DROP[ ]+TEMPORARY/) {
    s = $0; sub(/\/\*!\*\/;[ ]*$/, "", s); gsub(/[|]/, " ", s)
    printf "@@DDL|%s|%s|%s|%s\n", ts, thread, db, substr(s, 1, 300)
  }
}
END { flush() }
`

// scanScript reads what changed since cursor.
func scanScript(c Conn, cursor string, audit bool, logInode string, logOffset int64) string {
	if c.postgres() {
		var b strings.Builder
		b.WriteString(prelude(c))
		b.WriteString("echo\n")
		if audit {
			b.WriteString(`f=$(q "SELECT pg_current_logfile()" 2>/dev/null)
dd=$(q 'SHOW data_directory')
case "$f" in
  '') f=$(ls -t /var/log/postgresql/postgresql-*.log 2>/dev/null | head -n 1);;
  /*) ;;
  *) f="$dd/$f";;
esac
printf '@@LOGTZ %s\n' "$(q "SELECT EXTRACT(EPOCH FROM (now() AT TIME ZONE current_setting('log_timezone')) - (now() AT TIME ZONE 'UTC'))::int")"
if [ -n "$f" ] && [ -r "$f" ]; then
  ino=$(ls -i "$f" | awk '{print $1}')
  size=$(wc -c < "$f" | tr -d ' ')
  off=` + strconv.FormatInt(logOffset, 10) + `
  [ "$ino" = ` + quote(logInode) + ` ] || off=0
  [ "$off" -lt 0 ] && off=$size
  [ "$size" -lt "$off" ] && off=0
  [ $((size - off)) -gt 20000000 ] && off=$((size - 20000000))
  printf '@@LOG %s %s\n' "$ino" "$size"
  tail -c +$((off + 1)) "$f" | head -c $((size - off)) | grep -i -E 'statement: *(drop|truncate)[[:space:]]' | grep -v -i -E 'drop +temporary' | cut -c1-600 | head -n 200 | sed 's/^/@@STMT /'
fi
`)
		}
		b.WriteString(`q "SELECT datname FROM pg_database WHERE datallowconn AND NOT datistemplate ORDER BY datname LIMIT 50" > "$d/dbs"
while IFS= read -r db; do
  [ -n "$db" ] || continue
  qd "$db" "SELECT schemaname||'.'||relname, n_tup_del, n_live_tup FROM pg_stat_user_tables WHERE n_tup_del > 0" | awk -v db="$db" '{print "@@DEL " db "|" $0}'
done < "$d/dbs"
echo '@@OK'
`)
		return b.String()
	}
	file, pos := "", ""
	if parts := strings.Fields(cursor); len(parts) == 2 {
		file, pos = parts[0], parts[1]
	}
	awk := strings.NewReplacer("BULK", strconv.Itoa(BulkRows), "NOWHERE", strconv.Itoa(NoWhereRows)).Replace(mysqlScanAwk)
	var b strings.Builder
	b.WriteString(prelude(c))
	b.WriteString(`BL=$(command -v mysqlbinlog || command -v mariadb-binlog) || { echo; echo '@@UNSUPPORTED 主机上没有 mysqlbinlog'; exit 0; }
st=$(q 'SHOW BINARY LOG STATUS' 2>/dev/null)
[ -n "$st" ] || st=$(q 'SHOW MASTER STATUS')
cur_file=$(printf '%s\n' "$st" | head -n 1 | awk '{print $1}')
cur_pos=$(printf '%s\n' "$st" | head -n 1 | awk '{print $2}')
[ -n "$cur_file" ] || { echo; echo '@@FAILED binlog 没有开启'; exit 0; }
printf '\n@@POS %s %s\n' "$cur_file" "$cur_pos"
from_file=` + quote(file) + `
from_pos=` + quote(pos) + `
[ -n "$from_file" ] || { echo '@@OK'; exit 0; }
case "$from_pos" in ''|*[!0-9]*) echo '@@OK'; exit 0;; esac
lb=$(q 'SELECT @@log_bin_basename')
bdir=$(dirname "$lb")
files=
on=
while IFS= read -r x; do
  n=$(basename "$x")
  [ "$n" = "$from_file" ] && on=1
  [ -n "$on" ] && files="$files $bdir/$n"
  [ "$n" = "$cur_file" ] && break
done < "$lb.index"
[ -n "$files" ] || { echo '@@RESET'; echo '@@OK'; exit 0; }
`)
	b.WriteString(secretFile("scan.awk", awk))
	b.WriteString(`T=
command -v timeout >/dev/null 2>&1 && T="timeout 120"
TZ=UTC $T "$BL" --base64-output=decode-rows -vv --start-position="$from_pos" --stop-position="$cur_pos" $files 2>"$d/err" | awk -f "$d/scan.awk" | head -n 200 > "$d/found"
for t in $(cut -d'|' -f3 "$d/found" | sort -u); do
  case "$t" in ''|*[!0-9]*) continue;; esac
  u=$(q "SELECT CONCAT(USER,'@',HOST) FROM information_schema.PROCESSLIST WHERE ID = $t")
  [ -n "$u" ] && printf '@@THREAD %s %s\n' "$t" "$u"
done
cat "$d/found"
echo '@@OK'
`)
	return b.String()
}

// RestorePlan is what a restore job needs.
type RestorePlan struct {
	ID       string
	Database string
	Name     string
	At       time.Time
	BaseDir  string
	// MySQL: where the base's dump stops in the binlog.
	StartFile string
	StartPos  string
}

// JobDir is where a restore job keeps its files on the host.
func JobDir(id string) string { return Root + "/jobs/" + id }

// restoreStartScript writes the job and starts it detached (systemd-run
// when there is systemd, so an Agent restart does not stop it).
func restoreStartScript(c Conn, plan RestorePlan) string {
	dir := JobDir(plan.ID)
	job := restoreJob(c, plan)
	var b strings.Builder
	b.WriteString(login(c, dir))
	b.WriteString("q 'SELECT 1' >/dev/null || { printf '\\n@@FAILED 连不上本机数据库：%s\\n' \"$(why)\"; rm -rf \"$d\"; exit 0; }\n")
	b.WriteString("printf %s '" + base64.StdEncoding.EncodeToString([]byte(job)) + "' | base64 -d > \"$d/run.sh\"\n")
	b.WriteString("rm -f \"$d/state\"\n")
	b.WriteString(`RUN="sh $d/run.sh > $d/log 2>&1"
if [ -d /run/systemd/system ] && command -v systemd-run >/dev/null 2>&1 && systemd-run --unit="sp-pitr-` + plan.ID + `" --collect --description="Server Panel point-in-time restore" /bin/sh -c "$RUN" >/dev/null 2>&1; then
  echo; echo '@@STARTED systemd'; echo '@@OK'; exit 0
fi
if command -v setsid >/dev/null 2>&1; then setsid /bin/sh -c "$RUN" </dev/null >/dev/null 2>&1 & else nohup /bin/sh -c "$RUN" </dev/null >/dev/null 2>&1 & fi
echo; echo '@@STARTED shell'; echo '@@OK'
`)
	return b.String()
}

// restoreJob is the detached job: it writes "@@DONE detail" or
// "@@FAILED reason" into $d/state and removes its login files.
func restoreJob(c Conn, plan RestorePlan) string {
	dir := JobDir(plan.ID)
	head := "umask 077\nd=" + quote(dir) + "\n"
	finish := `done_() { printf '@@DONE %s\n' "$*" > "$d/state.part"; mv -f "$d/state.part" "$d/state"; rm -f "$d/c" "$d/p" "$d/replay.sql"; exit 0; }
fail() { printf '@@FAILED %s\n' "$*" > "$d/state.part"; mv -f "$d/state.part" "$d/state"; rm -f "$d/c" "$d/p" "$d/replay.sql"; exit 0; }
`
	port := strconv.Itoa(c.Port)
	if c.postgres() {
		run := Root + "/postgresql/restore-" + plan.ID
		target := plan.At.UTC().Format("2006-01-02 15:04:05") + "+00"
		return head + finish + `export PGPASSFILE="$d/p"
PSQL=$(command -v psql) || fail '主机上没有 psql'
q() { "$PSQL" --no-password --no-psqlrc -h 127.0.0.1 -p ` + port + ` -U ` + quote(c.User) + ` -d postgres -At -c "$1" 2>"$d/err"; }
why() { head -n 3 "$d/err" 2>/dev/null | tr '\n' ' ' | cut -c1-300; }
` + asPostgres + `ver=$(q "SELECT current_setting('server_version_num')") || fail "连不上数据库：$(why)"
major=$((ver / 10000))
` + pgBin + `[ -n "$bin" ] || fail '找不到 PostgreSQL 服务端程序'
q 'SELECT pg_switch_wal()' >/dev/null 2>&1
sleep 5
[ -z "$(q "SELECT 1 FROM pg_database WHERE datname = '` + plan.Name + `'")" ] || fail '新数据库名已存在'
b=` + quote(plan.BaseDir) + `
[ -f "$b/base.tar.gz" ] || fail '基础备份已不在主机上'
need=$(du -sk "$b" | awk '{print $1*1024*4}')
free=$(df -Pk ` + Root + ` | awk 'NR==2{print $4*1024}')
[ "$free" -gt "$need" ] || fail "磁盘空间不够：需要约 $need 字节，只剩 $free 字节"
r=` + quote(run) + `
rm -rf "$r"; mkdir -p "$r" && chown postgres "$r" && chmod 700 "$r" || fail '无法创建临时目录'
as_pg tar -xzf "$b/base.tar.gz" -C "$r" || fail '解开基础备份失败'
[ -f "$b/pg_wal.tar.gz" ] && { as_pg tar -xzf "$b/pg_wal.tar.gz" -C "$r/pg_wal" || fail '解开 WAL 失败'; }
rm -f "$r/postmaster.pid" "$r/postmaster.opts"
` + tablespaceRestore(target) + `cleanup() { as_pg "$bin/pg_ctl" -D "$r" -m immediate stop >/dev/null 2>&1; rm -rf "$r"; }
cfg=$(q 'SHOW config_file')
grep -v -E '^[[:space:]]*(data_directory|hba_file|ident_file|external_pid_file|include|include_dir|include_if_exists|port|listen_addresses|unix_socket_directories|archive_mode|archive_command|logging_collector|ssl|ssl_[a-z_]*|shared_preload_libraries)[[:space:]]*=?' "$cfg" > "$r/postgresql.conf" 2>/dev/null || : > "$r/postgresql.conf"
grep -v -E '^[[:space:]]*(archive_mode|archive_command|archive_timeout|restore_command|recovery_target[a-z_]*|port|listen_addresses)[[:space:]]*=' "$r/postgresql.auto.conf" > "$r/auto.tmp" 2>/dev/null
cat "$r/auto.tmp" > "$r/postgresql.auto.conf" 2>/dev/null; rm -f "$r/auto.tmp"
cat >> "$r/postgresql.auto.conf" <<EOF
restore_command = 'gunzip -c ` + Root + `/postgresql/wal/%f.gz > %p'
recovery_target_time = '` + target + `'
recovery_target_action = 'promote'
EOF
printf 'local all all trust\n' > "$r/pg_hba.conf"
: > "$r/pg_ident.conf"
touch "$r/recovery.signal"
chown -R postgres "$r"
sec=$(date +%S); sec=${sec#0}
P=$(( 54300 + ${sec:-0} ))
opts="-c data_directory=$r -c config_file=$r/postgresql.conf -c hba_file=$r/pg_hba.conf -c ident_file=$r/pg_ident.conf -c external_pid_file= -c port=$P -c listen_addresses= -c unix_socket_directories=$r -c archive_mode=off -c logging_collector=off -c ssl=off -c shared_preload_libraries="
as_pg "$bin/pg_ctl" -D "$r" -l "$r/startup.log" -w -t 3600 -o "$opts" start >/dev/null 2>&1 || { m=$(tail -n 3 "$r/startup.log" 2>/dev/null | tr '\n' ' ' | cut -c1-300); cleanup; fail "临时实例没有启动：$m"; }
n=0
while :; do
  s=$(as_pg "$bin/psql" -h "$r" -p "$P" -d postgres -At -c 'SELECT pg_is_in_recovery()' 2>/dev/null)
  [ "$s" = f ] && break
  n=$((n+1)); [ $n -gt 3600 ] && { cleanup; fail '恢复一小时还没完成'; }
  if ! as_pg "$bin/pg_ctl" -D "$r" status >/dev/null 2>&1; then m=$(tail -n 3 "$r/startup.log" 2>/dev/null | tr '\n' ' ' | cut -c1-300); cleanup; fail "恢复中断：$m"; fi
  sleep 1
done
as_pg "$bin/psql" -h "$r" -p "$P" -d postgres -At -c ` + quote("SELECT 1 FROM pg_database WHERE datname = '"+strings.ReplaceAll(plan.Database, "'", "''")+"'") + ` 2>/dev/null | grep -q 1 || { cleanup; fail '那个时间点还没有这个数据库'; }
q "CREATE DATABASE ` + plan.Name + `" >/dev/null || { cleanup; fail "建新库失败：$(why)"; }
as_pg "$bin/pg_dump" -h "$r" -p "$P" --no-tablespaces ` + quote(plan.Database) + ` > "$d/dump.sql" 2>"$d/err" || { cleanup; fail "导出失败：$(why)"; }
"$PSQL" --no-password --no-psqlrc -h 127.0.0.1 -p ` + port + ` -U ` + quote(c.User) + ` -d ` + plan.Name + ` -q -v ON_ERROR_STOP=1 -f "$d/dump.sql" >/dev/null 2>"$d/err" || { rm -f "$d/dump.sql"; cleanup; fail "导入失败：$(why)"; }
rm -f "$d/dump.sql"
cleanup
tables=$("$PSQL" --no-password --no-psqlrc -h 127.0.0.1 -p ` + port + ` -U ` + quote(c.User) + ` -d ` + plan.Name + ` -At -c "SELECT count(*) FROM pg_tables WHERE schemaname NOT IN ('pg_catalog','information_schema')" 2>/dev/null)
done_ "tables=$tables"
`
	}
	stop := plan.At.UTC().Format("2006-01-02 15:04:05")
	return head + finish + `DBC=$(command -v mysql || command -v mariadb) || fail '主机上没有 mysql 客户端'
BL=$(command -v mysqlbinlog || command -v mariadb-binlog) || fail '主机上没有 mysqlbinlog'
LOGIN="--defaults-extra-file=$d/c --protocol=tcp --host=127.0.0.1 --port=` + port + `"
q() { "$DBC" $LOGIN --batch --raw --skip-column-names -e "$1" 2>"$d/err"; }
why() { grep -v -i 'password on the command line' "$d/err" 2>/dev/null | head -n 3 | tr '\n' ' ' | cut -c1-300; }
q 'SELECT 1' >/dev/null || fail "连不上数据库：$(why)"
[ -z "$(q "SELECT 1 FROM information_schema.schemata WHERE schema_name = '` + plan.Name + `'")" ] || fail '新数据库名已存在'
dump=` + quote(plan.BaseDir+"/"+plan.Database+".sql.gz") + `
[ -f "$dump" ] || fail '基础备份已不在主机上'
q 'FLUSH BINARY LOGS' >/dev/null 2>&1
q "CREATE DATABASE ` + plan.Name + `" >/dev/null || fail "建新库失败：$(why)"
gunzip -c "$dump" | "$DBC" $LOGIN --database=` + plan.Name + ` 2>"$d/err" || fail "导入基础备份失败：$(why)"
lb=$(q 'SELECT @@log_bin_basename')
bdir=$(dirname "$lb")
files=
on=
while IFS= read -r x; do
  n=$(basename "$x")
  [ "$n" = ` + quote(plan.StartFile) + ` ] && on=1
  [ -n "$on" ] && files="$files $bdir/$n"
done < "$lb.index"
[ -n "$files" ] || fail '需要的 binlog 已被清理'
skip=
"$BL" --help 2>/dev/null | grep -q -- '--skip-gtids' && skip=--skip-gtids
TZ=UTC "$BL" $skip --start-position=` + quote(plan.StartPos) + ` --stop-datetime=` + quote(stop) + ` --rewrite-db=` + quote(plan.Database+"->"+plan.Name) + ` --database=` + plan.Name + ` $files > "$d/replay.sql" 2>"$d/err" || fail "读取 binlog 失败：$(why)"
"$DBC" $LOGIN --database=` + plan.Name + ` < "$d/replay.sql" 2>"$d/err" || fail "重放 binlog 失败：$(why)"
tables=$(q "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = '` + plan.Name + `'")
done_ "tables=$tables"
`
}

// tablespaceRestore gives the temporary instance its own copy of every
// tablespace. The base names the directories the running server uses: with
// those, the temporary instance would replay into live data. A tablespace
// created after the base is made by the replay itself, at its live directory,
// so a base older than one cannot be used past that point.
func tablespaceRestore(target string) string {
	return `bad() { rm -rf "$r" "$d/w"; fail "$*"; }
cp "$r/tablespace_map" "$d/map" 2>/dev/null || : > "$d/map"
rm -f "$r/tablespace_map"
for x in "$r"/pg_tblspc/*; do [ -e "$x" ] || [ -L "$x" ] && rm -rf "$x"; done
for x in "$b"/*.tar.gz; do
  o=$(basename "$x" .tar.gz)
  case "$o" in ''|*[!0-9]*) continue;; esac
  as_pg mkdir -p "$r/tblspc/$o" && as_pg tar -xzf "$x" -C "$r/tblspc/$o" && as_pg ln -s "$r/tblspc/$o" "$r/pg_tblspc/$o" || bad "解开表空间 $o 失败"
done
while read -r o x; do
  [ -z "$o" ] || [ -L "$r/pg_tblspc/$o" ] || bad "基础备份里没有表空间 $o"
done < "$d/map"
[ -x "$bin/pg_waldump" ] || bad '找不到 pg_waldump（PostgreSQL 服务端程序）'
first=$(sed -n 's/.*(file \([0-9A-F]*\)).*/\1/p' "$r/backup_label" | head -n 1)
[ -n "$first" ] || bad '基础备份缺少 backup_label'
rm -rf "$d/w"; mkdir -p "$d/w"
prev=
for g in $(ls ` + Root + `/postgresql/wal | sed -n 's/^\([0-9A-F]\{24\}\)\.gz$/\1/p' | sort); do
  expr "x$g" \< "x$first" >/dev/null && continue
  gunzip -c "` + Root + `/postgresql/wal/$g.gz" > "$d/w/$g" 2>/dev/null || continue
  [ "$(echo "$prev" | cut -c1-8)" = "$(echo "$g" | cut -c1-8)" ] || prev=
  if "$bin/pg_waldump" -r Tablespace "$d/w/${prev:-$g}" "$d/w/$g" 2>/dev/null | grep -q 'desc: CREATE'; then
    TZ=UTC "$bin/pg_waldump" "$d/w/${prev:-$g}" "$d/w/$g" 2>/dev/null | awk -v target='` + strings.TrimSuffix(target, "+00") + `' '
      match($0, /COMMIT [0-9][0-9][0-9][0-9]-[0-9-]* [0-9:]*/) { if (substr($0, RSTART + 7, 19) > target) exit }
      /rmgr: Tablespace/ && /desc: CREATE/ { print "hit"; exit }' > "$d/hit"
    [ -s "$d/hit" ] && bad '基础备份之后新建过表空间，这个时间点需要更晚的基础备份'
  fi
  [ -n "$prev" ] && rm -f "$d/w/$prev"
  prev=$g
done
rm -rf "$d/w" "$d/hit" "$d/map"
`
}

// restorePollScript reads a job's state.
func restorePollScript(id string) string {
	dir := JobDir(id)
	return "d=" + quote(dir) + "\nif [ -f \"$d/state\" ]; then echo; cat \"$d/state\"; rm -rf \"$d\"; elif [ -d \"$d\" ]; then echo; echo '@@RUNNING'; else echo; echo '@@GONE'; fi\necho '@@OK'\n"
}

// Lines returns the values of every "@@name " line.
func Lines(output, name string) []string {
	out := []string{}
	prefix := "@@" + name
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimRight(line, "\r")
		if line == prefix {
			out = append(out, "")
			continue
		}
		if strings.HasPrefix(line, prefix+" ") || strings.HasPrefix(line, prefix+"|") {
			out = append(out, line[len(prefix)+1:])
		}
	}
	return out
}

// Line is the first value of "@@name".
func Line(output, name string) (string, bool) {
	values := Lines(output, name)
	if len(values) == 0 {
		return "", false
	}
	return strings.TrimSpace(values[0]), true
}

// outcome turns the script's markers into an error.
func outcome(output string, err error) error {
	if err != nil {
		return fmt.Errorf("%w: %v", ErrFailed, err)
	}
	if reason, ok := Line(output, "UNSUPPORTED"); ok {
		return fmt.Errorf("%w: %s", ErrUnsupported, reason)
	}
	if reason, ok := Line(output, "FAILED"); ok {
		return fmt.Errorf("%w: %s", ErrFailed, reason)
	}
	if _, ok := Line(output, "OK"); !ok {
		return fmt.Errorf("%w: 主机没有返回完整结果", ErrFailed)
	}
	return nil
}
