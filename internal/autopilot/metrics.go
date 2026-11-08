package autopilot

import (
	"context"
	"log"
	"sort"
	"time"
)

// Metrics are the overview's key numbers: site availability, backups, the
// certificate that expires first and the security score, with the health
// score of each of the last 30 days.

const scoreHistoryKey = "autopilot.scoreHistory"

// Availability is the average availability of the enabled probe checks.
type Availability struct {
	Checks    int     `json:"checks"`
	Percent24 float64 `json:"percent24h"`
	Percent7d float64 `json:"percent7d"`
}

// NextCertificate is the certificate that expires first.
type NextCertificate struct {
	Domain string  `json:"domain"`
	HostID string  `json:"hostId,omitempty"`
	Days   float64 `json:"days"`
	Failed bool    `json:"failed,omitempty"`
}

type ScorePoint struct {
	Date  string `json:"date"` // YYYY-MM-DD, panel time
	Score int    `json:"score"`
}

type Metrics struct {
	Availability *Availability    `json:"availability,omitempty"`
	Backups      *BackupSummary   `json:"backups,omitempty"`
	Certificate  *NextCertificate `json:"certificate,omitempty"`
	Certificates int              `json:"certificates"`
	Security     *SecuritySummary `json:"security,omitempty"`
	History      []ScorePoint     `json:"history"`
	GeneratedAt  time.Time        `json:"generatedAt"`
}

// Metrics gathers the key numbers now.
func (s *Service) Metrics(ctx context.Context) Metrics {
	now := s.now()
	out := Metrics{History: s.ScoreHistory(ctx), GeneratedAt: now.UTC()}
	if s.Sources.Availability != nil {
		if value, ok := s.Sources.Availability(ctx); ok && value.Checks > 0 {
			out.Availability = &value
		}
	}
	if s.Sources.Backups != nil {
		if value, ok := s.Sources.Backups(ctx); ok {
			out.Backups = &value
		}
	}
	if s.Sources.Security != nil {
		if value, ok := s.Sources.Security(ctx); ok {
			out.Security = &value
		}
	}
	if s.Sources.Certificates != nil {
		certificates := s.Sources.Certificates(ctx)
		out.Certificates = len(certificates)
		for _, cert := range certificates {
			// A failed issue outranks any expiry; otherwise the soonest expiry wins.
			candidate := NextCertificate{Domain: cert.Domain, HostID: cert.HostID, Failed: cert.Failed}
			if !cert.NotAfter.IsZero() {
				candidate.Days = cert.NotAfter.Sub(now).Hours() / 24
			} else if !cert.Failed {
				continue
			}
			current := out.Certificate
			if current == nil || (candidate.Failed && !current.Failed) || (candidate.Failed == current.Failed && candidate.Days < current.Days) {
				out.Certificate = &candidate
			}
		}
	}
	return out
}

// ScoreHistory is the recorded daily health scores, oldest first.
func (s *Service) ScoreHistory(ctx context.Context) []ScorePoint {
	points := []ScorePoint{}
	if s.Store == nil {
		return points
	}
	if _, err := s.Store.GetJSON(ctx, scoreHistoryKey, &points); err != nil || points == nil {
		return []ScorePoint{}
	}
	return points
}

// recordScore keeps today's health score (the latest of the day) and the 29
// days before it.
func (s *Service) recordScore(ctx context.Context, score int) {
	if s.Store == nil {
		return
	}
	today := s.now().In(s.location()).Format("2006-01-02")
	points := s.ScoreHistory(ctx)
	replaced := false
	for index := range points {
		if points[index].Date == today {
			points[index].Score, replaced = score, true
		}
	}
	if !replaced {
		points = append(points, ScorePoint{Date: today, Score: score})
	}
	sort.Slice(points, func(i, j int) bool { return points[i].Date < points[j].Date })
	if len(points) > 30 {
		points = points[len(points)-30:]
	}
	if err := s.Store.SetJSON(ctx, scoreHistoryKey, points); err != nil {
		log.Printf("autopilot: save score history: %v", err)
	}
}

// tickScore records the health score once an hour.
func (s *Service) tickScore(ctx context.Context) {
	now := s.now()
	s.mu.Lock()
	due := s.scoredAt.IsZero() || now.Sub(s.scoredAt) >= time.Hour
	if due {
		s.scoredAt = now
	}
	s.mu.Unlock()
	if due {
		s.recordScore(ctx, s.Brief(ctx).Score)
	}
}
