package portmap

import "testing"

// An address as a tunnel "domain" would capture the panel's own address.
func TestNormalizeDomainsRefusesAddresses(t *testing.T) {
	for _, bad := range []string{"113.44.208.126", "10.0.0.1", "app.localhost"} {
		if _, err := normalizeDomains([]string{bad}); err == nil {
			t.Fatalf("%s accepted", bad)
		}
	}
	got, err := normalizeDomains([]string{"Nas.Example.com."})
	if err != nil || len(got) != 1 || got[0] != "nas.example.com" {
		t.Fatalf("%v %v", got, err)
	}
}
