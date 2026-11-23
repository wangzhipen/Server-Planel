package dbreplica

import (
	"context"
	"crypto/rand"
	"fmt"
	"math/big"
	"net"
	"strconv"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
)

// ReplUser is the account replicas log in to the source with.
const ReplUser = "sp_repl"

// JobDir holds the copy job on the replica host. It survives a panel
// restart; the wizard polls it.
const JobDir = "/var/lib/server-panel/dbreplica"

// Endpoint is one side of a replication pair.
type Endpoint struct {
	HostID string
	Conn   Conn
}

// SetupRequest makes Replica follow Primary.
type SetupRequest struct {
	Primary Endpoint
	Replica Endpoint
	// PrimaryAddress is how the replica host reaches the primary host.
	PrimaryAddress string
	// ReplicaAddress is the address the primary sees the replica connect
	// from; the replication account is limited to it.
	ReplicaAddress string
	// Listen lets the primary listen on every address when it only listens
	// on 127.0.0.1 now.
	Listen bool
}

// Step is one finished part of the setup, for the wizard's log.
type Step struct {
	Name    string `json:"name"`
	Message string `json:"message"`
}

// randomPassword is 24 letters and digits: safe in every quoting used here.
func randomPassword() (string, error) {
	const alphabet = "abcdefghijkmnpqrstuvwxyzABCDEFGHJKLMNPQRSTUVWXYZ23456789"
	out := make([]byte, 24)
	for i := range out {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(alphabet))))
		if err != nil {
			return "", err
		}
		out[i] = alphabet[n.Int64()]
	}
	return string(out), nil
}

func (s *Service) run(ctx context.Context, user hosts.User, hostID, script string) (string, error) {
	output, code, err := s.Run(ctx, user, hostID, script, changeTimeout)
	if err := outcome(output, code, err); err != nil {
		return "", err
	}
	if _, ok := marker(output, "__OK__"); !ok {
		return "", fmt.Errorf("%w: 主机没有返回完整结果", ErrFailed)
	}
	return output, nil
}

// mysqlConfigScript writes the replication settings into the server's
// configuration directory and restarts it when they changed.
func mysqlConfigScript(c Conn, serverID int64, primary, listen bool) string {
	lines := []string{"[mysqld]", "server-id = " + strconv.FormatInt(serverID, 10)}
	if primary {
		lines = append(lines, "log_bin = mysql-bin", "binlog_format = ROW")
		if listen {
			lines = append(lines, "bind-address = 0.0.0.0")
		}
	} else {
		lines = append(lines, "relay_log = relay-bin", "read_only = ON")
	}
	config := "# Written by Server Panel (database replication).\n" + strings.Join(lines, "\n") + "\n"
	return prelude(c) + `dir=
for x in /etc/mysql/mysql.conf.d /etc/mysql/mariadb.conf.d /etc/my.cnf.d /etc/mysql/conf.d; do
  if [ -d "$x" ]; then dir=$x; break; fi
done
[ -n "$dir" ] || { echo; echo '__UNSUPPORTED__ 找不到 MySQL 配置目录（/etc/mysql 或 /etc/my.cnf.d），数据库可能运行在容器里'; exit 0; }
unit=
for x in mysql mysqld mariadb; do
  if systemctl is-active --quiet "$x" 2>/dev/null; then unit=$x; break; fi
done
[ -n "$unit" ] || { echo; echo '__UNSUPPORTED__ 数据库不是以系统服务运行（可能在容器里），无法自动修改配置'; exit 0; }
f="$dir/zz-server-panel-replication.cnf"
` + secretFile("new", config) + `if [ -f "$f" ] && cmp -s "$f" "$d/new"; then
  echo; echo '__STEP__ 配置无需修改'
else
  [ -f "$f" ] && cp -p "$f" "$f.bak"
  cp "$d/new" "$f" && chmod 644 "$f"
  if ! systemctl restart "$unit"; then
    if [ -f "$f.bak" ]; then mv -f "$f.bak" "$f"; else rm -f "$f"; fi
    systemctl restart "$unit"
    printf '\n__FAILED__ 重启 %s 失败，已恢复原配置：%s\n' "$unit" "$(journalctl -u "$unit" -n 3 --no-pager 2>/dev/null | tr '\n' ' ' | cut -c1-300)"
    exit 0
  fi
  n=0
  until q 'SELECT 1' >/dev/null; do
    n=$((n+1)); [ $n -gt 30 ] && { printf '\n__FAILED__ %s 重启后 30 秒仍连不上\n' "$unit"; exit 0; }
    sleep 1
  done
  printf '\n__STEP__ 已写入 %s 并重启 %s\n' "$f" "$unit"
fi
echo; echo __OK__
`
}

