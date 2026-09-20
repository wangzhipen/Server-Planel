package backup

import (
	"database/sql"
	"sync"
)

func NewPostgresPolicyStore(db *sql.DB) *PolicyStore {
	return &PolicyStore{db: db, items: map[string]Policy{}, mu: sync.RWMutex{}}
}
