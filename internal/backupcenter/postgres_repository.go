package backupcenter

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"
)

func NewPostgresRepository(db *sql.DB, localRoot string) *SQLiteRepository {
	r := &SQLiteRepository{DB: db, postgres: true}
	if db == nil {
		r.initErr = ErrUnavailable
		return r
	}
	// Schema and indexes are created by postgres_schema.sql. Only seed the
	// default local storage row when the migrated table is empty.
	var count int
	if err := db.QueryRowContext(context.Background(), `SELECT COUNT(*) FROM v88_backup_storage`).Scan(&count); err != nil {
		r.initErr = err
		return r
	}
	if count == 0 {
		_, err := db.ExecContext(context.Background(), "INSERT INTO v88_backup_storage(id,name,kind,root,enabled,created_at) VALUES($1,$2,$3,$4,$5,$6)", "local", "本地存储", StorageLocal, filepath.Clean(localRoot), true, time.Now().UTC())
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			r.initErr = err
		}
	} else {
		// Older V8 deployments seeded the default as a relative release path.
		// Once a persistent PANEL_V4_BACKUP_DIR/PANEL_V8_BACKUP_DIR is supplied,
		// migrate only that known default; operator-selected storage roots stay
		// untouched. This is DML against the existing schema, never runtime DDL.
		var root string
		if err := db.QueryRowContext(context.Background(), "SELECT root FROM v88_backup_storage WHERE id=$1", "local").Scan(&root); err == nil {
			normalized := strings.ReplaceAll(filepath.ToSlash(strings.TrimSpace(root)), "\\", "/")
			if normalized == "data/v8-backups" && filepath.Clean(localRoot) != filepath.Clean(root) {
				if _, err := db.ExecContext(context.Background(), "UPDATE v88_backup_storage SET root=$1 WHERE id=$2", filepath.Clean(localRoot), "local"); err != nil {
					r.initErr = err
				}
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			r.initErr = err
		}
	}
	return r
}