// postgresPrimaryScript makes a PostgreSQL server accept the replica:
// wal_level, wal senders, listening address and a pg_hba line for the
// replication account from the replica's address only.
func postgresPrimaryScript(c Conn, replicaAddress string, listen bool) string {
	cidr := replicaAddress
	if ip := net.ParseIP(replicaAddress); ip != nil {
		if ip.To4() != nil {
			cidr = replicaAddress + "/32"
		} else {
			cidr = replicaAddress + "/128"
		}
	}
	line := "host replication " + ReplUser + " " + cidr + " scram-sha-256"
	return prelude(c) + `restart=
hba=$(q 'SHOW hba_file')
[ -f "$hba" ] || { printf '\n__FAILED__ 找不到 pg_hba.conf（%s）\n' "$hba"; exit 0; }
method=scram-sha-256
[ "$(q 'SHOW password_encryption')" = md5 ] && method=md5
line=$(printf '%s' ` + quote(line) + ` | sed "s/scram-sha-256$/$method/")
if ! grep -qxF "$line" "$hba"; then
  cp -p "$hba" "$hba.server-panel.bak"
  printf '%s\n' "$line" >> "$hba"
  echo; echo '__STEP__ 已允许从库地址在 pg_hba.conf 里连接复制'
fi
if [ "$(q 'SHOW wal_level')" = minimal ]; then q "ALTER SYSTEM SET wal_level = 'replica'" >/dev/null && restart=1; fi
if [ "$(q 'SHOW max_wal_senders')" -lt 4 ] 2>/dev/null; then q 'ALTER SYSTEM SET max_wal_senders = 10' >/dev/null && restart=1; fi
listen=$(q 'SHOW listen_addresses')
if [ ` + quote(strconv.FormatBool(listen)) + ` = true ] && [ "$listen" != '*' ] && [ "$listen" != '0.0.0.0' ]; then
  q "ALTER SYSTEM SET listen_addresses = '*'" >/dev/null && restart=1
fi
if [ -n "$restart" ]; then
  unit=$(systemctl list-units --type=service --state=active --no-legend 'postgresql*' 2>/dev/null | awk '{print $1}' | grep -v '^postgresql.service$' | head -n 1)
  [ -n "$unit" ] || unit=$(systemctl list-units --type=service --state=active --no-legend 'postgresql*' 2>/dev/null | awk '{print $1}' | head -n 1)
  [ -n "$unit" ] || { echo; echo '__UNSUPPORTED__ PostgreSQL 不是以系统服务运行，无法自动重启使设置生效'; exit 0; }
  systemctl restart "$unit" || { printf '\n__FAILED__ 重启 %s 失败\n' "$unit"; exit 0; }
  n=0
  until q 'SELECT 1' >/dev/null; do
    n=$((n+1)); [ $n -gt 30 ] && { printf '\n__FAILED__ %s 重启后 30 秒仍连不上\n' "$unit"; exit 0; }
    sleep 1
  done
  printf '\n__STEP__ 已修改复制设置并重启 %s\n' "$unit"
else
  q 'SELECT pg_reload_conf()' >/dev/null
fi
echo; echo __OK__
`
}

