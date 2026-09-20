package deployment

import "database/sql"

func NewPostgresStore(db *sql.DB) *SQLiteStore { return &SQLiteStore{db: db} }
