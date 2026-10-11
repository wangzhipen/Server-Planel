package dockerbroker

import "testing"

func TestDockerResourceIntegerAcceptsOldInspectExponentWithoutWeakeningBudget(t *testing.T) {
	for raw, expected := range map[string]int64{"100000000": 100000000, "1e+08": 100000000, "6.7108864e+07": 67108864, "0": 0} {
		value, err := parseDockerResourceInteger(raw)
		if err != nil || value != expected {
			t.Fatalf("resource %q: %d %v, want %d", raw, value, err, expected)
		}
	}
	for _, raw := range []string{"-1", "NaN", "+Inf", "1.5", "1.0000000000000000001", "1e99999", "invalid", "9.223372036854775808e18"} {
		if _, err := parseDockerResourceInteger(raw); err == nil {
			t.Fatalf("unsafe or unknown commitment accepted: %q", raw)
		}
	}
}
