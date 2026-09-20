package plugin

import (
	"context"
	"database/sql"
	"errors"
	"sync"
	"time"
)

func NewPostgresService(db *sql.DB) *Service {
	s := &Service{db: db, items: make(map[string]Plugin), now: time.Now, mu: sync.RWMutex{}}
	for _, item := range builtIns() {
		if err := s.Register(context.Background(), item); err != nil && !errors.Is(err, ErrExists) {
			continue
		}
	}
	return s
}
