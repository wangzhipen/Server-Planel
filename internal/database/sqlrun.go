package database

import (
	"encoding/csv"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

// The SQL editor runs one statement the operator typed. Unlike the closed
// table operations this is a real SQL channel, so the guard is the database
// itself: read-only mode opens a read-only session (MySQL SET SESSION
// TRANSACTION READ ONLY, PostgreSQL default_transaction_read_only), and
// anything else needs confirm. The panel only lets admins in.

const (
	SQLCapability = "database.sql"
	SQLAction     = "sql_run"
	SQLMaxRows    = 1000
	sqlMaxLength  = 64 << 10
	// sqlNull marks NULL in psql output, so it differs from an empty string.
	sqlNull     = "\x01NULL\x01"
	sqlAffected = "__affected__"
	// Clients stop collecting output at 2 MiB.
	sqlOutputCap = 2 << 20
)

var (
	ErrSQLUnsupported = errors.New("the SQL editor needs an upgraded Agent on this host")
	ErrSQLRejected    = errors.New("statement rejected")
	ErrSQLFailed      = errors.New("the database rejected the statement")
)

// Statements read-only mode accepts. The read-only session is what really
// stops writes; the list just answers early with a clear message.
var sqlReadKinds = map[string]bool{"select": true, "show": true, "explain": true, "describe": true, "desc": true, "with": true, "values": true, "table": true}

// Statements a write may start with. Anything else (in particular the mysql
// client's own commands such as system, source or connect) is refused.
var sqlWriteKinds = map[string]bool{
	"insert": true, "update": true, "delete": true, "replace": true, "create": true, "alter": true, "drop": true,
	"truncate": true, "rename": true, "grant": true, "revoke": true, "call": true, "set": true, "flush": true,
	"optimize": true, "analyze": true, "check": true, "repair": true, "kill": true, "do": true, "comment": true,
	"vacuum": true, "reindex": true, "cluster": true, "refresh": true, "reset": true, "merge": true, "upsert": true,
}

// SQLReadOnlyKind reports whether a statement kind is a read.
func SQLReadOnlyKind(kind string) bool { return sqlReadKinds[kind] }

func sqlRejected(format string, args ...any) error {
	return fmt.Errorf("%w: %s", ErrSQLRejected, fmt.Sprintf(format, args...))
}

var dollarTag = regexp.MustCompile(`^\$[A-Za-z_][A-Za-z0-9_]*\$|^\$\$`)

// SQLStatement checks that text is one statement and returns it without the
// trailing semicolon, with its first keyword in lower case.
func SQLStatement(text, engine string) (string, string, error) {
	postgres := NormalizeEngine(engine) == "postgresql"
	s := strings.TrimSpace(text)
	if s == "" {
		return "", "", sqlRejected("请输入要执行的语句")
	}
	if len(s) > sqlMaxLength || !utf8.ValidString(s) || strings.ContainsRune(s, 0) {
		return "", "", sqlRejected("语句太长或含有无效字符")
	}
	end := len(s)
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c == '\'' || c == '"' || c == '`':
			j := i + 1
			for ; j < len(s); j++ {
				if s[j] == '\\' && !postgres && c != '`' {
					j++
					continue
				}
				if s[j] == c {
					if j+1 < len(s) && s[j+1] == c {
						j++
						continue
					}
					break
				}
			}
			if j >= len(s) {
				return "", "", sqlRejected("引号没有闭合")
			}
			i = j
		case c == '-' && i+1 < len(s) && s[i+1] == '-', c == '#' && !postgres:
			if n := strings.IndexByte(s[i:], '\n'); n >= 0 {
				i += n
			} else {
				i = len(s)
			}
		case c == '/' && i+1 < len(s) && s[i+1] == '*':
			n := strings.Index(s[i+2:], "*/")
			if n < 0 {
				return "", "", sqlRejected("注释没有闭合")
			}
			i += n + 3
		case c == '$' && postgres:
			if tag := dollarTag.FindString(s[i:]); tag != "" {
				n := strings.Index(s[i+len(tag):], tag)
				if n < 0 {
					return "", "", sqlRejected("$ 引用没有闭合")
				}
				i += len(tag) + n + len(tag) - 1
			}
		case c == '\\' && !postgres:
			// Outside quotes a backslash is a mysql client command (\! runs a shell).
			return "", "", sqlRejected("引号外不能使用反斜杠命令")
		case c == ';':
			if strings.Trim(s[i+1:], "; \t\r\n") != "" {
				return "", "", sqlRejected("一次只能执行一条语句")
			}
			end = i
		}
		if end != len(s) {
			break
		}
	}
	statement := strings.TrimSpace(s[:end])
	kind := sqlKeyword(statement, postgres)
	if kind == "" {
		return "", "", sqlRejected("没有找到要执行的语句")
	}
	return statement, kind, nil
}