// userScript creates (or resets) the replication account on the primary.
func userScript(c Conn, replicaAddress, password string) string {
	var sql string
	if c.postgres() {
		sql = "DO $$BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = '" + ReplUser + "') THEN CREATE ROLE " + ReplUser + " WITH REPLICATION LOGIN; END IF; END$$;\n" +
			"ALTER ROLE " + ReplUser + " WITH REPLICATION LOGIN PASSWORD " + sqlString(password, true) + ";\n"
	} else {
		account := "'" + ReplUser + "'@" + sqlString(replicaAddress, false)
		// The copy reads every user database through this account, so it
		// may read and lock as well as replicate; only from the replica.
		sql = "CREATE USER IF NOT EXISTS " + account + " IDENTIFIED BY " + sqlString(password, false) + ";\n" +
			"ALTER USER " + account + " IDENTIFIED BY " + sqlString(password, false) + ";\n" +
			"GRANT REPLICATION SLAVE, REPLICATION CLIENT, SELECT, RELOAD, LOCK TABLES, SHOW VIEW, TRIGGER, EVENT, PROCESS ON *.* TO " + account + ";\n"
	}
	return prelude(c) + secretFile("u.sql", sql) + `qf "$d/u.sql" || { printf '\n__FAILED__ 创建复制账号失败：%s\n' "$(why)"; exit 0; }
echo; echo '__STEP__ 已创建复制账号 ` + ReplUser + `'
echo; echo __OK__
`
}

// serverID reads @@server_id of a MySQL server.
func (s *Service) serverID(ctx context.Context, user hosts.User, hostID string, c Conn) (int64, error) {
	status, err := s.Status(ctx, user, hostID, c)
	if err != nil {
		return 0, err
	}
	return status.ServerID, nil
}

func stepsOf(output string) []Step {
	steps := []Step{}
	for _, message := range markers(output, "__STEP__ ") {
		steps = append(steps, Step{Message: strings.TrimSpace(message)})
	}
	return steps
}

