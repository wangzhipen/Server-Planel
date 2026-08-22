package web

import "testing"

func TestExtractSHA256FromAgentAndSSHOutput(t *testing.T) {
	digest := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	if got := extractSHA256("backup created sha256=" + digest); got != digest {
		t.Fatalf("agent digest=%q", got)
	}
	if got := extractSHA256(digest + "  /opt/server-panel/acceptance/v7/v7_accept_db.sql"); got != digest {
		t.Fatalf("ssh digest=%q", got)
	}
	if got := extractSHA256("not-a-digest"); got != "" {
		t.Fatalf("invalid digest=%q", got)
	}
}