// sqlKeyword is the first word after leading comments and brackets.
func sqlKeyword(s string, postgres bool) string {
	for {
		s = strings.TrimLeft(s, " \t\r\n(")
		switch {
		case strings.HasPrefix(s, "--"), strings.HasPrefix(s, "#") && !postgres:
			n := strings.IndexByte(s, '\n')
			if n < 0 {
				return ""
			}
			s = s[n+1:]
			continue
		case strings.HasPrefix(s, "/*"):
			n := strings.Index(s, "*/")
			if n < 0 {
				return ""
			}
			s = s[n+2:]
			continue
		}
		break
	}
	n := 0
	for n < len(s) && (s[n] >= 'a' && s[n] <= 'z' || s[n] >= 'A' && s[n] <= 'Z' || s[n] == '_') {
		n++
	}
	return strings.ToLower(s[:n])
}

var (
	sqlIntoFilePattern    = regexp.MustCompile(`(?is)\binto\s+(?:(?:/\*.*?\*/|--[^\n]*|#[^\n]*)\s*)*(?:outfile|dumpfile)\b`)
	sqlLocalInfilePattern = regexp.MustCompile(`(?is)\blocal\s+(?:(?:/\*.*?\*/|--[^\n]*|#[^\n]*)\s*)*infile\b`)
)

func validateSQL(request protocol.DatabaseRequest) error {
	if request.Database != "" && !SafeIdentifier(request.Database) {
		return ErrInvalid
	}
	_, kind, err := SQLStatement(request.SQL, request.Engine)
	if err != nil {
		return err
	}
	if request.ReadOnly {
		if !sqlReadKinds[kind] {
			return sqlRejected("只读模式只能执行 SELECT、SHOW、EXPLAIN、DESCRIBE 这类查询；要修改数据请关闭只读模式")
		}
		if NormalizeEngine(request.Engine) != "postgresql" {
			if strings.Contains(request.SQL, "/*!") {
				return sqlRejected("只读模式不允许 MySQL 可执行注释")
			}
			if sqlIntoFilePattern.MatchString(request.SQL) {
				return sqlRejected("只读模式不能把结果写到服务器文件")
			}
		}
		return nil
	}
	if !sqlReadKinds[kind] && !sqlWriteKinds[kind] {
		return sqlRejected("不支持以 %s 开头的语句", strings.ToUpper(kind))
	}
	if sqlLocalInfilePattern.MatchString(request.SQL) {
		return sqlRejected("不能读取客户端本地文件")
	}
	if !request.Confirm {
		return ErrInvalid
	}
	return nil
}

