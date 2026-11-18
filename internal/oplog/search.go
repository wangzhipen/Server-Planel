package oplog

import (
	"context"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/dapenginfo/server-panel-v4/internal/logcluster"
)

// Line is one stored log line. ID is "<segment id>:<line index>".
type Line struct {
	ID      string    `json:"id"`
	HostID  string    `json:"hostId"`
	Source  string    `json:"source"`
	Seq     int64     `json:"seq"`
	At      time.Time `json:"at"`
	Level   string    `json:"level"`
	Message string    `json:"message"`
}

// Query is a search over stored lines.
type Query struct {
	// Hosts limits the search; nil searches every host, empty none.
	Hosts   []string
	Sources []string
	From    time.Time
	To      time.Time
	// Level "warning" keeps warnings and errors, "error" errors only.
	Level string
	// Text is words and "quoted phrases"; a line must contain all of them
	// (case does not matter).
	Text  string
	Limit int
	// Before continues a newest-first search from a Result.Next.
	Before string
	// Follow (live follow) returns lines oldest first: those at or after
	// From when it is set (the caller drops the ones it already has), or
	// else the newest Limit lines.
	Follow bool
}

// Result is a page of matching lines.
type Result struct {
	Lines []Line `json:"lines"`
	// Next continues a newest-first search (pass it as Before).
	Next string `json:"next,omitempty"`
	// Partial is set when the scan budget ran out before the range did.
	Partial bool  `json:"partial,omitempty"`
	Scanned int64 `json:"scanned"`
}

const (
	maxLimit     = 500
	scanBudget   = 256 << 20
	scanDeadline = 4 * time.Second
)

// terms splits a search into lower-cased words and quoted phrases.
func terms(text string) []string {
	out := []string{}
	text = strings.TrimSpace(text)
	for text != "" {
		if text[0] == '"' {
			end := strings.IndexByte(text[1:], '"')
			if end < 0 {
				out = append(out, strings.ToLower(text[1:]))
				break
			}
			if phrase := strings.ToLower(text[1 : end+1]); strings.TrimSpace(phrase) != "" {
				out = append(out, phrase)
			}
			text = strings.TrimSpace(text[end+2:])
			continue
		}
		word, rest, _ := strings.Cut(text, " ")
		if word != "" {
			out = append(out, strings.ToLower(word))
		}
		text = strings.TrimSpace(rest)
	}
	if len(out) > 8 {
		out = out[:8]
	}
	return out
}

type matcher struct {
	terms []string
	grams []string
	level string
	from  time.Time
	to    time.Time
}

func newMatcher(q Query) matcher {
	m := matcher{terms: terms(q.Text), level: q.Level, from: q.From, to: q.To}
	seen := map[string]bool{}
	for _, term := range m.terms {
		for _, gram := range grams(term) {
			if !seen[gram] {
				seen[gram] = true
				m.grams = append(m.grams, gram)
			}
		}
	}
	return m
}

// skip reports whether a closed segment's filter rules it out.
func (m matcher) skip(filter *bloom) bool {
	for _, gram := range m.grams {
		if !filter.has(gram) {
			return true
		}
	}
	return false
}

func (m matcher) match(line storedLine) bool {
	switch m.level {
	case LevelError:
		if line.Level != LevelError {
			return false
		}
	case LevelWarning:
		if line.Level != LevelError && line.Level != LevelWarning {
			return false
		}
	}
	if !m.from.IsZero() || !m.to.IsZero() {
		at := parseStamp(line.At)
		if !m.from.IsZero() && at.Before(m.from) || !m.to.IsZero() && at.After(m.to) {
			return false
		}
	}
	if len(m.terms) == 0 {
		return true
	}
	lower := strings.ToLower(line.Message)
	for _, term := range m.terms {
		if !strings.Contains(lower, term) {
			return false
		}
	}
	return true
}

func lineID(segment string, index int) string { return segment + ":" + strconv.Itoa(index) }

func parseLineID(id string) (string, int, bool) {
	segment, index, ok := strings.Cut(id, ":")
	if !ok || segment == "" {
		return "", 0, false
	}
	value, err := strconv.Atoi(index)
	return segment, value, err == nil && value >= 0
}

func toLine(row Segment, index int, line storedLine) Line {
	return Line{ID: lineID(row.ID, index), HostID: row.HostID, Source: row.Source, Seq: line.Seq, At: parseStamp(line.At), Level: line.Level, Message: line.Message}
}

// cursor is a position in newest-first order: a line's time, then its
// segment and index to order lines of the same instant.
type cursor struct {
	at      time.Time
	segment string
	index   int
}

func (c cursor) String() string {
	return strconv.FormatInt(c.at.UnixNano(), 10) + ":" + c.segment + ":" + strconv.Itoa(c.index)
}

func parseCursor(text string) (cursor, bool) {
	parts := strings.SplitN(text, ":", 3)
	if len(parts) != 3 {
		return cursor{}, false
	}
	nanos, err := strconv.ParseInt(parts[0], 10, 64)
	index, indexErr := strconv.Atoi(parts[2])
	if err != nil || indexErr != nil {
		return cursor{}, false
	}
	return cursor{at: time.Unix(0, nanos).UTC(), segment: parts[1], index: index}, true
}

func lineCursor(line Line) cursor {
	segment, index, _ := parseLineID(line.ID)
	return cursor{at: line.At, segment: segment, index: index}
}

// newer reports whether a comes before b in newest-first order.
func newer(a, b cursor) bool {
	if !a.at.Equal(b.at) {
		return a.at.After(b.at)
	}
	if a.segment != b.segment {
		return a.segment > b.segment
	}
	return a.index > b.index
}

