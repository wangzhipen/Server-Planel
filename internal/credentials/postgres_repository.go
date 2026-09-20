package credentials

import "database/sql"

func NewPostgresRepository(database *sql.DB) Repository { return &sqliteRepository{database: database} }
