package ai

import (
	"strings"
	"testing"
	"time"
)

func TestAIContextEnvelopeCarriesBoundedScopeAndEvidence(t *testing.T) {
	value := newAIContext("u1", "admin", "h1", "docker", strings.Repeat("x", 20000), time.Date(2026, 9, 16, 0, 0, 0, 0, time.UTC))
	encoded, err := encodeAIContext(value)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(encoded, `"currentPage":"docker"`) || !strings.Contains(encoded, `"hostId":"h1"`) || len(value.Evidence) != 12000 {
		t.Fatalf("unexpected context envelope: %s", encoded[:min(len(encoded), 180)])
	}
}
