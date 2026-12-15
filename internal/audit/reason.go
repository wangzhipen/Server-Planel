package audit

import "strings"

// Reason turns an error text into the short "why" an audit message or a page
// can carry: the first non-empty line, secrets hidden, at most max runes.
func Reason(text string, max int) string {
	text = strings.TrimSpace(text)
	for _, line := range strings.Split(text, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			text = line
			break
		}
	}
	text = Redact(text)
	if runes := []rune(text); max > 0 && len(runes) > max {
		text = string(runes[:max]) + "…"
	}
	return text
}
