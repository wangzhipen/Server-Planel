package aiops

import (
	"database/sql"
	"time"
)

// NewPostgresKnowledgeStore uses the pre-migrated ai_knowledge table and
// avoids issuing SQLite multi-statement DDL during panel startup.
func NewPostgresKnowledgeStore(db *sql.DB) *KnowledgeStore {
	return &KnowledgeStore{db: db, now: time.Now}
}
