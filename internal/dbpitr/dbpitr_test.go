package dbpitr

import (
	"context"
	"database/sql"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/hosts"
	"github.com/dapenginfo/server-panel-v4/internal/trial"
	_ "modernc.org/sqlite"
)

var testConn = Conn{Engine: EngineMySQL, Port: 3306, User: "root", Password: "p'w\"d"}
var testPG = Conn{Engine: EnginePostgres, Port: 5432, User: "postgres", Password: "secret:1"}

func TestKeepBaseForAndEarliest(t *testing.T) {
	now := time.Date(2026, 11, 19, 12, 0, 0, 0, time.UTC)
	bases := []Base{}
	for day := 0; day < 10; day++ {
		at := now.Add(-time.Duration(day) * 24 * time.Hour)
		bases = append(bases, Base{Stamp: stampOf(at), At: at, Databases: map[string]string{"shop": "mysql-bin.000001 157"}})
	}
	keep := Keep(bases, now)
	if len(keep) != 9 { // 0..7 days, plus the newest older one (8 days)
		t.Fatalf("keep %d: %v", len(keep), keep)
	}
	if keep[stampOf(now.Add(-9*24*time.Hour))] {
		t.Fatal("kept the 9-day-old base")
	}
	at := now.Add(-30 * time.Hour)
	base, ok := BaseFor(bases, EngineMySQL, "shop", at)
	if !ok || !base.At.Equal(now.Add(-48*time.Hour)) {
		t.Fatalf("base for %v: %v %v", at, base.At, ok)
	}
	if _, ok := BaseFor(bases, EngineMySQL, "blog", at); ok {
		t.Fatal("a base without the database was picked")
	}
	if _, ok := BaseFor(bases, EnginePostgres, "anything", at); !ok {
		t.Fatal("PostgreSQL bases hold every database")
	}
	if got := Earliest(bases); !got.Equal(now.Add(-9 * 24 * time.Hour)) {
		t.Fatalf("earliest %v", got)
	}
}

func TestNames(t *testing.T) {
	at := time.Date(2026, 11, 19, 8, 39, 0, 0, time.UTC)
	if got := DefaultName("shop-db", at); got != "shop_db_at_1119_0839" || !ValidName(got) {
		t.Fatalf("default name %q", got)
	}
	if got := DefaultName(strings.Repeat("a", 64), at); len(got) > 63 || !ValidName(got) {
		t.Fatalf("long name %q", got)
	}
	for _, bad := range []string{"", "a b", "x;drop", "x'y", strings.Repeat("a", 64)} {
		if ValidName(bad) {
			t.Fatalf("%q accepted", bad)
		}
	}
	if ValidDatabase("a'b") || ValidDatabase("a b") || !ValidDatabase("shop-1$x") {
		t.Fatal("database names")
	}
	if engine, ok := Engine("MariaDB"); !ok || engine != EngineMySQL {
		t.Fatal("mariadb engine")
	}
}

