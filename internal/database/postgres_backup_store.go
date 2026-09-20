package database

import "database/sql"

func NewPostgresBackupStore(db *sql.DB) *SQLiteBackupStore { return NewSQLiteBackupStore(db) }
