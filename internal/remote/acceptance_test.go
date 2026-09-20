package remote

import "testing"

func TestNewAcceptancePasswordConnectionRejectsNonIPAndMissingSecret(t *testing.T) {
	if _, err := NewAcceptancePasswordConnection("example.invalid", 22, "root", "root"); err == nil {
		t.Fatal("non-IP acceptance target unexpectedly accepted")
	}
	if _, err := NewAcceptancePasswordConnection("192.168.64.125", 22, "root", ""); err == nil {
		t.Fatal("missing acceptance password unexpectedly accepted")
	}
}
