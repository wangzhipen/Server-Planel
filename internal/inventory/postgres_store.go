package inventory

import "database/sql"

func NewPostgresStore(db *sql.DB) Store { return NewSQLiteStore(db) }
