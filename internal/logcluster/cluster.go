// Package logcluster groups log lines that differ only in their variable
// parts (numbers, addresses, ids, paths, quoted values) so a thousand error
// lines read as the handful of distinct problems behind them.
package logcluster

import (
	"regexp"
	"sort"
	"strings"
)

// Cluster is one distinct message and how often it occurred.
type Cluster struct {
	Pattern string `json:"pattern"`
	Count   int    `json:"count"`
	Sample  string `json:"sample"`
	First   string `json:"first,omitempty"` // timestamp prefix of the first line, when the line had one
	Last    string `json:"last,omitempty"`
}

var (
	timestamp = regexp.MustCompile(`^(\d{4}-\d{2}-\d{2}[T ]\d{2}:\d{2}:\d{2}(?:[.,]\d+)?(?:Z|[+-]\d{2}:?\d{2})?|[A-Z][a-z]{2} +\d{1,2} \d{2}:\d{2}:\d{2})\s+`)
	pid       = regexp.MustCompile(`\[\d+\]`)
	rules     = []struct {
		pattern *regexp.Regexp
		with    string
	}{
		{regexp.MustCompile(`"[^"]*"|'[^']*'`), `"*"`},
		{regexp.MustCompile(`\b[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}\b`), "<uuid>"},
		{regexp.MustCompile(`\b(?:\d{1,3}\.){3}\d{1,3}(?::\d+)?\b`), "<ip>"},
		{regexp.MustCompile(`\b(?:[0-9a-fA-F]{1,4}:){3,7}[0-9a-fA-F]{1,4}\b`), "<ip>"},
		{regexp.MustCompile(`\b0x[0-9a-fA-F]+\b|\b[0-9a-fA-F]{12,}\b`), "<hex>"},
		{regexp.MustCompile(`(?:/[\w.@-]+){2,}`), "<path>"},
		{regexp.MustCompile(`\b\d+(?:\.\d+)?(?:ms|s|m|h|KB|MB|GB|kB|B|%)?\b`), "<n>"},
	}
	spaces = regexp.MustCompile(`\s+`)
)

// Pattern is the line with its timestamp dropped and variable parts
// replaced by placeholders.
func Pattern(line string) string {
	line = timestamp.ReplaceAllString(strings.TrimSpace(line), "")
	line = pid.ReplaceAllString(line, "")
	for _, rule := range rules {
		line = rule.pattern.ReplaceAllString(line, rule.with)
	}
	line = strings.TrimSpace(spaces.ReplaceAllString(line, " "))
	if len(line) > 300 {
		line = line[:300]
	}
	return line
}

// Group clusters lines (oldest first), most frequent first, at most limit
// clusters.
func Group(lines []string, limit int) []Cluster {
	byPattern := map[string]*Cluster{}
	order := []string{}
	for _, line := range lines {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "-- ") {
			continue
		}
		key := Pattern(line)
		if key == "" {
			continue
		}
		stamp := ""
		if match := timestamp.FindStringSubmatch(line); match != nil {
			stamp = match[1]
		}
		cluster := byPattern[key]
		if cluster == nil {
			sample := line
			if len(sample) > 500 {
				sample = sample[:500]
			}
			cluster = &Cluster{Pattern: key, Sample: sample, First: stamp}
			byPattern[key] = cluster
			order = append(order, key)
		}
		cluster.Count++
		if stamp != "" {
			cluster.Last = stamp
		}
	}
	out := make([]Cluster, 0, len(order))
	for _, key := range order {
		out = append(out, *byPattern[key])
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].Count > out[j].Count })
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}
