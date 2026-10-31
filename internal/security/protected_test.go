package security

import "testing"

func TestNetworksOverlap(t *testing.T) {
	for _, item := range []struct {
		a, b string
		want bool
	}{
		{"1.2.3.0/24", "1.2.3.4", true},
		{"1.2.3.4", "1.2.3.0/24", true},
		{"1.2.3.4", "1.2.3.4", true},
		{"1.2.3.4", "1.2.3.5", false},
		{"10.0.0.0/8", "10.1.0.0/16", true},
		{"2001:db8::/32", "2001:db8::1", true},
		{"2001:db8::/32", "1.2.3.4", false},
		{"not an address", "1.2.3.4", false},
	} {
		if got := networksOverlap(item.a, item.b); got != item.want {
			t.Errorf("%s %s: got %v", item.a, item.b, got)
		}
	}
}