// Setup prepares both servers and starts the copy on the replica host. The
// copy runs on its own; CopyStatus follows it.
func (s *Service) Setup(ctx context.Context, user hosts.User, request SetupRequest) ([]Step, error) {
	p, r := request.Primary, request.Replica
	if p.HostID == "" || r.HostID == "" || p.HostID == r.HostID {
		return nil, invalid("主库和从库必须是两台不同的主机")
	}
	if !p.Conn.valid() || !r.Conn.valid() {
		return nil, invalid("两台主机都要先在数据库页连接数据库")
	}
	if p.Conn.postgres() != r.Conn.postgres() {
		return nil, invalid("主库和从库必须是同一种数据库")
	}
	if !validAddress(request.PrimaryAddress) || !validAddress(request.ReplicaAddress) {
		return nil, invalid("主库或从库地址无效")
	}
	primary, err := s.Status(ctx, user, p.HostID, p.Conn)
	if err != nil {
		return nil, fmt.Errorf("主库：%w", err)
	}
	if primary.Role == "replica" {
		return nil, invalid("主库本身是从库，不能再作为主库")
	}
	if primary.LocalOnly && !request.Listen {
		return nil, invalid("主库只监听 127.0.0.1，从库连不上；请勾选「让主库监听所有地址」")
	}
	replica, err := s.Status(ctx, user, r.HostID, r.Conn)
	if err != nil {
		return nil, fmt.Errorf("从库：%w", err)
	}
	if replica.Role == "replica" {
		return nil, invalid("从库已经在复制 %s，请先解除", replica.Replica.SourceHost)
	}
	if len(replica.Replicas) > 0 {
		return nil, invalid("从库自己还有从库连着，不能改成从库")
	}
	if !p.Conn.postgres() && primary.Engine != replica.Engine {
		return nil, invalid("主库是 %s，从库是 %s：请用同一种数据库", primary.Engine, replica.Engine)
	}
	password, err := randomPassword()
	if err != nil {
		return nil, err
	}
	steps := []Step{}
	add := func(name, output string) {
		for _, step := range stepsOf(output) {
			step.Name = name
			steps = append(steps, step)
		}
	}
	if p.Conn.postgres() {
		output, err := s.run(ctx, user, p.HostID, postgresPrimaryScript(p.Conn, request.ReplicaAddress, request.Listen))
		if err != nil {
			return steps, fmt.Errorf("主库：%w", err)
		}
		add("primary", output)
	} else {
		id := primary.ServerID
		if id == 0 {
			id = 1
		}
		output, err := s.run(ctx, user, p.HostID, mysqlConfigScript(p.Conn, id, true, request.Listen))
		if err != nil {
			return steps, fmt.Errorf("主库：%w", err)
		}
		add("primary", output)
		replicaID := replica.ServerID
		if replicaID == 0 || replicaID == id {
			n, _ := rand.Int(rand.Reader, big.NewInt(9000))
			replicaID = 100 + n.Int64()
		}
		output, err = s.run(ctx, user, r.HostID, mysqlConfigScript(r.Conn, replicaID, false, false))
		if err != nil {
			return steps, fmt.Errorf("从库：%w", err)
		}
		add("replica", output)
	}
	output, err := s.run(ctx, user, p.HostID, userScript(p.Conn, request.ReplicaAddress, password))
	if err != nil {
		return steps, fmt.Errorf("主库：%w", err)
	}
	add("primary", output)
	script := mysqlCopyScript(r.Conn, request.PrimaryAddress, p.Conn.Port, password)
	if r.Conn.postgres() {
		script = postgresCopyScript(r.Conn, request.PrimaryAddress, p.Conn.Port, password)
	}
	output, err = s.run(ctx, user, r.HostID, script)
	if err != nil {
		return steps, fmt.Errorf("从库：%w", err)
	}
	add("replica", output)
	return steps, nil
}

// jobPrelude is the start of every copy job: its own directory, a status
// file the wizard reads and fail() that records the reason.
const jobPrelude = `#!/bin/sh
J=` + JobDir + `
exec >>"$J/log" 2>&1
fail() { echo "failed $*" > "$J/status"; rm -f "$J"/c-* "$J"/*.sql; echo "失败：$*"; exit 1; }
echo running > "$J/status"
`

// startJob is the script that writes the job and its secrets and starts it
// in the background, detached from the panel's session.
func startJob(job string, secrets map[string]string, check string) string {
	var b strings.Builder
	b.WriteString("umask 077\nmkdir -p " + JobDir + " && chmod 711 " + JobDir + "\n")
	b.WriteString("if [ -f " + JobDir + "/status ] && [ \"$(cat " + JobDir + "/status)\" = running ] && [ -f " + JobDir + "/pid ] && kill -0 \"$(cat " + JobDir + "/pid)\" 2>/dev/null; then echo; echo '__FAILED__ 上一次复制初始化还在进行'; exit 0; fi\n")
	b.WriteString(check)
	b.WriteString("d=" + JobDir + "\nrm -f \"$d\"/c-* \"$d\"/*.sql \"$d/log\"\n")
	for name, data := range secrets {
		b.WriteString(secretFile(name, data))
	}
	b.WriteString("cat > \"$d/job.sh\" <<'SP_JOB_END'\n" + job + "SP_JOB_END\n")
	b.WriteString("chmod 700 \"$d/job.sh\"\necho running > \"$d/status\"\n")
	b.WriteString("if command -v setsid >/dev/null 2>&1; then setsid sh \"$d/job.sh\" </dev/null >/dev/null 2>&1 & else nohup sh \"$d/job.sh\" </dev/null >/dev/null 2>&1 & fi\n")
	b.WriteString("echo $! > \"$d/pid\"\necho; echo '__STEP__ 已在从库上开始复制初始数据'\necho; echo __OK__\n")
	return b.String()
}

