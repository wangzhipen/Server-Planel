package aiops

import (
	"errors"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
)

var ErrKnowledgeInvalid = errors.New("knowledge entry is invalid")

type KnowledgeEntry struct {
	ID        string    `json:"id"`
	Problem   string    `json:"problem"`
	Solution  string    `json:"solution"`
	Analysis  string    `json:"analysis"`
	CreatedAt time.Time `json:"createdAt"`
}

type KnowledgeStore struct {
	mu    sync.RWMutex
	items []KnowledgeEntry
	now   func() time.Time
}

func NewKnowledgeStore() *KnowledgeStore { return &KnowledgeStore{now: time.Now} }

func (s *KnowledgeStore) Add(problem, solution, analysis string) (KnowledgeEntry, error) {
	problem, solution, analysis = strings.TrimSpace(problem), strings.TrimSpace(solution), strings.TrimSpace(analysis)
	if problem == "" || solution == "" || len(problem) > 2000 || len(solution) > 4000 || len(analysis) > 4000 || IsSensitive(problem+" "+solution+" "+analysis) {
		return KnowledgeEntry{}, ErrKnowledgeInvalid
	}
	item := KnowledgeEntry{ID: uuid.NewString(), Problem: problem, Solution: solution, Analysis: analysis, CreatedAt: s.now().UTC()}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.items = append(s.items, item)
	return item, nil
}

func (s *KnowledgeStore) List(limit int) []KnowledgeEntry {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	items := append([]KnowledgeEntry(nil), s.items...)
	sort.SliceStable(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	if len(items) > limit {
		items = items[:limit]
	}
	return items
}