func TestMySQLPlan(t *testing.T) {
	off := status{Engine: EngineMySQL, Flavor: "mariadb", Version: "10.11.6-MariaDB", ServerID: 0, LogBin: false, Format: "MIXED", ExpireVar: "expire_logs_days", Expire: 0, RowsVar: "binlog_annotate_row_events", RowsOn: true, Size: 1 << 30, Free: 50 << 30, Dir: "/etc/mysql/mariadb.conf.d", Unit: "mariadb", HaveDump: true, HaveBinlog: true}
	p := buildPlan(off, true)
	if len(p.Blockers) != 0 || !p.Restart || p.ConfigPath != "/etc/mysql/mariadb.conf.d/"+MySQLConfigFile {
		t.Fatalf("plan %+v", p.Preview)
	}
	for _, want := range []string{"server-id = 1", "log_bin = mysql-bin", "binlog_format = ROW", "expire_logs_days = 8", "binlog_annotate_row_events = ON"} {
		if !strings.Contains(p.file, want+"\n") {
			t.Fatalf("file lacks %q:\n%s", want, p.file)
		}
	}
	on := off
	on.LogBin, on.ServerID, on.Format, on.ExpireVar, on.Expire, on.RowsVar, on.RowsOn = true, 1, "STATEMENT", "binlog_expire_logs_seconds", 3*86400, "binlog_rows_query_log_events", false
	p = buildPlan(on, true)
	if p.Restart || strings.Contains(p.file, "log_bin") {
		t.Fatalf("binlog already on needs no restart: %+v\n%s", p.Preview, p.file)
	}
	want := []string{"SET GLOBAL binlog_format = 'ROW'", "SET GLOBAL binlog_expire_logs_seconds = 691200", "SET GLOBAL binlog_rows_query_log_events = ON"}
	if strings.Join(p.dynamic, ";") != strings.Join(want, ";") {
		t.Fatalf("dynamic %v", p.dynamic)
	}
	long := on
	long.Expire = 30 * 86400
	if p := buildPlan(long, false); strings.Contains(p.file, "expire") {
		t.Fatal("a longer expiry was shortened")
	}
	broken := off
	broken.Dir, broken.Unit, broken.HaveDump, broken.Free = "", "", false, 1<<20
	if p := buildPlan(broken, false); len(p.Blockers) != 4 {
		t.Fatalf("blockers %v", p.Blockers)
	}
}