// reachCheck fails the start when the replica cannot open a TCP connection
// to the primary (a firewall or security group in between).
func reachCheck(address string, port int) string {
	target := quote(address) + " " + strconv.Itoa(port)
	return "ok=\n" +
		"if command -v nc >/dev/null 2>&1; then nc -z -w 5 " + target + " && ok=1; " +
		"elif command -v bash >/dev/null 2>&1; then timeout 5 bash -c 'exec 3<>/dev/tcp/$0/$1' " + target + " && ok=1; else ok=1; fi\n" +
		"[ -n \"$ok\" ] || { printf '\\n__FAILED__ 从库连不上 %s 的 %s 端口：检查主库防火墙和云安全组是否对从库放行\\n' " + target + "; exit 0; }\n"
}

func mysqlCopyScript(r Conn, primaryAddress string, primaryPort int, password string) string {
	pa, pp := quote(primaryAddress), strconv.Itoa(primaryPort)
	// Changing the source host resets the log position, so the account is
	// set first and the dump then sets the position it was taken at.
	change := func(statement, prefix, extra string) string {
		return statement + " " + prefix + "_HOST=" + sqlString(primaryAddress, false) + ", " + prefix + "_PORT=" + pp +
			", " + prefix + "_USER='" + ReplUser + "', " + prefix + "_PASSWORD=" + sqlString(password, false) + extra + ";\n"
	}
	secrets := map[string]string{
		"c-src":          mysqlOptions(ReplUser, password),
		"c-dst":          mysqlOptions(r.User, r.Password),
		"change-old.sql": change("CHANGE MASTER TO", "MASTER", ""),
		"change-80.sql":  change("CHANGE MASTER TO", "MASTER", ", GET_MASTER_PUBLIC_KEY=1"),
		"change-new.sql": change("CHANGE REPLICATION SOURCE TO", "SOURCE", ", GET_SOURCE_PUBLIC_KEY=1"),
	}
	job := jobPrelude + `DBC=$(command -v mysql || command -v mariadb) || fail "没有 mysql 客户端"
DUMP=$(command -v mysqldump || command -v mariadb-dump) || fail "没有 mysqldump"
src() { "$DBC" --defaults-extra-file="$J/c-src" --host=` + pa + ` --port=` + pp + ` --connect-timeout=10 $pk --batch --skip-column-names -e "$1"; }
dst() { "$DBC" --defaults-extra-file="$J/c-dst" --protocol=tcp --host=127.0.0.1 --port=` + strconv.Itoa(r.Port) + ` --batch --skip-column-names "$@"; }
pk=; "$DBC" --help 2>/dev/null | grep -q -- '--get-server-public-key' && pk=--get-server-public-key
echo "读取主库的数据库列表"
dbs=$(src "SELECT SCHEMA_NAME FROM information_schema.SCHEMATA WHERE SCHEMA_NAME NOT IN ('mysql','information_schema','performance_schema','sys')") || fail "用复制账号连不上主库"
ver=$(dst -e 'SELECT VERSION()') || fail "连不上本机数据库"
case "$ver" in
  *MariaDB*|5.*) new=; change=change-old.sql ;;
  8.0.[0-9]|8.0.[0-9]-*|8.0.1[0-9]*|8.0.2[0-2]*) new=; change=change-80.sql ;;
  *) new=1; change=change-new.sql ;;
esac
if [ -n "$new" ]; then dst -e 'STOP REPLICA' 2>/dev/null; else dst -e 'STOP SLAVE' 2>/dev/null; fi
dst < "$J/$change" || fail "设置主库地址失败"
if [ -n "$dbs" ]; then
  opt=--master-data=1; "$DUMP" --help 2>/dev/null | grep -q -- '--source-data' && opt=--source-data=1
  set --
  while IFS= read -r db; do
    case "$db" in ''|-*|*[[:space:]'*''?''['']'';''&''|''$''"'\\]*) continue ;; esac
    set -- "$@" "$db"
  done <<SP_DBS
$dbs
SP_DBS
  if [ "$#" -gt 0 ]; then
    echo "复制数据库：$*"
    { "$DUMP" --defaults-extra-file="$J/c-src" --host=` + pa + ` --port=` + pp + ` $pk --single-transaction $opt --routines --events --triggers --databases -- "$@" || echo "SELECT server_panel_dump_failed();"; } | dst || fail "导入主库数据失败，见上面的报错"
  fi
else
  echo "主库没有用户数据库，只记录日志位置"
  pos=$(src 'SHOW MASTER STATUS' 2>/dev/null || src 'SHOW BINARY LOG STATUS') || fail "读不到主库的日志位置"
  file=$(echo "$pos" | head -n 1 | cut -f1); at=$(echo "$pos" | head -n 1 | cut -f2)
  [ -n "$file" ] || fail "主库没有开启 binlog"
  if [ -n "$new" ]; then dst -e "CHANGE REPLICATION SOURCE TO SOURCE_LOG_FILE='$file', SOURCE_LOG_POS=$at" || fail "设置日志位置失败"
  else dst -e "CHANGE MASTER TO MASTER_LOG_FILE='$file', MASTER_LOG_POS=$at" || fail "设置日志位置失败"; fi
fi
if [ -n "$new" ]; then dst -e 'START REPLICA' || fail "启动复制失败"; else dst -e 'START SLAVE' || fail "启动复制失败"; fi
rm -f "$J"/c-* "$J"/*.sql
sleep 5
echo "复制已启动"
echo done > "$J/status"
`
	return startJob(job, secrets, reachCheck(primaryAddress, primaryPort))
}

