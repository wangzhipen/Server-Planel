// Package manual carries the user manual inside the panel, so the assistant
// can search it and link to a section (plan A9). The chapters are the
// Markdown files next to this one; a section starts at a heading that ends
// with {#anchor}.
package manual

import (
	"embed"
	"regexp"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

//go:embed *.md
var files embed.FS

// Section is one part of a chapter, from its heading to the next.
type Section struct {
	Chapter string `json:"chapter"`
	Anchor  string `json:"anchor"`
	Title   string `json:"title"`
	Body    string `json:"body"`
}

var heading = regexp.MustCompile(`^(#{1,4})\s+(.+?)\s*\{#([a-z0-9-]+)\}\s*$`)

// Sections lists every anchored section of every chapter.
func Sections() []Section {
	entries, err := files.ReadDir(".")
	if err != nil {
		return nil
	}
	var sections []Section
	for _, entry := range entries {
		name := entry.Name()
		if !strings.HasSuffix(name, ".md") || strings.EqualFold(name, "README.md") {
			continue
		}
		data, err := files.ReadFile(name)
		if err != nil {
			continue
		}
		sections = append(sections, split(strings.TrimSuffix(name, ".md"), string(data))...)
	}
	return sections
}

func split(chapter, text string) []Section {
	var sections []Section
	var current *Section
	var body strings.Builder
	flush := func() {
		if current != nil {
			current.Body = strings.TrimSpace(body.String())
			sections = append(sections, *current)
		}
		body.Reset()
	}
	for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		if match := heading.FindStringSubmatch(line); match != nil {
			flush()
			current = &Section{Chapter: chapter, Anchor: match[3], Title: strings.TrimSpace(match[2])}
			continue
		}
		if current != nil {
			body.WriteString(line)
			body.WriteByte('\n')
		}
	}
	flush()
	return sections
}

// Search returns up to limit sections that best match the query, best first.
func Search(query string, limit int) []Section {
	terms := searchTerms(query)
	if len(terms) == 0 || limit <= 0 {
		return nil
	}
	type scored struct {
		section Section
		score   int
	}
	var hits []scored
	for _, section := range Sections() {
		title, body := strings.ToLower(section.Title), strings.ToLower(section.Body)
		score := 0
		for _, term := range terms {
			if strings.Contains(title, term) {
				score += 5 * utf8.RuneCountInString(term)
			}
			score += min(strings.Count(body, term), 5) * utf8.RuneCountInString(term)
		}
		if score > 0 {
			hits = append(hits, scored{section, score})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].score > hits[j].score })
	out := make([]Section, 0, limit)
	for _, hit := range hits {
		if len(out) == limit {
			break
		}
		out = append(out, hit.section)
	}
	return out
}

// stopTerms are words that say nothing about which section is meant.
var stopTerms = map[string]bool{"怎么": true, "如何": true, "怎样": true, "什么": true, "可以": true, "一个": true, "这个": true, "哪里": true, "the": true, "how": true, "to": true, "a": true, "an": true, "do": true, "i": true, "in": true, "of": true, "what": true, "is": true, "can": true}

// searchTerms splits a query into words; Chinese runs become overlapping
// two-character pieces, which match without a word list.
func searchTerms(query string) []string {
	seen := map[string]bool{}
	var terms []string
	add := func(term string) {
		term = strings.ToLower(strings.TrimSpace(term))
		if term == "" || stopTerms[term] || seen[term] {
			return
		}
		seen[term] = true
		terms = append(terms, term)
	}
	for _, word := range strings.FieldsFunc(query, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '-' && r != '_' }) {
		var han, other []rune
		flushOther := func() {
			if len(other) > 1 {
				add(string(other))
			}
			other = other[:0]
		}
		flushHan := func() {
			if len(han) == 1 {
				add(string(han))
			}
			for i := 0; i+1 < len(han); i++ {
				add(string(han[i : i+2]))
			}
			han = han[:0]
		}
		for _, r := range word {
			if unicode.Is(unicode.Han, r) {
				flushOther()
				han = append(han, r)
			} else {
				flushHan()
				other = append(other, r)
			}
		}
		flushHan()
		flushOther()
	}
	return terms
}
