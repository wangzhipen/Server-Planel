// Package dbreplica shows and sets up database replication between two of
// the panel's hosts: MySQL or MariaDB (binary log, one source and its
// replicas) and PostgreSQL (streaming replication with a hot standby).
//
// Everything runs as fixed POSIX scripts on the hosts. Passwords never appear
// in a command line: they go base64-encoded into a script, are decoded into a
// mode 0600 file under a private temporary directory and are removed when the
// script ends. Only marker lines of the output are read, because a host
// reached through an interactive shell echoes the script (with its encoded
// secrets) back first; raw output is never returned.
package dbreplica

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/shellquote"
)

var (
	ErrInvalid     = errors.New("invalid request")
	ErrUnsupported = errors.New("not supported on this host")
	// ErrFailed is a step the host or database refused; the reason says why.
	ErrFailed = errors.New("replication step failed")
)

// Runner runs a POSIX shell script as root on the host for user.
type Runner func(ctx context.Context, user hosts.User, hostID, script string, timeout time.Duration) (string, int, error)

type Service struct {
	Run Runner
}

// Conn is how the panel logs in to a host's database: the saved connection
// of the database page.
type Conn struct {
	Engine   string // mysql | mariadb | postgresql
	Port     int
	User     string
	Password string
}

func (c Conn) postgres() bool { return c.Engine == "postgresql" }

func (c Conn) valid() bool {
	return (c.Engine == "mysql" || c.Engine == "mariadb" || c.Engine == "postgresql") && c.Port > 0 && c.Port < 65536 && c.User != "" && !strings.ContainsAny(c.User, "\x00\n\r")
}

// Replica is this server's own replication from a source.
type Replica struct {
	SourceHost string `json:"sourceHost"`
	SourcePort int    `json:"sourcePort,omitempty"`
	// IORunning: receiving changes (MySQL IO thread, PostgreSQL WAL receiver).
	IORunning bool `json:"ioRunning"`
	// SQLRunning: applying them (MySQL SQL thread; PostgreSQL replay not paused).
	SQLRunning bool `json:"sqlRunning"`
	// LagSeconds is nil when the server cannot tell (a stopped thread).
	LagSeconds *float64 `json:"lagSeconds,omitempty"`
	LastError  string   `json:"lastError,omitempty"`
}

// Downstream is a replica connected to this server.
type Downstream struct {
	Address    string   `json:"address"`
	State      string   `json:"state,omitempty"`
	LagSeconds *float64 `json:"lagSeconds,omitempty"`
}

type Status struct {
	Engine  string `json:"engine"`
	Version string `json:"version"`
	// Role is primary (has replicas or writes a log they could follow),
	// replica or standalone.
	Role     string       `json:"role"`
	ServerID int64        `json:"serverId,omitempty"`
	BinlogOn bool         `json:"binlogOn,omitempty"`
	ReadOnly bool         `json:"readOnly,omitempty"`
	WalLevel string       `json:"walLevel,omitempty"`
	Replica  *Replica     `json:"replica,omitempty"`
	Replicas []Downstream `json:"replicas"`
	// LocalOnly: the server only listens on 127.0.0.1, so no replica can
	// reach it until setup changes that.
	LocalOnly bool `json:"localOnly,omitempty"`
}

// Problem is what is wrong with this server's own replication, "" when it
// is fine or it is not a replica.
func (s Status) Problem(maxLag float64) (level, text string) {
	r := s.Replica
	if r == nil {
		return "", ""
	}
	if !r.IORunning || !r.SQLRunning {
		text = "复制已停止"
		if r.LastError != "" {
			text += "：" + r.LastError
		}
		return "critical", text
	}
	if maxLag > 0 && r.LagSeconds != nil && *r.LagSeconds > maxLag {
		return "warning", fmt.Sprintf("复制延迟 %.0f 秒，超过 %.0f 秒", *r.LagSeconds, maxLag)
	}
	return "", ""
}

func invalid(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrInvalid, fmt.Sprintf(format, args...))
}

func unsupported(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrUnsupported, fmt.Sprintf(format, args...))
}

var quote = shellquote.Quote

const (
	readTimeout   = 45 * time.Second
	changeTimeout = 4 * time.Minute
)

