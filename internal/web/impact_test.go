package web

import "testing"

func TestProbeHostReadsEveryTargetShape(t *testing.T) {
	for target, want := range map[string]string{
		"https://shop.example.com/health": "shop.example.com",
		"http://10.0.0.5:8080":            "10.0.0.5",
		"10.0.0.5:22":                     "10.0.0.5",
		"example.com":                     "example.com",
		"example.com/path":                "example.com",
	} {
		if got := probeHost(target); got != want {
			t.Errorf("probeHost(%q) = %q, want %q", target, got, want)
		}
	}
}