// SQLCommand is the client and its arguments for the editor's statement,
// run as is by the Agent and shell-quoted over SSH.
func SQLCommand(request protocol.DatabaseRequest) (string, []string) {
	statement, kind, _ := SQLStatement(request.SQL, request.Engine)
	if NormalizeEngine(request.Engine) == "postgresql" {
		database := request.Database
		if database == "" {
			database = "postgres"
		}
		options := "-c statement_timeout=25000"
		if request.ReadOnly {
			options += " -c default_transaction_read_only=on"
		}
		if kind == "select" || kind == "with" || kind == "values" || kind == "table" {
			// One more row than shown tells the editor there is more.
			statement = "SELECT * FROM (" + statement + "\n) AS sp_result LIMIT " + strconv.Itoa(SQLMaxRows+1)
		}
		return "psql", []string{"--no-password", "--no-psqlrc", "--host=127.0.0.1", "--port=" + strconv.Itoa(request.Port), "--username=" + request.AdminUsername,
			"--dbname=dbname=" + database + " options='" + options + "'", "--csv", "--pset=null=" + sqlNull, "--set=ON_ERROR_STOP=1", "--command=" + statement}
	}
	client := "mysql"
	if NormalizeEngine(request.Engine) == "mariadb" {
		client = "mariadb"
	}
	script := "SET SESSION sql_select_limit=" + strconv.Itoa(SQLMaxRows+1) + "; "
	if request.ReadOnly {
		script = "SET SESSION TRANSACTION READ ONLY; " + script
	}
	script += statement
	if !sqlReadKinds[kind] {
		script += ";\nSELECT '" + sqlAffected + "', ROW_COUNT()"
	}
	args := []string{"--protocol=tcp", "--host=127.0.0.1", "--port=" + strconv.Itoa(request.Port), "--user=" + request.AdminUsername, "--default-character-set=utf8mb4", "--batch"}
	if request.Database != "" {
		args = append(args, "--database="+request.Database)
	}
	return client, append(args, "--execute="+script)
}

// SQLShellCommand is SQLCommand for a shell, finding the client like the
// other database commands do.
func SQLShellCommand(request protocol.DatabaseRequest) string {
	client, args := SQLCommand(request)
	quoted := make([]string, len(args))
	for index, arg := range args {
		quoted[index] = shellQuote(arg)
	}
	return locateClientShell("DBC", client) + `; "$DBC" ` + strings.Join(quoted, " ")
}

// ClassifySQLError keeps the database's reason: in the editor it is the
// answer the operator is looking for.
func ClassifySQLError(output string) error {
	s := strings.ToLower(output)
	switch {
	case strings.Contains(s, "1045"), strings.Contains(s, "1698"), strings.Contains(s, "password authentication failed"), strings.Contains(s, "no password supplied"):
		return ErrAuthentication
	case strings.Contains(s, "2002"), strings.Contains(s, "2003"), strings.Contains(s, "connection refused"), strings.Contains(s, "could not connect"):
		return ErrConnection
	case strings.Contains(s, "executable file not found"), strings.Contains(s, "command not found"):
		return ErrNotInstalled
	case strings.Contains(s, "unrecognized option") && strings.Contains(s, "csv"):
		return fmt.Errorf("%w: psql 12 or newer is needed for the SQL editor", ErrSQLFailed)
	}
	if reason := sqlReason(output); reason != "" {
		return fmt.Errorf("%w: %s", ErrSQLFailed, reason)
	}
	return ErrSQLFailed
}

// sqlReason is the error line and, for PostgreSQL, the LINE/HINT lines after it.
func sqlReason(output string) string {
	var lines []string
	for _, line := range strings.Split(strings.ReplaceAll(output, "\r", ""), "\n") {
		line = strings.TrimSpace(line)
		upper := strings.ToUpper(line)
		if len(lines) == 0 {
			if index := strings.Index(upper, "ERROR"); index >= 0 {
				lines = append(lines, line[index:])
			}
			continue
		}
		if strings.HasPrefix(upper, "LINE ") || strings.HasPrefix(upper, "HINT:") || strings.HasPrefix(upper, "DETAIL:") || strings.HasPrefix(line, "^") {
			lines = append(lines, line)
		}
	}
	reason := strings.Join(lines, " · ")
	if strings.Contains(strings.ToLower(reason), "password") && !strings.Contains(strings.ToLower(reason), "using password") {
		return "the database reported an error"
	}
	if len(reason) > 600 {
		reason = reason[:600]
	}
	return reason
}

