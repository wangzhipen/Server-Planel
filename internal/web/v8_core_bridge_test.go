package web

import "testing"

func TestV8CoreLegacyPath(t *testing.T) {
	tests := []struct {
		name string
		path string
		want string
	}{
		{name: "dashboard", path: "/api/v8/core/dashboard", want: "/api/v4/dashboard"},
		{name: "host workspace", path: "/api/v8/core/hosts/host-1/workspace", want: "/api/v7/hosts/host-1/workspace"},
		{name: "runtime features", path: "/api/v8/core/features", want: "/api/v7/features"},
		{name: "host operation", path: "/api/v8/core/hosts/host-1/services", want: "/api/v4/hosts/host-1/services"},
		{name: "reject outside facade", path: "/api/v7/features", want: ""},
		{name: "reject empty suffix", path: "/api/v8/core/", want: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := v8CoreLegacyPath(test.path); got != test.want {
				t.Fatalf("v8CoreLegacyPath(%q)=%q, want %q", test.path, got, test.want)
			}
		})
	}
}

func TestIsDeprecatedPanelRoute(t *testing.T) {
	for _, path := range []string{"/api/v4/hosts", "/api/v7/features", "/api/runtime", "/ws/v4/terminal"} {
		if !isDeprecatedPanelRoute(path) {
			t.Fatalf("expected deprecated route %q", path)
		}
	}
	for _, path := range []string{"/api/v8/runtime", "/api/v8/core/hosts", "/ws/v8/agent", "/app"} {
		if isDeprecatedPanelRoute(path) {
			t.Fatalf("unexpected deprecated route %q", path)
		}
	}
}