func TestPostgresPlan(t *testing.T) {
	st := status{Engine: EnginePostgres, Flavor: "postgresql", VersionNum: 160004, Version: "16.4", WalLevel: "replica", ArchiveMode: "off", LogStatement: "none", Prefix: "%m [%p] ", DataDir: "/var/lib/postgresql/16/main", Super: true, Bin: "/usr/lib/postgresql/16/bin", Unit: "postgresql@16-main.service", HavePostgres: true, Size: 1 << 30, Free: 50 << 30}
	p := buildPlan(st, true)
	if len(p.Blockers) != 0 || !p.Restart || p.ConfigPath != "/var/lib/postgresql/16/main/postgresql.auto.conf" {
		t.Fatalf("plan %+v", p.Preview)
	}
	joined := strings.Join(p.sql, "\n")
	for _, want := range []string{"archive_mode = 'on'", "archive_command = '" + ArchiveCommand + "'", "archive_timeout = '300'", "log_statement = 'ddl'", "log_line_prefix = '%m [%p] %q%u@%d %h '"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("sql lacks %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "wal_level") {
		t.Fatal("wal_level replica was changed")
	}
	if strings.Contains(ArchiveCommand, "'") {
		t.Fatal("the archive command must not hold a quote")
	}
	old := st
	old.VersionNum, old.Version, old.ArchiveCommand, old.ArchiveMode, old.Tablespaces, old.Super = 110000, "11.0", "rsync %p backup:/wal/%f", "on", 1, false
	if p := buildPlan(old, false); len(p.Blockers) != 4 {
		t.Fatalf("blockers %v", p.Blockers)
	}
	ours := st
	ours.ArchiveMode, ours.ArchiveCommand, ours.ArchiveTimeout = "on", ArchiveCommand, 300
	if p := buildPlan(ours, false); len(p.Changes) != 0 || p.Restart {
		t.Fatalf("already on: %+v", p.Changes)
	}
}

func TestParseStatus(t *testing.T) {
	mysql := "\n@@VER 8.0.36-0ubuntu0.22.04.1|1|1|ROW|/var/lib/mysql/\n@@EXPIRESEC 2592000\n@@EXPIREDAYS 0\n@@ROWSQUERY 0\n@@ANNOTATE \n@@SIZE 1048576\n@@DIR /etc/mysql/mysql.conf.d\n@@UNIT mysql\n@@HAVE dump\n@@HAVE binlog\n@@FREE 9999999999\n@@OK\n"
	st := parseStatus(EngineMySQL, mysql)
	if st.Flavor != "mysql" || !st.LogBin || st.Format != "ROW" || st.ExpireVar != "binlog_expire_logs_seconds" || st.Expire != 2592000 || st.RowsVar != "binlog_rows_query_log_events" || st.RowsOn || !st.HaveDump || !st.HaveBinlog || st.Unit != "mysql" {
		t.Fatalf("%+v", st)
	}
	pg := "\n@@VER 160004|replica|off|none|/var/lib/postgresql/16/main\n@@ARCHCMD (disabled)\n@@ARCHTIMEOUT 0\n@@PREFIX %m [%p] %q%u@%d \n@@SUPER t\n@@SIZE 7654321\n@@TABLESPACES 0\n@@UNIT postgresql@16-main.service\n@@BIN /usr/lib/postgresql/16/bin\n@@HAVE postgres\n@@OK\n"
	st = parseStatus(EnginePostgres, pg)
	if st.VersionNum != 160004 || st.Version != "16.4" || st.ArchiveMode != "off" || !st.Super || st.Bin == "" || !st.HavePostgres || st.DataDir != "/var/lib/postgresql/16/main" {
		t.Fatalf("%+v", st)
	}
	if p := buildPlan(st, true); len(p.Blockers) != 0 {
		t.Fatalf("(disabled) archive command blocked: %v", p.Blockers)
	}
}

func TestParseScans(t *testing.T) {
	now := time.Date(2026, 11, 19, 8, 45, 0, 0, time.UTC)
	output := "\n@@POS mysql-bin.000004 9000\n@@THREAD 12 app@10.0.0.5:51234\n@@DDL|@1795077541|12|shop|DROP TABLE `orders` /* generated by server */\n@@DDL|2026-11-19T08:41:00Z|14|shop|DROP DATABASE `legacy`\n@@ROWS|2026-11-19T08:40:00Z|13|shop.sessions|150|DELETE FROM sessions\n@@OK\n"
	found := parseMySQLScan(output, "h1", now)
	if len(found) != 3 {
		t.Fatalf("%+v", found)
	}
	drop := found[0]
	if drop.Kind != FindDrop || drop.Database != "shop" || drop.Table != "orders" || drop.User != "app" || drop.Client != "10.0.0.5" || !drop.Session || drop.At.Unix() != 1795077541 {
		t.Fatalf("drop %+v", drop)
	}
	if found[1].Database != "legacy" || found[1].Table != "" || found[1].User != "" {
		t.Fatalf("drop database %+v", found[1])
	}
	rows := found[2]
	if rows.Kind != FindBulkDelete || rows.Database != "shop" || rows.Table != "sessions" || rows.Rows != 150 || rows.Statement != "DELETE FROM sessions" {
		t.Fatalf("rows %+v", rows)
	}

	pg := "\n@@LOGTZ 28800\n@@LOG 4242 9000\n@@STMT 2026-11-19 16:39:01.123 CST [1234] app@shop 10.0.0.5 LOG:  statement: DROP TABLE public.orders;\n@@DEL shop|public.sessions|5200|0\n@@DEL shop|public.items|10|900\n@@OK\n"
	previous := pgCursor{Inode: "4242", Offset: 100, Del: map[string]int64{"shop|public.sessions": 5000, "shop|public.items": 5}}
	next, findings := parsePostgresScan(pg, previous, false, "h1", now)
	if next.Offset != 9000 || next.Del["shop|public.sessions"] != 5200 {
		t.Fatalf("cursor %+v", next)
	}
	if len(findings) != 2 {
		t.Fatalf("%+v", findings)
	}
	stmt := findings[0]
	if stmt.User != "app" || stmt.Database != "shop" || stmt.Client != "10.0.0.5" || stmt.Table != "public.orders" || !stmt.At.Equal(time.Date(2026, 11, 19, 8, 39, 1, 123000000, time.UTC)) {
		t.Fatalf("statement %+v", stmt)
	}
	if findings[1].Kind != FindBulkDelete || findings[1].Rows != 200 || findings[1].Table != "public.sessions" {
		t.Fatalf("bulk %+v", findings[1])
	}
	if _, first := parsePostgresScan(pg, pgCursor{}, true, "h1", now); len(first) != 0 {
		t.Fatal("the first scan only takes a baseline")
	}
}

func allScripts() map[string]string {
	at := time.Date(2026, 11, 19, 8, 39, 0, 0, time.UTC)
	plan := RestorePlan{ID: "abcd1234abcd1234", Database: "shop", Name: "shop_at_1119_0839", At: at, BaseDir: Root + "/mysql/base/20261119T000000Z", StartFile: "mysql-bin.000003", StartPos: "157"}
	pgPlan := plan
	pgPlan.BaseDir = Root + "/postgresql/base/20261119T000000Z"
	return map[string]string{
		"status-mysql":    statusScript(testConn),
		"status-pg":       statusScript(testPG),
		"enable-mysql":    mysqlEnableScript(testConn, "[mysqld]\nlog_bin = mysql-bin\n", true, nil),
		"enable-mysql-d":  mysqlEnableScript(testConn, "[mysqld]\n", false, []string{"SET GLOBAL binlog_format = 'ROW'"}),
		"disable-mysql":   mysqlDisableScript(testConn, true, []string{"SET GLOBAL binlog_rows_query_log_events = OFF"}),
		"enable-pg":       postgresEnableScript(testPG, []string{"ALTER SYSTEM SET archive_mode = 'on'"}, true),
		"disable-pg":      postgresDisableScript(testPG, []string{"archive_mode", "archive_command"}, true),
		"base-mysql":      baseScript(testConn, "20261119T000000Z"),
		"base-pg":         baseScript(testPG, "20261119T000000Z"),
		"prune-pg":        pruneScript(EnginePostgres, []string{"20261119T000000Z"}, "000000010000000000000004"),
		"scan-mysql":      scanScript(testConn, "mysql-bin.000003 157", true, "", 0),
		"scan-mysql-new":  scanScript(testConn, "", true, "", 0),
		"scan-pg":         scanScript(testPG, "", true, "4242", 100),
		"restore-mysql":   restoreStartScript(testConn, plan),
		"restore-pg":      restoreStartScript(testPG, pgPlan),
		"job-mysql":       restoreJob(testConn, plan),
		"job-pg":          restoreJob(testPG, pgPlan),
		"poll":            restorePollScript(plan.ID),
		"mysql-scan-awk":  mysqlScanAwk,
		"archive-command": ArchiveCommand,
	}
}

func TestScriptsHaveNoTabsAndParse(t *testing.T) {
	sh, shErr := exec.LookPath("sh")
	for name, script := range allScripts() {
		if strings.Contains(script, "\t") {
			t.Fatalf("%s holds a tab", name)
		}
		if strings.Contains(script, testConn.Password) || strings.Contains(script, testPG.Password) {
			t.Fatalf("%s holds a password in clear", name)
		}
		if shErr != nil || name == "mysql-scan-awk" || name == "archive-command" {
			continue
		}
		cmd := exec.Command(sh, "-n")
		cmd.Stdin = strings.NewReader(script)
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s: sh -n: %v\n%s", name, err, output)
		}
	}
}

