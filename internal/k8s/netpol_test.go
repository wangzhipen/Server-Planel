package k8s

import (
	"testing"
)

func TestBuildNetworkPolicyPresets(t *testing.T) {
	for _, tc := range []struct {
		name  string
		input NetPolInput
		valid bool
	}{
		{"deny", NetPolInput{Namespace: "prod", Preset: NetPolDefaultDenyIngress}, true},
		{"same-ns", NetPolInput{Namespace: "prod", Preset: NetPolAllowSameNamespace, Ports: []int{8080}}, true},
		{"ingress", NetPolInput{Namespace: "prod", Preset: NetPolAllowIngressController}, true},
		{"allow-ns", NetPolInput{Namespace: "prod", Preset: NetPolAllowNamespaces, AllowedNamespaces: []string{"frontend", "monitoring"}}, true},
		{"allow-ns-empty", NetPolInput{Namespace: "prod", Preset: NetPolAllowNamespaces}, false},
		{"bad-port", NetPolInput{Namespace: "prod", Preset: NetPolAllowSameNamespace, Ports: []int{99999}}, false},
		{"bad-preset", NetPolInput{Namespace: "prod", Preset: "unknown"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			obj, err := buildNetworkPolicyObject(tc.input)
			if tc.valid && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !tc.valid && err == nil {
				t.Fatalf("expected error, got %+v", obj)
			}
		})
	}
}

func TestMatchPodsByLabels(t *testing.T) {
	pods := []map[string]any{
		{"metadata": map[string]any{"name": "web-1", "labels": map[string]any{"app": "web", "tier": "fe"}}},
		{"metadata": map[string]any{"name": "db-1", "labels": map[string]any{"app": "db"}}},
	}
	if got := matchPodsByLabels(pods, nil); len(got) != 2 {
		t.Fatalf("empty selector should match all pods, got %v", got)
	}
	if got := matchPodsByLabels(pods, map[string]string{"app": "web"}); len(got) != 1 || got[0] != "web-1" {
		t.Fatalf("expected [web-1], got %v", got)
	}
}
