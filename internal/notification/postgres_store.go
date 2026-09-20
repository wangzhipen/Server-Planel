package notification

import "database/sql"

func NewPostgresStore(db *sql.DB) *SQLiteStore { return NewSQLiteStore(db) }
