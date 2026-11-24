package hoststorage

import (
	"errors"
	"path"
	"sort"
	"strconv"
	"strings"
)

// Directory disk usage analyzer (similar to ncdu): parses `du -k -x --max-depth=1`
// output into sorted, percentage-annotated entries so operators can immediately
// spot what is filling up a disk.

type DiskUsageEntry struct {
	Path    string  `json:"path"`
	Bytes   int64   `json:"bytes"`
	Percent float64 `json:"percent"`
}

type DiskUsageReport struct {
	RootPath   string           `json:"rootPath"`
	TotalBytes int64            `json:"totalBytes"`
	Entries    []DiskUsageEntry `json:"entries"`
}

// ValidateUsageRoot ensures the target path is an absolute, shell-safe directory.
func ValidateUsageRoot(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		p = "/"
	}
	if strings.ContainsAny(p, "\r\n;&|`$<>'\"") {
		return "", errors.New("invalid characters in path")
	}
	cleaned := path.Clean(p)
	if !strings.HasPrefix(cleaned, "/") {
		return "", errors.New("path must be absolute")
	}
	return cleaned, nil
}

// BuildDiskUsageCommand returns a bounded, read-only `du` command for Linux hosts.
func BuildDiskUsageCommand(root string) (string, error) {
	cleaned, err := ValidateUsageRoot(root)
	if err != nil {
		return "", err
	}
	return "du -k -x --max-depth=1 '" + cleaned + "' 2>/dev/null | sort -rn | head -n 60", nil
}

// ParseDiskUsageOutput parses `du -k` lines ("<kb>\t<path>") into a DiskUsageReport.
func ParseDiskUsageOutput(root, output string, limit int) DiskUsageReport {
	if limit <= 0 || limit > 100 {
		limit = 30
	}
	cleaned := path.Clean(strings.TrimSpace(root))
	if cleaned == "" {
		cleaned = "/"
	}
	var totalBytes int64
	entries := []DiskUsageEntry{}
	for _, line := range strings.Split(output, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		kb, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil || kb < 0 {
			continue
		}
		entryPath := strings.TrimSpace(strings.TrimPrefix(line, fields[0]))
		b := kb * 1024
		if path.Clean(entryPath) == cleaned {
			totalBytes = b
			continue
		}
		entries = append(entries, DiskUsageEntry{Path: entryPath, Bytes: b})
	}
	if totalBytes == 0 {
		for _, e := range entries {
			totalBytes += e.Bytes
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Bytes > entries[j].Bytes })
	if len(entries) > limit {
		entries = entries[:limit]
	}
	if totalBytes > 0 {
		for i := range entries {
			entries[i].Percent = float64(int(float64(entries[i].Bytes)*1000/float64(totalBytes)+0.5)) / 10
		}
	}
	return DiskUsageReport{
		RootPath:   cleaned,
		TotalBytes: totalBytes,
		Entries:    entries,
	}
}
