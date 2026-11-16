package vmlab

import (
	"strings"
	"testing"
)

func TestEgressRulesBlockPrivateNetworksThenEverything(t *testing.T) {
	chain := egressChain("4b0d1b5e-8c1a-4d55-9a1e-2f0e8b7c6d5a")
	if len(chain) > 28 || !strings.HasPrefix(chain, "SPDRILL-") {
		t.Fatalf("chain name: %q", chain)
	}
	rules := egressRules(chain, EgressSpec{Mode: EgressInternet, Deny: []string{"113.44.208.126", "203.0.113.0/24"}})
	joined := []string{}
	for _, rule := range rules {
		joined = append(joined, strings.Join(rule, " "))
	}
	text := strings.Join(joined, "\n")
	for _, want := range []string{"-d 10.0.0.0/8 -j DROP", "-d 192.168.0.0/16 -j DROP", "-d 113.44.208.126/32 -j DROP", "-d 203.0.113.0/24 -j DROP"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
	if !strings.HasSuffix(text, "-j RETURN") {
		t.Fatalf("internet mode must end with RETURN:\n%s", text)
	}
	none := egressRules(chain, EgressSpec{Mode: EgressNone})
	if len(none) != 1 || strings.Join(none[0], " ") != "-A "+chain+" -j DROP" {
		t.Fatalf("none: %v", none)
	}
}

func TestEgressRequestValidation(t *testing.T) {
	id := "4b0d1b5e-8c1a-4d55-9a1e-2f0e8b7c6d5a"
	network := DefaultNetwork()
	good := ExecutorRequest{Operation: ExecutorSetEgress, InstanceID: id, Network: &network, Egress: &EgressSpec{Mode: EgressNone}}
	if err := good.Validate(); err != nil {
		t.Fatal(err)
	}
	for name, request := range map[string]ExecutorRequest{
		"no spec":         {Operation: ExecutorSetEgress, InstanceID: id, Network: &network},
		"bad mode":        {Operation: ExecutorSetEgress, InstanceID: id, Network: &network, Egress: &EgressSpec{Mode: "all"}},
		"bad deny":        {Operation: ExecutorSetEgress, InstanceID: id, Network: &network, Egress: &EgressSpec{Mode: EgressInternet, Deny: []string{"example.com"}}},
		"ipv6 deny":       {Operation: ExecutorSetEgress, InstanceID: id, Network: &network, Egress: &EgressSpec{Mode: EgressInternet, Deny: []string{"::1"}}},
		"no network":      {Operation: ExecutorSetEgress, InstanceID: id, Egress: &EgressSpec{Mode: EgressNone}},
		"spec on another": {Operation: ExecutorInspect, InstanceID: id, Egress: &EgressSpec{Mode: EgressNone}},
	} {
		if request.Validate() == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}
