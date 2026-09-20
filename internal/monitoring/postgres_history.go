package monitoring

import "database/sql"

func NewPostgresHistoryRepository(db *sql.DB) *SQLiteHistoryRepository {
	return NewSQLiteHistoryRepository(db)
}
func NewPostgresComponentStore(db *sql.DB) *SQLiteComponentStore { return NewSQLiteComponentStore(db) }
func NewPostgresSettingsStore(db *sql.DB) *SQLiteSettingsStore   { return NewSQLiteSettingsStore(db) }
