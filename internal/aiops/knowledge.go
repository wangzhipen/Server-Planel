package aiops

import (
	"context"
	"database/sql"
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var ErrKnowledgeInvalid = errors.New("knowledge entry is invalid")

type KnowledgeEntry struct {
	ID       string `json:"id"`
	Problem  string `json:"problem"`
	Solution string `json:"solution"`
	Analysis string `json:"analysis"`
	// Confirmed marks an entry a person wrote or checked. Entries the AI
	// wrote (case summaries, alert analyses) start unconfirmed.
	Confirmed bool      `json:"confirmed"`
	CreatedAt time.Time `json:"createdAt"`
}

type KnowledgeStore struct {
	mu    sync.RWMutex
	items []KnowledgeEntry
	now   func() time.Time
	db    *sql.DB
}

func NewKnowledgeStore() *KnowledgeStore { return &KnowledgeStore{now: time.Now} }

func NewKnowledgeStoreDB(db *sql.DB) *KnowledgeStore {
	store := &KnowledgeStore{db: db, now: time.Now}
	if db != nil {
		_, _ = db.ExecContext(context.Background(), `CREATE TABLE IF NOT EXISTS ai_knowledge (id TEXT PRIMARY KEY,problem TEXT NOT NULL,solution TEXT NOT NULL,analysis TEXT NOT NULL,created_at TEXT NOT NULL)`)
		// Fails harmlessly once the column exists.
		_, _ = db.ExecContext(context.Background(), `ALTER TABLE ai_knowledge ADD COLUMN confirmed INTEGER NOT NULL DEFAULT 0`)
	}
	return store
}

// Add stores an unconfirmed entry (written by the AI); AddConfirmed stores
// one a person wrote.
func (s *KnowledgeStore) Add(problem, solution, analysis string) (KnowledgeEntry, error) {
	return s.add(problem, solution, analysis, false)
}

func (s *KnowledgeStore) AddConfirmed(problem, solution, analysis string) (KnowledgeEntry, error) {
	return s.add(problem, solution, analysis, true)
}

func (s *KnowledgeStore) add(problem, solution, analysis string, confirmed bool) (KnowledgeEntry, error) {
	problem, solution, analysis = strings.TrimSpace(problem), strings.TrimSpace(solution), strings.TrimSpace(analysis)
	if problem == "" || solution == "" || len(problem) > 2000 || len(solution) > 12000 || len(analysis) > 12000 || IsSensitive(problem+" "+solution+" "+analysis) {
		return KnowledgeEntry{}, ErrKnowledgeInvalid
	}
	item := KnowledgeEntry{ID: uuid.NewString(), Problem: problem, Solution: solution, Analysis: analysis, Confirmed: confirmed, CreatedAt: s.now().UTC()}
	if s.db != nil {
		if _, err := s.db.ExecContext(context.Background(), `INSERT INTO ai_knowledge(id,problem,solution,analysis,confirmed,created_at) VALUES(?,?,?,?,?,?)`, item.ID, item.Problem, item.Solution, item.Analysis, item.Confirmed, item.CreatedAt.Format(time.RFC3339Nano)); err != nil {
			return KnowledgeEntry{}, err
		}
		return item, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = append(s.items, item)
	return item, nil
}

// Pending counts the entries nobody has confirmed yet.
func (s *KnowledgeStore) Pending() int {
	count := 0
	for _, item := range s.List(200) {
		if !item.Confirmed {
			count++
		}
	}
	return count
}

func (s *KnowledgeStore) List(limit int) []KnowledgeEntry {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if s.db != nil {
		rows, err := s.db.Query(`SELECT id,problem,solution,analysis,confirmed,created_at FROM ai_knowledge ORDER BY created_at DESC LIMIT ?`, limit)
		if err != nil {
			return []KnowledgeEntry{}
		}
		defer rows.Close()
		items := []KnowledgeEntry{}
		for rows.Next() {
			var item KnowledgeEntry
			var stamp string
			if rows.Scan(&item.ID, &item.Problem, &item.Solution, &item.Analysis, &item.Confirmed, &stamp) != nil {
				continue
			}
			item.CreatedAt, _ = time.Parse(time.RFC3339Nano, stamp)
			if IsSensitive(item.Problem + " " + item.Solution + " " + item.Analysis) {
				continue
			}
			items = append(items, item)
		}
		return items
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := append([]KnowledgeEntry(nil), s.items...)
	filtered := items[:0]
	for _, item := range items {
		if !IsSensitive(item.Problem + " " + item.Solution + " " + item.Analysis) {
			filtered = append(filtered, item)
		}
	}
	items = filtered
	sort.SliceStable(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	if len(items) > limit {
		items = items[:limit]
	}
	return items
}
