package diagnostics

import (
	"context"
	"database/sql"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// Data usage (next-phase batch 2): what the panel keeps, where it grows and
// when the data disk would fill at that pace. The database keeps one size
// sample a day; growth is the average over the last two weeks of samples.

// DataUsage measures the panel's stored data.
type DataUsage struct {
	DB *sql.DB
	// DataDir is the panel's data folder (its disk is the one forecast).
	DataDir string
	// ArchiveDir holds archived log audit segments.
	ArchiveDir string
	Now        func() time.Time
}

// TableUsage is one table's size.
type TableUsage struct {
	Name  string `json:"name"`
	Bytes int64  `json:"bytes"`
	Rows  int64  `json:"rows"`
}

// DataUsageReport is the answer.
type DataUsageReport struct {
	DatabaseBytes int64        `json:"databaseBytes"`
	Tables        []TableUsage `json:"tables"`
	ArchiveBytes  int64        `json:"archiveBytes"`
	ArchiveFiles  int          `json:"archiveFiles"`
	DiskFree      int64        `json:"diskFree"`
	DiskTotal     int64        `json:"diskTotal"`
	// GrowthPerDay is bytes a day (database and archive), over SampleDays;
	// zero until two samples a day or more apart exist.
	GrowthPerDay int64 `json:"growthPerDay"`
	SampleDays   int   `json:"sampleDays"`
	// DaysLeft is when the data disk fills at that pace (-1: not growing or
	// not known).
	DaysLeft int `json:"daysLeft"`
}

func (u DataUsage) now() time.Time {
	if u.Now != nil {
		return u.Now()
	}
	return time.Now()
}

const usageSchema = `CREATE TABLE IF NOT EXISTS panel_data_usage (day TEXT PRIMARY KEY, bytes BIGINT NOT NULL)`

// Measure reads the current sizes, keeps today's sample and forecasts.
func (u DataUsage) Measure(ctx context.Context) DataUsageReport {
	report := DataUsageReport{Tables: []TableUsage{}, DaysLeft: -1}
	if u.DB != nil {
		_ = u.DB.QueryRowContext(ctx, `SELECT pg_database_size(current_database())`).Scan(&report.DatabaseBytes)
		if rows, err := u.DB.QueryContext(ctx, `SELECT relname, pg_total_relation_size(relid), n_live_tup FROM pg_stat_user_tables ORDER BY pg_total_relation_size(relid) DESC LIMIT 10`); err == nil {
			for rows.Next() {
				var table TableUsage
				if rows.Scan(&table.Name, &table.Bytes, &table.Rows) == nil {
					report.Tables = append(report.Tables, table)
				}
			}
			rows.Close()
		}
	}
	if u.ArchiveDir != "" {
		_ = filepath.WalkDir(u.ArchiveDir, func(_ string, entry fs.DirEntry, err error) error {
			if err == nil && !entry.IsDir() {
				if info, infoErr := entry.Info(); infoErr == nil {
					report.ArchiveBytes += info.Size()
					report.ArchiveFiles++
				}
			}
			return nil
		})
	}
	if u.DataDir != "" {
		if _, err := os.Stat(u.DataDir); err == nil {
			if free, total, ok := diskSpace(u.DataDir); ok {
				report.DiskFree, report.DiskTotal = free, total
			}
		}
	}
	u.forecast(ctx, &report)
	return report
}

func (u DataUsage) forecast(ctx context.Context, report *DataUsageReport) {
	if u.DB == nil || report.DatabaseBytes <= 0 {
		return
	}
	if _, err := u.DB.ExecContext(ctx, usageSchema); err != nil {
		return
	}
	today := u.now().UTC().Format("2006-01-02")
	total := report.DatabaseBytes + report.ArchiveBytes
	if _, err := u.DB.ExecContext(ctx, `UPDATE panel_data_usage SET bytes = ? WHERE day = ?`, total, today); err == nil {
		_, _ = u.DB.ExecContext(ctx, `INSERT INTO panel_data_usage (day, bytes) SELECT ?, ? WHERE NOT EXISTS (SELECT 1 FROM panel_data_usage WHERE day = ?)`, today, total, today)
	}
	since := u.now().UTC().AddDate(0, 0, -14).Format("2006-01-02")
	_, _ = u.DB.ExecContext(ctx, `DELETE FROM panel_data_usage WHERE day < ?`, u.now().UTC().AddDate(0, 0, -60).Format("2006-01-02"))
	var first string
	var firstBytes int64
	if err := u.DB.QueryRowContext(ctx, `SELECT day, bytes FROM panel_data_usage WHERE day >= ? ORDER BY day LIMIT 1`, since).Scan(&first, &firstBytes); err != nil {
		return
	}
	start, err := time.Parse("2006-01-02", first)
	if err != nil {
		return
	}
	end, _ := time.Parse("2006-01-02", today)
	days := int(end.Sub(start).Hours() / 24)
	if days < 1 {
		return
	}
	report.SampleDays = days
	report.GrowthPerDay = (total - firstBytes) / int64(days)
	if report.GrowthPerDay > 0 && report.DiskFree > 0 {
		report.DaysLeft = int(report.DiskFree / report.GrowthPerDay)
	}
}