const sampleBinlog = "# at 4\n#261119  8:30:00 server id 1  end_log_pos 126 CRC32 0x1 \tStart: binlog v 4\n" +
	"# at 200\n#261119  8:39:01 server id 1  end_log_pos 300 CRC32 0x2 \tQuery\tthread_id=12\texec_time=0\terror_code=0\n" +
	"use `shop`/*!*/;\nSET TIMESTAMP=1795077541/*!*/;\nDROP TABLE `orders` /* generated by server *//*!*/;\n" +
	"# at 310\n#261119  8:39:30 server id 1  end_log_pos 400 CRC32 0x2 \tQuery\tthread_id=12\texec_time=0\terror_code=0\n" +
	"SET TIMESTAMP=1795077570/*!*/;\nDROP TEMPORARY TABLE IF EXISTS `tmp1` /* generated by server *//*!*/;\n" +
	"# at 400\n#261119  8:40:00 server id 1  end_log_pos 450 CRC32 0x3 \tQuery\tthread_id=13\texec_time=0\terror_code=0\n" +
	"SET TIMESTAMP=1795077600/*!*/;\nBEGIN\n/*!*/;\n" +
	"# at 450\n#261119  8:40:00 server id 1  end_log_pos 500 CRC32 0x4 \tRows_query\n# DELETE FROM sessions\n" +
	"# at 500\n#261119  8:40:00 server id 1  end_log_pos 550 CRC32 0x5 \tTable_map: `shop`.`sessions` mapped to number 90\n" +
	"# at 550\n#261119  8:40:00 server id 1  end_log_pos 900 CRC32 0x6 \tDelete_rows: table id 90 flags: STMT_END_F\n"

