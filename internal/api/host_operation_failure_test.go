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
}