func postgresCopyScript(r Conn, primaryAddress string, primaryPort int, password string) string {
	secrets := map[string]string{
		"c-src": pgpass(ReplUser, password),
	}
	// The data directory and the server's major version are read while it
	// still runs; the job then replaces the directory, keeping the old one.
	check := prelude(r) + `datadir=$(q 'SHOW data_directory')
ver_num=$(q 'SHOW server_version_num')
major=$(( ${ver_num:-0} / 10000 ))
[ -d "$datadir" ] || { printf '\n__FAILED__ 读不到数据目录\n'; exit 0; }
unit=$(systemctl list-units --type=service --state=active --no-legend 'postgresql*' 2>/dev/null | awk '{print $1}' | grep -v '^postgresql.service$' | head -n 1)
[ -n "$unit" ] || unit=$(systemctl list-units --type=service --state=active --no-legend 'postgresql*' 2>/dev/null | awk '{print $1}' | head -n 1)
[ -n "$unit" ] || { echo; echo '__UNSUPPORTED__ PostgreSQL 不是以系统服务运行（可能在容器里），无法自动初始化从库'; exit 0; }
base=
for x in /usr/lib/postgresql/$major/bin/pg_basebackup /usr/pgsql-$major/bin/pg_basebackup $(command -v pg_basebackup); do
  if [ -x "$x" ]; then base=$x; break; fi
done
[ -n "$base" ] || { echo; echo '__UNSUPPORTED__ 主机上没有 pg_basebackup'; exit 0; }
` + reachCheck(primaryAddress, primaryPort) + `rm -rf "$d"
trap - EXIT
mkdir -p ` + JobDir + `
printf 'datadir=%s\nunit=%s\nbase=%s\n' "$(printf %s "$datadir" | sed "s/'/'\\\\''/g;s/^/'/;s/$/'/")" "$unit" "$base" > ` + JobDir + `/env
`
	job := jobPrelude + `. "$J/env"
chown postgres "$J/c-src"
old="$datadir.server-panel-$(date +%Y%m%d%H%M%S)"
echo "停止 $unit"
systemctl stop "$unit" || fail "停止 $unit 失败"
mv "$datadir" "$old" || { systemctl start "$unit"; fail "无法移走原数据目录"; }
mkdir -m 700 "$datadir" && chown postgres:postgres "$datadir" || { mv "$old" "$datadir"; systemctl start "$unit"; fail "无法创建数据目录"; }
echo "从主库复制数据（pg_basebackup），原数据目录保存在 $old"
if ! runuser -u postgres -- env PGPASSFILE="$J/c-src" "$base" -h ` + quote(primaryAddress) + ` -p ` + strconv.Itoa(primaryPort) + ` -U ` + ReplUser + ` -D "$datadir" -R -X stream -P --no-password; then
  rm -rf "$datadir"; mv "$old" "$datadir"; systemctl start "$unit"
  fail "pg_basebackup 失败，已恢复原数据目录"
fi
systemctl start "$unit" || fail "启动 $unit 失败，原数据目录在 $old"
rm -f "$J"/c-*
echo "从库已启动"
echo done > "$J/status"
`
	return startJob(job, secrets, check)
}

