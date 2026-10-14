package web

import "testing"

func TestAgentVersionCompatibleAcceptsReleaseBuilds(t *testing.T) {
	for _, version := range []string{"v1.1.0-37665ce-r73", "v1.1.0-e506aed-r76+0123456789", "7.0.1", "v7.2.0"} {
		if !agentVersionCompatible(version) {
			t.Fatalf("%s reported incompatible", version)
		}
	}
	for _, version := range []string{"6.9.0", "v1.1.0", "development"} {
		if agentVersionCompatible(version) {
			t.Fatalf("%s reported compatible", version)
		}
	}
}
