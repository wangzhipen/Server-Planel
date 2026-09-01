package monitoring

import "testing"

func TestValidateDirectAddressRejectsPublicTargets(t *testing.T) {
	for _, address := range []string{"8.8.8.8", "203.0.113.10", "public.example.com"} {
		if err := validateDirectAddress(address); err == nil {
			t.Fatalf("public address %q must be rejected", address)
		}
	}
	for _, address := range []string{"192.168.64.125", "10.0.0.1", "fd00::1", "localhost"} {
		if err := validateDirectAddress(address); err != nil {
			t.Fatalf("private address %q must be accepted: %v", address, err)
		}
	}
}