func TestMySQLScanAwk(t *testing.T) {
	awk, err := exec.LookPath("awk")
	if err != nil {
		t.Skip("no awk")
	}
	var b strings.Builder
	b.WriteString(sampleBinlog)
	for i := 0; i < 150; i++ {
		b.WriteString("### DELETE FROM `shop`.`sessions`\n### WHERE\n###   @1=1\n")
	}
	b.WriteString("# at 900\n#261119  8:40:00 server id 1  end_log_pos 931 CRC32 0x7 \tXid = 77\nCOMMIT/*!*/;\n")
	// A small DELETE with a WHERE clause is not reported.
	b.WriteString("# at 931\n#261119  8:41:00 server id 1  end_log_pos 950 CRC32 0x3 \tQuery\tthread_id=15\texec_time=0\terror_code=0\nBEGIN\n/*!*/;\n")
	b.WriteString("# at 950\n#261119  8:41:00 server id 1  end_log_pos 990 CRC32 0x4 \tRows_query\n# DELETE FROM carts WHERE id < 200\n")
	for i := 0; i < 150; i++ {
		b.WriteString("### DELETE FROM `shop`.`carts`\n### WHERE\n###   @1=1\n")
	}
	b.WriteString("COMMIT/*!*/;\n")
	dir := t.TempDir()
	program := filepath.Join(dir, "scan.awk")
	text := strings.NewReplacer("BULK", "1000", "NOWHERE", "100").Replace(mysqlScanAwk)
	if err := os.WriteFile(program, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(awk, "-f", program)
	cmd.Stdin = strings.NewReader(b.String())
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("awk: %v\n%s", err, output)
	}
	got := strings.TrimSpace(string(output))
	want := "@@DDL|@1795077541|12|shop|DROP TABLE orders /* generated by server */\n@@ROWS|2026-11-19T08:40:00Z|13|shop.sessions|150|DELETE FROM sessions"
	if strings.ReplaceAll(got, "`", "") != want {
		t.Fatalf("awk output:\n%s\nwant:\n%s", got, want)
	}
}

// fakeHost answers the scripts the service runs.
type fakeHost struct {
	mu      sync.Mutex
	scripts []string
	answer  func(script string) string
}

func (f *fakeHost) run(_ context.Context, _ hosts.User, _ string, script string, _ time.Duration) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.scripts = append(f.scripts, script)
	return f.answer(script), nil
}

func openStore(t *testing.T) *Store {
	t.Helper()
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "pitr.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return &Store{DB: db}
}

