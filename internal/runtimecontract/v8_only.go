package runtimecontract

import (
	"bufio"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// V8OnlyMarker is a source marker which is forbidden in the active runtime.
// Version names in module paths and historical documentation are deliberately
// not included: the gate checks transport and compatibility symbols only.
type V8OnlyMarker string

const (
	MarkerAPIV4         V8OnlyMarker = "/api/v4"
	MarkerAPIV6         V8OnlyMarker = "/api/v6"
	MarkerAPIV7         V8OnlyMarker = "/api/v7"
	MarkerLegacyBridge  V8OnlyMarker = "LegacyBridge"
	MarkerLegacyAdapter V8OnlyMarker = "LegacyAdapter"
	MarkerOldClient     V8OnlyMarker = "OldClient"
	MarkerOldWebSocket  V8OnlyMarker = "OldWebSocket"
	MarkerOldAgentProto V8OnlyMarker = "OldAgentProtocol"
	// These deployment markers are forbidden in shippable runtime roots. The
	// historical Python Agent and its 8444 endpoint remain valid only in
	// migration/history evidence, which is excluded from the runtime scan.
	MarkerLegacyAgentPath    V8OnlyMarker = "/ws/agent"
	MarkerLegacyPort8444     V8OnlyMarker = "8444"
	MarkerLegacyAgentRuntime V8OnlyMarker = "agent-runtime.py"
	MarkerLegacyPythonAgent  V8OnlyMarker = "python agent"
	MarkerLegacyEnrollment   V8OnlyMarker = "old enrollment"
	MarkerLegacyTunnel       V8OnlyMarker = "old tunnel"
)

var v8OnlyMarkers = []V8OnlyMarker{
	MarkerAPIV4,
	MarkerAPIV6,
	MarkerAPIV7,
	MarkerLegacyBridge,
	MarkerLegacyAdapter,
	MarkerOldClient,
	MarkerOldWebSocket,
	MarkerOldAgentProto,
	MarkerLegacyAgentPath,
	MarkerLegacyPort8444,
	MarkerLegacyAgentRuntime,
	MarkerLegacyPythonAgent,
	MarkerLegacyEnrollment,
	MarkerLegacyTunnel,
}

// DeprecatedTransportPrefixes is the single allowlisted retirement boundary
// used by the V8 server. Keeping these values in the gate package prevents a
// second runtime implementation from reintroducing retired transports.
func DeprecatedTransportPrefixes() []string {
	return []string{
		"/api/v4", "/api/v6", "/api/v7", "/api/transfers", "/api/users", "/api/runtime",
		"/ws/agent", "/ws/v4", "/ws/v6", "/ws/v7", "/ws/legacy", "/agent/v4", "/agent/v6", "/agent/v7", "/legacy", "/api/legacy",
	}
}

// V8OnlyRoots are the source and deployment roots that can participate in the
// running V8 release. Build archives, migration fixtures and tests are
// intentionally outside this set so a release gate cannot mistake history for
// a runtime dependency.
var V8OnlyRoots = []string{"cmd", "contracts", "internal", "deploy", "frontend/src", "frontend/api", "web/static/generated", "web/static/react"}

type V8OnlyFinding struct {
	Path   string       `json:"path"`
	Line   int          `json:"line"`
	Marker V8OnlyMarker `json:"marker"`
}

type V8OnlyReport struct {
	Findings []V8OnlyFinding `json:"findings"`
}

func (r V8OnlyReport) OK() bool { return len(r.Findings) == 0 }

// ScanV8OnlyRuntime scans only current runtime roots. It ignores comments and
// test/fixture files, while still reporting a marker in a handler or route
// registration. The returned paths are stable and sorted for CI output.
func ScanV8OnlyRuntime(root string) (V8OnlyReport, error) {
	var report V8OnlyReport
	// Walk the repository once and skip directories that cannot contain a
	// configured runtime root. The previous per-root walks revisited nested
	// paths and made the V8-only gate increasingly expensive as assets grew.
	targets := make([]string, 0, len(V8OnlyRoots))
	for _, relativeRoot := range V8OnlyRoots {
		targets = append(targets, filepath.ToSlash(filepath.Clean(relativeRoot)))
	}
	err := filepath.WalkDir(root, func(filePath string, entry fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		relative, relErr := filepath.Rel(root, filePath)
		if relErr != nil {
			return relErr
		}
		relative = filepath.ToSlash(relative)
		if relative == "." {
			return nil
		}
		if entry.IsDir() {
			if isV8OnlyExcludedDir(filePath, root) {
				return filepath.SkipDir
			}
			if !runtimePathPrefix(relative, targets) {
				return filepath.SkipDir
			}
			return nil
		}
		if !runtimePath(relative, targets) || isV8OnlyExcludedFile(filePath) {
			return nil
		}
		return scanV8OnlyFile(filePath, root, &report)
	})
	if err != nil {
		return report, err
	}
	sort.Slice(report.Findings, func(i, j int) bool {
		if report.Findings[i].Path != report.Findings[j].Path {
			return report.Findings[i].Path < report.Findings[j].Path
		}
		if report.Findings[i].Line != report.Findings[j].Line {
			return report.Findings[i].Line < report.Findings[j].Line
		}
		return report.Findings[i].Marker < report.Findings[j].Marker
	})
	return report, nil
}

func runtimePath(path string, targets []string) bool {
	for _, target := range targets {
		if path == target || strings.HasPrefix(path, target+"/") {
			return true
		}
	}
	return false
}

func runtimePathPrefix(path string, targets []string) bool {
	for _, target := range targets {
		if target == path || strings.HasPrefix(target, path+"/") || strings.HasPrefix(path, target+"/") {
			return true
		}
	}
	return false
}

func scanV8OnlyFile(path, root string, report *V8OnlyReport) error {
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return err
	}
	relative = filepath.ToSlash(relative)
	scanner := bufio.NewScanner(file)
	// Generated bundles can contain long lines. Keep scanning bounded but large
	// enough for minified React output and report a useful error on pathological
	// files instead of silently skipping them.
	scanner.Buffer(make([]byte, 32*1024), 8*1024*1024)
	for lineNumber := 1; scanner.Scan(); lineNumber++ {
		line := strings.TrimSpace(scanner.Text())
		if isSourceComment(line) {
			continue
		}
		lowerLine := strings.ToLower(line)
		for _, marker := range v8OnlyMarkers {
			if strings.Contains(lowerLine, strings.ToLower(string(marker))) {
				report.Findings = append(report.Findings, V8OnlyFinding{Path: relative, Line: lineNumber, Marker: marker})
			}
		}
	}
	return scanner.Err()
}