// Search returns matching lines newest first, merged across sources by
// time; with Follow and From, oldest first from that time. Segments are read
// whole within a scan budget; a filter-ruled-out segment is not read.
func (s *Store) Search(ctx context.Context, q Query) (Result, error) {
	out := Result{Lines: []Line{}}
	limit := q.Limit
	if limit <= 0 || limit > maxLimit {
		limit = 100
	}
	ascending := q.Follow && !q.From.IsZero()
	before, hasBefore := parseCursor(q.Before)
	if ascending {
		hasBefore = false
	}
	filter := segmentFilter{hosts: q.Hosts, sources: q.Sources, from: q.From, to: q.To, newest: !ascending}
	if hasBefore && (filter.to.IsZero() || before.at.Before(filter.to)) {
		filter.to = before.at
	}
	s.mu.Lock()
	if err := s.ensureLocked(ctx); err != nil {
		s.mu.Unlock()
		return out, err
	}
	segments, err := s.segmentsLocked(ctx, filter)
	s.mu.Unlock()
	if err != nil {
		return out, err
	}
	m := newMatcher(q)
	started := time.Now()
	pool := []Line{}
	sortPool := func() {
		sort.Slice(pool, func(i, j int) bool {
			if ascending {
				return pool[i].At.Before(pool[j].At)
			}
			return newer(lineCursor(pool[i]), lineCursor(pool[j]))
		})
	}
	scannedAll := true
	for position, row := range segments {
		if !(row.Closed && m.skip(s.readFilter(row))) {
			_ = s.eachLine(row, func(index int, line storedLine, raw int) bool {
				out.Scanned += int64(raw)
				if !m.match(line) {
					return true
				}
				item := toLine(row, index, line)
				if hasBefore && !newer(before, lineCursor(item)) {
					return true
				}
				pool = append(pool, item)
				return true
			})
		}
		if ascending {
			if out.Scanned > scanBudget || time.Since(started) > scanDeadline || ctx.Err() != nil {
				scannedAll = position == len(segments)-1
				break
			}
			continue
		}
		// Every later segment ends at or before its own to_at: pool lines
		// newer than that are final.
		sortPool()
		horizon := time.Time{}
		if position+1 < len(segments) {
			horizon = segments[position+1].ToAt
		}
		final := 0
		for final < len(pool) && (horizon.IsZero() || pool[final].At.After(horizon)) && len(out.Lines) < limit {
			out.Lines = append(out.Lines, pool[final])
			final++
		}
		pool = pool[final:]
		// Only the newest few can still be shown on this page.
		if room := limit - len(out.Lines); len(pool) > room {
			pool = pool[:room]
		}
		if len(out.Lines) == limit {
			break
		}
		if out.Scanned > scanBudget || time.Since(started) > scanDeadline || ctx.Err() != nil {
			scannedAll = position == len(segments)-1
			if !scannedAll {
				// Show what was found; the next page starts below it, or
				// below the segments read so far when nothing matched.
				out.Lines = append(out.Lines, pool...)
				pool = nil
				out.Partial = true
				if len(out.Lines) == 0 {
					out.Next = cursor{at: horizon.Add(time.Nanosecond)}.String()
				}
			}
			break
		}
	}
	switch {
	case ascending:
		sortPool()
		if len(pool) > limit {
			pool = pool[len(pool)-limit:]
		}
		out.Lines = append(out.Lines, pool...)
		out.Partial = !scannedAll
	default:
		if len(out.Lines) < limit && len(pool) > 0 {
			out.Lines = append(out.Lines, pool...)
		}
		if len(out.Lines) == limit || out.Partial && len(out.Lines) > 0 {
			out.Next = lineCursor(out.Lines[len(out.Lines)-1]).String()
		}
		if q.Follow {
			// The newest lines, shown oldest first.
			for i, j := 0, len(out.Lines)-1; i < j; i, j = i+1, j-1 {
				out.Lines[i], out.Lines[j] = out.Lines[j], out.Lines[i]
			}
			out.Next = ""
		}
	}
	return out, nil
}

// Context returns up to n lines before and after a line in its segment.
func (s *Store) Context(ctx context.Context, id string, n int) ([]Line, Segment, error) {
	segment, index, ok := parseLineID(id)
	if !ok {
		return nil, Segment{}, ErrNotFound
	}
	n = min(max(n, 1), 200)
	s.mu.Lock()
	if err := s.ensureLocked(ctx); err != nil {
		s.mu.Unlock()
		return nil, Segment{}, err
	}
	row, err := s.segmentLocked(ctx, segment)
	s.mu.Unlock()
	if err != nil {
		return nil, row, err
	}
	out, found := []Line{}, false
	err = s.eachLine(row, func(i int, line storedLine, _ int) bool {
		if i > index+n {
			return false
		}
		if i >= index-n {
			out = append(out, toLine(row, i, line))
			found = found || i == index
		}
		return true
	})
	if err == nil && !found {
		return nil, row, ErrNotFound
	}
	return out, row, err
}

// Cluster groups the lines a search matches (up to 20,000 of them) into the
// distinct messages behind them.
func (s *Store) Cluster(ctx context.Context, q Query) ([]logcluster.Cluster, int, bool, error) {
	q.Limit = maxLimit
	q.Follow = false
	messages := []string{}
	partial := false
	for round := 0; round < 40 && len(messages) < 20000; round++ {
		page, err := s.Search(ctx, q)
		if err != nil {
			return nil, 0, false, err
		}
		for _, line := range page.Lines {
			messages = append(messages, line.Message)
		}
		partial = partial || page.Partial
		if page.Next == "" {
			break
		}
		q.Before = page.Next
	}
	return logcluster.Group(messages, 50), len(messages), partial, nil
}