// CopyState is the copy job on the replica host.
type CopyState struct {
	// State is none, running, done or failed.
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	Log    string `json:"log,omitempty"`
}

// CopyStatus reads the copy job. The log holds what the job printed, never
// a password: the job keeps them in files.
func (s *Service) CopyStatus(ctx context.Context, user hosts.User, hostID string) (CopyState, error) {
	script := `J=` + JobDir + `
if [ ! -f "$J/status" ]; then echo; echo '__STATE__ none'; echo; echo __OK__; exit 0; fi
st=$(cat "$J/status")
if [ "$st" = running ] && ! kill -0 "$(cat "$J/pid" 2>/dev/null)" 2>/dev/null; then st="failed 初始化进程意外退出"; fi
printf '\n__STATE__ %s\n' "$st"
tail -c 4000 "$J/log" 2>/dev/null | tr '\r' '\n' | tail -n 40 | sed 's/^/__LOG__ /'
echo; echo __OK__
`
	output, err := s.run(ctx, user, hostID, script)
	if err != nil {
		return CopyState{}, err
	}
	state, _ := marker(output, "__STATE__")
	result := CopyState{State: state}
	if reason, ok := strings.CutPrefix(state, "failed"); ok {
		result.State, result.Reason = "failed", strings.TrimSpace(reason)
	}
	result.Log = strings.Join(markers(output, "__LOG__ "), "\n")
	return result, nil
}

// Stop ends replication on a replica: MySQL forgets its source and accepts
// writes again; PostgreSQL is promoted to a primary of its own.
func (s *Service) Stop(ctx context.Context, user hosts.User, hostID string, c Conn) error {
	if !c.valid() {
		return invalid("数据库连接不完整")
	}
	status, err := s.Status(ctx, user, hostID, c)
	if err != nil {
		return err
	}
	if status.Role != "replica" {
		return invalid("这台数据库不是从库")
	}
	var script string
	if c.postgres() {
		script = prelude(c) + `q 'SELECT pg_promote(true, 60)' >/dev/null || { printf '\n__FAILED__ 提升为主库失败：%s\n' "$(why)"; exit 0; }
echo; echo __OK__
`
	} else {
		script = prelude(c) + `if q 'STOP REPLICA' >/dev/null 2>&1; then q 'RESET REPLICA ALL' >/dev/null; else q 'STOP SLAVE' >/dev/null; q 'RESET SLAVE ALL' >/dev/null; fi
q 'SET GLOBAL read_only = OFF' >/dev/null
for f in /etc/mysql/mysql.conf.d /etc/mysql/mariadb.conf.d /etc/my.cnf.d /etc/mysql/conf.d; do
  f="$f/zz-server-panel-replication.cnf"
  [ -f "$f" ] && sed -i '/^read_only/d' "$f"
done
echo; echo __OK__
`
	}
	_, err = s.run(ctx, user, hostID, script)
	return err
}
