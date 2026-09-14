package diagnostics

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
)

// SQLiteSnapshot is a bounded, read-only database health view. It avoids
// exposing the database path or raw SQL to browsers while making WAL growth,
// free pages and durable row counts observable to operators.
type SQLiteSnapshot struct {
	PageCount              int64            `json:"pageCount"`
	Freelist               int64            `json:"freelistCount"`
	PageSize               int64            `json:"pageSize"`
	DatabaseBytes          int64            `json:"databaseBytes"`
	WALBytes               int64            `json:"walBytes"`
	SHMBytes               int64            `json:"shmBytes"`
	WALAutoCheckpointPages int64            `json:"walAutoCheckpointPages"`
	WALCheckpointBusy      int64            `json:"walCheckpointBusy"`
	WALCheckpointLogFrames int64            `json:"walCheckpointLogFrames"`
	WALCheckpointedFrames  int64            `json:"walCheckpointedFrames"`
	Rows                   map[string]int64 `json:"rows"`
}

func SQLite(ctx context.Context, db *sql.DB, databasePath string) (SQLiteSnapshot, error) {
	if db == nil {
		return SQLiteSnapshot{}, os.ErrInvalid
	}
	var result SQLiteSnapshot
	if err := db.QueryRowContext(ctx, `PRAGMA page_count`).Scan(&result.PageCount); err != nil {
		return result, err
	}
	if err := db.QueryRowContext(ctx, `PRAGMA freelist_count`).Scan(&result.Freelist); err != nil {
		return result, err
	}
	if err := db.QueryRowContext(ctx, `PRAGMA page_size`).Scan(&result.PageSize); err != nil {
		return result, err
	}
	if err := db.QueryRowContext(ctx, `PRAGMA wal_autocheckpoint`).Scan(&result.WALAutoCheckpointPages); err != nil {
		return result, err
	}
	// SQLite exposes checkpoint counters through wal_checkpoint(), which is a
	// maintenance operation even in PASSIVE mode. Diagnostics stays strictly
	// read-only: -1 means the driver intentionally did not execute that pragma.
	result.WALCheckpointBusy, result.WALCheckpointLogFrames, result.WALCheckpointedFrames = -1, -1, -1
	result.Rows = make(map[string]int64, 5)
	for _, table := range []string{"audit_events", "monitoring_samples", "tasks", "ai_conversations", "ai_messages"} {
		var count int64
		if err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table).Scan(&count); err != nil {
			return result, err
		}
		result.Rows[table] = count
	}
	if databasePath != "" {
		if info, err := os.Stat(databasePath); err == nil {
			result.DatabaseBytes = info.Size()
		}
		for key, suffix := range map[string]string{"walBytes": "-wal", "shmBytes": "-shm"} {
			info, err := os.Stat(filepath.Clean(databasePath) + suffix)
			if err == nil {
				if key == "walBytes" {
					result.WALBytes = info.Size()
				} else {
					result.SHMBytes = info.Size()
				}
			}
		}
		if result.PageSize > 0 && result.WALBytes > 0 {
			// This is a bounded size-derived estimate, not a checkpoint result.
			result.WALCheckpointLogFrames = result.WALBytes / result.PageSize
		}
	}
	return result, nil
}
