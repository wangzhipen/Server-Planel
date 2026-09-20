package mcp

import (
	"context"
	"database/sql"
	"sync"
	"time"
)

func NewPostgresRegistry(db *sql.DB) *Registry {
	r := &Registry{db: db, connectors: map[string]registeredConnector{}, tools: map[string]string{}, now: time.Now, mu: sync.RWMutex{}}
	if db != nil {
		if err := r.loadSQLite(context.Background()); err != nil {
			r.initErr = err
		}
	}
	return r
}
