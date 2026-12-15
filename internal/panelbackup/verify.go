package panelbackup

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/postgres"
	_ "github.com/jackc/pgx/v5/stdlib"
)

// VerifyReport is what a trial restore found.
type VerifyReport struct {
	Tables int            `json:"tables"`
	Rows   map[string]int `json:"rows"`
}

// VerifyDump restores a dump into a throwaway database next to the live one,
// counts what came back and drops it again. The live database is only used
// to create and drop the throwaway one.
func VerifyDump(ctx context.Context, dsn, dump string, options postgres.RestoreOptions) (VerifyReport, error) {
	parsed, err := url.Parse(strings.TrimSpace(dsn))
	if err != nil || (strings.TrimPrefix(parsed.Path, "/") == "" && parsed.Query().Get("dbname") == "") {
		return VerifyReport{}, postgres.ErrInvalidDSN
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		return VerifyReport{}, err
	}
	defer admin.Close()
	suffix := make([]byte, 4)
	_, _ = rand.Read(suffix)
	name := "server_panel_restore_check_" + hex.EncodeToString(suffix)
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE "+name); err != nil {
		return VerifyReport{}, fmt.Errorf("无法创建临时校验数据库（数据库账号需要 CREATEDB 权限）：%w", err)
	}
	defer func() {
		_, _ = admin.ExecContext(context.Background(), "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)")
	}()
	scratch := *parsed
	scratch.Path = "/" + name
	q := scratch.Query()
	q.Del("dbname")
	scratch.RawQuery = q.Encode()
	if err := postgres.RunRestoreWithOptions(ctx, scratch.String(), dump, options); err != nil {
		return VerifyReport{}, fmt.Errorf("备份无法恢复：%w", err)
	}
	db, err := sql.Open("pgx", scratch.String())
	if err != nil {
		return VerifyReport{}, err
	}
	defer db.Close()
	report := VerifyReport{Rows: map[string]int{}}
	if err := db.QueryRowContext(ctx, "SELECT count(*) FROM information_schema.tables WHERE table_schema = 'public'").Scan(&report.Tables); err != nil {
		return VerifyReport{}, err
	}
	for _, table := range []string{"users", "hosts", "agents", "audit_events", "settings"} {
		var count int
		if db.QueryRowContext(ctx, "SELECT count(*) FROM "+table).Scan(&count) == nil {
			report.Rows[table] = count
		}
	}
	if report.Tables == 0 {
		return report, fmt.Errorf("恢复出的数据库是空的")
	}
	return report, nil
}
