package k8s

import "testing"

func TestValidQuantity(t *testing.T) {
	for _, value := range []string{"", "0", "1", "500m", "0.5", ".5", "100m", "256Mi", "1Gi", "2G", "1e3", "50"} {
		if !validQuantity(value) {
			t.Errorf("%q refused", value)
		}
	}
	for _, value := range []string{"-1", "1 Gi", "abc", "1Gb", "m", "1.2.3", "1x"} {
		if validQuantity(value) {
			t.Errorf("%q accepted", value)
		}
	}
}

func TestDefaultRequestIsATenthOfTheLimit(t *testing.T) {
	cases := map[string]string{tenthCPU("1"): "100m", tenthCPU("500m"): "50m", tenthCPU("50m"): "10m", tenthMemory("256Mi"): "25Mi", tenthMemory("1Gi"): "102Mi", tenthMemory("64Mi"): "16Mi"}
	for got, want := range cases {
		if got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
}
