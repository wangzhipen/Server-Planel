package contracts

import (
	"strings"
	"testing"
)

func TestHostContractIsEmbeddedAndHasStableHash(t *testing.T) {
	if len(HostYAML()) == 0 || len(Hash()) != 64 {
		t.Fatalf("embedded host contract is empty: hash=%q", Hash())
	}
	if !strings.Contains(string(HostYAML()), "/api/v8/hosts") {
		t.Fatal("embedded host contract does not advertise the V8 host route")
	}
}