// marker finds a line starting with name. Only a line start counts: a host
// reached through an interactive shell echoes the script back first.
func marker(output, name string) (string, bool) {
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimLeft(line, "\r"); strings.HasPrefix(line, name) {
			return strings.TrimRight(strings.TrimSpace(line[len(name):]), "\r"), true
		}
	}
	return "", false
}

func markers(output, name string) []string {
	values := []string{}
	for _, line := range strings.Split(output, "\n") {
		if line = strings.TrimLeft(line, "\r"); strings.HasPrefix(line, name) {
			values = append(values, strings.TrimRight(line[len(name):], "\r"))
		}
	}
	return values
}

// outcome turns the shared failure markers into errors.
func outcome(output string, code int, err error) error {
	if err != nil {
		return err
	}
	if reason, ok := marker(output, "__UNSUPPORTED__"); ok {
		return unsupported("%s", reason)
	}
	if reason, ok := marker(output, "__FAILED__"); ok {
		return fmt.Errorf("%w: %s", ErrFailed, reason)
	}
	if code != 0 {
		return fmt.Errorf("%w: 脚本退出码 %d", ErrFailed, code)
	}
	return nil
}

// secretFile is a script line writing data to $d/name with mode 0600.
func secretFile(name string, data string) string {
	return "printf %s '" + base64.StdEncoding.EncodeToString([]byte(data)) + "' | base64 -d > \"$d/" + name + "\"\n"
}

// optionValue quotes a value for a MySQL option file.
func optionValue(value string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(value) + `"`
}

// mysqlOptions is a [client] option file for c.
func mysqlOptions(user, password string) string {
	return "[client]\nuser=" + optionValue(user) + "\npassword=" + optionValue(password) + "\n"
}

