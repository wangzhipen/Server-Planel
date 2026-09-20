package backupcenter

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"time"
)

func NewPostgresRepository(db *sql.DB, localRoot string) *SQLiteRepository {
	r := &SQLiteRepository{DB: db}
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
		_, err := db.ExecContext(context.Background(), `INSERT INTO v88_backup_storage(id,name,kind,root,enabled,created_at) VALUES($1,$2,$3,$4,$5,$6)`, "local", "本地存储", StorageLocal, filepath.Clean(localRoot), true, time.Now().UTC())
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			r.initErr = err
		}
	}
	return r
}
