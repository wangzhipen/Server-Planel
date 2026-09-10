package runtimecontract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestScanV8OnlyRuntimeExcludesTestsAndMigrationFixtures(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"cmd/panel/main.go", "internal/migration/upgrade.go", "internal/runtimecontract/old_test.go", "frontend/src/app.test.tsx"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755); err != nil {
			t.Fatal(err)
		}
		content := `const route = "/api/v7/example"\n`
		if err := os.WriteFile(filepath.Join(root, path), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	report, err := ScanV8OnlyRuntime(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Findings) != 1 || report.Findings[0].Path != "cmd/panel/main.go" {
		t.Fatalf("unexpected findings: %+v", report.Findings)
	}
}

func TestFormatV8OnlyReport(t *testing.T) {
	report := V8OnlyReport{Findings: []V8OnlyFinding{{Path: "internal/web/routes.go", Line: 10, Marker: MarkerAPIV4}}}
	if output := FormatV8OnlyReport(report); !strings.Contains(output, "internal/web/routes.go:10") || !strings.Contains(output, string(MarkerAPIV4)) {
		t.Fatalf("unexpected report: %s", output)
	}
	if output := FormatV8OnlyReport(V8OnlyReport{}); output != "v8-only gate: PASS" {
		t.Fatalf("unexpected pass output: %s", output)
	}
}

func TestScanV8OnlyRuntimeCoversContractAndGeneratedRoots(t *testing.T) {
	root := t.TempDir()
	for _, path := range []string{"contracts/software.yaml", "deploy/http/server-panel.env.template", "web/static/generated/v8-api.js"} {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(root, path)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, path), []byte(`const retired = "/api/v7/example"`), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	report, err := ScanV8OnlyRuntime(root)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, finding := range report.Findings {
		seen[finding.Path] = true
	}
	if !seen["contracts/software.yaml"] || !seen["deploy/http/server-panel.env.template"] || !seen["web/static/generated/v8-api.js"] {
		t.Fatalf("contract roots were not scanned: %+v", report.Findings)
	}
}

func TestScanV8OnlyRuntimeRejectsLegacyAgentDeploymentDependencies(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "cmd", "panel", "main.go")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`const legacy = "wss://panel.example:8444/ws/agent agent-runtime.py old tunnel python agent old enrollment"`), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := ScanV8OnlyRuntime(root)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[V8OnlyMarker]bool{}
	for _, finding := range report.Findings {
		seen[finding.Marker] = true
	}
	for _, marker := range []V8OnlyMarker{MarkerLegacyAgentPath, MarkerLegacyPort8444, MarkerLegacyAgentRuntime, MarkerLegacyPythonAgent, MarkerLegacyEnrollment, MarkerLegacyTunnel} {
		if !seen[marker] {
			t.Fatalf("legacy deployment marker %q was not reported: %+v", marker, report.Findings)
		}
	}
}

func TestScanV8OnlyRuntimeAllowsLegacyDeploymentEvidenceOutsideRuntimeRoots(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "migration", "legacy-agent.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`legacy Python Agent used :8444 and /ws/agent`), 0o600); err != nil {
		t.Fatal(err)
	}
	report, err := ScanV8OnlyRuntime(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(report.Findings) != 0 {
		t.Fatalf("migration evidence leaked into runtime scan: %+v", report.Findings)
	}
}
