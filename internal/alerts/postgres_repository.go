package alerts

import "database/sql"

func NewPostgresRepository(db *sql.DB) Repository { return NewSQLiteRepository(db) }
