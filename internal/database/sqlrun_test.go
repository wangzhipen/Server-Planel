package database

import (
	"errors"
	"strings"
	"testing"

	"github.com/dapenginfo/server-panel-v4/internal/agent/protocol"
)

func TestSQLStatementIsOneStatement(t *testing.T) {
	for text, want := range map[string]string{
		"select 1;":                               "select",
		"  -- note\nSELECT ';' AS a, \"x;\" ;;  ": "select",
		"/* a; */ (select 1) union (select 2)":    "select",
		"select 'it''s; fine', `a;b` from t":      "select",
		"select 'a\\'; b' from t":                 "select",
		"# mysql comment\nshow tables":            "show",
		"UPDATE t SET a=1 WHERE id=2":             "update",
	} {
		statement, kind, err := SQLStatement(text, "mysql")
		if err != nil || kind != want || strings.HasSuffix(statement, ";") {
			t.Fatalf("%q: %q %q %v", text, statement, kind, err)
		}
	}
	for _, text := range []string{"", "select 1; select 2", "select 'open", "select 1 /* open", "select 1 \\! ls", "\\! rm -rf /", "select 1;\ndrop table t"} {
		if _, _, err := SQLStatement(text, "mysql"); !errors.Is(err, ErrSQLRejected) {
			t.Fatalf("%q accepted: %v", text, err)
		}
	}
	// PostgreSQL: dollar quoting, backslashes are plain characters in strings.
	if _, kind, err := SQLStatement("select $fn$ a; b $fn$, 'c\\' as x", "postgresql"); err != nil || kind != "select" {
		t.Fatalf("postgres: %q %v", kind, err)
	}
	if _, _, err := SQLStatement("select $$ open", "postgresql"); !errors.Is(err, ErrSQLRejected) {
		t.Fatalf("open dollar quote: %v", err)
	}
}

func TestSQLReadOnlyAndWrites(t *testing.T) {
	base := protocol.DatabaseRequest{Action: SQLAction, Engine: "mysql", Port: 3306, AdminUsername: "root"}
	check := func(sql string, readOnly, confirm bool) error {
		request := base
		request.SQL, request.ReadOnly, request.Confirm = sql, readOnly, confirm
		return ValidateRequest(request, nil)
	}
	if err := check("select * from t", true, false); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{"delete from t", "select * from t into outfile '/tmp/x'", "set global x=1"} {
		if err := check(sql, true, true); !errors.Is(err, ErrSQLRejected) {
			t.Fatalf("read-only accepted %q: %v", sql, err)
		}
	}
	if err := check("delete from t", false, false); !errors.Is(err, ErrInvalid) {
		t.Fatalf("write without confirm: %v", err)
	}
	if err := check("delete from t", false, true); err != nil {
		t.Fatal(err)
	}
	for _, sql := range []string{"system ls", "source /etc/passwd", "load data local infile '/etc/passwd' into table t"} {
		if err := check(sql, false, true); !errors.Is(err, ErrSQLRejected) {
			t.Fatalf("accepted %q: %v", sql, err)
		}
	}
}

func TestSQLCommands(t *testing.T) {
	request := protocol.DatabaseRequest{Action: SQLAction, Engine: "mariadb", Port: 3307, AdminUsername: "root", Database: "shop", SQL: "select 1;", ReadOnly: true}
	client, args := SQLCommand(request)
	last := args[len(args)-1]
	if client != "mariadb" || last != "--execute=SET SESSION TRANSACTION READ ONLY; SET SESSION sql_select_limit=1001; select 1" || !strings.Contains(strings.Join(args, " "), "--database=shop") {
		t.Fatalf("%s %v", client, args)
	}
	request.ReadOnly, request.SQL = false, "update t set a=1"
	_, args = SQLCommand(request)
	if !strings.HasSuffix(args[len(args)-1], "update t set a=1;\nSELECT '__affected__', ROW_COUNT()") {
		t.Fatalf("write: %v", args)
	}
	request = protocol.DatabaseRequest{Action: SQLAction, Engine: "postgresql", Port: 5432, AdminUsername: "postgres", SQL: "select 1 -- x", ReadOnly: true}
	client, args = SQLCommand(request)
	joined := strings.Join(args, "|")
	if client != "psql" || !strings.Contains(joined, "--dbname=dbname=postgres options='-c statement_timeout=25000 -c default_transaction_read_only=on'") ||
		!strings.Contains(joined, "--command=SELECT * FROM (select 1 -- x\n) AS sp_result LIMIT 1001") {
		t.Fatalf("postgres: %v", args)
	}
}

func TestParseSQLOutput(t *testing.T) {
	mysql := protocol.DatabaseRequest{Engine: "mysql", SQL: "select id, note from t"}
	response := ParseSQLOutput(mysql, "id\tnote\n1\ttwo\\nlines\n2\tNULL\n3\ttab\\there\\\\\n")
	if len(response.Columns) != 2 || response.Columns[1].Name != "note" || len(response.Records) != 3 ||
		*response.Records[0][1] != "two\nlines" || response.Records[1][1] != nil || *response.Records[2][1] != "tab\there\\" {
		t.Fatalf("%+v", response)
	}
	many := "n\n" + strings.Repeat("1\n", SQLMaxRows+1)
	if response = ParseSQLOutput(mysql, many); len(response.Records) != SQLMaxRows || !response.HasMore {
		t.Fatalf("rows %d more %v", len(response.Records), response.HasMore)
	}
	write := protocol.DatabaseRequest{Engine: "mysql", SQL: "update t set a=1"}
	if response = ParseSQLOutput(write, "__affected__\tROW_COUNT()\n__affected__\t7\n"); response.AffectedRows != 7 || len(response.Columns) != 0 {
		t.Fatalf("write %+v", response)
	}
	postgres := protocol.DatabaseRequest{Engine: "postgresql", SQL: "select a, b from t"}
	response = ParseSQLOutput(postgres, "a,b\n1,\"x,\ny\"\n2,"+sqlNull+"\n3,\n")
	if len(response.Records) != 3 || *response.Records[0][1] != "x,\ny" || response.Records[1][1] != nil || *response.Records[2][1] != "" {
		t.Fatalf("postgres %+v", response)
	}
	if response = ParseSQLOutput(protocol.DatabaseRequest{Engine: "postgresql", SQL: "delete from t"}, "DELETE 4\n"); response.AffectedRows != 4 || response.Output != "DELETE 4" {
		t.Fatalf("postgres write %+v", response)
	}
}

func TestSQLErrorsKeepTheReason(t *testing.T) {
	err := ClassifySQLError("ERROR:  syntax error at or near \"selec\"\nLINE 1: selec 1\n        ^\n exit status 1")
	if !errors.Is(err, ErrSQLFailed) || !strings.Contains(err.Error(), "syntax error") || !strings.Contains(err.Error(), "LINE 1") {
		t.Fatal(err)
	}
	if err := ClassifySQLError("ERROR 1044 (42000): Access denied for user 'a'@'%' to database 'b'"); !errors.Is(err, ErrSQLFailed) {
		t.Fatalf("a missing privilege is the statement's answer: %v", err)
	}
	if err := ClassifySQLError("ERROR 1045 (28000): Access denied (using password: YES)"); !errors.Is(err, ErrAuthentication) {
		t.Fatal(err)
	}
}
