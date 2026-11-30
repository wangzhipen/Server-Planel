// Package panellog keeps the panel's own log: every line written through the
// standard logger goes to stderr (as text, or as JSON when PANEL_LOG_FORMAT
// is "json") and into a ring of the most recent lines, which the settings
// page shows with a level and text filter.
package panellog

import (
	"encoding/json"
	"io"
	"log"
	"os"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Entry is one log line.
type Entry struct {
	Seq       int64     `json:"seq"`
	Time      time.Time `json:"time"`
	Level     string    `json:"level"` // error | warn | info
	Message   string    `json:"message"`
	RequestID string    `json:"requestId,omitempty"`
}

// Ring holds the most recent entries.
type Ring struct {
	mu      sync.Mutex
	entries []Entry
	next    int
	full    bool
	seq     int64
	json    bool
	out     io.Writer
	now     func() time.Time
	partial string
}

// NewRing keeps size entries and writes each line on to out.
func NewRing(size int, out io.Writer, jsonFormat bool) *Ring {
	if size <= 0 {
		size = 2000
	}
	return &Ring{entries: make([]Entry, size), out: out, json: jsonFormat, now: time.Now}
}

// Install routes the standard logger through a ring of 3000 lines.
func Install() *Ring {
	ring := NewRing(3000, os.Stderr, strings.EqualFold(os.Getenv("PANEL_LOG_FORMAT"), "json"))
	log.SetFlags(0)
	log.SetOutput(ring)
	return ring
}

var (
	errorWords = regexp.MustCompile(`(?i)\b(error|failed|failure|fatal|panic|cannot|could not|unable)\b|失败|错误`)
	warnWords  = regexp.MustCompile(`(?i)\b(warn|warning|retry|retrying|degraded|unavailable|timeout|timed out|slow)\b|超时|重试`)
	ownLevel   = regexp.MustCompile(`^(?:\d{4}[-/]\S+ (?:\d\S+ )?)?\[?(DEBUG|INFO|WARN|WARNING|ERROR|FATAL|PANIC)\b`)
	requestID  = regexp.MustCompile(`(?i)\brequest[_ -]?id[=: ]+"?([A-Za-z0-9._:-]{8,80})`)
)

// Level classifies a line by its words.
func Level(message string) string {
	// A line that says its level itself is taken at its word.
	if match := ownLevel.FindStringSubmatch(message); match != nil {
		switch match[1] {
		case "ERROR", "FATAL", "PANIC":
			return "error"
		case "WARN", "WARNING":
			return "warn"
		}
		return "info"
	}
	switch {
	case errorWords.MatchString(message):
		return "error"
	case warnWords.MatchString(message):
		return "warn"
	}
	return "info"
}

// Write takes one or more lines (a partial last line waits for the rest).
func (r *Ring) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	text := r.partial + string(p)
	lines := strings.Split(text, "\n")
	r.partial = lines[len(lines)-1]
	for _, line := range lines[:len(lines)-1] {
		r.add(strings.TrimRight(line, "\r"))
	}
	return len(p), nil
}

func (r *Ring) add(message string) {
	if strings.TrimSpace(message) == "" {
		return
	}
	r.seq++
	entry := Entry{Seq: r.seq, Time: r.now(), Level: Level(message), Message: message}
	if match := requestID.FindStringSubmatch(message); match != nil {
		entry.RequestID = match[1]
	}
	r.entries[r.next] = entry
	r.next = (r.next + 1) % len(r.entries)
	if r.next == 0 {
		r.full = true
	}
	if r.out == nil {
		return
	}
	if r.json {
		raw, _ := json.Marshal(map[string]any{"time": entry.Time.UTC().Format(time.RFC3339Nano), "level": entry.Level, "msg": entry.Message, "requestId": entry.RequestID})
		_, _ = r.out.Write(append(raw, '\n'))
		return
	}
	_, _ = io.WriteString(r.out, entry.Time.Format("2006/01/02 15:04:05 ")+message+"\n")
}

// Filter selects entries: a minimum level, words that must all appear, and
// only entries after a sequence number (for follow mode).
type Filter struct {
	Level string
	Query string
	After int64
	Limit int
}

// Entries returns matching entries, oldest first, at most Limit (newest
// kept).
func (r *Ring) Entries(filter Filter) []Entry {
	r.mu.Lock()
	ordered := []Entry{}
	if r.full {
		ordered = append(ordered, r.entries[r.next:]...)
	}
	ordered = append(ordered, r.entries[:r.next]...)
	r.mu.Unlock()
	rank := map[string]int{"info": 0, "warn": 1, "error": 2}
	minimum := rank[filter.Level]
	words := strings.Fields(strings.ToLower(filter.Query))
	out := []Entry{}
	for _, entry := range ordered {
		if entry.Seq <= filter.After || rank[entry.Level] < minimum {
			continue
		}
		text := strings.ToLower(entry.Message)
		matched := true
		for _, word := range words {
			if !strings.Contains(text, word) {
				matched = false
				break
			}
		}
		if matched {
			out = append(out, entry)
		}
	}
	limit := filter.Limit
	if limit <= 0 || limit > 3000 {
		limit = 500
	}
	if len(out) > limit {
		out = out[len(out)-limit:]
	}
	return out
}
