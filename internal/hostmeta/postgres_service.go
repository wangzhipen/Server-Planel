package hostmeta

import (
	"database/sql"
	"sync"
	"time"
)

func NewPostgresService(db *sql.DB) *Service {
	return &Service{db: db, groups: map[string]Group{}, tags: map[string]Tag{}, links: map[string]Metadata{}, now: time.Now, mu: sync.RWMutex{}}
}