// pgpass is a .pgpass line matching any server for user.
func pgpass(user, password string) string {
	escape := strings.NewReplacer(`\`, `\\`, `:`, `\:`)
	return "*:*:*:" + escape.Replace(user) + ":" + escape.Replace(password) + "\n"
}

// sqlString quotes a SQL string literal for MySQL and PostgreSQL alike
// (standard_conforming_strings on; MySQL also treats backslash specially).
func sqlString(value string, postgres bool) string {
	value = strings.ReplaceAll(value, "'", "''")
	if !postgres {
		value = strings.ReplaceAll(value, `\`, `\\`)
	}
	return "'" + value + "'"
}

// prelude opens a private directory, writes the login of c into it and
// defines q (one statement, rows tab or | separated) and qv (vertical,
// MySQL) for the local server.
func prelude(c Conn) string {
	var b strings.Builder
	b.WriteString("umask 077\nd=$(mktemp -d /tmp/sp-repl.XXXXXX) || { echo; echo '__FAILED__ 无法创建临时目录'; exit 0; }\ntrap 'rm -rf \"$d\"' EXIT\n")
	if c.postgres() {
		b.WriteString(secretFile("p", pgpass(c.User, c.Password)))
		b.WriteString("export PGPASSFILE=\"$d/p\"\n")
		b.WriteString("PSQL=$(command -v psql) || { echo; echo '__UNSUPPORTED__ 主机上没有 psql 客户端'; exit 0; }\n")
		b.WriteString("q() { \"$PSQL\" --no-password --no-psqlrc -h 127.0.0.1 -p " + strconv.Itoa(c.Port) + " -U " + quote(c.User) + " -d postgres -At -F '|' -c \"$1\" 2>\"$d/err\"; }\n")
		b.WriteString("qf() { \"$PSQL\" --no-password --no-psqlrc -h 127.0.0.1 -p " + strconv.Itoa(c.Port) + " -U " + quote(c.User) + " -d postgres -At -v ON_ERROR_STOP=1 -f \"$1\" 2>\"$d/err\" >/dev/null; }\n")
	} else {
		b.WriteString(secretFile("c", mysqlOptions(c.User, c.Password)))
		b.WriteString("DBC=$(command -v mysql || command -v mariadb) || { echo; echo '__UNSUPPORTED__ 主机上没有 mysql 客户端'; exit 0; }\n")
		login := "--defaults-extra-file=\"$d/c\" --protocol=tcp --host=127.0.0.1 --port=" + strconv.Itoa(c.Port) + " --connect-timeout=10"
		args := login + " --batch --raw --skip-column-names"
		b.WriteString("q() { \"$DBC\" " + args + " -e \"$1\" 2>\"$d/err\"; }\n")
		// Vertical output needs the column names: they are the field names.
		b.WriteString("qv() { \"$DBC\" " + login + " --raw -E -e \"$1\" 2>\"$d/err\"; }\n")
		b.WriteString("qf() { \"$DBC\" " + args + " < \"$1\" 2>\"$d/err\" >/dev/null; }\n")
	}
	// The first line of the database's complaint, without the password
	// warning the mysql client prints.
	b.WriteString("why() { grep -v -i 'password on the command line' \"$d/err\" | head -n 3 | tr '\\n' ' ' | cut -c1-300; }\n")
	b.WriteString("q 'SELECT 1' >/dev/null || { printf '\\n__FAILED__ 连不上本机数据库：%s\\n' \"$(why)\"; exit 0; }\n")
	return b.String()
}

func mysqlStatusScript(c Conn) string {
	return prelude(c) + `printf '\n__VERSION__ %s\n' "$(q "SELECT CONCAT_WS('|',VERSION(),@@server_id,@@log_bin,@@read_only)")"
printf '\n__BIND__ %s\n' "$(q "SHOW VARIABLES LIKE 'bind_address'" | cut -f2)"
r=$(qv 'SHOW REPLICA STATUS') || r=$(qv 'SHOW SLAVE STATUS')
printf '%s\n' "$r" | sed -n 's/^ *\([A-Za-z_]*\): \(.*\)$/__RS__ \1=\2/p'
q "SELECT HOST, COALESCE(STATE,'') FROM information_schema.PROCESSLIST WHERE COMMAND LIKE 'Binlog Dump%'" | sed 's/^/__DOWN__ /'
echo; echo __OK__
`
}

func postgresStatusScript(c Conn) string {
	return prelude(c) + `printf '\n__VERSION__ %s\n' "$(q "SELECT current_setting('server_version'), pg_is_in_recovery(), current_setting('wal_level'), current_setting('listen_addresses')")"
if [ "$(q 'SELECT pg_is_in_recovery()')" = t ]; then
  printf '\n__RECV__ %s\n' "$(q "SELECT COALESCE(sender_host,''), COALESCE(sender_port,0), status FROM pg_stat_wal_receiver")"
  printf '\n__LAG__ %s\n' "$(q "SELECT CASE WHEN pg_last_wal_receive_lsn() = pg_last_wal_replay_lsn() THEN 0 ELSE COALESCE(EXTRACT(EPOCH FROM now() - pg_last_xact_replay_timestamp()), -1) END, pg_is_wal_replay_paused()")"
fi
q "SELECT COALESCE(host(client_addr),'local'), state, COALESCE(EXTRACT(EPOCH FROM replay_lag),0) FROM pg_stat_replication" | sed 's/^/__DOWN__ /'
echo; echo __OK__
`
}

// Status reads the replication state of the database c on the host.
func (s *Service) Status(ctx context.Context, user hosts.User, hostID string, c Conn) (Status, error) {
	if !c.valid() {
		return Status{}, invalid("数据库连接不完整")
	}
	script := mysqlStatusScript(c)
	if c.postgres() {
		script = postgresStatusScript(c)
	}
	output, code, err := s.Run(ctx, user, hostID, script, readTimeout)
	if err := outcome(output, code, err); err != nil {
		return Status{}, err
	}
	if _, ok := marker(output, "__OK__"); !ok {
		return Status{}, fmt.Errorf("%w: 主机没有返回完整结果", ErrFailed)
	}
	if c.postgres() {
		return parsePostgresStatus(output), nil
	}
	return parseMySQLStatus(c.Engine, output), nil
}

func floatPtr(value float64) *float64 { return &value }

func parseMySQLStatus(engine, output string) Status {
	status := Status{Engine: engine, Role: "standalone", Replicas: []Downstream{}}
	version, _ := marker(output, "__VERSION__")
	fields := strings.Split(version, "|")
	if len(fields) >= 4 {
		status.Version = fields[0]
		status.ServerID, _ = strconv.ParseInt(fields[1], 10, 64)
		status.BinlogOn, status.ReadOnly = fields[2] == "1", fields[3] == "1"
	}
	if strings.Contains(strings.ToLower(status.Version), "mariadb") {
		status.Engine = "mariadb"
	}
	if bind, _ := marker(output, "__BIND__"); bind == "127.0.0.1" || bind == "localhost" || bind == "::1" {
		status.LocalOnly = true
	}
	values := map[string]string{}
	for _, line := range markers(output, "__RS__ ") {
		if key, value, ok := strings.Cut(line, "="); ok {
			values[key] = strings.TrimSpace(value)
		}
	}
	pick := func(keys ...string) string {
		for _, key := range keys {
			if value, ok := values[key]; ok {
				return value
			}
		}
		return ""
	}
	if host := pick("Source_Host", "Master_Host"); host != "" {
		replica := &Replica{SourceHost: host}
		replica.SourcePort, _ = strconv.Atoi(pick("Source_Port", "Master_Port"))
		replica.IORunning = pick("Replica_IO_Running", "Slave_IO_Running") == "Yes"
		replica.SQLRunning = pick("Replica_SQL_Running", "Slave_SQL_Running") == "Yes"
		if lag, err := strconv.ParseFloat(pick("Seconds_Behind_Source", "Seconds_Behind_Master"), 64); err == nil {
			replica.LagSeconds = floatPtr(lag)
		}
		replica.LastError = firstNonEmpty(pick("Last_IO_Error"), pick("Last_SQL_Error"))
		status.Replica, status.Role = replica, "replica"
	}
	for _, line := range markers(output, "__DOWN__ ") {
		fields := strings.SplitN(line, "\t", 2)
		host := fields[0]
		if index := strings.LastIndex(host, ":"); index > 0 {
			host = host[:index]
		}
		down := Downstream{Address: host}
		if len(fields) > 1 {
			down.State = fields[1]
		}
		status.Replicas = append(status.Replicas, down)
	}
	if status.Replica == nil && (len(status.Replicas) > 0 || status.BinlogOn) {
		status.Role = "primary"
	}
	return status
}

func parsePostgresStatus(output string) Status {
	status := Status{Engine: "postgresql", Role: "standalone", Replicas: []Downstream{}}
	version, _ := marker(output, "__VERSION__")
	fields := strings.Split(version, "|")
	if len(fields) >= 4 {
		status.Version, status.WalLevel = fields[0], fields[2]
		status.ReadOnly = fields[1] == "t"
		listen := strings.TrimSpace(fields[3])
		status.LocalOnly = listen == "" || listen == "localhost" || listen == "127.0.0.1" || listen == "::1" || listen == "localhost,127.0.0.1"
	}
	if status.ReadOnly {
		replica := &Replica{SQLRunning: true}
		if recv, ok := marker(output, "__RECV__"); ok {
			parts := strings.Split(recv, "|")
			if len(parts) >= 3 {
				replica.SourceHost = parts[0]
				replica.SourcePort, _ = strconv.Atoi(parts[1])
				replica.IORunning = parts[2] == "streaming"
			}
		}
		if lag, ok := marker(output, "__LAG__"); ok {
			parts := strings.Split(lag, "|")
			if value, err := strconv.ParseFloat(parts[0], 64); err == nil && value >= 0 {
				replica.LagSeconds = floatPtr(value)
			}
			if len(parts) > 1 && parts[1] == "t" {
				replica.SQLRunning = false
				replica.LastError = "回放已暂停（pg_wal_replay_pause）"
			}
		}
		if !replica.IORunning && replica.LastError == "" {
			replica.LastError = "没有连上主库，查看从库日志里的 walreceiver 报错"
		}
		status.Replica, status.Role = replica, "replica"
	}
	for _, line := range markers(output, "__DOWN__ ") {
		parts := strings.Split(line, "|")
		down := Downstream{Address: parts[0]}
		if len(parts) > 1 {
			down.State = parts[1]
		}
		if len(parts) > 2 {
			if lag, err := strconv.ParseFloat(parts[2], 64); err == nil {
				down.LagSeconds = floatPtr(lag)
			}
		}
		status.Replicas = append(status.Replicas, down)
	}
	if status.Replica == nil && len(status.Replicas) > 0 {
		status.Role = "primary"
	}
	return status
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if strings.TrimSpace(value) != "" {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

var addressPattern = regexp.MustCompile(`^[A-Za-z0-9.:-]{1,253}$`)

// validAddress accepts a host name or an IPv4/IPv6 address.
func validAddress(value string) bool {
	return addressPattern.MatchString(value) && !strings.HasPrefix(value, "-")
}
