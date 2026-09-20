package software

import "database/sql"

func NewPostgresPlatformSnapshotStore(db *sql.DB) *SQLitePlatformSnapshotStore {
	return NewSQLitePlatformSnapshotStore(db)
}
