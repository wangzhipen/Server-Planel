package k8s

import (
	"testing"
)

func TestParseTrivyReportCountsAndSortsBySeverity(t *testing.T) {
	raw := []byte(`2026-11-24T10:00:00Z INFO scanning
{
  "Results": [
    {
      "Target": "nginx:1.21 (debian 11)",
      "Vulnerabilities": [
        {"VulnerabilityID": "CVE-2023-0002", "PkgName": "zlib", "InstalledVersion": "1.2", "Severity": "MEDIUM", "Title": "medium bug"},
        {"VulnerabilityID": "CVE-2023-0001", "PkgName": "openssl", "InstalledVersion": "1.1.1k", "FixedVersion": "1.1.1w", "Severity": "CRITICAL", "Title": "critical tls bug"},
        {"VulnerabilityID": "CVE-2023-0003", "PkgName": "curl", "InstalledVersion": "7.74", "Severity": "HIGH", "Title": "high curl bug"}
      ]
    }
  ]
}`)
	parsed, err := ParseTrivyReport(raw)
	if err != nil {
		t.Fatalf("ParseTrivyReport: %v", err)
	}
	if parsed.Critical != 1 || parsed.High != 1 || parsed.Medium != 1 || parsed.Low != 0 {
		t.Fatalf("unexpected counts: %+v", parsed)
	}
	if len(parsed.Vulnerabilities) != 3 || parsed.Vulnerabilities[0].CVE != "CVE-2023-0001" {
		t.Fatalf("expected CRITICAL CVE first, got %+v", parsed.Vulnerabilities)
	}
}
