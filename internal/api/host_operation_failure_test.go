package api

import (
	"errors"
	"strings"
	"testing"
)

func TestHostOperationFailureCarriesTheReason(t *testing.T) {
	got := hostOperationFailure(errors.New("nginx is not installed;\n install it from Software first"))
	if got != "host operation failed: nginx is not installed; install it from Software first" {
		t.Fatalf("message = %q", got)
	}
	if got := hostOperationFailure(errors.New("mysql: password=abc rejected")); strings.Contains(got, "abc") {
		t.Fatalf("a credential reached the browser: %q", got)
	}
	if got := hostOperationFailure(errors.New(strings.Repeat("x", 2000))); len(got) > 340 {
		t.Fatalf("message length = %d", len(got))
	}
	if got := hostOperationFailure(errors.New("website config not found\n2026/12/05 16:35:04 operation failed: exit status 1")); got != "host operation failed: website config not found" {
		t.Fatalf("helper log tail kept: %q", got)
	}
	if got := hostOperationFailure(errors.New("2026/12/05 16:35:04 operation failed: exit status 2")); got != "host operation failed: operation failed: exit status 2" {
		t.Fatalf("bare exit status = %q", got)
	}
}
