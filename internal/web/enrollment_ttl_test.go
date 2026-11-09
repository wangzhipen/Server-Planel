package web

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestEnrollmentTTL(t *testing.T) {
	for body, want := range map[string]time.Duration{
		"":                    15 * time.Minute,
		"not json":            15 * time.Minute,
		`{"ttlMinutes":5}`:    15 * time.Minute,
		`{"ttlMinutes":180}`:  180 * time.Minute,
		`{"ttlMinutes":9999}`: 240 * time.Minute,
	} {
		request := httptest.NewRequest("POST", "/api/v8/agent/enrollment-token", strings.NewReader(body))
		if got := enrollmentTTL(request); got != want {
			t.Fatalf("%q: %v, want %v", body, got, want)
		}
	}
}
