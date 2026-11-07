package termrec

import (
	"bufio"
	"encoding/json"
	"os"
	"strings"
	"unicode/utf8"
)

// Match is one line of a recording's output containing the search text,
// usually the command as the shell echoed it.
type Match struct {
	Recording Meta    `json:"recording"`
	At        float64 `json:"at"`
	Line      string  `json:"line"`
}

const (
	searchRecordings   = 300
	matchesPerRecord   = 5
	maxSearchLine      = 2000
	maxSearchLineShown = 240
)

// Search finds output lines containing query (case-insensitive) in the
// newest recordings, optionally of one host, newest first.
func (s *Store) Search(hostID, query string, limit int) []Match {
	out := []Match{}
	query = strings.ToLower(strings.TrimSpace(query))
	if s == nil || s.Dir == "" || query == "" {
		return out
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	for _, meta := range s.List(hostID, searchRecordings) {
		_, path, err := s.Get(meta.ID)
		if err != nil {
			continue
		}
		found := searchCast(path, query, matchesPerRecord)
		for _, match := range found {
			match.Recording = meta
			out = append(out, match)
			if len(out) >= limit {
				return out
			}
		}
	}
	return out
}

// searchCast reads an asciicast file and returns up to max matching lines.
func searchCast(path, query string, max int) []Match {
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 4<<20)
	var lines lineBuilder
	matches := []Match{}
	first := true
	for scanner.Scan() {
		if first {
			first = false
			continue
		}
		var event []json.RawMessage
		if json.Unmarshal(scanner.Bytes(), &event) != nil || len(event) != 3 {
			continue
		}
		var at float64
		var kind, data string
		if json.Unmarshal(event[0], &at) != nil || json.Unmarshal(event[1], &kind) != nil || kind != "o" || json.Unmarshal(event[2], &data) != nil {
			continue
		}
		for _, line := range lines.feed(data) {
			if strings.Contains(strings.ToLower(line), query) {
				matches = append(matches, Match{At: at, Line: shorten(line)})
				if len(matches) >= max {
					return matches
				}
			}
		}
	}
	if line := lines.flush(); line != "" && strings.Contains(strings.ToLower(line), query) {
		matches = append(matches, Match{Line: shorten(line)})
	}
	return matches
}

func shorten(line string) string {
	line = strings.TrimSpace(line)
	if len(line) <= maxSearchLineShown {
		return line
	}
	cut := maxSearchLineShown
	for cut > 0 && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return line[:cut] + "…"
}

// lineBuilder turns terminal output into the lines a person saw: escape
// sequences dropped, backspace and carriage return applied, split at
// newlines. Escape sequences may span chunks.
type lineBuilder struct {
	line    []rune
	state   int // 0 text, 1 after ESC, 2 CSI, 3 OSC, 4 ESC inside OSC
	pending bool
}

func (b *lineBuilder) feed(data string) []string {
	done := []string{}
	for _, char := range data {
		switch b.state {
		case 1:
			switch char {
			case '[':
				b.state = 2
			case ']':
				b.state = 3
			default:
				b.state = 0
			}
			continue
		case 2:
			if char >= 0x40 && char <= 0x7e {
				b.state = 0
			}
			continue
		case 3:
			if char == 0x07 {
				b.state = 0
			} else if char == 0x1b {
				b.state = 4
			}
			continue
		case 4:
			b.state = 0
			continue
		}
		if b.pending && char != '\n' {
			// A lone carriage return: what follows overwrites the line.
			b.line = b.line[:0]
		}
		b.pending = false
		switch {
		case char == 0x1b:
			b.state = 1
		case char == '\r':
			b.pending = true
		case char == '\n':
			done = append(done, string(b.line))
			b.line = b.line[:0]
		case char == '\b' || char == 0x7f:
			if len(b.line) > 0 {
				b.line = b.line[:len(b.line)-1]
			}
		case char == '\t':
			b.line = append(b.line, ' ')
		case char < 0x20:
		default:
			if len(b.line) < maxSearchLine {
				b.line = append(b.line, char)
			}
		}
	}
	return done
}

func (b *lineBuilder) flush() string {
	line := string(b.line)
	b.line = b.line[:0]
	return line
}