// ParseSQLOutput turns the client's output into columns and rows.
func ParseSQLOutput(request protocol.DatabaseRequest, output string) protocol.DatabaseResponse {
	response := protocol.DatabaseResponse{Success: true, Columns: []protocol.DatabaseColumn{}, Records: [][]*string{}}
	_, kind, _ := SQLStatement(request.SQL, request.Engine)
	output = strings.ReplaceAll(output, "\r\n", "\n")
	if len(output) >= sqlOutputCap-1 {
		// Cut at the last full line; the rest did not fit.
		if n := strings.LastIndexByte(output, '\n'); n > 0 {
			output = output[:n]
		}
		response.HasMore = true
	}
	var header []string
	var rows [][]*string
	if NormalizeEngine(request.Engine) == "postgresql" {
		if !sqlReadKinds[kind] {
			// psql prints the command tag, such as "UPDATE 3".
			response.Output = strings.TrimSpace(output)
			fields := strings.Fields(response.Output)
			if len(fields) > 0 {
				response.AffectedRows, _ = strconv.Atoi(fields[len(fields)-1])
			}
			return response
		}
		reader := csv.NewReader(strings.NewReader(output))
		reader.FieldsPerRecord = -1
		records, err := reader.ReadAll()
		if err != nil || len(records) == 0 {
			response.Output = strings.TrimSpace(output)
			return response
		}
		header = records[0]
		for _, record := range records[1:] {
			row := make([]*string, len(record))
			for index, value := range record {
				if value != sqlNull {
					value := value
					row[index] = &value
				}
			}
			rows = append(rows, row)
		}
	} else {
		lines := strings.Split(strings.TrimRight(output, "\n"), "\n")
		var text []string
		for index := 0; index < len(lines); index++ {
			line := lines[index]
			if line == sqlAffected+"\tROW_COUNT()" && index+1 < len(lines) {
				fields := strings.Split(lines[index+1], "\t")
				if len(fields) == 2 {
					response.AffectedRows, _ = strconv.Atoi(fields[1])
				}
				index++
				continue
			}
			if !sqlReadKinds[kind] {
				text = append(text, line)
				continue
			}
			fields := strings.Split(line, "\t")
			if header == nil {
				header = make([]string, len(fields))
				for i, field := range fields {
					header[i] = unescapeMySQL(field)
				}
				continue
			}
			row := make([]*string, len(fields))
			for i, field := range fields {
				if field != "NULL" {
					value := unescapeMySQL(field)
					row[i] = &value
				}
			}
			rows = append(rows, row)
		}
		if len(text) > 0 {
			response.Output = strings.TrimSpace(strings.Join(text, "\n"))
		}
	}
	for _, name := range header {
		response.Columns = append(response.Columns, protocol.DatabaseColumn{Name: name})
	}
	if len(rows) > SQLMaxRows {
		rows, response.HasMore = rows[:SQLMaxRows], true
	}
	if rows != nil {
		response.Records = rows
	}
	response.Total = len(response.Records)
	return response
}

// unescapeMySQL undoes the mysql client's batch escaping.
func unescapeMySQL(value string) string {
	if !strings.Contains(value, `\`) {
		return value
	}
	var b strings.Builder
	for i := 0; i < len(value); i++ {
		if value[i] != '\\' || i+1 == len(value) {
			b.WriteByte(value[i])
			continue
		}
		i++
		switch value[i] {
		case 'n':
			b.WriteByte('\n')
		case 't':
			b.WriteByte('\t')
		case '0':
			b.WriteByte(0)
		case 'r':
			b.WriteByte('\r')
		default:
			b.WriteByte(value[i])
		}
	}
	return b.String()
}
