package aitools

import "testing"

// Acceptance 2026-11-23 (bug 29): firewalld lists 65001/tcp while the call
// names 65001:tcp.
func TestPortListed(t *testing.T) {
	cases := []struct {
		output, name string
		want         bool
	}{
		{"public (active)\n  ports: 80/tcp 443/tcp 65001/tcp", "65001:tcp", true},
		{"ports: 80/tcp 165001/tcp", "65001:tcp", false},
		{"ports: 65001/udp", "65001:tcp", false},
		{"To Action From\n65001/tcp ALLOW Anywhere", "65001/tcp", true},
		{"ACCEPT tcp -- 0.0.0.0/0 0.0.0.0/0 tcp dpt:65001", "65001:tcp", true},
		{"ACCEPT tcp -- 0.0.0.0/0 0.0.0.0/0 tcp dpt:650011", "65001:tcp", false},
	}
	for _, c := range cases {
		if got := portListed(c.output, c.name); got != c.want {
			t.Errorf("portListed(%q, %q) = %v", c.output, c.name, got)
		}
	}
}
