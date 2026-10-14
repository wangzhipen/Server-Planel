package aiops

import (
	"context"
	"sort"
	"strings"

	"github.com/dapenginfo/server-panel-v4/internal/textmatch"
)

// KnowledgeHit is a knowledge entry with its match score for a query.
type KnowledgeHit struct {
	KnowledgeEntry
	Score float64 `json:"score"`
}

// Search ranks entries by how well problem, solution and analysis match the
// query (Chinese and English) and returns the best ones above a floor.
func (s *KnowledgeStore) Search(query string, limit int) []KnowledgeHit {
	if limit <= 0 || limit > 20 {
		limit = 5
	}
	tokens := textmatch.Tokens(query)
	if len(tokens) == 0 {
		return []KnowledgeHit{}
	}
	hits := []KnowledgeHit{}
	for _, item := range s.List(200) {
		// The problem counts most: it is what a new question resembles.
		score := 0.6*textmatch.Relevance(tokens, item.Problem) + 0.4*textmatch.Relevance(tokens, item.Problem+" "+item.Solution+" "+item.Analysis)
		if score >= 0.2 {
			hits = append(hits, KnowledgeHit{KnowledgeEntry: item, Score: float64(int(score*1000)) / 1000})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits
}

// Delete removes one entry.
func (s *KnowledgeStore) Delete(id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrKnowledgeInvalid
	}
	if s.db != nil {
		_, err := s.db.ExecContext(context.Background(), `DELETE FROM ai_knowledge WHERE id=?`, id)
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.items[:0]
	for _, item := range s.items {
		if item.ID != id {
			kept = append(kept, item)
		}
	}
	s.items = kept
	return nil
}
