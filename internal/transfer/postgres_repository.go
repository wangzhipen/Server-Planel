package transfer

import "database/sql"

func NewPostgresRepository(db *sql.DB) *Repository { return NewRepository(db) }
