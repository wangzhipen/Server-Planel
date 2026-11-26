package aiops

import (
	"errors"
	"strings"
	"unicode/utf8"
)

const (
	maxKnowledgeImportBytes  = 512 * 1024
	maxKnowledgeImportChunks = 30
	maxKnowledgeProblemBytes = 1900
	maxKnowledgeBodyBytes    = 11000
)

// MarkdownSection is one heading-delimited chunk parsed from a team SOP or
// architecture document before it is stored in KnowledgeStore.
type MarkdownSection struct {
	Heading string
	Body    string
}

// ParseMarkdownSections splits a Markdown/plain-text ops document into logical
// sections by "## " headings (falling back to "### " or a single whole-doc
// section). Fenced code blocks are respected so shell comments like "## note"
// inside ```bash blocks do not split a section.
func ParseMarkdownSections(title, content string) []MarkdownSection {
	normalized := strings.ReplaceAll(content, "\r\n", "\n")
	normalized = strings.ReplaceAll(normalized, "\r", "\n")
	normalized = strings.TrimSpace(normalized)
	if normalized == "" {
		return nil
	}

	lines := strings.Split(normalized, "\n")
	docTitle := strings.TrimSpace(title)
	if docTitle == "" {
		for _, line := range lines {
			trimmed := strings.TrimSpace(line)
			if strings.HasPrefix(trimmed, "# ") {
				docTitle = strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
				break
			}
		}
	}
	if docTitle == "" {
		docTitle = "Team SOP"
	}

	sections := splitMarkdownByPrefix(lines, "## ", docTitle)
	if len(sections) <= 1 {
		h3 := splitMarkdownByPrefix(lines, "### ", docTitle)
		if len(h3) > len(sections) {
			sections = h3
		}
	}
	if len(sections) == 0 {
		sections = []MarkdownSection{{Heading: docTitle, Body: normalized}}
	}

	out := make([]MarkdownSection, 0, len(sections))
	for _, sec := range sections {
		body := strings.TrimSpace(sec.Body)
		if body == "" {
			continue
		}
		heading := strings.TrimSpace(sec.Heading)
		if heading == "" {
			heading = docTitle
		}
		out = append(out, MarkdownSection{
			Heading: truncateUTF8(heading, 300),
			Body:    truncateUTF8(body, maxKnowledgeBodyBytes),
		})
		if len(out) >= maxKnowledgeImportChunks {
			break
		}
	}
	return out
}

func splitMarkdownByPrefix(lines []string, prefix, fallbackHeading string) []MarkdownSection {
	var sections []MarkdownSection
	var currentHeading string
	var currentLines []string
	inFence := false

	flush := func() {
		body := strings.TrimSpace(strings.Join(currentLines, "\n"))
		if body == "" {
			return
		}
		heading := currentHeading
		if heading == "" {
			heading = fallbackHeading
		}
		sections = append(sections, MarkdownSection{Heading: heading, Body: body})
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
		}
		if !inFence && strings.HasPrefix(trimmed, prefix) {
			flush()
			currentHeading = strings.TrimSpace(strings.TrimPrefix(trimmed, prefix))
			currentLines = nil
			continue
		}
		// Skip duplicate top-level "# Title" line at the very start of the intro.
		if !inFence && currentHeading == "" && len(currentLines) == 0 && strings.HasPrefix(trimmed, "# ") {
			continue
		}
		currentLines = append(currentLines, line)
	}
	flush()
	return sections
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return strings.TrimSpace(s[:cut])
}

// ImportMarkdown splits a team SOP / architecture Markdown document into
// confirmed knowledge entries. Chunks rejected by sensitivity checks are
// skipped and counted rather than aborting the whole import.
func (s *KnowledgeStore) ImportMarkdown(title, content string) ([]KnowledgeEntry, int, error) {
	if s == nil {
		return nil, 0, ErrKnowledgeInvalid
	}
	if len(content) == 0 || len(content) > maxKnowledgeImportBytes {
		return nil, 0, ErrKnowledgeInvalid
	}
	sections := ParseMarkdownSections(title, content)
	if len(sections) == 0 {
		return nil, 0, ErrKnowledgeInvalid
	}

	docTitle := strings.TrimSpace(title)
	if docTitle == "" {
		docTitle = sections[0].Heading
	}

	added := make([]KnowledgeEntry, 0, len(sections))
	skipped := 0
	for _, sec := range sections {
		problem := "[SOP] " + docTitle
		if sec.Heading != "" && sec.Heading != docTitle {
			problem += " · " + sec.Heading
		}
		problem = truncateUTF8(problem, maxKnowledgeProblemBytes)
		item, err := s.AddConfirmed(problem, sec.Body, "Imported team SOP / architecture document")
		if err != nil {
			if errors.Is(err, ErrKnowledgeInvalid) {
				skipped++
				continue
			}
			return added, skipped, err
		}
		added = append(added, item)
	}
	return added, skipped, nil
}
