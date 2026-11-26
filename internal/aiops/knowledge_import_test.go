package aiops

import (
	"strings"
	"testing"
)

func TestParseMarkdownSectionsRespectsCodeFences(t *testing.T) {
	doc := `# Production Runbook

Overview of the cluster.

## Nginx 502 Recovery
Check php-fpm socket and reload:
` + "```bash\n## this is a bash comment, not a heading\nsystemctl restart php-fpm\n```" + `

## Redis OOM Handling
Inspect memory fragmentation and eviction policy.
`
	sections := ParseMarkdownSections("Prod SOP", doc)
	if len(sections) != 3 {
		t.Fatalf("expected 3 sections (intro + 2 headings), got %d: %+v", len(sections), sections)
	}
	if sections[1].Heading != "Nginx 502 Recovery" {
		t.Fatalf("unexpected second heading: %q", sections[1].Heading)
	}
	if !strings.Contains(sections[1].Body, "## this is a bash comment") {
		t.Fatalf("code fence comment should stay in section body: %q", sections[1].Body)
	}
	if sections[2].Heading != "Redis OOM Handling" {
		t.Fatalf("unexpected third heading: %q", sections[2].Heading)
	}
}

func TestImportMarkdownStoresConfirmedAndSkipsSensitive(t *testing.T) {
	store := NewKnowledgeStore()
	doc := `## Safe Restart Procedure
Run systemctl reload nginx and verify HTTP 200 on localhost.

## Leaked Credential Section
-----BEGIN RSA PRIVATE KEY-----
MIIEowIBAAKCAQEA1234567890
-----END RSA PRIVATE KEY-----
`
	added, skipped, err := store.ImportMarkdown("Ops Manual", doc)
	if err != nil {
		t.Fatalf("ImportMarkdown failed: %v", err)
	}
	if len(added) != 1 || skipped != 1 {
		t.Fatalf("expected 1 added and 1 skipped, got added=%d skipped=%d", len(added), skipped)
	}
	if !added[0].Confirmed {
		t.Fatalf("imported SOP entries must be confirmed")
	}
	if !strings.Contains(added[0].Problem, "[SOP] Ops Manual · Safe Restart Procedure") {
		t.Fatalf("unexpected problem label: %q", added[0].Problem)
	}
}

func TestImportMarkdownRejectsEmptyOrOversized(t *testing.T) {
	store := NewKnowledgeStore()
	if _, _, err := store.ImportMarkdown("Empty", "   "); err == nil {
		t.Fatal("expected error for empty content")
	}
	huge := strings.Repeat("a", maxKnowledgeImportBytes+1)
	if _, _, err := store.ImportMarkdown("Huge", huge); err == nil {
		t.Fatal("expected error for oversized content")
	}
}