func isSourceComment(line string) bool {
	return strings.HasPrefix(line, "//") || strings.HasPrefix(line, "/*") || strings.HasPrefix(line, "*") || strings.HasPrefix(line, "<!--")
}

func isV8OnlyExcludedDir(path, root string) bool {
	relative, err := filepath.Rel(root, path)
	if err != nil {
		return false
	}
	for _, part := range strings.Split(filepath.ToSlash(relative), "/") {
		switch strings.ToLower(part) {
		case "migration", "migrations", "fixtures", "fixture", "history", "vendor", "node_modules":
			return true
		}
	}
	return false
}

func isV8OnlyExcludedFile(path string) bool {
	base := strings.ToLower(filepath.Base(path))
	// The gate must declare its own forbidden markers. Keep that declaration
	// outside the scanned runtime set without allowing any other compatibility
	// implementation to hide behind the same exception.
	if base == "v8_only.go" {
		return true
	}
	return strings.HasSuffix(base, "_test.go") || strings.HasSuffix(base, ".test.ts") || strings.HasSuffix(base, ".test.tsx") || strings.HasSuffix(base, ".test.js") || strings.HasSuffix(base, ".test.jsx") || strings.HasSuffix(base, ".map")
}

func FormatV8OnlyReport(report V8OnlyReport) string {
	if report.OK() {
		return "v8-only gate: PASS"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "v8-only gate: FAIL (%d finding(s))", len(report.Findings))
	for _, finding := range report.Findings {
		fmt.Fprintf(&b, "\n- %s:%d contains %s", finding.Path, finding.Line, finding.Marker)
	}
	return b.String()
}