func TestServiceFlow(t *testing.T) {
	now := time.Date(2026, 11, 19, 8, 45, 0, 0, time.UTC)
	host := &fakeHost{answer: func(script string) string {
		switch {
		case strings.Contains(script, "@@EXPIRESEC"):
			return "\n@@VER 8.0.36|1|0|ROW|/var/lib/mysql/\n@@EXPIRESEC 2592000\n@@ROWSQUERY 0\n@@SIZE 1048576\n@@DIR /etc/mysql/mysql.conf.d\n@@UNIT mysql\n@@HAVE dump\n@@HAVE binlog\n@@FREE 99999999999\n@@OK\n"
		case strings.Contains(script, "zz-server-panel-pitr.cnf") && strings.Contains(script, "@@FILE"):
			return "\n@@STEP ok\n@@FILE /etc/mysql/mysql.conf.d/zz-server-panel-pitr.cnf\n@@OK\n"
		case strings.Contains(script, "mysqldump"):
			return "\n@@DB shop mysql-bin.000001 157\n@@BYTES 4096\n@@OK\n"
		case strings.Contains(script, "keep="):
			return "\n@@ARCHIVE 8192\n@@OK\n"
		case strings.Contains(script, "systemd-run"):
			return "\n@@STARTED systemd\n@@OK\n"
		case strings.Contains(script, "@@RUNNING"):
			return "\n@@DONE tables=4\n@@OK\n"
		case strings.Contains(script, "mysqlbinlog"):
			return "\n@@POS mysql-bin.000001 900\n@@DDL|@1795077541|12|shop|DROP TABLE orders\n@@OK\n"
		}
		return "\n@@OK\n"
	}}
	found := []Finding{}
	clock := now.Add(-time.Hour)
	svc := &Service{Store: openStore(t), Run: host.run, Now: func() time.Time { return clock }, Found: func(_ context.Context, f Finding) { found = append(found, f) }}
	svc.Resolve = func(context.Context, Config) (Conn, error) { return testConn, nil }
	ctx := context.Background()
	user := hosts.User{ID: "admin-1", Role: "admin"}

	preview, err := svc.Preview(ctx, user, "h1", testConn, true)
	if err != nil || !preview.Restart || len(preview.Blockers) != 0 {
		t.Fatalf("preview %+v %v", preview, err)
	}
	config, _, err := svc.Enable(ctx, user, "h1", testConn, "cred-1", true)
	if err != nil || !config.Enabled || !config.Restarted || config.CredentialID != "cred-1" {
		t.Fatalf("enable %+v %v", config, err)
	}
	// The first base runs in the background; take one here to be sure.
	time.Sleep(50 * time.Millisecond)
	for i := 0; i < 50; i++ {
		if _, err := svc.Base(ctx, "h1", EngineMySQL, testConn); err == nil {
			break
		} else if err != ErrBusy {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	clock = now
	settings, err := svc.Settings(ctx, "h1", EngineMySQL)
	if err != nil || len(settings.Bases) == 0 || settings.Bases[0].Databases["shop"] != "mysql-bin.000001 157" || settings.Config.Earliest.IsZero() || settings.Config.ArchiveBytes != 8192 {
		t.Fatalf("settings %+v %v", settings, err)
	}
	// First scan only sets the cursor; the second reports.
	config, _, _ = svc.Store.Config(ctx, "h1", EngineMySQL)
	if err := svc.Scan(ctx, config, testConn); err != nil {
		t.Fatal(err)
	}
	config, _, _ = svc.Store.Config(ctx, "h1", EngineMySQL)
	if config.Cursor != "mysql-bin.000001 900" {
		t.Fatalf("cursor %q", config.Cursor)
	}
	if err := svc.Scan(ctx, config, testConn); err != nil || len(found) != 2 || found[0].Table != "orders" {
		t.Fatalf("found %+v %v", found, err)
	}

	if _, err := svc.StartRestore(ctx, user, testConn, RestoreRequest{HostID: "h1", Engine: "mysql", Database: "shop", At: now.Add(time.Hour)}); err == nil {
		t.Fatal("restored to the future")
	}
	if _, err := svc.StartRestore(ctx, user, testConn, RestoreRequest{HostID: "h1", Engine: "mysql", Database: "shop", At: now.Add(-48 * time.Hour)}); err != ErrNoBase {
		t.Fatalf("before the first base: %v", err)
	}
	restore, err := svc.StartRestore(ctx, user, testConn, RestoreRequest{HostID: "h1", Engine: "mysql", Database: "shop", At: now.Add(-time.Second), Username: "admin"})
	if err != nil || restore.State != RestoreRunning || restore.Name != DefaultName("shop", now.Add(-time.Second)) {
		t.Fatalf("restore %+v %v", restore, err)
	}
	if _, err := svc.StartRestore(ctx, user, testConn, RestoreRequest{HostID: "h1", Engine: "mysql", Database: "shop", At: now.Add(-time.Second)}); err != ErrBusy {
		t.Fatalf("second restore: %v", err)
	}
	settings, _ = svc.Settings(ctx, "h1", EngineMySQL)
	if len(settings.Restores) != 1 || settings.Restores[0].State != RestoreDone || settings.Restores[0].Message != "tables=4" {
		t.Fatalf("restores %+v", settings.Restores)
	}
	// The restored database's own replay is not reported.
	if ignore := svc.restoreTargets(ctx, "h1"); !ignore[restore.Name] {
		t.Fatal("restore target not ignored")
	}

	config, err = svc.Disable(ctx, user, "h1", testConn)
	if err != nil || config.Enabled {
		t.Fatalf("disable %+v %v", config, err)
	}
	last := host.scripts[len(host.scripts)-1]
	if !strings.Contains(last, "rm -f \"$f\"") || !strings.Contains(last, "systemctl restart") {
		t.Fatalf("disable script:\n%s", last)
	}
	if bases, _ := svc.Store.Bases(ctx, "h1", EngineMySQL); len(bases) != 0 {
		t.Fatal("bases left after disable")
	}
}

func TestTrialableRestoreTurnsOff(t *testing.T) {
	host := &fakeHost{answer: func(script string) string {
		if strings.Contains(script, "@@HAD") {
			return "\n@@HAD W215c3FsZF0K\n@@OK\n"
		}
		return "\n@@OK\n"
	}}
	svc := &Service{Store: openStore(t), Run: host.run}
	ctx := context.Background()
	_ = svc.Store.SaveConfig(ctx, Config{HostID: "h1", Engine: EngineMySQL, Enabled: true})
	kind := Trialable{Service: svc}
	target := trialTarget("h1", EngineMySQL, "/etc/mysql/conf.d/"+MySQLConfigFile, "mysql.service")
	ref, err := kind.Capture(ctx, target)
	if err != nil || !strings.Contains(ref, `"had":true`) {
		t.Fatalf("capture %s %v", ref, err)
	}
	if err := kind.Restore(ctx, target, ref); err != nil {
		t.Fatal(err)
	}
	last := host.scripts[len(host.scripts)-1]
	if !strings.Contains(last, "base64 -d") || !strings.Contains(last, "systemctl restart 'mysql.service'") {
		t.Fatalf("restore script:\n%s", last)
	}
	if config, _, _ := svc.Store.Config(ctx, "h1", EngineMySQL); config.Enabled || config.Error == "" {
		t.Fatalf("config %+v", config)
	}
	if spec := kind.Signals(target, ref); len(spec.Signals) != 1 || spec.Signals[0].Name != "active:mysql.service" {
		t.Fatalf("signals %+v", spec)
	}
}

func trialTarget(hostID, engine, path, unit string) trial.Target {
	return trial.Target{HostID: hostID, Object: engine + "|" + path, Service: unit}
}
